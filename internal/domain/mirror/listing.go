package mirror

import (
	"archive/tar"
	"bufio"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"unsafe"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	mirrormodel "github.com/yousysadmin/pkgyard/internal/models/mirror"
	"github.com/yousysadmin/pkgyard/internal/pkgformat"
)

// Listed is a package an OS mirror's upstream offers, read out of an index the mirror keeps: its name, version and
// architecture, the target it is listed in (in the format's words, as a refresh names it), its path at the upstream
// and its size.
type Listed struct {
	Name    string
	Version string
	Arch    string
	Target  string
	Path    string
	Size    int64
}

const (
	// listingMax bounds what an index is read to, decompressed.
	listingMax = 256 << 20

	// listingMaxEntries bounds the packages read out of one index, past it the index lists nothing.
	listingMaxEntries = 1 << 18

	// listingMaxTotal bounds the packages a listing holds across the indexes of a mirror.
	listingMaxTotal = 1 << 20

	// listingsWeight bounds what the listings kept weigh in all.
	listingsWeight = 256 << 20
)

// errTooManyListed is an index listing more packages than listingMaxEntries.
var errTooManyListed = errors.New("the index lists too many packages")

var (
	// listings keeps the last indexes read, by format and blob, an index named by its digest never changing.
	listings = newWeighedLRU(16, listingsWeight, weighListed)

	// merged keeps the last listings of whole mirrors, sorted, by format and the blobs of their indexes.
	merged = newWeighedLRU(16, listingsWeight, weighListed)
)

// weighListed is about what a list holds in memory.
func weighListed(list []Listed) int64 {
	n := int64(cap(list)) * int64(unsafe.Sizeof(Listed{}))
	for _, l := range list {
		n += int64(len(l.Name) + len(l.Version) + len(l.Arch) + len(l.Target) + len(l.Path))
	}

	return n
}

// appendListed adds a package to what an index lists, refused past listingMaxEntries.
func appendListed(out []Listed, l Listed) ([]Listed, error) {
	if len(out) >= listingMaxEntries {
		return out, errTooManyListed
	}

	return append(out, l), nil
}

// Listing reads what an OS mirror's upstream offers out of the indexes the mirror keeps: apt's Packages of each dist
// its Release lists, rpm's primary, pacman's databases, APKINDEX. Nothing is fetched, an index not kept yet lists
// nothing. The list is sorted by compare and shared between callers, read only.
func Listing(ctx context.Context, rt *env.Runtime, repoID, format string, compare func(a, b Listed) int) ([]Listed,
	error) {
	type index struct {
		entry  *mirrormodel.Entry
		target string
		dir    string
	}

	var indexes []index
	switch format {
	case "apt":
		entries, err := rt.Store.Mirror.Entries(ctx, repoID, format, "dists/")
		if err != nil {
			return nil, err
		}

		for _, e := range aptPackagesFiles(ctx, rt, entries) {
			indexes = append(indexes, index{e.entry, e.target, ""})
		}
	case "rpm":
		repomds, err := rt.Store.Mirror.IndexEntries(ctx, repoID, format, []string{"repodata/repomd.xml"})
		if err != nil {
			return nil, err
		}

		for _, r := range repomds {
			dir := strings.TrimSuffix(r.Path, "repodata/repomd.xml")
			repomd, _ := readEntry(ctx, rt, r, releaseMax)
			href := primaryOf(repomd)
			if href == "" {
				continue
			}

			e, err := rt.Store.Mirror.Entry(ctx, repoID, format, dir+href)
			if err != nil {
				return nil, err
			}

			if e != nil && e.Status == http.StatusOK {
				indexes = append(indexes, index{e, strings.TrimSuffix(dir, "/"), dir})
			}
		}
	case "arch", "apk":
		suffix := ".db"
		if format == "apk" {
			suffix = "/APKINDEX.tar.gz"
		}

		entries, err := rt.Store.Mirror.IndexEntries(ctx, repoID, format, []string{suffix})
		if err != nil {
			return nil, err
		}

		for _, e := range entries {
			dir := path.Dir(e.Path)
			target := dir
			if format == "arch" {
				target = strings.Replace(dir, "/os/", "/", 1)
			}

			indexes = append(indexes, index{e, target, dir + "/"})
		}
	default:
		return nil, nil
	}

	var key strings.Builder
	key.WriteString(format)
	for _, ix := range indexes {
		key.WriteString("/" + ix.entry.BlobHash + ":" + ix.target + ":" + ix.dir)
	}

	return merged.do(key.String(), func() ([]Listed, error) {
		var out []Listed
		for _, ix := range indexes {
			list, err := listed(ctx, rt, format, ix.entry)
			if err != nil {
				continue
			}

			for _, l := range list {
				if len(out) >= listingMaxTotal {
					break
				}

				l.Target, l.Path = ix.target, ix.dir+l.Path
				out = append(out, l)
			}
		}

		slices.SortFunc(out, compare)

		return slices.Clip(out), nil
	})
}

