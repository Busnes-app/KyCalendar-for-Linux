package engine

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
)

const (
	sessionCookie = "ky_session"
	csrfCookie    = "ky_csrf"
	csrfHeader    = "X-CSRF-Token"

	// maxBody bounds an answer; a year of a busy calendar stays far below it.
	maxBody = 32 << 20
)

// Error is a failure the UI may show: a stable code and a sentence.
type Error struct {
	Status int    `json:"status,omitempty"`
	Code   string `json:"code"`
	Msg    string `json:"message"`
	// sent: the request may have reached the server and nobody knows what came of it, so a create must
	// not simply be repeated.
	sent bool
}

func (e *Error) Error() string { return e.Msg }

func fail(code, msg string) *Error { return &Error{Code: code, Msg: msg} }

func codeOf(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func statusOf(err error) int {
	var e *Error
	if errors.As(err, &e) {
		return e.Status
	}
	return 0
}

// client speaks KyCalendar's REST API for one server.
type client struct {
	http    *http.Client
	origin  string
	session *Session
	ended   bool // the server deleted the session's cookie
	// renewed is told the new CSRF token after the server replaced it.
	renewed func(csrf string)
}

func (c *client) get(ctx context.Context, path string, q url.Values, out any) error {
	_, err := c.do(ctx, http.MethodGet, path, q, "", nil, out)
	return err
}

// do sends one request. When the server no longer knows the CSRF token (a restart, or an ended
// session), its own contract is to read /api/auth/me once and try again: that hands out a new
// token, or says that the session has ended. The same request goes out again only for the same account.
func (c *client) do(ctx context.Context, method, path string, q url.Values, etag string, body, out any) (*http.Response, error) {
	resp, err := c.once(ctx, method, path, q, etag, body, out)
	if known, ok := err.(*Error); ok && method == http.MethodGet {
		known.sent = false // reading changes nothing
	}
	if c.session == nil || codeOf(err) != "csrf_failed" {
		return resp, err
	}
	renewed, meErr := c.sameUser(ctx)
	if meErr != nil {
		return nil, meErr
	}
	if !renewed {
		return nil, err
	}
	return c.once(ctx, method, path, q, etag, body, out)
}

// sameUser asks the server whose session this is. Anybody but the account it was made for is the same as
// nobody: signed out. Only then is a new CSRF token taken; renewed says that there was one.
func (c *client) sameUser(ctx context.Context) (renewed bool, err error) {
	var me struct {
		Authenticated bool `json:"authenticated"`
		User          struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	resp, err := c.once(ctx, http.MethodGet, "/api/auth/me", nil, "", nil, &me)
	if known, ok := err.(*Error); ok {
		known.sent = false // it only reads
	}
	if err != nil && statusOf(err) != http.StatusForbidden {
		return false, err
	}
	if err == nil && me.Authenticated && me.User.ID == "" {
		return false, &Error{Status: resp.StatusCode, Code: "bad_response", Msg: "The server's answer was not understood."}
	}
	if err != nil || !me.Authenticated || me.User.ID != c.session.UserID {
		return false, &Error{Status: http.StatusUnauthorized, Code: "signed_out", Msg: messages["signed_out"]}
	}
	for _, k := range resp.Cookies() {
		if k.Name == csrfCookie && k.Value != "" {
			if c.session.CSRF != k.Value {
				c.session.CSRF = k.Value
				if c.renewed != nil {
					c.renewed(k.Value)
				}
			}
			return true, nil
		}
	}
	return false, nil
}

// once sends one request as it is. body is JSON-encoded, except []byte, which goes as it is. etag becomes
// If-Match. Everything the server sends is bounded and checked here.
func (c *client) once(ctx context.Context, method, path string, q url.Values, etag string, body, out any) (*http.Response, error) {
	if c.ended {
		return nil, &Error{Status: http.StatusUnauthorized, Code: "signed_out", Msg: messages["signed_out"]}
	}
	// Every way to a server passes here, so the address is checked here too, not only in the form.
	if origin, err := normalizeOrigin(c.origin); err != nil {
		return nil, err
	} else if origin != c.origin {
		return nil, fail("bad_address", "The server's address is not valid.")
	}
	// Names come from the server and from other people's invitations. One made of dots would name
	// another address.
	for _, part := range strings.Split(path[1:], "/") {
		if part == "" && path != "/" || part == "." || part == ".." {
			return nil, fail("bad_request", "The item's name is not valid.")
		}
	}
	target := c.origin + path
	if len(q) > 0 {
		target += "?" + q.Encode()
	}
	var rd io.Reader
	kind := "application/json"
	switch b := body.(type) {
	case nil:
	case []byte:
		rd, kind = bytes.NewReader(b), "text/csv"
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, rd)
	if err != nil {
		return nil, fail("bad_request", "The request could not be made.")
	}
	if rd != nil {
		req.Header.Set("Content-Type", kind)
	}
	req.Header.Set("Accept", "application/json")
	if etag != "" {
		if strings.ContainsAny(etag, "\"\r\n,") {
			return nil, fail("bad_request", "The item's version is not valid.")
		}
		req.Header.Set("If-Match", `"`+etag+`"`)
	}
	if c.session != nil {
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: c.session.Cookie})
		if method != http.MethodGet {
			req.Header.Set(csrfHeader, c.session.CSRF)
		}
	}
	// Whether any of it went out: a server that was never reached has stored nothing.
	var reached atomic.Bool
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { reached.Store(true) }}))
	resp, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, errCertFloor) {
			return nil, fail("weak_certificate", "This server's certificate is too weak to trust.")
		}
		if errors.As(err, new(*tls.CertificateVerificationError)) {
			return nil, fail("bad_certificate", "This server's certificate could not be verified.")
		}
		return nil, &Error{Code: "offline", Msg: "The server could not be reached.", sent: reached.Load()}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, &Error{Code: "offline", Msg: "The connection was lost.", sent: true}
	}
	if len(raw) > maxBody {
		return nil, &Error{Status: resp.StatusCode, Code: "too_large", Msg: "The server's answer is too large.", sent: true}
	}
	for _, k := range resp.Cookies() {
		if c.session != nil && k.Name == sessionCookie && (k.MaxAge < 0 || k.Value == "") {
			c.ended = true // the server took the session back: it is not sent again
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, answerError(resp.StatusCode, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return nil, &Error{Status: resp.StatusCode, Code: "bad_response", Msg: "The server's answer was not understood.", sent: true}
		}
	}
	return resp, nil
}

