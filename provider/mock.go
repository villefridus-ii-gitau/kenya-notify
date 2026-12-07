package provider

import (
	"context"
	"fmt"
	"sync"

	"github.com/villefridus-ii-gitau/kenya-notify/store"
)

// MockProvider is an in-memory provider used for testing, local demos, and fallback tests.
// Send/SentCount are synchronized; the exported FailNext and Sent fields are
// for test convenience and must only be touched when no Send is in flight.
type MockProvider struct {
	mu       sync.Mutex
	channel  store.Channel
	name     string
	FailNext int
	Sent     []DispatchRequest
	counter  int
}

// NewMockProvider creates a deterministic sandbox provider for channel ch.
func NewMockProvider(ch store.Channel, name string) *MockProvider {
	if name == "" {
		name = "mock_" + string(ch)
	}
	return &MockProvider{channel: ch, name: name}
}

func (m *MockProvider) Name() string {
	if m == nil {
		return "mock"
	}
	return m.name
}

func (m *MockProvider) Channel() store.Channel {
	if m == nil {
		return ""
	}
	return m.channel
}

func (m *MockProvider) Send(ctx context.Context, req DispatchRequest) (*DispatchResult, error) {
	if m == nil {
		return nil, fmt.Errorf("mock provider is nil")
	}
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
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
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.Sent)
}
