package cli

import (
	"cmp"
	"net/url"

	"github.com/spf13/cobra"

	"github.com/yousysadmin/pkgyard/internal/apiclient"
	"github.com/yousysadmin/pkgyard/internal/cli/usage"
	"github.com/yousysadmin/pkgyard/internal/core/text"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
)

func newPackageCmd() *cobra.Command {
	var f remoteFlags
	cmd := usage.Parent("package", "List and delete the packages of a repository, see push to upload")
	f.bind(cmd)

	cmd.AddCommand(newPackageListCmd(&f), newPackageDeleteCmd(&f))

	return cmd
}

func newPackageListCmd(f *remoteFlags) *cobra.Command {
	var dist, component, arch, name string
	cmd := &cobra.Command{
		Use:   "list <repo>",
		Short: "List a repository's packages",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			path := apiclient.Query(repoPath(args[0])+"/packages", "dist", dist, "component", component, "arch", arch,
				"q", name)
			list, err := listAll[*repomodel.Package](cmd.Context(), c, path, "packages")
			if err != nil {
				return err
			}

			if f.asJSON {
				return printJSON(cmd.OutOrStdout(), list)
			}

			rows := make([][]string, 0, len(list))
			for _, p := range list {
				rows = append(rows, []string{p.Name, p.Version, p.Arch, cmp.Or(p.Dist, "-"), cmp.Or(p.Component, "-"),
					text.Bytes(p.Size), ago(&p.CreatedAt), p.ID})
			}

			table(cmd.OutOrStdout(), []string{"NAME", "VERSION", "ARCH", "DIST", "COMPONENT", "SIZE", "UPLOADED", "ID"}, rows)

			return nil
		},
	}
	cmd.Flags().StringVar(&dist, "dist", "", "only this dist")
	cmd.Flags().StringVar(&component, "component", "", "only this component")
	cmd.Flags().StringVar(&arch, "arch", "", "only this architecture")
	cmd.Flags().StringVar(&name, "name", "", "only names holding this")

	return cmd
}

func newPackageDeleteCmd(f *remoteFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "delete <repo> <package-id>",
		Short: "Delete a package from a repository",
		Args:  exactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			if err := c.Do(cmd.Context(), "DELETE", repoPath(args[0])+"/packages/"+url.PathEscape(args[1]), nil, nil); err != nil {
				return err
			}

			printLine(cmd.OutOrStdout(), "deleted %s\n", args[1])

			return nil
		},
	}
}