// messages are this app's own words for the refusals KyCalendar's API names. A server's own text is
// never shown, kept or logged: it may be anything.
var messages = map[string]string{
	"attendees_series_only":    "Guests can only be changed for all events of a series.",
	"bad_attendee":             "One of the guests' email addresses is not valid.",
	"bad_parent":               "This task cannot be a step of that one.",
	"bad_partstat":             "Answer yes, maybe or no.",
	"bad_task":                 "Check the task's title, dates and repeat.",
	"conflict":                 "It changed on another device meanwhile.",
	"csrf_failed":              "The server did not accept this session. Try again.",
	"events_only":              "This calendar holds events, not tasks.",
	"export_only":              "This sign-in can only download your calendars.",
	"forbidden":                "The server does not allow this.",
	"import_rate_limited":      "Too many imports this hour. Try again later.",
	"import_running":           "Another import of yours is still running. Wait for it to finish, then try again.",
	"imports_busy":             "The server is busy with other imports. Try again in a minute.",
	"invalid":                  "The server did not accept this as it is.",
	"invite_limit":             "The server lets you send only so many invitations. Try again later.",
	"no_address":               "Your account has no email address of its own, so you cannot invite or answer.",
	"not_found":                "This is no longer on the server.",
	"not_invited":              "You are not invited to this event.",
	"not_organizer":            "Only the organiser can change who is invited.",
	"org_import_running":       "Someone in your organisation is importing a file. Try again in a minute.",
	"org_not_active":           "Your organisation is not active on this server.",
	"password_change_required": "Choose a new password to finish signing in.",
	"quota":                    "You have reached a limit of the server: its storage, or the number of calendars.",
	"rate_limited":             "Too many requests. Wait a few minutes and try again.",
	"redirect":                 "This address redirects somewhere else. Enter the calendar server's own address.",
	"refused":                  "The server refused the request.",
	"scheduling_off":           "Invitations are not turned on for this server.",
	"sealed_content":           "This item is end-to-end encrypted, so this app cannot change it.",
	"signed_out":               "Your session has ended.",
	"tasks_only":               "This calendar holds tasks, not events.",
	"too_large":                "This is too large for the server.",
	"too_many_attendees":       "There are too many guests.",
	"too_many_instances":       "There are too many events to list at once.",
	"too_many_tasks":           "There are too many tasks to list.",
	"unavailable":              "The server is not available right now. Try again in a moment.",
}

