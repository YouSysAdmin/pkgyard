package deb

import (
	"strconv"
	"strings"
)

// CompareVersions orders two Debian versions as dpkg does: epoch, then the upstream version, then the revision,
// each part by verrevcmp, where ~ sorts before anything, an end included.
func (Format) CompareVersions(a, b string) int {
	ea, ua, ra := splitVersion(a)
	eb, ub, rb := splitVersion(b)
	if ea != eb {
		if ea < eb {
			return -1
		}

		return 1
	}

	if c := verrevcmp(ua, ub); c != 0 {
		return c
	}

	return verrevcmp(ra, rb)
}

func splitVersion(v string) (epoch int, upstream, revision string) {
	if e, rest, ok := strings.Cut(v, ":"); ok {
		epoch, _ = strconv.Atoi(e)
		v = rest
	}

	upstream = v
	if before, after, ok := strings.CutLast(v, "-"); ok {
		upstream, revision = before, after
	}

	return epoch, upstream, revision
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

// order is a character's weight in the non digit parts: ~ lowest, then the end, then letters, then the rest.
func order(s string, i int) int {
	if i >= len(s) {
		return 0
	}

	switch c := s[i]; {
	case isDigit(c):
		return 0
	case isLetter(c):
		return int(c)
	case c == '~':
		return -1
	default:
		return int(c) + 256
	}
}

// verrevcmp is dpkg's comparison of an upstream version or a revision: alternating runs of non digits, compared
// by order, and digits, compared as numbers.
func verrevcmp(a, b string) int {
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		for (i < len(a) && !isDigit(a[i])) || (j < len(b) && !isDigit(b[j])) {
			if ac, bc := order(a, i), order(b, j); ac != bc {
				return sign(ac - bc)
			}

			i++
			j++
		}

		for i < len(a) && a[i] == '0' {
			i++
		}

		for j < len(b) && b[j] == '0' {
			j++
		}

		first := 0
		for i < len(a) && j < len(b) && isDigit(a[i]) && isDigit(b[j]) {
			if first == 0 {
				first = int(a[i]) - int(b[j])
			}

			i++
			j++
		}

		if i < len(a) && isDigit(a[i]) {
			return 1
		}

		if j < len(b) && isDigit(b[j]) {
			return -1
		}

		if first != 0 {
			return sign(first)
		}
	}

	return 0
}

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	default:
		return 0
	}
}
