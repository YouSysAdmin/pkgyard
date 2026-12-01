package tests

import (
	"os/exec"
	"strings"
	"testing"
)

// The CLI carries no server: no Fiber, database, domains or console, and not the WebAuthn and TPM stack the
// server's passkey ceremonies need.
func TestBinariesStayApart(t *testing.T) {
	const mod = "github.com/yousysadmin/pkgyard/"
	server := []string{
		"github.com/gofiber/", "github.com/jackc/pgx", "github.com/spf13/viper",
		mod + "internal/database", mod + "internal/domain", mod + "internal/server", mod + "web",
	}
	forbidden := map[string][]string{
		mod + "cmd/pkgyard": append(server, "github.com/go-webauthn/", "github.com/google/go-tpm"),
	}
	for pkg, deny := range forbidden {
		out, err := exec.Command("go", "list", "-deps", pkg).Output()
		if err != nil {
			t.Fatalf("go list -deps %s: %v", pkg, err)
		}

		for dep := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
			for _, d := range deny {
				if strings.Contains(dep, d) {
					t.Errorf("%s links %s", pkg, dep)
				}
			}
		}
	}
}
