package cli

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/yousysadmin/pkgyard/internal/apiclient"
	"github.com/yousysadmin/pkgyard/internal/cli/usage"
	"github.com/yousysadmin/pkgyard/internal/core/text"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
)

// pendingPublish is a dist whose index waits to be built, with why the last try failed.
type pendingPublish struct {
	Format    string `json:"format"`
	Dist      string `json:"dist"`
	Attempts  int    `json:"attempts"`
	LastError string `json:"last_error"`
}

// repoInfo is a repository as GET /repos/<repo> answers it.
type repoInfo struct {
	Repo   *repomodel.Repo `json:"repo"`
	URL    string          `json:"url"`
	Arches []string        `json:"arches"`

	Upstream *struct {
		URL         string   `json:"url"`
		Private     []string `json:"private"`
		Proxy       string   `json:"proxy"`
		Username    string   `json:"username"`
		HasPassword bool     `json:"has_password"`
		Keys        []string `json:"key_fingerprints"`
		Resign      bool     `json:"resign"`
	} `json:"upstream"`
	Cache *struct {
		Entries int   `json:"entries"`
		Bytes   int64 `json:"bytes"`
	} `json:"cache"`
	Pending []pendingPublish `json:"pending"`
	Dists   []struct {
		Format    string `json:"format"`
		Dist      string `json:"dist"`
		Component string `json:"component"`
		Arch      string `json:"arch"`
		Packages  int    `json:"packages"`
	} `json:"dists"`
}

func repoPath(ref string) string { return "/api/v1/repos/" + url.PathEscape(ref) }

func newRepoCmd() *cobra.Command {
	var f remoteFlags
	cmd := usage.Parent("repo", "Manage the project's package repositories")
	cmd.Long = `A repository is of a type, set when it is made. A system repository holds apt,
rpm, arch (pacman) and apk packages, each format under its own directory,
<server>/r/<project>/<repo>/<format>/, its key at its root. An npm repository is a
registry, a gem one a RubyGems source, a pypi one a Python package index, each at
<server>/r/<project>/<repo>/, with an upstream it fetches what it does not hold
from. An oci repository holds container images, named <host>/<project>/<repo>/<path>.
A repository is named in
the project.
A repository is taken by its name or its id.`
	f.bind(cmd)

	cmd.AddCommand(
		newRepoListCmd(&f),
		newRepoShowCmd(&f),
		newRepoCreateCmd(&f),
		newRepoSetCmd(&f),
		newRepoPublishCmd(&f),
		newRepoPromoteCmd(&f),
		newRepoSnapshotCmd(&f),
		newRepoSyncCmd(&f),
		newRepoRefreshCmd(&f),
		newRepoSetupCmd(&f),
		deleteCmd(&f, "delete", "repo", "Delete a repository with every package in it", "/api/v1/repos/", escapedRef),
	)

	return cmd
}

// escapedRef passes a repository's name or id as it is, escaped for a path.
func escapedRef(_ context.Context, _ *apiclient.Client, ref string) (string, error) {
	return url.PathEscape(ref), nil
}

func newRepoListCmd(f *remoteFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the repositories",
		Args:  usage.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			repos, err := get[[]*repomodel.Repo](cmd.Context(), c, "GET", "/api/v1/repos", nil, "repos")
			if err != nil {
				return err
			}

			if f.asJSON {
				return printJSON(cmd.OutOrStdout(), repos)
			}

			rows := make([][]string, 0, len(repos))
			for _, r := range repos {
				rows = append(rows, []string{r.Project, r.Name, string(r.Type), cmp.Or(strings.Join(r.Formats, ","), "-"), string(r.Visibility),
					strconv.Itoa(r.PackageCount), text.Bytes(r.Size), cmp.Or(r.Description, "-")})
			}

			table(cmd.OutOrStdout(), []string{"PROJECT", "NAME", "TYPE", "FORMATS", "VISIBILITY", "PACKAGES", "SIZE", "DESCRIPTION"}, rows)

			return nil
		},
	}
}

func newRepoShowCmd(f *remoteFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "show <repo>",
		Short: "Show a repository, its address and where it holds packages",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			var info repoInfo
			if err := c.Do(cmd.Context(), "GET", repoPath(args[0]), nil, &info); err != nil {
				return err
			}

			return printRepo(cmd.OutOrStdout(), f.asJSON, &info)
		},
	}
}

