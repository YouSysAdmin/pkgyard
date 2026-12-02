package auth

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/crypto"
	"github.com/yousysadmin/pkgyard/internal/core/eventbus"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	corepasskey "github.com/yousysadmin/pkgyard/internal/core/passkey"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/core/validation"
	passkeymodel "github.com/yousysadmin/pkgyard/internal/models/passkey"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
)

const (
	// One cookie per ceremony, so a half done enrolment is never handed to the sign-in check.
	passkeyRegCookie   = "pkgyard_passkey_reg"
	passkeyLoginCookie = "pkgyard_passkey_login"

	maxPasskeysPerUser = 20
	maxPasskeyName     = 60
)

// webauthnService builds the relying party from the browser's Origin, which must name server.public_url's host when
// one is set. Taken on its own word the header would make the relying party whatever the caller declared.
func (h *Handler) webauthnService(c fiber.Ctx) (*corepasskey.Service, error) {
	origin := c.Get(fiber.HeaderOrigin)
	if origin == "" {
		return nil, errors.New("passkeys need a browser that sends an Origin header")
	}

	o, err := url.Parse(origin)
	if err != nil || o.Hostname() == "" {
		return nil, errors.New("the Origin header is not usable")
	}

	if pub, err := url.Parse(h.Runtime.Config.Server.PublicURL); err == nil && pub.Hostname() != "" &&
		!strings.EqualFold(pub.Hostname(), o.Hostname()) {
		return nil, fmt.Errorf("passkeys work at %s, the address in server.public_url", pub.Hostname())
	}

	return corepasskey.New(o.Hostname(), origin)
}

func (h *Handler) ceremonySealer() *crypto.Service {
	return crypto.NewFor(h.Runtime.Config.Auth.JWTSecret, crypto.KeyPasskey)
}

func (h *Handler) setCeremony(c fiber.Ctx, name string, sess *corepasskey.SessionData) error {
	sealed, err := h.ceremonySealer().SealJSON(sess)
	if err != nil {
		return err
	}

	c.Cookie(h.stepCookie(cookieName(h.Runtime.Config, name), sealed, time.Now().Add(corepasskey.CeremonyTimeout)))

	return nil
}

// takeCeremony reads and clears the ceremony cookie and spends its challenge in the database,
// so a captured finish request is refused on every server.
func (h *Handler) takeCeremony(c fiber.Ctx, name string) (*corepasskey.SessionData, error) {
	raw, ok := ReadCookie(c, cookieName(h.Runtime.Config, name))
	c.Cookie(h.stepCleared(cookieName(h.Runtime.Config, name)))
	if !ok || raw == "" {
		return nil, errors.New("no ceremony in progress")
	}

	var sd corepasskey.SessionData
	if err := h.ceremonySealer().OpenJSON(raw, &sd); err != nil {
		return nil, err
	}

	expires := sd.Expires
	if expires.IsZero() {
		expires = time.Now().Add(corepasskey.CeremonyTimeout)
	}

	first, err := h.Runtime.Store.Passkey.SpendChallenge(c.Context(), sd.Challenge, expires)
	if err != nil {
		return nil, err
	}

	if !first {
		return nil, errors.New("ceremony already used")
	}

	return &sd, nil
}

// webauthnUser is the library's view of an account and its passkeys.
func (h *Handler) webauthnUser(c fiber.Ctx, u *usermodel.User) (*corepasskey.User, []*passkeymodel.Passkey, error) {
	rows, err := h.Runtime.Store.Passkey.ListForUser(c.Context(), u.ID)
	if err != nil {
		return nil, nil, err
	}

	creds := make([]corepasskey.Credential, 0, len(rows))
	for _, r := range rows {
		cred, err := corepasskey.DecodeCredential(r.Credential)
		if err != nil {
			h.Runtime.Log.Error("stored passkey does not decode", "passkey", r.ID, "err", err)

			continue
		}

		creds = append(creds, *cred)
	}

	return &corepasskey.User{Handle: []byte(u.ID), Name: u.Email, Creds: creds}, rows, nil
}

// PasskeyList serves GET /auth/passkeys.
func (h *Handler) PasskeyList(c fiber.Ctx) error {
	u, err := h.localSelf(c)
	if err != nil {
		return err
	}

	rows, err := h.Runtime.Store.Passkey.ListForUser(c.Context(), u.ID)
	if err != nil {
		return response.Internal(c, err)
	}

	return response.Success(c, PasskeyListResponse{Passkeys: rows})
}

