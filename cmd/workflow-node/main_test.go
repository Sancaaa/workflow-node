// Copied from infra-node cmd/infra-manager/main_test.go on 2026-12-03, trimmed for workflow-node.

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"workflow-node/internal/store"
)

func TestCheckListen(t *testing.T) {
	t.Parallel()
	good := map[string]bool{ // address → is it this machine's own
		"127.0.0.1:8100": true,
		"localhost:8100": true,
		"[::1]:8100":     true,
		"0.0.0.0:8100":   false,
		"10.0.0.5:80":    false,
	}
	for addr, wantLoopback := range good {
		got, err := checkListen(addr)
		if err != nil || got != wantLoopback {
			t.Errorf("checkListen(%q) = %v, %v; want %v, nil", addr, got, err, wantLoopback)
		}
	}

	// The last two would otherwise end up inside the systemd unit.
	for _, bad := range []string{"", "8100", ":8100", "127.0.0.1", "127.0.0.1:0", "127.0.0.1:70000",
		"127.0.0.1:http", "example.com:80", "127.0.0.1:80\nUser=root", "127.0.0.1 :80"} {
		if _, err := checkListen(bad); err == nil {
			t.Errorf("checkListen(%q) was accepted", bad)
		}
	}
}

// The unit is the part of the installer that decides who the service runs as.
func TestUnitFileRunsAsItsOwnUser(t *testing.T) {
	t.Parallel()
	unit := unitFile("/usr/local/bin/workflow-node", "127.0.0.1:8100")

	for _, want := range []string{
		"\nUser=workflow-node\n",
		"\nGroup=workflow-node\n",
		"\nExecStart=/usr/local/bin/workflow-node serve -data /var/lib/workflow-node -listen 127.0.0.1:8100\n",
		"\nStateDirectory=workflow-node\n",
		"\nStateDirectoryMode=0700\n",
		"\nNoNewPrivileges=true\n",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("the unit has no %q:\n%s", strings.TrimSpace(want), unit)
		}
	}
	if strings.Contains(unit, "User=root") {
		t.Error("the service would run as root")
	}
	// The data folder in ExecStart must be the one StateDirectory creates.
	if serviceData != "/var/lib/"+serviceName {
		t.Errorf("serviceData %q does not match StateDirectory=%s", serviceData, serviceName)
	}
}

func TestLegacyDataAndDBMigrationIsIdempotent(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	oldDir := filepath.Join(root, "factory-node")
	newDir := filepath.Join(root, "workflow-node")

	if err := os.MkdirAll(filepath.Join(oldDir, "secrets"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{legacyDBFile, legacyDBFile + "-wal", legacyDBFile + "-shm"} {
		if err := os.WriteFile(filepath.Join(oldDir, name), []byte("data-"+name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(oldDir, "secrets", "github-octo.token"), []byte("tok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// An empty newDir (as systemd StateDirectory might make) is safely replaced.
	if err := os.MkdirAll(newDir, 0o700); err != nil {
		t.Fatal(err)
	}

	moved, err := migrateLegacyDataDir(oldDir, newDir)
	if err != nil || !moved {
		t.Fatalf("migrateLegacyDataDir = (%v, %v), want (true, nil)", moved, err)
	}
	if pathExists(oldDir) {
		t.Fatalf("oldDir %s still exists after move", oldDir)
	}
	renamed, err := migrateLegacyDBFiles(newDir, legacyDBFile, store.DBFile)
	if err != nil || len(renamed) != 3 {
		t.Fatalf("migrateLegacyDBFiles = (%v, %v), want 3 renames", renamed, err)
	}

	for _, suffix := range []string{"", "-wal", "-shm"} {
		if pathExists(filepath.Join(newDir, legacyDBFile+suffix)) {
			t.Errorf("legacy file %s still present", legacyDBFile+suffix)
		}
		got, err := os.ReadFile(filepath.Join(newDir, store.DBFile+suffix))
		if err != nil || string(got) != "data-"+legacyDBFile+suffix {
			t.Errorf("migrated %s: %q (%v)", store.DBFile+suffix, got, err)
		}
	}
	tok, err := os.ReadFile(filepath.Join(newDir, "secrets", "github-octo.token"))
	if err != nil || string(tok) != "tok\n" {
		t.Errorf("secrets/github-octo.token did not survive: %q (%v)", tok, err)
	}

	// Second run is a clean no-op.
	moved, err = migrateLegacyDataDir(oldDir, newDir)
	if err != nil || moved {
		t.Fatalf("second migrateLegacyDataDir = (%v, %v), want (false, nil)", moved, err)
	}
	renamed, err = migrateLegacyDBFiles(newDir, legacyDBFile, store.DBFile)
	if err != nil || len(renamed) != 0 {
		t.Fatalf("second migrateLegacyDBFiles = (%v, %v), want (nil, nil)", renamed, err)
	}
}

func TestLegacyMigrationRefusesToClobberExistingData(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	oldDir := filepath.Join(root, "factory-node")
	newDir := filepath.Join(root, "workflow-node")

	if err := os.MkdirAll(oldDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(newDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(newDir, store.DBFile), []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := migrateLegacyDataDir(oldDir, newDir); err == nil {
		t.Fatal("expected error when target directory is non-empty")
	}

	if err := os.WriteFile(filepath.Join(newDir, legacyDBFile), []byte("legacy"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := migrateLegacyDBFiles(newDir, legacyDBFile, store.DBFile); err == nil {
		t.Fatal("expected error when target database already exists")
	}
}
