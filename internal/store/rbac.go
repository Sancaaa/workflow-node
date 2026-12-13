package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Scoped RBAC & Global Deployment Freeze (FN11, OD-57).

const (
	ScopeAll        = "all"
	ScopeStaging    = EnvStaging
	ScopeProduction = EnvProduction

	AppRoleViewer     = RoleViewer
	AppRoleOperator   = RoleOperator
	AppRoleMaintainer = "maintainer"
)

var ErrInvalidScopeOrRole = errors.New("Invalid environment scope or role.")

// UserAppRole grants a non-admin user a role on a single app (and optionally
// narrowed to staging or production).
type UserAppRole struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	Username  string `json:"username,omitempty"`
	AppID     int64  `json:"app_id"`
	AppName   string `json:"app_name,omitempty"`
	EnvScope  string `json:"env_scope"`
	Role      string `json:"role"`
	CreatedAt int64  `json:"created_at"`
}

// FreezeState is the Global Deployment Freeze ("Big Red Switch") stored in
// settings under freeze.*.
type FreezeState struct {
	Enabled bool   `json:"enabled"`
	Reason  string `json:"reason"`
	SetBy   string `json:"set_by"`
	SetAt   int64  `json:"set_at"`
}

func ValidEnvScope(scope string) bool {
	switch scope {
	case ScopeAll, ScopeStaging, ScopeProduction:
		return true
	default:
		return false
	}
}

func ValidAppRole(role string) bool {
	switch role {
	case AppRoleViewer, AppRoleOperator, AppRoleMaintainer:
		return true
	default:
		return false
	}
}

func scopedSettingKey(userID int64) string {
	return "rbac.scoped." + strconv.FormatInt(userID, 10)
}

// IsUserScoped reports whether a non-admin user uses explicit per-app grants
// instead of their global baseline role fallback.
func IsUserScoped(db *sql.DB, userID int64) (bool, error) {
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM user_app_roles WHERE user_id = ?`, userID).Scan(&count); err != nil {
		return false, fmt.Errorf("check user app roles: %w", err)
	}
	if count > 0 {
		return true, nil
	}
	var flag string
	err := db.QueryRow(`SELECT value FROM settings WHERE key = ?`, scopedSettingKey(userID)).Scan(&flag)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check user scoped flag: %w", err)
	}
	return flag == "1", nil
}

// RolesForUser returns all explicit app role grants for userID.
func RolesForUser(db *sql.DB, userID int64) ([]UserAppRole, error) {
	rows, err := db.Query(
		`SELECT r.id, r.user_id, COALESCE(u.username, ''), r.app_id, COALESCE(a.name, ''), r.env_scope, r.role, r.created_at
		 FROM user_app_roles r
		 LEFT JOIN users u ON u.id = r.user_id
		 LEFT JOIN apps a ON a.id = r.app_id
		 WHERE r.user_id = ?
		 ORDER BY r.app_id, r.env_scope`, userID)
	if err != nil {
		return nil, fmt.Errorf("read user app roles: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := []UserAppRole{}
	for rows.Next() {
		var item UserAppRole
		if err := rows.Scan(&item.ID, &item.UserID, &item.Username, &item.AppID, &item.AppName, &item.EnvScope, &item.Role, &item.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan user app role: %w", err)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ListUserAppRoles returns every scoped grant across users and apps.
func ListUserAppRoles(db *sql.DB) ([]UserAppRole, error) {
	rows, err := db.Query(
		`SELECT r.id, r.user_id, COALESCE(u.username, ''), r.app_id, COALESCE(a.name, ''), r.env_scope, r.role, r.created_at
		 FROM user_app_roles r
		 LEFT JOIN users u ON u.id = r.user_id
		 LEFT JOIN apps a ON a.id = r.app_id
		 ORDER BY u.username, a.position, r.app_id, r.env_scope`)
	if err != nil {
		return nil, fmt.Errorf("list user app roles: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := []UserAppRole{}
	for rows.Next() {
		var item UserAppRole
		if err := rows.Scan(&item.ID, &item.UserID, &item.Username, &item.AppID, &item.AppName, &item.EnvScope, &item.Role, &item.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan user app role: %w", err)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ListScopedUserIDs returns the user IDs currently locked into explicit scoped mode.
func ListScopedUserIDs(db *sql.DB) ([]int64, error) {
	rows, err := db.Query(
		`SELECT DISTINCT user_id FROM user_app_roles
		 UNION
		 SELECT CAST(SUBSTR(key, 13) AS INTEGER) FROM settings WHERE key LIKE 'rbac.scoped.%' AND value = '1'`)
	if err != nil {
		return nil, fmt.Errorf("list scoped users: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if id > 0 {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}

// SetUserAppRole creates or updates a scoped grant for userID on appID and
// places userID into explicit scoped RBAC mode.
func SetUserAppRole(db *sql.DB, userID, appID int64, envScope, role string) (UserAppRole, error) {
	envScope = strings.ToLower(strings.TrimSpace(envScope))
	role = strings.ToLower(strings.TrimSpace(role))
	if !ValidEnvScope(envScope) || !ValidAppRole(role) {
		return UserAppRole{}, ErrInvalidScopeOrRole
	}
	if _, err := GetUser(db, userID); err != nil {
		return UserAppRole{}, err
	}
	if _, err := GetApp(db, appID); err != nil {
		return UserAppRole{}, err
	}

	now := time.Now().Unix()
	tx, err := db.Begin()
	if err != nil {
		return UserAppRole{}, fmt.Errorf("begin role grant: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.Exec(
		`INSERT INTO user_app_roles (user_id, app_id, env_scope, role, created_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(user_id, app_id, env_scope) DO UPDATE SET role = excluded.role`,
		userID, appID, envScope, role, now)
	if err != nil {
		return UserAppRole{}, fmt.Errorf("save user app role: %w", err)
	}
	_, err = tx.Exec(
		`INSERT INTO settings (key, value) VALUES (?, '1')
		 ON CONFLICT(key) DO UPDATE SET value = '1'`,
		scopedSettingKey(userID))
	if err != nil {
		return UserAppRole{}, fmt.Errorf("mark user scoped: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return UserAppRole{}, fmt.Errorf("commit role grant: %w", err)
	}

	var out UserAppRole
	err = db.QueryRow(
		`SELECT r.id, r.user_id, COALESCE(u.username, ''), r.app_id, COALESCE(a.name, ''), r.env_scope, r.role, r.created_at
		 FROM user_app_roles r
		 LEFT JOIN users u ON u.id = r.user_id
		 LEFT JOIN apps a ON a.id = r.app_id
		 WHERE r.user_id = ? AND r.app_id = ? AND r.env_scope = ?`,
		userID, appID, envScope).Scan(
		&out.ID, &out.UserID, &out.Username, &out.AppID, &out.AppName, &out.EnvScope, &out.Role, &out.CreatedAt)
	if err != nil {
		return UserAppRole{}, fmt.Errorf("reload saved role grant: %w", err)
	}
	return out, nil
}

// DeleteUserAppRole removes one grant while preserving the user's strict scoped
// flag so revoking their last grant denies access rather than restoring global access.
func DeleteUserAppRole(db *sql.DB, id int64) error {
	var userID int64
	err := db.QueryRow(`SELECT user_id FROM user_app_roles WHERE id = ?`, id).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("find user app role: %w", err)
	}

	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin delete role: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`DELETE FROM user_app_roles WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete user app role: %w", err)
	}
	if _, err := tx.Exec(
		`INSERT INTO settings (key, value) VALUES (?, '1')
		 ON CONFLICT(key) DO UPDATE SET value = '1'`,
		scopedSettingKey(userID)); err != nil {
		return fmt.Errorf("preserve user scoped flag: %w", err)
	}
	return tx.Commit()
}

