// Package ids mints the primary keys, UUIDv7 so rows sort by creation. One function, so the uuid version is decided in
// one place.
package ids

import "uuid"

// New returns a UUIDv7 as a string. v7 and not v4: the leading bits are a timestamp,
// so inserts land at the edge of the index.
func New() string {
	return uuid.NewV7().String()
}

// Valid reports whether s is a uuid at all, which a filter value has to be before it is compared against a uuid column.
func Valid(s string) bool {
	_, err := uuid.Parse(s)

	return err == nil
}