func printRepo(w io.Writer, asJSON bool, info *repoInfo) error {
	if asJSON {
		return printJSON(w, info)
	}

	r := info.Repo
	if r.Type != repomodel.System {
		printLine(w, "%s/%s  %s, %s\n", r.Project, r.Name, r.Type, r.Visibility)
		printLine(w, "url: %s\n", info.URL)
	} else {
		formats := cmp.Or(strings.Join(r.Formats, ", "), "empty")

		printLine(w, "%s/%s  system, %s, %s\n", r.Project, r.Name, formats, r.Visibility)
		printLine(w, "url: %s\n", info.URL)
		printLine(w, "key: %s (%skey.asc), signs packages: %s\n", r.SigningKey, info.URL, r.SignPackages)
		arches := strings.Join(info.Arches, ", ")
		if len(r.Architectures) == 0 {
			arches += " (the defaults)"
		}

		printLine(w, "indexed for: %s\n", arches)
		if r.Browse {
			printLine(w, "browsable at %s\n", info.URL)
		}
	}

	if u := info.Upstream; u != nil {
		cached := "nothing cached yet"
		if info.Cache != nil && info.Cache.Entries > 0 {
			cached = fmt.Sprintf("%d files, %s cached", info.Cache.Entries, text.Bytes(info.Cache.Bytes))
		}

		via := "directly"
		if u.Proxy != "" {
			via = "through the proxy " + u.Proxy
		}

		printLine(w, "upstream %s, %s, %s\n", u.URL, via, cached)
		if u.Username != "" {
			printLine(w, "signs in to it as %s\n", u.Username)
		}

		if len(u.Private) > 0 {
			printLine(w, "never asks it for %s\n", strings.Join(u.Private, ", "))
		}

		if len(u.Keys) > 0 {
			printLine(w, "the upstream signs with %s\n", strings.Join(u.Keys, ", "))
		}

		if u.Resign {
			printLine(w, "its indexes signed again with %s, %s\n", r.SigningKey, r.SigningKeyFingerprint)
		}
	}

	if r.Description != "" {
		printLine(w, "%s\n", r.Description)
	}

	if len(info.Dists) == 0 {
		printLine(w, "no packages yet\n")

		return nil
	}

	rows := make([][]string, 0, len(info.Dists))
	for _, d := range info.Dists {
		rows = append(rows, []string{d.Format, cmp.Or(d.Dist, "-"), cmp.Or(d.Component, "-"), d.Arch, strconv.Itoa(d.Packages)})
	}

	_, _ = fmt.Fprintln(w)
	table(w, []string{"FORMAT", "DIST", "COMPONENT", "ARCH", "PACKAGES"}, rows)

	for _, p := range info.Pending {
		state := "waiting to be published"
		if p.LastError != "" {
			state = fmt.Sprintf("failed %d times: %s", p.Attempts, p.LastError)
		}

		printLine(w, "%s %s: %s\n", p.Format, cmp.Or(p.Dist, "-"), state)
	}

	return nil
}

func newRepoPublishCmd(f *remoteFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "publish <repo>",
		Short: "Build every index of a repository again",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			var info repoInfo
			if err := c.Do(cmd.Context(), "POST", repoPath(args[0])+"/publish", nil, &info); err != nil {
				return err
			}

			return printRepo(cmd.OutOrStdout(), f.asJSON, &info)
		},
	}
}

