package rpm

import "encoding/xml"

// The repodata documents, as createrepo_c writes them. An element of the rpm namespace is named with its prefix,
// which the root declares.

type metadata struct {
	XMLName  xml.Name         `xml:"metadata"`
	XMLNS    string           `xml:"xmlns,attr"`
	RPM      string           `xml:"xmlns:rpm,attr"`
	Packages int              `xml:"packages,attr"`
	Package  []primaryPackage `xml:"package"`
}

type primaryPackage struct {
	Type        string     `xml:"type,attr"`
	Name        string     `xml:"name"`
	Arch        string     `xml:"arch"`
	Version     version    `xml:"version"`
	Checksum    checksumID `xml:"checksum"`
	Summary     string     `xml:"summary"`
	Description string     `xml:"description"`
	Packager    string     `xml:"packager"`
	URL         string     `xml:"url"`
	Time        timeAttr   `xml:"time"`
	Size        sizeAttr   `xml:"size"`
	Location    location   `xml:"location"`
	Format      format     `xml:"format"`
}

type version struct {
	Epoch string `xml:"epoch,attr"`
	Ver   string `xml:"ver,attr"`
	Rel   string `xml:"rel,attr"`
}

type checksum struct {
	Type  string `xml:"type,attr"`
	Value string `xml:",chardata"`
}

type checksumID struct {
	Type  string `xml:"type,attr"`
	PkgID string `xml:"pkgid,attr"`
	Value string `xml:",chardata"`
}

type timeAttr struct {
	File  int64 `xml:"file,attr"`
	Build int64 `xml:"build,attr"`
}

type sizeAttr struct {
	Package   int64 `xml:"package,attr"`
	Installed int64 `xml:"installed,attr"`
	Archive   int64 `xml:"archive,attr"`
}

type location struct {
	Href string `xml:"href,attr"`
}

type format struct {
	License     string      `xml:"rpm:license"`
	Vendor      string      `xml:"rpm:vendor"`
	Group       string      `xml:"rpm:group"`
	BuildHost   string      `xml:"rpm:buildhost"`
	SourceRPM   string      `xml:"rpm:sourcerpm"`
	HeaderRange headerRange `xml:"rpm:header-range"`
	Provides    *depsElem   `xml:"rpm:provides,omitempty"`
	Requires    *depsElem   `xml:"rpm:requires,omitempty"`
	Conflicts   *depsElem   `xml:"rpm:conflicts,omitempty"`
	Obsoletes   *depsElem   `xml:"rpm:obsoletes,omitempty"`
	Recommends  *depsElem   `xml:"rpm:recommends,omitempty"`
	Suggests    *depsElem   `xml:"rpm:suggests,omitempty"`
	Supplements *depsElem   `xml:"rpm:supplements,omitempty"`
	Enhances    *depsElem   `xml:"rpm:enhances,omitempty"`
	Files       []fileEntry `xml:"file"`
}

type headerRange struct {
	Start int64 `xml:"start,attr"`
	End   int64 `xml:"end,attr"`
}

type depsElem struct {
	Entries []depEntry `xml:"rpm:entry"`
}

type depEntry struct {
	Name  string `xml:"name,attr"`
	Flags string `xml:"flags,attr,omitempty"`
	Epoch string `xml:"epoch,attr,omitempty"`
	Ver   string `xml:"ver,attr,omitempty"`
	Rel   string `xml:"rel,attr,omitempty"`
	Pre   string `xml:"pre,attr,omitempty"`
}

type fileEntry struct {
	Type string `xml:"type,attr,omitempty"`
	Path string `xml:",chardata"`
}

type filelists struct {
	XMLName  xml.Name      `xml:"filelists"`
	XMLNS    string        `xml:"xmlns,attr"`
	Packages int           `xml:"packages,attr"`
	Package  []listPackage `xml:"package"`
}

type listPackage struct {
	PkgID   string      `xml:"pkgid,attr"`
	Name    string      `xml:"name,attr"`
	Arch    string      `xml:"arch,attr"`
	Version version     `xml:"version"`
	Files   []fileEntry `xml:"file"`
}

type otherdata struct {
	XMLName  xml.Name       `xml:"otherdata"`
	XMLNS    string         `xml:"xmlns,attr"`
	Packages int            `xml:"packages,attr"`
	Package  []otherPackage `xml:"package"`
}

type otherPackage struct {
	PkgID     string           `xml:"pkgid,attr"`
	Name      string           `xml:"name,attr"`
	Arch      string           `xml:"arch,attr"`
	Version   version          `xml:"version"`
	Changelog []changelogEntry `xml:"changelog"`
}

type changelogEntry struct {
	Author string `xml:"author,attr"`
	Date   int64  `xml:"date,attr"`
	Text   string `xml:",chardata"`
}

type repomd struct {
	XMLName  xml.Name     `xml:"repomd"`
	XMLNS    string       `xml:"xmlns,attr"`
	RPM      string       `xml:"xmlns:rpm,attr"`
	Revision string       `xml:"revision"`
	Data     []repomdData `xml:"data"`
}

type repomdData struct {
	Type         string   `xml:"type,attr"`
	Checksum     checksum `xml:"checksum"`
	OpenChecksum checksum `xml:"open-checksum"`
	Location     location `xml:"location"`
	Timestamp    int64    `xml:"timestamp"`
	Size         int64    `xml:"size"`
	OpenSize     int64    `xml:"open-size"`
}
