//go:build krotri

package engine

import (
	"net/http"
	"testing"
)

// A Krotri address is refused before anything is sent, at sign-in and for a kept session alike.
func TestKrotriPasswordsNeverReachTheSelfHostedForm(t *testing.T) {
	e := New()
	asked := false
	e.http = &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		asked = true
		return nil, http.ErrHandlerTimeout
	})}
	call[Status](t, e, "init", obj{"dir": t.TempDir(), "zone": "UTC"})
	for _, origin := range []string{"https://calendar.krotri.app", "KROTRI.app.", "krotri。app:443"} {
		if _, err := try[any](e, "server.check", obj{"origin": origin}); codeOf(err) != "krotri_account" {
			t.Errorf("check %s: %v", origin, err)
		}
		if _, err := try[any](e, "signin", obj{"origin": origin, "username": "a", "password": "b"}); codeOf(err) != "krotri_account" {
			t.Errorf("sign-in %s: %v", origin, err)
		}
		secret := obj{"session": obj{"origin": origin, "cookie": "c", "csrf": "x", "user_id": "u"}, "store_key": newStoreKey()}
		if _, err := try[any](e, "resume", obj{"secret": secret}); codeOf(err) != "signed_out" {
			t.Errorf("resume %s: %v", origin, err)
		}
	}
	if asked {
		t.Error("a request was made")
	}
	if s := call[Status](t, e, "demo", obj{}); !s.Hosted || !s.Demo {
		t.Errorf("demo %+v", s)
	}
}
