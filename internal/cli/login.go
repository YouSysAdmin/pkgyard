package cli

import (
	"bufio"
	"cmp"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/yousysadmin/pkgyard/internal/apiclient"
	"github.com/yousysadmin/pkgyard/internal/cli/prompt"
	"github.com/yousysadmin/pkgyard/internal/cli/usage"
)

func newLoginCmd() *cobra.Command {
	var server, token string
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Sign in to a server with a token made in the console",
		Long: `Login takes a token, never a password. Make one in the console, Your
account, Sign in the CLI, after signing in there with every factor the
account has. Without --token it is asked for without echo, --token -
reads it from standard input. The session is saved for the other
commands and ends when it is signed out in the console or with pkgyard
logout.`,
		Example: `  pkgyard login --server https://pkgyard.example.com
  pkgyard login --server https://pkgyard.example.com --token - < token.txt`,
		Args: usage.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			server = cmp.Or(server, os.Getenv("PKGYARD_SERVER"))

			if server == "" {
				return usage.Errorf("--server is required")
			}

			server = strings.TrimRight(server, "/")
			in := bufio.NewReader(cmd.InOrStdin())
			switch token {
			case "":
				p, err := prompt.ReadSecret(cmd, in, "token from the console, Your account, Sign in the CLI: ")
				if err != nil {
					return err
				}

				token = p
			case "-":
				line, err := in.ReadString('\n')
				if err != nil && line == "" {
					return err
				}

				token = line
			}

			token = strings.TrimSpace(token)
			if token == "" {
				return usage.Errorf("no token given")
			}

			var me struct {
				User struct {
					Email string `json:"email"`
				} `json:"user"`
			}
			if err := apiclient.New(server, token).Do(cmd.Context(), "GET", "/app/api/auth/me", nil, &me); err != nil {
				return fmt.Errorf("the token was refused: %w", err)
			}

			creds, err := apiclient.LoadCredentials()
			if err != nil {
				return err
			}

			saved := apiclient.SavedSession{Token: token, Email: me.User.Email}

			// The same account signing in again stays in its project.
			if prev, ok := creds.Servers[server]; ok && prev.Email == saved.Email {
				saved.Project = prev.Project
			}

			creds.Servers[server] = saved
			creds.Default = server
			if err := creds.Save(); err != nil {
				return err
			}

			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "signed in to %s as %s\n", server, me.User.Email)

			return nil
		},
	}
	cmd.Flags().StringVar(&server, "server", "", "server URL, e.g. http://localhost:3000")
	cmd.Flags().StringVar(&token, "token", "", "the token made in the console, - reads it from stdin, asked for when absent")

	return cmd
}

func newLogoutCmd() *cobra.Command {
	var f remoteFlags
	cmd := &cobra.Command{
		Use:   "logout",
		Short: "End the saved session",
		Args:  usage.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// The server is told when it can be, the saved session goes either way, an expired one included.
			if c, err := f.client(); err == nil {
				if err := c.Do(cmd.Context(), "POST", "/app/api/auth/logout", nil, nil); err != nil {
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "server did not end the session: %v\n", err)
				}
			}

			server := cmp.Or(f.server, os.Getenv("PKGYARD_SERVER"))

			_, err := apiclient.Forget(server)

			return err
		},
	}
	f.bind(cmd)

	return cmd
}