func newRepoCreateCmd(f *remoteFlags) *cobra.Command {
	var description, key, sign, repoType, upstream, proxy, upstreamUser, upstreamFormat string
	var keyFile, keyURL string
	var passwordStdin, resign bool
	var protect []string
	var public, browse bool
	var keep int
	var arches, private []string
	cmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a repository in the project, private unless --public",
		Example: `  pkgyard repo create stable --arch amd64,arm64,armhf
  pkgyard repo create js --type npm --upstream https://registry.npmjs.org --private-name @acme
  pkgyard repo create rubygems --type gem --upstream https://rubygems.org --public
  pkgyard repo create py --type pypi --upstream https://pypi.org/simple --private-name 'acme-*'
  pkgyard repo create containers --type oci
  pkgyard repo create debian --upstream https://deb.debian.org/debian --upstream-format apt --public
  pkgyard repo create kit --upstream https://pkgs.acme.example/r/acme/kit/apt --upstream-format apt \
    --resign --upstream-key-url https://pkgs.acme.example/r/acme/kit/key.gpg
  echo "$HUB_TOKEN" | pkgyard repo create hub --type oci --upstream https://registry-1.docker.io \
    --upstream-user acme --upstream-password-stdin`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			body := map[string]any{"name": args[0], "description": description, "keep_versions": keep,
				"visibility": visibility(public), "signing_key": key, "sign_packages": sign,
				"architectures": usage.SplitList(arches), "browse": browse, "type": repoType, "upstream": upstream,
				"upstream_private": usage.SplitList(private), "proxy": proxy, "upstream_username": upstreamUser,
				"upstream_format": upstreamFormat}
			if cmd.Flags().Changed("protect") {
				body["protected_tags"] = usage.SplitList(protect)
			}

			if err := upstreamKey(body, keyFile, keyURL); err != nil {
				return err
			}

			if resign {
				body["resign"] = true
			}

			if passwordStdin {
				if body["upstream_password"], err = readSecretLine(cmd); err != nil {
					return err
				}
			}

			var info repoInfo
			if err := c.Do(cmd.Context(), "POST", "/api/v1/repos", body, &info); err != nil {
				return err
			}

			return printRepo(cmd.OutOrStdout(), f.asJSON, &info)
		},
	}
	cmd.Flags().StringVar(&key, "key", "", "the key to sign with, the project's default when not given")
	cmd.Flags().StringVar(&sign, "sign", "", "sign uploaded rpm and pacman packages: off, unsigned (rpm only) or all, all when not given")
	cmd.Flags().StringVar(&description, "description", "", "what the repository holds")
	cmd.Flags().BoolVar(&public, "public", false, "anyone may read it, without a token")
	cmd.Flags().IntVar(&keep, "keep", 0, "versions of a package each dist keeps, tags of each image for oci, 0 for all")
	cmd.Flags().StringSliceVar(&arches, "arch", nil, archHelp)
	cmd.Flags().BoolVar(&browse, "browse", false, "list its directories to a browser")
	cmd.Flags().StringVar(&repoType, "type", "system", "system for apt, rpm, pacman and apk packages, oci for container images, npm, gem, or pypi")
	cmd.Flags().StringVar(&upstream, "upstream", "", upstreamHelp)
	cmd.Flags().StringSliceVar(&private, "private-name", nil, privateHelp)
	cmd.Flags().StringVar(&proxy, "proxy", "", proxyHelp)
	cmd.Flags().StringVar(&upstreamUser, "upstream-user", "", upstreamUserHelp)
	cmd.Flags().BoolVar(&passwordStdin, "upstream-password-stdin", false, upstreamPasswordHelp)
	cmd.Flags().StringSliceVar(&protect, "protect", nil, protectHelp)
	cmd.Flags().StringVar(&upstreamFormat, "upstream-format", "", "a system repository mirroring an OS repository, "+
		"its format: apt, rpm, arch or apk, with --upstream its address")
	cmd.Flags().BoolVar(&resign, "resign", false, resignHelp)
	cmd.Flags().StringVar(&keyFile, "upstream-key-file", "", upstreamKeyFileHelp)
	cmd.Flags().StringVar(&keyURL, "upstream-key-url", "", upstreamKeyURLHelp)

	return cmd
}

// The keys an OS mirror's upstream signs with, and signing its indexes again with the repository's key.
const (
	resignHelp = "an apt mirror signs the upstream's indexes again with its own key (--key, the project's default " +
		"when not given), once the upstream's keys checked them, machines trusting the mirror's key alone"
	upstreamKeyFileHelp = "a file of the keys the upstream signs its indexes with, armored or binary"
	upstreamKeyURLHelp  = "where the upstream publishes the keys it signs with, fetched by the server through the " +
		"upstream's proxy, with its credentials on its own origin"
)

// upstreamKey puts the keys of --upstream-key-file or the address of --upstream-key-url into a request's body.
func upstreamKey(body map[string]any, file, address string) error {
	if file != "" && address != "" {
		return usage.Errorf("--upstream-key-file and --upstream-key-url go apart")
	}

	if address != "" {
		body["upstream_key_url"] = address
	}

	if file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			return usage.Errorf("--upstream-key-file: %v", err)
		}

		body["upstream_key"] = string(data)
	}

	return nil
}

// protectHelp says what --protect sets.
const protectHelp = "a tag of an oci repository --keep never drops, a glob as release-*, repeated, latest when not given"

// The upstream's credentials, of any repository with an upstream.
const (
	upstreamUserHelp     = "the user the repository signs in to its upstream as, basic auth"
	upstreamPasswordHelp = "read the upstream's password, or a token sent as a bearer without --upstream-user, " +
		"from stdin, kept sealed on the server"
)

