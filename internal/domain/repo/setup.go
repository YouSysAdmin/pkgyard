package repo

import (
	"cmp"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/pgp"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	mirrormodel "github.com/yousysadmin/pkgyard/internal/models/mirror"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
	"github.com/yousysadmin/pkgyard/internal/pkgformat"
	"github.com/yousysadmin/pkgyard/internal/pkgformat/formats"
)

// TokenPlaceholder stands for the access token in the steps of a private repository. The console and the CLI put
// a token in its place on the reader's side, a secret never goes to the server for this.
const TokenPlaceholder = "<TOKEN>"

// KeyPlaceholder stands for the address of the key an OS mirror's upstream signs with, in the steps that add the
// mirror as a repository of its own when no key was named.
const KeyPlaceholder = "<KEY_URL>"

// How the steps of an OS mirror point a machine at it: replace rewrites the sources that name the upstream, add
// makes it a repository of its own, for an upstream the machine does not name yet.
const (
	MirrorReplace = "replace"
	MirrorAdd     = "add"
)

// SetupStep is one step of pointing a machine at a repository: what it does and the commands or the file.
type SetupStep struct {
	Title string `json:"title"`
	Code  string `json:"code"`
}

// SetupResponse is the steps for one dist of a format of a repository.
type SetupResponse struct {
	Format    string      `json:"format"`
	Mode      string      `json:"mode,omitempty"`
	Dist      string      `json:"dist"`
	Component string      `json:"component"`
	Steps     []SetupStep `json:"steps"`
}

// Setup answers how a machine is pointed at the repository and installs from it, for ?format=, ?dist= and
// ?component=, the ones the repository holds when not given. The same steps the end to end runs take.
func (h *Handler) Setup(c fiber.Ctx) error {
	r, err := Load(c, h.Runtime.Store, c.Params("repo"))
	if err != nil {
		return err
	}

	if r.Type != repomodel.System {
		return h.registrySetup(c, r)
	}

	up, err := h.osUpstream(c, r)
	if err != nil {
		return err
	}

	if up != nil {
		return h.osMirrorSetup(c, r, up)
	}

	if err := h.Runtime.Store.Repo.Stats(c.Context(), r); err != nil {
		return response.Internal(c, err)
	}

	format := c.Query("format")
	switch {
	case format != "":
		if _, ok := formats.Get(format); !ok {
			return response.BadRequest(c, "format must be one of "+strings.Join(formats.Names(), ", "))
		}
	case len(r.Formats) == 1:
		format = r.Formats[0]
	case len(r.Formats) == 0:
		return response.BadRequest(c, "the repository holds no packages yet, name the format: "+
			strings.Join(formats.Names(), ", "))
	default:
		return response.BadRequest(c, "name the format, the repository holds "+strings.Join(r.Formats, ", "))
	}

	dists, err := h.Runtime.Store.Package.Dists(c.Context(), r.ID)
	if err != nil {
		return response.Internal(c, err)
	}

	dist, component := c.Query("dist"), c.Query("component")
	if (dist != "" && !pkgformat.ValidWord(dist)) || (component != "" && !pkgformat.ValidWord(component)) {
		return response.BadRequest(c, "a dist or a component is letters and digits, with dots, dashes, plus signs and underscores")
	}

	var components []string
	for _, d := range dists {
		if d.Format != format {
			continue
		}

		dist = cmp.Or(dist, d.Dist)

		if d.Dist == dist && d.Component != "" && !slices.Contains(components, d.Component) {
			components = append(components, d.Component)
		}
	}

	if component != "" {
		components = []string{component}
	}

	steps := SetupSteps(r, format, URL(c, h.Runtime.Config, r), dist, components)
	answer := SetupResponse{Format: format, Dist: dist, Component: strings.Join(components, " "), Steps: steps}

	return response.Success(c, answer)
}

