package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestUserAppRolesAndGlobalFallback(t *testing.T) {
	t.Parallel()
	db := openTestDB(t, filepath.Join(t.TempDir(), DBFile))

	acc, err := CreateAccount(db, "Sancaaa")
	if err != nil {
		t.Fatal(err)
	}
	appA, err := CreateApp(db, "AppA", acc.Login, "app-a", 1)
	if err != nil {
		t.Fatal(err)
	}
	appB, err := CreateApp(db, "AppB", acc.Login, "app-b", 2)
	if err != nil {
		t.Fatal(err)
	}
	u, err := CreateUser(db, "otto", "correct horse battery", RoleOperator)
	if err != nil {
		t.Fatal(err)
	}

	// Default: no scoped rows and no strict flag -> explicit global fallback.
	scoped, err := IsUserScoped(db, u.ID)
	if err != nil || scoped {
		t.Fatalf("IsUserScoped before grant = (%v, %v), want (false, nil)", scoped, err)
	}

	grant, err := SetUserAppRole(db, u.ID, appA.ID, ScopeStaging, AppRoleOperator)
	if err != nil {
		t.Fatal(err)
	}
	if grant.AppName != "AppA" || grant.EnvScope != ScopeStaging || grant.Role != AppRoleOperator {
		t.Fatalf("unexpected grant: %+v", grant)
	}

	scoped, err = IsUserScoped(db, u.ID)
	if err != nil || !scoped {
		t.Fatalf("IsUserScoped after grant = (%v, %v), want (true, nil)", scoped, err)
	}
	roles, err := RolesForUser(db, u.ID)
	if err != nil || len(roles) != 1 || roles[0].AppID != appB.ID && roles[0].AppID != appA.ID {
		t.Fatalf("RolesForUser = %+v, err=%v", roles, err)
	}

	// Revoking last grant preserves strict scoped lock so user does not revert silently to global.
	if err := DeleteUserAppRole(db, grant.ID); err != nil {
		t.Fatal(err)
	}
	scoped, err = IsUserScoped(db, u.ID)
	if err != nil || !scoped {
		t.Fatalf("IsUserScoped after deleting last grant = (%v, %v), want (true, nil)", scoped, err)
	}

	// Resetting to global clears strict lock.
	if err := ClearUserScope(db, u.ID); err != nil {
		t.Fatal(err)
	}
	scoped, err = IsUserScoped(db, u.ID)
	if err != nil || scoped {
		t.Fatalf("IsUserScoped after ClearUserScope = (%v, %v), want (false, nil)", scoped, err)
	}

	if _, err := SetUserAppRole(db, u.ID, appA.ID, "qa", AppRoleOperator); !errors.Is(err, ErrInvalidScopeOrRole) {
		t.Errorf("invalid scope err = %v", err)
	}
}

func TestFreezeSettingsAndButtonEnvScope(t *testing.T) {
	t.Parallel()
	db := openTestDB(t, filepath.Join(t.TempDir(), DBFile))

	st, err := GetFreeze(db)
	if err != nil || st.Enabled {
		t.Fatalf("initial freeze = (%+v, %v), want disabled", st, err)
	}

	if err := SetFreeze(db, true, "Release freeze Friday", "ada", 1700000100); err != nil {
		t.Fatal(err)
	}
	st, err = GetFreeze(db)
	if err != nil || !st.Enabled || st.Reason != "Release freeze Friday" || st.SetBy != "ada" || st.SetAt != 1700000100 {
		t.Fatalf("enabled freeze = %+v, err=%v", st, err)
	}

	if err := SetFreeze(db, false, "", "ada", 1700000200); err != nil {
		t.Fatal(err)
	}
	st, err = GetFreeze(db)
	if err != nil || st.Enabled || st.Reason != "" {
		t.Fatalf("disabled freeze = %+v, err=%v", st, err)
	}

	acc, _ := CreateAccount(db, "Sancaaa")
	app, _ := CreateApp(db, "API", acc.Login, "api", 1)
	bProd, err := CreateButton(db, Button{
		AppID:    app.ID,
		Label:    "Deploy Prod",
		Workflow: "deploy.yml",
		Ref:      "main",
		EnvScope: EnvProduction,
		Role:     ButtonOperator,
	})
	if err != nil {
		t.Fatal(err)
	}
	if bProd.EffectiveEnvScope() != EnvProduction {
		t.Errorf("EffectiveEnvScope = %q, want production", bProd.EffectiveEnvScope())
	}

	bInferred, err := CreateButton(db, Button{
		AppID:    app.ID,
		Label:    "Legacy Prod",
		Workflow: "deploy.yml",
		Ref:      "main",
		Inputs:   []Input{{Name: "environment", Value: "production"}},
		Role:     ButtonOperator,
	})
	if err != nil {
		t.Fatal(err)
	}
	if bInferred.EffectiveEnvScope() != EnvProduction {
		t.Errorf("inferred EffectiveEnvScope = %q, want production", bInferred.EffectiveEnvScope())
	}
}
