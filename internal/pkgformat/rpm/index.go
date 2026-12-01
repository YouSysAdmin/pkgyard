package rpm

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"encoding/xml"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/yousysadmin/pkgyard/internal/pkgformat"
)

// The architectures that are no repository of their own: a noarch package is listed in every architecture's
// repodata, unless noarch is all the release holds.
const (
	archNoarch = "noarch"
	archSource = "src"
)

// stored is what Parse put in Meta.Fields, read back in its own shape however the map was carried.
type stored struct {
	Epoch         int64    `json:"epoch"`
	Version       string   `json:"version"`
	Release       string   `json:"release"`
	Description   string   `json:"description"`
	BuildTime     int64    `json:"build_time"`
	BuildHost     string   `json:"build_host"`
	InstalledSize int64    `json:"installed_size"`
	ArchiveSize   int64    `json:"archive_size"`
	Vendor        string   `json:"vendor"`
	License       string   `json:"license"`
	Packager      string   `json:"packager"`
	Group         string   `json:"group"`
	URL           string   `json:"url"`
	SourceRPM     string   `json:"source_rpm"`
	HeaderStart   int64    `json:"header_start"`
	HeaderEnd     int64    `json:"header_end"`
	Files         []File   `json:"files"`
	Changelog     []Change `json:"changelog"`
	Provides      []Dep    `json:"provides"`
	Requires      []Dep    `json:"requires"`
	Conflicts     []Dep    `json:"conflicts"`
	Obsoletes     []Dep    `json:"obsoletes"`
	Recommends    []Dep    `json:"recommends"`
	Suggests      []Dep    `json:"suggests"`
	Supplements   []Dep    `json:"supplements"`
	Enhances      []Dep    `json:"enhances"`
}

func readStored(fields map[string]any) (*stored, error) {
	data, err := json.Marshal(fields, jsontext.AllowInvalidUTF8(true))
	if err != nil {
		return nil, err
	}

	s := &stored{}
	if err := json.Unmarshal(data, s, jsontext.AllowInvalidUTF8(true)); err != nil {
		return nil, fmt.Errorf("stored rpm fields: %w", err)
	}

	return s, nil
}

type indexed struct {
	pkg pkgformat.IndexPackage
	s   *stored
}

// Index builds the release's repodata, one repository per architecture at <dist>/<arch>/repodata, each listing the
// architecture's packages and the noarch ones by a location relative to the architecture's directory, and a source
// repository at <dist>/src. repomd.xml is signed detached, for repo_gpgcheck.
func (Format) Index(in pkgformat.IndexInput) ([]pkgformat.File, error) {
	var entries []indexed
	for _, p := range in.Packages {
		s, err := readStored(p.Fields)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.Path, err)
		}

		entries = append(entries, indexed{pkg: p, s: s})
	}

	// noarch is a repository of its own only when the release serves no architecture to list it in.
	arches := pkgformat.IndexArches(in.Packages, in.Arches, archNoarch)
	if !slices.ContainsFunc(arches, func(a string) bool { return a != archSource && a != archNoarch }) &&
		!slices.Contains(arches, archNoarch) {
		arches = append(arches, archNoarch)
		slices.Sort(arches)
	}
	slices.SortFunc(entries, func(a, b indexed) int {
		return cmp.Or(cmp.Compare(a.pkg.Name, b.pkg.Name), cmp.Compare(a.pkg.Version, b.pkg.Version),
			cmp.Compare(a.pkg.Arch, b.pkg.Arch))
	})

	var files []pkgformat.File
	for _, arch := range arches {
		var list []indexed
		for _, e := range entries {
			if e.pkg.Arch == arch || (e.pkg.Arch == archNoarch && arch != archSource) {
				list = append(list, e)
			}
		}

		repo, err := repodata(in, in.Dist+"/"+arch+"/", list)
		if err != nil {
			return nil, err
		}

		files = append(files, repo...)
	}

	return files, nil
}

