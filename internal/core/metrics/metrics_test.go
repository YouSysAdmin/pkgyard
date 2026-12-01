package metrics

import (
	"strings"
	"testing"
)

func TestWriteCountersAndGauges(t *testing.T) {
	PackagesUploaded.Add("deb")
	PackagesUploaded.Add("deb")
	IndexesPublished.Add("ok")
	var b strings.Builder
	Write(&b, Gauge{Name: "pkgyard_test_gauge", Help: "A test.", Label: "status", Values: map[string]float64{"online": 3}})
	for _, want := range []string{
		"# TYPE pkgyard_packages_uploaded_total counter",
		`pkgyard_packages_uploaded_total{format="deb"} 2`,
		`pkgyard_indexes_published_total{outcome="ok"} 1`,
		`pkgyard_test_gauge{status="online"} 3`,
	} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("no %q in\n%s", want, b.String())
		}
	}
}
