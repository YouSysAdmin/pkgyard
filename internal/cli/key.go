package cli

import (
	"fmt"
	"net/url"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/yousysadmin/pkgyard/internal/cli/usage"
	keymodel "github.com/yousysadmin/pkgyard/internal/models/signingkey"
)

func newKeyCmd() *cobra.Command {
	var f remoteFlags
	cmd := usage.Parent("key", "Manage the OpenPGP keys the project's repositories are signed with")
	cmd.Long = `A repository signs its indexes with a key of its project. A repository made
without naming one signs with the project's key "default", made then.
The private half never leaves the server.`
	f.bind(cmd)

	cmd.AddCommand(newKeyListCmd(&f), newKeyShowCmd(&f), newKeyCreateCmd(&f),
		deleteCmd(&f, "delete", "key", "Delete a key no repository signs with", "/api/v1/keys/", escapedRef))

	return cmd
}

func newKeyListCmd(f *remoteFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the keys",
		Args:  usage.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			keys, err := get[[]*keymodel.Key](cmd.Context(), c, "GET", "/api/v1/keys", nil, "keys")
			if err != nil {
				return err
			}

			if f.asJSON {
				return printJSON(cmd.OutOrStdout(), keys)
			}

			rows := make([][]string, 0, len(keys))
			for _, k := range keys {
				rows = append(rows, []string{k.Name, k.Algorithm, k.Fingerprint, strconv.Itoa(k.Repos), ago(&k.CreatedAt)})
			}

			table(cmd.OutOrStdout(), []string{"NAME", "ALGORITHM", "FINGERPRINT", "REPOS", "CREATED"}, rows)

			return nil
		},
	}
}

func newKeyShowCmd(f *remoteFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "show <key>",
		Short: "Print a key's public half, armored",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			k, err := get[*keymodel.Key](cmd.Context(), c, "GET", "/api/v1/keys/"+url.PathEscape(args[0]), nil, "key")
			if err != nil {
				return err
			}

			if f.asJSON {
				return printJSON(cmd.OutOrStdout(), k)
			}

			_, err = fmt.Fprint(cmd.OutOrStdout(), k.PublicKey)

			return err
		},
	}
}

func newKeyCreateCmd(f *remoteFlags) *cobra.Command {
	var algorithm, importFile string
	cmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Make a key on the server, or import one with --import",
		Example: `  pkgyard key create release --algorithm ed25519
  gpg --export-secret-keys --armor ops@example.com | pkgyard key create ops --import -`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{"name": args[0]}
			if algorithm != "" {
				body["algorithm"] = algorithm
			}

			if importFile != "" {
				data, err := usage.ReadArg(cmd.InOrStdin(), importFile, 1<<16)
				if err != nil {
					return err
				}

				body["private_key"] = string(data)
			}

			c, err := f.client()
			if err != nil {
				return err
			}

			k, err := get[*keymodel.Key](cmd.Context(), c, "POST", "/api/v1/keys", body, "key")
			if err != nil {
				return err
			}

			if f.asJSON {
				return printJSON(cmd.OutOrStdout(), k)
			}

			printLine(cmd.OutOrStdout(), "%s  %s  %s\n", k.Name, k.Algorithm, k.Fingerprint)

			return nil
		},
	}
	cmd.Flags().StringVar(&algorithm, "algorithm", "", "rsa4096 or ed25519, the server's signing.algorithm when not given")
	cmd.Flags().StringVar(&importFile, "import", "", "an unprotected armored private key to import, - for stdin")

	return cmd
}
