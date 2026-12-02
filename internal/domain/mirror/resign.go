package mirror

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/pgp"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	mirrormodel "github.com/yousysadmin/pkgyard/internal/models/mirror"
	"github.com/yousysadmin/pkgyard/internal/pkgformat/apk"
	"github.com/yousysadmin/pkgyard/internal/pkgformat/arch"
)

// ResignFormats are the formats a mirror signs again with its own key, so a machine is set up for it as for a
// repository of its own: apt's InRelease and Release.gpg, rpm's repomd.xml.asc, pacman's databases and package
// signatures, apk's APKINDEX. Everything else is named by its digest in what is signed and served as it is.
var ResignFormats = []string{"apt", "rpm", "arch", "apk"}

// ErrNotVerified is an upstream's index whose signature is not by the keys the mirror trusts for it.
var ErrNotVerified = errors.New("the upstream's index is not signed by the keys the mirror trusts")

// keyringCache keeps the upstreams' keyrings parsed, by their armored text.
var keyringCache sync.Map

// keyringOf parses the keys an upstream signs with, once.
func keyringOf(up *mirrormodel.Upstream) (*pgp.Keyring, error) {
	if up.Key == "" {
		return nil, errors.New("the mirror has no key of the upstream to check its indexes with")
	}

	if ring, ok := keyringCache.Load(up.Key); ok {
		return ring.(*pgp.Keyring), nil
	}

	ring, err := pgp.ParseKeyring([]byte(up.Key))
	if err != nil {
		return nil, err
	}

	keyringCache.Store(up.Key, ring)

	return ring, nil
}

// KeyFingerprints are the fingerprints of the keys an upstream signs with, none when it has no key.
func KeyFingerprints(up *mirrormodel.Upstream) []string {
	ring, err := keyringOf(up)
	if err != nil {
		return nil
	}

	return ring.Fingerprints()
}

// ArchDatabase is the name of the pacman database a mirror's upstream serves, laid out as pkgyard's and most
// repositories of their own are, <arch>/<name>.db: the last segment of its address, the one before it for a
// pkgyard repository's format directory, /r/<project>/<name>/arch.
func ArchDatabase(up *mirrormodel.Upstream) string {
	u, err := url.Parse(up.URL)
	if err != nil {
		return ""
	}

	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	name := segs[len(segs)-1]
	if name == "arch" && len(segs) > 1 {
		name = segs[len(segs)-2]
	}

	return name
}

// The paths a mirror signing again answers itself.
type resignKind int

const (
	notResigned resignKind = iota
	aptInRelease
	aptReleaseSig
	rpmRepomdSig
	archDB
	archDBSig
	archPackageSig
	apkIndex
)

// archDBSuffixes are the names a pacman database is asked for by, after <name>: the database and the files one, by
// their short name and their archive's.
var archDBSuffixes = []string{".db", ".files", ".db.tar.gz", ".files.tar.gz", ".db.tar.xz", ".files.tar.xz",
	".db.tar.zst", ".files.tar.zst"}

// resignOf says what a path asked of a mirror signing again is and the upstream's path of it: a pacman database
// asked by the repository's own name is the upstream's database.
func resignOf(up *mirrormodel.Upstream, p, name string) (resignKind, string) {
	if !up.Resign || !osPath.MatchString(p) {
		return notResigned, ""
	}

	file := path.Base(p)
	switch up.Format {
	case "apt":
		if path.Dir(p) == "." {
			return notResigned, ""
		}

		switch file {
		case "InRelease":
			return aptInRelease, p
		case "Release.gpg":
			return aptReleaseSig, p
		}
	case "rpm":
		if file == "repomd.xml.asc" && (p == "repodata/"+file || strings.HasSuffix(p, "/repodata/"+file)) {
			return rpmRepomdSig, p
		}
	case "arch":
		stem, sig := strings.CutSuffix(file, ".sig")
		if strings.Contains(stem, ".pkg.tar.") {
			if sig {
				return archPackageSig, p
			}

			return notResigned, ""
		}

		for _, suffix := range archDBSuffixes {
			if stem == name+suffix {
				upstream := path.Join(path.Dir(p), ArchDatabase(up)+suffix)
				if sig {
					return archDBSig, upstream + ".sig"
				}

				return archDB, upstream
			}
		}
	case "apk":
		if file == "APKINDEX.tar.gz" {
			return apkIndex, p
		}
	}

	return notResigned, ""
}

// Resigned reports whether a path of an upstream is one a mirror signing again answers itself, name the
// repository's.
func Resigned(up *mirrormodel.Upstream, p, name string) bool {
	kind, _ := resignOf(up, p, name)

	return kind != notResigned
}

