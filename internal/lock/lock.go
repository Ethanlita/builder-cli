// Package lock provides exclusive locks between xb processes, backed by the
// operating system's file locks (flock, LockFileEx). A lock is released when
// its holder exits.
package lock

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"

	"github.com/goplus/builder-cli/internal/fsutil"
)

// DefaultTimeout is how long [Acquire] waits for a lock by default.
const DefaultTimeout = 30 * time.Second

const retryDelay = 50 * time.Millisecond

// ErrTimeout is returned when a lock is not acquired in time.
var ErrTimeout = errors.New("timed out waiting for lock")

// Lock is a held lock.
type Lock struct {
	f *flock.Flock
}

// Acquire takes the exclusive lock on the file at path, creating the file and
// its directory if needed. It waits at most timeout.
func Acquire(ctx context.Context, path string, timeout time.Duration) (*Lock, error) {
	if err := fsutil.MkdirPrivate(filepath.Dir(path)); err != nil {
		return nil, err
	}
	f := flock.New(path, flock.SetPermissions(0o600))
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ok, err := f.TryLockContext(ctx, retryDelay)
	if ok {
		return &Lock{f: f}, nil
	}
	if err == nil || errors.Is(err, context.DeadlineExceeded) {
		return nil, fmt.Errorf("%w %s", ErrTimeout, path)
	}
	return nil, err
}

// Release releases the lock.
func (l *Lock) Release() error {
	return l.f.Close()
}
