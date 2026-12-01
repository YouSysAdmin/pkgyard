package accountfile

import (
	"slices"
	"testing"
)

func TestEntriesFindAndMembers(t *testing.T) {
	group := []byte("# local\nroot:x:0:\ndocker:x:999:app, deploy\n+nis\nshort:x\n")
	if got := Entries(group, GroupFields); len(got) != 2 {
		t.Fatalf("entries = %v", got)
	}

	g, ok := Find(group, "docker", GroupFields)
	if !ok || g[2] != "999" || !slices.Equal(Members(g), []string{"app", "deploy"}) {
		t.Fatalf("docker = %v %v", g, ok)
	}

	if _, ok := Find(group, "short", GroupFields); ok {
		t.Fatal("a short line was found")
	}
}
