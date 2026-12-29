package engine

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// storeMagic names the file format and its version: magic, 12-byte nonce, AES-256-GCM of the JSON state.
// The magic and the file name are authenticated, and the state inside names its server, its account
// and its version, so one account's file never opens as another's. An older copy of the same file,
// put back by someone who can write to this folder or by restoring a backup, is not noticed: that would
// take a counter in the keyring for every change (SECURITY.md).
const storeMagic = "KYLCAL1\n"

// stateVersion is the format of the state inside. A higher one was written by a newer version of the app.
const stateVersion = 1

const storeKeySize = 32

// maxStore bounds the file, in memory too: all that one sync may read, with room for unsent work.
var maxStore int64 = 160 << 20 // smaller in tests

// errStore: the file is there and is no copy this key opens. Any other error may pass by itself.
var errStore = errors.New("the offline copy could not be read")

// errNewer: a newer version of the app wrote it. It is whole, and this version leaves it alone.
var errNewer = errors.New("a newer version wrote the offline copy")

// disk makes one change on the disk. Every change goes through here, so that tests can make each one fail
// before it, after it, or end the process there.
var disk = func(step, path string, do func() error) error { return do() }

// store keeps one account's state sealed at rest. Its key lives in the Secret Service.
type store struct {
	in     *folder // the folder this process has locked; nil in tests of the file alone
	path   string
	origin string
	user   string
	aead   cipher.AEAD
}

func storeName(origin, userID string) string {
	sum := sha256.Sum256([]byte(origin + "\n" + userID))
	return hex.EncodeToString(sum[:16]) + ".store"
}

func newStoreKey() []byte {
	key := make([]byte, storeKeySize)
	_, _ = rand.Read(key) // crypto/rand.Read never fails: it crashes the program instead
	return key
}

func openStore(dir, origin, userID string, key []byte) (*store, error) {
	if len(key) != storeKeySize {
		return nil, errStore
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if err := privateFolder(dir); err != nil {
		return nil, err
	}
	return &store{path: filepath.Join(dir, storeName(origin, userID)), origin: origin, user: userID, aead: aead}, nil
}

// tempName is a file on its way to another name. Between two writes there is none, but for what a crash left.
const tempName = ".store-*"

func halfWritten(dir string) []string {
	list, _ := filepath.Glob(filepath.Join(dir, tempName)) // it fails for a bad pattern only
	return list
}

// ownGroup reports whether a group holds this user only, as distributions that give everyone a group of
// their own name do.
var ownGroup = func(gid uint32) bool {
	me, err := user.Current()
	if err != nil || int(gid) != os.Getgid() {
		return false
	}
	g, err := user.LookupGroupId(strconv.Itoa(int(gid)))
	return err == nil && g.Name == me.Username
}

// safeAbove checks that nobody else can put another folder in dir's place: every folder above it is
// this user's or the system's, and closed to others or sticky.
func safeAbove(dir string) error {
	const nobody = 65534 // the system's own folders, as a sandbox shows them
	for d := filepath.Dir(dir); ; d = filepath.Dir(d) {
		info, err := os.Stat(d)
		if err != nil {
			return err
		}
		owner, ok := info.Sys().(*syscall.Stat_t)
		if !ok || int(owner.Uid) != os.Geteuid() && owner.Uid != 0 && owner.Uid != nobody {
			return fmt.Errorf("%s belongs to somebody else", d)
		}
		mode := info.Mode()
		if mode&os.ModeSticky == 0 && (mode.Perm()&0o002 != 0 || mode.Perm()&0o020 != 0 && !ownGroup(owner.Gid)) {
			return fmt.Errorf("others may write to %s", d)
		}
		if d == filepath.Dir(d) {
			return nil
		}
	}
}

// privateFolder makes dir, or checks that it is a real folder of this user, and closes it to others.
func privateFolder(dir string) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := safeAbove(dir); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if owner, ok := info.Sys().(*syscall.Stat_t); !info.IsDir() || !ok || int(owner.Uid) != os.Geteuid() {
		return fmt.Errorf("%s is not a folder of this user", dir)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return os.Chmod(dir, 0o700)
	}
	return nil
}

