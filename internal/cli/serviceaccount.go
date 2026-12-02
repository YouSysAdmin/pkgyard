package cli

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/yousysadmin/pkgyard/internal/apiclient"
	"github.com/yousysadmin/pkgyard/internal/cli/usage"
)

// serviceAccount is a project's account for automation, as the server answers it.
type serviceAccount struct {
	ID          string                 `json:"id"`
	ProjectID   string                 `json:"project_id"`
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	RoleID      string                 `json:"role_id"`
	Role        string                 `json:"role"`
	CreatedBy   string                 `json:"created_by"`
	CreatedAt   time.Time              `json:"created_at"`
	Tokens      []*serviceAccountToken `json:"tokens"`
}

// serviceAccountToken is one live token of a service account, the secret never included.
type serviceAccountToken struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	CreatedBy  string     `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
}

func newServiceAccountCmd(f *remoteFlags) *cobra.Command {
	cmd := usage.Parent("service-account", "Manage the service accounts of the current project (owners and administrators)")
	cmd.Aliases = []string{"sa"}
	cmd.Long = `A service account acts in one project with one of its roles, through a
token, never a password: what CI runs pkgyard push with. It cannot
sign, release a signed change, or manage members, roles and service
accounts, whatever its role holds.

  PKGYARD_SERVER=https://pkgyard.example.com PKGYARD_TOKEN=pkgyard_sa_... pkgyard push --repo stable ./dist/*.deb`

	cmd.AddCommand(
		newServiceAccountListCmd(f),
		newServiceAccountCreateCmd(f),
		newServiceAccountSetCmd(f),
		deletion("delete <name>", "Delete a service account and revoke its tokens", 1,
			func(_ context.Context, args []string) (*apiclient.Client, string, error) {
				c, base, err := serviceAccountsBase(f)

				return c, base + "/" + url.PathEscape(args[0]), err
			}, nil),
		newServiceTokenCmd(f),
	)

	return cmd
}

func newServiceAccountListCmd(f *remoteFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the service accounts and their tokens",
		Args:  usage.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, base, err := serviceAccountsBase(f)
			if err != nil {
				return err
			}

			accounts, err := listServiceAccounts(cmd.Context(), c, base)
			if err != nil {
				return err
			}

			if f.asJSON {
				return printJSON(cmd.OutOrStdout(), accounts)
			}

			rows := make([][]string, 0, len(accounts))
			for _, a := range accounts {
				names := make([]string, 0, len(a.Tokens))
				for _, t := range a.Tokens {
					names = append(names, t.Name+" (expires "+ago(t.ExpiresAt)+")")
				}

				rows = append(rows, []string{a.Name, cmp.Or(a.Role, "-"), cmp.Or(strings.Join(names, ","), "-"), cmp.Or(a.Description, "-")})
			}

			table(cmd.OutOrStdout(), []string{"NAME", "ROLE", "TOKENS", "DESCRIPTION"}, rows)

			return nil
		},
	}
}

func newServiceAccountCreateCmd(f *remoteFlags) *cobra.Command {
	var role, description string
	create := &cobra.Command{
		Use:     "create <name>",
		Short:   "Create a service account with one of the project's roles",
		Example: "  pkgyard project sa create ci --role publishers --description \"pushes packages from CI\"",
		Args:    exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if role == "" {
				return usage.Errorf("--role is required")
			}

			c, base, err := serviceAccountsBase(f)
			if err != nil {
				return err
			}

			body := map[string]any{"name": args[0], "description": description, "role": role}
			a, err := get[*serviceAccount](cmd.Context(), c, "POST", base, body, "service_account")
			if err != nil {
				return err
			}

			return printServiceAccount(cmd, f.asJSON, a)
		},
	}
	create.Flags().StringVar(&role, "role", "", "role name or id in the project")
	create.Flags().StringVar(&description, "description", "", "what the account is for")

	return create
}

func newServiceAccountSetCmd(f *remoteFlags) *cobra.Command {
	var role, description string

	set := &cobra.Command{
		Use:   "set <name>",
		Short: "Change a service account's role or description",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{}
			if cmd.Flags().Changed("role") {
				body["role"] = role
			}

			if cmd.Flags().Changed("description") {
				body["description"] = description
			}

			if len(body) == 0 {
				return usage.Errorf("nothing to change")
			}

			c, base, err := serviceAccountsBase(f)
			if err != nil {
				return err
			}

			a, err := get[*serviceAccount](cmd.Context(), c, "PATCH", base+"/"+url.PathEscape(args[0]), body, "service_account")
			if err != nil {
				return err
			}

			return printServiceAccount(cmd, f.asJSON, a)
		},
	}
	set.Flags().StringVar(&role, "role", "", "new role, name or id")
	set.Flags().StringVar(&description, "description", "", "new description")

	return set
}

