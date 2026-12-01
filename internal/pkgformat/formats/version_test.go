package formats

import (
	"testing"

	"github.com/yousysadmin/pkgyard/internal/pkgformat/apk"
	"github.com/yousysadmin/pkgyard/internal/pkgformat/deb"
	"github.com/yousysadmin/pkgyard/internal/pkgformat/rpm"
)

// Pairs from dpkg's, rpm's and apk-tools' own tests, each older than the next, and each read both ways.
func TestCompareVersions(t *testing.T) {
	for format, ordered := range map[string][][2]string{
		deb.Name: {
			{"1.0", "1.1"}, {"1.0~rc1", "1.0"}, {"1.0~~", "1.0~"}, {"1.0", "1.0+b1"}, {"1.0-1", "1.0-2"},
			{"1.0-9", "1.0-10"}, {"2:0.1", "3:0.0"}, {"1.2.3", "1:0.1"}, {"1.0a", "1.0b"}, {"1.0", "1.0a"},
			{"1.0.9", "1.0.10"}, {"0.9.9-1", "1.0~beta-1"}, {"1:1.2.3~rc1-2", "1:1.2.3-2"},
		},
		rpm.Name: {
			{"1.0-1", "1.0-2"}, {"1.0-1", "1.1-1"}, {"1.0~rc1-1", "1.0-1"}, {"1.0~rc1-1", "1.0~rc2-1"},
			{"1.0-1", "1.0^git1-1"}, {"1.0^git1-1", "1.0.1-1"}, {"1.0a-1", "1.0.1-1"}, {"2.0-1", "1:1.0-1"},
			{"1.0-1.el8", "1.0-1.el9"}, {"1.2-9", "1.2-10"}, {"1:1.2.3~rc1-2", "1:1.2.3-2"},
		},
		apk.Name: {
			{"1.0", "1.1"}, {"1.0_rc1", "1.0"}, {"1.0_alpha", "1.0_beta"}, {"1.0", "1.0_p1"}, {"1.0-r0", "1.0-r1"},
			{"1.0", "1.0a"}, {"1.2", "1.10"}, {"1.05", "1.1"}, {"1.0_git20240101", "1.0_p1"}, {"1.0-r9", "1.0-r10"},
		},
	} {
		f, _ := Get(format)
		for _, p := range ordered {
			if c := f.CompareVersions(p[0], p[1]); c >= 0 {
				t.Errorf("%s: %s should be older than %s, got %d", format, p[0], p[1], c)
			}

			if c := f.CompareVersions(p[1], p[0]); c <= 0 {
				t.Errorf("%s: %s should be newer than %s, got %d", format, p[1], p[0], c)
			}

			if c := f.CompareVersions(p[0], p[0]); c != 0 {
				t.Errorf("%s: %s against itself: %d", format, p[0], c)
			}
		}
	}
}
