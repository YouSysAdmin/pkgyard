package rpm

import (
	"strconv"
	"strings"
)

// CompareVersions orders two versions of the form [epoch:]version-release as rpm does: the epoch as a number, then
// the version and the release by rpmvercmp, where ~ sorts before anything and ^ after the end.
func (Format) CompareVersions(a, b string) int {
	ea, va, ra := evr(a)
	eb, vb, rb := evr(b)
	if ea != eb {
		if ea < eb {
			return -1
		}

		return 1
	}

	if c := rpmvercmp(va, vb); c != 0 {
		return c
	}

	return rpmvercmp(ra, rb)
}

func evr(s string) (epoch int, version, release string) {
	e, v, r := splitEVR(s)
	epoch, _ = strconv.Atoi(e)

	return epoch, v, r
}

func alnum(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func digit(c byte) bool { return c >= '0' && c <= '9' }

// rpmvercmp is rpm's segment comparison: separators skipped, ~ lower than anything, ^ higher than an end and lower
// than more of the version, digits as numbers, letters as text, a number newer than letters.
func rpmvercmp(a, b string) int {
	if a == b {
		return 0
	}

	i, j := 0, 0
	for i < len(a) || j < len(b) {
		for i < len(a) && !alnum(a[i]) && a[i] != '~' && a[i] != '^' {
			i++
		}

		for j < len(b) && !alnum(b[j]) && b[j] != '~' && b[j] != '^' {
			j++
		}

		at := func(s string, k int, c byte) bool { return k < len(s) && s[k] == c }
		if at(a, i, '~') || at(b, j, '~') {
			if !at(a, i, '~') {
				return 1
			}

			if !at(b, j, '~') {
				return -1
			}

			i++
			j++

			continue
		}

		if at(a, i, '^') || at(b, j, '^') {
			switch {
			case i >= len(a):
				return -1
			case j >= len(b):
				return 1
			case !at(a, i, '^'):
				return 1
			case !at(b, j, '^'):
				return -1
			}

			i++
			j++

			continue
		}

		if i >= len(a) || j >= len(b) {
			break
		}

		si, sj := i, j
		numeric := digit(a[i])
		for i < len(a) && alnum(a[i]) && digit(a[i]) == numeric {
			i++
		}

		for j < len(b) && alnum(b[j]) && digit(b[j]) == numeric {
			j++
		}

		x, y := a[si:i], b[sj:j]
		if y == "" {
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

	switch {
	case i >= len(a) && j >= len(b):
		return 0
	case i < len(a):
		return 1
	default:
		return -1
	}
}
