package mirror

import (
	"archive/tar"
	"bufio"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"path"
	"strconv"
	"strings"
	"sync"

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

// listingMax bounds what an index is read to, decompressed.
const listingMax = 1 << 30

// listingCache keeps the last indexes read, by format and blob, an index named by its digest never changing.
var listingCache = struct {
	sync.Mutex
	order []string
	lists map[string][]Listed
}{lists: map[string][]Listed{}}

const listingCacheSize = 16

// Listing reads what an OS mirror's upstream offers out of the indexes the mirror keeps: apt's Packages of each dist
// its Release lists, rpm's primary, pacman's databases, APKINDEX. Nothing is fetched, an index not kept yet lists
// nothing.
func Listing(ctx context.Context, rt *env.Runtime, repoID, format string) ([]Listed, error) {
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
			href := primaryOf(readEntry(ctx, rt, r, releaseMax))
			if href == "" {
				continue
			}

			e, err := rt.Store.Mirror.Entry(ctx, repoID, format, dir+href)
			if err != nil {
				return nil, err
			}

			if e != nil && e.Status == 200 {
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

	var out []Listed
	for _, ix := range indexes {
		list, err := listed(ctx, rt, format, ix.entry)
		if err != nil {
			continue
		}

		for _, l := range list {
			l.Target, l.Path = ix.target, ix.dir+l.Path
			out = append(out, l)
		}
	}

	return out, nil
}

// listed reads one index, from the cache of those read when it was read before.
func listed(ctx context.Context, rt *env.Runtime, format string, e *mirrormodel.Entry) ([]Listed, error) {
	key := format + "/" + e.BlobHash
	listingCache.Lock()
	list, ok := listingCache.lists[key]
	listingCache.Unlock()
	if ok {
		return list, nil
	}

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
		list, err = readPackages(r)
	case "rpm":
		list, err = readPrimary(r)
	case "arch":
		list, err = readPacmanDB(r)
	case "apk":
		list, err = readAPKIndex(r)
	}

	if err != nil {
		return nil, err
	}

	listingCache.Lock()
	if _, seen := listingCache.lists[key]; !seen {
		listingCache.order = append(listingCache.order, key)
		if len(listingCache.order) > listingCacheSize {
			delete(listingCache.lists, listingCache.order[0])
			listingCache.order = listingCache.order[1:]
		}
	}

	listingCache.lists[key] = list
	listingCache.Unlock()

	return list, nil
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
		hashes := releaseHashes(readEntry(ctx, rt, e, releaseMax), "SHA256")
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

// readEntry reads a kept file whole, up to max, nil when it cannot.
func readEntry(ctx context.Context, rt *env.Runtime, e *mirrormodel.Entry, max int64) []byte {
	rc, _, err := rt.Blob.Open(ctx, e.BlobHash)
	if err != nil {
		return nil
	}

	defer func() { _ = rc.Close() }()

	body, err := io.ReadAll(io.LimitReader(rc, max))
	if err != nil {
		return nil
	}

	return body
}

// readPackages reads an apt Packages file, its paragraphs' Package, Version, Architecture, Filename and Size.
func readPackages(r io.Reader) ([]Listed, error) {
	var out []Listed
	var cur Listed
	flush := func() {
		if cur.Name != "" && cur.Path != "" {
			out = append(out, cur)
		}

		cur = Listed{}
	}

	br := bufio.NewReaderSize(r, 64<<10)
	for {
		line, err := br.ReadString('\n')
		line = strings.TrimRight(line, "\r\n")
		if strings.TrimSpace(line) == "" {
			flush()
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
			flush()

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

		out = append(out, Listed{Name: p.Name, Version: version, Arch: p.Arch, Path: p.Location.Href,
			Size: p.Size.Package})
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
			out = append(out, Listed{Name: fields["NAME"], Version: fields["VERSION"], Arch: fields["ARCH"],
				Path: fields["FILENAME"], Size: size})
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
		flush := func() {
			if cur.Name != "" && cur.Version != "" {
				cur.Path = cur.Name + "-" + cur.Version + ".apk"
				out = append(out, cur)
			}

			cur = Listed{}
		}

		sc := bufio.NewScanner(tr)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			line := sc.Text()
			if line == "" {
				flush()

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

		flush()

		return out, sc.Err()
	}
}
