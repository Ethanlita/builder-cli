package credential

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/goplus/builder-cli/internal/config"
)

// fakeKeyring is an in-memory credential store whose calls can be made to
// fail or block.
type fakeKeyring struct {
	mu      sync.Mutex
	items   map[string]string
	err     error
	blockCh chan struct{}
}

func newFakeKeyring() *fakeKeyring { return &fakeKeyring{items: map[string]string{}} }

func (k *fakeKeyring) wait() error {
	if k.blockCh != nil {
		<-k.blockCh
	}
	return k.err
}

func (k *fakeKeyring) Set(service, user, secret string) error {
	if err := k.wait(); err != nil {
		return err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.items[service+"/"+user] = secret
	return nil
}

func (k *fakeKeyring) Get(service, user string) (string, error) {
	if err := k.wait(); err != nil {
		return "", err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	s, ok := k.items[service+"/"+user]
	if !ok {
		return "", ErrNotFound
	}
	return s, nil
}

func (k *fakeKeyring) Delete(service, user string) error {
	if err := k.wait(); err != nil {
		return err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if _, ok := k.items[service+"/"+user]; !ok {
		return ErrNotFound
	}
	delete(k.items, service+"/"+user)
	return nil
}

var key = config.SessionKey{Environment: "staging", UserID: "42"}

func newStore(t *testing.T, kr Keyring) *Store {
	return &Store{Dir: filepath.Join(t.TempDir(), "credentials"), Service: Service, Keyring: kr, KeyringTimeout: time.Second}
}

func TestKeychain(t *testing.T) {
	kr := newFakeKeyring()
	s := newStore(t, kr)
	res, err := s.Save(key, Credential{AccessToken: "t1"})
	if err != nil || res.Storage != config.StorageKeychain || res.KeyringErr != nil {
		t.Fatalf("Save = %+v, %v", res, err)
	}
	if _, ok := kr.items["xb/42@staging"]; !ok {
		t.Fatalf("keyring items = %v", kr.items)
	}
	c, err := s.Load(key, config.StorageKeychain)
	if err != nil || c.AccessToken != "t1" {
		t.Fatalf("Load = %+v, %v", c, err)
	}
	if err := s.Delete(key, config.StorageKeychain); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(key, config.StorageKeychain); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Load after Delete = %v", err)
	}
	if err := s.Delete(key, config.StorageKeychain); err != nil {
		t.Fatalf("Delete of missing credential = %v", err)
	}
	if _, err := os.Stat(s.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("credentials directory created: %v", err)
	}
}

func TestFallbackToFile(t *testing.T) {
	kr := newFakeKeyring()
	kr.err = errors.New("no D-Bus session")
	s := newStore(t, kr)
	exp := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	want := Credential{AccessToken: "t1", AccessTokenExpiresAt: &exp, RefreshToken: "r1"}
	res, err := s.Save(key, want)
	if err != nil || res.Storage != config.StorageFile || res.KeyringErr == nil {
		t.Fatalf("Save = %+v, %v", res, err)
	}
	path := filepath.Join(s.Dir, "42@staging")
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(path)
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("file mode = %v, %v", fi.Mode(), err)
		}
		di, err := os.Stat(s.Dir)
		if err != nil || di.Mode().Perm() != 0o700 {
			t.Fatalf("dir mode = %v, %v", di.Mode(), err)
		}
	}
	got, err := s.Load(key, config.StorageFile)
	if err != nil || got.AccessToken != want.AccessToken || got.RefreshToken != want.RefreshToken || !got.AccessTokenExpiresAt.Equal(exp) {
		t.Fatalf("Load = %+v, %v", got, err)
	}

	// Replacing the file leaves no temporary files behind.
	if _, err := s.Save(key, Credential{AccessToken: "t2"}); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(s.Dir)
	if len(entries) != 1 {
		t.Fatalf("entries = %v", entries)
	}
	if got, _ := s.Load(key, config.StorageFile); got.AccessToken != "t2" {
		t.Fatalf("Load = %+v", got)
	}

	if err := s.Delete(key, config.StorageFile); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(key, config.StorageFile); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Load after Delete = %v", err)
	}
	if err := s.Delete(key, config.StorageFile); err != nil {
		t.Fatalf("Delete of missing file = %v", err)
	}
}

func TestKeyringTimeout(t *testing.T) {
	kr := newFakeKeyring()
	kr.blockCh = make(chan struct{})
	defer close(kr.blockCh)
	s := newStore(t, kr)
	s.KeyringTimeout = 100 * time.Millisecond
	res, err := s.Save(key, Credential{AccessToken: "t1"})
	if err != nil || res.Storage != config.StorageFile {
		t.Fatalf("Save with a hanging keyring = %+v, %v", res, err)
	}
	if _, err := s.Load(key, config.StorageKeychain); !errors.Is(err, ErrKeyringUnavailable) {
		t.Fatalf("Load with a hanging keyring = %v", err)
	}
}

func TestKeyringUnavailableOnLoad(t *testing.T) {
	kr := newFakeKeyring()
	s := newStore(t, kr)
	if _, err := s.Save(key, Credential{AccessToken: "t1"}); err != nil {
		t.Fatal(err)
	}
	kr.err = errors.New("locked")
	if _, err := s.Load(key, config.StorageKeychain); !errors.Is(err, ErrKeyringUnavailable) {
		t.Fatalf("Load = %v", err)
	}
	if err := s.Delete(key, config.StorageKeychain); !errors.Is(err, ErrKeyringUnavailable) {
		t.Fatalf("Delete = %v", err)
	}
}

func TestNewStoreServicePerDirectory(t *testing.T) {
	def, err := config.UserDefaultDir()
	if err != nil {
		t.Skip(err)
	}
	if s := NewStore(def); s.Service != Service {
		t.Fatalf("default directory service = %q", s.Service)
	}
	a, b := NewStore(config.Dir(t.TempDir())), NewStore(config.Dir(t.TempDir()))
	if a.Service == Service || a.Service == b.Service {
		t.Fatalf("services %q and %q", a.Service, b.Service)
	}
}

func TestDeleteAll(t *testing.T) {
	kr := newFakeKeyring()
	s := newStore(t, kr)
	if err := s.Put(key, Credential{AccessToken: "t"}, config.StorageKeychain); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(key, Credential{AccessToken: "t"}, config.StorageFile); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteAll(key, config.StorageFile); err != nil {
		t.Fatal(err)
	}
	if len(kr.items) != 0 {
		t.Fatalf("keyring %v", kr.items)
	}
	if _, err := s.Load(key, config.StorageFile); !errors.Is(err, ErrNotFound) {
		t.Fatalf("file: %v", err)
	}
	// An unreachable keyring does not fail deleting a file credential.
	kr.err = errors.New("no D-Bus")
	if err := s.DeleteAll(key, config.StorageFile); err != nil {
		t.Fatal(err)
	}
}
