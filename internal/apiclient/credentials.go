package apiclient

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/yousysadmin/pkgyard/internal/atomicfile"
	"github.com/yousysadmin/pkgyard/internal/jsonnum"
)

// Credentials is what login saves, keyed by server URL.
type Credentials struct {
	Servers map[string]SavedSession `json:"servers"`
	Default string                  `json:"default"`
}

// SavedSession is one saved token.
type SavedSession struct {
	Token string `json:"token"`
	Email string `json:"email"`

	// Project is the one pkgyard project use chose for this server.
	Project string `json:"project,omitempty"`
}

// credentialsPath is $XDG_CONFIG_HOME/pkgyard/credentials.json or the equivalent under the home directory.
// PKGYARD_CREDENTIALS overrides it.
func credentialsPath() (string, error) {
	if p := os.Getenv("PKGYARD_CREDENTIALS"); p != "" {
		return p, nil
	}

	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(dir, "pkgyard", "credentials.json"), nil
}

// LoadCredentials reads the saved sessions, empty when none exist.
func LoadCredentials() (*Credentials, error) {
	p, err := credentialsPath()
	if err != nil {
		return nil, err
	}

	creds := &Credentials{Servers: map[string]SavedSession{}}
	data, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return creds, nil
		}

		return nil, err
	}

	// An empty file is an empty credential set, which is what a fresh mktemp handed
	// in through PKGYARD_CREDENTIALS looks like.
	if len(bytes.TrimSpace(data)) == 0 {
		return creds, nil
	}

	if err := jsonnum.Unmarshal(data, creds); err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}

	if creds.Servers == nil {
		creds.Servers = map[string]SavedSession{}
	}

	return creds, nil
}

// Save writes the credentials owner-only.
func (c *Credentials) Save() error {
	p, err := credentialsPath()
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}

	data, err := jsonnum.MarshalIndent(c)
	if err != nil {
		return err
	}

	// A new file renamed over the old one: always 0600, whatever mode a file already there had, and never half written.
	return atomicfile.Write(p, append(data, '\n'), 0o600)
}

// Forget drops the saved session for server, expired or not, and the default when it named that server.
// Server empty is the default.
func Forget(server string) (string, error) {
	creds, err := LoadCredentials()
	if err != nil {
		return "", err
	}

	server = cmp.Or(server, creds.Default)

	server = strings.TrimRight(server, "/")
	delete(creds.Servers, server)
	if creds.Default == server {
		creds.Default = ""
	}

	return server, creds.Save()
}

// UseProject saves the project commands against server act in, empty for none. Server empty is the default.
func UseProject(server, project string) error {
	creds, err := LoadCredentials()
	if err != nil {
		return err
	}

	// The server every command would talk to: the flag, PKGYARD_SERVER, then the saved default.
	if server == "" {
		server = cmp.Or(os.Getenv("PKGYARD_SERVER"), creds.Default)
	}

	server = strings.TrimRight(server, "/")
	saved, ok := creds.Servers[server]
	if !ok {
		return fmt.Errorf("not signed in to %s, run pkgyard login --server %s", server, server)
	}

	saved.Project = project
	creds.Servers[server] = saved

	return creds.Save()
}

// FromEnvOrSaved builds a client for server (or the saved default when empty), using PKGYARD_TOKEN when set and the saved
// token otherwise. The project is PKGYARD_PROJECT, else the one saved for the server.
func FromEnvOrSaved(server string) (*Client, error) {
	server = cmp.Or(server, os.Getenv("PKGYARD_SERVER"))

	creds, err := LoadCredentials()
	if err != nil {
		return nil, err
	}

	server = cmp.Or(server, creds.Default)

	if server == "" {
		return nil, errors.New("no server: pass --server, set PKGYARD_SERVER, or run pkgyard login")
	}

	server = strings.TrimRight(server, "/")
	token := os.Getenv("PKGYARD_TOKEN")
	saved, ok := creds.Servers[server]
	if token == "" {
		if !ok {
			return nil, fmt.Errorf("not signed in to %s, run pkgyard login --server %s", server, server)
		}

		token = saved.Token
	}

	c := New(server, token)
	c.saved = token == saved.Token
	c.Project = cmp.Or(os.Getenv("PKGYARD_PROJECT"), saved.Project)
	if c.Project == "" && strings.HasPrefix(token, ServiceTokenPrefix) {
		c.Project, err = c.serviceProject()
		if err != nil {
			return nil, err
		}
	}

	return c, nil
}
