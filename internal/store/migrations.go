// Copied from infra-node internal/store/migrations.go (the runner, and the users, sessions and history tables) on 2026-12-03, trimmed for factory-node.

package store

import (
	"database/sql"
	"fmt"
)

// migrations are the whole schema, in order. Each one runs once; a new database
// gets all of them, an old one catches up. The database file remembers how many
// have run in SQLite's user_version, so none runs twice. (The same idea as
// headnode's server/migrations.go.)
//
// Never edit or reorder an entry that has shipped: add a new one at the end.
//
// A table is created by the milestone that first uses it, not before: its
// columns are decided when the feature is built, and a migration that has
// shipped cannot be corrected, only followed by another one. FN1 brings users,
// sessions and history; accounts and apps come in FN2, and so on.
var migrations = []string{
	// 1 (FN1): the people who may log in. A user is disabled, never deleted, so
	// every History row still points at a real name. Passwords are bcrypt hashes.
	// The CHECK is a second line of defence behind the role list in Go.
	//
	// The TOTP columns are part of the table from the start (OD-22): totp_secret
	// is an unpadded Base32 secret (never part of User, never in an API answer or
	// in History); totp_enabled becomes 1 after the first valid code;
	// totp_last_step blocks replaying a code within the same 30-second step.
	`CREATE TABLE users (
		id             INTEGER PRIMARY KEY,
		username       TEXT NOT NULL UNIQUE,
		password_hash  TEXT NOT NULL,
		role           TEXT NOT NULL CHECK (role IN ('viewer', 'operator', 'admin')),
		disabled       INTEGER NOT NULL DEFAULT 0,
		created_at     INTEGER NOT NULL,
		totp_secret    TEXT NOT NULL DEFAULT '',
		totp_enabled   INTEGER NOT NULL DEFAULT 0,
		totp_last_step INTEGER NOT NULL DEFAULT 0
	)`,

	// 2 and 3 (FN1): logins. The cookie holds a random token; only its SHA-256 is
	// stored, so a copy of the database cannot be used to become somebody.
	// ip and user_agent are there so the Profile page can tell sessions apart.
	`CREATE TABLE sessions (
		id           TEXT PRIMARY KEY,
		user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		created_at   INTEGER NOT NULL,
		last_used_at INTEGER NOT NULL,
		ip           TEXT NOT NULL DEFAULT '',
		user_agent   TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX sessions_user ON sessions (user_id)`,

	// 4 (FN1): History. No foreign key on user_id and the name is copied in: the
	// record of who did something must outlive any change to that account, and
	// some rows (a failed login) have no account at all (user_id 0). target is
	// free text ("user alice"): later milestones write their own kinds of target
	// there instead of adding a column for each.
	`CREATE TABLE history (
		id       INTEGER PRIMARY KEY AUTOINCREMENT,
		at       INTEGER NOT NULL,
		user_id  INTEGER NOT NULL DEFAULT 0,
		username TEXT NOT NULL DEFAULT '',
		action   TEXT NOT NULL,
		target   TEXT NOT NULL DEFAULT '',
		result   TEXT NOT NULL,
		detail   TEXT NOT NULL DEFAULT '',
		ip       TEXT NOT NULL DEFAULT ''
	)`,

	// 5 (FN2): the GitHub accounts (a user or an organisation) the tool can
	// reach. login is unique ignoring case, because GitHub treats "Octo" and
	// "octo" as the same account. The token is NOT here: it is a file in
	// <data>/secrets/ (OD-28). token_set_at is only the time it was last set,
	// 0 while there is none.
	`CREATE TABLE accounts (
		id           INTEGER PRIMARY KEY,
		login        TEXT NOT NULL UNIQUE COLLATE NOCASE,
		created_at   INTEGER NOT NULL,
		token_set_at INTEGER NOT NULL DEFAULT 0
	)`,

	// 6 (FN2): an app is one repository. owner is the login of an account (kept
	// as text, not a foreign key: the rule "an account in use cannot be removed"
	// is checked in Go, with a sentence). (owner, repo) is not unique: two apps
	// may share a repository (roadmap, "After the MVP"). Nothing GitHub says
	// about the repository is stored: it is read when it is shown.
	`CREATE TABLE apps (
		id         INTEGER PRIMARY KEY,
		name       TEXT NOT NULL,
		owner      TEXT NOT NULL COLLATE NOCASE,
		repo       TEXT NOT NULL,
		position   INTEGER NOT NULL DEFAULT 0,
		created_at INTEGER NOT NULL
	)`,

	// 7 and 8 (FN3): a button is one workflow of an app, fixed by an admin:
	// the workflow's file name, the ref, and the inputs as JSON (a list of
	// {"name","value"} or {"name","ask":true,"label","pattern"}; see buttons.go).
	// role says who may press it. Removing an app removes its buttons (the
	// cascade, which needs foreign_keys, see OpenDB). The CHECK is a second line
	// of defence behind the role list in Go.
	`CREATE TABLE buttons (
		id             INTEGER PRIMARY KEY,
		app_id         INTEGER NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
		label          TEXT NOT NULL,
		workflow       TEXT NOT NULL,
		ref            TEXT NOT NULL,
		inputs         TEXT NOT NULL DEFAULT '[]',
		role           TEXT NOT NULL CHECK (role IN ('operator', 'admin')),
		strong_confirm INTEGER NOT NULL DEFAULT 0,
		position       INTEGER NOT NULL DEFAULT 0,
		created_at     INTEGER NOT NULL
	)`,
	`CREATE INDEX buttons_app ON buttons (app_id)`,

	// 9 and 10 (FN3): every press. Like history, no foreign keys and the user's
	// name is copied in: the record of a press outlives the button, the app and
	// the account. inputs is the JSON of what was sent to GitHub, without the
	// request_id (that has its own column). state: dispatched (sent, run not yet
	// found), found, not_found, failed. run_id is 0 until found.
	`CREATE TABLE dispatches (
		id         INTEGER PRIMARY KEY,
		button_id  INTEGER NOT NULL,
		app_id     INTEGER NOT NULL,
		user_id    INTEGER NOT NULL,
		username   TEXT NOT NULL,
		request_id TEXT NOT NULL,
		ref        TEXT NOT NULL,
		inputs     TEXT NOT NULL DEFAULT '{}',
		state      TEXT NOT NULL CHECK (state IN ('dispatched', 'found', 'not_found', 'failed')),
		run_id     INTEGER NOT NULL DEFAULT 0,
		run_url    TEXT NOT NULL DEFAULT '',
		error      TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL
	)`,
	`CREATE INDEX dispatches_button ON dispatches (button_id, created_at)`,

	// 11 (FN9): a gated button is refused while the app's security summary is
	// missing, stale or has critical findings (internal/web/gate.go). Buttons
	// that already exist stay ungated.
	`ALTER TABLE buttons ADD COLUMN gated INTEGER NOT NULL DEFAULT 0`,

	// 12 (OD-34): small values the tool keeps about itself, as name → text.
	// The first are the addresses of the other dashboards, set by an admin.
	`CREATE TABLE settings (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	)`,

	// 13 (FN10, OD-56): an account can authenticate as a GitHub App (RS256
	// JWT + short-lived installation token) in addition to a personal access
	// token, and remembers whether a webhook secret is stored in <data>/secrets/.
	// Private keys and webhook secrets never enter SQLite.
	`ALTER TABLE accounts ADD COLUMN auth_type TEXT NOT NULL DEFAULT 'pat';
	 ALTER TABLE accounts ADD COLUMN app_id INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE accounts ADD COLUMN installation_id INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE accounts ADD COLUMN webhook_secret_set INTEGER NOT NULL DEFAULT 0`,

	// 14 (FN11, OD-57): scoped RBAC per app and environment (all, staging,
	// production). Existing non-admin users receive explicit "all" grants for
	// existing apps; users with zero rows (and no strict-scope marker) keep
	// their global baseline role as an explicit fallback.
	`CREATE TABLE user_app_roles (
		id         INTEGER PRIMARY KEY,
		user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		app_id     INTEGER NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
		env_scope  TEXT NOT NULL DEFAULT 'all',
		role       TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		UNIQUE(user_id, app_id, env_scope)
	);
	 INSERT OR IGNORE INTO user_app_roles (user_id, app_id, env_scope, role, created_at)
	 SELECT u.id, a.id, 'all', u.role, u.created_at
	 FROM users u
	 CROSS JOIN apps a
	 WHERE u.role IN ('viewer', 'operator')`,

	// 15 (FN11, OD-57): buttons record an optional environment scope ("",
	// "staging", "production") for scoped RBAC and Global Deployment Freeze,
	// initialized with freeze.enabled = false in settings.
	`ALTER TABLE buttons ADD COLUMN env_scope TEXT NOT NULL DEFAULT '';
	 INSERT OR IGNORE INTO settings (key, value) VALUES ('freeze.enabled', 'false')`,

	// 16 (FN12, OD-58): OpenBao KV v2 one-way secret and variable bridge
	// metadata only (mount, path, key, target_type, target_name,
	// last_synced_version, github_updated_at, pushed_at, synced_by) and
	// vault.allow_protected. Secret values are never stored in SQLite.
	`CREATE TABLE openbao_mappings (
		id          INTEGER PRIMARY KEY,
		mount       TEXT NOT NULL,
		path        TEXT NOT NULL,
		key         TEXT NOT NULL,
		target_type TEXT NOT NULL,
		target_name TEXT NOT NULL,
		created_at  INTEGER NOT NULL,
		UNIQUE(mount, path, key, target_type, target_name)
	);
	 CREATE TABLE openbao_sync_targets (
		id                  INTEGER PRIMARY KEY,
		mapping_id          INTEGER NOT NULL REFERENCES openbao_mappings(id) ON DELETE CASCADE,
		app_id              INTEGER NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
		last_synced_version INTEGER NOT NULL DEFAULT 0,
		github_updated_at   TEXT NOT NULL DEFAULT '',
		pushed_at           INTEGER NOT NULL DEFAULT 0,
		synced_by           TEXT NOT NULL DEFAULT '',
		UNIQUE(mapping_id, app_id)
	);
	 INSERT OR IGNORE INTO settings (key, value) VALUES ('vault.allow_protected', 'false')`,

	// 17 (FN13, OD-59): Workflow Designer IR snapshots per app and workflow
	// file. ir_json stores the WorkflowIR including canvas layout coordinates,
	// while ir_hash stores the sha256 semantic digest for manual-drift checks.
	`CREATE TABLE workflow_irs (
		id         INTEGER PRIMARY KEY,
		app_id     INTEGER NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
		file       TEXT NOT NULL,
		ir_json    TEXT NOT NULL,
		ir_hash    TEXT NOT NULL,
		updated_at INTEGER NOT NULL,
		updated_by TEXT NOT NULL DEFAULT '',
		UNIQUE(app_id, file)
	)`,

	// 18 (FN14, OD-59): admin-saved reusable workflow IR templates with
	// declared parameters. Built-in templates live in code (internal/workflow).
	`CREATE TABLE workflow_templates (
		id           INTEGER PRIMARY KEY,
		slug         TEXT NOT NULL UNIQUE,
		name         TEXT NOT NULL,
		description  TEXT NOT NULL DEFAULT '',
		default_file TEXT NOT NULL,
		params_json  TEXT NOT NULL DEFAULT '[]',
		ir_json      TEXT NOT NULL,
		created_at   INTEGER NOT NULL,
		updated_at   INTEGER NOT NULL,
		updated_by   TEXT NOT NULL DEFAULT ''
	)`,
}

// migrate brings the database up to date. It runs every time the tool opens
// the database, and does nothing when there is nothing new.
func migrate(db *sql.DB) error {
	var applied int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&applied); err != nil {
		return fmt.Errorf("read the schema version: %w", err)
	}
	if applied > len(migrations) {
		// Going back would run old code against tables it does not know.
		return fmt.Errorf("the database is at schema version %d, but this workflow-node only knows %d: it was made by a newer version", applied, len(migrations))
	}

	for i := applied; i < len(migrations); i++ {
		// One transaction per migration: the change and the new version number
		// land together, or neither does.
		tx, err := db.Begin()
		if err != nil {
			return fmt.Errorf("begin migration %d: %w", i+1, err)
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		// PRAGMA takes no ? parameters. The number comes from our own loop, not
		// from input.
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record migration %d: %w", i+1, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %d: %w", i+1, err)
		}
	}
	return nil
}
