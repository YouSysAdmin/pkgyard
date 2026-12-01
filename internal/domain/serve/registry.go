package serve

import (
	"cmp"
	"encoding/base64"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/domain"
	"github.com/yousysadmin/pkgyard/internal/domain/oci"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
)

// Registry answers the OCI registry API under /v2/: the version check a client signs in with, and every request
// under an image's name, <project>/<repository>/<path>, of an OCI repository.
func (h *Handler) Registry(c fiber.Ctx) error {
	c.Set("Docker-Distribution-API-Version", "registry/2.0")
	if h.OCI == nil {
		return oci.Fail(c, fiber.StatusNotFound, "UNSUPPORTED", "the registry is not served")
	}

	base := cmp.Or(strings.TrimSuffix(h.Runtime.Config.Server.PublicURL, "/"), c.BaseURL())

	oci.SetRealm(c, base+"/v2/token")

	// The anonymous bearer the realm hands out is no credential.
	if c.Get(fiber.HeaderAuthorization) == "Bearer "+oci.Anonymous {
		c.Request().Header.Del(fiber.HeaderAuthorization)
	}

	if h.overLimit(c) {
		return oci.Fail(c, fiber.StatusTooManyRequests, "TOOMANYREQUESTS",
			"too many refused tokens from this address, try again in a minute")
	}

	raw := c.Params("*")
	switch raw {
	case "":
		return h.ping(c)
	case "token":
		return h.token(c)
	}

	p, ok := oci.ParsePath(raw)
	if !ok {
		return oci.Fail(c, fiber.StatusNotFound, "NAME_INVALID",
			"an image is named <project>/<repository>/<path>, lowercase")
	}

	r, err := h.ociRepo(c, p.Project, p.Repo)
	if err != nil {
		return response.Internal(c, err)
	}

	// An unknown repository answers a caller without credentials as a private one does, a name is not confirmed.
	if r == nil {
		rc, refusal, err := h.Caller(c)
		if err != nil {
			return response.Internal(c, err)
		}

		if refusal != "" || rc == nil {
			h.refused(c, refusal)

			return oci.Unauthorized(c)
		}

		return oci.Fail(c, fiber.StatusNotFound, "NAME_UNKNOWN", "no OCI repository "+p.Project+"/"+p.Repo)
	}

	// A private repository is read only by those it is for, whatever the method: the answer to anybody else is the
	// one an unknown name gets, so it does not tell the repository is there.
	if r.Visibility != repomodel.Public {
		rc, allowed, err := h.access(c, r, domain.NeedRead)
		if err != nil {
			return response.Internal(c, err)
		}

		if rc == nil {
			return oci.Unauthorized(c)
		}

		if !allowed {
			return oci.Fail(c, fiber.StatusNotFound, "NAME_UNKNOWN", "no OCI repository "+p.Project+"/"+p.Repo)
		}
	}

	up, err := h.Runtime.Store.Mirror.Upstream(c.Context(), r.ID, oci.Format)
	if err != nil {
		return response.Internal(c, err)
	}

	return h.OCI.Handle(c, oci.Request{Repo: r, Path: p, Upstream: up,
		Access: func(need domain.Need) (*domain.RequestContext, bool, error) { return h.access(c, r, need) },
		Mount:  func(from string) (string, error) { return h.mountable(c, from) }})
}

// ping is GET /v2/: 200 to a caller with a credential that is accepted, the challenge to one without.
func (h *Handler) ping(c fiber.Ctx) error {
	rc, refusal, err := h.Caller(c)
	if err != nil {
		return response.Internal(c, err)
	}

	if refusal != "" || rc == nil {
		h.refused(c, refusal)

		return oci.Unauthorized(c)
	}

	return c.JSON(struct{}{})
}

// TokenResponse is the realm's answer, the bearer under both names clients read.
type TokenResponse struct {
	Token       string `json:"token"`
	AccessToken string `json:"access_token"`
	ExpiresIn   int    `json:"expires_in"`
}

// token is the realm of the token flow: the access token a client signs in with is answered back as its bearer, a
// client without credentials gets the anonymous one, a refused credential a 401.
func (h *Handler) token(c fiber.Ctx) error {
	rc, refusal, err := h.Caller(c)
	if err != nil {
		return response.Internal(c, err)
	}

	bearer := oci.Anonymous
	switch {
	case refusal == domain.NoCredential:
	case refusal != "" || rc == nil:
		if h.Failures != nil {
			h.Failures.Add(c.IP())
		}

		return oci.Fail(c, fiber.StatusUnauthorized, "UNAUTHORIZED", "the credential is refused")
	default:
		_, password, ok := basicAuth(c.Get(fiber.HeaderAuthorization))
		if !ok {
			password = strings.TrimPrefix(c.Get(fiber.HeaderAuthorization), "Bearer ")
		}

		bearer = password
	}

	return c.JSON(TokenResponse{Token: bearer, AccessToken: bearer, ExpiresIn: 3600})
}

// basicAuth reads a basic Authorization header.
func basicAuth(header string) (user, password string, ok bool) {
	enc, found := strings.CutPrefix(header, "Basic ")
	if !found {
		return "", "", false
	}

	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return "", "", false
	}

	return strings.Cut(string(raw), ":")
}

// ociRepo reads an OCI repository by its project and name, nil for none or one of another type.
func (h *Handler) ociRepo(c fiber.Ctx, project, name string) (*repomodel.Repo, error) {
	r, err := h.Runtime.Store.Repo.ByPath(c.Context(), project, name)
	if err != nil || r == nil || r.Type != repomodel.OCI {
		return nil, err
	}

	return r, nil
}

// mountable is the repository a blob may be mounted from, named as an image is, when the caller reads it.
func (h *Handler) mountable(c fiber.Ctx, from string) (string, error) {
	parts := strings.SplitN(from, "/", 3)
	if len(parts) < 2 {
		return "", nil
	}

	r, err := h.ociRepo(c, parts[0], parts[1])
	if err != nil || r == nil {
		return "", err
	}

	if r.Visibility != repomodel.Public {
		_, ok, err := h.access(c, r, domain.NeedRead)
		if err != nil || !ok {
			return "", err
		}
	}

	return r.ID, nil
}
