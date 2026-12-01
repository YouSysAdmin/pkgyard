// Package atomicfile replaces files whole: a reader, or a machine that loses power, sees the old content or the new,
// never half of it. The CLI's saved login is written this way.
package atomicfile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/yousysadmin/pkgyard/internal/jsonnum"
)

// Write replaces path with data: a temp file of its own beside it, synced before the rename and the directory after.
func Write(path string, data []byte, mode fs.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}

	tmp := f.Name()
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(mode)
	}

	if err == nil {
		err = f.Sync()
	}

	if cerr := f.Close(); err == nil {
		err = cerr
	}

	if err == nil {
		err = os.Rename(tmp, path)
	}

	if err != nil {
		_ = os.Remove(tmp)

		return err
	}

	SyncDir(filepath.Dir(path))

	return nil
}

// SyncDir makes a rename in dir durable. A failure only weakens that, it is not reported.
func SyncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}

// WriteJSON is Write of v as JSON.
func WriteJSON(path string, v any, mode fs.FileMode) error {
	data, err := jsonnum.Marshal(v)
	if err != nil {
		return err
	}

	return Write(path, data, mode)
}

// ReadJSON reads a file Write or WriteJSON made, false when there is none or it does not parse.
func ReadJSON[T any](path string) (T, bool) {
	var v T
	data, err := os.ReadFile(path)
	if err != nil || jsonnum.Unmarshal(data, &v) != nil {
		return v, false
	}

	return v, true
}

// Remove removes path, a missing file is no error: what clears a state file.
func Remove(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	return nil
}
