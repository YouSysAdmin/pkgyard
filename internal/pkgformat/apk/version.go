package apk

import (
	"strconv"
	"strings"
)

// suffixOrder is where an apk version's suffix sorts against no suffix, 0: the pre-releases before, the snapshots
// and patches after.
var suffixOrder = map[string]int{"alpha": -4, "beta": -3, "pre": -2, "rc": -1, "cvs": 1, "svn": 2, "git": 3, "hg": 4, "p": 5}

type apkVersion struct {
	numbers  []string
	letter   string
	suffixes [][2]int
	revision int
	ok       bool
}

// parseAPK reads digits(.digits)*[letter](_suffix[digits])*[-rN], ok false for anything else.
func parseAPK(v string) apkVersion {
	out := apkVersion{}
	if main, rev, found := strings.Cut(v, "-r"); found {
		n, err := strconv.Atoi(rev)
		if err != nil {
			return out
		}

		out.revision, v = n, main
	}

	main, rest, _ := strings.Cut(v, "_")
	for len(main) > 0 && !digit(main[len(main)-1]) {
		out.letter = main[len(main)-1:] + out.letter
		main = main[:len(main)-1]
	}

	if len(out.letter) > 1 || main == "" {
		return out
	}

	for part := range strings.SplitSeq(main, ".") {
		if part == "" || strings.Trim(part, "0123456789") != "" {
			return out
		}

		out.numbers = append(out.numbers, part)
	}

	for s := range strings.SplitSeq(rest, "_") {
		if s == "" {
			continue
		}

		name := strings.TrimRight(s, "0123456789")
		order, known := suffixOrder[name]
		if !known {
			return out
		}

		n, _ := strconv.Atoi(s[len(name):])
		out.suffixes = append(out.suffixes, [2]int{order, n})
	}

	out.ok = true

	return out
}

func digit(c byte) bool { return c >= '0' && c <= '9' }

// CompareVersions orders two apk versions as apk does: the numbers, the first as an integer and the next ones as
// decimal fractions when they start with 0, then the letter, the suffixes, the pre-releases before none, and the
// -r revision. A version apk would refuse falls back to comparing the text.
func (Format) CompareVersions(a, b string) int {
	x, y := parseAPK(a), parseAPK(b)
	if !x.ok || !y.ok {
		return strings.Compare(a, b)
	}

	for k := 0; k < len(x.numbers) && k < len(y.numbers); k++ {
		if c := compareNumber(x.numbers[k], y.numbers[k], k > 0); c != 0 {
			return c
		}
	}

	if len(x.numbers) != len(y.numbers) {
		if len(x.numbers) > len(y.numbers) {
			return 1
		}

		return -1
	}

	if c := strings.Compare(x.letter, y.letter); c != 0 {
		return c
	}

	for k := 0; k < len(x.suffixes) || k < len(y.suffixes); k++ {
		sx, sy := suffixAt(x.suffixes, k), suffixAt(y.suffixes, k)
		if sx != sy {
			if sx[0] != sy[0] {
				return cmpInt(sx[0], sy[0])
			}

			return cmpInt(sx[1], sy[1])
		}
	}

	return cmpInt(x.revision, y.revision)
}

func suffixAt(list [][2]int, k int) [2]int {
	if k < len(list) {
		return list[k]
	}

	return [2]int{0, 0}
}

// compareNumber compares two number parts, one after the first starting with 0 as a fraction, 1.05 before 1.1.
func compareNumber(a, b string, fraction bool) int {
	if fraction && (strings.HasPrefix(a, "0") || strings.HasPrefix(b, "0")) {
		return strings.Compare(a, b)
	}

	a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
	if len(a) != len(b) {
		return cmpInt(len(a), len(b))
	}

	return strings.Compare(a, b)
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}