// folder is the app's data folder, taken for this process until release.
type folder struct {
	dir  string
	held *os.File // the folder itself
	lock *os.File // a file outside it, for the case that another folder takes its place; may be nil
}

// takeFolder takes dir for this process. busy: another copy of the app has it. The lock on the folder itself
// leaves no file and ends with the process. A folder can be replaced, and the lock would go with it, so
// there is a second one at beside, when that is given: a file of this app in a place that stays.
func takeFolder(dir, beside string) (f *folder, busy bool, err error) {
	if err := privateFolder(dir); err != nil {
		return nil, false, err
	}
	f = &folder{dir: dir}
	defer func() {
		if err != nil {
			f.release()
			f = nil
		}
	}()
	if beside != "" {
		if f.lock, err = os.OpenFile(beside, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600); err != nil {
			return f, false, err
		}
		if err = syscall.Flock(int(f.lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			return f, errors.Is(err, syscall.EWOULDBLOCK), err
		}
	}
	if f.held, err = os.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0); err != nil {
		return f, false, err
	}
	if err = syscall.Flock(int(f.held.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return f, errors.Is(err, syscall.EWOULDBLOCK), err
	}
	if err = f.inPlace(); err != nil {
		return f, false, err
	}
	for _, left := range halfWritten(dir) {
		_, _ = removeFile(left) // what stays is tried again at the next start
	}
	return f, false, nil
}

func (f *folder) release() {
	for _, held := range []*os.File{f.held, f.lock} {
		if held != nil {
			held.Close()
		}
	}
}

// inPlace checks that the path still leads to the folder this process has locked. In another one a second
// copy of the app could be at work.
func (f *folder) inPlace() error {
	mine, err := f.held.Stat()
	if err != nil {
		return err
	}
	now, err := os.Lstat(f.dir)
	if err != nil {
		return err
	}
	if !os.SameFile(mine, now) {
		return fmt.Errorf("another folder is in the place of %s", f.dir)
	}
	return nil
}

// syncFolder makes a file's new name, or its removal, last through a power cut.
func syncFolder(dir string) error {
	return disk("sync folder", dir, func() error {
		d, err := os.Open(dir)
		if err != nil {
			return err
		}
		return errors.Join(d.Sync(), d.Close())
	})
}

// here checks the folder before anything in it is changed.
func (s *store) here() error {
	if s.in == nil {
		return nil
	}
	return s.in.inPlace()
}

func (s *store) aad() []byte { return []byte(storeMagic + filepath.Base(s.path)) }

// readFile is the file's bytes. Tests make it fail.
var readFile = func(f *os.File) ([]byte, error) { return io.ReadAll(io.LimitReader(f, maxStore+1)) }

// load returns the saved state, or nil when there is none. It changes nothing on the disk.
func (s *store) load() (*State, error) {
	f, err := os.OpenFile(s.path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if errors.Is(err, syscall.ELOOP) { // a link in its place
		return nil, errStore
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxStore {
		return nil, errStore
	}
	raw, err := readFile(f)
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxStore {
		return nil, errStore
	}
	n := len(storeMagic) + s.aead.NonceSize()
	if format, found := bytes.CutPrefix(raw, []byte("KYLCAL")); found && len(raw) >= len(storeMagic) && format[0] > '1' && format[0] <= '9' && format[1] == '\n' {
		return nil, errNewer
	}
	if len(raw) < n || string(raw[:len(storeMagic)]) != storeMagic {
		return nil, errStore
	}
	plain, err := s.aead.Open(nil, raw[len(storeMagic):n], raw[n:], s.aad())
	if err != nil {
		return nil, errStore
	}
	defer clear(plain)
	// The version first: a newer format may not fit this one's shape.
	var format struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(plain, &format); err == nil && format.Version > stateVersion {
		return nil, errNewer
	}
	st := newState()
	if err := json.Unmarshal(plain, st); err != nil || st.Version != stateVersion || st.Origin != s.origin || st.UserID != s.user {
		return nil, errStore
	}
	if st.Hidden == nil {
		st.Hidden = map[string]bool{}
	}
	return st, nil
}

// loadPatiently is load, tried again while the disk gives an error that may pass.
func (s *store) loadPatiently() (st *State, err error) {
	for try := range 3 {
		time.Sleep(time.Duration(try) * 200 * time.Millisecond)
		if st, err = s.load(); err == nil || errors.Is(err, errStore) || errors.Is(err, errNewer) {
			break
		}
	}
	return st, err
}

const asideMark = ".unread-"

// setAside gives a copy that does not open a name of its own, so that nothing is written over it. It answers
// nil only when that is on the disk.
func (s *store) setAside(now time.Time) error {
	if err := s.here(); err != nil {
		return err
	}
	name := s.path + asideMark + now.UTC().Format("20060102-150405")
	for i := 1; ; i++ {
		to := name
		if i > 1 {
			to += "-" + strconv.Itoa(i)
		}
		if _, err := os.Lstat(to); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if _, err := move(s.path, to); err != nil {
			return err
		}
		return nil
	}
}

// move gives a file another name. placed: it has it, also when the disk then reported an error.
func move(from, to string) (placed bool, err error) {
	what, err := os.Lstat(from)
	if err != nil {
		return false, err
	}
	if err := disk("rename", to, func() error { return os.Rename(from, to) }); err != nil {
		// A disk can do it and say no.
		if now, lerr := os.Lstat(to); lerr != nil || !os.SameFile(what, now) {
			return false, err
		}
	}
	return true, syncFolder(filepath.Dir(to))
}

// aside lists this account's copies that did not open.
func (s *store) aside() []string {
	list, _ := filepath.Glob(s.path + asideMark + "*") // it fails for a bad pattern only
	return list
}

// save replaces the file in one step, so a crash leaves the old state or the new one. placed: the new one is
// there. An error with it means that the disk may still go back to the old one, after a power cut.
func (s *store) save(st *State) (placed bool, err error) {
	if err := s.here(); err != nil {
		return false, err
	}
	plain, err := json.Marshal(st)
	if err != nil {
		return false, err
	}
	defer clear(plain)
	if int64(len(plain)) > maxStore-1024 { // it would never open again
		return false, fmt.Errorf("the offline copy is too large")
	}
	nonce := make([]byte, s.aead.NonceSize())
	_, _ = rand.Read(nonce)
	out := append([]byte(storeMagic), nonce...)
	return replaceFile(s.path, s.aead.Seal(out, nonce, plain, s.aad()))
}

// check looks at the disk after it reported an error: the folder can be made last, and the copy opens.
func (s *store) check() error {
	if err := s.here(); err != nil {
		return err
	}
	if err := syncFolder(filepath.Dir(s.path)); err != nil {
		return err
	}
	st, err := s.load()
	if err == nil && st == nil {
		err = os.ErrNotExist
	}
	return err
}

// replaceFile puts data in path's place in one step. placed: it is there, also when err says that the disk
// may not keep it.
func replaceFile(path string, data []byte) (placed bool, err error) {
	var f *os.File
	if err := disk("create", path, func() (err error) { f, err = os.CreateTemp(filepath.Dir(path), tempName); return err }); err != nil {
		if f != nil {
			f.Close()
		}
		return false, err
	}
	defer func() {
		if !placed {
			_ = disk("remove", f.Name(), func() error { return os.Remove(f.Name()) })
		}
	}()
	err = disk("write", path, func() error { _, err := f.Write(data); return err })
	if err == nil {
		err = disk("sync", path, f.Sync)
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return false, err
	}
	return move(f.Name(), path)
}

// removeFile deletes one file. gone: it is not there any more. An error with it means that the disk may bring
// it back, after a power cut.
func removeFile(path string) (gone bool, err error) {
	err = disk("remove", path, func() error { return os.Remove(path) })
	if err != nil {
		if _, lerr := os.Lstat(path); !errors.Is(lerr, os.ErrNotExist) {
			return false, err
		}
		if errors.Is(err, os.ErrNotExist) {
			return true, nil
		}
	}
	return true, syncFolder(filepath.Dir(path))
}

// permitMark ends the name of the file that lets a copy open before the server was asked. It is there after
// the server's yes and goes, before anything else, when the server ends the session. A permission instead of a
// ban: when it is missing or cannot be read, the server is asked first.
const permitMark = ".ok"

func (s *store) allow() error {
	if s.allowed() {
		return nil
	}
	if err := s.here(); err != nil {
		return err
	}
	_, err := replaceFile(s.path+permitMark, []byte("1\n"))
	return err
}

// allowed: the permission is there, and it could be taken away again.
func (s *store) allowed() bool {
	raw, err := os.ReadFile(s.path + permitMark)
	return err == nil && string(raw) == "1\n" && syscall.Access(filepath.Dir(s.path), 2) == nil
}

// forbid takes the permission away, and answers nil only when that is on the disk.
func (s *store) forbid() error {
	if err := s.here(); err != nil {
		return err
	}
	path := s.path + permitMark
	gone, err := removeFile(path)
	if gone {
		return err
	}
	return disk("write", path, func() error { // the file may let itself be emptied where the folder does not
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return err
		}
		return errors.Join(f.Sync(), f.Close())
	})
}

// removeCopies deletes everything of the accounts that were left. Of those that did not arrive the copies put
// aside stay: nobody has been told of them yet. What may refuse comes first and the copy with the unsent work
// last, so that nothing of that is lost when the answer is no. gone: all of it is. An error with it means that
// the disk may bring some of it back.
func removeCopies(dir string, left, arriving []string) (gone bool, err error) {
	paths := halfWritten(dir) // it can hold a whole copy
	for _, name := range left {
		aside, _ := filepath.Glob(filepath.Join(dir, name) + asideMark + "*")
		paths = append(paths, aside...)
	}
	names := slices.Concat(left, arriving)
	for _, name := range names {
		paths = append(paths, filepath.Join(dir, name)+permitMark)
	}
	for _, name := range names {
		paths = append(paths, filepath.Join(dir, name))
	}
	for _, path := range paths {
		gone, e := removeFile(path)
		if !gone {
			return false, e
		}
		err = errors.Join(err, e)
	}
	return true, err
}

// leavingFile is there while an account is being left, until its secret is gone from the keyring too, and
// while one is arriving, until the keyring has its secret. It names the sessions, one on each line. The next
// start signs a session out that is named here, whatever the keyring says, and no other.
const leavingFile = "leaving"

// arrivingMark ends the line of a session that has not arrived.
const arrivingMark = " new"

var leavingLine = regexp.MustCompile(`^[0-9a-f]{32} [0-9a-f]{32}\.store( new)?$`)

// nameOf is a session's line in the note. It gives the session away to nobody.
func nameOf(s *Session) string {
	sum := sha256.Sum256([]byte("leaving\n" + s.Origin + "\n" + s.UserID + "\n" + s.Cookie))
	return hex.EncodeToString(sum[:16]) + " " + storeName(s.Origin, s.UserID)
}

// readLeaving answers the note's lines. there: there is a note. known: every line of it is understood.
func readLeaving(dir string) (lines []string, there, known bool) {
	raw, err := os.ReadFile(filepath.Join(dir, leavingFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, true
	}
	if err != nil {
		return nil, true, false
	}
	known = true
	for line := range strings.Lines(string(raw)) {
		if line = strings.TrimSuffix(line, "\n"); leavingLine.MatchString(line) {
			lines = append(lines, line)
		} else {
			known = false
		}
	}
	return lines, true, known && len(lines) > 0
}

// writeLeaving makes the note say exactly this. placed: it does. An error with it means that the disk may go
// back to the note before. No lines: no note, and first everything that was deleted before is made last.
func writeLeaving(dir string, lines []string) (placed bool, err error) {
	path := filepath.Join(dir, leavingFile)
	if len(lines) == 0 {
		if err := syncFolder(dir); err != nil {
			return false, err
		}
		return removeFile(path)
	}
	lines = slices.Compact(slices.Sorted(slices.Values(lines)))
	return replaceFile(path, []byte(strings.Join(lines, "\n")+"\n"))
}

// storesOf are the names of the copies the note is about.
func storesOf(lines []string) (left, arriving []string) {
	for _, line := range lines {
		_, name, _ := strings.Cut(line, " ")
		if name, new := strings.CutSuffix(name, arrivingMark); new {
			arriving = append(arriving, name)
		} else {
			left = append(left, name)
		}
	}
	return left, arriving
}
