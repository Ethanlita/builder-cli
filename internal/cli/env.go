package cli

import (
	"fmt"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/goplus/builder-cli/internal/clierr"
	"github.com/goplus/builder-cli/internal/config"
	"github.com/goplus/builder-cli/internal/env"
)

func (a *App) newEnvCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "env",
		Short: "Manage environments",
		Args:  noArgs,
		RunE:  groupRun,
	}
	cmd.AddCommand(a.newEnvAddCmd(), a.newEnvListCmd(), a.newEnvRemoveCmd())
	return cmd
}

func (a *App) newEnvAddCmd() *cobra.Command {
	var apiURL, clientID string
	cmd := &cobra.Command{
		Use:   "add <name> --api-url <url> [--client-id <clientID>]",
		Short: "Add an environment",
		Long: `Add an environment.

The API URL must use https, except for 127.0.0.1, [::1] and localhost.
The client ID is the one the environment assigned to the cli client; it is
only needed to sign in through the browser.`,
		Args: exactArgs(1, "environment name"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.envAdd(cmd, args[0], apiURL, clientID)
		},
	}
	cmd.Flags().StringVar(&apiURL, "api-url", "", "backend address of the environment")
	cmd.Flags().StringVar(&clientID, "client-id", "", "client ID of the cli client in the environment")
	return cmd
}

func (a *App) envAdd(cmd *cobra.Command, name, apiURL, clientID string) error {
	if err := env.ValidateName(name); err != nil {
		return clierr.Usage("%s", err.Error())
	}
	if apiURL == "" {
		return clierr.Usage("--api-url is required").Run("xb env add " + name + " --api-url <url>")
	}
	apiURL, err := env.NormalizeAPIURL(apiURL)
	if err != nil {
		return clierr.Usage("%s", err.Error())
	}
	added := config.Environment{Name: name, APIURL: apiURL, ClientID: clientID}
	changed := false
	err = a.Dir.Update(cmd.Context(), func(c *config.Config) error {
		if e, ok := c.LookupEnvironment(name); ok {
			if e.Builtin {
				return clierr.New("environment %s is built in", name)
			}
			if e.APIURL == added.APIURL && e.ClientID == added.ClientID {
				return nil
			}
			return clierr.New("environment %s already exists with a different API URL or client ID", name).
				Run("xb env remove " + name)
		}
		c.Environments = append(c.Environments, added)
		changed = true
		return nil
	})
	if err != nil {
		return err
	}
	if changed {
		fmt.Fprintf(a.Out, "Added environment %s\n", name)
	} else {
		fmt.Fprintf(a.Out, "Environment %s already exists\n", name)
	}
	return nil
}

type envListJSON struct {
	Environments []envJSON `json:"environments"`
}

type envJSON struct {
	Name     string   `json:"name"`
	APIURL   string   `json:"apiURL"`
	Builtin  bool     `json:"builtin"`
	Sessions []string `json:"sessions"`
}

func (a *App) newEnvListCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "list [--json]",
		Short: "List environments and their sessions",
		Args:  exactArgs(0, ""),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.loadConfig()
			if err != nil {
				return err
			}
			var out envListJSON
			for _, e := range c.AllEnvironments() {
				sessions := c.SessionNames(e.Name)
				if sessions == nil {
					sessions = []string{}
				}
				out.Environments = append(out.Environments, envJSON{Name: e.Name, APIURL: e.APIURL, Builtin: e.Builtin, Sessions: sessions})
			}
			if asJSON {
				return a.printJSON(out)
			}
			tw := tabwriter.NewWriter(a.Out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "NAME\tAPI URL\tBUILTIN\tSESSIONS")
			for _, e := range out.Environments {
				builtin := "no"
				if e.Builtin {
					builtin = "yes"
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", e.Name, e.APIURL, builtin, strings.Join(e.Sessions, ", "))
			}
			return tw.Flush()
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return cmd
}

func (a *App) newEnvRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "remove <name>",
		Short: "Remove an environment you added",
		Args:  exactArgs(1, "environment name"),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			err := a.Dir.Update(cmd.Context(), func(c *config.Config) error {
				e, ok := c.LookupEnvironment(name)
				if !ok {
					return unknownEnvironment(c, name)
				}
				if e.Builtin {
					return clierr.New("environment %s is built in and cannot be removed", name)
				}
				if sessions := c.SessionNames(name); len(sessions) > 0 {
					return clierr.New("environment %s has sessions", name).
						With("sessions: " + strings.Join(sessions, ", ")).
						Run("xb auth logout <session>")
				}
				c.Environments = slices.DeleteFunc(c.Environments, func(e config.Environment) bool { return e.Name == name })
				return nil
			})
			if err != nil {
				return err
			}
			fmt.Fprintf(a.Out, "Removed environment %s\n", name)
			return nil
		},
	}
}
