package cli

import (
	"cmp"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/yousysadmin/pkgyard/internal/cli/usage"
	webhookmodel "github.com/yousysadmin/pkgyard/internal/models/webhook"
)

// webhookInfo is a webhook as GET /webhooks/<webhook> answers it, Secret set when one was just made.
type webhookInfo struct {
	Webhook    *webhookmodel.Webhook    `json:"webhook"`
	Deliveries []*webhookmodel.Delivery `json:"deliveries"`
	Secret     string                   `json:"secret,omitempty"`
}

func webhookPath(ref string) string { return "/api/v1/webhooks/" + url.PathEscape(ref) }

func newWebhookCmd() *cobra.Command {
	var f remoteFlags
	cmd := usage.Parent("webhook", "Manage the endpoints the project's events are posted to")
	cmd.Long = `A webhook posts the project's events to a URL as JSON: package.uploaded,
package.deleted, repo.published, repo.publish_failed, repo.created,
repo.changed, repo.deleted. Every delivery carries X-Pkgyard-Signature-256,
sha256= and the HMAC-SHA256 of the body with the webhook's secret, which is
shown once. A failed delivery is tried again, eight times over about an hour.`
	f.bind(cmd)

	cmd.AddCommand(newWebhookListCmd(&f), newWebhookShowCmd(&f), newWebhookCreateCmd(&f), newWebhookSetCmd(&f),
		newWebhookPingCmd(&f),
		deleteCmd(&f, "delete", "webhook", "Delete a webhook with its deliveries", "/api/v1/webhooks/", escapedRef))

	return cmd
}

func newWebhookListCmd(f *remoteFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the webhooks, without their secrets",
		Args:  usage.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			hooks, err := get[[]*webhookmodel.Webhook](cmd.Context(), c, "GET", "/api/v1/webhooks", nil, "webhooks")
			if err != nil {
				return err
			}

			if f.asJSON {
				return printJSON(cmd.OutOrStdout(), hooks)
			}

			rows := make([][]string, 0, len(hooks))
			for _, w := range hooks {
				rows = append(rows, []string{w.Name, w.URL, eventsText(w.Events), cmp.Or(w.Repo, "-"), onOff(w.Active),
					cmp.Or(string(w.LastState), "-")})
			}

			table(cmd.OutOrStdout(), []string{"NAME", "URL", "EVENTS", "REPO", "ACTIVE", "LAST"}, rows)

			return nil
		},
	}
}

func newWebhookShowCmd(f *remoteFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "show <webhook>",
		Short: "Show a webhook and its newest deliveries",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			var info webhookInfo
			if err := c.Do(cmd.Context(), "GET", webhookPath(args[0]), nil, &info); err != nil {
				return err
			}

			return printWebhook(cmd.OutOrStdout(), f.asJSON, &info)
		},
	}
}

func newWebhookCreateCmd(f *remoteFlags) *cobra.Command {
	var hookURL, repo, proxy string
	var events []string
	cmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Make a webhook and print its secret, the one time it is shown",
		Example: `  pkgyard webhook create deploy --url https://ci.example.com/hooks/pkgyard
  pkgyard webhook create releases --url https://chat.example.com/in --event repo.published --repo stable`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if hookURL == "" {
				return usage.Errorf("--url is required")
			}

			c, err := f.client()
			if err != nil {
				return err
			}

			body := map[string]any{"name": args[0], "url": hookURL, "events": usage.SplitList(events), "repo": repo,
				"proxy": proxy}
			var info webhookInfo
			if err := c.Do(cmd.Context(), "POST", "/api/v1/webhooks", body, &info); err != nil {
				return err
			}

			return printSecret(cmd, f.asJSON, &info)
		},
	}
	cmd.Flags().StringVar(&hookURL, "url", "", "where the events are posted, http or https")
	cmd.Flags().StringSliceVar(&events, "event", nil, "an event to send, repeated or comma separated, every one when none")
	cmd.Flags().StringVar(&repo, "repo", "", "only this repository's events")
	cmd.Flags().StringVar(&proxy, "proxy", "", proxyHelp)

	return cmd
}

