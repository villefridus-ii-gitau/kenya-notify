package provider

import (
	"context"
	"fmt"
	"sync"

	"github.com/kenya-notify/kenya-notify/store"
)

// MockProvider is a thread-safe in-memory provider used for testing, local demos, and fallback tests.
type MockProvider struct {
	mu           sync.Mutex
	channel      store.Channel
	name         string
	FailNext     int
	Sent         []DispatchRequest
	counter      int
}

// NewMockProvider creates a deterministic sandbox provider for channel ch.
func NewMockProvider(ch store.Channel, name string) *MockProvider {
	if name == "" {
		name = "mock_" + string(ch)
	}
	return &MockProvider{channel: ch, name: name}
}

func (m *MockProvider) Name() string           { return m.name }
func (m *MockProvider) Channel() store.Channel { return m.channel }

func (m *MockProvider) Send(_ context.Context, req DispatchRequest) (*DispatchResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.FailNext > 0 {
		m.FailNext--
		return nil, fmt.Errorf("%s simulated outage for channel %s", m.name, m.channel)
	}
	m.counter++
	m.Sent = append(m.Sent, req)
	return &DispatchResult{
		Provider:          m.name,
		ProviderMessageID: fmt.Sprintf("%s_%04d", m.name, m.counter),
		Status:            "sent",
	}, nil
}

// SentCount returns how many messages succeeded on this mock provider.
func (m *MockProvider) SentCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.Sent)
}
