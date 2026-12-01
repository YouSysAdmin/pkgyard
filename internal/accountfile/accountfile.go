// Package accountfile reads /etc/passwd, /etc/group and /etc/shadow, the colon separated account files every
// reader of local accounts parses the same way: resources, the inventory and the test machine.
package accountfile

import "strings"

// The fields an entry of each file has at least.
const (
	PasswdFields = 7
	GroupFields  = 4
	ShadowFields = 2
)

// Entries are the entries of an account file split at the colons. Comments, NIS "+" lines and lines with fewer than
// min fields are left out.
func Entries(data []byte, min int) [][]string {
	var out [][]string
	for line := range strings.SplitSeq(string(data), "\n") {
		f := strings.Split(line, ":")
		if len(f) < min || f[0] == "" || strings.HasPrefix(f[0], "#") || strings.HasPrefix(f[0], "+") {
			continue
		}

		out = append(out, f)
	}

	return out
}

// Find is the entry of name, false when the file has none.
func Find(data []byte, name string, min int) ([]string, bool) {
	for _, f := range Entries(data, min) {
		if f[0] == name {
			return f, true
		}
	}

	return nil, false
}

// Members are the user names of a group entry's member field.
func Members(group []string) []string {
	var out []string
	for m := range strings.SplitSeq(group[3], ",") {
		if m = strings.TrimSpace(m); m != "" {
			out = append(out, m)
		}
	}

	return out
}
