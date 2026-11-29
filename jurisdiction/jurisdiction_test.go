package jurisdiction

import (
	"errors"
	"testing"
)

func TestRegistryFailsClosedForUnknownCountry(t *testing.T) {
	r, err := NewDefaultRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Get("US"); !errors.Is(err, ErrUnknownJurisdiction) {
		t.Fatalf("expected ErrUnknownJurisdiction, got %v", err)
	}
	if _, err := r.Get(" ke "); err != nil {
		t.Fatalf("code normalization failed: %v", err)
	}
}

func TestValidateAppliesCountryRules(t *testing.T) {
	r, _ := NewDefaultRegistry()
	ke, _ := r.Get("KE")
	if err := ke.Validate("sms", "SAFARICOM", 2); err != nil {
		t.Fatalf("valid KE message rejected: %v", err)
	}
	if err := ke.Validate("sms", "", 1); !errors.Is(err, ErrSenderIDRequired) {
		t.Fatalf("sender ID not enforced: %v", err)
	}
	if err := ke.Validate("sms", "SAFARICOM", 7); err == nil {
		t.Fatal("part limit not enforced")
	}
	if err := ke.Validate("carrier_pigeon", "SAFARICOM", 1); err == nil {
		t.Fatal("channel restriction not enforced")
	}
	gh, _ := r.Get("GH")
	if err := gh.Validate("sms", "", 1); err != nil {
		t.Fatalf("GH should not require sender ID: %v", err)
	}
}

func TestRegistryRejectsInvalidAdapters(t *testing.T) {
	r := NewRegistry()
	if err := r.Register(nil); err == nil {
		t.Fatal("nil adapter accepted")
	}
	a, err := NewAdapter("KE", Rules{MaxParts: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Register(a); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(a); err == nil {
		t.Fatal("duplicate adapter accepted")
	}
	if _, err := NewAdapter("", Rules{MaxParts: 1}); err == nil {
		t.Fatal("empty code accepted")
	}
}
