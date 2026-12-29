package engine

// Which addresses are taken, and what a server must prove before anything is sent to it.

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// roundTrip is a server that answers in this process.
type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func reply(r *http.Request, status int, body string, cookies ...string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Set-Cookie": cookies}, Body: io.NopCloser(strings.NewReader(body)), Request: r}
}

func TestAddresses(t *testing.T) {
	for in, want := range map[string]string{
		"calendar.example.com": "https://calendar.example.com", " https://Cal.Example:8443/ ": "https://cal.example:8443", "https://[::1]": "https://[::1]",
		"cal.example.": "https://cal.example", "bücher.example": "https://xn--bcher-kva.example", "HTTPS://XN--BCHER-KVA.example": "https://xn--bcher-kva.example",
		"cal。example": "https://cal.example",
		// Not Krotri's, whatever they look like. The last has a Cyrillic letter, and is shown as it is on the wire.
		"notkrotri.app": "https://notkrotri.app", "krotri.app.example.com": "https://krotri.app.example.com", "krotri.application": "https://krotri.application",
		"krotri-app.example": "https://krotri-app.example", "krotri.com": "https://krotri.com", "krоtri.app": "https://xn--krtri-kye.app",
	} {
		if got, err := normalizeOrigin(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, in := range []string{"", "http://calendar.example.com", "https://a@b.example", "https://cal.example/path", "https://cal.example?x=1", "ftp://cal.example", "javascript:alert(1)",
		"http://127.0.0.1:8080", "http://localhost", "http://[::1]", "https://.", "https://a..example", "https://krotri.app@cal.example", "https://xn--.example"} {
		if got, err := normalizeOrigin(in); err == nil {
			t.Errorf("%q was accepted as %q", in, got)
		}
	}
}

func TestKrotriAddresses(t *testing.T) {
	for _, in := range []string{"krotri.app", "calendar.krotri.app", "id.krotri.app", "a.b.krotri.app", "KROTRI.App", "https://krotri.app:443", "krotri.app:8443", "krotri.app.",
		"calendar.krotri.app.:443", "https://sam@krotri.app", "https://sam:x@calendar.krotri.app", "https://krotri.app/login?x=1#y", "http://krotri.app",
		"krotri。app", "ｋｒｏｔｒｉ.ａｐｐ", "calendar．krotri．app", "kro\u00adtri.app", "krotri.app。", "ⓚrotri.app"} {
		got, err := normalizeOrigin(in)
		if hosted && codeOf(err) != "krotri_account" {
			t.Errorf("%q: %q %v, want it sent to Krotri Account", in, got, err)
		}
		if codeOf(err) == "krotri_account" && !hosted {
			t.Errorf("%q: the KyCalendar build has no Krotri Account to point to", in)
		}
	}
}

func selfSigned(t *testing.T, key any, pub any, alg x509.SignatureAlgorithm) tls.Certificate {
	t.Helper()
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "t"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, IsCA: true, BasicConstraintsValid: true, SignatureAlgorithm: alg}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(der)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
}

func TestTLSFloorAndRedirects(t *testing.T) {
	get := func(cert tls.Certificate, max uint16) error {
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://elsewhere.example/", http.StatusFound)
		}))
		srv.Config.ErrorLog = nil
		srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MaxVersion: max, MinVersion: tls.VersionTLS10}
		srv.StartTLS()
		defer srv.Close()
		pool := x509.NewCertPool()
		pool.AddCert(cert.Leaf)
		return (&client{http: newHTTPClient(pool), origin: srv.URL}).get(t.Context(), "/", nil, nil)
	}
	p256, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	p224, _ := ecdsa.GenerateKey(elliptic.P224(), rand.Reader)
	rsa2048, _ := rsa.GenerateKey(rand.Reader, 2048)
	strong := selfSigned(t, p256, p256.Public(), x509.ECDSAWithSHA256)
	if err := get(strong, 0); codeOf(err) != "redirect" {
		t.Errorf("P-256: %v, want the redirect reported and not followed", err)
	}
	if err := get(selfSigned(t, rsa2048, rsa2048.Public(), x509.SHA256WithRSA), 0); codeOf(err) != "redirect" {
		t.Errorf("RSA 2048: %v", err)
	}
	if err := get(selfSigned(t, p224, p224.Public(), x509.ECDSAWithSHA256), 0); err == nil || codeOf(err) == "redirect" {
		t.Errorf("P-224: %v, want refusal", err)
	}
	if err := get(strong, tls.VersionTLS11); err == nil || codeOf(err) == "redirect" {
		t.Errorf("TLS 1.1: %v, want refusal", err)
	}
	if err := checkChain([]*x509.Certificate{{PublicKey: p224.Public(), SignatureAlgorithm: x509.ECDSAWithSHA256}}); err == nil {
		t.Error("the floor passed a P-224 key")
	}
	if err := checkChain([]*x509.Certificate{{PublicKey: p256.Public(), SignatureAlgorithm: x509.ECDSAWithSHA1, RawSubject: []byte("a"), RawIssuer: []byte("b")}}); err == nil {
		t.Error("the floor passed a SHA-1 signature")
	}
	// An unknown authority is refused before the floor is asked.
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	if err := (&client{http: newHTTPClient(x509.NewCertPool()), origin: srv.URL}).get(t.Context(), "/", nil, nil); codeOf(err) != "bad_certificate" {
		t.Errorf("unknown authority: %v", err)
	}
}

