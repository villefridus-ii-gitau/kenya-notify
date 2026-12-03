package audit

import (
	"context"
	"errors"
	"testing"

	"github.com/villefridus-ii-gitau/kenya-notify/store"
	"github.com/villefridus-ii-gitau/kenya-notify/store/nosql"
)

type tamperedStore struct{ store.Store }

func (s tamperedStore) ListAudit(ctx context.Context, f store.Filter) ([]*store.AuditEntry, error) {
	entries, err := s.Store.ListAudit(ctx, f)
	if len(entries) > 0 {
		entries[0].Action = "tampered"
	}
	return entries, err
}

func TestAuditHashChainAndTamperDetection(t *testing.T) {
	ctx := context.Background()
	st := nosql.NewMemoryStore()
	aud := NewLogger(st)

	e1, err := aud.Record(ctx, Event{
		TenantID: "gck", ActorID: "coord1", Action: "message.send", ResourceType: "message", ResourceID: "m1",
		Details: map[string]any{"otp": "123456", "phone": "+254712345678"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if e1.RedactedDetails["otp"] != "[REDACTED]" {
		t.Fatalf("expected PII redacted in audit log")
	}
	if _, err := aud.Record(ctx, Event{
		TenantID: "gck", ActorID: "coord1", Action: "message.delivered", ResourceType: "message", ResourceID: "m1",
	}); err != nil {
		t.Fatal(err)
	}
	ver, err := aud.VerifyChain(ctx, "gck")
	if err != nil || !ver.Valid || ver.EntryCount != 2 {
		t.Fatalf("expected valid 2-entry chain, got %+v err=%v", ver, err)
	}

	if err := st.AppendAudit(ctx, e1); !errors.Is(err, store.ErrAuditConflict) {
		t.Fatalf("existing sequence was not rejected: %v", err)
	}
	bad, err := NewLogger(tamperedStore{st}).VerifyChain(ctx, "gck")
	if err != nil || bad.Valid || bad.BrokenAtSequence != 1 {
		t.Fatalf("expected tamper detection at seq 1, got %+v err=%v", bad, err)
	}
}
