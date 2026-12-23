package engine

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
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
	// sent: the request may have reached the server, so a create must not simply be repeated.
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
	// renewed is told the new CSRF token after the server replaced it.
	renewed func(csrf string)
}

func (c *client) get(ctx context.Context, path string, q url.Values, out any) error {
	_, err := c.do(ctx, http.MethodGet, path, q, "", nil, out)
	return err
}

// do sends one request. When the server no longer knows the CSRF token (a restart, or an ended
// session), its own contract is to read /api/auth/me once and try again: that hands out a new
// token, or says that the session has ended.
func (c *client) do(ctx context.Context, method, path string, q url.Values, etag string, body, out any) (*http.Response, error) {
	resp, err := c.once(ctx, method, path, q, etag, body, out)
	if c.session == nil || codeOf(err) != "csrf_failed" {
		return resp, err
	}
	var me struct {
		Authenticated bool `json:"authenticated"`
	}
	fresh, meErr := c.once(ctx, http.MethodGet, "/api/auth/me", nil, "", nil, &me)
	if meErr != nil && statusOf(meErr) != http.StatusForbidden {
		return nil, meErr
	}
	if meErr != nil || !me.Authenticated {
		return nil, &Error{Status: http.StatusUnauthorized, Code: "signed_out", Msg: "Your session has ended."}
	}
	for _, k := range fresh.Cookies() {
		if k.Name == csrfCookie && k.Value != "" {
			c.session.CSRF = k.Value
			if c.renewed != nil {
				c.renewed(k.Value)
			}
			return c.once(ctx, method, path, q, etag, body, out)
		}
	}
	return nil, err
}

// once sends one request as it is. body is JSON-encoded, except []byte, which goes as it is. etag becomes
// If-Match. Everything the server sends is bounded and checked here.
func (c *client) once(ctx context.Context, method, path string, q url.Values, etag string, body, out any) (*http.Response, error) {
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
	resp, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, errCertFloor) {
			return nil, fail("weak_certificate", "This server's certificate is too weak to trust.")
		}
		if errors.As(err, new(*tls.CertificateVerificationError)) {
			return nil, fail("bad_certificate", "This server's certificate could not be verified.")
		}
		return nil, &Error{Code: "offline", Msg: "The server could not be reached.", sent: true}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, &Error{Code: "offline", Msg: "The connection was lost.", sent: true}
	}
	if len(raw) > maxBody {
		return nil, fail("too_large", "The server's answer is too large.")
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

func answerError(status int, raw []byte) *Error {
	var b struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	_ = json.Unmarshal(raw, &b)
	e := &Error{Status: status, Code: b.Code, Msg: b.Error}
	if len(e.Msg) > 300 {
		e.Msg = e.Msg[:300]
	}
	if e.Msg == "" {
		e.Msg = "The server refused the request."
	}
	if e.Code == "" {
		switch {
		case status == http.StatusUnauthorized:
			e.Code = "signed_out"
		case status == http.StatusNotFound:
			e.Code = "not_found"
		case status == http.StatusTooManyRequests:
			e.Code = "rate_limited"
		case status >= 300 && status < 400:
			e.Code, e.Msg = "redirect", "This address redirects somewhere else. Enter the calendar server's own address."
		case status >= 500:
			e.Code = "unavailable"
		default:
			e.Code = "refused"
		}
	}
	return e
}

// retryable reports a failure that may pass by itself: no connection, or a busy server.
func retryable(err error) bool {
	s := statusOf(err)
	return codeOf(err) == "offline" || s >= 500 || s == http.StatusTooManyRequests
}
