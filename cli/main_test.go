package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestNotifyCLI(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "kenya-notify.exe")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v\n%s", err, out)
	}
	out, err := exec.Command(bin, "normalize", "--phone", "0712345678").CombinedOutput()
	if err != nil || !strings.Contains(string(out), `"carrier": "safaricom"`) {
		t.Fatalf("normalize failed: %v\n%s", err, out)
	}
	dbPath := filepath.Join(t.TempDir(), "kn.db")
	if out, err := exec.Command(bin, "migrate", "--db-dialect", "sqlite", "--db-dsn", dbPath).CombinedOutput(); err != nil {
		t.Fatalf("migrate failed: %v\n%s", err, out)
	}
	if out, err := exec.Command(bin, "verify", "--db-dialect", "sqlite", "--db-dsn", dbPath, "--tenant", "cli-kn").CombinedOutput(); err != nil {
		t.Fatalf("verify failed: %v\n%s", err, out)
	}
	if out, err := exec.Command(bin, "verify-audit", "--db-dialect", "sqlite", "--db-dsn", dbPath, "--tenant", "cli-kn").CombinedOutput(); err != nil || !strings.Contains(string(out), `"valid": true`) {
		t.Fatalf("verify-audit failed: %v\n%s", err, out)
	}
}
