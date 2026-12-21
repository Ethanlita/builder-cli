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
		if cred.APIURL != e.APIURL {
			return nil, clierr.Auth("the credential of session %s was issued by another backend than %s", s.Name, e.APIURL).
				Run(session.LoginCommand(s.Environment, s.Method))
		}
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

// expire deletes the credential of s and marks s expired. usedToken is the
// access token the backend rejected, or empty if the credential was found
// missing. Nothing is changed if the session's credential, read again under
// the session lock, is no longer the one that failed, or cannot be read.
func (a *App) expire(ctx context.Context, s config.Session, usedToken string) error {
	expiredErr := session.Expired(&s)
	retryErr := clierr.Auth("session %s signed in again while this command ran; run the command again", s.Name)
	key := s.Key()
	l, err := lock.Acquire(ctx, a.Dir.SessionLockFile(key), lock.DefaultTimeout)
	if err != nil {
		return clierr.Wrap(err, "could not mark session "+s.Name+" as expired")
	}
	defer l.Release()

	c, err := a.loadConfig()
	if err != nil {
		return err
	}
	cur, ok := c.Session(key)
	if !ok {
		return clierr.Auth("session %s was signed out while this command ran", s.Name)
	}
	if cur.Expired {
		return expiredErr
	}
	cred, err := a.Store.Load(key, cur.Storage)
	switch {
	case err == nil:
		if usedToken == "" || cred.AccessToken != usedToken {
			return retryErr
		}
	case errors.Is(err, credential.ErrNotFound):
		if usedToken != "" && cur.Storage != s.Storage {
			return retryErr
		}
	default:
		return clierr.Wrap(err, "could not read the credential of "+s.Name)
	}
	if err := a.Store.DeleteAll(key, cur.Storage); err != nil {
		return clierr.Wrap(err, "could not delete the credential of "+s.Name)
	}
	if err := a.Dir.Update(ctx, func(c *config.Config) error {
		if s, ok := c.Session(key); ok {
			s.Expired = true
		}
		return nil
	}); err != nil {
		return clierr.Wrap(err, "could not mark session "+s.Name+" as expired")
	}
	return expiredErr
}
