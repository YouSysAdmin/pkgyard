package gem

import (
	"archive/tar"
	"cmp"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/yousysadmin/pkgyard/internal/core/limitio"
)

// ErrNotGem is a file that is not a gem: no tar, no metadata.gz, or a gemspec without a name and a version.
var ErrNotGem = errors.New("not a gem")

// metadataLimit bounds the gemspec read out of a gem.
const metadataLimit = 4 << 20

// Dep is a runtime dependency of a gem and its requirement, each "op version", as the compact index writes them.
type Dep struct {
	Name         string   `json:"name"`
	Requirements []string `json:"requirements"`
}

// Spec is what the compact index needs of a gem's gemspec.
type Spec struct {
	Name             string   `json:"name"`
	Version          string   `json:"version"`
	Platform         string   `json:"platform"`
	Summary          string   `json:"summary"`
	Deps             []Dep    `json:"deps"`
	RequiredRuby     []string `json:"required_ruby"`
	RequiredRubygems []string `json:"required_rubygems"`

	// What gem install's specification carries besides, for gem specification --remote.
	RubygemsVersion string            `json:"rubygems_version,omitempty"`
	Authors         []string          `json:"authors,omitempty"`
	Email           []string          `json:"email,omitempty"`
	Description     string            `json:"description,omitempty"`
	Homepage        string            `json:"homepage,omitempty"`
	Licenses        []string          `json:"licenses,omitempty"`
	Metadata        map[string]string `json:"metadata,omitempty"`
}

// Full is the version as a gem file and the index name it: 1.2.3, or 1.2.3-java for a platform of its own.
func (s *Spec) Full() string {
	if s.Platform == "" || s.Platform == "ruby" {
		return s.Version
	}

	return s.Version + "-" + s.Platform
}

// File is the gem's file name.
func (s *Spec) File() string { return s.Name + "-" + s.Full() + ".gem" }

// gemspec is the YAML of metadata.gz, its Ruby tags read past.
type gemspec struct {
	Name    string `yaml:"name"`
	Version struct {
		Version string `yaml:"version"`
	} `yaml:"version"`
	Platform     string `yaml:"platform"`
	Summary      string `yaml:"summary"`
	Dependencies []struct {
		Name        string      `yaml:"name"`
		Type        string      `yaml:"type"`
		Requirement requirement `yaml:"requirement"`
	} `yaml:"dependencies"`
	RequiredRuby     requirement       `yaml:"required_ruby_version"`
	RequiredRubygems requirement       `yaml:"required_rubygems_version"`
	RubygemsVersion  string            `yaml:"rubygems_version"`
	Authors          []string          `yaml:"authors"`
	Email            yaml.Node         `yaml:"email"`
	Description      string            `yaml:"description"`
	Homepage         string            `yaml:"homepage"`
	Licenses         []string          `yaml:"licenses"`
	Metadata         map[string]string `yaml:"metadata"`
}

// emails reads email, one address or a list of them.
func emails(n yaml.Node) []string {
	var list []string
	if n.Decode(&list) == nil {
		return list
	}

	var one string
	if n.Decode(&one) == nil && one != "" {
		return []string{one}
	}

	return nil
}

// requirement is a Gem::Requirement: pairs of an operator and a Gem::Version.
type requirement struct {
	Requirements [][]yaml.Node `yaml:"requirements"`
}

// list writes the requirement as the compact index does: "op version" each.
func (r requirement) list() []string {
	var out []string
	for _, pair := range r.Requirements {
		if len(pair) != 2 {
			continue
		}

		var v struct {
			Version string `yaml:"version"`
		}
		if pair[1].Decode(&v) != nil || v.Version == "" {
			continue
		}

		out = append(out, pair[0].Value+" "+v.Version)
	}

	return out
}

// name and version are what a gem may be called and numbered, so a file name and an index line stay one word.
var (
	gemName    = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	gemVersion = regexp.MustCompile(`^[0-9][0-9A-Za-z.]*$`)
	gemPlat    = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

// Parse reads a gem's gemspec out of its metadata.gz.
func Parse(r io.Reader) (*Spec, error) {
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%w: no metadata.gz", ErrNotGem)
		}

		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrNotGem, err)
		}

		if h.Name == "metadata.gz" {
			return parseMetadata(tr)
		}
	}
}

func parseMetadata(r io.Reader) (*Spec, error) {
	z, err := gzip.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("%w: metadata.gz: %w", ErrNotGem, err)
	}

	data, err := limitio.ReadAll(z, metadataLimit)
	if err != nil {
		return nil, fmt.Errorf("%w: metadata.gz: %w", ErrNotGem, err)
	}

	var g gemspec
	if err := yaml.Unmarshal(data, &g); err != nil {
		return nil, fmt.Errorf("%w: the gemspec: %w", ErrNotGem, err)
	}

	s := &Spec{Name: g.Name, Version: g.Version.Version, Platform: strings.TrimSpace(g.Platform), Summary: g.Summary,
		RequiredRuby: g.RequiredRuby.list(), RequiredRubygems: g.RequiredRubygems.list(),
		RubygemsVersion: g.RubygemsVersion, Authors: g.Authors, Email: emails(g.Email), Description: g.Description,
		Homepage: g.Homepage, Licenses: g.Licenses, Metadata: g.Metadata}
	s.Platform = cmp.Or(s.Platform, "ruby")

	if !gemName.MatchString(s.Name) || !gemVersion.MatchString(s.Version) || !gemPlat.MatchString(s.Platform) {
		return nil, fmt.Errorf("%w: a name, version and platform of letters, digits and . _ -", ErrNotGem)
	}

	for _, d := range g.Dependencies {
		if d.Type != ":runtime" || !gemName.MatchString(d.Name) {
			continue
		}

		reqs := d.Requirement.list()
		if len(reqs) == 0 {
			reqs = []string{">= 0"}
		}

		s.Deps = append(s.Deps, Dep{Name: d.Name, Requirements: reqs})
	}

	return s, nil
}