// SetupSteps are the steps for a format of a repository served at root, for dist and its components. The keys are at
// the root, the format's files under its directory. A private repository's steps carry TokenPlaceholder where the
// token goes.
func SetupSteps(r *repomodel.Repo, format, root, dist string, components []string) []SetupStep {
	url := root + format + "/"
	id := r.Project + "-" + r.Name
	private := r.Visibility == repomodel.Private
	dist = cmp.Or(dist, "<dist>")

	curlAuth := ""
	if private {
		curlAuth = " -u token:" + TokenPlaceholder
	}

	switch format {
	case "apt":
		if len(components) == 0 {
			components = []string{"main"}
		}

		steps := []SetupStep{
			{"Trust the signing key", fmt.Sprintf("sudo install -d -m 0755 /etc/apt/keyrings\n"+
				"sudo curl -fsSL%s %skey.gpg -o /etc/apt/keyrings/%s.gpg", curlAuth, root, id)},
			{"Add the repository", fmt.Sprintf("echo \"deb [signed-by=/etc/apt/keyrings/%s.gpg] %s %s %s\" \\\n"+
				"  | sudo tee /etc/apt/sources.list.d/%s.list", id, url, dist, strings.Join(components, " "), id)},
		}
		if private {
			steps = append(steps, SetupStep{"Give apt the token", fmt.Sprintf(
				"printf 'machine %s\\nlogin token\\npassword %s\\n' \\\n  | sudo tee /etc/apt/auth.conf.d/%s.conf\n"+
					"sudo chmod 600 /etc/apt/auth.conf.d/%s.conf", url, TokenPlaceholder, id, id)})
		}

		return append(steps, SetupStep{"Install", "sudo apt-get update\nsudo apt-get install <package>"})
	case "rpm":
		gpgcheck := 0
		if r.SignPackages != repomodel.SignOff {
			gpgcheck = 1
		}

		creds := ""
		if private {
			creds = "\nusername=token\npassword=" + TokenPlaceholder
		}

		// A dist is a directory per architecture, a mirror's target names its own with $basearch in it.
		baseDir := dist + "/$basearch"
		if strings.Contains(dist, "$basearch") {
			baseDir = dist
		}

		return []SetupStep{
			{"Add the repository", fmt.Sprintf("sudo tee /etc/yum.repos.d/%s.repo <<'EOF'\n[%s]\nname=%s %s\n"+
				"baseurl=%s%s\nenabled=1\ngpgcheck=%d\nrepo_gpgcheck=1\ngpgkey=%skey.asc%s\nEOF",
				id, id, r.Project, r.Name, url, baseDir, gpgcheck, root, creds)},
			{"Install", "sudo dnf install <package>"},
		}
	case "arch":
		return []SetupStep{
			{"Trust the signing key", fmt.Sprintf("curl -fsSL%s %skey.asc -o /tmp/%s.asc\n"+
				"sudo pacman-key --add /tmp/%s.asc\nsudo pacman-key --lsign-key %s",
				curlAuth, root, id, id, r.SigningKeyFingerprint)},
			{"Add the repository", fmt.Sprintf("printf '\\n[%s]\\nServer = %s$arch\\n' | sudo tee -a /etc/pacman.conf",
				r.Name, withToken(url, private))},
			{"Install", "sudo pacman -Sy <package>"},
		}
	case "apk":
		component := "main"
		if len(components) > 0 {
			component = components[0]
		}

		// Busybox wget takes credentials in the URL alone.
		key := pgp.RSAKeyName(r.SigningKeyFingerprint)

		return []SetupStep{
			{"Trust the signing key", fmt.Sprintf("wget -q -O /etc/apk/keys/%s %s%s", key, withToken(root, private), key)},
			{"Add the repository", fmt.Sprintf("echo \"%s%s/%s\" >> /etc/apk/repositories",
				withToken(url, private), dist, component)},
			{"Install", "apk update\napk add <package>"},
		}
	}

	return nil
}

