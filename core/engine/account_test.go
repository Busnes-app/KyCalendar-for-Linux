package engine

// One account's data never reaches the next one, whatever is still on its way when it changes.

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// signInAs answers every sign-in with the typed name. With asked and hold set, it says when it is
// asked and waits for hold.
type signInAs struct{ asked, hold chan struct{} }

func (s signInAs) SignIn(ctx context.Context, _ *http.Client, c Credentials) (*Session, error) {
	if s.hold != nil {
		close(s.asked)
		<-s.hold
	}
	return &Session{Origin: "https://cal.example", UserID: "id-" + c.Username, Username: c.Username, Cookie: "cookie-" + c.Username, CSRF: "x"}, nil
}

const samsEvent = `{"calendar_id":"c","uid":"s1","title":"Sam's secret","start":"2027-12-22T10:00:00Z","end":"2027-12-22T11:00:00Z"}`

// slowServer answers with Sam's data. Requests to slow wait: they say so on asked, then go on when
// answer is closed or when they are cancelled.
func slowServer(slow string, status int, asked, answer chan struct{}) roundTrip {
	return func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == slow {
			asked <- struct{}{}
			select {
			case <-answer:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		}
		body, code := "{}", http.StatusOK
		switch r.URL.Path {
		case "/api/events":
			body, code = "["+samsEvent+"]", status
		case "/api/calendars":
			body = `[{"id":"c","name":"Sam's calendar","role":"owner","components":["VEVENT"]}]`
		case "/api/tasks":
			body = `{"tasks":[{"calendar_id":"c","uid":"t1","title":"Sam's task"}]}`
		}
		return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	}
}

func accountEngine(t *testing.T, rt http.RoundTripper) *Engine {
	t.Helper()
	e := New()
	e.http, e.signIn = &http.Client{Transport: rt}, signInAs{}
	call[Status](t, e, "init", obj{"dir": t.TempDir(), "zone": "UTC"})
	enter(t, e, "sam")
	return e
}

// enter signs in the way the app does: it is over when the keyring has the secret.
func enter(t *testing.T, e *Engine, user string) {
	t.Helper()
	call[any](t, e, "signin", obj{"username": user, "persist": true})
	call[any](t, e, "leaving", obj{"on": false})
}

func nothingOfSam(t *testing.T, e *Engine) {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	if all := string(mustJSON([]any{e.state, e.extra, e.statusLocked()})); strings.Contains(strings.ToLower(all), "sam") {
		t.Errorf("the next account sees %s", all)
	}
	if e.expired || e.offline {
		t.Error("the last account's failure counts for the next one")
	}
}

func TestLateDaysNeverReachTheNextAccount(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusUnauthorized} {
		asked, answer := make(chan struct{}), make(chan struct{})
		e := accountEngine(t, slowServer("/api/events", status, asked, answer))
		done := make(chan error)
		go func() { _, err := try[any](e, "fetch", obj{"from": "2027-12-01", "days": 42}); done <- err }()
		<-asked
		call[any](t, e, "signout", obj{})
		enter(t, e, "alex")
		close(answer)
		if err := <-done; codeOf(err) != "signed_out" {
			t.Errorf("the late answer: %v", err)
		}
		nothingOfSam(t, e)
	}
}

// Signing out cancels what is on its way. That is no lost connection, also while the server is still
// being told.
func TestACancelledRequestIsNotOffline(t *testing.T) {
	for method, slow := range map[string]string{"fetch": "/api/events", "sync": "/api/calendars", "calendar.delete": "/api/calendars/c"} {
		asked, over := make(chan struct{}), make(chan struct{})
		inner := slowServer(slow, http.StatusOK, asked, nil)
		e := accountEngine(t, roundTrip(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/api/auth/logout" {
				<-over
			}
			return inner(r)
		}))
		e.state.Calendars = []Calendar{{ID: "c", Name: "Mine", Role: "owner", Components: []string{"VEVENT"}}}
		done := make(chan error)
		go func() {
			_, err := try[any](e, method, obj{"from": "2027-12-01", "days": 42, "id": "c"})
			done <- err
		}()
		<-asked
		out := make(chan struct{})
		go func() { e.Call("signout", nil); close(out) }()
		if err := <-done; codeOf(err) != "signed_out" || e.status().Offline {
			t.Errorf("%s: %v, offline: %v", method, err, e.status().Offline)
		}
		close(over)
		<-out
	}
}

// The server can still have said yes when the session is already over here.
func TestALateYesIsNotForTheNextAccount(t *testing.T) {
	asked, answer := make(chan struct{}), make(chan struct{})
	inner := slowServer("", http.StatusOK, nil, nil)
	e := accountEngine(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodDelete {
			asked <- struct{}{}
			<-answer
		}
		return inner(r)
	}))
	e.state.Calendars = []Calendar{{ID: "c", Name: "Mine", Role: "owner", Components: []string{"VEVENT"}}}
	op := Op{ID: 1, Kind: "event.delete", Calendar: "c", UID: "x", Title: "Sam's"}
	old := e.api()
	done := make(chan error)
	go func() { _, err := try[any](e, "calendar.delete", obj{"id": "c"}); done <- err }()
	<-asked
	call[any](t, e, "signout", obj{})
	enter(t, e, "alex")
	close(answer)
	if err := <-done; codeOf(err) != "signed_out" {
		t.Errorf("the late answer: %v", err)
	}
	e.state.Outbox = []Op{{ID: 1, Kind: "event.delete", Calendar: "d", UID: "y"}}
	if e.settle(old, op, "", "", nil) == nil || len(e.state.Outbox) != 1 {
		t.Errorf("a late answer settled the next account's change: %+v", e.state.Outbox)
	}
	nothingOfSam(t, e)
}

