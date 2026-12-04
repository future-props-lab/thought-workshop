// Package community owns article-scoped publishing and authorization rules.
package community

import "slices"

type Role string

const (
	Read   Role = "read"
	Edit   Role = "edit"
	Manage Role = "manage"
)

type Actor struct{ UserID, OwnerID, PlatformRole string }
type Policy struct {
	OwnerID       string
	ReadOnly      bool
	EditableRoles []string
}

func (role Role) Rank() int {
	switch role {
	case Read:
		return 0
	case Edit:
		return 1
	case Manage:
		return 2
	}
	return -1
}
func (role Role) CanEdit() bool            { return role == Edit || role == Manage }
func (role Role) CanManage() bool          { return role == Manage }
func (actor Actor) Owns(owner string) bool { return owner != "" && actor.OwnerID == owner }
func (actor Actor) CanCertify() bool       { return actor.PlatformRole == "admin" }

// EffectiveRole never grants visibility solely from a platform role. The
// caller authenticates the live actor and verifies the publication/article
// before applying this rule. Explicit members retain their own article role;
// a publication-wide edit flag cannot grant management of its source library.
func EffectiveRole(policy Policy, actor Actor, original, member Role, visibility string) Role {
	if actor.Owns(policy.OwnerID) {
		return Manage
	}
	if original == "" && member == "" && visibility != "public" {
		return ""
	}
	if original != "" && original.Rank() < 0 || member != "" && member.Rank() < 0 {
		return ""
	}
	inherited := original
	if policy.ReadOnly && inherited == Edit {
		inherited = Read
	}
	role := Read
	for _, candidate := range []Role{inherited, member} {
		if candidate.Rank() > role.Rank() {
			role = candidate
		}
	}
	if slices.Contains(policy.EditableRoles, actor.PlatformRole) && role.Rank() < Edit.Rank() {
		role = Edit
	}
	return role
}
