package auth

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"github.com/yousysadmin/pkgyard/internal/core/crypto"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/core/validation"
	"github.com/yousysadmin/pkgyard/internal/domain"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
)

// The second step of a sign-in. The first, a password or the identity provider, ends in a challenge:
// a sealed token naming the account, kept by the browser in a cookie and returned to the CLI in the body.
// Whoever presents it with an authenticator code, a recovery code or a passkey assertion gets the session.

const (
	// PendingCookie holds the challenge in a browser, the only place it is, under its __Host- name on an https
	// console (PendingCookieName).
	PendingCookie = "pkgyard_second_factor"

	// pendingTTL is how long the second step may take.
	pendingTTL = 5 * time.Minute

	// Wrong codes in a row before the factor locks, and for how long. Five is more than a person mistypes,
	// fifteen minutes turns a guess at six digits into years.
	factorMaxFailures = 5
	factorLockout     = 15 * time.Minute

	// TOTP step length and the steps accepted either side of now.
	totpPeriod = 30
	totpSkew   = 1
)

// pending is the sealed challenge. ID spends it once, Pass ties it to the password it was earned with, so a
// password changed in the meantime ends it.
type pending struct {
	ID      string    `json:"i"`
	UserID  string    `json:"u"`
	Via     string    `json:"v"`
	Pass    string    `json:"p"`
	Expires time.Time `json:"e"`
}

// passwordMark is a short digest of a password hash, kept inside the sealed challenge alone.
func passwordMark(hash string) string {
	sum := sha256.Sum256([]byte(hash))

	return hex.EncodeToString(sum[:8])
}

func (h *Handler) pendingSealer() *crypto.Service {
	return crypto.NewFor(h.Runtime.Config.Auth.JWTSecret, crypto.KeySecondFactor)
}

// challenge seals a pending sign-in for u, sets the cookie and returns what the caller is told.
func (h *Handler) challenge(c fiber.Ctx, u *usermodel.User, via string) (*SecondFactorAsk, error) {
	p := pending{ID: rand.Text(), UserID: u.ID, Via: via, Pass: passwordMark(u.PasswordHash),
		Expires: time.Now().UTC().Add(pendingTTL)}
	tok, err := h.pendingSealer().SealJSON(p)
	if err != nil {
		return nil, err
	}

	c.Cookie(h.stepCookie(PendingCookieName(h.Runtime.Config), tok, p.Expires))

	// The audit trail names the account the password was right for.
	domain.SetRequestContext(c, &domain.RequestContext{User: u})

	return &SecondFactorAsk{Methods: u.SecondFactors(), ExpiresAt: p.Expires}, nil
}

func (h *Handler) clearPending(c fiber.Ctx) {
	c.Cookie(h.stepCleared(PendingCookieName(h.Runtime.Config)))
}

var errNoPending = errors.New("the sign-in expired, start again")

// pendingUser opens the challenge in the cookie and loads its account, refusing one disabled in the meantime.
func (h *Handler) pendingUser(c fiber.Ctx) (*usermodel.User, *pending, error) {
	token, ok := ReadCookie(c, PendingCookieName(h.Runtime.Config))
	if !ok || token == "" {
		return nil, nil, errNoPending
	}

	var p pending
	if err := h.pendingSealer().OpenJSON(token, &p); err != nil || time.Now().After(p.Expires) {
		return nil, nil, errNoPending
	}

	u, err := h.Runtime.Store.User.GetByID(c.Context(), p.UserID)
	if err != nil {
		return nil, nil, err
	}

	if u == nil || u.Disabled || p.ID == "" || p.Pass != passwordMark(u.PasswordHash) {
		return nil, nil, errNoPending
	}

	// A challenge answered already is refused before any code is spent on it.
	if spent, err := h.Runtime.Store.Passkey.ChallengeSpent(c.Context(), pendingKey(&p)); err != nil || spent {
		return nil, nil, cmp.Or(err, errNoPending)
	}

	domain.SetRequestContext(c, &domain.RequestContext{User: u})

	return u, &p, nil
}

// pendingKey is the challenge's entry among the spent ones, apart from the passkey ceremonies'.
func pendingKey(p *pending) string { return "pending:" + p.ID }

// spendPending marks the challenge answered, on any server, so a copy of it opens no second session.
func (h *Handler) spendPending(ctx context.Context, p *pending) error {
	first, err := h.Runtime.Store.Passkey.SpendChallenge(ctx, pendingKey(p), p.Expires)
	if err != nil {
		return err
	}

	if !first {
		return errNoPending
	}

	return nil
}

// refusePending answers a pending lookup that failed.
func refusePending(c fiber.Ctx, err error) error {
	if errors.Is(err, errNoPending) {
		return response.Unauthorized(c, err.Error())
	}

	return response.Internal(c, err)
}

// Pending serves GET /auth/2fa: the sign-in waiting in this browser, for the page single sign-on lands on.
func (h *Handler) Pending(c fiber.Ctx) error {
	u, _, err := h.pendingUser(c)
	if err != nil {
		return refusePending(c, err)
	}

	return response.Success(c, PendingResponse{Email: u.Email, Methods: u.SecondFactors()})
}

