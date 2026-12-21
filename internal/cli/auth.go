package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/goplus/builder-cli/internal/api"
	"github.com/goplus/builder-cli/internal/clierr"
	"github.com/goplus/builder-cli/internal/config"
	"github.com/goplus/builder-cli/internal/credential"
	"github.com/goplus/builder-cli/internal/env"
	"github.com/goplus/builder-cli/internal/lock"
	"github.com/goplus/builder-cli/internal/project"
	"github.com/goplus/builder-cli/internal/session"
)

func (a *App) newAuthCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "auth",
		Short: "Sign in, switch sessions and sign out",
		Args:  noArgs,
		RunE:  groupRun,
	}
	cmd.AddCommand(a.newAuthLoginCmd(), a.newAuthStatusCmd(), a.newAuthSwitchCmd(), a.newAuthLogoutCmd())
	return cmd
}

func (a *App) newAuthLoginCmd() *cobra.Command {
	var envName string
	var withToken bool
	cmd := &cobra.Command{
		Use:   "login --with-token [--env <name>]",
		Short: "Sign in and make the new session current",
		Long: `Sign in and make the new session current.

With --with-token, xb signs in with an access token issued by an account
administrator. In a terminal, xb asks for the environment (unless --env is
given) and the token. Otherwise it reads the token from the first line of
standard input without prompting.

Without --env and outside a terminal, xb uses the environment of the project
directory, else the environment of the current session.`,
		Args: exactArgs(0, ""),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !withToken {
				return clierr.New("signing in through the browser is not available yet").
					Run("xb auth login --with-token --env <name>")
			}
			return a.loginWithToken(cmd.Context(), envName)
		},
	}
	cmd.Flags().StringVar(&envName, "env", "", "environment to sign in to")
	cmd.Flags().BoolVar(&withToken, "with-token", false, "sign in with an access token")
	return cmd
}

func (a *App) loginWithToken(ctx context.Context, envName string) error {
	c, err := a.loadConfig()
	if err != nil {
		return err
	}
	interactive := a.StdinIsTerminal()
	var e env.Environment
	switch {
	case envName != "":
		var ok bool
		if e, ok = c.LookupEnvironment(envName); !ok {
			return unknownEnvironment(c, envName)
		}
	case interactive:
		if e, err = a.promptEnvironment(c); err != nil {
			return err
		}
	default:
		if e, err = a.inferEnvironment(c); err != nil {
			return err
		}
	}

	token, err := a.readToken(interactive)
	if err != nil {
		return err
	}

	user, err := a.apiClient(e, token).GetUser(ctx)
	if err != nil {
		if api.IsUnauthorized(err) {
			return clierr.Auth("environment %s rejected the token", e.Name).Run("xb auth login --with-token --env " + e.Name)
		}
		return clierr.Wrap(err, "could not get the user of the token from "+e.Name)
	}

	key := config.SessionKey{Environment: e.Name, UserID: user.ID}
	l, err := lock.Acquire(ctx, a.Dir.SessionLockFile(key), lock.DefaultTimeout)
	if err != nil {
		return err
	}
	defer l.Release()

	c, err = a.loadConfig()
	if err != nil {
		return err
	}
	if err := checkEnvironmentUnchanged(c, e); err != nil {
		return err
	}
	var oldStorage config.Storage
	var oldCred *credential.Credential
	if old, ok := c.Session(key); ok {
		oldStorage = old.Storage
		if cred, err := a.Store.Load(key, old.Storage); err == nil {
			oldCred = &cred
		}
	}

	res, err := a.Store.Save(key, credential.Credential{APIURL: e.APIURL, AccessToken: token})
	if err != nil {
		return clierr.Wrap(err, "could not save the credential")
	}
	if res.KeyringErr != nil {
		fmt.Fprintf(a.Err, "warning: could not use the system credential store (%v); the credential is saved in a file under %s\n", res.KeyringErr, a.Store.Dir)
	}

	var s config.Session
	var renames []session.Rename
	err = a.Dir.Update(ctx, func(c *config.Config) error {
		if err := checkEnvironmentUnchanged(c, e); err != nil {
			return err
		}
		s, renames = session.Upsert(c, config.Session{
			Environment: e.Name,
			UserID:      user.ID,
			Username:    user.Username,
			Method:      config.MethodToken,
			Storage:     res.Storage,
		})
		return nil
	})
	if err != nil {
		// Put back what the session had before, or remove the new credential.
		var rollbackErr error
		if oldCred != nil && oldStorage == res.Storage {
			rollbackErr = a.Store.Put(key, *oldCred, oldStorage)
		} else {
			rollbackErr = a.Store.Delete(key, res.Storage)
		}
		if rollbackErr != nil {
			fmt.Fprintf(a.Err, "warning: could not undo saving the credential: %v\n", rollbackErr)
		}
		var ce *clierr.Error
		if errors.As(err, &ce) {
			return err
		}
		return clierr.Wrap(err, "could not save the session")
	}
	if oldStorage != "" && oldStorage != res.Storage {
		if err := a.Store.Delete(key, oldStorage); err != nil {
			fmt.Fprintf(a.Err, "warning: could not delete the previous credential of %s: %v\n", s.Name, err)
		}
	}
	for _, r := range renames {
		fmt.Fprintf(a.Err, "Session %s is now shown as %s until it signs in again\n", r.From, r.To)
	}
	fmt.Fprintf(a.Out, "Signed in as %s\n", s.Name)
	return nil
}

