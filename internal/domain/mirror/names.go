package mirror

import (
	"net/url"
	"strings"
)

// PackageOf reads the name and version of the package a cached path holds out of its file name, as the format names
// its files. false for an index, an OCI blob or a name the format's rules do not split.
func PackageOf(format, path string) (name, version string, ok bool) {
	file := path[strings.LastIndex(path, "/")+1:]
	if plain, err := url.PathUnescape(file); err == nil {
		file = plain
	}

	switch format {
	case "gem":
		return gemPackage(path, file)
	case "npm":
		return npmPackage(path)
	case "pypi":
		return pypiPackage(path)
	case "apt":
		return aptPackage(file)
	case "rpm":
		return rpmPackage(file)
	case "arch":
		return archPackage(file)
	case "apk":
		return apkPackage(file)
	}

	return "", "", false
}

// gemPackage splits <name>-<version>[-<platform>].gem, the version the first part that starts with a digit.
func gemPackage(path, file string) (string, string, bool) {
	var stem string
	switch {
	case strings.HasPrefix(path, "gems/"):
		stem = strings.TrimSuffix(file, ".gem")
	case strings.HasPrefix(path, "quick/"):
		stem = strings.TrimSuffix(file, ".gemspec.rz")
	default:
		return "", "", false
	}

	parts := strings.Split(stem, "-")
	for i := 1; i < len(parts); i++ {
		if parts[i] != "" && parts[i][0] >= '0' && parts[i][0] <= '9' {
			return strings.Join(parts[:i], "-"), strings.Join(parts[i:], "-"), true
		}
	}

	return "", "", false
}

// npmPackage reads tarball/<name>/-/<base>-<version>.tgz, base the name without its scope.
func npmPackage(path string) (string, string, bool) {
	kind, name, file, ok := npmSplit(path)
	if !ok || kind != "tarball" {
		return "", "", false
	}

	base := name[strings.LastIndex(name, "/")+1:]
	version, found := strings.CutPrefix(strings.TrimSuffix(file, ".tgz"), base+"-")
	if !found || version == "" {
		return name, "", true
	}

	return name, version, true
}

// pypiExtensions are those of a source distribution, a wheel is split by its dashes alone.
var pypiExtensions = []string{".tar.gz", ".tar.bz2", ".tar.xz", ".tgz", ".zip", ".whl", ".egg"}

// pypiPackage reads files/<project>/<file>, the version the part after the dashes whose join normalizes to the
// project, as an older sdist keeps the name as it was written.
func pypiPackage(path string) (string, string, bool) {
	kind, name, file, ok := pypiSplit(path)
	if !ok || kind != "files" {
		return "", "", false
	}

	stem := strings.TrimSuffix(file, ".metadata")
	for _, ext := range pypiExtensions {
		if s, found := strings.CutSuffix(stem, ext); found {
			stem = s

			break
		}
	}

	parts := strings.Split(stem, "-")
	for i := 1; i < len(parts); i++ {
		if PyPINormalize(strings.Join(parts[:i], "-")) == name {
			return name, parts[i], true
		}
	}

	return name, "", true
}

// aptPackage splits <name>_<version>_<arch>.deb and <name>_<version>.dsc.
func aptPackage(file string) (string, string, bool) {
	var stem string
	switch {
	case strings.HasSuffix(file, ".deb"), strings.HasSuffix(file, ".udeb"):
		stem = file[:max(strings.LastIndex(file, "_"), 0)]
	case strings.HasSuffix(file, ".dsc"):
		stem = strings.TrimSuffix(file, ".dsc")
	default:
		return "", "", false
	}

	name, version, ok := strings.Cut(stem, "_")

	return name, version, ok && name != "" && version != ""
}

// rpmPackage splits <name>-<version>-<release>.<arch>.rpm, the version given as version-release.
func rpmPackage(file string) (string, string, bool) {
	stem, ok := strings.CutSuffix(file, ".rpm")
	if !ok {
		return "", "", false
	}

	nvr, _, ok := strings.CutLast(stem, ".")
	if !ok {
		return "", "", false
	}

	return splitTail(nvr, 2)
}

// archPackage splits <name>-<pkgver>-<pkgrel>-<arch>.pkg.tar.*, the version given as pkgver-pkgrel.
func archPackage(file string) (string, string, bool) {
	stem, _, ok := strings.Cut(strings.TrimSuffix(file, ".sig"), ".pkg.tar.")
	if !ok {
		return "", "", false
	}

	nvr, _, ok := strings.CutLast(stem, "-")
	if !ok {
		return "", "", false
	}

	return splitTail(nvr, 2)
}

// apkPackage splits <name>-<version>-r<n>.apk, the version given as version-r<n>.
func apkPackage(file string) (string, string, bool) {
	stem, ok := strings.CutSuffix(file, ".apk")
	if !ok {
		return "", "", false
	}

	return splitTail(stem, 2)
}

// splitTail cuts the last n dash separated parts of s off as the version, what is before them the name.
func splitTail(s string, n int) (string, string, bool) {
	cut := len(s)
	for range n {
		cut = strings.LastIndex(s[:cut], "-")
		if cut <= 0 {
			return "", "", false
		}
	}

	return s[:cut], s[cut+1:], true
}
