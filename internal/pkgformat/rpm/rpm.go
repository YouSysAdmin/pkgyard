// Package rpm is the rpm repository format: .rpm packages per release and architecture, served to dnf, yum and
// zypper with repodata beside them.
package rpm

import (
	"bufio"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"

	"github.com/yousysadmin/pkgyard/internal/pkgformat"
)

// Name is the format's word.
const Name = "rpm"

// The header tags read.
const (
	tagName            = 1000
	tagVersion         = 1001
	tagRelease         = 1002
	tagEpoch           = 1003
	tagSummary         = 1004
	tagDescription     = 1005
	tagBuildTime       = 1006
	tagBuildHost       = 1007
	tagSize            = 1009
	tagVendor          = 1011
	tagLicense         = 1014
	tagPackager        = 1015
	tagGroup           = 1016
	tagURL             = 1020
	tagArch            = 1022
	tagFileModes       = 1030
	tagFileFlags       = 1037
	tagSourceRPM       = 1044
	tagArchiveSize     = 1046
	tagChangelogTime   = 1080
	tagChangelogName   = 1081
	tagChangelogText   = 1082
	tagDirIndexes      = 1116
	tagBaseNames       = 1117
	tagDirNames        = 1118
	tagLongSize        = 5009
	sigTagPayloadSize  = 1007
	sigTagLongArchSize = 271
)

// deps are the dependency kinds and their name, flags and version tags.
var deps = []struct {
	kind                 string
	name, flags, version uint32
}{
	{"provides", 1047, 1112, 1113},
	{"requires", 1049, 1048, 1050},
	{"conflicts", 1054, 1053, 1055},
	{"obsoletes", 1090, 1114, 1115},
	{"recommends", 5046, 5048, 5047},
	{"suggests", 5049, 5051, 5050},
	{"supplements", 5052, 5054, 5053},
	{"enhances", 5055, 5057, 5056},
}

// maxChangelog is how many changelog entries are kept, the newest, as createrepo keeps a few.
const maxChangelog = 10

// Format is the rpm format. A dist is a release, el9 or fedora-41, and there is no component.
type Format struct{}

// Name is rpm.
func (Format) Name() string { return Name }

// Target needs a release and takes no component.
func (Format) Target(dist, component string) (pkgformat.Target, error) {
	return pkgformat.CheckTarget(Name, dist, component, true, "")
}

// Path is el9/x86_64/Packages/n/nginx-1.24.0-1.el9.x86_64.rpm. A noarch package lives under noarch and is served
// from every architecture's directory, see Alias.
func (Format) Path(t pkgformat.Target, m *pkgformat.Meta) string {
	name := FileName(m)

	return path.Join(t.Dist, m.Arch, "Packages", strings.ToLower(name[:1]), name)
}

// ArchFor is the architecture rpm says for a common word.
func (Format) ArchFor(common string) string { return pkgformat.ArchTable(arches, common) }

var arches = map[string]string{"amd64": "x86_64", "arm64": "aarch64", "armel": "armv5tel", "armhf": "armv7hl",
	"i386": "i686", "loong64": "loongarch64", "ppc64el": "ppc64le"}

// AnyArch is noarch.
func (Format) AnyArch() string { return archNoarch }

// Alias serves el9/x86_64/Packages/n/x.noarch.rpm from el9/noarch/Packages/n/x.noarch.rpm.
func (Format) Alias(p string) string {
	parts := strings.Split(p, "/")
	if len(parts) != 5 || parts[2] != "Packages" || parts[1] == "noarch" || !strings.HasSuffix(parts[4], ".noarch.rpm") {
		return ""
	}

	parts[1] = "noarch"

	return strings.Join(parts, "/")
}

// FileName is name-version-release.arch.rpm, without the epoch.
func FileName(m *pkgformat.Meta) string {
	return fmt.Sprintf("%s-%s-%s.%s.rpm", m.Name, m.Fields["version"], m.Fields["release"], m.Arch)
}

// Dep is one dependency entry: a name, the comparison flags and the version it compares with.
type Dep struct {
	Name    string `json:"name"`
	Flags   int64  `json:"flags"`
	Version string `json:"version,omitempty"`
}

// File is one path the package holds, a dir or a ghost marked as the filelists name them.
type File struct {
	Path string `json:"path"`
	Type string `json:"type,omitempty"`
}

// Change is one changelog entry.
type Change struct {
	Author string `json:"author"`
	Date   int64  `json:"date"`
	Text   string `json:"text"`
}

// Parse reads the lead, the signature header and the main header. The main header's byte range is kept, repodata
// names it.
func (Format) Parse(r io.Reader) (*pkgformat.Meta, error) {
	br := bufio.NewReader(r)
	lead, sig, pad, err := readSignature(br)
	if err != nil {
		return nil, err
	}

	source := lead[7] == 1
	start := 96 + sig.size + pad
	h, err := readHeader(br)
	if err != nil {
		return nil, pkgformat.NotPackage(Name, "header %v", err)
	}

	return metaOf(h, sig, source, start, start+h.size)
}

