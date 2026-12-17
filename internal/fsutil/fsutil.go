// Package fsutil provides file operations for files that only the current
// user may access.
package fsutil

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// MkdirPrivate creates dir and its missing parents. dir itself is made
// accessible only to the current user.
func MkdirPrivate(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return restrictToOwner(dir, true)
}

// WriteFileAtomic replaces path with data. It writes a temporary file in the
// same directory, readable and writable only by the current user, and renames
// it over path.
func WriteFileAtomic(path string, data []byte) (err error) {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(tmp)
		}
	}()
	if err = restrictToOwner(tmp, false); err != nil {
		return err
	}
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// RemoveIfExists removes path and reports no error if it does not exist.
func RemoveIfExists(path string) error {
	err := os.Remove(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
