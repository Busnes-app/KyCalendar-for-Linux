package engine

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/net/idna"
)

// Credentials is what the sign-in screen collects. NewPassword answers a server that wants the
// first password replaced.
type Credentials struct {
	Origin      string `json:"origin"`
	Username    string `json:"username"`
	Password    string `json:"password"`
	NewPassword string `json:"new_password"`
}

// Session is a signed-in session. It is a secret: it is kept in the Secret Service only.
type Session struct {
	Origin   string `json:"origin"`
	Username string `json:"username"`
	Email    string `json:"email"`
	UserID   string `json:"user_id"`
	Cookie   string `json:"cookie"`
	CSRF     string `json:"csrf"`
}

// SignIn is the one port every way of signing in goes through.
type SignIn interface {
	SignIn(ctx context.Context, h *http.Client, c Credentials) (*Session, error)
}

// passwordSignIn is the self-hosted server's own sign-in: its proof-of-work puzzle when it asks
// for one, then the user name and password.
type passwordSignIn struct{}

func (passwordSignIn) SignIn(ctx context.Context, h *http.Client, c Credentials) (*Session, error) {
	origin, err := normalizeOrigin(c.Origin)
	if err != nil {
		return nil, err
	}
	user := strings.TrimSpace(c.Username)
	if user == "" || c.Password == "" {
		return nil, fail("missing", "Enter your user name and password.")
	}
	api := &client{http: h, origin: origin}
	var settings struct {
		Captcha string `json:"captcha_provider"`
	}
	if err := api.get(ctx, "/api/settings", nil, &settings); err != nil {
		return nil, err
	}
	body := map[string]string{"username": user, "password": c.Password}
	if settings.Captcha == "pow" {
		token, err := solvePoW(ctx, api)
		if err != nil {
			return nil, err
		}
		body["captcha_token"] = token
	}
	var out struct {
		Authenticated bool `json:"authenticated"`
		User          struct {
			ID         string `json:"id"`
			Username   string `json:"username"`
			Email      string `json:"email"`
			Role       string `json:"role"`
			MustChange bool   `json:"must_change_password"`
		} `json:"user"`
	}
	resp, err := api.do(ctx, http.MethodPost, "/api/auth/login", nil, "", body, &out)
	if statusOf(err) == http.StatusUnauthorized {
		return nil, fail("wrong_password", "The user name or password is wrong.")
	}
	if statusOf(err) == http.StatusForbidden {
		return nil, fail("security_check", "The server's security check failed. Try again.")
	}
	if err != nil {
		return nil, err
	}
	s := sessionFrom(resp.Cookies())
	if s == nil || !out.Authenticated || out.User.ID == "" {
		return nil, fail("bad_response", "The server's answer was not understood.")
	}
	s.Origin, s.Username, s.Email, s.UserID = origin, out.User.Username, out.User.Email, out.User.ID
	api.session = s
	if out.User.Role == "admin" {
		_, _ = api.do(ctx, http.MethodPost, "/api/auth/logout", nil, "", nil, nil)
		return nil, fail("admin", "Administrator accounts have no calendars. Sign in with an everyday account.")
	}
	if out.User.MustChange {
		if c.NewPassword == "" {
			_, _ = api.do(ctx, http.MethodPost, "/api/auth/logout", nil, "", nil, nil)
			return nil, fail("password_change_required", "Choose a new password to finish signing in.")
		}
		if _, err := api.do(ctx, http.MethodPost, "/api/auth/change-password", nil, "",
			map[string]string{"current_password": c.Password, "new_password": c.NewPassword}, nil); err != nil {
			_, _ = api.do(ctx, http.MethodPost, "/api/auth/logout", nil, "", nil, nil)
			if statusOf(err) == http.StatusBadRequest {
				return nil, fail("bad_password", "The server did not accept the new password. Choose another one, of at least 12 characters.")
			}
			if known, ok := err.(*Error); ok && known.sent {
				return nil, fail("password_unclear", "The connection was lost, so it is not known whether your password was changed. Try the new password first, then the old one.")
			}
			return nil, err
		}
		// A changed password ends every session: sign in with the new one. When only that fails, the
		// person must know that the old password is gone.
		c.Password, c.NewPassword = c.NewPassword, ""
		s, err := passwordSignIn{}.SignIn(ctx, h, c)
		if err != nil {
			return nil, fail("password_changed", "Your password was changed, but signing in did not finish. Sign in with the new password.")
		}
		return s, nil
	}
	return s, nil
}

