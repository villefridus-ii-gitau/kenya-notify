package verify

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestReportFormatAndRunnerGuards(t *testing.T) {
	rep := &VerificationReport{
		TenantID: "gck", Passed: true, Total: 1, PassedCnt: 1,
		StoreInfo: "sqlite(prefix=kn_)", Tables: []string{"kn_messages", "kn_audit_log"},
		Checks: []CheckResult{{Name: "Health", Passed: true, Details: "/health"}},
	}
	if !strings.Contains(rep.FormatText(), "[PASS]") || !strings.Contains(rep.FormatText(), "kn_messages") {
		t.Fatalf("unexpected FormatText:\n%s", rep.FormatText())
	}
	if _, err := NewRunner(Options{}).RunAll(context.Background()); err == nil {
		t.Fatalf("expected error without Target or Handler")
	}
	failRep, err := NewRunner(Options{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.NotFound(w, nil) }),
	}).RunAll(context.Background())
	if err != nil || failRep.Passed {
		t.Fatalf("expected failed report against 404 stub, got %+v err=%v", failRep, err)
	}
}
