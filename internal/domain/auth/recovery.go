package auth

import (
	"context"
	"crypto/rand"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/digest"
	"github.com/yousysadmin/pkgyard/internal/core/response"
)

// Recovery codes are the way in when the authenticator and the passkeys are gone.
// Ten of them, sixteen symbols each from an alphabet without the look-alikes, about 79 bits, shown once.
const (
	recoveryCodeCount = 10
	recoveryCodeLen   = 16
	recoveryGroup     = 4
	recoveryAlphabet  = "abcdefghjkmnpqrstuvwxyz23456789"
)

// newRecoveryCodes mints a set, the codes as shown beside the hashes that are stored.
func newRecoveryCodes() ([]string, []string, error) {
	codes := make([]string, 0, recoveryCodeCount)
	hashes := make([]string, 0, recoveryCodeCount)
	fair := 256 - 256%len(recoveryAlphabet)
	for range recoveryCodeCount {
		var b strings.Builder
		n := 0
		for n < recoveryCodeLen {
			var r [1]byte
			if _, err := rand.Read(r[:]); err != nil {
				return nil, nil, err
			}

			// Rejection, not modulo, so every symbol is equally likely.
			if int(r[0]) >= fair {
				continue
			}

			if n > 0 && n%recoveryGroup == 0 {
				b.WriteByte('-')
			}

			b.WriteByte(recoveryAlphabet[int(r[0])%len(recoveryAlphabet)])
			n++
		}

		codes = append(codes, b.String())
		hashes = append(hashes, hashRecoveryCode(b.String()))
	}

	return codes, hashes, nil
}

// normalizeRecoveryCode folds case, dashes and spaces away.
func normalizeRecoveryCode(in string) string {
	return strings.NewReplacer("-", "", " ", "").Replace(strings.ToLower(strings.TrimSpace(in)))
}

// looksLikeRecoveryCode tells a recovery code from a six digit one, both arrive in the same field.
func looksLikeRecoveryCode(in string) bool {
	n := normalizeRecoveryCode(in)
	if len(n) != recoveryCodeLen {
		return false
	}

	for i := range len(n) {
		if !strings.ContainsRune(recoveryAlphabet, rune(n[i])) {
			return false
		}
	}

	return true
}

// hashRecoveryCode is the stored form. A fast hash is enough for a random 79 bit input.
func hashRecoveryCode(code string) string {
	return digest.Hex([]byte(normalizeRecoveryCode(code)))
}

// issueRecoveryCodes replaces the account's codes with a fresh set.
func (h *Handler) issueRecoveryCodes(ctx context.Context, userID string) ([]string, error) {
	codes, hashes, err := newRecoveryCodes()
	if err != nil {
		return nil, err
	}

	if err := h.Runtime.Store.User.ReplaceRecoveryCodes(ctx, userID, hashes); err != nil {
		return nil, err
	}

	return codes, nil
}

// RegenerateRecoveryCodes serves POST /auth/recovery-codes: a fresh set behind the password, the old one void.
// The person asking is usually the one whose authenticator is gone, so a code cannot gate it.
func (h *Handler) RegenerateRecoveryCodes(c fiber.Ctx) error {
	u, err := h.localSelf(c)
	if err != nil {
		return err
	}

	if err := h.reauth(c, u); err != nil {
		return err
	}

	if !u.HasSecondFactor() {
		return response.BadRequest(c, "the account has no second factor to recover")
	}

	codes, err := h.issueRecoveryCodes(c.Context(), u.ID)
	if err != nil {
		return response.Internal(c, err)
	}

	return response.Success(c, RecoveryCodesResponse{Codes: codes})
}