// codeStatus is the status each code comes with (KyCalendar internal/api). With any other status it is
// somebody else's, or a mistake, and only the status counts. A code that is not here says what its status
// says already.
var codeStatus = map[string][]int{
	"attendees_series_only":    {400},
	"bad_attendee":             {400},
	"bad_parent":               {400},
	"bad_partstat":             {400},
	"bad_task":                 {400},
	"conflict":                 {409, 412},
	"csrf_failed":              {403},
	"events_only":              {422},
	"export_only":              {403},
	"import_rate_limited":      {429},
	"import_running":           {409},
	"imports_busy":             {503},
	"invite_limit":             {429},
	"no_address":               {422},
	"not_invited":              {422},
	"not_organizer":            {403},
	"org_import_running":       {409},
	"org_not_active":           {403},
	"password_change_required": {403},
	"quota":                    {409, 507},
	"scheduling_off":           {422},
	"sealed_content":           {403},
	"tasks_only":               {422},
	"too_many_attendees":       {400},
	"too_many_instances":       {422},
	"too_many_tasks":           {422},
}

// answerError is what a refusal means: by its code when this app knows it with this status, and otherwise by
// its status.
func answerError(status int, raw []byte) *Error {
	var b struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(raw, &b)
	code := b.Code
	if !slices.Contains(codeStatus[code], status) {
		switch {
		case status >= 300 && status < 400:
			code = "redirect"
		case status == http.StatusBadRequest, status == http.StatusUnprocessableEntity:
			code = "invalid"
		case status == http.StatusUnauthorized:
			code = "signed_out"
		case status == http.StatusForbidden:
			code = "forbidden"
		case status == http.StatusNotFound:
			code = "not_found"
		case status == http.StatusRequestEntityTooLarge:
			code = "too_large"
		case status == http.StatusTooManyRequests:
			code = "rate_limited"
		case status >= 500:
			code = "unavailable"
		default:
			code = "refused"
		}
	}
	// After a 5xx nobody knows: the answer may be a proxy's, and the server behind it may have stored it.
	return &Error{Status: status, Code: code, Msg: messages[code], sent: status >= 500}
}

// retryable reports a failure that may pass by itself: no connection, or a busy server.
func retryable(err error) bool {
	s := statusOf(err)
	return codeOf(err) == "offline" || !refused(err) && (s >= 500 || s == http.StatusTooManyRequests)
}

// refused reports a definite no to what was sent: the server's, or this app's own. Everything else says
// nothing about the change itself (no connection, a certificate, an ended session, a stranger's
// page in between, any 5xx), so the change is kept and sent again.
func refused(err error) bool {
	switch codeOf(err) {
	case "offline", "weak_certificate", "bad_certificate", "signed_out", "csrf_failed", "password_change_required", "export_only", "org_not_active", "not_saved", "ask":
		return false
	case "invite_limit":
		return true
	}
	s := statusOf(err)
	return s == 0 || s >= 400 && s < 500 && s != http.StatusUnauthorized && s != http.StatusRequestTimeout && s != http.StatusTooManyRequests
}
