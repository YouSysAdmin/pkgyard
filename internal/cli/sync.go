package cli

import (
	"cmp"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/yousysadmin/pkgyard/internal/apiclient"
	"github.com/yousysadmin/pkgyard/internal/cli/usage"
	"github.com/yousysadmin/pkgyard/internal/core/text"
)

// syncRow is a sync rule as the API lists it.
type syncRow struct {
	ID          string     `json:"id"`
	Image       string     `json:"image"`
	Tags        string     `json:"tags"`
	Keep        int        `json:"keep"`
	Platforms   []string   `json:"platforms"`
	EverySecs   int        `json:"every_seconds"`
	NextRunAt   time.Time  `json:"next_run_at"`
	LastRunAt   *time.Time `json:"last_run_at"`
	LastError   string     `json:"last_error"`
	LastFetched []string   `json:"last_fetched"`
}

func newRepoSyncCmd(f *remoteFlags) *cobra.Command {
	cmd := usage.Parent("sync", "Fetch images of an OCI mirror ahead of any pull, on a schedule")
	cmd.Long = `A sync rule makes an OCI mirror fetch an image of its upstream ahead of any pull,
and again every --every: a tag, or a glob of tags with the newest --keep matching it,
the platforms --platform names of a multi-architecture image (linux/amd64 and
linux/arm64 when none, all for every one). What it fetches is kept whatever the
cache's eviction says, so machines without a way out still pull it. A rule is taken
by its id, or by image:tags.`

	list := &cobra.Command{
		Use:   "list <repo>",
		Short: "List the mirror's sync rules and how their last run went",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			rules, err := get[[]syncRow](cmd.Context(), c, "GET", repoPath(args[0])+"/sync", nil, "rules")
			if err != nil {
				return err
			}

			if f.asJSON {
				return printJSON(cmd.OutOrStdout(), rules)
			}

			rows := make([][]string, 0, len(rules))
			for _, r := range rules {
				last, result := "-", "-"
				if r.LastRunAt != nil {
					last = r.LastRunAt.Local().Format("2006-01-02 15:04")
					result = cmp.Or(r.LastError, strings.Join(r.LastFetched, ", "), "-")
				}

				rows = append(rows, []string{text.ShortID(r.ID), r.Image + ":" + r.Tags, strconv.Itoa(r.Keep),
					strings.Join(r.Platforms, ","), (time.Duration(r.EverySecs) * time.Second).String(), last, result})
			}

			table(cmd.OutOrStdout(), []string{"ID", "IMAGE", "KEEP", "PLATFORMS", "EVERY", "LAST RUN", "RESULT"}, rows)

			return nil
		},
	}

	var image, tags string
	var keep int
	var platforms []string
	var every time.Duration
	add := &cobra.Command{
		Use:   "add <repo>",
		Short: "Add a sync rule, run at once",
		Example: `  pkgyard repo sync add hub --image library/nginx --tags '1.27.*' --keep 3
  pkgyard repo sync add hub --image library/alpine --tags 3.20 --platform all --every 24h`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if image == "" || tags == "" {
				return usage.Errorf("--image and --tags are required")
			}

			hours, err := everyHours(every)
			if err != nil {
				return err
			}

			c, err := f.client()
			if err != nil {
				return err
			}

			var out struct {
				Rule syncRow `json:"rule"`
			}
			body := map[string]any{"image": image, "tags": tags, "keep": keep,
				"platforms": usage.SplitList(platforms), "every_hours": hours}
			if err := c.Do(cmd.Context(), "POST", repoPath(args[0])+"/sync", body, &out); err != nil {
				return err
			}

			if f.asJSON {
				return printJSON(cmd.OutOrStdout(), out.Rule)
			}

			printLine(cmd.OutOrStdout(), "syncing %s:%s, rule %s\n", out.Rule.Image, out.Rule.Tags, text.ShortID(out.Rule.ID))

			return nil
		},
	}
	add.Flags().StringVar(&image, "image", "", "the image as the upstream names it, library/ added for Docker Hub's own")
	add.Flags().StringVar(&tags, "tags", "", "a tag, or a glob of tags as 1.27.*")
	add.Flags().IntVar(&keep, "keep", 0, "how many of a glob's newest matching tags are fetched, 5 when not given")
	add.Flags().StringSliceVar(&platforms, "platform", nil, "a platform of a multi-architecture image, os/arch, repeated, all for every one")
	add.Flags().DurationVar(&every, "every", 6*time.Hour, "how often the rule runs, in hours")

	var setImage, setTags string
	var setKeep int
	var setPlatforms []string
	var setEvery time.Duration
	set := &cobra.Command{
		Use:     "set <repo> <rule>",
		Short:   "Change a sync rule, run at once with what it names now",
		Example: "  pkgyard repo sync set hub library/nginx:1.27.* --keep 5 --platform all",
		Args:    exactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{}
			if cmd.Flags().Changed("image") {
				body["image"] = setImage
			}

			if cmd.Flags().Changed("tags") {
				body["tags"] = setTags
			}

			if cmd.Flags().Changed("keep") {
				body["keep"] = setKeep
			}

			if cmd.Flags().Changed("platform") {
				body["platforms"] = usage.SplitList(setPlatforms)
			}

			if cmd.Flags().Changed("every") {
				hours, err := everyHours(setEvery)
				if err != nil {
					return err
				}

				body["every_hours"] = hours
			}

			if len(body) == 0 {
				return usage.Errorf("nothing to change")
			}

			c, err := f.client()
			if err != nil {
				return err
			}

			id, err := findRule(cmd, c, args[0], args[1])
			if err != nil {
				return err
			}

			var out struct {
				Rule syncRow `json:"rule"`
			}
			if err := c.Do(cmd.Context(), "PATCH", repoPath(args[0])+"/sync/"+id, body, &out); err != nil {
				return err
			}

			if f.asJSON {
				return printJSON(cmd.OutOrStdout(), out.Rule)
			}

			printLine(cmd.OutOrStdout(), "syncing %s:%s, the rule runs now\n", out.Rule.Image, out.Rule.Tags)

			return nil
		},
	}
	set.Flags().StringVar(&setImage, "image", "", "the image as the upstream names it")
	set.Flags().StringVar(&setTags, "tags", "", "a tag, or a glob of tags")
	set.Flags().IntVar(&setKeep, "keep", 0, "how many of a glob's newest matching tags are fetched")
	set.Flags().StringSliceVar(&setPlatforms, "platform", nil, "a platform of a multi-architecture image, repeated, all for every one")
	set.Flags().DurationVar(&setEvery, "every", 0, "how often the rule runs, in hours")

	ruleCmd := func(use, short, method, suffix, done string) *cobra.Command {
		return &cobra.Command{
			Use:   use + " <repo> <rule>",
			Short: short,
			Args:  exactArgs(2),
			RunE: func(cmd *cobra.Command, args []string) error {
				c, err := f.client()
				if err != nil {
					return err
				}

				id, err := findRule(cmd, c, args[0], args[1])
				if err != nil {
					return err
				}

				if err := c.Do(cmd.Context(), method, repoPath(args[0])+"/sync/"+id+suffix, nil, nil); err != nil {
					return err
				}

				printLine(cmd.ErrOrStderr(), "%s %s\n", done, args[1])

				return nil
			},
		}
	}

	cmd.AddCommand(list, add, set,
		ruleCmd("remove", "Remove a sync rule, what it fetched no longer kept from eviction", "DELETE", "", "removed"),
		ruleCmd("run", "Run a sync rule now", "POST", "/run", "running"))

	return cmd
}

// findRule is a rule's id from what names it: its id, the first characters of it, or image:tags.
func findRule(cmd *cobra.Command, c *apiclient.Client, repo, ref string) (string, error) {
	rules, err := get[[]syncRow](cmd.Context(), c, "GET", repoPath(repo)+"/sync", nil, "rules")
	if err != nil {
		return "", err
	}

	return pick("sync rule", ref, rules, func(r syncRow) string { return r.ID }, func(r syncRow) bool {
		return r.ID == ref || r.Image+":"+r.Tags == ref || (len(ref) >= 6 && strings.HasPrefix(r.ID, ref))
	}, func(r syncRow) string { return r.Image + ":" + r.Tags })
}

// everyHours is a rule's period as the API takes it, whole hours from one to 720.
func everyHours(every time.Duration) (int, error) {
	if every < time.Hour || every > 720*time.Hour || every%time.Hour != 0 {
		return 0, usage.Errorf("--every is whole hours, 1h at least, 720h at most")
	}

	return int(every.Hours()), nil
}