// repodata is one repository's metadata files under dir.
func repodata(in pkgformat.IndexInput, dir string, list []indexed) ([]pkgformat.File, error) {
	docs := []struct {
		kind string
		doc  any
	}{
		{"primary", primaryDoc(list)},
		{"filelists", filelistsDoc(list)},
		{"other", otherDoc(list)},
	}

	stamp := in.Now.Unix()
	md := repomd{XMLNS: "http://linux.duke.edu/metadata/repo", RPM: "http://linux.duke.edu/metadata/rpm",
		Revision: strconv.FormatInt(stamp, 10)}
	var files []pkgformat.File
	for _, d := range docs {
		plain, err := marshal(d.doc)
		if err != nil {
			return nil, err
		}

		gz, err := gzipped(plain)
		if err != nil {
			return nil, err
		}

		sum := hexSHA256(gz)
		href := "repodata/" + sum + "-" + d.kind + ".xml.gz"
		files = append(files, pkgformat.File{Path: dir + href, Data: gz})
		md.Data = append(md.Data, repomdData{
			Type: d.kind, Checksum: checksum{Type: "sha256", Value: sum},
			OpenChecksum: checksum{Type: "sha256", Value: hexSHA256(plain)},
			Location:     location{Href: href}, Timestamp: stamp, Size: int64(len(gz)), OpenSize: int64(len(plain)),
		})
	}

	repomdXML, err := marshal(md)
	if err != nil {
		return nil, err
	}

	sig, err := in.Signer.DetachSign(repomdXML)
	if err != nil {
		return nil, fmt.Errorf("signing repomd.xml: %w", err)
	}

	return append(files,
		pkgformat.File{Path: dir + "repodata/repomd.xml", Data: repomdXML},
		pkgformat.File{Path: dir + "repodata/repomd.xml.asc", Data: sig},
	), nil
}

// href is where a package is from its architecture's directory: Packages/... of its own stored path, a noarch one
// served there through Alias.
func href(p pkgformat.IndexPackage) string {
	parts := strings.SplitN(p.Path, "/", 3)
	if len(parts) == 3 {
		return parts[2]
	}

	return p.Path
}

func versionOf(e indexed) version {
	return version{Epoch: strconv.FormatInt(e.s.Epoch, 10), Ver: e.s.Version, Rel: e.s.Release}
}

// primaryFile reports a file primary.xml lists, as createrepo does: what is in /etc, a bin directory, or sendmail,
// the paths a requirement names most.
func primaryFile(p string) bool {
	return strings.HasPrefix(p, "/etc/") || strings.Contains(p, "bin/") || p == "/usr/lib/sendmail"
}

func primaryDoc(list []indexed) metadata {
	doc := metadata{XMLNS: "http://linux.duke.edu/metadata/common", RPM: "http://linux.duke.edu/metadata/rpm",
		Packages: len(list)}
	for _, e := range list {
		p, s := e.pkg, e.s
		pk := primaryPackage{
			Type: "rpm", Name: p.Name, Arch: p.Arch, Version: versionOf(e),
			Checksum: checksumID{Type: "sha256", PkgID: "YES", Value: p.SHA256},
			Summary:  p.Summary, Description: s.Description, Packager: s.Packager, URL: s.URL,
			Time:     timeAttr{File: s.BuildTime, Build: s.BuildTime},
			Size:     sizeAttr{Package: p.Size, Installed: s.InstalledSize, Archive: s.ArchiveSize},
			Location: location{Href: href(p)},
			Format: format{
				License: s.License, Vendor: s.Vendor, Group: s.Group, BuildHost: s.BuildHost, SourceRPM: s.SourceRPM,
				HeaderRange: headerRange{Start: s.HeaderStart, End: s.HeaderEnd},
				Provides:    depsXML(s.Provides, false), Requires: depsXML(s.Requires, true),
				Conflicts: depsXML(s.Conflicts, false), Obsoletes: depsXML(s.Obsoletes, false),
				Recommends: depsXML(s.Recommends, false), Suggests: depsXML(s.Suggests, false),
				Supplements: depsXML(s.Supplements, false), Enhances: depsXML(s.Enhances, false),
			},
		}

		for _, f := range s.Files {
			if primaryFile(f.Path) {
				pk.Format.Files = append(pk.Format.Files, fileEntry{Type: f.Type, Path: f.Path})
			}
		}

		doc.Package = append(doc.Package, pk)
	}

	return doc
}