// readSecretLine reads a secret from stdin, its first line.
func readSecretLine(cmd *cobra.Command) (string, error) {
	line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}

	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return "", usage.Errorf("stdin holds no password")
	}

	return line, nil
}

// archHelp says what --arch sets, for repo create and repo set.
const archHelp = "architectures every dist is indexed for, comma separated, in Debian's words, each format says " +
	"them its own way (amd64 is x86_64 for rpm), amd64 and arm64 when none"

func newRepoSetCmd(f *remoteFlags) *cobra.Command {
	var name, description, key, sign string
	var public, private, browse bool
	var keep int
	var arches, privateNames []string
	var upstream, proxy, upstreamUser string
	var noUpstream, passwordStdin, noPassword, resign bool
	var keyFile, keyURL string
	var protect []string
	cmd := &cobra.Command{
		Use:   "set <repo>",
		Short: "Change a repository: name, visibility, description, retention, architectures, browsing, upstreams",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if public && private {
				return usage.Errorf("--public and --private go apart")
			}

			body := map[string]any{}
			if name != "" {
				body["name"] = name
			}

			if public || private {
				body["visibility"] = visibility(public)
			}

			if cmd.Flags().Changed("description") {
				body["description"] = description
			}

			if cmd.Flags().Changed("keep") {
				body["keep_versions"] = keep
			}

			if cmd.Flags().Changed("browse") {
				body["browse"] = browse
			}

			if upstream != "" && noUpstream {
				return usage.Errorf("--upstream and --no-upstream go apart")
			}

			if upstream != "" {
				body["upstream"] = upstream
			}

			if noUpstream {
				body["upstream"] = ""
			}

			if cmd.Flags().Changed("private-name") {
				body["upstream_private"] = usage.SplitList(privateNames)
			}

			if cmd.Flags().Changed("proxy") {
				body["proxy"] = proxy
			}

			if cmd.Flags().Changed("protect") {
				body["protected_tags"] = usage.SplitList(protect)
			}

			if cmd.Flags().Changed("upstream-user") {
				body["upstream_username"] = upstreamUser
			}

			if noPassword {
				body["upstream_password"] = ""
			}

			if err := upstreamKey(body, keyFile, keyURL); err != nil {
				return err
			}

			if cmd.Flags().Changed("resign") {
				body["resign"] = resign
			}

			if passwordStdin {
				password, err := readSecretLine(cmd)
				if err != nil {
					return err
				}

				body["upstream_password"] = password
			}

			if cmd.Flags().Changed("arch") {
				body["architectures"] = usage.SplitList(arches)
			}

			if key != "" {
				body["signing_key"] = key
			}

			if sign != "" {
				body["sign_packages"] = sign
			}

			if len(body) == 0 {
				return usage.Errorf("nothing to change")
			}

			c, err := f.client()
			if err != nil {
				return err
			}

			var info repoInfo
			if err := c.Do(cmd.Context(), "PATCH", repoPath(args[0]), body, &info); err != nil {
				return err
			}

			return printRepo(cmd.OutOrStdout(), f.asJSON, &info)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "new name")
	cmd.Flags().StringVar(&description, "description", "", "new description")
	cmd.Flags().BoolVar(&public, "public", false, "anyone may read it")
	cmd.Flags().BoolVar(&private, "private", false, "only the project's tokens read it")
	cmd.Flags().StringVar(&key, "key", "", "sign with this key from now on, every index is signed again")
	cmd.Flags().StringVar(&sign, "sign", "", "sign uploaded rpm and pacman packages: off, unsigned (rpm only) or all")
	cmd.Flags().IntVar(&keep, "keep", 0, "versions of a package each dist keeps, tags of each image for oci, 0 for all")
	cmd.Flags().StringSliceVar(&arches, "arch", nil, archHelp+", --arch= for the defaults")
	cmd.Flags().BoolVar(&browse, "browse", false, "list its directories to a browser, --browse=false to stop")
	cmd.Flags().StringVar(&upstream, "upstream", "", upstreamHelp)
	cmd.Flags().BoolVar(&noUpstream, "no-upstream", false, "an npm or pypi repository's own packages alone, the cache dropped")
	cmd.Flags().StringSliceVar(&privateNames, "private-name", nil, privateHelp+", --private-name= for none")
	cmd.Flags().StringVar(&proxy, "proxy", "", proxyHelp)
	cmd.Flags().StringVar(&upstreamUser, "upstream-user", "", upstreamUserHelp+", --upstream-user= for none")
	cmd.Flags().BoolVar(&passwordStdin, "upstream-password-stdin", false, upstreamPasswordHelp)
	cmd.Flags().BoolVar(&noPassword, "no-upstream-password", false, "drop the upstream's password")
	cmd.Flags().BoolVar(&resign, "resign", false, resignHelp+", --resign=false to stop")
	cmd.Flags().StringVar(&keyFile, "upstream-key-file", "", upstreamKeyFileHelp)
	cmd.Flags().StringVar(&keyURL, "upstream-key-url", "", upstreamKeyURLHelp)
	cmd.Flags().StringSliceVar(&protect, "protect", nil,
		"a tag of an oci repository --keep never drops, a glob as release-*, repeated, --protect= for none")

	return cmd
}

