package engine

import (
	"context"
	"fmt"
	"testing"

	"github.com/villefridus-ii-gitau/kenya-notify/audit"
	"github.com/villefridus-ii-gitau/kenya-notify/compliance"
	"github.com/villefridus-ii-gitau/kenya-notify/provider"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
	"github.com/villefridus-ii-gitau/kenya-notify/store/nosql"
	"github.com/villefridus-ii-gitau/kenya-notify/templates"
)

func benchEngine(b *testing.B) (*Engine, context.Context) {
	b.Helper()
	st := nosql.NewMemoryStore()
	aud := audit.NewLogger(st)
	eng := New(st, templates.NewRegistry(st), compliance.NewGuard(st, aud, 0), aud, nil)
	eng.RegisterProvider(provider.NewMockProvider(store.ChannelSMS, "bench_sms"))
	return eng, context.Background()
}

func BenchmarkSendFresh(b *testing.B) {
	eng, ctx := benchEngine(b)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, err := eng.Send(ctx, SendRequest{
			TenantID: "bench", Recipient: "0712345678", Body: "Habari yako",
			IdempotencyKey: fmt.Sprintf("bench-%d", i),
		})
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSendIdempotentReplay(b *testing.B) {
	eng, ctx := benchEngine(b)
	req := SendRequest{
		TenantID: "bench", Recipient: "0712345678", Body: "Habari yako",
		IdempotencyKey: "bench-replay",
	}
	if _, err := eng.Send(ctx, req); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := eng.Send(ctx, req); err != nil {
			b.Fatal(err)
		}
	}
}
