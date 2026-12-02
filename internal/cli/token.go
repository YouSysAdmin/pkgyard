package cli

import (
	"cmp"

	"github.com/spf13/cobra"

	"github.com/yousysadmin/pkgyard/internal/cli/usage"
	tokenmodel "github.com/yousysadmin/pkgyard/internal/models/accesstoken"
)

func newTokenCmd() *cobra.Command {
	var f remoteFlags
	cmd := usage.Parent("token", "Manage the access tokens that read the project's repositories and write to them")
	cmd.Long = `An access token is what a machine's apt, dnf, pacman or apk reads a private
repository with, as the password of the repository's URL, and what a CI job
uploads with (--permission write). A token that also deletes, npm unpublish,
gem yank or an image deleted from the registry, is --permission delete.
It works in its project, or in one
repository with --repo, and nowhere else. The secret is shown once.`
	f.bind(cmd)

	cmd.AddCommand(newTokenListCmd(&f), newTokenCreateCmd(&f),
		deleteCmd(&f, "delete", "token", "Revoke a token, it stops working at once", "/api/v1/tokens/", escapedRef))

	return cmd
}

func newTokenListCmd(f *remoteFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the tokens, without their secrets",
		Args:  usage.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			tokens, err := get[[]*tokenmodel.Token](cmd.Context(), c, "GET", "/api/v1/tokens", nil, "tokens")
			if err != nil {
				return err
			}

			if f.asJSON {
				return printJSON(cmd.OutOrStdout(), tokens)
			}

			rows := make([][]string, 0, len(tokens))
			for _, t := range tokens {
				expires := "never"
				if t.ExpiresAt != nil {
					expires = t.ExpiresAt.Local().Format("2006-01-02")
				}

				rows = append(rows, []string{t.Name, string(t.Permission), cmp.Or(t.Repo, "-"), expires, ago(t.LastUsedAt)})
			}

			table(cmd.OutOrStdout(), []string{"NAME", "PERMISSION", "REPO", "EXPIRES", "LAST USED"}, rows)

			return nil
		},
	}
}

func newTokenCreateCmd(f *remoteFlags) *cobra.Command {
	var repo, perm string
	var days int
	cmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Make a token and print its secret, the one time it is shown",
		Example: `  pkgyard token create web-servers
  pkgyard token create github --permission write --repo stable --expires 90`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			var out struct {
				Token  *tokenmodel.Token `json:"token"`
				Secret string            `json:"secret"`
			}
			body := map[string]any{"name": args[0], "permission": perm, "repo": repo, "expires_in_days": days}
			if err := c.Do(cmd.Context(), "POST", "/api/v1/tokens", body, &out); err != nil {
				return err
			}

			if f.asJSON {
				return printJSON(cmd.OutOrStdout(), out)
			}

			printLine(cmd.OutOrStdout(), "%s\n", out.Secret)
			printLine(cmd.ErrOrStderr(), "the secret is shown this once, keep it now\n")

			return nil
		},
	}
	cmd.Flags().StringVar(&perm, "permission", "read", "read, write to upload too, or delete to delete too")
	cmd.Flags().StringVar(&repo, "repo", "", "limit the token to one repository")
	cmd.Flags().IntVar(&days, "expires", 0, "days until it expires, 0 for never")

	return cmd
}
