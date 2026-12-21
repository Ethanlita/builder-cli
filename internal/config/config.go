// Package config reads and writes the user configuration of xb: the
// environments the user added, the sessions and the current session.
package config

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/goplus/builder-cli/internal/env"
	"github.com/goplus/builder-cli/internal/fsutil"
	"github.com/goplus/builder-cli/internal/lock"
)

// DirEnv names the environment variable that overrides the configuration
// directory.
const DirEnv = "XB_CONFIG_DIR"

// Method is how a session signed in.
type Method string

const (
	MethodBrowser Method = "browser"
	MethodToken   Method = "token"
)

// Storage is where a session's credential is kept.
type Storage string

const (
	StorageKeychain Storage = "keychain"
	StorageFile     Storage = "file"
)

// Environment is an environment added by the user.
type Environment struct {
	Name     string `json:"name"`
	APIURL   string `json:"apiURL"`
	ClientID string `json:"clientID,omitempty"`
}

// SessionKey identifies a session.
type SessionKey struct {
	Environment string `json:"environment"`
	UserID      string `json:"userID"`
}

// String returns "<user ID>@<environment>", which names the session's
// credential and lock files.
func (k SessionKey) String() string {
	return k.UserID + "@" + k.Environment
}

// Session is an account signed in to an environment.
type Session struct {
	Environment string  `json:"environment"`
	UserID      string  `json:"userID"`
	Name        string  `json:"name"`
	Username    string  `json:"username"`
	Method      Method  `json:"method"`
	Storage     Storage `json:"storage"`
	Expired     bool    `json:"expired,omitempty"`
}

// Key returns the key of s.
func (s Session) Key() SessionKey {
	return SessionKey{Environment: s.Environment, UserID: s.UserID}
}

// Config is the content of xb/config.json.
type Config struct {
	Environments   []Environment `json:"environments,omitempty"`
	Sessions       []Session     `json:"sessions,omitempty"`
	CurrentSession *SessionKey   `json:"currentSession,omitempty"`
}

// UserEnvironments returns the environments added by the user.
func (c *Config) UserEnvironments() []env.Environment {
	envs := make([]env.Environment, len(c.Environments))
	for i, e := range c.Environments {
		envs[i] = env.Environment{Name: e.Name, APIURL: e.APIURL, ClientID: e.ClientID}
	}
	return envs
}

// LookupEnvironment finds a built-in or user-added environment by name.
func (c *Config) LookupEnvironment(name string) (env.Environment, bool) {
	return env.Lookup(c.UserEnvironments(), name)
}

// AllEnvironments returns the built-in environments followed by the
// user-added ones.
func (c *Config) AllEnvironments() []env.Environment {
	return env.All(c.UserEnvironments())
}

// Session returns the session with key k.
func (c *Config) Session(k SessionKey) (*Session, bool) {
	for i := range c.Sessions {
		if c.Sessions[i].Key() == k {
			return &c.Sessions[i], true
		}
	}
	return nil, false
}

// SessionByName returns the session named name.
func (c *Config) SessionByName(name string) (*Session, bool) {
	for i := range c.Sessions {
		if c.Sessions[i].Name == name {
			return &c.Sessions[i], true
		}
	}
	return nil, false
}

// Current returns the current session.
func (c *Config) Current() (*Session, bool) {
	if c.CurrentSession == nil {
		return nil, false
	}
	return c.Session(*c.CurrentSession)
}

// SessionNames returns the names of all sessions, or of the sessions in
// environment envName if it is not empty.
func (c *Config) SessionNames(envName string) []string {
	var names []string
	for _, s := range c.Sessions {
		if envName == "" || s.Environment == envName {
			names = append(names, s.Name)
		}
	}
	return names
}

// RemoveSession removes the session with key k and clears the current
// session if it was k.
func (c *Config) RemoveSession(k SessionKey) {
	sessions := c.Sessions[:0]
	for _, s := range c.Sessions {
		if s.Key() != k {
			sessions = append(sessions, s)
		}
	}
	c.Sessions = sessions
	if c.CurrentSession != nil && *c.CurrentSession == k {
		c.CurrentSession = nil
	}
}

// Dir is the configuration directory of xb.
type Dir string

// DefaultDir returns the directory named by $XB_CONFIG_DIR, or else
// [UserDefaultDir].
func DefaultDir() (Dir, error) {
	if d := os.Getenv(DirEnv); d != "" {
		abs, err := filepath.Abs(d)
		if err != nil {
			return "", err
		}
		return Dir(abs), nil
	}
	return UserDefaultDir()
}

// UserDefaultDir returns xb under the user configuration directory.
func UserDefaultDir() (Dir, error) {
	d, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return Dir(filepath.Join(d, "xb")), nil
}

// ConfigFile returns the path of config.json.
func (d Dir) ConfigFile() string { return filepath.Join(string(d), "config.json") }

// CredentialsDir returns the directory of credential files.
func (d Dir) CredentialsDir() string { return filepath.Join(string(d), "credentials") }

// LocksDir returns the directory of lock files.
func (d Dir) LocksDir() string { return filepath.Join(string(d), "locks") }

// SessionLockFile returns the path of the lock file of session k.
func (d Dir) SessionLockFile(k SessionKey) string {
	return filepath.Join(d.LocksDir(), k.String())
}

func (d Dir) configLockFile() string { return filepath.Join(d.LocksDir(), "config") }

// Load reads config.json. A missing file reads as an empty configuration.
func (d Dir) Load() (*Config, error) {
	data, err := os.ReadFile(d.ConfigFile())
	if errors.Is(err, fs.ErrNotExist) {
		return &Config{}, nil
	}
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("parse %s: %w", d.ConfigFile(), err)
	}
	return &c, nil
}

// Update locks config.json, reads it, calls fn and writes the result back by
// replacing the file. Nothing is written if fn returns an error. fn must not
// access the network.
func (d Dir) Update(ctx context.Context, fn func(*Config) error) error {
	if err := fsutil.MkdirPrivate(string(d)); err != nil {
		return err
	}
	l, err := lock.Acquire(ctx, d.configLockFile(), lock.DefaultTimeout)
	if err != nil {
		return err
	}
	defer l.Release()

	c, err := d.Load()
	if err != nil {
		return err
	}
	if err := fn(c); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(d.ConfigFile(), append(data, '\n'))
}