// checkEnvironmentUnchanged reports an error if environment e is no longer
// defined in c with the same API URL.
func checkEnvironmentUnchanged(c *config.Config, e env.Environment) error {
	cur, ok := c.LookupEnvironment(e.Name)
	if !ok || cur.APIURL != e.APIURL {
		return clierr.New("environment %s was removed or changed while signing in", e.Name).
			Run(session.LoginCommand(e.Name, config.MethodToken))
	}
	return nil
}

// promptEnvironment asks the user to choose among the known environments.
func (a *App) promptEnvironment(c *config.Config) (env.Environment, error) {
	envs := c.AllEnvironments()
	fmt.Fprintln(a.Err, "Environments:")
	tw := tabwriter.NewWriter(a.Err, 0, 0, 2, ' ', 0)
	for i, e := range envs {
		fmt.Fprintf(tw, "  %d. %s\t%s\n", i+1, e.Name, e.APIURL)
	}
	tw.Flush()
	r := a.stdinReader()
	for {
		fmt.Fprintf(a.Err, "Choose an environment [1-%d]: ", len(envs))
		line, err := r.ReadString('\n')
		answer := strings.TrimSpace(line)
		if answer != "" {
			if n, convErr := strconv.Atoi(answer); convErr == nil && n >= 1 && n <= len(envs) {
				return envs[n-1], nil
			}
			for _, e := range envs {
				if e.Name == answer {
					return e, nil
				}
			}
			fmt.Fprintf(a.Err, "No environment %q.\n", answer)
		}
		if err != nil {
			fmt.Fprintln(a.Err)
			return env.Environment{}, clierr.Usage("no environment chosen").Run("xb auth login --with-token --env <name>")
		}
	}
}

// inferEnvironment returns the environment of the project directory, else of
// the current session.
func (a *App) inferEnvironment(c *config.Config) (env.Environment, error) {
	proj, err := a.findProject()
	if err != nil {
		return env.Environment{}, err
	}
	if proj != nil {
		return projectEnvironment(c, proj)
	}
	if cur, ok := c.Current(); ok {
		if e, ok := c.LookupEnvironment(cur.Environment); ok {
			return e, nil
		}
	}
	return env.Environment{}, clierr.Usage("--env is required").
		With("available environments: " + strings.Join(env.Names(c.AllEnvironments()), ", ")).
		Run("xb auth login --with-token --env <name>")
}

func (a *App) readToken(interactive bool) (string, error) {
	var token string
	if interactive {
		fmt.Fprint(a.Err, "Paste the access token: ")
		b, err := a.ReadPassword()
		fmt.Fprintln(a.Err)
		if err != nil {
			return "", clierr.Wrap(err, "could not read the token")
		}
		token = string(b)
	} else {
		line, err := a.stdinReader().ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", clierr.Wrap(err, "could not read the token from standard input")
		}
		token = line
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return "", clierr.Usage("no token given; xb reads the token from the first line of standard input")
	}
	return token, nil
}

func (a *App) findProject() (*project.Project, error) {
	wd, err := a.Getwd()
	if err != nil {
		return nil, err
	}
	proj, err := project.Find(wd)
	if err != nil {
		return nil, clierr.Wrap(err, "could not read the project configuration")
	}
	return proj, nil
}

func projectEnvironment(c *config.Config, proj *project.Project) (env.Environment, error) {
	e, ok := c.LookupEnvironment(proj.Environment)
	if !ok {
		return env.Environment{}, clierr.New("this project belongs to environment %s, which is not defined", proj.Environment).
			With("available environments: " + strings.Join(env.Names(c.AllEnvironments()), ", ")).
			Run("xb env add " + proj.Environment + " --api-url <url>")
	}
	return e, nil
}

type statusJSON struct {
	Sessions []sessionJSON `json:"sessions"`
}