// readSignature reads the lead and the signature header with the padding after it, leaving br at the main header.
func readSignature(br *bufio.Reader) ([]byte, *header, int64, error) {
	lead := make([]byte, 96)
	if _, err := io.ReadFull(br, lead); err != nil || string(lead[:4]) != "\xed\xab\xee\xdb" {
		return nil, nil, 0, pkgformat.NotPackage(Name, "no rpm lead")
	}

	sig, err := readHeader(br)
	if err != nil {
		return nil, nil, 0, pkgformat.NotPackage(Name, "signature %v", err)
	}

	// The signature header is padded to eight bytes, the main one follows.
	pad := (8 - sig.size%8) % 8
	if _, err := br.Discard(int(pad)); err != nil {
		return nil, nil, 0, pkgformat.NotPackage(Name, "signature padding cut short")
	}

	return lead, sig, pad, nil
}

func metaOf(h, sig *header, source bool, start, end int64) (*pkgformat.Meta, error) {
	name, version, release := h.str(tagName), h.str(tagVersion), h.str(tagRelease)
	arch := h.str(tagArch)
	if source || h.str(tagSourceRPM) == "" {
		arch = "src"
	}

	if name == "" || version == "" || release == "" || arch == "" {
		return nil, pkgformat.NotPackage(Name, "header lacks name, version, release or arch")
	}

	for _, s := range []string{name, version, release, arch} {
		if !pkgformat.ValidFilePart(s) {
			return nil, pkgformat.NotPackage(Name, "%q has characters a file name cannot", s)
		}
	}

	full := version + "-" + release
	epoch, hasEpoch := h.int(tagEpoch)
	if hasEpoch && epoch != 0 {
		full = strconv.FormatInt(epoch, 10) + ":" + full
	}

	installed, ok := h.int(tagLongSize)
	if !ok {
		installed, _ = h.int(tagSize)
	}

	archive, ok := sig.int(sigTagLongArchSize)
	if !ok {
		if archive, ok = sig.int(sigTagPayloadSize); !ok {
			archive, _ = h.int(tagArchiveSize)
		}
	}

	buildTime, _ := h.int(tagBuildTime)
	fields := map[string]any{
		"epoch":               epoch,
		"version":             version,
		"release":             release,
		"description":         h.str(tagDescription),
		"build_time":          buildTime,
		"build_host":          h.str(tagBuildHost),
		"installed_size":      installed,
		"archive_size":        archive,
		"vendor":              h.str(tagVendor),
		"license":             h.str(tagLicense),
		"packager":            h.str(tagPackager),
		"group":               h.str(tagGroup),
		"url":                 h.str(tagURL),
		"source_rpm":          h.str(tagSourceRPM),
		"header_start":        start,
		"header_end":          end,
		pkgformat.FieldSigned: signed(sig),
		"files":               files(h),
		"changelog":           changelog(h),
	}

	for _, d := range deps {
		fields[d.kind] = depList(h, d.name, d.flags, d.version)
	}

	if h.over {
		return nil, pkgformat.NotPackage(Name, "header tags decode to more than its store holds")
	}

	return &pkgformat.Meta{Name: name, Version: full, Arch: arch, Summary: h.str(tagSummary), Fields: fields}, nil
}

func depList(h *header, nameTag, flagsTag, versionTag uint32) []Dep {
	names, flags, versions := h.strings(nameTag), h.ints(flagsTag), h.strings(versionTag)
	out := make([]Dep, 0, len(names))
	for i, n := range names {
		d := Dep{Name: n}
		if i < len(flags) {
			d.Flags = flags[i]
		}

		if i < len(versions) {
			d.Version = versions[i]
		}

		out = append(out, d)
	}

	return out
}

// The file mode and flag bits read.
const (
	modeTypeMask = 0o170000
	modeDir      = 0o040000
	flagGhost    = 1 << 6
)

// maxPathBytes bounds the file paths a header's lists join to, as arch bounds the paths it keeps.
const maxPathBytes = 64 << 20

func files(h *header) []File {
	bases, dirs, idx := h.strings(tagBaseNames), h.strings(tagDirNames), h.ints(tagDirIndexes)
	modes, flags := h.ints(tagFileModes), h.ints(tagFileFlags)
	out := make([]File, 0, len(bases))
	kept := 0
	for i, b := range bases {
		if i >= len(idx) || idx[i] < 0 || int(idx[i]) >= len(dirs) {
			continue
		}

		// A path joins a directory to each name, so one long directory named by many files is charged per file.
		if kept += len(dirs[idx[i]]) + len(b); kept > maxPathBytes {
			h.over = true

			return nil
		}

		f := File{Path: dirs[idx[i]] + b}
		switch {
		case i < len(flags) && flags[i]&flagGhost != 0:
			f.Type = "ghost"
		case i < len(modes) && modes[i]&modeTypeMask == modeDir:
			f.Type = "dir"
		}

		out = append(out, f)
	}

	return out
}

func changelog(h *header) []Change {
	times, names, texts := h.ints(tagChangelogTime), h.strings(tagChangelogName), h.strings(tagChangelogText)
	n := min(len(times), len(names), len(texts), maxChangelog)
	out := make([]Change, 0, n)
	for i := range n {
		out = append(out, Change{Author: names[i], Date: times[i], Text: texts[i]})
	}

	return out
}
