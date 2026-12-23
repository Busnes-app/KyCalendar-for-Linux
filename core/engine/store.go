package engine

import (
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
	"strconv"
	"syscall"
	"time"
)

// storeMagic names the file format and its version: magic, 12-byte nonce, AES-256-GCM of the JSON state.
// The magic and the file name are authenticated, and the state inside names its server, its account
// and its version, so one account's file never opens as another's. An older copy of the same file,
// put back by someone who can write to this folder, is not noticed: that would take a counter in the
// keyring for every change. The next sync replaces what such a copy shows.
const storeMagic = "KYLCAL1\n"

const storeKeySize = 32

// maxStore bounds the file, in memory too: all that one sync may read, with room for unsent work.
var maxStore int64 = 160 << 20 // smaller in tests

// errStore: the file is there and is no copy this key opens. Any other error may pass by itself.
var errStore = errors.New("the offline copy could not be read")

// store keeps one account's state sealed at rest. Its key lives in the Secret Service.
type store struct {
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
	// What a crash left half written.
	if left, err := filepath.Glob(filepath.Join(dir, tempName)); err == nil {
		for _, f := range left {
			_ = os.Remove(f)
		}
	}
	return &store{path: filepath.Join(dir, storeName(origin, userID)), origin: origin, user: userID, aead: aead}, nil
}

const tempName = ".store-*"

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

// lockFolder takes dir for this process, for as long as the answer stays open. busy: another copy of the
// app has it. The lock is on the folder itself, so it leaves no file and ends with the process.
func lockFolder(dir string) (held *os.File, busy bool, err error) {
	if err := privateFolder(dir); err != nil {
		return nil, false, err
	}
	d, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, false, err
	}
	if err := syscall.Flock(int(d.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		d.Close()
		return nil, errors.Is(err, syscall.EWOULDBLOCK), err
	}
	return d, false, nil
}

// syncFolder makes a file's new name, or its removal, last through a power cut.
func syncFolder(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = d.Sync()
	if cerr := d.Close(); err == nil {
		err = cerr
	}
	return err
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
	if len(raw) < n || string(raw[:len(storeMagic)]) != storeMagic {
		return nil, errStore
	}
	plain, err := s.aead.Open(nil, raw[len(storeMagic):n], raw[n:], s.aad())
	if err != nil {
		return nil, errStore
	}
	defer clear(plain)
	st := newState()
	if err := json.Unmarshal(plain, st); err != nil || st.Version != 1 || st.Origin != s.origin || st.UserID != s.user {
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
		if st, err = s.load(); err == nil || errors.Is(err, errStore) {
			break
		}
	}
	return st, err
}

const asideMark = ".unread-"

// setAside gives a copy that does not open a name of its own, so that nothing is written over it.
func (s *store) setAside(now time.Time) error {
	name := s.path + asideMark + now.UTC().Format("20060102-150405")
	for i := 1; ; i++ {
		to := name
		if i > 1 {
			to += "-" + strconv.Itoa(i)
		}
		if _, err := os.Lstat(to); errors.Is(err, os.ErrNotExist) {
			if err := os.Rename(s.path, to); err != nil {
				return err
			}
			return syncFolder(filepath.Dir(s.path))
		} else if err != nil {
			return err
		}
	}
}

// aside lists this account's copies that did not open.
func (s *store) aside() []string {
	list, _ := filepath.Glob(s.path + asideMark + "*") // it fails for a bad pattern only
	return list
}

// save replaces the file atomically, so a crash leaves the old state or the new one. It answers nil only
// when the new one is on the disk.
func (s *store) save(st *State) error {
	plain, err := json.Marshal(st)
	if err != nil {
		return err
	}
	defer clear(plain)
	if int64(len(plain)) > maxStore-1024 { // it would never open again
		return fmt.Errorf("the offline copy is too large")
	}
	nonce := make([]byte, s.aead.NonceSize())
	_, _ = rand.Read(nonce)
	out := append([]byte(storeMagic), nonce...)
	return replaceFile(s.path, s.aead.Seal(out, nonce, plain, s.aad()))
}

// replaceFile puts data in path's place in one step, and answers nil only when it is on the disk.
func replaceFile(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), tempName)
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	return syncFolder(filepath.Dir(path))
}

func (s *store) remove() error { return removeFiles(s.path) }

// removeAll removes the copies that did not open too.
func (s *store) removeAll() error { return removeFiles(append(s.aside(), s.path)...) }

// removeFiles removes them all, or says that it did not.
func removeFiles(paths ...string) error {
	var failed error
	for _, path := range paths {
		if err := os.Remove(path); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			failed = err
			continue
		}
		if err := syncFolder(filepath.Dir(path)); err != nil {
			failed = err
		}
	}
	return failed
}

// leavingFile is there while an account is being left, until its secret is gone from the keyring too: a
// sign-out cut short goes on at the next start instead of signing the person in again.
const leavingFile = "leaving"

func isLeaving(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, leavingFile))
	return err == nil
}

func setLeaving(dir string, on bool) error {
	path := filepath.Join(dir, leavingFile)
	if !on {
		return removeFiles(path)
	}
	if err := replaceFile(path, []byte("1\n")); err != nil {
		return err
	}
	if !isLeaving(dir) {
		return fmt.Errorf("the note is not there")
	}
	return nil
}

// everyCopy lists the copies of every account in dir.
func everyCopy(dir string) []string {
	list, _ := filepath.Glob(filepath.Join(dir, "*.store*"))
	return list
}
