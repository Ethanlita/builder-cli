// Package credential stores session credentials in the system credential
// store (macOS Keychain, Windows Credential Manager, Linux Secret Service), or
// in files when the store is unavailable.
package credential

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/goplus/builder-cli/internal/config"
	"github.com/goplus/builder-cli/internal/fsutil"
)

// Service is the service name of xb's entries in the system credential store.
const Service = "xb"

// DefaultKeyringTimeout is how long a call to the system credential store
// may take before the store is treated as unavailable.
const DefaultKeyringTimeout = 10 * time.Second

var (
	// ErrNotFound is returned when a session has no stored credential.
	ErrNotFound = errors.New("credential not found")
	// ErrKeyringUnavailable is returned when the system credential store
	// cannot be accessed.
	ErrKeyringUnavailable = errors.New("system credential store is unavailable")
)

// Credential is what a session authenticates with. A session signed in with
// a token has only AccessToken.
type Credential struct {
	AccessToken          string     `json:"accessToken"`
	AccessTokenExpiresAt *time.Time `json:"accessTokenExpiresAt,omitempty"`
	RefreshToken         string     `json:"refreshToken,omitempty"`
}

// Keyring is the system credential store.
type Keyring interface {
	Set(service, user, secret string) error
	Get(service, user string) (string, error)
	Delete(service, user string) error
}

// SystemKeyring is the system credential store of the running platform.
type SystemKeyring struct{}

func (SystemKeyring) Set(service, user, secret string) error {
	return keyring.Set(service, user, secret)
}

func (SystemKeyring) Get(service, user string) (string, error) {
	s, err := keyring.Get(service, user)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrNotFound
	}
	return s, err
}

func (SystemKeyring) Delete(service, user string) error {
	err := keyring.Delete(service, user)
	if errors.Is(err, keyring.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

// Store saves, loads and deletes credentials of sessions.
type Store struct {
	// Dir is the directory of credential files.
	Dir string
	// Keyring is the system credential store.
	Keyring Keyring
	// KeyringTimeout bounds each call to Keyring.
	KeyringTimeout time.Duration
}

// NewStore returns a Store using the system credential store and the
// credential files under d.
func NewStore(d config.Dir) *Store {
	return &Store{Dir: d.CredentialsDir(), Keyring: SystemKeyring{}, KeyringTimeout: DefaultKeyringTimeout}
}

// SaveResult describes where [Store.Save] stored a credential.
type SaveResult struct {
	Storage config.Storage
	// KeyringErr is the error from the system credential store when the
	// credential was stored in a file instead.
	KeyringErr error
}

// Save stores c for session k in the system credential store, or in a file if
// that fails.
func (s *Store) Save(k config.SessionKey, c Credential) (SaveResult, error) {
	data, err := json.Marshal(c)
	if err != nil {
		return SaveResult{}, err
	}
	keyringErr := s.keyring(func() error { return s.Keyring.Set(Service, k.String(), string(data)) })
	if keyringErr == nil {
		return SaveResult{Storage: config.StorageKeychain}, nil
	}
	if err := fsutil.MkdirPrivate(s.Dir); err != nil {
		return SaveResult{}, fmt.Errorf("%w (system credential store: %v)", err, keyringErr)
	}
	if err := fsutil.WriteFileAtomic(s.file(k), data); err != nil {
		return SaveResult{}, fmt.Errorf("%w (system credential store: %v)", err, keyringErr)
	}
	return SaveResult{Storage: config.StorageFile, KeyringErr: keyringErr}, nil
}

// Load reads the credential of session k from storage.
func (s *Store) Load(k config.SessionKey, storage config.Storage) (Credential, error) {
	var data []byte
	switch storage {
	case config.StorageKeychain:
		var secret string
		err := s.keyring(func() (err error) {
			secret, err = s.Keyring.Get(Service, k.String())
			return err
		})
		if errors.Is(err, ErrNotFound) {
			return Credential{}, ErrNotFound
		}
		if err != nil {
			return Credential{}, fmt.Errorf("%w: %w", ErrKeyringUnavailable, err)
		}
		data = []byte(secret)
	case config.StorageFile:
		var err error
		data, err = os.ReadFile(s.file(k))
		if errors.Is(err, fs.ErrNotExist) {
			return Credential{}, ErrNotFound
		}
		if err != nil {
			return Credential{}, err
		}
	default:
		return Credential{}, fmt.Errorf("unknown credential storage %q", storage)
	}
	var c Credential
	if err := json.Unmarshal(data, &c); err != nil {
		return Credential{}, fmt.Errorf("parse credential of %s: %w", k, err)
	}
	if c.AccessToken == "" {
		return Credential{}, ErrNotFound
	}
	return c, nil
}

// Delete removes the credential of session k from storage. A missing
// credential is not an error.
func (s *Store) Delete(k config.SessionKey, storage config.Storage) error {
	switch storage {
	case config.StorageKeychain:
		err := s.keyring(func() error { return s.Keyring.Delete(Service, k.String()) })
		if err == nil || errors.Is(err, ErrNotFound) {
			return nil
		}
		return fmt.Errorf("%w: %w", ErrKeyringUnavailable, err)
	case config.StorageFile:
		return fsutil.RemoveIfExists(s.file(k))
	default:
		return fmt.Errorf("unknown credential storage %q", storage)
	}
}

func (s *Store) file(k config.SessionKey) string {
	return filepath.Join(s.Dir, k.String())
}

func (s *Store) keyring(fn func() error) error {
	if s.KeyringTimeout <= 0 {
		return fn()
	}
	done := make(chan error, 1)
	go func() { done <- fn() }()
	t := time.NewTimer(s.KeyringTimeout)
	defer t.Stop()
	select {
	case err := <-done:
		return err
	case <-t.C:
		return fmt.Errorf("no response within %s", s.KeyringTimeout)
	}
}
