package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// OpenBao KV v2 sync metadata (FN12, OD-58).
// Secret values themselves are NEVER persisted here.

const (
	TargetActions    = "actions"
	TargetDependabot = "dependabot"
	TargetVariable   = "variable"

	BaoAuthToken   = "token"
	BaoAuthAppRole = "approle"
)

var (
	ErrInvalidOpenBaoMapping = errors.New("Invalid OpenBao mapping.")
	ErrDuplicateMapping      = errors.New("That OpenBao mapping and target already exists.")
)

type OpenBaoConfig struct {
	Address        string `json:"address"`
	AuthMode       string `json:"auth_mode"` // "token" or "approle"
	RoleID         string `json:"role_id"`
	AppRoleMount   string `json:"approle_mount"`
	Namespace      string `json:"namespace"`
	CredsSetAt     int64  `json:"creds_set_at"`
	AllowProtected bool   `json:"allow_protected"`
}

type OpenBaoSyncTarget struct {
	ID                int64  `json:"id"`
	MappingID         int64  `json:"mapping_id"`
	AppID             int64  `json:"app_id"`
	AppName           string `json:"app_name"`
	Owner             string `json:"owner"`
	Repo              string `json:"repo"`
	LastSyncedVersion int64  `json:"last_synced_version"`
	GitHubUpdatedAt   string `json:"github_updated_at"`
	PushedAt          int64  `json:"pushed_at"`
	SyncedBy          string `json:"synced_by"`
}

type OpenBaoMapping struct {
	ID         int64               `json:"id"`
	Mount      string              `json:"mount"`
	Path       string              `json:"path"`
	Key        string              `json:"key"`
	TargetType string              `json:"target_type"` // "actions", "dependabot", or "variable"
	TargetName string              `json:"target_name"`
	CreatedAt  int64               `json:"created_at"`
	Targets    []OpenBaoSyncTarget `json:"targets"`
}

func ValidTargetType(t string) bool {
	switch t {
	case TargetActions, TargetDependabot, TargetVariable:
		return true
	default:
		return false
	}
}

func GetOpenBaoConfig(db *sql.DB) (OpenBaoConfig, error) {
	rows, err := db.Query(
		`SELECT key, value FROM settings WHERE key IN (
			'openbao.address', 'openbao.auth_mode', 'openbao.role_id',
			'openbao.approle_mount', 'openbao.namespace', 'openbao.creds_set_at',
			'vault.allow_protected'
		)`)
	if err != nil {
		return OpenBaoConfig{}, fmt.Errorf("read OpenBao config: %w", err)
	}
	defer func() { _ = rows.Close() }()

	cfg := OpenBaoConfig{AuthMode: BaoAuthToken, AppRoleMount: "approle"}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return OpenBaoConfig{}, err
		}
		switch k {
		case "openbao.address":
			cfg.Address = v
		case "openbao.auth_mode":
			if v == BaoAuthAppRole {
				cfg.AuthMode = BaoAuthAppRole
			} else {
				cfg.AuthMode = BaoAuthToken
			}
		case "openbao.role_id":
			cfg.RoleID = v
		case "openbao.approle_mount":
			if strings.TrimSpace(v) != "" {
				cfg.AppRoleMount = v
			}
		case "openbao.namespace":
			cfg.Namespace = v
		case "openbao.creds_set_at":
			cfg.CredsSetAt, _ = strconv.ParseInt(v, 10, 64)
		case "vault.allow_protected":
			cfg.AllowProtected = v == "true" || v == "1"
		}
	}
	return cfg, rows.Err()
}

func SetOpenBaoConfig(db *sql.DB, cfg OpenBaoConfig) error {
	if cfg.AuthMode != BaoAuthAppRole {
		cfg.AuthMode = BaoAuthToken
	}
	if strings.TrimSpace(cfg.AppRoleMount) == "" {
		cfg.AppRoleMount = "approle"
	}
	allowProt := "false"
	if cfg.AllowProtected {
		allowProt = "true"
	}
	entries := map[string]string{
		"openbao.address":       strings.TrimRight(strings.TrimSpace(cfg.Address), "/"),
		"openbao.auth_mode":     cfg.AuthMode,
		"openbao.role_id":       strings.TrimSpace(cfg.RoleID),
		"openbao.approle_mount": strings.Trim(strings.TrimSpace(cfg.AppRoleMount), "/"),
		"openbao.namespace":     strings.TrimSpace(cfg.Namespace),
		"openbao.creds_set_at":  strconv.FormatInt(cfg.CredsSetAt, 10),
		"vault.allow_protected": allowProt,
	}

	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin OpenBao config save: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for k, v := range entries {
		if _, err := tx.Exec(
			`INSERT INTO settings (key, value) VALUES (?, ?)
			 ON CONFLICT(key) DO UPDATE SET value = excluded.value`, k, v); err != nil {
			return fmt.Errorf("save %s: %w", k, err)
		}
	}
	return tx.Commit()
}

func SetVaultAllowProtected(db *sql.DB, allow bool) error {
	val := "false"
	if allow {
		val = "true"
	}
	_, err := db.Exec(
		`INSERT INTO settings (key, value) VALUES ('vault.allow_protected', ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`, val)
	if err != nil {
		return fmt.Errorf("update vault.allow_protected: %w", err)
	}
	return nil
}