func visibility(public bool) string {
	if public {
		return string(repomodel.Public)
	}

	return string(repomodel.Private)
}

func newRepoSetupCmd(f *remoteFlags) *cobra.Command {
	var format, dist, component, token, mode, key string
	cmd := &cobra.Command{
		Use:   "setup <repo>",
		Short: "Print how a machine is pointed at a repository and installs from it",
		Long: `Print the steps that point a machine's apt, dnf, pacman, apk or Bundler at the
repository, npm's, Bundler's, pip's and uv's too, for --format (a system repository holding several) and --dist (the first
the repository holds when not given). A
private repository is read with an access token: --token writes one into
the steps, PKGYARD_READ_TOKEN too, else they carry <TOKEN>. The token is
written in here, it is not sent to the server.

An OS mirror's steps rewrite the sources that name its upstream, --mode
replace, for a distribution's repository. --mode add makes it a repository
of its own instead, for an upstream the machine does not name yet: its
--dist and --component (the targets it keeps fresh when not given), the
upstream's key from --key-url.`,
		Example: `  pkgyard repo setup app --format apt --dist bookworm
  pkgyard repo setup app --format rpm --token "$READ_TOKEN" > setup.sh
  pkgyard repo setup vendor-mirror --mode add --key-url https://vendor.example/key.gpg`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			var out struct {
				Format string `json:"format"`
				Dist   string `json:"dist"`
				Steps  []struct {
					Title string `json:"title"`
					Code  string `json:"code"`
				} `json:"steps"`
			}
			path := apiclient.Query(repoPath(args[0])+"/setup", "format", format, "dist", dist, "component", component,
				"mode", mode, "key", key)
			if err := c.Do(cmd.Context(), "GET", path, nil, &out); err != nil {
				return err
			}

			token = cmp.Or(token, os.Getenv("PKGYARD_READ_TOKEN"))
			for i := range out.Steps {
				if token != "" {
					out.Steps[i].Code = strings.ReplaceAll(out.Steps[i].Code, "<TOKEN>", token)
				}
			}

			if f.asJSON {
				return printJSON(cmd.OutOrStdout(), out)
			}

			// Plain text a shell runs as it is: each step a comment and its commands.
			w := cmd.OutOrStdout()
			for i, s := range out.Steps {
				if i > 0 {
					_, _ = fmt.Fprintln(w)
				}

				_, _ = fmt.Fprintf(w, "# %d. %s\n%s\n", i+1, s.Title, s.Code)
			}

			return nil
		},
	}
	cmd.Flags().StringVar(&format, "format", "", "apt, rpm, arch or apk, the one the repository holds when not given")
	cmd.Flags().StringVar(&dist, "dist", "", "the suite, release or branch")
	cmd.Flags().StringVar(&component, "component", "", "the component, or the apk repository")
	cmd.Flags().StringVar(&token, "token", "", "an access token to write into the steps of a private repository")
	cmd.Flags().StringVar(&mode, "mode", "", "an OS mirror's: replace the upstream in the sources (the default) or add "+
		"it as a repository")
	cmd.Flags().StringVar(&key, "key-url", "", "with --mode add, where the upstream publishes the key it signs with")

	return cmd
}

// upstreamHelp says what --upstream sets.
const upstreamHelp = "where an npm, gem, pypi or oci repository fetches what it does not hold, as " +
	"https://registry.npmjs.org, https://rubygems.org, https://pypi.org/simple or https://registry-1.docker.io"

// proxyHelp says what --proxy picks, for a repository's upstream and a webhook.
const proxyHelp = "the proxy of the server's outbound.proxies it goes out through, by name, direct for none"

// privateHelp says what --private-name sets.
const privateHelp = "a name an npm or pypi repository never asks of its upstream, a scope as @acme or a name " +
	"ending in * as acme-* for every name under it, repeated or comma separated"
