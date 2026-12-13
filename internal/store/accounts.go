package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Auth types an account can use when talking to GitHub.
const (
	AuthPAT       = "pat"
	AuthGitHubApp = "github_app"
)

// These messages are shown to people as they are, so they are sentences.
var (
	ErrAccountTaken = errors.New("That GitHub account is already added.")
	ErrAccountInUse = errors.New("An app still uses that GitHub account. Remove its apps first.")
)

// Account is a GitHub user or organisation the tool can talk to GitHub for.
// Credentials (PAT tokens, GitHub App .pem keys, webhook secrets) are never
// stored here: they live in <data>/secrets/, and TokenSetAt / WebhookSecretSet
// only tell whether and when they were written.
type Account struct {
	ID               int64  `json:"id"`
	Login            string `json:"login"`
	CreatedAt        int64  `json:"created_at"`
	TokenSetAt       int64  `json:"token_set_at"`       // 0 while no token or private key has been set
	AuthType         string `json:"auth_type"`          // "pat" or "github_app"
	AppID            int64  `json:"app_id"`             // GitHub App ID when auth_type == "github_app"
	InstallationID   int64  `json:"installation_id"`    // GitHub App installation ID
	WebhookSecretSet bool   `json:"webhook_secret_set"` // true while a webhook secret is saved
}

const accountColumns = `id, login, created_at, token_set_at, auth_type, app_id, installation_id, webhook_secret_set`

// CreateAccount adds an account. The caller has already checked that login
// looks like a GitHub login (it is also used in a file name, so that check
// matters): this function only keeps it unique, ignoring case.
func CreateAccount(db *sql.DB, login string) (Account, error) {
	now := time.Now().Unix()
	res, err := db.Exec(`INSERT INTO accounts (login, created_at) VALUES (?, ?)`, login, now)
	if isUniqueViolation(err) {
		return Account{}, ErrAccountTaken
	}
	if err != nil {
		return Account{}, fmt.Errorf("store the account: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Account{}, fmt.Errorf("read the new account's id: %w", err)
	}
	return Account{ID: id, Login: login, CreatedAt: now, AuthType: AuthPAT}, nil
}

func scanAccount(row interface{ Scan(...any) error }) (Account, error) {
	var a Account
	var webhookSet int
	err := row.Scan(
		&a.ID, &a.Login, &a.CreatedAt, &a.TokenSetAt,
		&a.AuthType, &a.AppID, &a.InstallationID, &webhookSet,
	)
	if a.AuthType == "" {
		a.AuthType = AuthPAT
	}
	a.WebhookSecretSet = webhookSet != 0
	return a, err
}

// ListAccounts returns every account, in the order they were added.
func ListAccounts(db *sql.DB) ([]Account, error) {
	rows, err := db.Query(`SELECT ` + accountColumns + ` FROM accounts ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list accounts: %w", err)
	}
	defer func() { _ = rows.Close() }()

	accounts := []Account{}
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, fmt.Errorf("read an account: %w", err)
		}
		accounts = append(accounts, a)
	}
	return accounts, rows.Err()
}

func GetAccount(db *sql.DB, id int64) (Account, error) {
	a, err := scanAccount(db.QueryRow(`SELECT `+accountColumns+` FROM accounts WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	if err != nil {
		return Account{}, fmt.Errorf("look up the account: %w", err)
	}
	return a, nil
}

// GetAccountByLogin finds an account ignoring case (the column is NOCASE).
func GetAccountByLogin(db *sql.DB, login string) (Account, error) {
	a, err := scanAccount(db.QueryRow(`SELECT `+accountColumns+` FROM accounts WHERE login = ?`, login))
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	if err != nil {
		return Account{}, fmt.Errorf("look up the account: %w", err)
	}
	return a, nil
}

// SetTokenSetAt records when the account's credential file was written.
func SetTokenSetAt(db *sql.DB, id int64, at int64) error {
	res, err := db.Exec(`UPDATE accounts SET token_set_at = ? WHERE id = ?`, at, id)
	if err != nil {
		return fmt.Errorf("record the token time: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetAccountAuth sets whether the account authenticates with a PAT ("pat") or
// a GitHub App ("github_app") and stores its public App / installation IDs.
func SetAccountAuth(db *sql.DB, id int64, authType string, appID, installationID int64) error {
	if authType != AuthGitHubApp {
		authType = AuthPAT
		appID = 0
		installationID = 0
	}
	res, err := db.Exec(
		`UPDATE accounts SET auth_type = ?, app_id = ?, installation_id = ? WHERE id = ?`,
		authType, appID, installationID, id,
	)
	if err != nil {
		return fmt.Errorf("update account authentication: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetWebhookSecret records whether a webhook secret file is stored for the account.
func SetWebhookSecret(db *sql.DB, id int64, set bool) error {
	flag := 0
	if set {
		flag = 1
	}
	res, err := db.Exec(`UPDATE accounts SET webhook_secret_set = ? WHERE id = ?`, flag, id)
	if err != nil {
		return fmt.Errorf("record webhook secret flag: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteAccount removes an account, unless an app still uses it: the app
// would be left with nobody to read GitHub as.
func DeleteAccount(db *sql.DB, id int64) error {
	a, err := GetAccount(db, id)
	if err != nil {
		return err
	}
	var apps int
	if err := db.QueryRow(`SELECT COUNT(*) FROM apps WHERE owner = ?`, a.Login).Scan(&apps); err != nil {
		return fmt.Errorf("count the apps of the account: %w", err)
	}
	if apps > 0 {
		return ErrAccountInUse
	}
	if _, err := db.Exec(`DELETE FROM accounts WHERE id = ?`, id); err != nil {
		return fmt.Errorf("remove the account: %w", err)
	}
	return nil
}
