package cli

import (
	"context"
	"io"

	"github.com/spf13/cobra"

	"github.com/yousysadmin/pkgyard/internal/apiclient"
)

// refFunc resolves what an operator typed, a name or an id, to an id.
type refFunc func(ctx context.Context, c *apiclient.Client, ref string) (string, error)

// literalRef takes what the operator typed as the id, for a thing known by nothing else.
func literalRef(_ context.Context, _ *apiclient.Client, ref string) (string, error) { return ref, nil }

// deleteCmd is "<verb> <noun>": the reference resolved, then DELETE path+id.
func deleteCmd(f *remoteFlags, verb, noun, short, path string, ref refFunc) *cobra.Command {
	return deletion(verb+" <"+noun+">", short, 1, func(ctx context.Context, args []string) (*apiclient.Client, string, error) {
		c, err := f.client()
		if err != nil {
			return nil, "", err
		}

		id, err := ref(ctx, c, args[0])

		return c, path + id, err
	}, nil)
}

// deletion is a command that deletes one thing: target answers the client and the path its arguments name, done
// says so afterwards when there is something to say.
func deletion(use, short string, args int, target func(ctx context.Context, args []string) (*apiclient.Client, string, error),
	done func(w io.Writer, args []string),
) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  exactArgs(args),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, path, err := target(cmd.Context(), args)
			if err != nil {
				return err
			}

			if err := c.Do(cmd.Context(), "DELETE", path, nil, nil); err != nil {
				return err
			}

			if done != nil {
				done(cmd.OutOrStdout(), args)
			}

			return nil
		},
	}
}
