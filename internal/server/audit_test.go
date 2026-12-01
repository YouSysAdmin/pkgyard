package server

import (
	"encoding/json/v2"
	"strings"
	"testing"
)

// A secret-looking key is masked at any depth, attributes nest freely.
func TestAuditDetailMasksNestedSecrets(t *testing.T) {
	body := []byte(`{"name":"db","password":"top","attrs":{"db":{"password":"hunter2","host":"x"},"list":[{"api_key":"k","n":1}],"deep":[[{"password":"buried"}]]},"secrets":["a"]}`)
	out, _ := json.Marshal(auditDetail(body))
	for _, leaked := range []string{"top", "hunter2", `"k"`, `["a"]`, "buried"} {
		if strings.Contains(string(out), leaked) {
			t.Errorf("%s leaked in %s", leaked, out)
		}
	}

	if !strings.Contains(string(out), `"host":"x"`) || !strings.Contains(string(out), `"n":1`) {
		t.Errorf("a plain field was lost in %s", out)
	}
}

// The body is kept with its numbers as written: a whole number stays an integer, a decimal a float.
func TestAuditDetailKeepsNumberKinds(t *testing.T) {
	d := auditDetail([]byte(`{"interval_seconds":0,"hours":24,"ratio":0.5,"nested":{"n":3}}`))
	if _, ok := d["interval_seconds"].(int64); !ok {
		t.Errorf("0 decoded as %T", d["interval_seconds"])
	}

	if _, ok := d["ratio"].(float64); !ok {
		t.Errorf("0.5 decoded as %T", d["ratio"])
	}

	if _, ok := d["nested"].(map[string]any)["n"].(int64); !ok {
		t.Errorf("a nested 3 decoded as %T", d["nested"].(map[string]any)["n"])
	}
}
