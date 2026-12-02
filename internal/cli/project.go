package cli

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/yousysadmin/pkgyard/internal/apiclient"
	"github.com/yousysadmin/pkgyard/internal/cli/usage"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	projectmodel "github.com/yousysadmin/pkgyard/internal/models/project"
)

func newProjectCmd() *cobra.Command {
	var f remoteFlags
	cmd := usage.Parent("project", "Choose the project commands act in, and manage projects, roles and members")
	cmd.Long = `A project owns repositories, signing keys and access tokens.
Every command acts in one: --project, else PKGYARD_PROJECT, else the one
pkgyard project use saved for the server. An administrator with none sees
every project, a member of one project needs none.`
	f.bind(cmd)

	cmd.AddCommand(
		newProjectListCmd(&f),
		newProjectUseCmd(&f),
		newProjectCreateCmd(&f),
		newProjectSetCmd(&f),
		deleteCmd(&f, "delete", "project", "Delete an empty project, its roles and memberships (administrators)", "/api/v1/projects/",
			func(ctx context.Context, c *apiclient.Client, ref string) (string, error) {
				p, err := projectRef(ctx, c, ref)
				if err != nil {
					return "", err
				}

				return p.ID, nil
			}),
		newProjectPermissionsCmd(&f),
		newRoleCmd(&f),
		newMemberCmd(&f),
		newServiceAccountCmd(&f),
	)

	return cmd
}

func newProjectListCmd(f *remoteFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the projects you reach, the current one marked",
		Args:  usage.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			projects, err := listProjects(cmd.Context(), c)
			if err != nil {
				return err
			}

			if f.asJSON {
				return printJSON(cmd.OutOrStdout(), projects)
			}

			rows := make([][]string, 0, len(projects))
			for _, p := range projects {
				mark := ""
				if c.Project != "" && (c.Project == p.ID || c.Project == p.Name) {
					mark = "*"
				}

				rows = append(rows, []string{mark, p.Name, cmp.Or(p.Description, "-")})
			}

			table(cmd.OutOrStdout(), []string{"", "NAME", "DESCRIPTION"}, rows)

			return nil
		},
	}
}

func newProjectUseCmd(f *remoteFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "use <project|->",
		Short: "Act in a project from now on, - for none",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			if args[0] == "-" {
				if err := apiclient.UseProject(f.server, ""); err != nil {
					return err
				}

				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "acting in no project")

				return nil
			}

			p, err := projectRef(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}

			if err := apiclient.UseProject(f.server, p.ID); err != nil {
				return err
			}

			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "acting in %s\n", p.Name)

			return nil
		},
	}
}

func newProjectCreateCmd(f *remoteFlags) *cobra.Command {
	var description string
	create := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a project with an Operators role holding everything (administrators)",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			body := map[string]any{"name": args[0], "description": description}
			p, err := get[*projectmodel.Project](cmd.Context(), c, "POST", "/api/v1/projects", body, "project")
			if err != nil {
				return err
			}

			return printProject(cmd, f.asJSON, p)
		},
	}
	create.Flags().StringVar(&description, "description", "", "what the project is for")

	return create
}

func newProjectSetCmd(f *remoteFlags) *cobra.Command {
	var description, name string

	set := &cobra.Command{
		Use:     "set <project>",
		Short:   "Rename a project or change its description (administrators)",
		Example: `  pkgyard project set web --description "web team packages"`,
		Args:    exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{}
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

			p, err := projectRef(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}

			changed, err := get[*projectmodel.Project](cmd.Context(), c, "PATCH", "/api/v1/projects/"+p.ID, body, "project")
			if err != nil {
				return err
			}

			return printProject(cmd, f.asJSON, changed)
		},
	}
	set.Flags().StringVar(&name, "name", "", "new name")
	set.Flags().StringVar(&description, "description", "", "new description")

	return set
}

func newProjectPermissionsCmd(f *remoteFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "permissions",
		Short: "List the permissions a role may hold",
		Args:  usage.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			resources, err := get[[]permission.Definition](cmd.Context(), c, "GET", "/api/v1/permissions", nil, "resources")
			if err != nil {
				return err
			}

			if f.asJSON {
				return printJSON(cmd.OutOrStdout(), resources)
			}

			rows := make([][]string, 0, len(resources))
			for _, d := range resources {
				acts := make([]string, 0, len(d.Actions))
				for _, a := range d.Actions {
					acts = append(acts, string(d.Resource)+":"+string(a))
				}

				rows = append(rows, []string{strings.Join(acts, " "), d.Description})
			}

			table(cmd.OutOrStdout(), []string{"PERMISSIONS", "WHAT"}, rows)

			return nil
		},
	}
}

func listProjects(ctx context.Context, c *apiclient.Client) ([]*projectmodel.Project, error) {
	return get[[]*projectmodel.Project](ctx, c, "GET", "/api/v1/projects", nil, "projects")
}

// projectRef resolves a project by name or id among those the account reaches.
func projectRef(ctx context.Context, c *apiclient.Client, ref string) (*projectmodel.Project, error) {
	projects, err := listProjects(ctx, c)
	if err != nil {
		return nil, err
	}

	return pickItem("project", ref, projects, func(p *projectmodel.Project) string { return p.ID },
		func(p *projectmodel.Project) bool { return p.ID == ref || p.Name == ref },
		func(p *projectmodel.Project) string { return p.Name })
}

func printProject(cmd *cobra.Command, asJSON bool, p *projectmodel.Project) error {
	if asJSON || p == nil {
		return printJSON(cmd.OutOrStdout(), p)
	}

	printLine(cmd.OutOrStdout(), "%s  %s\n", p.Name, cmp.Or(p.Description, "-"))

	return nil
}