// Every request checks the address it goes to and the names in it, whoever made the client.
func TestNothingIsSentToAnUncheckedAddress(t *testing.T) {
	sent := 0
	h := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) { sent++; return reply(r, 200, "{}"), nil })}
	origins := []string{"http://cal.example", "http://127.0.0.1:8080", "https://Cal.example", "https://cal.example/", "https://cal.example@other.example", "https://cal.example.", "cal.example", ""}
	if hosted {
		origins = append(origins, "https://krotri.app", "https://calendar.krotri.app", "https://krotri.app:8443")
	}
	for _, origin := range origins {
		if err := (&client{http: h, origin: origin}).get(t.Context(), "/api/settings", nil, nil); err == nil {
			t.Errorf("%q was asked", origin)
		}
	}
	for _, path := range []string{"/api/calendars/..", "/api/events/../calendars", "/api/events/./x", "/api/events//x", "/api/calendars/"} {
		if err := (&client{http: h, origin: "https://cal.example"}).get(t.Context(), path, nil, nil); err == nil {
			t.Errorf("%s was asked for", path)
		}
	}
	if sent != 0 {
		t.Errorf("%d requests went out", sent)
	}
}

// endless is a body that never ends; read counts what was taken of it.
type endless struct{ read int }

func (e *endless) Read(p []byte) (int, error) { e.read += len(p); return len(p), nil }
func (e *endless) Close() error               { return nil }

func TestAnswersAreBounded(t *testing.T) {
	body := &endless{}
	h := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: body, Request: r}, nil
	})}
	if err := (&client{http: h, origin: "https://cal.example"}).get(t.Context(), "/", nil, nil); codeOf(err) != "too_large" || body.read > 2*maxBody {
		t.Errorf("an endless answer: %v after %d bytes", err, body.read)
	}

	p256, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	cert := selfSigned(t, p256, p256.Public(), x509.ECDSAWithSHA256)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Long", strings.Repeat("x", 1<<20))
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	srv.StartTLS()
	defer srv.Close()
	pool := x509.NewCertPool()
	pool.AddCert(cert.Leaf)
	if err := (&client{http: newHTTPClient(pool), origin: srv.URL}).get(t.Context(), "/", nil, nil); err == nil {
		t.Error("a megabyte of headers was taken")
	}

	for name, puzzle := range map[string]string{
		"too many tries": `{"algorithm":"SHA-256","salt":"a","maxnumber":2000000000}`,
		"a long salt":    `{"algorithm":"SHA-256","salt":"` + strings.Repeat("a", 1<<20) + `","maxnumber":1000}`,
	} {
		h := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) { return reply(r, 200, puzzle), nil })}
		if _, err := solvePoW(t.Context(), &client{http: h, origin: "https://cal.example"}); err == nil || !strings.Contains(err.Error(), "not understood") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A server's own words are never passed on. Only codes this app knows mean something.
func TestServerTextIsNeverPassedOn(t *testing.T) {
	const words = "Call 555-0100 <b>now</b>"
	for _, c := range []struct {
		status     int
		code, want string
	}{
		{403, "", "forbidden"}, {403, words, "forbidden"}, {404, "", "not_found"}, {400, "", "invalid"}, {422, "quite_new", "invalid"}, {409, "", "refused"},
		{401, "session_revoked", "signed_out"}, {429, "", "rate_limited"}, {500, "", "unavailable"}, {503, "unavailable", "unavailable"}, {302, "", "redirect"},
		{507, "quota", "quota"}, {409, "quota", "quota"}, {429, "invite_limit", "invite_limit"}, {412, "conflict", "conflict"}, {403, "csrf_failed", "csrf_failed"},
		// A code with a status it never comes with is not one.
		{500, "quota", "unavailable"}, {502, "csrf_failed", "unavailable"}, {500, "invite_limit", "unavailable"}, {503, "conflict", "unavailable"},
		{500, "not_found", "unavailable"}, {503, "signed_out", "unavailable"}, {400, "csrf_failed", "invalid"}, {404, "quota", "not_found"}, {302, "conflict", "redirect"},
	} {
		raw, _ := json.Marshal(map[string]string{"error": words, "code": c.code})
		got := answerError(c.status, raw)
		if got.Code != c.want || got.Msg != messages[c.want] || got.Msg == "" || got.Status != c.status {
			t.Errorf("%d %q: %+v", c.status, c.code, got)
		}
	}
}

