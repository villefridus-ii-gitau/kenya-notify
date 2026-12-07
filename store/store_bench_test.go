package store_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/villefridus-ii-gitau/kenya-notify/store"
	"github.com/villefridus-ii-gitau/kenya-notify/store/nosql"
)

func BenchmarkMemorySaveAndGetMessage(b *testing.B) {
	st := nosql.NewMemoryStore()
	ctx := context.Background()
	msg := &store.Message{
		ID: "msg_bench", TenantID: "bench", Recipient: "+254712345678",
		Channel: store.ChannelSMS, Category: store.CategoryTransactional,
		Body: "Habari", Status: store.StatusSent, CreatedAt: time.Now().UTC(),
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		m := *msg
		m.ID = fmt.Sprintf("msg_bench_%d", i)
		if err := st.SaveMessage(ctx, &m); err != nil {
			b.Fatal(err)
		}
		if _, err := st.GetMessage(ctx, "bench", m.ID); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMemoryListMessages(b *testing.B) {
	st := nosql.NewMemoryStore()
	ctx := context.Background()
	for i := 0; i < 100; i++ {
		if err := st.SaveMessage(ctx, &store.Message{
			ID: fmt.Sprintf("msg_list_%03d", i), TenantID: "bench",
			Recipient: "+254712345678", Channel: store.ChannelSMS,
			Body: "Habari", Status: store.StatusSent, CreatedAt: time.Now().UTC(),
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := st.ListMessages(ctx, store.Filter{TenantID: "bench", Limit: 100}); err != nil {
			b.Fatal(err)
		}
	}
}
