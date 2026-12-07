// Package jurisdiction provides configurable messaging validation for host
// applications. Hosts can use an adapter before handing a request to a transport.
package jurisdiction

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
)

var (
	// ErrUnknownJurisdiction fails closed instead of borrowing another country's rules.
	ErrUnknownJurisdiction = errors.New("unknown messaging jurisdiction")
	// ErrSenderIDRequired indicates a channel needs a registered sender ID.
	ErrSenderIDRequired = errors.New("registered sender ID required")
)

// Rules describe delivery constraints for one country.
type Rules struct {
	MaxParts        int
	RequireSenderID bool
	AllowedChannels []string
}

// Adapter resolves rules for one country.
type Adapter interface {
	Code() string
	Rules() Rules
	Validate(channel, senderID string, parts int) error
}

type adapter struct {
	code  string
	rules Rules
}

func (a adapter) Code() string { return a.code }
func (a adapter) Rules() Rules {
	rules := a.rules
	rules.AllowedChannels = slices.Clone(rules.AllowedChannels)
	return rules
}
func (a adapter) Validate(channel, senderID string, parts int) error {
	if parts <= 0 {
		return fmt.Errorf("message must have at least one part")
	}
	if parts > a.rules.MaxParts {
		return fmt.Errorf("message exceeds %d parts in %s", a.rules.MaxParts, a.code)
	}
	channel = strings.ToUpper(strings.TrimSpace(channel))
	if channel == "" {
		if len(a.rules.AllowedChannels) > 0 {
			return fmt.Errorf("channel is required (allowed in %s: %s)", a.code, strings.Join(a.rules.AllowedChannels, ", "))
		}
		return fmt.Errorf("channel is required")
	}
	if len(a.rules.AllowedChannels) > 0 {
		allowed := false
		for _, ch := range a.rules.AllowedChannels {
			if strings.EqualFold(ch, channel) {
				allowed = true
				break
			}
		}
		if !allowed {
			return fmt.Errorf("channel %s is not allowed in %s (allowed: %s)", channel, a.code, strings.Join(a.rules.AllowedChannels, ", "))
		}
	}
	if a.rules.RequireSenderID && strings.TrimSpace(senderID) == "" {
		return fmt.Errorf("%w: %s", ErrSenderIDRequired, a.code)
	}
	return nil
}

// NewAdapter creates an adapter with explicit rules.
func NewAdapter(code string, rules Rules) (Adapter, error) {
	if strings.TrimSpace(code) == "" || rules.MaxParts <= 0 {
		return nil, errors.New("code and positive MaxParts are required")
	}
	if strings.ContainsAny(code, " \t\r\n") {
		return nil, fmt.Errorf("country code %q must not contain whitespace", code)
	}
	rules.AllowedChannels = slices.Clone(rules.AllowedChannels)
	return adapter{code: strings.ToUpper(strings.TrimSpace(code)), rules: rules}, nil
}

// Registry resolves messaging adapters by country code.
type Registry struct {
	mu       sync.RWMutex
	adapters map[string]Adapter
}

func NewRegistry() *Registry { return &Registry{adapters: make(map[string]Adapter)} }

func (r *Registry) Register(a Adapter) error {
	if r == nil || a == nil {
		return errors.New("adapter and code are required")
	}
	code := strings.ToUpper(strings.TrimSpace(a.Code()))
	if code == "" {
		return errors.New("adapter and code are required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.adapters[code]; exists {
		return fmt.Errorf("messaging jurisdiction %s already registered", code)
	}
	if r.adapters == nil {
		r.adapters = make(map[string]Adapter)
	}
	r.adapters[code] = a
	return nil
}

func (r *Registry) Get(code string) (Adapter, error) {
	if r == nil {
		return nil, fmt.Errorf("%w: %s", ErrUnknownJurisdiction, code)
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	a, ok := r.adapters[strings.ToUpper(strings.TrimSpace(code))]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnknownJurisdiction, code)
	}
	return a, nil
}

// NewDefaultRegistry registers the platform's supported messaging markets.
// Rules are conservative defaults; deployments should override from contract.
func NewDefaultRegistry() (*Registry, error) {
	r := NewRegistry()
	entries := map[string]Rules{
		"KE": {MaxParts: 6, RequireSenderID: true, AllowedChannels: []string{"SMS", "WHATSAPP", "EMAIL", "PUSH"}},
		"NG": {MaxParts: 4, RequireSenderID: true, AllowedChannels: []string{"SMS", "EMAIL", "PUSH"}},
		"GH": {MaxParts: 4, RequireSenderID: false, AllowedChannels: []string{"SMS", "EMAIL", "PUSH"}},
	}
	for code, rules := range entries {
		a, err := NewAdapter(code, rules)
		if err != nil {
			return nil, err
		}
		if err := r.Register(a); err != nil {
			return nil, err
		}
	}
	return r, nil
}
