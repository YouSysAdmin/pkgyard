package serve

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestListDir(t *testing.T) {
	t1 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	all := []served{
		{path: "key.asc", size: -1},
		{path: "dists/bookworm/InRelease", size: 10, modified: t1},
		{path: "dists/bookworm/main/binary-amd64/Packages", size: 20, modified: t2},
		{path: "pool/main/h/hello/hello_1.0_amd64.deb", size: 30, modified: t1},
		{path: "pool/main/h/hello/hello 1.0+x.deb", size: 40, modified: t1},
	}

	root, ok := listDir(all, "")
	if !ok || len(root) != 3 || root[0].Name != "dists" || !root[0].Dir || root[0].Href != "dists/" ||
		root[0].Files != 2 || !root[0].Modified.Equal(t2) || root[2].Name != "key.asc" || root[2].SizeText() != "-" {
		t.Fatalf("root = %+v", root)
	}

	files, ok := listDir(all, "pool/main/h/hello")
	if !ok || len(files) != 2 || files[0].Href != "hello%201.0+x.deb" || files[1].Size != 30 {
		t.Fatalf("files = %+v", files)
	}

	if _, ok := listDir(all, "pool/main/x"); ok {
		t.Error("a directory nothing is under was listed")
	}

	// A file is not a directory.
	if _, ok := listDir(all, "key.asc"); ok {
		t.Error("a file was listed as a directory")
	}
}

func TestCrumbs(t *testing.T) {
	got := crumbs("stable", "dists/bookworm")
	want := []Crumb{{"stable", "../../"}, {"dists", "../"}, {"bookworm", "./"}}
	if len(got) != len(want) {
		t.Fatalf("crumbs = %+v", got)
	}

	for i := range want {
		if got[i] != want[i] {
			t.Errorf("crumb %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// The page escapes names, a file named like markup is shown as text.
func TestBrowsePageEscapes(t *testing.T) {
	entries, _ := listDir([]served{{path: "<img src=x onerror=alert(1)>.deb", size: 1}}, "")
	var buf bytes.Buffer
	if err := browseTmpl.Execute(&buf, browsePage{Repo: "r", Path: "", Crumbs: crumbs("r", ""), Entries: entries,
		Visibility: "public"}); err != nil {
		t.Fatal(err)
	}

	if strings.Contains(buf.String(), "<img") || !strings.Contains(buf.String(), "&lt;img src=x onerror=alert(1)&gt;.deb") {
		t.Errorf("page = %s", buf.String())
	}
}
