package compliance

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/villefridus-ii-gitau/kenya-notify/store"
	"github.com/villefridus-ii-gitau/kenya-notify/store/nosql"
)

type brokenStore struct{ store.Store }

func (b brokenStore) ListMessages(context.Context, store.Filter) ([]*store.Message, error) {
	return nil, errors.New("database unavailable")
}

func TestRateLimitFailsClosed(t *testing.T) {
	g := NewGuard(brokenStore{nosql.NewMemoryStore()}, nil, 5)
	now := time.Now().UTC()
	_, err := g.CheckSend(context.Background(), "gck", "+254712345678", store.ChannelSMS, store.CategoryTransactional, now, false)
	if err == nil || !strings.Contains(err.Error(), "rate limit check unavailable") {
		t.Fatalf("expected fail-closed rate limit error, got %v", err)
	}
}

func TestStopKeywordPunctuation(t *testing.T) {
	for _, text := range []string{"STOP.", "TOKA!", "unsubscribe,", "  SIMAMA? "} {
		if ok, _ := IsStopKeyword(text); !ok {
			t.Fatalf("%q not recognized as opt-out", text)
		}
	}
}
