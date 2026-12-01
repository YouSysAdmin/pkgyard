package repo

import (
	"slices"
	"testing"

	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
	"github.com/yousysadmin/pkgyard/internal/pkgformat/formats"
)

func TestCheckArches(t *testing.T) {
	got, err := checkArches([]string{" ARM64", "amd64", "", "arm64", "riscv64"})
	if err != nil || !slices.Equal(got, []string{"amd64", "arm64", "riscv64"}) {
		t.Fatalf("got %v %v", got, err)
	}

	for _, bad := range []string{"all", "x86_64", "x/y"} {
		if _, err := checkArches([]string{bad}); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}

	if got, err := checkArches(nil); err != nil || got == nil || len(got) != 0 {
		t.Errorf("none = %#v %v", got, err)
	}
}

func TestFormatArches(t *testing.T) {
	rpm, _ := formats.Get("rpm")
	if got := FormatArches(&repomodel.Repo{}, rpm); !slices.Equal(got, []string{"x86_64", "aarch64"}) {
		t.Errorf("rpm defaults = %v", got)
	}

	apk, _ := formats.Get("apk")
	if got := FormatArches(&repomodel.Repo{Architectures: []string{"armhf", "i386"}}, apk); !slices.Equal(got, []string{"armv7", "x86"}) {
		t.Errorf("apk own = %v", got)
	}

	apt, _ := formats.Get("apt")
	if got := FormatArches(&repomodel.Repo{Architectures: []string{"riscv64"}}, apt); !slices.Equal(got, []string{"riscv64"}) {
		t.Errorf("apt own = %v", got)
	}
}
