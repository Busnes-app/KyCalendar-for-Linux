package engine

import (
	"bytes"
	"os"
	"testing"
)

func TestStoreIsSealedAndBound(t *testing.T) {
	const origin = "https://cal.example"
	dir, key := t.TempDir(), newStoreKey()
	open := func(user string, key []byte) *store {
		s, err := openStore(dir, origin, user, key)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open("u1", key)
	if st, err := s.load(); st != nil || err != nil {
		t.Fatalf("before the first save: %v %v", st, err)
	}
	st := newState()
	st.Username, st.Events = "sam", []Event{{UID: "1", CalendarID: "c", Title: "MARKER"}}
	if err := s.save(st); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("MARKER")) || bytes.Contains(raw, []byte("sam")) {
		t.Fatal("the store is readable")
	}
	if info, _ := os.Stat(s.path); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode())
	}
	if again, err := open("u1", key).load(); err != nil || len(again.Events) != 1 {
		t.Fatalf("the store did not reopen: %v", err)
	}
	if _, err := open("u1", newStoreKey()).load(); err != errStore {
		t.Fatalf("another key read the store: %v", err)
	}
	other := open("u2", key)
	if err := os.WriteFile(other.path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := other.load(); err != errStore {
		t.Fatalf("another account's file opened: %v", err)
	}
	raw[len(raw)-1] ^= 1
	_ = os.WriteFile(s.path, raw, 0o600)
	if _, err := s.load(); err != errStore {
		t.Fatalf("a changed file opened: %v", err)
	}
	if _, err := openStore(dir, origin, "u1", key[:16]); err == nil {
		t.Fatal("a short key was taken")
	}
	if err := s.remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.path); !os.IsNotExist(err) {
		t.Fatal("the file is still there")
	}
}
