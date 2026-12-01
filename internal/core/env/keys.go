package env

import (
	"cmp"
	"reflect"
	"strings"
	"time"
)

// envName is the environment variable of a key: database.dsn is PKGYARD_DATABASE_DSN.
func envName(key string) string {
	return "PKGYARD_" + strings.ToUpper(strings.ReplaceAll(key, ".", "_"))
}

// walkConfig calls fn for every setting below v in declaration order, with its dotted key, its field and its value.
// A section is walked into, a field tagged "-" is none, one without a tag goes by its lowercased name.
func walkConfig(v reflect.Value, prefix string, fn func(key string, f reflect.StructField, fv reflect.Value)) {
	t := v.Type()
	for i := range t.NumField() {
		f := t.Field(i)
		name := f.Tag.Get("mapstructure")
		if !f.IsExported() || name == "-" {
			continue
		}

		name = cmp.Or(name, strings.ToLower(f.Name))

		key := name
		if prefix != "" {
			key = prefix + "." + name
		}

		if f.Type.Kind() == reflect.Struct {
			walkConfig(v.Field(i), key, fn)

			continue
		}

		fn(key, f, v.Field(i))
	}
}

func kindOf(t reflect.Type) string {
	switch {
	case t == reflect.TypeFor[time.Duration]():
		return "duration"
	case t.Kind() == reflect.Slice:
		return "list"
	case t.Kind() == reflect.Bool:
		return "bool"
	case t.Kind() == reflect.Int, t.Kind() == reflect.Int64:
		return "int"
	default:
		return "string"
	}
}
