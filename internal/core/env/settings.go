package env

import (
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/text"
)

// Setting is one key as the server runs with it, for the System page. A secret's value is never in it: Hidden says
// it was left out, Set whether it has one. A connection string is shown with its password replaced.
type Setting struct {
	Name   string `json:"name"`
	Env    string `json:"env"`
	Type   string `json:"type"`
	Value  string `json:"value"`
	Set    bool   `json:"set"`
	Hidden bool   `json:"hidden,omitempty"`
}

// Settings lists every key of c in declaration order, the secrets left out. Fields tagged secret:"hide" are never
// shown, secret:"url" is shown without its password, secret:"named-url" a name=url list so, a key=value one not at
// all.
func Settings(c *Config) []Setting {
	var out []Setting
	walkConfig(reflect.ValueOf(*c), "", func(key string, f reflect.StructField, fv reflect.Value) {
		s := Setting{Name: key, Env: envName(key), Type: kindOf(f.Type), Set: !fv.IsZero()}
		switch f.Tag.Get("secret") {
		case "hide":
			s.Hidden = true
		case "url":
			s.Value = shown(fv, text.RedactDSN)
		case "named-url":
			s.Value = shown(fv, text.RedactNamed)
		default:
			s.Value = shown(fv, func(x string) string { return x })
		}

		out = append(out, s)
	})

	return out
}

// shown writes a value as pkgyard.yaml would hold it, each string through clean.
func shown(v reflect.Value, clean func(string) string) string {
	switch {
	case v.Type() == reflect.TypeFor[time.Duration]():
		return text.ShortDuration(time.Duration(v.Int()))
	case v.Kind() == reflect.Slice:
		parts := make([]string, v.Len())
		for i := range v.Len() {
			parts[i] = clean(fmt.Sprint(v.Index(i).Interface()))
		}

		return strings.Join(parts, ", ")
	case v.Kind() == reflect.String:
		return clean(v.String())
	default:
		return fmt.Sprint(v.Interface())
	}
}