// ClearUserScope removes all app role grants and returns the user to their
// global role fallback.
func ClearUserScope(db *sql.DB, userID int64) error {
	if _, err := GetUser(db, userID); err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin clear user scope: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`DELETE FROM user_app_roles WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("clear user app roles: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM settings WHERE key = ?`, scopedSettingKey(userID)); err != nil {
		return fmt.Errorf("clear user scoped flag: %w", err)
	}
	return tx.Commit()
}

// GetFreeze reads the Global Deployment Freeze state from settings.
func GetFreeze(db *sql.DB) (FreezeState, error) {
	rows, err := db.Query(`SELECT key, value FROM settings WHERE key IN ('freeze.enabled', 'freeze.reason', 'freeze.set_by', 'freeze.set_at')`)
	if err != nil {
		return FreezeState{}, fmt.Errorf("read freeze settings: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var st FreezeState
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return FreezeState{}, err
		}
		switch k {
		case "freeze.enabled":
			st.Enabled = v == "true" || v == "1"
		case "freeze.reason":
			st.Reason = v
		case "freeze.set_by":
			st.SetBy = v
		case "freeze.set_at":
			st.SetAt, _ = strconv.ParseInt(v, 10, 64)
		}
	}
	return st, rows.Err()
}

// SetFreeze updates the Global Deployment Freeze settings atomically.
func SetFreeze(db *sql.DB, enabled bool, reason, by string, at int64) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin freeze update: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	val := "false"
	if enabled {
		val = "true"
	} else {
		reason = ""
	}
	entries := map[string]string{
		"freeze.enabled": val,
		"freeze.reason":  reason,
		"freeze.set_by":  by,
		"freeze.set_at":  strconv.FormatInt(at, 10),
	}
	for k, v := range entries {
		if _, err := tx.Exec(
			`INSERT INTO settings (key, value) VALUES (?, ?)
			 ON CONFLICT(key) DO UPDATE SET value = excluded.value`, k, v); err != nil {
			return fmt.Errorf("save %s: %w", k, err)
		}
	}
	return tx.Commit()
}
