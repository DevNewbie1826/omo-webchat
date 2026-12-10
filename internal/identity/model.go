// Package identity stores users, teams, grants, and per-user project state.
package identity

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

var (
	ErrCorrupt          = errors.New("identity: state file corrupt")
	ErrPersistence      = errors.New("identity: persistence failed")
	ErrInvalid          = errors.New("identity: invalid value")
	ErrIdentityConflict = errors.New("identity: issuer and subject already assigned")
	ErrAccountConflict  = errors.New("identity: account name or ID conflict")
	ErrAccountDisabled  = errors.New("identity: account user is disabled")
	ErrAccountDeleted   = errors.New("identity: account is deleted")
	ErrAccountRange     = errors.New("identity: account ID range exhausted")
)

type Role uint8

const (
	RoleNone Role = iota
	RoleFollower
	RoleEditor
	RoleOwner
)

// String is the role's wire name; RoleNone has none.
func (r Role) String() string {
	switch r {
	case RoleOwner:
		return "owner"
	case RoleEditor:
		return "editor"
	case RoleFollower:
		return "follower"
	case RoleNone:
	}
	return ""
}

type TeamRole string

const (
	TeamMember  TeamRole = "member"
	TeamManager TeamRole = "manager"
)

type User struct {
	ID            string    `json:"id"`
	DisplayName   string    `json:"displayName"`
	Email         string    `json:"email"`
	EmailVerified bool      `json:"emailVerified"`
	Admin         bool      `json:"admin"`
	Disabled      bool      `json:"disabled"`
	CreatedAt     time.Time `json:"createdAt"`
	LastLoginAt   time.Time `json:"lastLoginAt"`
}

type Identity struct {
	Issuer  string `json:"issuer"`
	Subject string `json:"subject"`
	UserID  string `json:"userId"`
}

type Team struct {
	ID      string              `json:"id"`
	Name    string              `json:"name"`
	OwnerID string              `json:"ownerId"`
	Members map[string]TeamRole `json:"members"`
}

type Grant struct {
	ProjectID string `json:"projectId"`
	Principal string `json:"principal"`
	Role      Role   `json:"role"`
}

type ProjectSettings struct {
	ProjectID             string                   `json:"projectId"`
	FollowersCanReadFiles bool                     `json:"followersCanReadFiles"`
	Provisioning          ProjectProvisioningState `json:"provisioning,omitempty"`
	ProvisioningError     string                   `json:"provisioningError,omitempty"`
	// PendingClone survives restarts until the clone lands, so Retry and Startup resume it.
	PendingClone ProjectClone `json:"pendingClone,omitzero"`
}

// ProjectClone is a repository to clone into a new project folder as UserID.
type ProjectClone struct {
	URL    string `json:"url"`
	UserID string `json:"userId"`
}

type ProjectProvisioningState string

const (
	ProjectProvisioning       ProjectProvisioningState = "provisioning"
	ProjectProvisioningReady  ProjectProvisioningState = "ready"
	ProjectProvisioningFailed ProjectProvisioningState = "failed"
)

// InviteStatus records whether an invitation can still be claimed.
type InviteStatus string

const (
	InvitePending  InviteStatus = "pending"
	InviteAccepted InviteStatus = "accepted"
	InviteDeclined InviteStatus = "declined"
	InviteRevoked  InviteStatus = "revoked"
)

// InviteTargetKind identifies the resource an invitation grants access to.
type InviteTargetKind string

const (
	InviteKindProject InviteTargetKind = "project"
	InviteKindTeam    InviteTargetKind = "team"
)

// Invite persists an email invitation or a one-time link invitation.
type Invite struct {
	ID         string           `json:"id,omitempty"`
	TargetKind InviteTargetKind `json:"targetKind,omitempty"`
	TargetID   string           `json:"targetId,omitempty"`
	Role       Role             `json:"role,omitempty"`
	Email      string           `json:"email,omitempty"`
	TokenHash  [32]byte         `json:"tokenHash,omitempty"`
	InvitedBy  string           `json:"invitedBy,omitempty"`
	CreatedAt  time.Time        `json:"createdAt,omitempty"`
	ExpiresAt  time.Time        `json:"expiresAt,omitempty"`
	Status     InviteStatus     `json:"status,omitempty"`
}

type Account struct {
	UserID      string `json:"userId"`
	Username    string `json:"username"`
	UID         int    `json:"uid"`
	GID         int    `json:"gid"`
	Home        string `json:"home"`
	Locked      bool   `json:"locked"`
	Provisioned bool   `json:"provisioned"`
	Deleted     bool   `json:"deleted"`
}

type AccountAllocation struct {
	UserID   string
	Username string
	Home     string
}

type AccountGroupKind string

const (
	ProjectAccountGroup AccountGroupKind = "project"
	TeamAccountGroup    AccountGroupKind = "team"
)

type AccountGroupAllocation struct {
	Kind       AccountGroupKind
	ResourceID string
	Name       string
}

type AccountGroup struct {
	Kind       AccountGroupKind `json:"kind"`
	ResourceID string           `json:"resourceId"`
	Name       string           `json:"name"`
	GID        int              `json:"gid"`
	Deleted    bool             `json:"deleted,omitempty"`
}

type UIDRange struct {
	min int
	max int
}

func NewUIDRange(min, max int) (UIDRange, error) {
	if min < 1000 || min > max || max > 65535 {
		return UIDRange{}, fmt.Errorf("%w: UID/GID range must be between 1000 and 65535", ErrInvalid)
	}
	return UIDRange{min: min, max: max}, nil
}

func (r UIDRange) Contains(id int) bool { return id >= r.min && id <= r.max }
func (r UIDRange) Min() int             { return r.min }
func (r UIDRange) Max() int             { return r.max }

type Change struct {
	ProjectIDs []string `json:"projectIds,omitempty"`
	UserIDs    []string `json:"userIds,omitempty"`
	Kind       string   `json:"kind"`
}

type diskState struct {
	Version    int                        `json:"version"`
	Users      map[string]User            `json:"users"`
	Identities map[string]Identity        `json:"identities"`
	Teams      map[string]Team            `json:"teams"`
	Grants     map[string]Grant           `json:"grants"`
	Invites    map[string]Invite          `json:"invites"`
	Projects   map[string]ProjectSettings `json:"projects"`
	Layouts    map[string]json.RawMessage `json:"layouts"`
	Accounts   map[string]Account         `json:"accounts"`
	Groups     map[string]AccountGroup    `json:"accountGroups"`
	NextID     int                        `json:"nextAccountID,omitempty"`
}

func emptyState() diskState {
	return diskState{
		Version:    1,
		Users:      map[string]User{},
		Identities: map[string]Identity{},
		Teams:      map[string]Team{},
		Grants:     map[string]Grant{},
		Invites:    map[string]Invite{},
		Projects:   map[string]ProjectSettings{},
		Layouts:    map[string]json.RawMessage{},
		Accounts:   map[string]Account{},
		Groups:     map[string]AccountGroup{},
	}
}