// listed reads one index, from the cache of those read when it was read before.
func listed(ctx context.Context, rt *env.Runtime, format string, e *mirrormodel.Entry) ([]Listed, error) {
	return listings.do(format+"/"+e.BlobHash, func() ([]Listed, error) {
		rc, _, err := rt.Blob.Open(ctx, e.BlobHash)
		if err != nil {
			return nil, err
		}

		defer func() { _ = rc.Close() }()

		plain, err := pkgformat.Decompress(rc)
		if err != nil {
			return nil, err
		}

		defer func() { _ = plain.Close() }()

		r := io.LimitReader(plain, listingMax)
		switch format {
		case "apt":
			return readPackages(r)
		case "rpm":
			return readPrimary(r)
		case "arch":
			return readPacmanDB(r)
		case "apk":
			return readAPKIndex(r)
		}

		return nil, nil
	})
}

// aptIndex is a Packages file of a dist the mirror keeps and the target it is, dist/component/arch.
type aptIndex struct {
	entry  *mirrormodel.Entry
	target string
}

// aptPackagesFiles finds, for each dist whose Release the mirror keeps, the Packages it lists that are kept too, by
// their name or by their hash, one per component and architecture.
func aptPackagesFiles(ctx context.Context, rt *env.Runtime, entries []*mirrormodel.Entry) []aptIndex {
	kept := make(map[string]*mirrormodel.Entry, len(entries))
	for _, e := range entries {
		kept[e.Path] = e
	}

	var out []aptIndex
	for _, e := range entries {
		dir, name := path.Split(e.Path)
		if name != "InRelease" && name != "Release" {
			continue
		}

		if _, both := kept[dir+"InRelease"]; both && name == "Release" {
			continue
		}

		dist := strings.TrimSuffix(strings.TrimPrefix(dir, "dists/"), "/")
		release, _ := readEntry(ctx, rt, e, releaseMax)
		hashes := releaseHashes(release, "SHA256")
		seen := map[string]bool{}
		for _, ext := range []string{".xz", ".gz", ""} {
			for listed, digest := range hashes {
				stem, ok := strings.CutSuffix(listed, "/Packages"+ext)
				component, arch, isBinary := strings.Cut(stem, "/binary-")
				if !ok || !isBinary || seen[stem] {
					continue
				}

				for _, p := range []string{dir + listed, dir + stem + "/by-hash/SHA256/" + digest} {
					if f, ok := kept[p]; ok {
						seen[stem] = true
						out = append(out, aptIndex{f, dist + "/" + component + "/" + arch})

						break
					}
				}
			}
		}
	}

	return out
}

// readEntry reads a kept file whole, up to max.
func readEntry(ctx context.Context, rt *env.Runtime, e *mirrormodel.Entry, max int64) ([]byte, error) {
	rc, _, err := rt.Blob.Open(ctx, e.BlobHash)
	if err != nil {
		return nil, err
	}

	defer func() { _ = rc.Close() }()

	return io.ReadAll(io.LimitReader(rc, max))
}

// readPackages reads an apt Packages file, its paragraphs' Package, Version, Architecture, Filename and Size.
func readPackages(r io.Reader) ([]Listed, error) {
	var out []Listed
	var cur Listed
	flush := func() error {
		var err error
		if cur.Name != "" && cur.Path != "" {
			out, err = appendListed(out, cur)
		}

		cur = Listed{}

		return err
	}

	br := bufio.NewReaderSize(r, 64<<10)
	for {
		line, err := br.ReadString('\n')
		line = strings.TrimRight(line, "\r\n")
		if strings.TrimSpace(line) == "" {
			if err := flush(); err != nil {
				return nil, err
			}
		} else if key, value, ok := strings.Cut(line, ":"); ok && line[0] != ' ' && line[0] != '\t' {
			value = strings.TrimSpace(value)
			switch key {
			case "Package":
				cur.Name = value
			case "Version":
				cur.Version = value
			case "Architecture":
				cur.Arch = value
			case "Filename":
				cur.Path = value
			case "Size":
				cur.Size, _ = strconv.ParseInt(value, 10, 64)
			}
		}

		if errors.Is(err, io.EOF) {
			if err := flush(); err != nil {
				return nil, err
			}

			return out, nil
		}

		if err != nil {
			return nil, err
		}
	}
}

