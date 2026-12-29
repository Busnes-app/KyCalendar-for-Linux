package engine

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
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
	st.Origin, st.UserID = origin, "u1"
	st.Username, st.Events = "sam", []Event{{UID: "1", CalendarID: "c", Title: "MARKER"}}
	if _, err := s.save(st); err != nil {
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
	if _, err := removeFile(s.path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.path); !os.IsNotExist(err) {
		t.Fatal("the file is still there")
	}
}

// The copy names its account inside too: one sealed for somebody else does not open under this name.
func TestStoreNamesItsAccount(t *testing.T) {
	s, err := openStore(t.TempDir(), "https://cal.example", "u1", newStoreKey())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		origin, user string
		version      int
		opens        bool
	}{{"https://cal.example", "u1", 1, true}, {"https://cal.example", "u2", 1, false}, {"https://other.example", "u1", 1, false}, {"https://cal.example", "u1", 2, false}} {
		st := newState()
		st.Origin, st.UserID, st.Version = c.origin, c.user, c.version
		if _, err := s.save(st); err != nil {
			t.Fatal(err)
		}
		if _, err := s.load(); (err == nil) != c.opens {
			t.Errorf("%+v: %v", c, err)
		}
	}
}

func TestStoreFolderIsPrivate(t *testing.T) {
	key, base := newStoreKey(), t.TempDir()
	open := func(dir string) (*store, error) { return openStore(dir, "https://cal.example", "u1", key) }

	wide := filepath.Join(base, "wide")
	if err := os.Mkdir(wide, 0o777); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(wide, 0o777)
	half := filepath.Join(wide, ".store-123")
	_ = os.WriteFile(half, []byte("x"), 0o600)
	taken, _, err := takeFolder(wide, "")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.release()
	s, err := open(wide)
	if err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(wide); info.Mode().Perm() != 0o700 {
		t.Errorf("others may still enter: %v", info.Mode())
	}
	if _, err := os.Lstat(half); !os.IsNotExist(err) {
		t.Error("a file a crash left half written is still there")
	}

	link := filepath.Join(base, "link")
	_ = os.Symlink(wide, link)
	if _, err := open(link); err == nil {
		t.Error("a link to a folder was taken")
	}
	file := filepath.Join(base, "file")
	_ = os.WriteFile(file, nil, 0o600)
	if _, err := open(file); err == nil {
		t.Error("a file was taken for a folder")
	}

	// A link or a pipe in the copy's place is not followed and does not block.
	st := newState()
	st.Origin, st.UserID = "https://cal.example", "u1"
	if _, err := s.save(st); err != nil {
		t.Fatal(err)
	}
	elsewhere := filepath.Join(base, "elsewhere")
	if err := os.Rename(s.path, elsewhere); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink(elsewhere, s.path)
	if _, err := s.load(); err == nil {
		t.Error("a link was followed")
	}
	if _, err := s.save(st); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Lstat(s.path); !info.Mode().IsRegular() {
		t.Error("saving wrote through a link")
	}
	_ = os.Remove(s.path)
	_ = syscall.Mkfifo(s.path, 0o600)
	if held, err := os.OpenFile(s.path, os.O_RDWR, 0); err != nil { // a writer, so that a read would wait
		t.Fatal(err)
	} else {
		defer held.Close()
	}
	if _, err := s.load(); err == nil {
		t.Error("a pipe was read")
	}
}

func TestAFailedDeletionIsReported(t *testing.T) {
	s, err := openStore(t.TempDir(), "https://cal.example", "u1", newStoreKey())
	if err != nil {
		t.Fatal(err)
	}
	if gone, err := removeFile(s.path); !gone || err != nil {
		t.Errorf("nothing to delete: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(s.path, "in the way"), 0o700); err != nil {
		t.Fatal(err)
	}
	if gone, err := removeFile(s.path); gone || err == nil {
		t.Error("the file is still there and nobody was told")
	}
}

// small lowers the size limit: the real one takes gigabytes of memory to reach.
func small(t *testing.T) {
	was := maxStore
	maxStore = 1 << 20
	t.Cleanup(func() { maxStore = was })
}

// What is larger than the app would read again is not written.
func TestASaveThatWouldNotOpenIsRefused(t *testing.T) {
	small(t)
	s, err := openStore(t.TempDir(), "https://cal.example", "u1", newStoreKey())
	if err != nil {
		t.Fatal(err)
	}
	st := newState()
	st.Username = strings.Repeat("x", int(maxStore))
	if placed, err := s.save(st); placed || err == nil {
		t.Error("it was written")
	}
	// And such a file is not even read.
	if err := errors.Join(os.WriteFile(s.path, nil, 0o600), os.Truncate(s.path, maxStore+1)); err != nil {
		t.Fatal(err)
	}
	was := readFile
	defer func() { readFile = was }()
	readFile = func(*os.File) ([]byte, error) { t.Error("it was read"); return nil, nil }
	if _, err := s.load(); !errors.Is(err, errStore) {
		t.Errorf("it opens: %v", err)
	}
}

func TestAFolderOthersCanReplaceIsRefused(t *testing.T) {
	base := t.TempDir()
	// Whoever may write above the folder could put another one in its place.
	for mode, fine := range map[os.FileMode]bool{0o755: true, 0o775: false, 0o757: false, 0o777 | os.ModeSticky: true} {
		above := filepath.Join(base, mode.String())
		if err := errors.Join(os.Mkdir(above, 0o700), os.Chmod(above, mode)); err != nil {
			t.Fatal(err)
		}
		mine := ownGroup
		ownGroup = func(uint32) bool { return false }
		_, _, err := takeFolder(filepath.Join(above, "x", "data"), "")
		ownGroup = mine
		if (err == nil) != fine {
			t.Errorf("%v above: %v", mode, err)
		}
	}
}

// A copy that does not open gets a name of its own, also the second one in the same second.
func TestAnUnreadableCopyIsPutAside(t *testing.T) {
	s, err := openStore(t.TempDir(), "https://cal.example", "u1", newStoreKey())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, text := range []string{"one", "two"} {
		if err := os.WriteFile(s.path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.load(); !errors.Is(err, errStore) {
			t.Fatalf("it opens: %v", err)
		}
		if err := s.setAside(now); err != nil {
			t.Fatal(err)
		}
	}
	var held []string
	for _, f := range s.aside() {
		raw, _ := os.ReadFile(f)
		held = append(held, string(raw))
	}
	slices.Sort(held)
	if !slices.Equal(held, []string{"one", "two"}) {
		t.Errorf("put aside: %v", held)
	}
	if gone, err := removeCopies(filepath.Dir(s.path), []string{filepath.Base(s.path)}, nil); !gone || err != nil || len(s.aside()) != 0 {
		t.Errorf("signing out: %v, left %v", err, s.aside())
	}
}