// PasskeyRegisterBegin serves POST /auth/passkeys/begin, behind the password like the authenticator.
func (h *Handler) PasskeyRegisterBegin(c fiber.Ctx) error {
	u, err := h.localSelf(c)
	if err != nil {
		return err
	}

	if err := h.reauth(c, u); err != nil {
		return err
	}

	if u.Passkeys >= maxPasskeysPerUser {
		return response.Conflict(c, fmt.Sprintf("the account holds %d passkeys, remove one first", u.Passkeys))
	}

	svc, err := h.webauthnService(c)
	if err != nil {
		return response.BadRequest(c, err.Error())
	}

	wu, _, err := h.webauthnUser(c, u)
	if err != nil {
		return response.Internal(c, err)
	}

	opts, sess, err := svc.BeginRegistration(wu)
	if err != nil {
		return response.Internal(c, err)
	}

	if err := h.setCeremony(c, passkeyRegCookie, sess); err != nil {
		return response.Internal(c, err)
	}

	return response.Success(c, opts)
}

// PasskeyRegisterFinish serves POST /auth/passkeys/finish?name=. The body is the attestation
// exactly as the browser made it.
func (h *Handler) PasskeyRegisterFinish(c fiber.Ctx) error {
	u, err := h.localSelf(c)
	if err != nil {
		return err
	}

	// Checked again here, several enrolments may have begun under the limit.
	if u.Passkeys >= maxPasskeysPerUser {
		return response.Conflict(c, fmt.Sprintf("the account holds %d passkeys, remove one first", u.Passkeys))
	}

	svc, err := h.webauthnService(c)
	if err != nil {
		return response.BadRequest(c, err.Error())
	}

	sess, err := h.takeCeremony(c, passkeyRegCookie)
	if err != nil {
		return response.BadRequest(c, "the enrolment expired, start again")
	}

	wu, _, err := h.webauthnUser(c, u)
	if err != nil {
		return response.Internal(c, err)
	}

	cred, err := svc.FinishRegistration(wu, *sess, c.Body())
	if err != nil {
		h.Runtime.Log.Warn("passkey enrolment refused", "user", u.ID, "err", err)

		return response.BadRequest(c, "the passkey could not be verified")
	}

	encoded, err := corepasskey.EncodeCredential(cred)
	if err != nil {
		return response.Internal(c, err)
	}

	row := &passkeymodel.Passkey{
		ID:           ids.New(),
		UserID:       u.ID,
		CredentialID: base64.RawURLEncoding.EncodeToString(cred.ID),
		Name:         passkeyLabel(c.Query("name")),
		Credential:   encoded,
		CreatedAt:    time.Now().UTC(),
	}
	// The passkey and the codes of a first factor are stored together, the limit counted in the same transaction.
	codes, hashes, err := firstFactorCodes(u)
	if err != nil {
		return response.Internal(c, err)
	}

	added, err := h.Runtime.Store.Passkey.Add(c.Context(), row, maxPasskeysPerUser, hashes)
	if err != nil {
		return response.Internal(c, err)
	}

	if !added {
		return response.Conflict(c, fmt.Sprintf("the account holds %d passkeys, remove one first", maxPasskeysPerUser))
	}

	h.Runtime.Log.Info("passkey enrolled", "user", u.ID, "passkey", row.ID)
	h.passkeyChanged(u, row.Name, "added")

	return response.Created(c, PasskeyResponse{Passkey: row, RecoveryCodes: codes})
}

// PasskeyRename serves PATCH /auth/passkeys/:id. A label is not a way in, so no password.
func (h *Handler) PasskeyRename(c fiber.Ctx) error {
	u, err := h.localSelf(c)
	if err != nil {
		return err
	}

	in, ok, resp := validation.Bind[passkeyRenameInput](c)
	if !ok {
		return resp
	}

	done, err := h.Runtime.Store.Passkey.Rename(c.Context(), u.ID, c.Params("id"), passkeyLabel(in.Name))
	if err != nil {
		return response.Internal(c, err)
	}

	if !done {
		return response.NotFound(c, "passkey not found")
	}

	return response.NoContent(c)
}

// PasskeyDelete serves DELETE /auth/passkeys/:id with the password in the body.
func (h *Handler) PasskeyDelete(c fiber.Ctx) error {
	u, err := h.localSelf(c)
	if err != nil {
		return err
	}

	if err := h.reauth(c, u); err != nil {
		return err
	}

	if err := h.lastFactorKept(c, u, false); err != nil {
		return err
	}

	// The event names the passkey as its owner knows it, read before it goes.
	id := c.Params("id")
	held, err := h.Runtime.Store.Passkey.ListForUser(c.Context(), u.ID)
	if err != nil {
		return response.Internal(c, err)
	}

	i := slices.IndexFunc(held, func(p *passkeymodel.Passkey) bool { return p.ID == id })
	if i < 0 {
		return response.NotFound(c, "passkey not found")
	}

	done, err := h.Runtime.Store.User.RemoveFactor(c.Context(), u.ID, id, h.Runtime.Config.Auth.RequireSecondFactor)
	if errors.Is(err, usermodel.ErrLastFactor) {
		return lastFactorRefused(c)
	}

	if err != nil {
		return response.Internal(c, err)
	}

	if !done {
		return response.NotFound(c, "passkey not found")
	}

	h.Runtime.Log.Info("passkey removed", "user", u.ID, "passkey", id)
	h.passkeyChanged(u, held[i].Name, "removed")

	return response.NoContent(c)
}

