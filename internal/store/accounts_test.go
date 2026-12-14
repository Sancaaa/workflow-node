package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestAccountAuthAndWebhookFields(t *testing.T) {
	t.Parallel()
	db := openTestDB(t, filepath.Join(t.TempDir(), DBFile))

	if v := schemaVersion(t, db); v != 18 {
		t.Fatalf("schema version = %d, want 18", v)
	}

	acc, err := CreateAccount(db, "Sancaaa")
	if err != nil {
		t.Fatal(err)
	}
	if acc.AuthType != AuthPAT || acc.AppID != 0 || acc.InstallationID != 0 || acc.WebhookSecretSet {
		t.Fatalf("unexpected defaults for new account: %+v", acc)
	}

	if err := SetAccountAuth(db, acc.ID, AuthGitHubApp, 12345, 67890); err != nil {
		t.Fatal(err)
	}
	if err := SetWebhookSecret(db, acc.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := SetTokenSetAt(db, acc.ID, 1700000000); err != nil {
		t.Fatal(err)
	}

	got, err := GetAccountByLogin(db, "sancaaa")
	if err != nil {
		t.Fatal(err)
	}
	if got.AuthType != AuthGitHubApp || got.AppID != 12345 || got.InstallationID != 67890 || !got.WebhookSecretSet || got.TokenSetAt != 1700000000 {
		t.Fatalf("unexpected updated account: %+v", got)
	}

	// Switching back to PAT zeroes app/installation IDs cleanly.
	if err := SetAccountAuth(db, acc.ID, AuthPAT, 0, 0); err != nil {
		t.Fatal(err)
	}
	got, err = GetAccount(db, acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.AuthType != AuthPAT || got.AppID != 0 || got.InstallationID != 0 {
		t.Fatalf("expected PAT reset, got %+v", got)
	}

	if err := SetAccountAuth(db, 9999, AuthGitHubApp, 1, 2); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing account SetAccountAuth = %v, want ErrNotFound", err)
	}
	if err := SetWebhookSecret(db, 9999, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing account SetWebhookSecret = %v, want ErrNotFound", err)
	}
}

func TestDispatchTryFinishAndPendingLookup(t *testing.T) {
	t.Parallel()
	db := openTestDB(t, filepath.Join(t.TempDir(), DBFile))

	acc, err := CreateAccount(db, "Sancaaa")
	if err != nil {
		t.Fatal(err)
	}
	app, err := CreateApp(db, "api", acc.Login, "api", 1)
	if err != nil {
		t.Fatal(err)
	}
	btn, err := CreateButton(db, Button{
		AppID:    app.ID,
		Label:    "Deploy",
		Workflow: "deploy.yml",
		Ref:      "main",
		Role:     ButtonOperator,
	})
	if err != nil {
		t.Fatal(err)
	}
	u, err := CreateUser(db, "ada", "ada-test-pass-1", RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}

	d, err := CreateDispatchUnlessBusy(db, Dispatch{
		ButtonID:  btn.ID,
		AppID:     app.ID,
		UserID:    u.ID,
		Username:  u.Username,
		RequestID: "req-abc123",
		Ref:       "main",
		Inputs:    map[string]string{},
		CreatedAt: 1000,
	}, 900)
	if err != nil {
		t.Fatal(err)
	}

	found, err := GetPendingDispatchByRequestID(db, "req-abc123")
	if err != nil || found.ID != d.ID {
		t.Fatalf("GetPendingDispatchByRequestID = (%+v, %v), want id %d", found, err, d.ID)
	}

	won, err := TryFinishDispatch(db, d.ID, DispatchFound, 4242, "https://github.com/Sancaaa/api/actions/runs/4242", "")
	if err != nil || !won {
		t.Fatalf("first TryFinishDispatch = (%v, %v), want (true, nil)", won, err)
	}
	// Second concurrent finisher loses cleanly.
	won2, err := TryFinishDispatch(db, d.ID, DispatchFound, 4242, "https://github.com/Sancaaa/api/actions/runs/4242", "")
	if err != nil || won2 {
		t.Fatalf("second TryFinishDispatch = (%v, %v), want (false, nil)", won2, err)
	}
	if _, err := GetPendingDispatchByRequestID(db, "req-abc123"); !errors.Is(err, ErrNotFound) {
		t.Errorf("completed dispatch lookup = %v, want ErrNotFound", err)
	}
	got, err := GetDispatch(db, d.ID)
	if err != nil || got.State != DispatchFound || got.RunID != 4242 {
		t.Fatalf("GetDispatch = (%+v, %v)", got, err)
	}
}
