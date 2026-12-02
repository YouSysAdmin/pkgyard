package cli

import (
	"cmp"
	"context"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yousysadmin/pkgyard/internal/apiclient"
	"github.com/yousysadmin/pkgyard/internal/cli/usage"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	projectmodel "github.com/yousysadmin/pkgyard/internal/models/project"
)

func newRoleCmd(f *remoteFlags) *cobra.Command {
	cmd := usage.Parent("role", "Manage the roles of the current project")

	cmd.AddCommand(
		newRoleListCmd(f),
		newRoleCreateCmd(f),
		newRoleSetCmd(f),
		deleteCmd(f, "delete", "role", "Delete a role no member holds", "/api/v1/project/roles/", roleRef),
	)

	return cmd
}

func newRoleListCmd(f *remoteFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the roles",
		Args:  usage.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			roles, err := listRoles(cmd.Context(), c)
			if err != nil {
				return err
			}

			if f.asJSON {
				return printJSON(cmd.OutOrStdout(), roles)
			}

			rows := make([][]string, 0, len(roles))
			for _, r := range roles {
				rows = append(rows, []string{r.Name, strconv.Itoa(r.Members), cmp.Or(strings.Join(r.Permissions, ","), "-")})
			}

			table(cmd.OutOrStdout(), []string{"NAME", "MEMBERS", "PERMISSIONS"}, rows)

			return nil
		},
	}
}

func newRoleCreateCmd(f *remoteFlags) *cobra.Command {
	var perms, description string
	create := &cobra.Command{
		Use:     "create <name>",
		Short:   "Create a role",
		Example: "  pkgyard project role create runners --permissions repos:read,packages:read,packages:write",
		Args:    exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			body := map[string]any{"name": args[0], "description": description, "permissions": usage.SplitList([]string{perms})}
			r, err := get[*projectmodel.Role](cmd.Context(), c, "POST", "/api/v1/project/roles", body, "role")
			if err != nil {
				return err
			}

			return printRole(cmd, f.asJSON, r)
		},
	}
	create.Flags().StringVar(&perms, "permissions", "", "comma separated resource:action, * for everything, see pkgyard project permissions")
	create.Flags().StringVar(&description, "description", "", "what the role is for")

	return create
}

func newRoleSetCmd(f *remoteFlags) *cobra.Command {
	var perms, description, name string

	set := &cobra.Command{
		Use:   "set <role>",
		Short: "Change a role's permissions, name or description",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{}
			if cmd.Flags().Changed("permissions") {
				body["permissions"] = usage.SplitList([]string{perms})
			}

			if name != "" {
				body["name"] = name
			}

			if cmd.Flags().Changed("description") {
				body["description"] = description
			}

			if len(body) == 0 {
				return usage.Errorf("nothing to change")
			}

			c, err := f.client()
			if err != nil {
				return err
			}

			id, err := roleRef(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}

			r, err := get[*projectmodel.Role](cmd.Context(), c, "PATCH", "/api/v1/project/roles/"+id, body, "role")
			if err != nil {
				return err
			}

			return printRole(cmd, f.asJSON, r)
		},
	}
	set.Flags().StringVar(&perms, "permissions", "", "the whole new set, comma separated")
	set.Flags().StringVar(&name, "name", "", "new name")
	set.Flags().StringVar(&description, "description", "", "new description")

	return set
}

func listRoles(ctx context.Context, c *apiclient.Client) ([]*projectmodel.Role, error) {
	return get[[]*projectmodel.Role](ctx, c, "GET", "/api/v1/project/roles", nil, "roles")
}

// roleRef resolves a role of the current project by name.
func roleRef(ctx context.Context, c *apiclient.Client, ref string) (string, error) {
	if ids.Valid(ref) {
		return ref, nil
	}

	roles, err := listRoles(ctx, c)
	if err != nil {
		return "", err
	}

	return pick("role", ref, roles, func(r *projectmodel.Role) string { return r.ID },
		func(r *projectmodel.Role) bool { return r.Name == ref },
		func(r *projectmodel.Role) string { return r.Name })
}

func printRole(cmd *cobra.Command, asJSON bool, r *projectmodel.Role) error {
	if asJSON || r == nil {
		return printJSON(cmd.OutOrStdout(), r)
	}

	printLine(cmd.OutOrStdout(), "%s  %s\n", r.Name, cmp.Or(strings.Join(r.Permissions, ","), "-"))

	return nil
}