// OSMirrorSteps point a machine's package manager at a mirror of its distribution's repository: the sources that
// name the upstream name the mirror in its place, the distribution's key still the one trusted, the indexes served
// as it signed them. A private mirror is read with a token, as a repository of its own is.
func OSMirrorSteps(r *repomodel.Repo, up *mirrormodel.Upstream, root string) []SetupStep {
	private := r.Visibility == repomodel.Private
	mirror := root + up.Format
	_, hostPath, _ := strings.Cut(up.URL, "://")
	// The upstream as a sed pattern, either scheme, the address alone, so debian-security is not taken for debian.
	pattern := `https\?://` + sedPattern(hostPath)
	repl := sedReplacement(mirror)
	title := "Use the mirror in place of " + up.URL

	switch up.Format {
	case "apt":
		steps := []SetupStep{{title, "sudo sed -i " + shellQuote(fmt.Sprintf(`s#%s\([[:space:]/]\|$\)#%s\1#g`,
			pattern, repl)) + ` /etc/apt/sources.list.d/*.sources /etc/apt/sources.list.d/*.list ` +
			`/etc/apt/sources.list 2>/dev/null || true`}}
		if private {
			steps = append(steps, SetupStep{"Give apt the token", fmt.Sprintf(
				"printf 'machine %s/\\nlogin token\\npassword %s\\n' \\\n  | sudo tee /etc/apt/auth.conf.d/%s-%s.conf\n"+
					"sudo chmod 600 /etc/apt/auth.conf.d/%s-%s.conf", mirror, TokenPlaceholder, r.Project, r.Name,
				r.Project, r.Name)})
		}

		return append(steps, SetupStep{"Install", "sudo apt-get update\nsudo apt-get install <package>"})
	case "rpm":
		creds := ""
		if private {
			creds = fmt.Sprintf(` -e '/^baseurl=/a username=token\npassword=%s'`, TokenPlaceholder)
		}

		host, _, _ := strings.Cut(hostPath, "/")

		return []SetupStep{
			{title + ", in the repositories that name it", fmt.Sprintf(
				"for f in $(grep -lF %s /etc/yum.repos.d/*.repo); do\n"+
					`  sudo sed -i -e 's|^mirrorlist=|#mirrorlist=|' -e 's|^metalink=|#metalink=|' \`+"\n"+
					`    -e %s%s "$f"`+"\ndone", shellQuote(host),
				shellQuote(fmt.Sprintf(`s|^#*baseurl=%s|baseurl=%s|`, pattern, repl)), creds)},
			{"Install", "sudo dnf makecache\nsudo dnf install <package>"},
		}
	case "arch":
		return []SetupStep{
			{title + ", a mirror's layout", fmt.Sprintf(
				"echo 'Server = %s/$repo/os/$arch' | sudo tee /etc/pacman.d/mirrorlist", withToken(mirror, private))},
			{"Install", "sudo pacman -Sy <package>"},
		}
	case "apk":
		return []SetupStep{
			{title, "sed -i " + shellQuote(fmt.Sprintf(`s#%s#%s#`, pattern, sedReplacement(withToken(mirror, private)))) +
				" /etc/apk/repositories"},
			{"Install", "apk update\napk add <package>"},
		}
	}

	return nil
}

// osMirrorSetup answers the steps of an OS mirror for ?mode=, replace by default. Adding it takes ?dist=,
// ?component= and ?key=, the targets it keeps fresh giving the dist and components when not named.
func (h *Handler) osMirrorSetup(c fiber.Ctx, r *repomodel.Repo, up *mirrormodel.Upstream) error {
	root := URL(c, h.Runtime.Config, r)
	mode := cmp.Or(c.Query("mode"), MirrorReplace)
	if up.Resign {
		if mode == MirrorReplace && c.Query("mode") != "" {
			return response.BadRequest(c, "the mirror signs the upstream's indexes again with its own key, a machine "+
				"adds it as a repository of its own, mode add")
		}

		return h.resignedSetup(c, r, up, root)
	}

	switch mode {
	case MirrorReplace:
		return response.Success(c, SetupResponse{Format: up.Format, Mode: mode, Steps: OSMirrorSteps(r, up, root)})
	case MirrorAdd:
		key := c.Query("key")
		if key != "" && !keyURL(key) {
			return response.BadRequest(c, "key must be an http or https address")
		}

		dist, components, err := h.mirrorSource(c, r, up)
		if err != nil {
			return err
		}

		steps := OSSourceSteps(r, up, root, dist, components, cmp.Or(key, KeyPlaceholder))

		return response.Success(c, SetupResponse{Format: up.Format, Mode: mode, Dist: dist,
			Component: strings.Join(components, " "), Steps: steps})
	default:
		return response.BadRequest(c, "mode must be replace or add")
	}
}

// mirrorSource is the dist and components a machine adds an OS mirror under: ?dist= and ?component=, the targets
// the mirror keeps fresh giving them when not named. A refused query is answered.
func (h *Handler) mirrorSource(c fiber.Ctx, r *repomodel.Repo, up *mirrormodel.Upstream) (string, []string, error) {
	dist, component := c.Query("dist"), c.Query("component")
	if !osUpstreamPath.MatchString(dist) || !osUpstreamPath.MatchString(component) {
		return "", nil, response.BadRequest(c, "dist and component take letters, digits and . _ ~ / -")
	}

	refresh, err := h.Runtime.Store.Mirror.Refresh(c.Context(), r.ID)
	if err != nil {
		return "", nil, response.Internal(c, err)
	}

	var targets []string
	if refresh != nil {
		targets = refresh.Targets
	}

	dist, components := sourceOf(up.Format, dist, component, targets)

	return dist, components, nil
}

// resignedSetup answers the steps of a mirror signing the upstream's indexes again: those of a repository of its own,
// its key at its root, for ?dist= and ?component=, the targets it keeps fresh giving them when not named.
func (h *Handler) resignedSetup(c fiber.Ctx, r *repomodel.Repo, up *mirrormodel.Upstream, root string) error {
	dist, components, err := h.mirrorSource(c, r, up)
	if err != nil {
		return err
	}

	if up.Format == "rpm" {
		dist = rpmBaseDir(dist)
	}

	return response.Success(c, SetupResponse{Format: up.Format, Mode: MirrorAdd, Dist: dist,
		Component: strings.Join(components, " "), Steps: SetupSteps(r, up.Format, root, dist, components)})
}

// rpmArches are the architectures dnf names a directory by, $basearch in a repository file.
var rpmArches = []string{"x86_64", "aarch64", "ppc64le", "s390x", "i686", "armv7hl"}

// rpmBaseDir is the directory above repodata a mirror's target names, its architecture said as $basearch, so one
// repository file serves the machines of every architecture: el9/x86_64 is el9/$basearch, as pkgyard lays rpm out.
func rpmBaseDir(dir string) string {
	if dir == "" {
		return ""
	}

	segs := strings.Split(dir, "/")
	for i, s := range segs {
		if slices.Contains(rpmArches, s) {
			segs[i] = "$basearch"

			return strings.Join(segs, "/")
		}
	}

	return dir
}

// keyURL is true for an http or https address a shell word and a repository file hold as it is.
func keyURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return false
	}

	return !strings.ContainsFunc(s, func(r rune) bool {
		return r <= ' ' || r == 0x7f || strings.ContainsRune(`'"\`+"`", r)
	})
}

// sourceOf is the dist and components the steps adding a mirror name: those given, else the targets' in the format's
// words, the first target's dist and the components it has. rpm's dist is the directory above repodata, pacman's the
// repository, apk's the branch and its component the repository.
func sourceOf(format, dist, component string, targets []string) (string, []string) {
	var components []string
	for _, t := range targets {
		segs := strings.Split(t, "/")
		td, tc := t, ""
		switch format {
		case "apt", "apk":
			if len(segs) < 3 {
				continue
			}

			td, tc = segs[0], segs[1]
		case "arch":
			td = segs[0]
		}

		dist = cmp.Or(dist, td)
		if td == dist && tc != "" && component == "" && !slices.Contains(components, tc) {
			components = append(components, tc)
		}
	}

	if component != "" {
		components = strings.Fields(component)
	}

	switch format {
	case "apt":
		dist = cmp.Or(dist, "<dist>")
		if len(components) == 0 {
			components = []string{"main"}
		}
	case "apk":
		dist = cmp.Or(dist, "<branch>")
		if len(components) == 0 {
			components = []string{"main"}
		}
	case "arch":
		dist = cmp.Or(dist, "<repo>")
	}

	return dist, components
}

// OSSourceSteps add a mirror to a machine as a repository of its own, beside the sources it has, for an upstream the
// machine does not name: a company's repository, a vendor's. The indexes are the upstream's, signed by its key, which
// the machine is given to trust from key, the address the upstream publishes it at.
func OSSourceSteps(r *repomodel.Repo, up *mirrormodel.Upstream, root, dist string, components []string,
	key string,
) []SetupStep {
	private := r.Visibility == repomodel.Private
	mirror := root + up.Format
	id := r.Project + "-" + r.Name
	trust := "Trust the key the upstream signs with"
	add := "Add the mirror as a repository"

	switch up.Format {
	case "apt":
		keyring := "/etc/apt/keyrings/" + id + ".asc"
		if strings.HasSuffix(key, ".gpg") {
			keyring = "/etc/apt/keyrings/" + id + ".gpg"
		}

		steps := []SetupStep{
			{trust, fmt.Sprintf("sudo install -d -m 0755 /etc/apt/keyrings\nsudo curl -fsSL %s -o %s",
				shellQuote(key), keyring)},
			{add, fmt.Sprintf("echo \"deb [signed-by=%s] %s/ %s %s\" \\\n  | sudo tee /etc/apt/sources.list.d/%s.list",
				keyring, mirror, dist, strings.Join(components, " "), id)},
		}
		if private {
			steps = append(steps, SetupStep{"Give apt the token", fmt.Sprintf(
				"printf 'machine %s/\\nlogin token\\npassword %s\\n' \\\n  | sudo tee /etc/apt/auth.conf.d/%s.conf\n"+
					"sudo chmod 600 /etc/apt/auth.conf.d/%s.conf", mirror, TokenPlaceholder, id, id)})
		}

		return append(steps, SetupStep{"Install", "sudo apt-get update\nsudo apt-get install <package>"})
	case "rpm":
		creds := ""
		if private {
			creds = "\nusername=token\npassword=" + TokenPlaceholder
		}

		baseurl := mirror + "/"
		if dist != "" {
			baseurl += dist + "/"
		}

		return []SetupStep{
			{add + ", the upstream's key checking it", fmt.Sprintf("sudo tee /etc/yum.repos.d/%s.repo <<'EOF'\n"+
				"[%s]\nname=%s %s\nbaseurl=%s\nenabled=1\ngpgcheck=1\nrepo_gpgcheck=1\ngpgkey=%s%s\nEOF",
				id, id, r.Project, r.Name, baseurl, key, creds)},
			{"Install", "sudo dnf makecache\nsudo dnf install <package>"},
		}
	case "arch":
		return []SetupStep{
			{trust, fmt.Sprintf("curl -fsSL %s -o /tmp/%s.asc\nsudo pacman-key --add /tmp/%s.asc\n"+
				"sudo pacman-key --lsign-key \"$(gpg --with-colons --show-keys /tmp/%s.asc | awk -F: '/^fpr/ {print $10; exit}')\"",
				shellQuote(key), id, id, id)},
			{add + ", a mirror's layout", fmt.Sprintf(
				"printf '\\n[%s]\\nServer = %s/$repo/os/$arch\\n' | sudo tee -a /etc/pacman.conf", dist,
				withToken(mirror, private))},
			{"Install", "sudo pacman -Sy <package>"},
		}
	case "apk":
		return []SetupStep{
			{trust + ", under the name it signs as", "wget -q -P /etc/apk/keys " + shellQuote(key)},
			{add, fmt.Sprintf("echo \"%s/%s/%s\" >> /etc/apk/repositories", withToken(mirror, private), dist,
				components[0])},
			{"Install", "apk update\napk add <package>"},
		}
	}

	return nil
}

// shellQuote is s as one POSIX shell word, so a stored value in a step stays a value.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// sedPattern is s matched literally by a basic sed regular expression delimited by # or |.
func sedPattern(s string) string {
	return strings.NewReplacer(`\`, `\\`, ".", `\.`, "[", `\[`, "]", `\]`, "*", `\*`, "^", `\^`, "$", `\$`,
		"#", `\#`, "|", `\|`).Replace(s)
}

// sedReplacement is s taken literally as the replacement of a sed substitution delimited by # or |.
func sedReplacement(s string) string {
	return strings.NewReplacer(`\`, `\\`, "&", `\&`, "#", `\#`, "|", `\|`).Replace(s)
}

// withToken is the URL with the token as its password, how pacman and apk send one.
func withToken(url string, private bool) string {
	if !private {
		return url
	}

	for _, scheme := range []string{"https://", "http://"} {
		if rest, ok := strings.CutPrefix(url, scheme); ok {
			return scheme + "token:" + TokenPlaceholder + "@" + rest
		}
	}

	return url
}

// GemSource is the source a Gemfile names, which Bundler's mirror setting is keyed by, whatever upstream the
// repository fetches from: rubygems.org itself or a mirror of it.
const GemSource = "https://rubygems.org"

// GemSourceOf is the source a Gemfile names for what a repository mirrors: an upstream that signs in is a private
// source, Sidekiq Pro's or a company's, named by its own address. One that does not is rubygems.org or a mirror of it.
func GemSourceOf(up *mirrormodel.Upstream) string {
	if up.Username == "" && !up.HasPassword {
		return GemSource
	}

	return up.URL
}

// registrySetup answers the steps of an npm, gem or pypi repository, served at its root.
func (h *Handler) registrySetup(c fiber.Ctx, r *repomodel.Repo) error {
	up, err := h.Runtime.Store.Mirror.Upstream(c.Context(), r.ID, string(r.Type))
	if err != nil {
		return response.Internal(c, err)
	}

	root := URL(c, h.Runtime.Config, r)
	if r.Type == repomodel.Gem {
		if up == nil {
			return response.Success(c, SetupResponse{Format: string(r.Type), Steps: GemSteps(r, root)})
		}

		return response.Success(c, SetupResponse{Format: string(r.Type), Steps: MirrorSteps(r, GemSourceOf(up), root)})
	}

	if r.Type == repomodel.OCI {
		return response.Success(c, SetupResponse{Format: string(r.Type), Steps: OCISteps(r, up, ImageBase(c, h.Runtime.Config, r))})
	}

	if r.Type == repomodel.PyPI {
		return response.Success(c, SetupResponse{Format: string(r.Type), Steps: PyPISteps(r, up, root)})
	}

	names, err := h.Runtime.Store.Package.Names(c.Context(), r.ID, "npm", nil)
	if err != nil {
		return response.Internal(c, err)
	}

	return response.Success(c, SetupResponse{Format: string(r.Type), Steps: NPMSteps(r, up, root, names)})
}

// MirrorSteps point a machine's client at a repository mirroring up, so what it asks the public source for goes
// through the mirror. For gem that is Bundler's mirror setting: the Gemfile keeps its source, and Bundler goes to it
// on its own when the mirror cannot be reached within the fallback timeout.
func MirrorSteps(r *repomodel.Repo, source, url string) []SetupStep {
	// A private source's address is the operator's, quoted for the shell. rubygems.org stays as it reads.
	key, fallback := "mirror."+source, "mirror."+source+".fallback_timeout"
	if source != GemSource {
		key, fallback = shellQuote(key), shellQuote(fallback)
	}

	steps := []SetupStep{{"Use the mirror for " + source, fmt.Sprintf(
		"bundle config set --global %s %s\nbundle config set --global %s 3", key, url, fallback)}}
	if r.Visibility == repomodel.Private {
		steps = append(steps, SetupStep{"Give Bundler the token", fmt.Sprintf(
			"bundle config set --global %s token:%s", url, TokenPlaceholder)})
	}

	return append(steps, SetupStep{"Install", "bundle install"})
}

// NPMSteps point npm at a repository's registry: for every package when it mirrors an upstream, for the scopes of the
// packages it holds otherwise, so the rest still comes from the npm registry. npm sends the token to the registry's
// address alone, in its own form of it, which publishing needs, and reading a private repository.
func NPMSteps(r *repomodel.Repo, up *mirrormodel.Upstream, url string, names []string) []SetupStep {
	var scopes []string
	for _, n := range names {
		if scope, _, ok := strings.Cut(n, "/"); ok && strings.HasPrefix(scope, "@") && !slices.Contains(scopes, scope) {
			scopes = append(scopes, scope)
		}
	}

	slices.Sort(scopes)

	var point []string
	switch {
	case up != nil || len(scopes) == 0:
		point = []string{"npm config set registry " + url}
	default:
		for _, s := range scopes {
			point = append(point, fmt.Sprintf("npm config set %s:registry %s", s, url))
		}
	}

	title := "Point npm at the repository"
	if up != nil {
		title = "Point npm at the repository, " + up.URL + " through it"
	}

	auth := strings.TrimPrefix(strings.TrimPrefix(url, "https:"), "http:")
	tokenTitle := "Give npm a token to publish with, a write token"
	if r.Visibility == repomodel.Private {
		tokenTitle = "Give npm the token, a write one to publish too"
	}

	token := fmt.Sprintf("npm config set %s:_authToken %s", auth, TokenPlaceholder)
	if r.Visibility == repomodel.Private {
		// yarn classic sends the token for a scoped package alone unless told to always.
		token += fmt.Sprintf("\necho '%s:always-auth=true' >> ~/.npmrc", auth)
	}

	return []SetupStep{
		{title, strings.Join(point, "\n")},
		{tokenTitle, token},
		{"Install, and publish", "npm install <package>\nnpm publish"},
	}
}

// GemSteps point Bundler at a private gem source: the token for a private repository, the source named in the
// Gemfile for the gems it holds, the rest still from rubygems.org, and gem push with a write token as the API key.
func GemSteps(r *repomodel.Repo, url string) []SetupStep {
	var steps []SetupStep
	if r.Visibility == repomodel.Private {
		steps = append(steps, SetupStep{"Give Bundler the token", fmt.Sprintf(
			"bundle config set --global %s token:%s", url, TokenPlaceholder)})
	}

	return append(steps,
		SetupStep{"Name the source in the Gemfile", fmt.Sprintf(
			"source \"%s\" do\n  gem \"<gem>\"\nend", url)},
		// gem push joins its path to the host with a slash of its own.
		SetupStep{"Push a gem, a write token as the API key", fmt.Sprintf(
			"GEM_HOST_API_KEY=%s gem push --host %s <gem>.gem", TokenPlaceholder, strings.TrimSuffix(url, "/"))},
		SetupStep{"Install", "bundle install"},
		// gem has no credentials of its own, a private source carries the token in its address. gem picks the newest
		// version across its sources, so the source is the only one: a gem of the same name on rubygems.org never wins.
		SetupStep{"Or install with gem, from this source alone, its dependencies installed before", fmt.Sprintf(
			"gem install <gem> --clear-sources --source %s", withToken(url, !r.Public()))},
	)
}

// PyPISteps point pip and uv at a repository's index: for every project when it mirrors an upstream, its dependencies
// then coming through it too, for its own projects alone otherwise. A private index carries the token as the password
// in its address, both clients send it on to the files. twine uploads with a write token.
func PyPISteps(r *repomodel.Repo, up *mirrormodel.Upstream, url string) []SetupStep {
	index := withToken(url, !r.Public()) + "simple/"
	title := "Point pip and uv at the index, its own projects alone"
	if up != nil {
		title = "Point pip and uv at the index, " + up.URL + " through it"
	}

	point := fmt.Sprintf("pip config set global.index-url %s\nexport UV_DEFAULT_INDEX=%s", index, index)
	// pip ignores an index over plain http unless its host is trusted.
	if host, ok := strings.CutPrefix(url, "http://"); ok {
		host, _, _ = strings.Cut(host, "/")
		point += "\npip config set global.trusted-host " + host
	}

	return []SetupStep{
		{title, point},
		{"Upload with twine, a write token as the password", fmt.Sprintf(
			"twine upload --repository-url %slegacy/ -u __token__ -p %s dist/*", url, TokenPlaceholder)},
		{"Install", "pip install <package>"},
	}
}

// OCISteps sign docker in with an access token as the password, a write one to push, and name the images under the
// repository, any path inside it. podman and nerdctl take the same. A cluster pulls a private repository's images
// with a pull secret of a read token. A mirror is pulled from by the upstream's names under the repository.
func OCISteps(r *repomodel.Repo, up *mirrormodel.Upstream, base string) []SetupStep {
	host, _, _ := strings.Cut(base, "/")
	if up != nil {
		example := base + "/<image>:<tag>"
		if strings.HasSuffix(up.URL, "://registry-1.docker.io") {
			example = base + "/library/hello-world:latest"
		}

		var steps []SetupStep
		if r.Visibility == repomodel.Private {
			steps = append(steps, SetupStep{"Sign docker in, a read token", fmt.Sprintf(
				"echo %s | docker login %s -u token --password-stdin", TokenPlaceholder, host)},
				SetupStep{"Let a Kubernetes cluster pull, a read token", fmt.Sprintf(
					"kubectl create secret docker-registry pkgyard --docker-server=%s --docker-username=token "+
						"--docker-password=%s", host, TokenPlaceholder)})
		}

		return append(steps, SetupStep{"Pull through the mirror of " + up.URL + ", by the name an image has there",
			"docker pull " + example})
	}

	steps := []SetupStep{
		{"Sign docker in, a write token to push", fmt.Sprintf(
			"echo %s | docker login %s -u token --password-stdin", TokenPlaceholder, host)},
		{"Push an image, named under the repository", fmt.Sprintf(
			"docker tag <image> %s/<name>:<tag>\ndocker push %s/<name>:<tag>", base, base)},
	}
	if r.Visibility == repomodel.Private {
		steps = append(steps, SetupStep{"Let a Kubernetes cluster pull, a read token", fmt.Sprintf(
			"kubectl create secret docker-registry pkgyard --docker-server=%s --docker-username=token "+
				"--docker-password=%s", host, TokenPlaceholder)})
	}

	return append(steps, SetupStep{"Pull", fmt.Sprintf("docker pull %s/<name>:<tag>", base)})
}
