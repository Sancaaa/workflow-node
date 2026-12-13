// Copied from infra-node internal/web/permissions.go on 2026-12-03, trimmed for factory-node.

package web

import "workflow-node/internal/store"

// Action is something a person can try to do. Every route names the action it
// needs, and can() is the ONE place that says who may do it: the rules of the
// roadmap's "Roles" table can be audited by reading this file. The browser
// only hides buttons; it decides nothing.
//
// Only the actions that exist today are here. Each milestone adds its own: FN3
// brought pressing buttons.
type Action string

const (
	// Any logged-in person, whatever their role: their own profile and password.
	ActionSelf Action = "self"
	// Look at things: History, apps and their runs; releases later.
	ActionView Action = "view"
	// Users page: create, change a role, reset a password or an authenticator,
	// disable.
	ActionManageUsers Action = "users.manage"
	// Settings → GitHub accounts and tokens, and adding, renaming or removing
	// apps. Reading apps and runs is ActionView.
	ActionManageGitHub Action = "github.manage"
	// Editing an app or managing its buttons: allowed for global admins and
	// per-app maintainers (checked by canApp).
	ActionManageApp Action = "app.manage"
	// Press a button. This is only the lowest bar (an operator); which buttons a
	// person may press also depends on the button's own role: canPress, below.
	ActionPress Action = "button.press"
	// Settings → Other dashboards: the addresses the sidebar links to (OD-34).
	ActionSettings Action = "settings.manage"
)

// roleRank orders the roles: a higher role can do everything a lower one can.
var roleRank = map[string]int{
	store.RoleViewer:   1,
	store.RoleOperator: 2,
	store.RoleAdmin:    3,
}

var appRoleRank = map[string]int{
	store.AppRoleViewer:     1,
	store.AppRoleOperator:   2,
	store.AppRoleMaintainer: 3,
}

// minRole is the lowest role that may do each action.
var minRole = map[Action]string{
	ActionSelf:         store.RoleViewer,
	ActionView:         store.RoleViewer,
	ActionManageUsers:  store.RoleAdmin,
	ActionManageGitHub: store.RoleAdmin,
	ActionManageApp:    store.RoleAdmin,
	ActionPress:        store.RoleOperator,
	ActionSettings:     store.RoleAdmin,
}

// can reports whether a user may do an action. Anything not listed is refused,
// and so is a disabled user or a role nobody has heard of: a missing key in a
// Go map gives 0, which never reaches the lowest rank.
func can(u store.User, a Action) bool {
	need, ok := minRole[a]
	if !ok || u.Disabled {
		return false
	}
	have := roleRank[u.Role]
	return have > 0 && have >= roleRank[need]
}

// canPress reports whether a user may press this button globally (ignoring
// per-app scopes).
func canPress(u store.User, b store.Button) bool {
	if b.Role != store.ButtonOperator && b.Role != store.ButtonAdmin {
		return false
	}
	need := roleRank[b.Role]
	return can(u, ActionPress) && need > 0 && roleRank[u.Role] >= need
}

// appRoleOf returns the user's effective role rank for (appID, envScope) when
// scoped, or falls back to their global baseline role when unscoped.
func (s *Server) appRoleRankFor(u store.User, appID int64, envScope string, viewOnly bool) (rank int, ok bool) {
	if u.Disabled {
		return 0, false
	}
	if u.Role == store.RoleAdmin {
		return roleRank[store.RoleAdmin], true
	}
	scoped, err := store.IsUserScoped(s.db, u.ID)
	if err != nil {
		return 0, false
	}
	if !scoped {
		return roleRank[u.Role], roleRank[u.Role] > 0
	}
	roles, err := store.RolesForUser(s.db, u.ID)
	if err != nil {
		return 0, false
	}
	best := 0
	for _, r := range roles {
		if r.AppID != appID {
			continue
		}
		if !viewOnly && envScope != "" && r.EnvScope != store.ScopeAll && r.EnvScope != envScope {
			continue
		}
		if rk := appRoleRank[r.Role]; rk > best {
			best = rk
		}
	}
	return best, best > 0
}

func (s *Server) hasAnyMaintainerRole(u store.User) bool {
	if u.Disabled {
		return false
	}
	if u.Role == store.RoleAdmin {
		return true
	}
	roles, err := store.RolesForUser(s.db, u.ID)
	if err != nil {
		return false
	}
	for _, r := range roles {
		if r.Role == store.AppRoleMaintainer {
			return true
		}
	}
	return false
}

// canApp enforces OD-57 scoped RBAC: global admins keep full access; scoped
// non-admin users are checked strictly against user_app_roles matching
// (appID, envScope); unscoped non-admin users fall back to global can().
func (s *Server) canApp(u store.User, appID int64, envScope string, a Action) bool {
	needRole, ok := minRole[a]
	if !ok || u.Disabled {
		return false
	}
	if u.Role == store.RoleAdmin {
		return true
	}
	viewOnly := a == ActionView
	have, granted := s.appRoleRankFor(u, appID, envScope, viewOnly)
	if !granted {
		return false
	}
	return have >= roleRank[needRole]
}

// canPressApp checks both scoped RBAC (user_app_roles for appID and button's
// effective env_scope) and the button's own minimum role (operator or admin).
func (s *Server) canPressApp(u store.User, appID int64, b store.Button) bool {
	if b.Role != store.ButtonOperator && b.Role != store.ButtonAdmin {
		return false
	}
	envScope := b.EffectiveEnvScope()
	if !s.canApp(u, appID, envScope, ActionPress) {
		return false
	}
	need := roleRank[b.Role]
	if need <= 0 {
		return false
	}
	have, ok := s.appRoleRankFor(u, appID, envScope, false)
	return ok && have >= need
}
