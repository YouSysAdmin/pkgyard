// Package limitio reads a whole stream within a size, refusing a larger one instead of keeping the start of it.
package limitio

import (
	"errors"
	"fmt"
	"io"
)

// ErrTooLarge is a stream past the limit, wrapped with the limit.
var ErrTooLarge = errors.New("too large")

// ReadAll reads r to its end, an error wrapping ErrTooLarge when it holds more than limit bytes.
func ReadAll(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}

	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w, more than %d bytes", ErrTooLarge, limit)
	}

	return data, nil
}