func sessionFrom(cookies []*http.Cookie) *Session {
	var s Session
	for _, c := range cookies {
		switch c.Name {
		case sessionCookie:
			s.Cookie = c.Value
		case csrfCookie:
			s.CSRF = c.Value
		}
	}
	if s.Cookie == "" || s.CSRF == "" {
		return nil
	}
	return &s
}

// normalizeOrigin reads the address a person types into https://host[:port], with the host as it
// goes on the wire: what is checked here is what is connected to. The Krotri build refuses
// Krotri's own names in any spelling, so that nobody types a Krotri password into this form.
func normalizeOrigin(text string) (string, error) {
	bad := fail("bad_address", "Enter your server's address, such as calendar.example.com.")
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 512 {
		return "", bad
	}
	if !strings.Contains(text, "://") {
		text = "https://" + text
	}
	u, err := url.Parse(text)
	if err != nil {
		return "", bad
	}
	host, ok := wireHost(u.Hostname())
	if !ok {
		return "", bad
	}
	if hosted && isKrotri(host) {
		return "", fail("krotri_account", "This is a Krotri address. Go back and choose Krotri Account. Never enter your Krotri password here: this form is for your own server.")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", bad
	}
	if u.Scheme != "https" {
		return "", fail("https_only", "The server's address must start with https://.")
	}
	if p := u.Port(); p != "" {
		host = net.JoinHostPort(host, p)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return "https://" + host, nil
}

// wireHost is a host name in the one spelling DNS and TLS use: lower case, without the root's dot,
// and an international name in its xn-- form.
func wireHost(host string) (string, bool) {
	ascii := !strings.ContainsFunc(host, func(r rune) bool { return r > unicode.MaxASCII })
	host = strings.ToLower(host)
	if !ascii || strings.Contains(host, "xn--") {
		var err error
		if host, err = idna.Lookup.ToASCII(host); err != nil {
			return "", false
		}
	}
	host = strings.TrimSuffix(host, ".")
	return host, host != "" && !strings.HasPrefix(host, ".") && !strings.HasSuffix(host, ".") && !strings.Contains(host, "..")
}

func isKrotri(host string) bool {
	return host == "krotri.app" || strings.HasSuffix(host, ".krotri.app")
}

// maxPoW bounds the puzzle a server may set; KyCalendar's own default is 20000.
const (
	maxPoW     = 5_000_000
	maxPoWSalt = 256 // it is hashed again for every try
)

type powChallenge struct {
	Algorithm string `json:"algorithm"`
	Salt      string `json:"salt"`
	Challenge string `json:"challenge"`
	Number    int    `json:"number"`
	MaxNumber int    `json:"maxnumber"`
	ExpiresAt int64  `json:"expires_at"`
	Signature string `json:"signature"`
}

// solvePoW fetches and solves the server's sign-in puzzle (KyCalendar internal/auth/pow.go).
func solvePoW(ctx context.Context, api *client) (string, error) {
	var c powChallenge
	if err := api.get(ctx, "/api/auth/pow-challenge", nil, &c); err != nil {
		return "", err
	}
	if c.Algorithm != "SHA-256" || c.MaxNumber < 1 || c.MaxNumber > maxPoW || len(c.Salt) > maxPoWSalt {
		return "", fail("bad_response", "The server's security check was not understood.")
	}
	for n := 1; n <= c.MaxNumber; n++ {
		if n%10000 == 0 && ctx.Err() != nil {
			return "", fail("offline", "The security check was interrupted.")
		}
		sum := sha256.Sum256([]byte(c.Salt + strconv.Itoa(n)))
		if hex.EncodeToString(sum[:]) == c.Challenge {
			c.Number = n
			raw, err := json.Marshal(c)
			if err != nil {
				return "", err
			}
			return base64.StdEncoding.EncodeToString(raw), nil
		}
	}
	return "", fail("bad_response", "The server's security check could not be solved.")
}
