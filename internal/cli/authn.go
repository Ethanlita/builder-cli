package cli

import (
	"context"
	"errors"

	"github.com/goplus/builder-cli/internal/clierr"
	"github.com/goplus/builder-cli/internal/config"
	"github.com/goplus/builder-cli/internal/credential"
	"github.com/goplus/builder-cli/internal/env"
	"github.com/goplus/builder-cli/internal/lock"
	"github.com/goplus/builder-cli/internal/session"
)

// authenticated is the session a command runs as, with its environment and
// credential.
type authenticated struct {
	Session    config.Session
	Env        env.Environment
	Credential credential.Credential
}

// authenticate chooses the session by the rules of [session.Resolve] and
// loads its credential. A session without a credential is marked expired.
func (a *App) authenticate(ctx context.Context, sessionFlag string) (*authenticated, error) {
	c, err := a.loadConfig()
	if err != nil {
		return nil, err
	}
	proj, err := a.findProject()
	if err != nil {
		return nil, err
	}
	opts := session.Options{Flag: sessionFlag}
	if proj != nil {
		if _, err := projectEnvironment(c, proj); err != nil {
			return nil, err
		}
		opts.ProjectEnv = proj.Environment
	}
	s, err := session.Resolve(c, opts)
	if err != nil {
		return nil, err
	}
	e, ok := c.LookupEnvironment(s.Environment)
	if !ok {
		return nil, clierr.New("environment %s of session %s is not defined", s.Environment, s.Name).
			Run("xb auth logout " + s.Name)
	}
	if s.Expired {
		return nil, session.Expired(s)
	}
	cred, err := a.Store.Load(s.Key(), s.Storage)
	switch {
	case err == nil:
		return &authenticated{Session: *s, Env: e, Credential: cred}, nil
	case errors.Is(err, credential.ErrNotFound):
		return nil, a.expire(ctx, *s, "")
	case errors.Is(err, credential.ErrKeyringUnavailable):
		return nil, (&clierr.Error{
			Code:    clierr.ExitAuth,
			Message: "could not read the credential of " + s.Name + " from the system credential store",
			Err:     err,
		}).Run(session.LoginCommand(s.Environment, s.Method))
	default:
		return nil, clierr.Wrap(err, "could not read the credential of "+s.Name)
	}
}

// expire deletes the credential of s and marks s expired, unless the session
// signed in again with another access token than usedToken in the meantime.
// An empty usedToken expires s regardless. It returns the error to report.
func (a *App) expire(ctx context.Context, s config.Session, usedToken string) error {
	expiredErr := session.Expired(&s)
	key := s.Key()
	l, err := lock.Acquire(ctx, a.Dir.SessionLockFile(key), lock.DefaultTimeout)
	if err != nil {
		return expiredErr
	}
	defer l.Release()

	c, err := a.Dir.Load()
	if err != nil {
		return expiredErr
	}
	cur, ok := c.Session(key)
	if !ok {
		return expiredErr
	}
	if usedToken != "" {
		cred, err := a.Store.Load(key, cur.Storage)
		if err == nil && cred.AccessToken != usedToken {
			return clierr.Auth("the request was rejected, but session %s has signed in again since; retry the command", s.Name)
		}
	}
	_ = a.Store.Delete(key, cur.Storage)
	_ = a.Dir.Update(ctx, func(c *config.Config) error {
		if s, ok := c.Session(key); ok {
			s.Expired = true
		}
		return nil
	})
	return expiredErr
}