// keyMax bounds a key fetched from the upstream.
const keyMax = 1 << 20

// FetchKey fetches the keys an upstream signs with from where it publishes them, through the upstream's proxy and
// address guard, its credentials sent when the address is the upstream's own origin.
func (m *Mirror) FetchKey(ctx context.Context, up *mirrormodel.Upstream, rawURL string) ([]byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return nil, errors.New("the key's address must be an http or https address without credentials")
	}

	client, err := m.clients.Client(up.Proxy)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}

	req.Header.Set("User-Agent", "pkgyard-mirror")
	password, err := m.password(up)
	if err != nil {
		return nil, err
	}

	authorize(req, up, password)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %d", u.Redacted(), resp.StatusCode)
	}

	return io.ReadAll(io.LimitReader(resp.Body, keyMax))
}

// lru keeps the last few results by key, made once.
type lru struct {
	sync.Mutex
	size  int
	order []string
	items map[string][]byte
}

func newLRU(size int) *lru { return &lru{size: size, items: map[string][]byte{}} }

// do answers what build made for key, once.
func (l *lru) do(key string, build func() ([]byte, error)) ([]byte, error) {
	l.Lock()
	out, ok := l.items[key]
	l.Unlock()
	if ok {
		return out, nil
	}

	out, err := build()
	if err != nil {
		return nil, err
	}

	l.Lock()
	if _, seen := l.items[key]; !seen {
		l.order = append(l.order, key)
		if len(l.order) > l.size {
			delete(l.items, l.order[0])
			l.order = l.order[1:]
		}
	}

	l.items[key] = out
	l.Unlock()

	return out, nil
}

// signed keeps what was signed again, databases apart as they are larger, by the keys that checked it, the key that
// signed it and the upstream's files, so a busy index is not signed per request.
var (
	signed    = newLRU(256)
	databases = newLRU(8)
)

// Resign answers a path a mirror signing again answers itself, the upstream's index checked against the keys it
// signs with and signed by signer, name the repository's. An index the keys did not sign is a 502, nothing
// unchecked is signed.
func (m *Mirror) Resign(c fiber.Ctx, up *mirrormodel.Upstream, p string, public bool, signer *pgp.Key,
	name string,
) error {
	kind, upstream := resignOf(up, p, name)
	body, err := m.resigned(c.Context(), up, kind, upstream, signer)
	if errors.Is(err, ErrNotListed) {
		return response.NotFound(c, "not found")
	}

	if errors.Is(err, ErrUpstream) || errors.Is(err, ErrNotVerified) {
		m.rt.Log.Warn("mirror index not signed again", "path", p, "err", err)

		return response.Coded(c, fiber.StatusBadGateway, err.Error())
	}

	if err != nil {
		return response.Internal(c, err)
	}

	ctype := fiber.MIMEOctetStream
	switch kind {
	case aptInRelease:
		ctype = "text/plain; charset=utf-8"
	case aptReleaseSig, rpmRepomdSig:
		ctype = "application/pgp-signature"
	case apkIndex:
		ctype = "application/gzip"
	}

	c.Set(fiber.HeaderContentType, ctype)
	c.Set(fiber.HeaderCacheControl, cacheControl(public, false))

	return c.Send(body)
}

