package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestOpenBaoMappingsAndConfigStore(t *testing.T) {
	t.Parallel()
	db := openTestDB(t, filepath.Join(t.TempDir(), DBFile))

	cfg, err := GetOpenBaoConfig(db)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AllowProtected || cfg.AuthMode != BaoAuthToken {
		t.Fatalf("unexpected default OpenBao config: %+v", cfg)
	}

	if err := SetOpenBaoConfig(db, OpenBaoConfig{
		Address:        "https://bao.internal:8200/",
		AuthMode:       BaoAuthAppRole,
		RoleID:         "role-id-123",
		AppRoleMount:   "approle",
		Namespace:      "admin",
		CredsSetAt:     1700000000,
		AllowProtected: false,
	}); err != nil {
		t.Fatal(err)
	}
	cfg, err = GetOpenBaoConfig(db)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Address != "https://bao.internal:8200" || cfg.AuthMode != BaoAuthAppRole || cfg.RoleID != "role-id-123" || cfg.Namespace != "admin" {
		t.Fatalf("saved OpenBao config mismatch: %+v", cfg)
	}

	acc, _ := CreateAccount(db, "Sancaaa")
	app1, _ := CreateApp(db, "App1", acc.Login, "app1", 1)
	app2, _ := CreateApp(db, "App2", acc.Login, "app2", 2)

	m, err := CreateOpenBaoMapping(db, OpenBaoMapping{
		Mount:      "/secret/",
		Path:       "/apps/shared/",
		Key:        "DATABASE_URL",
		TargetType: TargetActions,
		TargetName: "DATABASE_URL",
	}, []int64{app1.ID, app2.ID})
	if err != nil {
		t.Fatal(err)
	}
	if m.Mount != "secret" || m.Path != "apps/shared" || len(m.Targets) != 2 {
		t.Fatalf("unexpected mapping: %+v", m)
	}

	if err := RecordTargetSync(db, m.Targets[0].ID, 4, "2026-12-13T10:00:00Z", 1700000500, "ada"); err != nil {
		t.Fatal(err)
	}
	list, err := ListOpenBaoMappings(db)
	if err != nil || len(list) != 1 || list[0].Targets[0].LastSyncedVersion != 4 || list[0].Targets[0].SyncedBy != "ada" {
		t.Fatalf("ListOpenBaoMappings = (%+v, %v)", list, err)
	}

	if err := SetVaultAllowProtected(db, true); err != nil {
		t.Fatal(err)
	}
	cfg, _ = GetOpenBaoConfig(db)
	if !cfg.AllowProtected {
		t.Fatal("expected AllowProtected to be true")
	}

	if err := DeleteOpenBaoMapping(db, m.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := GetOpenBaoMapping(db, m.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetOpenBaoMapping after delete = %v, want ErrNotFound", err)
	}
}