func newServiceTokenCmd(f *remoteFlags) *cobra.Command {
	cmd := usage.Parent("token", "Create and revoke the tokens of a service account")

	cmd.AddCommand(
		newServiceTokenCreateCmd(f),
		deletion("revoke <account> <token>", "Revoke a token of a service account, by name or id", 2,
			func(ctx context.Context, args []string) (*apiclient.Client, string, error) {
				c, base, err := serviceAccountsBase(f)
				if err != nil {
					return nil, "", err
				}

				id, err := serviceTokenRef(ctx, c, base, args[0], args[1])

				return c, base + "/" + url.PathEscape(args[0]) + "/tokens/" + url.PathEscape(id), err
			}, nil),
	)

	return cmd
}

func newServiceTokenCreateCmd(f *remoteFlags) *cobra.Command {
	var name string
	var days int
	create := &cobra.Command{
		Use:     "create <account>",
		Short:   "Create a token and print its secret once",
		Example: "  pkgyard project sa token create ci --name github-actions --days 30",
		Args:    exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if name == "" {
				return usage.Errorf("--name is required")
			}

			body := map[string]any{"name": name}
			if cmd.Flags().Changed("days") {
				if days <= 0 {
					return usage.Errorf("--days is a whole number of days above 0, every token expires")
				}

				body["expires_in_days"] = days
			}

			c, base, err := serviceAccountsBase(f)
			if err != nil {
				return err
			}

			var out struct {
				Token  *serviceAccountToken `json:"token"`
				Secret string               `json:"secret"`
			}
			if err := c.Do(cmd.Context(), "POST", base+"/"+url.PathEscape(args[0])+"/tokens", body, &out); err != nil {
				return err
			}

			if f.asJSON {
				return printJSON(cmd.OutOrStdout(), out)
			}

			expires := "-"
			if out.Token != nil && out.Token.ExpiresAt != nil {
				expires = out.Token.ExpiresAt.Local().Format("2006-01-02 15:04")
			}

			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "token %s created, expires %s. The secret is shown once:\n\n  %s\n\n"+
				"Keep it in the CI secret store as PKGYARD_TOKEN, with PKGYARD_SERVER naming this server.\n", name, expires, out.Secret)

			return nil
		},
	}
	create.Flags().StringVar(&name, "name", "", "what the token is for, such as the CI system using it")
	create.Flags().IntVar(&days, "days", 90, "days until it expires, at most the server's auth.service_token_max_days")

	return create
}

// serviceAccountsBase is the client and the path of the current project's service accounts. The server takes the
// project by id or name, so what the operator gave goes as it is.
func serviceAccountsBase(f *remoteFlags) (*apiclient.Client, string, error) {
	c, err := f.client()
	if err != nil {
		return nil, "", err
	}

	if c.Project == "" {
		return nil, "", usage.Errorf("no project: pass --project, set PKGYARD_PROJECT or run pkgyard project use")
	}

	return c, "/api/v1/projects/" + url.PathEscape(c.Project) + "/service-accounts", nil
}

func listServiceAccounts(ctx context.Context, c *apiclient.Client, base string) ([]*serviceAccount, error) {
	return get[[]*serviceAccount](ctx, c, "GET", base, nil, "service_accounts")
}

// serviceTokenRef finds a token of the account by name or id among the live ones.
func serviceTokenRef(ctx context.Context, c *apiclient.Client, base, account, ref string) (string, error) {
	accounts, err := listServiceAccounts(ctx, c, base)
	if err != nil {
		return "", err
	}

	a, err := pickServiceAccount(accounts, account)
	if err != nil {
		return "", err
	}

	return pick("token", ref, a.Tokens, func(t *serviceAccountToken) string { return t.ID },
		func(t *serviceAccountToken) bool { return t.ID == ref || t.Name == ref },
		func(t *serviceAccountToken) string { return t.Name })
}

// pickServiceAccount is the account ref names among those listed, by id or name.
func pickServiceAccount(accounts []*serviceAccount, ref string) (*serviceAccount, error) {
	return pickItem("service account", ref, accounts, func(a *serviceAccount) string { return a.ID },
		func(a *serviceAccount) bool { return a.ID == ref || a.Name == ref },
		func(a *serviceAccount) string { return a.Name })
}

func printServiceAccount(cmd *cobra.Command, asJSON bool, a *serviceAccount) error {
	if asJSON || a == nil {
		return printJSON(cmd.OutOrStdout(), a)
	}

	printLine(cmd.OutOrStdout(), "%s  %s  %s\n", a.Name, cmp.Or(a.Role, "-"), cmp.Or(a.Description, "-"))

	return nil
}