// resigned is what a path a mirror signs again answers, read of the upstream at upstream.
func (m *Mirror) resigned(ctx context.Context, up *mirrormodel.Upstream, kind resignKind, upstream string,
	signer *pgp.Key,
) ([]byte, error) {
	ring, err := keyringOf(up)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotVerified, err)
	}

	// What was checked by other keys, or signed by another, is checked and signed again.
	checked := fmt.Sprintf("%x/%s/", sha256.Sum256([]byte(up.Key)), signer.Fingerprint())
	notVerified := func(err error) error { return fmt.Errorf("%w: %s: %w", ErrNotVerified, upstream, err) }

	switch kind {
	case aptInRelease:
		e, body, err := m.read(ctx, up, upstream, releaseMax)
		if err != nil {
			return nil, err
		}

		return signed.do(checked+e.BlobHash, func() ([]byte, error) {
			text, err := ring.VerifyClearSigned(body)
			if err != nil {
				return nil, notVerified(err)
			}

			return signer.ClearSign(text)
		})
	case aptReleaseSig, rpmRepomdSig:
		data := path.Dir(upstream) + "/Release"
		if kind == rpmRepomdSig {
			data = strings.TrimSuffix(upstream, ".asc")
		}

		index, indexBody, err := m.read(ctx, up, data, releaseMax)
		if err != nil {
			return nil, err
		}

		sig, sigBody, err := m.read(ctx, up, upstream, releaseMax)
		if err != nil {
			return nil, err
		}

		return signed.do(checked+index.BlobHash+"/"+sig.BlobHash, func() ([]byte, error) {
			if err := ring.Verify(indexBody, sigBody); err != nil {
				return nil, notVerified(err)
			}

			return signer.DetachSign(indexBody)
		})
	case archDB, archDBSig:
		db := strings.TrimSuffix(upstream, ".sig")
		rewritten, err := m.archDatabase(ctx, up, ring, checked, db)
		if err != nil {
			return nil, err
		}

		if kind == archDB {
			return rewritten, nil
		}

		sum := sha256.Sum256(rewritten)

		return signed.do(checked+fmt.Sprintf("%x", sum), func() ([]byte, error) {
			return signer.DetachSignBinary(rewritten)
		})
	case archPackageSig:
		pkg, err := m.Get(ctx, up, strings.TrimSuffix(upstream, ".sig"))
		if err != nil {
			return nil, err
		}

		if pkg.Status != http.StatusOK {
			return nil, ErrNotListed
		}

		sig, sigBody, err := m.read(ctx, up, upstream, keyMax)
		if err != nil {
			return nil, err
		}

		return signed.do(checked+pkg.BlobHash+"/"+sig.BlobHash, func() ([]byte, error) {
			if err := m.withBlob(ctx, pkg, func(r io.Reader) error { return ring.VerifyReader(r, sigBody) }); err != nil {
				if errors.Is(err, ErrUpstream) {
					return nil, err
				}

				return nil, notVerified(err)
			}

			var out []byte
			err := m.withBlob(ctx, pkg, func(r io.Reader) error {
				var err error
				out, err = signer.DetachSignReader(r)

				return err
			})

			return out, err
		})
	case apkIndex:
		e, body, err := m.read(ctx, up, upstream, apkIndexMax)
		if err != nil {
			return nil, err
		}

		return signed.do(checked+e.BlobHash, func() ([]byte, error) {
			out, err := apk.ResignIndex(body, ring.VerifyPKCS1, signer, e.FetchedAt)
			if err != nil {
				return nil, notVerified(err)
			}

			return out, nil
		})
	}

	return nil, ErrNotListed
}

// The sizes an index is read whole to, a pacman database and an APKINDEX being larger than a Release.
const (
	archDBMax   = 256 << 20
	apkIndexMax = 64 << 20
)

// archDatabase is the upstream's pacman database at db, checked against its .sig, without the signatures it
// carries of the packages.
func (m *Mirror) archDatabase(ctx context.Context, up *mirrormodel.Upstream, ring *pgp.Keyring, checked,
	db string,
) ([]byte, error) {
	e, body, err := m.read(ctx, up, db, archDBMax)
	if err != nil {
		return nil, err
	}

	sig, sigBody, err := m.read(ctx, up, db+".sig", keyMax)
	if err != nil {
		return nil, err
	}

	return databases.do(checked+e.BlobHash+"/"+sig.BlobHash, func() ([]byte, error) {
		if err := ring.Verify(body, sigBody); err != nil {
			return nil, fmt.Errorf("%w: %s: %w", ErrNotVerified, db, err)
		}

		return arch.WithoutSignatures(body)
	})
}

// withBlob streams a kept file to read.
func (m *Mirror) withBlob(ctx context.Context, e *mirrormodel.Entry, read func(io.Reader) error) error {
	rc, _, err := m.rt.Blob.Open(ctx, e.BlobHash)
	if err != nil {
		return fmt.Errorf("%w: %s is lost from the store", ErrUpstream, e.Path)
	}

	defer func() { _ = rc.Close() }()

	return read(rc)
}

// read gets a path through the cache and reads it whole up to max, ErrNotListed when the upstream has no such file.
func (m *Mirror) read(ctx context.Context, up *mirrormodel.Upstream, p string, max int64) (*mirrormodel.Entry,
	[]byte, error,
) {
	e, err := m.Get(ctx, up, p)
	if err != nil {
		return nil, nil, err
	}

	if e.Status != http.StatusOK {
		return nil, nil, ErrNotListed
	}

	body := readEntry(ctx, m.rt, e, max)
	if body == nil {
		return nil, nil, fmt.Errorf("%w: %s is lost from the store", ErrUpstream, p)
	}

	return e, body, nil
}

// CheckRelease checks an apt InRelease a refresh fetched against the keys the upstream signs with, for a mirror
// that signs it again.
func CheckRelease(up *mirrormodel.Upstream, body []byte) error {
	if !up.Resign {
		return nil
	}

	ring, err := keyringOf(up)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrNotVerified, err)
	}

	if _, err := ring.VerifyClearSigned(body); err != nil {
		return fmt.Errorf("%w: %w", ErrNotVerified, err)
	}

	return nil
}