// Only a definite no takes a change out of the queue.
func TestRefusedIsADefiniteNo(t *testing.T) {
	for want, answers := range map[bool][]error{
		true: {answerError(400, nil), answerError(403, nil), answerError(404, nil), answerError(412, nil), fail("conflict", ""), fail("internal", ""),
			answerError(409, []byte(`{"code":"quota"}`)), answerError(429, []byte(`{"code":"invite_limit"}`))},
		false: {answerError(302, nil), answerError(401, nil), answerError(408, nil), answerError(429, nil), answerError(500, nil), answerError(503, nil), fail("offline", ""),
			fail("bad_certificate", ""), fail("weak_certificate", ""), &Error{Status: 200, Code: "bad_response"}, &Error{Status: 200, Code: "too_large"},
			answerError(403, []byte(`{"code":"csrf_failed"}`)), answerError(403, []byte(`{"code":"password_change_required"}`)),
			answerError(507, []byte(`{"code":"quota"}`)), answerError(500, []byte(`{"code":"invite_limit"}`))},
	} {
		for _, err := range answers {
			if refused(err) != want {
				t.Errorf("%+v: refused is %v", err, !want)
			}
			if want && retryable(err) {
				t.Errorf("%+v is refused and tried again", err)
			}
		}
	}
}

// After a 5xx nobody knows what came of the request, whatever code the answer carries.
func TestServerErrorAnswersStayOpen(t *testing.T) {
	for code := range messages {
		for _, status := range []int{500, 502, 503, 504, 507} {
			err := answerError(status, mustJSON(map[string]string{"code": code}))
			if !err.sent || refused(err) || !retryable(err) {
				t.Errorf("%d %q: sent %v, refused %v, retryable %v", status, code, err.sent, refused(err), retryable(err))
			}
		}
	}
	for code := range codeStatus {
		if messages[code] == "" {
			t.Errorf("%q has no words", code)
		}
	}
}

// A lost CSRF token is renewed and the request sent again only when the session is still the account's.
func TestARenewedSessionIsTheAccounts(t *testing.T) {
	const me = `{"authenticated":true,"user":{"id":"%s"}}`
	for name, c := range map[string]struct {
		refusal     int
		me          string
		want        string
		posts, asks int
	}{
		"the same user":    {403, fmt.Sprintf(me, "1"), "", 2, 1},
		"another user":     {403, fmt.Sprintf(me, "2"), "signed_out", 1, 1},
		"nobody":           {403, `{"authenticated":false}`, "signed_out", 1, 1},
		"no name":          {403, `{"authenticated":true}`, "bad_response", 1, 1},
		"a server's error": {502, fmt.Sprintf(me, "1"), "unavailable", 1, 0},
	} {
		posts, asks, renewed := 0, 0, 0
		api := &client{origin: "https://cal.example", session: &Session{UserID: "1", Cookie: "s", CSRF: "old"}, renewed: func(string) { renewed++ },
			http: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/api/auth/me" {
					asks++
					return reply(r, 200, c.me, "ky_csrf=new; Path=/"), nil
				}
				if posts++; r.Header.Get(csrfHeader) != "new" {
					return reply(r, c.refusal, `{"code":"csrf_failed"}`), nil
				}
				return reply(r, 200, "{}"), nil
			})}}
		_, err := api.do(t.Context(), http.MethodPost, "/api/calendars", nil, "", struct{}{}, nil)
		taken := api.session.CSRF == "new" && renewed == 1
		if codeOf(err) != c.want || posts != c.posts || asks != c.asks || taken != (c.want == "") || refused(err) && err != nil {
			t.Errorf("%s: %v, sent %d times, asked %d times, token taken %v", name, err, posts, asks, taken)
		}
	}
}

func TestADeletedSessionIsNotSentAgain(t *testing.T) {
	sent := 0
	c := &client{origin: "https://cal.example", session: &Session{Cookie: "secret", CSRF: "x"},
		http: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			sent++
			return reply(r, 200, "{}", "ky_session=; Max-Age=0; Path=/"), nil
		})}}
	if err := c.get(t.Context(), "/api/settings", nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.get(t.Context(), "/api/settings", nil, nil); codeOf(err) != "signed_out" || sent != 1 {
		t.Errorf("after the server deleted the cookie: %v, %d requests", err, sent)
	}
}

// A sign-in that fails half way ends the session it got.
func TestAHalfSignInIsEnded(t *testing.T) {
	ended := false
	h := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/auth/login":
			return reply(r, 200, `{"authenticated":true,"user":{"id":"1","username":"sam","must_change_password":true}}`, "ky_session=s; Path=/", "ky_csrf=c; Path=/"), nil
		case "/api/auth/change-password":
			return reply(r, 400, `{"error":"password must be at least 12 characters"}`), nil
		case "/api/auth/logout":
			c, err := r.Cookie(sessionCookie)
			ended = err == nil && c.Value == "s"
		}
		return reply(r, 200, "{}"), nil
	})}
	_, err := passwordSignIn{}.SignIn(t.Context(), h, Credentials{Origin: "cal.example", Username: "sam", Password: "a", NewPassword: "b"})
	if codeOf(err) != "bad_password" || !ended {
		t.Errorf("%v, session ended: %v", err, ended)
	}
}
