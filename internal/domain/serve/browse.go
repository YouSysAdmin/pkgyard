package serve

import (
	"bytes"
	"cmp"
	_ "embed"
	"fmt"
	"html/template"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/pgp"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
)

//go:embed browse.html
var browseHTML string

var browseTmpl = template.Must(template.New("browse").Parse(browseHTML))

// served is a file the repository answers, for a listing.
type served struct {
	path     string
	size     int64 // -1 when not known without reading it
	modified time.Time
}

// Entry is one line of a directory listing: a file, or a directory with how many files are under it.
type Entry struct {
	Name     string
	Href     string
	Dir      bool
	Files    int
	Size     int64
	Modified time.Time
}

// SizeText is the entry's size for a person, a dash when it is not known.
func (e Entry) SizeText() string {
	if e.Size < 0 {
		return "-"
	}

	return humanSize(e.Size)
}

// ModifiedText is when the entry last changed, in UTC, a dash when never.
func (e Entry) ModifiedText() string {
	if e.Modified.IsZero() {
		return "-"
	}

	return e.Modified.UTC().Format("2006-01-02 15:04")
}

// Crumb is one step of the path above a listing.
type Crumb struct {
	Name string
	Href string
}

type browsePage struct {
	Project    string
	Repo       string
	Formats    []string
	Visibility string
	Path       string
	Crumbs     []Crumb
	Parent     string
	Entries    []Entry
	Dirs       int
	Files      int
}

// browse answers a directory of a repository with a listing of what is under it, a 404 when nothing is.
func (h *Handler) browse(c fiber.Ctx, r *repomodel.Repo, dir string) error {
	all, held, err := h.servedFiles(c, r)
	if err != nil {
		return response.Internal(c, err)
	}

	entries, ok := listDir(all, dir)
	if !ok {
		return response.NotFound(c, "not found")
	}

	page := browsePage{Project: r.Project, Repo: r.Name, Formats: held, Visibility: string(r.Visibility),
		Path: dir, Crumbs: crumbs(r.Name, dir), Entries: entries}
	if dir != "" {
		page.Parent = "../"
	}

	for _, e := range entries {
		if e.Dir {
			page.Dirs++
		} else {
			page.Files++
		}
	}

	var buf bytes.Buffer
	if err := browseTmpl.Execute(&buf, page); err != nil {
		return response.Internal(c, err)
	}

	c.Set(fiber.HeaderCacheControl, response.CacheControl(r.Public(), false))
	c.Set(fiber.HeaderContentType, fiber.MIMETextHTMLCharsetUTF8)
	// The page runs no script and loads nothing from elsewhere.
	c.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src data:")

	return c.Send(buf.Bytes())
}

// isDir reports whether some file of the repository is under dir.
func (h *Handler) isDir(c fiber.Ctx, r *repomodel.Repo, dir string) (bool, error) {
	all, _, err := h.servedFiles(c, r)
	if err != nil {
		return false, err
	}

	_, ok := listDir(all, dir)

	return ok, nil
}

// servedFiles is every file the repository answers by its own path: the keys, the packages with their detached
// signatures and the published indexes, under their format's directory. With them the formats of its packages, sorted.
func (h *Handler) servedFiles(c fiber.Ctx, r *repomodel.Repo) ([]served, []string, error) {
	out := []served{{path: KeyArmored, size: -1}, {path: KeyBinary, size: -1}}
	pkgs, err := h.Runtime.Store.Package.Files(c.Context(), r.ID)
	if err != nil {
		return nil, nil, err
	}

	held := []string{}
	for _, p := range pkgs {
		if !slices.Contains(held, p.Format) {
			held = append(held, p.Format)
		}

		full := p.Format + "/" + p.Path
		out = append(out, served{path: full, size: p.Size, modified: p.CreatedAt})
		if p.DetachedSig {
			out = append(out, served{path: full + ".sig", size: -1, modified: p.CreatedAt})
		}
	}

	slices.Sort(held)
	if slices.Contains(held, "apk") {
		out = append(out, served{path: KeyRSA, size: -1}, served{path: pgp.RSAKeyName(r.SigningKeyFingerprint), size: -1})
	}

	idx, err := h.Runtime.Store.Publish.Files(c.Context(), r.ID)
	if err != nil {
		return nil, nil, err
	}

	for _, f := range idx {
		out = append(out, served{path: f.Format + "/" + f.Path, size: f.Size, modified: f.PublishedAt})
	}

	return out, held, nil
}

// listDir is what is right under dir, directories first, each by name. ok is false when nothing is under it.
func listDir(all []served, dir string) ([]Entry, bool) {
	prefix := ""
	if dir != "" {
		prefix = dir + "/"
	}

	byName := map[string]*Entry{}
	for _, f := range all {
		rest, ok := strings.CutPrefix(f.path, prefix)
		if !ok || rest == "" {
			continue
		}

		name, _, isDir := strings.Cut(rest, "/")
		e := byName[name]
		if e == nil {
			e = &Entry{Name: name, Href: url.PathEscape(name), Dir: isDir}
			if isDir {
				e.Href += "/"
			}

			byName[name] = e
		}

		if f.modified.After(e.Modified) {
			e.Modified = f.modified
		}

		if isDir {
			e.Files++
		} else {
			e.Size = f.size
		}
	}

	if len(byName) == 0 {
		return nil, false
	}

	out := make([]Entry, 0, len(byName))
	for _, e := range byName {
		out = append(out, *e)
	}

	slices.SortFunc(out, func(a, b Entry) int {
		if a.Dir != b.Dir {
			if a.Dir {
				return -1
			}

			return 1
		}

		return strings.Compare(a.Name, b.Name)
	})

	return out, true
}

// crumbs are the links from the repository's root, the first, down to dir, each relative to dir's page.
func crumbs(repo, dir string) []Crumb {
	if dir == "" {
		return []Crumb{{Name: repo, Href: "./"}}
	}

	segs := strings.Split(dir, "/")
	out := []Crumb{{Name: repo, Href: strings.Repeat("../", len(segs))}}
	for i, s := range segs {
		href := cmp.Or(strings.Repeat("../", len(segs)-1-i), "./")

		out = append(out, Crumb{Name: s, Href: href})
	}

	return out
}

// humanSize writes a byte count as a person reads it.
func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}

	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}

	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
