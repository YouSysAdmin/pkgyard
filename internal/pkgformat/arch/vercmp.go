package arch

import (
	"strings"
)

// VerCmp compares two pacman versions, [epoch:]pkgver[-pkgrel], as alpm_pkg_vercmp does: -1, 0 or 1.
func VerCmp(a, b string) int {
	if a == b {
		return 0
	}

	ea, va, ra := parseEVR(a)
	eb, vb, rb := parseEVR(b)
	if c := rpmvercmp(ea, eb); c != 0 {
		return c
	}

	if c := rpmvercmp(va, vb); c != 0 {
		return c
	}

	// A release is compared only when both have one.
	if ra != "" && rb != "" {
		return rpmvercmp(ra, rb)
	}

	return 0
}

func parseEVR(s string) (epoch, version, release string) {
	epoch = "0"
	if i := strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' }); i > 0 && s[i] == ':' {
		epoch, s = s[:i], s[i+1:]
	} else if i == 0 && strings.HasPrefix(s, ":") {
		s = s[1:]
	}

	version = s
	if before, after, ok := strings.CutLast(s, "-"); ok {
		version, release = before, after
	}

	return epoch, version, release
}

func isAlnum(c byte) bool { return isDigit(c) || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// rpmvercmp is the segment by segment comparison pacman shares with rpm: runs of digits compare as numbers, runs of
// letters as text, a number beats letters, and a version with more segments wins unless what follows is letters.
func rpmvercmp(a, b string) int {
	if a == b {
		return 0
	}

	i, j := 0, 0
	for i < len(a) && j < len(b) {
		si, sj := i, j
		for i < len(a) && !isAlnum(a[i]) {
			i++
		}

		for j < len(b) && !isAlnum(b[j]) {
			j++
		}

		if i >= len(a) || j >= len(b) {
			break
		}

		// Separators of different lengths decide: more separators is the newer.
		if i-si != j-sj {
			if i-si < j-sj {
				return -1
			}

			return 1
		}

		pi, pj := i, j
		numeric := isDigit(a[i])
		if numeric {
			for i < len(a) && isDigit(a[i]) {
				i++
			}

			for j < len(b) && isDigit(b[j]) {
				j++
			}
		} else {
			for i < len(a) && isAlnum(a[i]) && !isDigit(a[i]) {
				i++
			}

			for j < len(b) && isAlnum(b[j]) && !isDigit(b[j]) {
				j++
			}
		}

		x, y := a[pi:i], b[pj:j]
		if y == "" {
			// Segments of different kinds: a number is newer than letters.
			if numeric {
				return 1
			}

			return -1
		}

		if numeric {
			x, y = strings.TrimLeft(x, "0"), strings.TrimLeft(y, "0")
			if len(x) != len(y) {
				if len(x) > len(y) {
					return 1
				}

				return -1
			}
		}

		if c := strings.Compare(x, y); c != 0 {
			return c
		}
	}

	// What is left of one of them decides.
	restA, restB := i < len(a), j < len(b)
	switch {
	case !restA && !restB:
		return 0
	case !restA:
		// b has more: it is newer, unless it goes on with letters, a pre-release.
		if isAlnum(b[j]) && !isDigit(b[j]) {
			return 1
		}

		return -1
	default:
		if isAlnum(a[i]) && !isDigit(a[i]) {
			return -1
		}

		return 1
	}
}
