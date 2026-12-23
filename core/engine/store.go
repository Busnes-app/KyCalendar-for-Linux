package engine

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// storeMagic names the file format: magic, 12-byte nonce, AES-256-GCM of the JSON state. The
// magic and the file name are authenticated, so one account's file never opens as another's.
const storeMagic = "KYLCAL1\n"

const storeKeySize = 32

var errStore = errors.New("the offline copy could not be read")

// store keeps one account's state sealed at rest. Its key lives in the Secret Service.
type store struct {
	path string
	aead cipher.AEAD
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
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &store{path: filepath.Join(dir, storeName(origin, userID)), aead: aead}, nil
}

func (s *store) aad() []byte { return []byte(storeMagic + filepath.Base(s.path)) }

// load returns the saved state, or nil when there is none.
func (s *store) load() (*State, error) {
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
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
	if err := json.Unmarshal(plain, st); err != nil || st.Version != 1 {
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
	f, err := os.CreateTemp(filepath.Dir(s.path), ".store-*")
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
	return os.Rename(f.Name(), s.path)
}

func (s *store) remove() error {
	if err := os.Remove(s.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
