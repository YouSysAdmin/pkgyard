package pkg

import (
	"context"
	"errors"
	"fmt"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/database"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
)

// ErrExists is a package whose row is already there, which each client is told in its own words.
var ErrExists = errors.New("the package is already there")

// Commit stores a spooled file and its row: the blob put and checked against the spool's hash, its digests filled
// in, then the row created. ErrExists for a row already there.
func Commit(ctx context.Context, rt *env.Runtime, sp *Spooled, p *repomodel.Package, userID string) error {
	hash, size, err := rt.Blob.Put(ctx, sp.Reader())
	if err != nil {
		return err
	}

	if hash != sp.SHA256 {
		return fmt.Errorf("blob store hashed the upload as %s, not %s", hash, sp.SHA256)
	}

	p.BlobHash, p.Size, p.MD5, p.SHA1, p.SHA512 = hash, size, sp.MD5, sp.SHA1, sp.SHA512
	if err := rt.Store.Package.Create(ctx, p, userID); err != nil {
		if database.UniqueViolation(err, "") {
			return ErrExists
		}

		return err
	}

	return nil
}
