package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/goplus/builder-cli/internal/api"
	"github.com/goplus/builder-cli/internal/clierr"
)

// newAPICmd returns "xb api", which sends a GET request to the backend as the
// chosen session and prints the response body.
//
// It is hidden and temporary: it exists only to exercise sessions until xb has
// real commands that need authentication, and will be removed then.
func (a *App) newAPICmd() *cobra.Command {
	var sessionName string
	cmd := &cobra.Command{
		Use:    "api <path>",
		Short:  "Send a GET request to the backend",
		Hidden: true,
		Args:   exactArgs(1, "path"),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := args[0]
			if len(path) == 0 || path[0] != '/' {
				return clierr.Usage("path %q must start with /", path)
			}
			ctx := cmd.Context()
			auth, err := a.authenticate(ctx, sessionName)
			if err != nil {
				return err
			}
			token := auth.Credential.AccessToken
			resp, err := a.apiClient(auth.Env, token).Get(ctx, path)
			if api.IsUnauthorized(err) {
				return a.expire(ctx, auth.Session, token)
			}
			if resp != nil {
				a.Out.Write(resp.Body)
				if len(resp.Body) > 0 && resp.Body[len(resp.Body)-1] != '\n' {
					fmt.Fprintln(a.Out)
				}
			}
			if err != nil {
				return clierr.Wrap(err, "GET "+path)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&sessionName, "session", "", "session to use")
	return cmd
}