// SecondFactor serves POST /auth/2fa: an authenticator or recovery code finishing a sign-in.
func (h *Handler) SecondFactor(c fiber.Ctx) error {
	in, ok, resp := validation.Bind[secondFactorInput](c)
	if !ok {
		return resp
	}

	u, p, err := h.pendingUser(c)
	if err != nil {
		return refusePending(c, err)
	}

	used, ok := h.consumeCode(c.Context(), u, in.Code)
	if !ok {
		return response.Unauthorized(c, "the code is not valid")
	}

	if used == "recovery" {
		left, _ := h.Runtime.Store.User.RemainingRecoveryCodes(c.Context(), u.ID)
		h.Runtime.Log.Warn("recovery code used at sign-in", "user", u.ID, "left", left)
	}

	h.clearPending(c)
	if err := h.spendPending(c.Context(), p); err != nil {
		return refusePending(c, err)
	}

	return h.signIn(c, u, p.Via+"+"+used)
}

// consumeCode checks an authenticator code, or a recovery code, under one lockout, and spends it.
// It says which kind it was.
func (h *Handler) consumeCode(ctx context.Context, u *usermodel.User, code string) (string, bool) {
	if !h.attempt(ctx, u.ID) {
		return "", false
	}

	if u.TOTPEnabled {
		if step, ok := h.verifyTOTP(u.TOTPSecret, code); ok {
			return "totp", h.claimStep(ctx, u.ID, step)
		}
	}

	if looksLikeRecoveryCode(code) {
		claimed, err := h.Runtime.Store.User.ClaimRecoveryCode(ctx, u.ID, hashRecoveryCode(code))
		if err != nil {
			h.Runtime.Log.Error("recovery code claim failed", "user", u.ID, "err", err)

			return "", false
		}

		if claimed {
			h.clearFactorFailures(ctx, u.ID)

			return "recovery", true
		}
	}

	return "", false
}

// consumeTOTP checks and spends an authenticator code alone, for the account pages.
func (h *Handler) consumeTOTP(ctx context.Context, u *usermodel.User, code string) bool {
	if !h.attempt(ctx, u.ID) {
		return false
	}

	step, ok := h.verifyTOTP(u.TOTPSecret, code)
	if !ok {
		return false
	}

	return h.claimStep(ctx, u.ID, step)
}

// verifyTOTP opens the sealed secret and finds the time step the code belongs to. The step is what makes a code single
// use: with a skew of one a code is valid for 90 seconds, long enough to be relayed.
func (h *Handler) verifyTOTP(sealed, code string) (int64, bool) {
	secret, err := h.Runtime.Crypto.Decrypt(sealed)
	if err != nil || secret == "" {
		return 0, false
	}

	now := time.Now()
	opts := totp.ValidateOpts{Period: totpPeriod, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1}
	for delta := -totpSkew; delta <= totpSkew; delta++ {
		at := now.Add(time.Duration(delta*totpPeriod) * time.Second)
		if ok, err := totp.ValidateCustom(code, secret, at, opts); err == nil && ok {
			return at.Unix() / totpPeriod, at.Unix() > 0
		}
	}

	return 0, false
}

// claimStep burns a verified step, refusing a replay.
func (h *Handler) claimStep(ctx context.Context, userID string, step int64) bool {
	claimed, err := h.Runtime.Store.User.ClaimTOTPStep(ctx, userID, step)
	if err != nil {
		h.Runtime.Log.Error("totp step claim failed", "user", userID, "err", err)

		return false
	}

	if !claimed {
		h.Runtime.Log.Warn("totp code replayed", "user", userID)

		return false
	}

	h.clearFactorFailures(ctx, userID)

	return true
}

// attempt counts a try at the second factor and reports whether the code may be checked.
// A locked factor answers like a wrong code, so a right guess during the lock learns nothing.
func (h *Handler) attempt(ctx context.Context, userID string) bool {
	ok, err := h.Runtime.Store.User.TakeFactorAttempt(ctx, userID, factorMaxFailures, factorLockout)
	if err != nil {
		h.Runtime.Log.Error("second factor attempt not counted", "user", userID, "err", err)

		return false
	}

	if !ok {
		h.Runtime.Log.Warn("second factor is locked after wrong codes", "user", userID)
	}

	return ok
}

func (h *Handler) clearFactorFailures(ctx context.Context, userID string) {
	if err := h.Runtime.Store.User.ClearFactorFailures(ctx, userID); err != nil {
		h.Runtime.Log.Error("second factor failures not cleared", "user", userID, "err", err)
	}
}

// owesSecondFactor reports an account the installation holds until it enrols a second factor.
func (h *Handler) owesSecondFactor(u *usermodel.User) bool {
	return OwesSecondFactor(h.Runtime.Config.Auth.RequireSecondFactor, u)
}

// OwesSecondFactor is owesSecondFactor for the session middleware.
func OwesSecondFactor(required bool, u *usermodel.User) bool {
	return required && u.ManagesOwnCredentials() && !u.HasSecondFactor()
}
