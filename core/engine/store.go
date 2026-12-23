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
	"path/filepath"
	"syscall"
)

// storeMagic names the file format and its version: magic, 12-byte nonce, AES-256-GCM of the JSON state.
// The magic and the file name are authenticated, and the state inside names its server, its account
// and its version, so one account's file never opens as another's. An older copy of the same file,
// put back by someone who can write to this folder, is not noticed: that would take a counter in the
// keyring for every change. The next sync replaces what such a copy shows.
const storeMagic = "KYLCAL1\n"

const storeKeySize = 32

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

// privateFolder makes dir, or checks that it is a real folder of this user, and closes it to others.
func privateFolder(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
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

// load returns the saved state, or nil when there is none.
func (s *store) load() (*State, error) {
	f, err := os.OpenFile(s.path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, errStore
	}
	raw, err := io.ReadAll(f)
	if err != nil {
		return nil, err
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

// save replaces the file atomically, so a crash leaves the old state or the new one.
func (s *store) save(st *State) error {
	plain, err := json.Marshal(st)
	if err != nil {
		return err
	}
	defer clear(plain)
	nonce := make([]byte, s.aead.NonceSize())
	_, _ = rand.Read(nonce)
	out := append([]byte(storeMagic), nonce...)
	out = s.aead.Seal(out, nonce, plain, s.aad())
	f, err := os.CreateTemp(filepath.Dir(s.path), tempName)
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(out); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(f.Name(), s.path); err != nil {
		return err
	}
	return syncFolder(filepath.Dir(s.path))
}

func (s *store) remove() error {
	if err := os.Remove(s.path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return syncFolder(filepath.Dir(s.path))
}
