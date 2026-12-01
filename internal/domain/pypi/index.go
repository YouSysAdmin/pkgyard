package pypi

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"html"
	"io"
	"net/url"
	"path"
	"regexp"
	"strings"

	xhtml "golang.org/x/net/html"

	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/domain/mirror"
)

// apiMeta is the version of the index API the pages are written in.
type apiMeta struct {
	APIVersion string `json:"api-version"`
}

var meta10 = apiMeta{APIVersion: "1.0"}

// file is one file of a project's page: its name, where it is fetched, its SHA-256, the Python it wants, whether it
// is yanked and why, and the SHA-256 of its core metadata when that is served beside it.
type file struct {
	Filename       string
	URL            string
	SHA256         string
	RequiresPython string
	Yanked         bool
	YankedReason   string
	Metadata       string
}

// pageJSON is a project's page as PEP 691 writes it, what is read of an upstream's.
type pageJSON struct {
	Files []struct {
		Filename       string            `json:"filename"`
		URL            string            `json:"url"`
		Hashes         map[string]string `json:"hashes"`
		RequiresPython string            `json:"requires-python"`
		Yanked         any               `json:"yanked"`
		CoreMetadata   any               `json:"core-metadata"`
		DistInfo       any               `json:"dist-info-metadata"`
	} `json:"files"`
}

// parsePage reads an upstream's page, JSON or HTML as its type says, each file's URL resolved against the page's.
func parsePage(body []byte, contentType, pageURL string) ([]file, error) {
	base, err := url.Parse(pageURL)
	if err != nil {
		return nil, err
	}

	resolve := func(href string) (string, string) {
		u, err := base.Parse(href)
		if err != nil {
			return "", ""
		}

		sum := ""
		if v, ok := strings.CutPrefix(u.Fragment, "sha256="); ok {
			sum = v
		}

		u.Fragment = ""

		return u.String(), sum
	}

	var out []file
	if strings.Contains(contentType, "json") {
		var page pageJSON
		if err := response.Unmarshal(body, &page); err != nil {
			return nil, fmt.Errorf("the upstream's page: %w", err)
		}

		for _, f := range page.Files {
			u, sum := resolve(f.URL)
			if s := f.Hashes["sha256"]; s != "" {
				sum = s
			}

			yanked, reason := yankedOf(f.Yanked)
			meta := f.CoreMetadata
			if meta == nil {
				meta = f.DistInfo
			}

			out = append(out, file{Filename: f.Filename, URL: u, SHA256: sum, RequiresPython: f.RequiresPython,
				Yanked: yanked, YankedReason: reason, Metadata: metadataOf(meta)})
		}

		return valid(out), nil
	}

	z := xhtml.NewTokenizer(bytes.NewReader(body))
	var cur *file
	for {
		switch z.Next() {
		case xhtml.ErrorToken:
			if errors.Is(z.Err(), io.EOF) {
				return valid(out), nil
			}

			return nil, fmt.Errorf("the upstream's page: %w", z.Err())
		case xhtml.StartTagToken:
			name, more := z.TagName()
			if string(name) != "a" {
				continue
			}

			f := file{}
			for more {
				var k, v []byte
				k, v, more = z.TagAttr()
				val := string(v)
				switch string(k) {
				case "href":
					f.URL, f.SHA256 = resolve(val)
				case "data-requires-python":
					f.RequiresPython = val
				case "data-yanked":
					f.Yanked, f.YankedReason = true, val
				case "data-core-metadata", "data-dist-info-metadata":
					f.Metadata = cmp.Or(f.Metadata, metadataOf(val))
				}
			}

			out = append(out, f)
			cur = &out[len(out)-1]
		case xhtml.TextToken:
			if cur != nil && cur.Filename == "" {
				cur.Filename = strings.TrimSpace(string(z.Text()))
			}
		case xhtml.EndTagToken:
			cur = nil
		}
	}
}

// valid keeps the files whose name and URL may be served, the name the URL's last segment when the page gave none.
func valid(files []file) []file {
	out := files[:0]
	for _, f := range files {
		u, err := url.Parse(f.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			continue
		}

		if f.Filename == "" {
			f.Filename, _ = url.PathUnescape(path.Base(u.Path))
		}

		if !sha256Hex.MatchString(f.SHA256) {
			f.SHA256 = ""
		}

		if mirror.PyPIFile.MatchString(f.Filename) {
			out = append(out, f)
		}
	}

	return out
}

// yankedOf reads PEP 691's yanked: false, true, or the reason.
func yankedOf(v any) (bool, string) {
	switch y := v.(type) {
	case bool:
		return y, ""
	case string:
		return true, y
	}

	return false, ""
}

