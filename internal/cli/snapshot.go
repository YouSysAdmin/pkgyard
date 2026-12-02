package cli

import (
	"cmp"
	"net/url"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/yousysadmin/pkgyard/internal/cli/usage"
)

// snapshotRow is a snapshot as the API lists it.
type snapshotRow struct {
	Format    string    `json:"format"`
	Dist      string    `json:"dist"`
	Source    string    `json:"source"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	Packages  int       `json:"packages"`
}

func newRepoPromoteCmd(f *remoteFlags) *cobra.Command {
	var format, from, to string
	var pkgs []string
	var replace bool
	cmd := &cobra.Command{
		Use:   "promote <repo>",
		Short: "Copy packages of a system repository from one dist to another, the files shared",
		Long: `Copy every package of --from into --to, or those --package names, name for every
version of it or name@version. A package --to holds already is passed over. With
--replace, --to holds what is promoted alone afterwards, the rest of it removed:
promoting a snapshot back that way rolls a dist back. The index of --to is built
again.`,
		Example: `  pkgyard repo promote stable --format apt --from testing --to bookworm
  pkgyard repo promote stable --format rpm --from testing --to el9 --package app@1.4.0-1
  pkgyard repo promote stable --format apt --from bookworm-2026.11 --to bookworm --replace`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if format == "" || from == "" || to == "" {
				return usage.Errorf("--format, --from and --to are required")
			}

			c, err := f.client()
			if err != nil {
				return err
			}

			var out struct {
				Copied  int `json:"copied"`
				Skipped int `json:"skipped"`
				Removed int `json:"removed"`
			}
			body := map[string]any{"format": format, "from": from, "to": to, "packages": usage.SplitList(pkgs), "replace": replace}
			if err := c.Do(cmd.Context(), "POST", repoPath(args[0])+"/promote", body, &out); err != nil {
				return err
			}

			if f.asJSON {
				return printJSON(cmd.OutOrStdout(), out)
			}

			printLine(cmd.OutOrStdout(), "%d copied, %d there already, %d removed, the index of %s is being built\n",
				out.Copied, out.Skipped, out.Removed, to)

			return nil
		},
	}
	cmd.Flags().StringVar(&format, "format", "", "apt, rpm or apk")
	cmd.Flags().StringVar(&from, "from", "", "the dist the packages are in")
	cmd.Flags().StringVar(&to, "to", "", "the dist they go to")
	cmd.Flags().StringSliceVar(&pkgs, "package", nil, "a package to promote, name or name@version, repeated, every one when none")
	cmd.Flags().BoolVar(&replace, "replace", false, "leave --to with what is promoted alone")

	return cmd
}

func newRepoSnapshotCmd(f *remoteFlags) *cobra.Command {
	cmd := usage.Parent("snapshot", "Freeze a dist of a system repository as a new one, list and delete snapshots")
	cmd.Long = `A snapshot is a new dist holding what another held when it was made, the files
shared, served as any dist: machines point at it to stay where it is. Nothing
writes to it, no upload, no delete, no retention. Promote it back with --replace
to roll the dist back.`

	list := &cobra.Command{
		Use:   "list <repo>",
		Short: "List the repository's snapshots",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			snaps, err := get[[]snapshotRow](cmd.Context(), c, "GET", repoPath(args[0])+"/snapshots", nil, "snapshots")
			if err != nil {
				return err
			}

			if f.asJSON {
				return printJSON(cmd.OutOrStdout(), snaps)
			}

			rows := make([][]string, 0, len(snaps))
			for _, s := range snaps {
				rows = append(rows, []string{s.Format, s.Dist, s.Source, strconv.Itoa(s.Packages), s.CreatedAt.Local().Format("2006-01-02 15:04"),
					cmp.Or(s.CreatedBy, "-")})
			}

			table(cmd.OutOrStdout(), []string{"FORMAT", "SNAPSHOT", "OF", "PACKAGES", "MADE", "BY"}, rows)

			return nil
		},
	}

	var format, dist, name string
	create := &cobra.Command{
		Use:     "create <repo>",
		Short:   "Freeze --dist as a new dist named --name",
		Example: "  pkgyard repo snapshot create stable --format apt --dist bookworm --name bookworm-2026.11",
		Args:    exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if format == "" || dist == "" || name == "" {
				return usage.Errorf("--format, --dist and --name are required")
			}

			c, err := f.client()
			if err != nil {
				return err
			}

			var out struct {
				Snapshot snapshotRow `json:"snapshot"`
			}
			body := map[string]any{"format": format, "dist": dist, "name": name}
			if err := c.Do(cmd.Context(), "POST", repoPath(args[0])+"/snapshots", body, &out); err != nil {
				return err
			}

			if f.asJSON {
				return printJSON(cmd.OutOrStdout(), out.Snapshot)
			}

			printLine(cmd.OutOrStdout(), "%s is a snapshot of %s, %d packages\n", name, dist, out.Snapshot.Packages)

			return nil
		},
	}
	create.Flags().StringVar(&format, "format", "", "apt, rpm or apk")
	create.Flags().StringVar(&dist, "dist", "", "the dist to freeze")
	create.Flags().StringVar(&name, "name", "", "the snapshot's name, a new dist")

	var delFormat string
	del := &cobra.Command{
		Use:   "delete <repo> <snapshot>",
		Short: "Delete a snapshot with its packages",
		Args:  exactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if delFormat == "" {
				return usage.Errorf("--format is required")
			}

			c, err := f.client()
			if err != nil {
				return err
			}

			path := repoPath(args[0]) + "/snapshots/" + url.PathEscape(delFormat) + "/" + url.PathEscape(args[1])
			if err := c.Do(cmd.Context(), "DELETE", path, nil, nil); err != nil {
				return err
			}

			printLine(cmd.ErrOrStderr(), "deleted %s\n", args[1])

			return nil
		},
	}
	del.Flags().StringVar(&delFormat, "format", "", "apt, rpm or apk")

	cmd.AddCommand(list, create, del)

	return cmd
}
