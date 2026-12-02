package oci

import (
	"slices"
	"testing"
)

func TestCompareVersions(t *testing.T) {
	tags := []string{"10", "9", "1.27", "1.27-alpine", "1.9", "1.010", "99999999999999999999",
		"100000000000000000000", "latest"}
	slices.SortFunc(tags, compareVersions)
	want := []string{"1.9", "1.010", "1.27-alpine", "1.27", "9", "10", "99999999999999999999",
		"100000000000000000000", "latest"}
	if !slices.Equal(tags, want) {
		t.Errorf("sorted = %v, want %v", tags, want)
	}
}