func TestLateSyncNeverReachesTheNextAccount(t *testing.T) {
	asked, answer := make(chan struct{}), make(chan struct{})
	e := accountEngine(t, slowServer("/api/tasks", http.StatusOK, asked, answer))
	done := make(chan struct{})
	go func() { e.Call("sync", nil); close(done) }()
	<-asked
	enter(t, e, "alex")
	close(answer)
	<-done
	nothingOfSam(t, e)
}

func TestSignInThatEndsAfterSigningOutIsRefused(t *testing.T) {
	loggedOut := make(chan string, 2)
	e := accountEngine(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		if c, err := r.Cookie(sessionCookie); err == nil && r.URL.Path == "/api/auth/logout" {
			loggedOut <- c.Value
		}
		return nil, errors.New("offline")
	}))
	asked, hold := make(chan struct{}), make(chan struct{})
	e.signIn = signInAs{asked, hold}
	done := make(chan error)
	go func() { _, err := try[any](e, "signin", obj{"username": "alex"}); done <- err }()
	<-asked
	call[any](t, e, "signout", obj{})
	close(hold)
	if err := <-done; codeOf(err) != "signed_out" || e.status().SignedIn {
		t.Fatalf("signed in after signing out: %v %+v", err, e.status())
	}
	if a, b := <-loggedOut, <-loggedOut; a != "cookie-sam" || b != "cookie-alex" {
		t.Errorf("ended on the server: %s, %s", a, b)
	}
}

// The answer belongs to its caller: signing out wipes the engine's own key, not the answer's.
func TestSecretIsTheCallersOwn(t *testing.T) {
	e := accountEngine(t, slowServer("", http.StatusOK, nil, nil))
	out, err := e.doSignIn(struct {
		Credentials
		Persist bool `json:"persist"`
	}{Credentials{Username: "sam"}, true})
	if err != nil {
		t.Fatal(err)
	}
	secret := out.(map[string]any)["secret"].(Secret)
	before := string(mustJSON(secret))
	e.session.CSRF = "changed"
	call[any](t, e, "signout", obj{})
	if string(mustJSON(secret)) != before {
		t.Error("the engine changed an answer it had given")
	}
}

// For the race detector: every screen reads while edits, sync and sign-in go on.
func TestReadingWhileEverythingChanges(t *testing.T) {
	e := accountEngine(t, slowServer("", http.StatusOK, nil, nil))
	call[any](t, e, "sync", obj{})
	var wg sync.WaitGroup
	for _, c := range []struct {
		method string
		p      obj
	}{
		{"status", nil}, {"tasks", nil}, {"invitations", nil}, {"reminders", obj{"lead": 10}}, {"sync", nil},
		{"view", obj{"from": "2027-12-01", "days": 42}}, {"fetch", obj{"from": "2027-12-01", "days": 42}},
		{"calendar.show", obj{"id": "c", "visible": true}}, {"signin", obj{"username": "sam", "persist": true}},
		{"event.save", obj{"calendar": "c", "fields": timed("New", 1, 9)}},
		{"signin", obj{"username": "alex", "persist": true}}, {"signout", nil},
	} {
		wg.Go(func() {
			for range 20 {
				if _, err := try[any](e, c.method, c.p); codeOf(err) == "internal" {
					t.Errorf("%s: %v", c.method, err)
				}
			}
		})
	}
	wg.Wait()
}

// Nothing is sent when the server is certain to refuse it.
func TestRefusedBeforeAnythingIsSent(t *testing.T) {
	sent := 0
	e := accountEngine(t, roundTrip(func(r *http.Request) (*http.Response, error) { sent++; return nil, errors.New("offline") }))
	events, tasks := []string{"VEVENT"}, []string{"VTODO"}
	e.state.Calendars = []Calendar{{ID: "read", Role: "reader", Components: events}, {ID: "edit", Role: "editor", Components: events},
		{ID: "feed", Role: "owner", Components: events, Subscription: &Subscription{}}, {ID: "tasks", Role: "owner", Components: tasks}}
	data := base64.StdEncoding.EncodeToString([]byte("Subject,Start Date\n"))
	for _, c := range []struct {
		method string
		p      obj
	}{
		{"calendar.import", obj{"id": "read", "data": data}}, {"calendar.import", obj{"id": "feed", "data": data}},
		{"calendar.import", obj{"id": "tasks", "data": data}}, {"calendar.import", obj{"id": "gone", "data": data}},
		{"calendar.update", obj{"id": "edit", "name": "Mine"}}, {"calendar.delete", obj{"id": "edit"}}, {"calendar.delete", obj{"id": "gone"}},
		{"event.save", obj{"calendar": "read", "fields": timed("New", 1, 9)}}, {"task.save", obj{"calendar": "edit", "fields": obj{"title": "New"}}},
	} {
		if _, err := try[any](e, c.method, c.p); codeOf(err) != "read_only" {
			t.Errorf("%s %v: %v", c.method, c.p["id"], err)
		}
	}
	if sent != 0 || len(e.state.Outbox) != 0 {
		t.Errorf("%d requests went out, %d changes wait", sent, len(e.state.Outbox))
	}
}
