// Package validation centralizes JSON body parsing, normalization and struct tag validation.
// A handler declares its input with `validate` and `normalize` tags and calls Bind.
//
//	type createInput struct {
//	    Name string `json:"name" validate:"required,max=100" normalize:"trim"`
//	}
//
//	in, ok, resp := validation.Bind[createInput](c)
//	if !ok {
//	    return resp
//	}
package validation

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/go-playground/validator/v10"
	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/jsonnum"
)

var build = sync.OnceValue(func() *validator.Validate {
	v := validator.New(validator.WithRequiredStructEnabled())

	// Error fields name the JSON key the client sent, not the Go field.
	v.RegisterTagNameFunc(func(fld reflect.StructField) string {
		tag := fld.Tag.Get("json")
		if tag == "" || tag == "-" {
			return fld.Name
		}

		tag, _, _ = strings.Cut(tag, ",")

		return tag
	})

	_ = v.RegisterValidation("notblank", func(fl validator.FieldLevel) bool {
		return strings.TrimSpace(fl.Field().String()) != ""
	})

	// A slug is what project, repository and role names are: lowercase letters, digits,
	// dash and underscore, starting with a letter.
	_ = v.RegisterValidation("slug", func(fl validator.FieldLevel) bool {
		return IsSlug(fl.Field().String())
	})

	return v
})

// MaxBody is the largest JSON body Bind reads, set from limits.json_body at boot. Uploads do not go through Bind.
var MaxBody = 1 << 20

var versionRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$`)

// IsVersion reports whether s may be a version: up to 64 letters, digits and . _ + -, starting with
// a letter or digit.
func IsVersion(s string) bool { return versionRe.MatchString(s) }

// IsSlug reports whether s is a safe identifier for a name used in paths and labels.
func IsSlug(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}

	for i, r := range s {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= '0' && r <= '9' && i > 0:
		case (r == '-' || r == '_') && i > 0:
		default:
			return false
		}
	}

	return true
}

// V returns the validator.
func V() *validator.Validate { return build() }

// FieldError is one refused field, as the response lists it.
type FieldError struct {
	Field   string `json:"field"`
	Rule    string `json:"rule"`
	Message string `json:"message"`
}

// Bind parses the body into T, normalizes, validates, and on failure writes the 400 itself.
// The caller returns resp when ok is false.
func Bind[T any](c fiber.Ctx) (in T, ok bool, resp error) {
	body := c.Body()
	if len(body) > MaxBody {
		return in, false, response.Coded(c, fiber.StatusRequestEntityTooLarge,
			fmt.Sprintf("request body is larger than %d bytes", MaxBody))
	}

	if len(bytes.TrimSpace(body)) == 0 {
		return in, false, response.BadRequestFields(c, "Request body is required",
			[]FieldError{{Field: "", Rule: "required", Message: "Request body is required"}})
	}

	if err := json.Unmarshal(body, &in, jsonnum.Options); err != nil {
		return in, false, response.BadRequestFields(c, "Request body is not valid JSON: "+err.Error(),
			[]FieldError{{Field: "", Rule: "type", Message: err.Error()}})
	}

	applyNormalizeTags(reflect.ValueOf(&in))

	if err := V().Struct(in); err != nil {
		fields := Humanize(err)

		return in, false, response.BadRequestFields(c, Summary(fields), fields)
	}

	return in, true, nil
}

// Humanize turns validator errors into field errors.
func Humanize(err error) []FieldError {
	verrs, ok := errors.AsType[validator.ValidationErrors](err)
	if !ok {
		return []FieldError{{Field: "", Rule: "invalid", Message: err.Error()}}
	}

	out := make([]FieldError, 0, len(verrs))
	for _, fe := range verrs {
		out = append(out, FieldError{Field: fe.Field(), Rule: fe.Tag(), Message: message(fe)})
	}

	return out
}

// Summary joins field errors into one line.
func Summary(fields []FieldError) string {
	parts := make([]string, 0, len(fields))
	for _, f := range fields {
		parts = append(parts, f.Message)
	}

	return strings.Join(parts, ", ")
}

// message words a refused field as a sentence a person reads under the field or in a toast: the json name made
// readable, account_ids[0] as "Account ids entry 1".
func message(fe validator.FieldError) string {
	name := label(fe.Field())
	switch fe.Tag() {
	case "required", "notblank":
		return name + " is required"
	case "max":
		return fmt.Sprintf("%s must be at most %s%s", name, fe.Param(), unit(fe))
	case "min":
		return fmt.Sprintf("%s must be at least %s%s", name, fe.Param(), unit(fe))
	case "len":
		return fmt.Sprintf("%s must be exactly %s%s", name, fe.Param(), unit(fe))
	case "numeric", "number":
		return name + " must be digits only"
	case "oneof":
		return fmt.Sprintf("%s must be one of %s", name, fe.Param())
	case "email":
		return name + " must be an email address"
	case "uuid":
		return name + " must be an id"
	case "slug":
		return name + " must be lowercase letters, digits, dash or underscore, starting with a letter"
	default:
		return fmt.Sprintf("%s is not valid (%s)", name, fe.Tag())
	}
}

var indexed = regexp.MustCompile(`^(.*)\[(\d+)\]$`)

// label is a json field name as words: underscores to spaces, the first letter up, an index as the entry's number.
func label(field string) string {
	entry := ""
	if m := indexed.FindStringSubmatch(field); m != nil {
		n, _ := strconv.Atoi(m[2])
		field, entry = m[1], fmt.Sprintf(" entry %d", n+1)
	}

	words := strings.ReplaceAll(field, "_", " ")
	if words == "" {
		return "A value"
	}

	return strings.ToUpper(words[:1]) + words[1:] + entry
}

// unit says what a bound counts: the characters of a text, the entries of a list, nothing for a number.
func unit(fe validator.FieldError) string {
	switch fe.Kind() {
	case reflect.String:
		return " characters"
	case reflect.Slice, reflect.Array, reflect.Map:
		return " entries"
	default:
		return ""
	}
}

func applyNormalizeTags(v reflect.Value) {
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return
		}

		v = v.Elem()
	}

	if v.Kind() != reflect.Struct {
		return
	}

	t := v.Type()
	for i := range v.NumField() {
		fv := v.Field(i)
		tag := t.Field(i).Tag.Get("normalize")
		if fv.Kind() == reflect.Struct {
			applyNormalizeTags(fv)
		}

		if tag == "" || !fv.CanSet() || fv.Kind() != reflect.String {
			continue
		}

		s := fv.String()
		for op := range strings.SplitSeq(tag, ",") {
			switch strings.TrimSpace(op) {
			case "trim":
				s = strings.TrimSpace(s)
			case "lower":
				s = strings.ToLower(s)
			case "normalize":
				s = strings.ToLower(strings.TrimSpace(s))
			}
		}

		fv.SetString(s)
	}
}