// primaryOf reads where repomd.xml says the primary metadata is.
func primaryOf(repomd []byte) string {
	var doc struct {
		Data []struct {
			Type     string `xml:"type,attr"`
			Location struct {
				Href string `xml:"href,attr"`
			} `xml:"location"`
		} `xml:"data"`
	}
	if xml.Unmarshal(repomd, &doc) != nil {
		return ""
	}

	for _, d := range doc.Data {
		if d.Type == "primary" {
			return d.Location.Href
		}
	}

	return ""
}

// readPrimary reads rpm's primary metadata package by package, the version as [epoch:]version-release.
func readPrimary(r io.Reader) ([]Listed, error) {
	dec := xml.NewDecoder(r)
	var out []Listed
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return out, nil
		}

		if err != nil {
			return nil, err
		}

		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "package" {
			continue
		}

		var p struct {
			Name    string `xml:"name"`
			Arch    string `xml:"arch"`
			Version struct {
				Epoch string `xml:"epoch,attr"`
				Ver   string `xml:"ver,attr"`
				Rel   string `xml:"rel,attr"`
			} `xml:"version"`
			Size struct {
				Package int64 `xml:"package,attr"`
			} `xml:"size"`
			Location struct {
				Href string `xml:"href,attr"`
			} `xml:"location"`
		}
		if err := dec.DecodeElement(&p, &start); err != nil {
			return nil, err
		}

		version := p.Version.Ver + "-" + p.Version.Rel
		if p.Version.Epoch != "" && p.Version.Epoch != "0" {
			version = p.Version.Epoch + ":" + version
		}

		if out, err = appendListed(out, Listed{Name: p.Name, Version: version, Arch: p.Arch, Path: p.Location.Href,
			Size: p.Size.Package}); err != nil {
			return nil, err
		}
	}
}

// readPacmanDB reads a pacman database, a desc per package with %NAME%, %VERSION%, %ARCH%, %FILENAME% and %CSIZE%.
func readPacmanDB(r io.Reader) ([]Listed, error) {
	var out []Listed
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}

		if err != nil {
			return nil, err
		}

		if path.Base(h.Name) != "desc" {
			continue
		}

		body, err := io.ReadAll(io.LimitReader(tr, 1<<20))
		if err != nil {
			return nil, err
		}

		fields := map[string]string{}
		var key string
		for line := range strings.Lines(string(body)) {
			line = strings.TrimSpace(line)
			switch {
			case line == "":
				key = ""
			case strings.HasPrefix(line, "%") && strings.HasSuffix(line, "%"):
				key = strings.Trim(line, "%")
			case key != "" && fields[key] == "":
				fields[key] = line
			}
		}

		size, _ := strconv.ParseInt(fields["CSIZE"], 10, 64)
		if fields["NAME"] != "" && fields["FILENAME"] != "" {
			if out, err = appendListed(out, Listed{Name: fields["NAME"], Version: fields["VERSION"],
				Arch: fields["ARCH"], Path: fields["FILENAME"], Size: size}); err != nil {
				return nil, err
			}
		}
	}
}

// readAPKIndex reads an APKINDEX.tar.gz, past its signature, its APKINDEX's P, V, A and S lines, the file named
// <name>-<version>.apk beside it.
func readAPKIndex(r io.Reader) ([]Listed, error) {
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, nil
		}

		if err != nil {
			return nil, err
		}

		if h.Name != "APKINDEX" {
			continue
		}

		var out []Listed
		var cur Listed
		flush := func() error {
			var err error
			if cur.Name != "" && cur.Version != "" {
				cur.Path = cur.Name + "-" + cur.Version + ".apk"
				out, err = appendListed(out, cur)
			}

			cur = Listed{}

			return err
		}

		sc := bufio.NewScanner(tr)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			line := sc.Text()
			if line == "" {
				if err := flush(); err != nil {
					return nil, err
				}

				continue
			}

			key, value, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}

			switch key {
			case "P":
				cur.Name = value
			case "V":
				cur.Version = value
			case "A":
				cur.Arch = value
			case "S":
				cur.Size, _ = strconv.ParseInt(value, 10, 64)
			}
		}

		if err := flush(); err != nil {
			return nil, err
		}

		return out, sc.Err()
	}
}