type sessionJSON struct {
	Name        string `json:"name"`
	Environment string `json:"environment"`
	APIURL      string `json:"apiURL"`
	UserID      string `json:"userID"`
	Username    string `json:"username"`
	Method      string `json:"method"`
	Current     bool   `json:"current"`
	SignedIn    bool   `json:"signedIn"`
	Storage     string `json:"storage"`
}

func (a *App) newAuthStatusCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "status [--json]",
		Short: "List sessions",
		Long: `List sessions.

It reads only the local configuration: it does not check credentials or
access the network.`,
		Args: exactArgs(0, ""),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.loadConfig()
			if err != nil {
				return err
			}
			out := statusJSON{Sessions: []sessionJSON{}}
			cur, _ := c.Current()
			for _, s := range c.Sessions {
				e, _ := c.LookupEnvironment(s.Environment)
				out.Sessions = append(out.Sessions, sessionJSON{
					Name:        s.Name,
					Environment: s.Environment,
					APIURL:      e.APIURL,
					UserID:      s.UserID,
					Username:    s.Username,
					Method:      string(s.Method),
					Current:     cur != nil && cur.Key() == s.Key(),
					SignedIn:    !s.Expired,
					Storage:     string(s.Storage),
				})
			}
			if asJSON {
				return a.printJSON(out)
			}
			if len(out.Sessions) == 0 {
				fmt.Fprintln(a.Out, "Not signed in")
				return nil
			}
			tw := tabwriter.NewWriter(a.Out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "  NAME\tENVIRONMENT\tUSERNAME\tMETHOD\tSTORAGE\tSTATUS")
			for _, s := range out.Sessions {
				mark, status := " ", "signed in"
				if s.Current {
					mark = "*"
				}
				if !s.SignedIn {
					status = "expired"
				}
				fmt.Fprintf(tw, "%s %s\t%s\t%s\t%s\t%s\t%s\n", mark, s.Name, s.Environment, s.Username, s.Method, s.Storage, status)
			}
			return tw.Flush()
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return cmd
}

func (a *App) newAuthSwitchCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "switch <session>",
		Short: "Make a session current",
		Args:  exactArgs(1, "session name"),
		RunE: func(cmd *cobra.Command, args []string) error {
			var s config.Session
			err := a.Dir.Update(cmd.Context(), func(c *config.Config) error {
				found, ok := c.SessionByName(args[0])
				if !ok {
					return session.NotFound(c, args[0])
				}
				s = *found
				k := s.Key()
				c.CurrentSession = &k
				return nil
			})
			if err != nil {
				return err
			}
			fmt.Fprintf(a.Out, "Switched to %s\n", s.Name)
			if s.Expired {
				clierr.Print(a.Err, session.Expired(&s))
			}
			return nil
		},
	}
}

func (a *App) newAuthLogoutCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "logout [<session>]",
		Short: "Sign out of a session, by default the current one",
		Long: `Sign out of a session, by default the current one.

It deletes the session and its local credential. A token is not revoked;
an account administrator can revoke it in the admin console.`,
		Args: maxArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := ""
			if len(args) == 1 {
				name = args[0]
			}
			return a.logout(cmd.Context(), name)
		},
	}
}

func (a *App) logout(ctx context.Context, name string) error {
	c, err := a.loadConfig()
	if err != nil {
		return err
	}
	var s *config.Session
	if name != "" {
		var ok bool
		if s, ok = c.SessionByName(name); !ok {
			return session.NotFound(c, name)
		}
	} else {
		var ok bool
		if s, ok = c.Current(); !ok {
			return session.NoCurrent(c)
		}
	}
	key, display := s.Key(), s.Name

	l, err := lock.Acquire(ctx, a.Dir.SessionLockFile(key), lock.DefaultTimeout)
	if err != nil {
		return err
	}
	defer l.Release()

	if c, err = a.loadConfig(); err != nil {
		return err
	}
	s, ok := c.Session(key)
	if !ok {
		return session.NotFound(c, display)
	}
	removed := *s
	if err := a.Store.DeleteAll(key, removed.Storage); err != nil {
		return clierr.Wrap(err, "could not delete the credential of "+removed.Name)
	}
	if err := a.Dir.Update(ctx, func(c *config.Config) error {
		c.RemoveSession(key)
		return nil
	}); err != nil {
		return clierr.Wrap(err, "could not remove the session")
	}
	fmt.Fprintf(a.Out, "Signed out of %s\n", removed.Name)
	if removed.Method == config.MethodToken {
		fmt.Fprintln(a.Err, "The token was not revoked; an account administrator can revoke it in the admin console")
	}
	return nil
}