// PasskeyLoginBegin serves POST /auth/2fa/passkey/begin: the assertion options for the account the pending
// sign-in names, over its own passkeys only.
func (h *Handler) PasskeyLoginBegin(c fiber.Ctx) error {
	u, _, err := h.pendingUser(c)
	if err != nil {
		return refusePending(c, err)
	}

	if u.Passkeys == 0 {
		return response.BadRequest(c, "the account has no passkey")
	}

	svc, err := h.webauthnService(c)
	if err != nil {
		return response.BadRequest(c, err.Error())
	}

	wu, _, err := h.webauthnUser(c, u)
	if err != nil {
		return response.Internal(c, err)
	}

	opts, sess, err := svc.BeginLogin(wu)
	if err != nil {
		return response.Internal(c, err)
	}

	if err := h.setCeremony(c, passkeyLoginCookie, sess); err != nil {
		return response.Internal(c, err)
	}

	return response.Success(c, opts)
}

// PasskeyLoginFinish serves POST /auth/2fa/passkey/finish and opens the session when the assertion is good.
func (h *Handler) PasskeyLoginFinish(c fiber.Ctx) error {
	u, p, err := h.pendingUser(c)
	if err != nil {
		return refusePending(c, err)
	}

	svc, err := h.webauthnService(c)
	if err != nil {
		return response.BadRequest(c, err.Error())
	}

	sess, err := h.takeCeremony(c, passkeyLoginCookie)
	if err != nil {
		return response.BadRequest(c, "the passkey prompt expired, start again")
	}

	if !h.attempt(c.Context(), u.ID) {
		return response.Unauthorized(c, "the passkey could not be verified")
	}

	wu, rows, err := h.webauthnUser(c, u)
	if err != nil {
		return response.Internal(c, err)
	}

	cred, err := svc.FinishLogin(wu, *sess, c.Body())
	if err != nil {
		h.Runtime.Log.Warn("passkey assertion refused", "user", u.ID, "err", err)

		return response.Unauthorized(c, "the passkey could not be verified")
	}

	// A counter that did not advance means the credential may have been copied.
	// Synced passkeys count zero and never trip this.
	if cred.Authenticator.CloneWarning {
		h.Runtime.Log.Warn("passkey clone warning, sign-in refused", "user", u.ID)

		return response.Unauthorized(c, "the passkey could not be verified")
	}

	h.clearFactorFailures(c.Context(), u.ID)
	credID := base64.RawURLEncoding.EncodeToString(cred.ID)
	for _, r := range rows {
		if r.CredentialID != credID {
			continue
		}

		if encoded, err := corepasskey.EncodeCredential(cred); err == nil {
			if err := h.Runtime.Store.Passkey.RecordUse(c.Context(), r.ID, encoded, time.Now().UTC()); err != nil {
				h.Runtime.Log.Warn("passkey use not recorded", "passkey", r.ID, "err", err)
			}
		}
	}

	h.clearPending(c)
	if err := h.spendPending(c.Context(), p); err != nil {
		return refusePending(c, err)
	}

	return h.signIn(c, u, p.Via+"+passkey")
}

// passkeyChanged announces a passkey added or removed: a passkey may sign changes, so its owner and the
// administrators hear of one they did not add.
func (h *Handler) passkeyChanged(u *usermodel.User, name, action string) {
	h.Runtime.Events.Publish(eventbus.Event{Type: EventPasskeyChanged, UserID: u.ID, Payload: map[string]any{
		"email": u.Email, "name": name, "action": action,
	}})
}

// EventPasskeyChanged is a passkey added or removed. Payload: email, name, action.
const EventPasskeyChanged = "passkey.changed"

// passkeyLabel trims the label and cuts it at maxPasskeyName runes.
func passkeyLabel(raw string) string {
	name := []rune(strings.TrimSpace(raw))
	if len(name) > maxPasskeyName {
		name = name[:maxPasskeyName]
	}

	if len(name) == 0 {
		return "Passkey"
	}

	return strings.TrimSpace(string(name))
}
