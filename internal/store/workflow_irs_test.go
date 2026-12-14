package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestWorkflowIRStoreCRUD(t *testing.T) {
	t.Parallel()
	db := openTestDB(t, filepath.Join(t.TempDir(), DBFile))

	acc, _ := CreateAccount(db, "Sancaaa")
	app, _ := CreateApp(db, "API", acc.Login, "api", 1)

	rec, err := UpsertWorkflowIR(db, app.ID, "ci.yml", `{"schema_version":1}`, "sha256:aaa", "ada")
	if err != nil {
		t.Fatal(err)
	}
	if rec.File != "ci.yml" || rec.IRHash != "sha256:aaa" || rec.UpdatedBy != "ada" {
		t.Fatalf("unexpected record: %+v", rec)
	}

	// Upsert updates existing row rather than failing unique constraint.
	rec2, err := UpsertWorkflowIR(db, app.ID, "ci.yml", `{"schema_version":1,"name":"CI"}`, "sha256:bbb", "otto")
	if err != nil {
		t.Fatal(err)
	}
	if rec2.ID != rec.ID || rec2.IRHash != "sha256:bbb" || rec2.UpdatedBy != "otto" {
		t.Fatalf("upsert mismatch: %+v", rec2)
	}

	list, err := ListWorkflowIRs(db, app.ID)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListWorkflowIRs = (%+v, %v)", list, err)
	}

	if err := DeleteWorkflowIR(db, app.ID, "ci.yml"); err != nil {
		t.Fatal(err)
	}
	if _, err := GetWorkflowIR(db, app.ID, "ci.yml"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetWorkflowIR after delete = %v, want ErrNotFound", err)
	}
	if _, err := UpsertWorkflowIR(db, app.ID, "../bad.yml", `{}`, "sha256:x", "ada"); err == nil {
		t.Fatal("expected invalid workflow file name rejection")
	}
}