// The dependency flag bits read: the comparison, and the scriptlet phases that make a requirement pre.
const (
	senseLess    = 1 << 1
	senseGreater = 1 << 2
	senseEqual   = 1 << 3
	sensePrereq  = 1 << 6
	senseScripts = 1<<9 | 1<<10 | 1<<11 | 1<<12
)

// depsXML is a dependency list as primary.xml writes it. With requires, rpmlib() requirements are left out, the rpm
// that reads the repository has them built in, and a requirement of a scriptlet phase is marked pre.
func depsXML(list []Dep, requires bool) *depsElem {
	if len(list) == 0 {
		return nil
	}

	out := &depsElem{}
	for _, d := range list {
		if requires && strings.HasPrefix(d.Name, "rpmlib(") {
			continue
		}

		e := depEntry{Name: d.Name}
		switch d.Flags & (senseLess | senseGreater | senseEqual) {
		case senseLess:
			e.Flags = "LT"
		case senseGreater:
			e.Flags = "GT"
		case senseEqual:
			e.Flags = "EQ"
		case senseLess | senseEqual:
			e.Flags = "LE"
		case senseGreater | senseEqual:
			e.Flags = "GE"
		}

		if e.Flags != "" && d.Version != "" {
			e.Epoch, e.Ver, e.Rel = splitEVR(d.Version)
		}

		if requires && d.Flags&(sensePrereq|senseScripts) != 0 {
			e.Pre = "1"
		}

		out.Entries = append(out.Entries, e)
	}

	if len(out.Entries) == 0 {
		return nil
	}

	return out
}

// splitEVR reads [epoch:]version[-release], the epoch 0 when it is not written.
func splitEVR(s string) (epoch, ver, rel string) {
	epoch = "0"
	if e, rest, ok := strings.Cut(s, ":"); ok {
		epoch, s = e, rest
	}

	ver = s
	if before, after, ok := strings.CutLast(s, "-"); ok {
		ver, rel = before, after
	}

	return epoch, ver, rel
}

func filelistsDoc(list []indexed) filelists {
	doc := filelists{XMLNS: "http://linux.duke.edu/metadata/filelists", Packages: len(list)}
	for _, e := range list {
		pk := listPackage{PkgID: e.pkg.SHA256, Name: e.pkg.Name, Arch: e.pkg.Arch, Version: versionOf(e)}
		for _, f := range e.s.Files {
			pk.Files = append(pk.Files, fileEntry{Type: f.Type, Path: f.Path})
		}

		doc.Package = append(doc.Package, pk)
	}

	return doc
}

func otherDoc(list []indexed) otherdata {
	doc := otherdata{XMLNS: "http://linux.duke.edu/metadata/other", Packages: len(list)}
	for _, e := range list {
		pk := otherPackage{PkgID: e.pkg.SHA256, Name: e.pkg.Name, Arch: e.pkg.Arch, Version: versionOf(e)}
		for _, c := range e.s.Changelog {
			pk.Changelog = append(pk.Changelog, changelogEntry(c))
		}

		doc.Package = append(doc.Package, pk)
	}

	return doc
}

func marshal(v any) ([]byte, error) {
	data, err := xml.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}

	return append([]byte(xml.Header), append(data, '\n')...), nil
}

// gzipped compresses without a name or a time, so the same document compresses to the same bytes.
func gzipped(data []byte) ([]byte, error) {
	var b bytes.Buffer
	w, err := gzip.NewWriterLevel(&b, gzip.BestCompression)
	if err != nil {
		return nil, err
	}

	if _, err := w.Write(data); err != nil {
		return nil, err
	}

	if err := w.Close(); err != nil {
		return nil, err
	}

	return b.Bytes(), nil
}

func hexSHA256(data []byte) string {
	s := sha256.Sum256(data)

	return hex.EncodeToString(s[:])
}