func newWebhookSetCmd(f *remoteFlags) *cobra.Command {
	var name, hookURL, repo, proxy string
	var events []string
	var on, off, rotate bool
	cmd := &cobra.Command{
		Use:   "set <webhook>",
		Short: "Change a webhook: name, address, events, repository, on or off, or its secret",
		Example: `  pkgyard webhook set deploy --off
  pkgyard webhook set deploy --event= --repo=
  pkgyard webhook set deploy --rotate-secret`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if on && off {
				return usage.Errorf("--on and --off go apart")
			}

			body := map[string]any{}
			if name != "" {
				body["name"] = name
			}

			if hookURL != "" {
				body["url"] = hookURL
			}

			if cmd.Flags().Changed("event") {
				body["events"] = usage.SplitList(events)
			}

			if cmd.Flags().Changed("repo") {
				body["repo"] = repo
			}

			if on || off {
				body["active"] = on
			}

			if rotate {
				body["rotate_secret"] = true
			}

			if cmd.Flags().Changed("proxy") {
				body["proxy"] = proxy
			}

			if len(body) == 0 {
				return usage.Errorf("nothing to change")
			}

			c, err := f.client()
			if err != nil {
				return err
			}

			var info webhookInfo
			if err := c.Do(cmd.Context(), "PATCH", webhookPath(args[0]), body, &info); err != nil {
				return err
			}

			if info.Secret != "" {
				return printSecret(cmd, f.asJSON, &info)
			}

			return printWebhook(cmd.OutOrStdout(), f.asJSON, &info)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "new name")
	cmd.Flags().StringVar(&hookURL, "url", "", "new address")
	cmd.Flags().StringSliceVar(&events, "event", nil, "the events sent, --event= for every one")
	cmd.Flags().StringVar(&repo, "repo", "", "only this repository's events, --repo= for every repository")
	cmd.Flags().BoolVar(&on, "on", false, "send deliveries")
	cmd.Flags().BoolVar(&off, "off", false, "send none until turned on")
	cmd.Flags().BoolVar(&rotate, "rotate-secret", false, "make a new secret and print it, the old one stops signing")
	cmd.Flags().StringVar(&proxy, "proxy", "", proxyHelp)

	return cmd
}

func newWebhookPingCmd(f *remoteFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "ping <webhook>",
		Short: "Send a test delivery, whatever events the webhook takes",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			var info webhookInfo
			if err := c.Do(cmd.Context(), "POST", webhookPath(args[0])+"/ping", nil, &info); err != nil {
				return err
			}

			printLine(cmd.ErrOrStderr(), "a ping is queued, pkgyard webhook show %s tells how it went\n", args[0])

			return nil
		},
	}
}

func printSecret(cmd *cobra.Command, asJSON bool, info *webhookInfo) error {
	if asJSON {
		return printJSON(cmd.OutOrStdout(), info)
	}

	printLine(cmd.OutOrStdout(), "%s\n", info.Secret)
	printLine(cmd.ErrOrStderr(), "the secret is shown this once, keep it now\n")

	return nil
}

func printWebhook(w io.Writer, asJSON bool, info *webhookInfo) error {
	if asJSON {
		return printJSON(w, info)
	}

	h := info.Webhook
	printLine(w, "%s  %s, %s\n", h.Name, h.URL, onOff(h.Active))
	printLine(w, "events: %s, repository: %s, proxy: %s\n", eventsText(h.Events), cmp.Or(h.Repo, "every one"),
		cmp.Or(h.Proxy, "direct"))
	if len(info.Deliveries) == 0 {
		printLine(w, "no deliveries yet\n")

		return nil
	}

	rows := make([][]string, 0, len(info.Deliveries))
	for _, d := range info.Deliveries {
		status := "-"
		if d.ResponseStatus != 0 {
			status = strconv.Itoa(d.ResponseStatus)
		}

		rows = append(rows, []string{d.CreatedAt.Local().Format("2006-01-02 15:04:05"), d.Event, string(d.State),
			strconv.Itoa(d.Attempts), status, cmp.Or(d.LastError, "-")})
	}

	_, _ = fmt.Fprintln(w)
	table(w, []string{"AT", "EVENT", "STATE", "TRIES", "STATUS", "ERROR"}, rows)

	return nil
}

func eventsText(events []string) string {
	if len(events) == 0 {
		return "every event"
	}

	return strings.Join(events, ",")
}

func onOff(b bool) string {
	if b {
		return "on"
	}

	return "off"
}