// metadataOf is the SHA-256 of a file's core metadata as a page gives it: true or sha256=<hex> in HTML, true or
// {"sha256": hex} in JSON. "-" for metadata served without a known digest, "" for none.
func metadataOf(v any) string {
	switch m := v.(type) {
	case bool:
		if m {
			return "-"
		}
	case string:
		if s, ok := strings.CutPrefix(m, "sha256="); ok {
			return hexOr(s)
		}

		if m == "true" {
			return "-"
		}
	case map[string]any:
		if s, ok := m["sha256"].(string); ok {
			return hexOr(s)
		}

		return "-"
	}

	return ""
}

// sha256Hex is a SHA-256 as an index writes it.
var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

// hexOr is a digest an upstream gave when it is one, "-" (metadata without a known digest) for anything else: the
// value is written back into a page.
func hexOr(s string) string {
	if s = strings.ToLower(strings.TrimSpace(s)); sha256Hex.MatchString(s) {
		return s
	}

	return "-"
}

// renderJSON writes a project's page as PEP 691's JSON.
func renderJSON(name string, files []file) ([]byte, error) {
	type entry struct {
		Filename       string            `json:"filename"`
		URL            string            `json:"url"`
		Hashes         map[string]string `json:"hashes"`
		RequiresPython string            `json:"requires-python,omitempty"`
		Yanked         any               `json:"yanked,omitempty"`
		CoreMetadata   any               `json:"core-metadata,omitempty"`
		DistInfo       any               `json:"dist-info-metadata,omitempty"`
	}

	list := make([]entry, 0, len(files))
	for _, f := range files {
		e := entry{Filename: f.Filename, URL: f.URL, Hashes: map[string]string{}, RequiresPython: f.RequiresPython}
		if f.SHA256 != "" {
			e.Hashes["sha256"] = f.SHA256
		}

		if f.Yanked {
			e.Yanked = true
			if f.YankedReason != "" {
				e.Yanked = f.YankedReason
			}
		}

		if f.Metadata != "" {
			var meta any = true
			if f.Metadata != "-" {
				meta = struct {
					SHA256 string `json:"sha256"`
				}{f.Metadata}
			}

			e.CoreMetadata, e.DistInfo = meta, meta
		}

		list = append(list, e)
	}

	return response.Marshal(struct {
		Meta  apiMeta `json:"meta"`
		Name  string  `json:"name"`
		Files []entry `json:"files"`
	}{meta10, name, list})
}

// renderHTML writes a project's page as PEP 503's HTML, the attributes of PEP 592 and 658 on each link.
func renderHTML(name string, files []file) []byte {
	var b strings.Builder
	title := html.EscapeString(name)
	fmt.Fprintf(&b, "<!DOCTYPE html>\n<html>\n<head>\n<meta name=\"pypi:repository-version\" content=\"1.0\">\n"+
		"<title>Links for %s</title>\n</head>\n<body>\n<h1>Links for %s</h1>\n", title, title)
	for _, f := range files {
		href := f.URL
		if f.SHA256 != "" {
			href += "#sha256=" + f.SHA256
		}

		fmt.Fprintf(&b, `<a href="%s"`, html.EscapeString(href))
		if f.RequiresPython != "" {
			fmt.Fprintf(&b, ` data-requires-python="%s"`, html.EscapeString(f.RequiresPython))
		}

		if f.Yanked {
			fmt.Fprintf(&b, ` data-yanked="%s"`, html.EscapeString(f.YankedReason))
		}

		if f.Metadata != "" {
			meta := "true"
			if f.Metadata != "-" {
				meta = "sha256=" + f.Metadata
			}

			meta = html.EscapeString(meta)
			fmt.Fprintf(&b, ` data-core-metadata="%s" data-dist-info-metadata="%s"`, meta, meta)
		}

		fmt.Fprintf(&b, ">%s</a><br>\n", html.EscapeString(f.Filename))
	}

	b.WriteString("</body>\n</html>\n")

	return []byte(b.String())
}

// renderNames writes the index's root, the projects held.
func renderNames(names []string, wantJSON bool) ([]byte, error) {
	if wantJSON {
		type project struct {
			Name string `json:"name"`
		}

		projects := make([]project, 0, len(names))
		for _, n := range names {
			projects = append(projects, project{n})
		}

		return response.Marshal(struct {
			Meta     apiMeta   `json:"meta"`
			Projects []project `json:"projects"`
		}{meta10, projects})
	}

	var b strings.Builder
	b.WriteString("<!DOCTYPE html>\n<html>\n<head>\n<meta name=\"pypi:repository-version\" content=\"1.0\">\n" +
		"<title>Simple index</title>\n</head>\n<body>\n")
	for _, n := range names {
		fmt.Fprintf(&b, "<a href=\"%s/\">%s</a><br>\n", html.EscapeString(n), html.EscapeString(n))
	}

	b.WriteString("</body>\n</html>\n")

	return []byte(b.String()), nil
}
