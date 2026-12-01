package npm

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"maps"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/response"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
)

// FieldManifest is the package fields' key of a version's manifest, the package.json npm published with its dist.
const FieldManifest = "manifest"

// abbreviatedKeys are what the abbreviated document keeps of a manifest, what installing needs.
var abbreviatedKeys = []string{"name", "version", "dependencies", "optionalDependencies", "devDependencies",
	"bundleDependencies", "peerDependencies", "peerDependenciesMeta", "bin", "directories", "engines", "cpu", "os",
	"deprecated", "funding", "license", "_hasShrinkwrap", "hasInstallScript", "dist"}

// packument builds a package's document from the versions held, oldest first: each manifest with its dist pointed
// at the registry, the dist-tags that name a version held, latest the newest when none names it, and when each was
// published. The abbreviated one keeps what installing needs.
func packument(name string, versions []*repomodel.Package, tags map[string]string, base string,
	abbreviated bool,
) ([]byte, error) {
	docs := map[string]any{}
	times := map[string]any{}
	for _, p := range versions {
		manifest := map[string]any{}
		if m, ok := p.Fields[FieldManifest].(map[string]any); ok {
			manifest = maps.Clone(m)
		}

		manifest["name"], manifest["version"] = name, p.Version
		manifest["dist"] = dist(p, base, manifest["dist"])
		if abbreviated {
			kept := map[string]any{}
			for _, k := range abbreviatedKeys {
				if v, ok := manifest[k]; ok {
					kept[k] = v
				}
			}

			manifest = kept
		}

		docs[p.Version] = manifest
		times[p.Version] = p.CreatedAt.UTC().Format(time.RFC3339Nano)
	}

	distTags := map[string]string{}
	for tag, v := range tags {
		if _, ok := docs[v]; ok {
			distTags[tag] = v
		}
	}

	newest := versions[len(versions)-1]
	if _, ok := distTags["latest"]; !ok {
		distTags["latest"] = newest.Version
	}

	modified := newest.CreatedAt.UTC().Format(time.RFC3339Nano)
	if abbreviated {
		return response.Marshal(map[string]any{"name": name, "modified": modified, "dist-tags": distTags,
			"versions": docs})
	}

	times["created"] = versions[0].CreatedAt.UTC().Format(time.RFC3339Nano)
	times["modified"] = modified

	return response.Marshal(map[string]any{"_id": name, "_rev": rev(versions), "name": name, "dist-tags": distTags,
		"versions": docs, "time": times})
}

// rev names the document as it is, what npm unpublish writes back against: its versions, each published once.
func rev(versions []*repomodel.Package) string {
	h := sha256.New()
	for _, p := range versions {
		h.Write([]byte(p.Version + "\n"))
	}

	return "1-" + hex.EncodeToString(h.Sum(nil))[:16]
}

// dist is a version's dist: the tarball at the registry and its digests, the published dist's sizes kept.
func dist(p *repomodel.Package, base string, published any) map[string]any {
	out := map[string]any{}
	if d, ok := published.(map[string]any); ok {
		for _, k := range []string{"fileCount", "unpackedSize"} {
			if v, ok := d[k]; ok {
				out[k] = v
			}
		}
	}

	out["tarball"] = base + p.Path
	out["shasum"] = p.SHA1
	if raw, err := hex.DecodeString(p.SHA512); err == nil {
		out["integrity"] = "sha512-" + base64.StdEncoding.EncodeToString(raw)
	}

	return out
}
