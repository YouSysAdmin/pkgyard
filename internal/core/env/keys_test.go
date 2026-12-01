package env

import (
	"reflect"
	"testing"
)

func TestDefaultsAreKeys(t *testing.T) {
	seen := map[string]bool{}
	walkConfig(reflect.ValueOf(Config{}), "", func(key string, _ reflect.StructField, _ reflect.Value) {
		seen[key] = true
	})

	for name := range Defaults() {
		if !seen[name] {
			t.Errorf("a default is set for %s, which Config does not have", name)
		}
	}
}
