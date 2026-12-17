// Package cli implements the xb commands.
package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/goplus/builder-cli/internal/api"
	"github.com/goplus/builder-cli/internal/clierr"
	"github.com/goplus/builder-cli/internal/config"
	"github.com/goplus/builder-cli/internal/credential"
	"github.com/goplus/builder-cli/internal/env"
)

// App holds what the commands depend on.
type App struct {
	In  io.Reader
	Out io.Writer
	Err io.Writer

	// StdinIsTerminal reports whether standard input is a terminal.
	StdinIsTerminal func() bool
	// ReadPassword reads a line from the terminal without echo.
	ReadPassword func() ([]byte, error)
	// Getwd returns the working directory.
	Getwd func() (string, error)

	Dir        config.Dir
	Store      *credential.Store
	HTTPClient *http.Client
	Version    string

	stdin *bufio.Reader
}

// NewSystemApp returns an App wired to the process's standard streams, the
// user configuration directory and the system credential store.
func NewSystemApp(version string) (*App, error) {
	dir, err := config.DefaultDir()
	if err != nil {
		return nil, err
	}
	fd := int(os.Stdin.Fd())
	return &App{
		In:              os.Stdin,
		Out:             os.Stdout,
		Err:             os.Stderr,
		StdinIsTerminal: func() bool { return term.IsTerminal(fd) },
		ReadPassword:    func() ([]byte, error) { return term.ReadPassword(fd) },
		Getwd:           os.Getwd,
		Dir:             dir,
		Store:           credential.NewStore(dir),
		HTTPClient:      &http.Client{Timeout: api.DefaultTimeout},
		Version:         version,
	}, nil
}

// Run runs xb with args and returns the exit code.
func Run(ctx context.Context, a *App, args []string) clierr.ExitCode {
	root := a.newRootCmd()
	root.SetArgs(args)
	root.SetIn(a.In)
	root.SetOut(a.Out)
	root.SetErr(a.Err)
	err := root.ExecuteContext(ctx)
	if err == nil {
		return clierr.ExitOK
	}
	var e *clierr.Error
	if !errors.As(err, &e) && strings.HasPrefix(err.Error(), "unknown command") {
		err = clierr.Usage("%s", err.Error()).Run("xb --help")
	}
	clierr.Print(a.Err, err)
	return clierr.Code(err)
}

func (a *App) newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:           "xb",
		Short:         "XBuilder on the command line",
		Version:       a.Version,
		SilenceErrors: true,
		SilenceUsage:  true,
		Args:          noArgs,
		RunE:          groupRun,
	}
	root.CompletionOptions.DisableDefaultCmd = true
	root.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		return clierr.Usage("%s", err.Error()).Run(c.CommandPath() + " --help")
	})
	root.AddCommand(a.newAuthCmd(), a.newEnvCmd(), a.newAPICmd())
	return root
}

// groupRun prints help for a command that only groups subcommands.
func groupRun(c *cobra.Command, args []string) error {
	return c.Help()
}

func noArgs(c *cobra.Command, args []string) error {
	if len(args) > 0 {
		return clierr.Usage("unknown command %q for %q", args[0], c.CommandPath()).Run(c.CommandPath() + " --help")
	}
	return nil
}

func exactArgs(n int, what string) cobra.PositionalArgs {
	return func(c *cobra.Command, args []string) error {
		if len(args) < n {
			return clierr.Usage("missing %s", what).Run(c.CommandPath() + " --help")
		}
		if len(args) > n {
			return clierr.Usage("too many arguments").Run(c.CommandPath() + " --help")
		}
		return nil
	}
}

func maxArgs(n int) cobra.PositionalArgs {
	return func(c *cobra.Command, args []string) error {
		if len(args) > n {
			return clierr.Usage("too many arguments").Run(c.CommandPath() + " --help")
		}
		return nil
	}
}

func (a *App) printJSON(v any) error {
	enc := json.NewEncoder(a.Out)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func (a *App) stdinReader() *bufio.Reader {
	if a.stdin == nil {
		a.stdin = bufio.NewReader(a.In)
	}
	return a.stdin
}

func (a *App) apiClient(e env.Environment, accessToken string) *api.Client {
	return &api.Client{
		BaseURL:     e.APIURL,
		AccessToken: accessToken,
		HTTPClient:  a.HTTPClient,
		UserAgent:   "xb/" + a.Version,
	}
}

func (a *App) loadConfig() (*config.Config, error) {
	c, err := a.Dir.Load()
	if err != nil {
		return nil, clierr.Wrap(err, "could not read the configuration")
	}
	return c, nil
}

// unknownEnvironment returns the error for an environment name that is
// neither built in nor added by the user.
func unknownEnvironment(c *config.Config, name string) *clierr.Error {
	return clierr.Usage("unknown environment %s", name).
		With("available environments: " + strings.Join(env.Names(c.AllEnvironments()), ", ")).
		Run("xb env list")
}
