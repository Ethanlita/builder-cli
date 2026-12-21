// Package session implements session naming and the rules that choose the
// session a command uses.
package session

import (
	"strings"

	"github.com/goplus/builder-cli/internal/clierr"
	"github.com/goplus/builder-cli/internal/config"
)

// defaultLoginMethod is the sign-in method suggested when no session tells
// which one to use.
const defaultLoginMethod = config.MethodToken

// LoginCommand returns the command that signs in to environment envName with
// method m, or with the default method if m is empty.
func LoginCommand(envName string, m config.Method) string {
	if m == "" {
		m = defaultLoginMethod
	}
	if m == config.MethodToken {
		return "xb auth login --with-token --env " + envName
	}
	return "xb auth login --env " + envName
}

// Name returns the display name "<username>@<environment>".
func Name(username, envName string) string {
	return username + "@" + envName
}

// FallbackName returns "id:<user ID>@<environment>", the name a session takes
// while another session in its environment has its name. Usernames cannot
// contain ':', so it never equals a name from [Name].
func FallbackName(userID, envName string) string {
	return "id:" + userID + "@" + envName
}

// Rename records that a session's name changed because another session took
// its name.
type Rename struct {
	From, To string
}

// Upsert adds s to c or replaces the session with the same key, and makes it
// the current session. s.Name is set to "<username>@<environment>". Another
// session in the same environment with that name is renamed to
// [FallbackName].
func Upsert(c *config.Config, s config.Session) (config.Session, []Rename) {
	s.Name = Name(s.Username, s.Environment)
	var renames []Rename
	replaced := false
	for i := range c.Sessions {
		other := &c.Sessions[i]
		if other.Key() == s.Key() {
			*other = s
			replaced = true
			continue
		}
		if other.Name == s.Name {
			to := FallbackName(other.UserID, other.Environment)
			renames = append(renames, Rename{From: other.Name, To: to})
			other.Name = to
		}
	}
	if !replaced {
		c.Sessions = append(c.Sessions, s)
	}
	k := s.Key()
	c.CurrentSession = &k
	return s, renames
}

// Options are the inputs of [Resolve].
type Options struct {
	// Flag is the value of --session.
	Flag string
	// ProjectEnv is the environment of the project directory the command
	// runs in, or empty outside a project directory.
	ProjectEnv string
}

// Resolve returns the session a command uses:
//
//  1. the session named by --session, which must belong to the project's
//     environment inside a project directory;
//  2. inside a project directory, the current session if it belongs to the
//     project's environment, else the only session of that environment;
//  3. the current session.
func Resolve(c *config.Config, opts Options) (*config.Session, error) {
	if opts.Flag != "" {
		s, ok := c.SessionByName(opts.Flag)
		if !ok {
			return nil, NotFound(c, opts.Flag)
		}
		if opts.ProjectEnv != "" && s.Environment != opts.ProjectEnv {
			return nil, clierr.Usage("session %s is not in environment %s, which this project belongs to", s.Name, opts.ProjectEnv).
				With(listLine("sessions in "+opts.ProjectEnv, c.SessionNames(opts.ProjectEnv))...)
		}
		return s, nil
	}
	if opts.ProjectEnv != "" {
		if cur, ok := c.Current(); ok && cur.Environment == opts.ProjectEnv {
			return cur, nil
		}
		names := c.SessionNames(opts.ProjectEnv)
		switch len(names) {
		case 0:
			return nil, clierr.Auth("not signed in to environment %s, which this project belongs to", opts.ProjectEnv).
				Run(LoginCommand(opts.ProjectEnv, ""))
		case 1:
			s, _ := c.SessionByName(names[0])
			return s, nil
		default:
			return nil, clierr.Usage("several sessions in environment %s, which this project belongs to", opts.ProjectEnv).
				With(listLine("sessions", names)...).
				Run("xb auth switch <session>")
		}
	}
	if cur, ok := c.Current(); ok {
		return cur, nil
	}
	return nil, NoCurrent(c)
}

// NotFound returns the error for a session name that does not exist.
func NotFound(c *config.Config, name string) *clierr.Error {
	e := clierr.Usage("no session named %s", name)
	names := c.SessionNames("")
	if len(names) == 0 {
		return e.Run(LoginCommand("<name>", ""))
	}
	return e.With(listLine("sessions", names)...)
}

// NoCurrent returns the error for having no current session.
func NoCurrent(c *config.Config) *clierr.Error {
	names := c.SessionNames("")
	if len(names) == 0 {
		return clierr.Auth("not signed in").Run(LoginCommand("<name>", ""))
	}
	return clierr.Auth("no current session").
		With(listLine("sessions", names)...).
		Run("xb auth switch <session>")
}

// Expired returns the error for using an expired session.
func Expired(s *config.Session) *clierr.Error {
	return clierr.Auth("session %s has expired", s.Name).Run(LoginCommand(s.Environment, s.Method))
}

func listLine(label string, names []string) []string {
	if len(names) == 0 {
		return nil
	}
	return []string{label + ": " + strings.Join(names, ", ")}
}
