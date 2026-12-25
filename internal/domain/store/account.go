package store

import (
	"context"
	"time"

	passkeymodel "github.com/yousysadmin/pkgyard/internal/models/passkey"
	projectmodel "github.com/yousysadmin/pkgyard/internal/models/project"
	samodel "github.com/yousysadmin/pkgyard/internal/models/serviceaccount"
	sessmodel "github.com/yousysadmin/pkgyard/internal/models/session"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
)

// ServiceAccountStore persists service accounts and their tokens. An account is a users row with a membership of
// its project, Create and Update write them together. Authenticate finds the live token of a hash.
type ServiceAccountStore interface {
	List(ctx context.Context, projectID string) ([]*samodel.ServiceAccount, error)
	Find(ctx context.Context, projectID, ref string) (*samodel.ServiceAccount, error)
	Create(ctx context.Context, sa *samodel.ServiceAccount, u *usermodel.User) error
	Update(ctx context.Context, sa *samodel.ServiceAccount) error
	Delete(ctx context.Context, id string) error
	PutToken(ctx context.Context, t *samodel.Token) error
	DeleteToken(ctx context.Context, accountID, id string) (bool, error)
	Authenticate(ctx context.Context, hash string, now time.Time) (*samodel.Credential, error)
	TouchToken(ctx context.Context, id string, at time.Time) error
}

// UserChange is what an administrator changes of an account, nil for what stays as it is.
type UserChange struct {
	Email, Role *string
	Disabled    *bool
}

// UserStore persists accounts. Get returns (nil, nil) for a missing row so a login can answer one uniform refusal.
type UserStore interface {
	Get(ctx context.Context, email string) (*usermodel.User, error)
	GetByID(ctx context.Context, id string) (*usermodel.User, error)
	Put(ctx context.Context, u *usermodel.User) error
	List(ctx context.Context) ([]*usermodel.User, error)
	Delete(ctx context.Context, id string) error
	Count(ctx context.Context) (int, error)

	TouchLastLogin(ctx context.Context, id string, at time.Time) error
	SetPassword(ctx context.Context, id, hash string) error
	SetRole(ctx context.Context, id, role string) error

	// Update writes what ch changes and nothing else. An email in use is a unique violation, and taking away the last
	// administrator who can sign in is refused.
	Update(ctx context.Context, id string, ch UserChange) error
	SetTOTP(ctx context.Context, id, secret string, enabled bool) error
	EnableTOTP(ctx context.Context, id, secret string, recovery []string) error
	ClaimTOTPStep(ctx context.Context, id string, step int64) (bool, error)
	TakeFactorAttempt(ctx context.Context, id string, maxFailures int, lockout time.Duration) (bool, error)
	ClearFactorFailures(ctx context.Context, id string) error
	ReplaceRecoveryCodes(ctx context.Context, id string, hashes []string) error
	ClaimRecoveryCode(ctx context.Context, id, hash string) (bool, error)
	RemainingRecoveryCodes(ctx context.Context, id string) (int, error)
	ResetSecondFactor(ctx context.Context, id string) error
	RemoveFactor(ctx context.Context, userID, passkeyID string, keepOne bool) (bool, error)
	GetByIdentity(ctx context.Context, issuer, subject string) (*usermodel.User, error)
	HasIdentity(ctx context.Context, issuer, userID string) (bool, error)
	LinkIdentity(ctx context.Context, issuer, subject, userID, email string) error
}

// RoleChange is what an update changes of a role, nil for what stays as it is.
type RoleChange struct {
	Name, Description *string
	Permissions       *[]string
}

// ProjectStore holds projects, the roles each writes and who belongs to them.
// Access is a user's permissions in every project at once.
type ProjectStore interface {
	Get(ctx context.Context, id string) (*projectmodel.Project, error)
	GetByName(ctx context.Context, name string) (*projectmodel.Project, error)
	List(ctx context.Context, userID string) ([]*projectmodel.Project, error)
	Put(ctx context.Context, p *projectmodel.Project) error

	// Update writes the name and the description, nil for one that stays.
	Update(ctx context.Context, id string, name, description *string) error
	Create(ctx context.Context, p *projectmodel.Project, roles ...*projectmodel.Role) error
	Delete(ctx context.Context, id string) error
	Roles(ctx context.Context, projectID string) ([]*projectmodel.Role, error)
	Role(ctx context.Context, projectID, id string) (*projectmodel.Role, error)
	PutRole(ctx context.Context, r *projectmodel.Role) error

	// UpdateRole writes what ch changes of the role read as r, false when its permissions are others by now or it is
	// gone.
	UpdateRole(ctx context.Context, r *projectmodel.Role, ch RoleChange) (bool, error)
	DeleteRole(ctx context.Context, projectID, id string) (bool, error)
	Members(ctx context.Context, projectID string) ([]*projectmodel.Member, error)
	Member(ctx context.Context, projectID, userID string) (*projectmodel.Member, error)
	PutMember(ctx context.Context, m *projectmodel.Member) error
	DeleteMember(ctx context.Context, projectID, userID string) (bool, error)
	Access(ctx context.Context, userID string) ([]projectmodel.Access, error)
}

// PasskeyStore holds the passkeys accounts sign in with as a second factor, and the spent WebAuthn challenges.
type PasskeyStore interface {
	ListForUser(ctx context.Context, userID string) ([]*passkeymodel.Passkey, error)
	Add(ctx context.Context, p *passkeymodel.Passkey, limit int, recovery []string) (bool, error)
	RecordUse(ctx context.Context, id, credential string, at time.Time) error
	Rename(ctx context.Context, userID, id, name string) (bool, error)
	ChallengeSpent(ctx context.Context, challenge string) (bool, error)
	SpendChallenge(ctx context.Context, challenge string, expires time.Time) (bool, error)
}

// SessionStore persists sign-ins. Live reports whether a session is still usable at now,
// which the auth middleware asks per request.
type SessionStore interface {
	Put(ctx context.Context, s *sessmodel.Session) error
	Live(ctx context.Context, id, userID string, now time.Time) (bool, error)
	Touch(ctx context.Context, id string, now time.Time, agent, ip string) error
	Revoke(ctx context.Context, userID, id string) (bool, error)
	RevokeAll(ctx context.Context, userID string) (int, error)
	ListForUser(ctx context.Context, userID string, now time.Time) ([]*sessmodel.Session, error)
	DeleteExpired(ctx context.Context, before time.Time) (int, error)
}
