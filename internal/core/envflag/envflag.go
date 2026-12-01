// Package envflag reads a switch from an environment variable the same way everywhere: 1, true, yes or on is on,
// 0, false, no or off is off, in any case.
package envflag

import (
	"os"
	"strings"
)

// On says the variable is set to an on word.
func On(name string) bool {
	switch word(name) {
	case "1", "true", "yes", "on":
		return true
	}

	return false
}

// Off says the variable is set to an off word, a switch that is on unless turned off.
func Off(name string) bool {
	switch word(name) {
	case "0", "false", "no", "off":
		return true
	}

	return false
}

func word(name string) string { return strings.ToLower(strings.TrimSpace(os.Getenv(name))) }

// ValidName says s may name an environment variable: a letter or underscore, then letters, digits and underscores.
func ValidName(s string) bool {
	if s == "" {
		return false
	}

	for i, c := range s {
		letter := c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
		if !letter && (i == 0 || c < '0' || c > '9') {
			return false
		}
	}

	return true
}
