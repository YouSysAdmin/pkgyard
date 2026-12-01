package auth

import (
	"errors"

	"github.com/gofiber/fiber/v3"
	"github.com/pquerna/otp/totp"
	"golang.org/x/crypto/bcrypt"

	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/core/validation"
	"github.com/yousysadmin/pkgyard/internal/domain"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
)

// localSelf loads the caller's account fresh and refuses one the identity provider owns.
func (h *Handler) localSelf(c fiber.Ctx) (*usermodel.User, error) {
	rc, err := domain.Caller(c)
	if err != nil {
		return nil, err
	}

	u, err := h.Runtime.Store.User.GetByID(c.Context(), rc.User.ID)
	if err != nil {
		return nil, response.Internal(c, err)
	}

	if u == nil {
		return nil, response.Unauthorized(c, "not authenticated")
	}

	if !u.ManagesOwnCredentials() {
		return nil, response.Forbidden(c, "this account signs in through the identity provider, its second factor is managed there")
	}

	return u, nil
}

// reauth reads the password a change of the account's factors is made behind and refuses a wrong one: a hijacked
// session alone changes none.
func (h *Handler) reauth(c fiber.Ctx, u *usermodel.User) error {
	in, ok, resp := validation.Bind[reauthInput](c)
	if !ok {
		return resp
	}

	if !h.passwordMatches(u, in.Password) {
		return response.Forbidden(c, "the password is wrong")
	}

	return nil
}

func (h *Handler) passwordMatches(u *usermodel.User, password string) bool {
	return u.PasswordHash != "" && bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)) == nil
}

// firstFactorCodes makes recovery codes when the account had no second factor before this one, so every account
// with one can recover: the codes shown and the hashes stored with the factor, nil for neither.
func firstFactorCodes(before *usermodel.User) (codes, hashes []string, err error) {
	if before.HasSecondFactor() {
		return nil, nil, nil
	}

	return newRecoveryCodes()
}

// lastFactorKept refuses removing the only second factor where one is required.
func (h *Handler) lastFactorKept(c fiber.Ctx, u *usermodel.User, removingTOTP bool) error {
	left := u.Passkeys
	if !removingTOTP {
		left--
		if u.TOTPEnabled {
			left++
		}
	}

	if h.Runtime.Config.Auth.RequireSecondFactor && left <= 0 {
		return lastFactorRefused(c)
	}

	return nil
}

// lastFactorRefused answers a removal that would leave an account that must hold a second factor without one.
func lastFactorRefused(c fiber.Ctx) error {
	return response.Conflict(c, "this installation requires a second factor, add another before removing this one")
}

// TOTPSetup serves POST /auth/totp/setup: a fresh secret behind the password, stored sealed and not yet in use.
// A hijacked session cannot enrol a factor the owner does not hold.
func (h *Handler) TOTPSetup(c fiber.Ctx) error {
	u, err := h.localSelf(c)
	if err != nil {
		return err
	}

	in, ok, resp := validation.Bind[reauthInput](c)
	if !ok {
		return resp
	}

	if u.TOTPEnabled {
		return response.Conflict(c, "an authenticator is already in use, remove it first")
	}

	if !h.passwordMatches(u, in.Password) {
		return response.Forbidden(c, "the password is wrong")
	}

	key, err := totp.Generate(totp.GenerateOpts{Issuer: "PkgYard", AccountName: u.Email})
	if err != nil {
		return response.Internal(c, err)
	}

	sealed, err := h.Runtime.Crypto.Encrypt(key.Secret())
	if err != nil {
		return response.Internal(c, err)
	}

	if err := h.Runtime.Store.User.SetTOTP(c.Context(), u.ID, sealed, false); err != nil {
		return response.Internal(c, err)
	}

	return response.Success(c, TOTPSetupResponse{Secret: key.Secret(), OTPAuthURL: key.URL()})
}

// TOTPEnable serves POST /auth/totp/enable: a code from the new secret proves the authenticator works and turns it on.
func (h *Handler) TOTPEnable(c fiber.Ctx) error {
	u, err := h.localSelf(c)
	if err != nil {
		return err
	}

	in, ok, resp := validation.Bind[totpCodeInput](c)
	if !ok {
		return resp
	}

	if u.TOTPEnabled {
		return response.Conflict(c, "the authenticator is already in use")
	}

	if u.TOTPSecret == "" {
		return response.BadRequest(c, "set the authenticator up first")
	}

	if !h.consumeTOTP(c.Context(), u, in.Code) {
		return response.BadRequest(c, "the code is not valid")
	}

	// The factor and the codes of a first one are stored together, never a factor without a way to recover.
	codes, hashes, err := firstFactorCodes(u)
	if err != nil {
		return response.Internal(c, err)
	}

	if err := h.Runtime.Store.User.EnableTOTP(c.Context(), u.ID, u.TOTPSecret, hashes); err != nil {
		return response.Internal(c, err)
	}

	h.Runtime.Log.Info("authenticator enabled", "user", u.ID)

	return response.Success(c, TOTPStateResponse{TOTPEnabled: true, RecoveryCodes: codes})
}

// TOTPDisable serves POST /auth/totp/disable, gated on a current code so a hijacked session cannot weaken the account.
func (h *Handler) TOTPDisable(c fiber.Ctx) error {
	u, err := h.localSelf(c)
	if err != nil {
		return err
	}

	in, ok, resp := validation.Bind[totpCodeInput](c)
	if !ok {
		return resp
	}

	if !u.TOTPEnabled {
		return response.BadRequest(c, "no authenticator is in use")
	}

	if err := h.lastFactorKept(c, u, true); err != nil {
		return err
	}

	if !h.consumeTOTP(c.Context(), u, in.Code) {
		return response.BadRequest(c, "the code is not valid")
	}

	if _, err := h.Runtime.Store.User.RemoveFactor(c.Context(), u.ID, "",
		h.Runtime.Config.Auth.RequireSecondFactor); err != nil {
		if errors.Is(err, usermodel.ErrLastFactor) {
			return lastFactorRefused(c)
		}

		return response.Internal(c, err)
	}

	h.Runtime.Log.Info("authenticator disabled", "user", u.ID)

	return response.Success(c, TOTPStateResponse{TOTPEnabled: false})
}
