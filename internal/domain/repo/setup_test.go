package repo

import (
	"strings"
	"testing"

	mirrormodel "github.com/yousysadmin/pkgyard/internal/models/mirror"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
)

// The steps are the e2e scripts' own: what they run to install, with the token where a private repository needs it.
func TestSetupSteps(t *testing.T) {
	url := "https://pkgs.example.com/r/acme/stable/"
	fpr := "0123456789ABCDEF0123456789ABCDEF01234567"
	for _, c := range []struct {
		format     string
		private    bool
		components []string
		want       []string
		notWant    string
	}{
		{"apt", false, nil, []string{"key.gpg -o /etc/apt/keyrings/acme-stable.gpg",
			"deb [signed-by=/etc/apt/keyrings/acme-stable.gpg] " + url + "apt/ bookworm main"}, "<TOKEN>"},
		{"apt", true, []string{"main", "contrib"}, []string{"curl -fsSL -u token:<TOKEN> " + url + "key.gpg",
			"bookworm main contrib", "machine " + url + "apt/\\nlogin token\\npassword <TOKEN>"}, ""},
		{"rpm", true, nil, []string{"baseurl=" + url + "rpm/bookworm/$basearch", "gpgkey=" + url + "key.asc", "gpgcheck=1", "repo_gpgcheck=1",
			"username=token\npassword=<TOKEN>"}, ""},
		{"arch", true, nil, []string{"--lsign-key " + fpr, "printf '\\n[stable]\\nServer = https://token:<TOKEN>@pkgs.example.com/r/acme/stable/arch/$arch\\n' | sudo tee -a /etc/pacman.conf"}, ""},
		{"apk", true, nil, []string{"wget -q -O /etc/apk/keys/pkgyard-89abcdef01234567.rsa.pub https://token:<TOKEN>@pkgs.example.com/r/acme/stable/pkgyard-89abcdef01234567.rsa.pub"}, ""},
		{"apk", false, nil, []string{"/etc/apk/keys/pkgyard-89abcdef01234567.rsa.pub " + url + "pkgyard-89abcdef01234567.rsa.pub",
			"echo \"" + url + "apk/bookworm/main\" >> /etc/apk/repositories"}, "<TOKEN>"},
	} {
		r := &repomodel.Repo{Project: "acme", Name: "stable", Visibility: repomodel.Public,
			SigningKeyFingerprint: fpr, SignPackages: repomodel.SignAll}
		if c.private {
			r.Visibility = repomodel.Private
		}

		var all strings.Builder
		for _, s := range SetupSteps(r, c.format, url, "bookworm", c.components) {
			all.WriteString(s.Code + "\n")
		}

		for _, w := range c.want {
			if !strings.Contains(all.String(), w) {
				t.Errorf("%s private=%v lacks %q:\n%s", c.format, c.private, w, all.String())
			}
		}

		if c.notWant != "" && strings.Contains(all.String(), c.notWant) {
			t.Errorf("%s public carries %q", c.format, c.notWant)
		}
	}
}

// A stored upstream is one shell word in the steps, whatever it holds: a quote in it cannot end the sed script.
func TestOSMirrorStepsQuote(t *testing.T) {
	r := &repomodel.Repo{Project: "acme", Name: "deb", Visibility: repomodel.Public}
	for _, format := range []string{"apt", "rpm", "apk"} {
		up := &mirrormodel.Upstream{Format: format, URL: "https://deb.example/debian';touch /tmp/x;'"}
		for _, s := range OSMirrorSteps(r, up, "https://pkgs.example.com/r/acme/deb/") {
			if strings.Contains(s.Code, "debian';touch") {
				t.Errorf("%s: the quote ends the script: %s", format, s.Code)
			}
		}
	}
}

// Added as a repository of its own, a mirror names the dist and components of the targets it keeps fresh, the
// upstream's key from the address given.
func TestOSSourceSteps(t *testing.T) {
	r := &repomodel.Repo{Project: "acme", Name: "kit", Visibility: repomodel.Public}
	root := "https://pkgs.example.com/r/acme/kit/"
	key := "https://up.example/r/kit/kit/key.gpg"
	for _, c := range []struct {
		format  string
		targets []string
		want    []string
	}{
		{"apt", []string{"trixie/main/amd64", "trixie/contrib/arm64", "bookworm/main/amd64"}, []string{
			"sudo curl -fsSL '" + key + "' -o /etc/apt/keyrings/acme-kit.gpg",
			"deb [signed-by=/etc/apt/keyrings/acme-kit.gpg] " + root + "apt/ trixie main contrib"}},
		{"apt", nil, []string{" <dist> main"}},
		{"rpm", []string{"9/BaseOS/x86_64/os"}, []string{"baseurl=" + root + "rpm/9/BaseOS/x86_64/os/",
			"gpgkey=" + key, "repo_gpgcheck=1"}},
		{"arch", []string{"core/x86_64"}, []string{"[core]\\nServer = " + root + "arch/$repo/os/$arch"}},
		{"apk", []string{"v3.20/community/x86_64"}, []string{"wget -q -P /etc/apk/keys '" + key + "'",
			"echo \"" + root + "apk/v3.20/community\" >> /etc/apk/repositories"}},
	} {
		up := &mirrormodel.Upstream{Format: c.format, URL: "https://up.example/r/kit/kit/" + c.format}
		dist, components := sourceOf(c.format, "", "", c.targets)

		var all strings.Builder
		for _, s := range OSSourceSteps(r, up, root, dist, components, key) {
			all.WriteString(s.Code + "\n")
		}

		for _, w := range c.want {
			if !strings.Contains(all.String(), w) {
				t.Errorf("%s lacks %q:\n%s", c.format, w, all.String())
			}
		}
	}
}

func TestKeyURL(t *testing.T) {
	for s, want := range map[string]bool{
		"https://up.example/key.asc":       true,
		"http://up.example:8080/k.gpg?x=1": true,
		"ftp://up.example/key.asc":         false,
		"https://up.example/key.asc';id;'": false,
		"https://up.example/key asc":       false,
		"https://up.example/$(id)`id`":     false,
		"/key.asc":                         false,
	} {
		if got := keyURL(s); got != want {
			t.Errorf("keyURL(%q) = %v, want %v", s, got, want)
		}
	}
}

func TestRPMBaseDir(t *testing.T) {
	for in, want := range map[string]string{
		"el9/x86_64":         "el9/$basearch",
		"9/BaseOS/x86_64/os": "9/BaseOS/$basearch/os",
		"el9":                "el9",
		"":                   "",
	} {
		if got := rpmBaseDir(in); got != want {
			t.Errorf("rpmBaseDir(%q) = %q, want %q", in, got, want)
		}
	}
}
