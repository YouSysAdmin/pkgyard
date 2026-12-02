package cli

import (
	"errors"
	"strings"

	"github.com/spf13/cobra"

	"github.com/yousysadmin/pkgyard/internal/apiclient"
	"github.com/yousysadmin/pkgyard/internal/cli/usage"
	"github.com/yousysadmin/pkgyard/internal/core/envflag"
	"github.com/yousysadmin/pkgyard/pkg"
)

// The exit statuses past 1, a failure, and 2, a usage error, that a pipeline may branch on.
const (
	// ExitConflict is a refusal for what is there already: a package version in its place, a name taken.
	ExitConflict = 3

	// ExitDenied is a credential the server does not take, or one that does not allow what was asked.
	ExitDenied = 4

	// ExitPublish is a push --wait whose index failed to publish or was not published in time.
	ExitPublish = 5
)

// ErrPublish marks a publish that failed or did not come in time.
var ErrPublish = errors.New("publish")

// ExitCode maps a command's error to the process exit status.
func ExitCode(err error) int {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, ErrPublish):
		return ExitPublish
	case errors.Is(err, apiclient.ErrConflict):
		return ExitConflict
	case errors.Is(err, apiclient.ErrUnauthorized), errors.Is(err, apiclient.ErrForbidden):
		return ExitDenied
	default:
		return usage.ExitCode(err)
	}
}

// Message is how main reports a failure: what went wrong, a hint where there is an obvious next step,
// and with --debug the request the server refused and its status.
func Message(root *cobra.Command, err error) string {
	msg := err.Error()
	if errors.Is(err, apiclient.ErrUnauthorized) && !strings.Contains(msg, "pkgyard login") {
		msg += ", sign in with pkgyard login"
	}

	apiErr, isAPI := errors.AsType[*apiclient.APIError](err)
	if isAPI && debugging(root) {
		msg += " (" + apiErr.Detail() + ")"
	}

	// The text may be the server's, and through it another operator's.
	return visible(msg)
}

func debugging(root *cobra.Command) bool {
	if f := root.PersistentFlags().Lookup("debug"); f != nil && f.Value.String() == "true" {
		return true
	}

	return envflag.On("PKGYARD_DEBUG")
}

// NewRoot builds the root command.
func NewRoot() *cobra.Command {
	root := usage.Root(pkg.AppName, "Package repositories, the operator CLI", pkg.Version)
	// Only for the moved server commands below, so an old command line reaches the message saying where they went.
	root.PersistentFlags().String("config", "", "")
	_ = root.PersistentFlags().MarkHidden("config")
	root.PersistentFlags().Bool("debug", false, "on failure, say which request the server refused and with what status (or PKGYARD_DEBUG=1)")

	root.AddGroup(
		&cobra.Group{ID: groupOperate, Title: "Operate a server:"},
		&cobra.Group{ID: groupInspect, Title: "Inspect this build:"},
	)

	usage.Add(root, groupOperate, newLoginCmd(), newLogoutCmd(), newRepoCmd(), newPackageCmd(), newPushCmd(), newKeyCmd(), newTokenCmd(), newWebhookCmd(), newProjectCmd(),
		newUserCmd(), newAuditCmd())
	root.AddCommand(moved("serve"), moved("set-password"))
	usage.Add(root, groupInspect, newVersionCmd())

	for _, c := range root.Commands() {
		if p, ok := plurals[c.Name()]; ok {
			c.Aliases = append(c.Aliases, p)
		}
	}

	return root
}

// plurals are the plural of each command that names a kind of object, which works as well as the singular:
// pkgyard projects list is pkgyard project list.
var plurals = map[string]string{
	"project": "projects", "user": "users", "repo": "repos", "package": "packages", "key": "keys", "token": "tokens",
}

// Help groups. cobra panics on a GroupID that is not registered on the parent,
// so NewRoot adds these before any command.
const (
	groupOperate = "operate"
	groupInspect = "inspect"
)

// moved is a server command that lives in pkgyard-server now: hidden, and saying so to a command line or unit file
// that still calls it here.
func moved(name string) *cobra.Command {
	return &cobra.Command{
		Use:                name,
		Hidden:             true,
		DisableFlagParsing: true,
		RunE: func(_ *cobra.Command, _ []string) error {
			return usage.Errorf("%s moved to pkgyard-server: pkgyard-server %s", name, name)
		},
	}
}
