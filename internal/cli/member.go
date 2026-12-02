package cli

import (
	"cmp"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/yousysadmin/pkgyard/internal/cli/usage"
	projectmodel "github.com/yousysadmin/pkgyard/internal/models/project"
)

func newMemberCmd(f *remoteFlags) *cobra.Command {
	cmd := usage.Parent("member", "Manage who belongs to the current project")

	cmd.AddCommand(
		newMemberListCmd(f),
		newMemberSetCmd(f),
		deleteCmd(f, "remove", "email", "Remove an account from the project", "/api/v1/project/members/", literalRef),
	)

	return cmd
}

func newMemberListCmd(f *remoteFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the members",
		Args:  usage.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			members, err := get[[]*projectmodel.Member](cmd.Context(), c, "GET", "/api/v1/project/members", nil, "members")
			if err != nil {
				return err
			}

			if f.asJSON {
				return printJSON(cmd.OutOrStdout(), members)
			}

			rows := make([][]string, 0, len(members))
			for _, m := range members {
				rows = append(rows, []string{m.Email, cmp.Or(m.RoleName, "-"), yesNo(m.Owner)})
			}

			table(cmd.OutOrStdout(), []string{"EMAIL", "ROLE", "OWNER"}, rows)

			return nil
		},
	}
}

func newMemberSetCmd(f *remoteFlags) *cobra.Command {
	var role string
	var owner bool
	set := &cobra.Command{
		Use:   "set <email>",
		Short: "Add an account to the project, or change its role",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			body := map[string]any{"role": role, "owner": owner}
			m, err := get[*projectmodel.Member](cmd.Context(), c, "PUT", "/api/v1/project/members/"+args[0], body, "member")
			if err != nil {
				return err
			}

			if f.asJSON {
				return printJSON(cmd.OutOrStdout(), m)
			}

			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s  %s%s\n", m.Email, cmp.Or(m.RoleName, "-"), map[bool]string{true: "  owner"}[m.Owner])

			return nil
		},
	}
	set.Flags().StringVar(&role, "role", "", "role name or id")
	set.Flags().BoolVar(&owner, "owner", false, "an owner holds everything and makes other owners")

	return set
}
