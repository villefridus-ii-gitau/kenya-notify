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

	// Misuse: typoed command suggests the right one.
	out, err = exec.Command(bin, "sned").CombinedOutput()
	if err == nil || !strings.Contains(string(out), `"send"`) {
		t.Fatalf("typo command: err=%v out=%s", err, out)
	}
	// Misuse: stray positional argument is rejected instead of ignored.
	out, err = exec.Command(bin, "normalize", "0712345678").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "unexpected argument") {
		t.Fatalf("positional arg: err=%v out=%s", err, out)
	}
	// Misuse: typoed providers channel errors with a suggestion.
	out, err = exec.Command(bin, "providers", "--channel", "smss").CombinedOutput()
	if err == nil || !strings.Contains(string(out), `"sms"`) {
		t.Fatalf("providers channel typo: err=%v out=%s", err, out)
	}
	// Uppercase channel is normalized and works.
	out, err = exec.Command(bin, "providers", "--channel", "SMS").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "africastalking") {
		t.Fatalf("providers --channel SMS: err=%v out=%s", err, out)
	}
	// Misuse: typoed routes category suggests the right one.
	out, err = exec.Command(bin, "routes", "--category", "mesages").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "messages") {
		t.Fatalf("routes category typo: err=%v out=%s", err, out)
	}
	// Version command works and defaults to "dev" without ldflags.
	out, err = exec.Command(bin, "version").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "kenya-notify dev") {
		t.Fatalf("version command: err=%v out=%s", err, out)
	}
	// Misuse: scheme-less verify base URL is a clear upfront error.
	out, err = exec.Command(bin, "verify", "--base-url", "localhost:8092").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "BaseURL") {
		t.Fatalf("verify bad base-url: err=%v out=%s", err, out)
	}
}