func CreateOpenBaoMapping(db *sql.DB, m OpenBaoMapping, appIDs []int64) (OpenBaoMapping, error) {
	m.Mount = strings.Trim(strings.TrimSpace(m.Mount), "/")
	m.Path = strings.Trim(strings.TrimSpace(m.Path), "/")
	m.Key = strings.TrimSpace(m.Key)
	m.TargetType = strings.ToLower(strings.TrimSpace(m.TargetType))
	m.TargetName = strings.TrimSpace(m.TargetName)

	if m.Mount == "" || m.Path == "" || m.Key == "" || !ValidTargetType(m.TargetType) || m.TargetName == "" {
		return OpenBaoMapping{}, ErrInvalidOpenBaoMapping
	}
	if len(appIDs) == 0 {
		return OpenBaoMapping{}, ErrInvalidOpenBaoMapping
	}

	now := time.Now().Unix()
	tx, err := db.Begin()
	if err != nil {
		return OpenBaoMapping{}, fmt.Errorf("begin mapping create: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.Exec(
		`INSERT INTO openbao_mappings (mount, path, key, target_type, target_name, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		m.Mount, m.Path, m.Key, m.TargetType, m.TargetName, now)
	if isUniqueViolation(err) {
		return OpenBaoMapping{}, ErrDuplicateMapping
	}
	if err != nil {
		return OpenBaoMapping{}, fmt.Errorf("store OpenBao mapping: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return OpenBaoMapping{}, err
	}
	seen := map[int64]bool{}
	for _, appID := range appIDs {
		if appID <= 0 || seen[appID] {
			continue
		}
		seen[appID] = true
		var exists int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM apps WHERE id = ?`, appID).Scan(&exists); err != nil {
			return OpenBaoMapping{}, err
		}
		if exists == 0 {
			return OpenBaoMapping{}, ErrNotFound
		}
		if _, err := tx.Exec(
			`INSERT INTO openbao_sync_targets (mapping_id, app_id) VALUES (?, ?)`,
			id, appID); err != nil {
			return OpenBaoMapping{}, fmt.Errorf("store sync target: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return OpenBaoMapping{}, err
	}
	return GetOpenBaoMapping(db, id)
}

func GetOpenBaoMapping(db *sql.DB, id int64) (OpenBaoMapping, error) {
	var m OpenBaoMapping
	err := db.QueryRow(
		`SELECT id, mount, path, key, target_type, target_name, created_at
		 FROM openbao_mappings WHERE id = ?`, id).Scan(
		&m.ID, &m.Mount, &m.Path, &m.Key, &m.TargetType, &m.TargetName, &m.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return OpenBaoMapping{}, ErrNotFound
	}
	if err != nil {
		return OpenBaoMapping{}, fmt.Errorf("read OpenBao mapping: %w", err)
	}
	targets, err := listTargetsForMapping(db, m.ID)
	if err != nil {
		return OpenBaoMapping{}, err
	}
	m.Targets = targets
	return m, nil
}

func ListOpenBaoMappings(db *sql.DB) ([]OpenBaoMapping, error) {
	rows, err := db.Query(
		`SELECT id, mount, path, key, target_type, target_name, created_at
		 FROM openbao_mappings ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list OpenBao mappings: %w", err)
	}
	defer func() { _ = rows.Close() }()

	mappings := []OpenBaoMapping{}
	for rows.Next() {
		var m OpenBaoMapping
		if err := rows.Scan(&m.ID, &m.Mount, &m.Path, &m.Key, &m.TargetType, &m.TargetName, &m.CreatedAt); err != nil {
			return nil, err
		}
		mappings = append(mappings, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range mappings {
		targets, err := listTargetsForMapping(db, mappings[i].ID)
		if err != nil {
			return nil, err
		}
		mappings[i].Targets = targets
	}
	return mappings, nil
}

func listTargetsForMapping(db *sql.DB, mappingID int64) ([]OpenBaoSyncTarget, error) {
	rows, err := db.Query(
		`SELECT t.id, t.mapping_id, t.app_id, a.name, a.owner, a.repo, t.last_synced_version, t.github_updated_at, t.pushed_at, t.synced_by
		 FROM openbao_sync_targets t
		 JOIN apps a ON a.id = t.app_id
		 WHERE t.mapping_id = ?
		 ORDER BY a.position, a.id`, mappingID)
	if err != nil {
		return nil, fmt.Errorf("list sync targets: %w", err)
	}
	defer func() { _ = rows.Close() }()

	targets := []OpenBaoSyncTarget{}
	for rows.Next() {
		var t OpenBaoSyncTarget
		if err := rows.Scan(
			&t.ID, &t.MappingID, &t.AppID, &t.AppName, &t.Owner, &t.Repo,
			&t.LastSyncedVersion, &t.GitHubUpdatedAt, &t.PushedAt, &t.SyncedBy,
		); err != nil {
			return nil, err
		}
		targets = append(targets, t)
	}
	return targets, rows.Err()
}

func RecordTargetSync(db *sql.DB, targetID, version int64, githubUpdatedAt string, pushedAt int64, by string) error {
	res, err := db.Exec(
		`UPDATE openbao_sync_targets
		 SET last_synced_version = ?, github_updated_at = ?, pushed_at = ?, synced_by = ?
		 WHERE id = ?`,
		version, githubUpdatedAt, pushedAt, by, targetID)
	if err != nil {
		return fmt.Errorf("record sync target state: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func DeleteOpenBaoMapping(db *sql.DB, id int64) error {
	res, err := db.Exec(`DELETE FROM openbao_mappings WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete OpenBao mapping: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
