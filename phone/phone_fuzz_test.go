package phone

import (
	"errors"
	"strings"
	"testing"
)

// FuzzNormalize hammers the normalizer with mutated phone-like strings.
// Invariants: success implies a canonical +254 number that re-normalizes
// to itself; failure always wraps ErrInvalidKenyanPhone.
func FuzzNormalize(f *testing.F) {
	for _, seed := range []string{
		"0712345678", "+254712345678", "254112345678", "00254733445566",
		"0110123456", "0712.345.678", "+254 712-345-678", "", "garbage",
		"++254712345678", "0812345678", "999999999999999999999",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		e164, msisdn, carrier, err := Normalize(raw)
		if err != nil {
			if !errors.Is(err, ErrInvalidKenyanPhone) {
				t.Fatalf("Normalize(%q) error %v does not wrap ErrInvalidKenyanPhone", raw, err)
			}
			if Mask(raw) != "****" && carrier != "" {
				// Mask may succeed only for normalizable inputs; carrier
				// must stay empty on failure.
				t.Fatalf("failed Normalize(%q) returned carrier %q", raw, carrier)
			}
			return
		}
		if !strings.HasPrefix(e164, "+254") || len(e164) != 13 || msisdn != e164[1:] || len(msisdn) != 12 {
			t.Fatalf("Normalize(%q) = (%q,%q), want canonical +254 form", raw, e164, msisdn)
		}
		if e164[4] != '7' && e164[4] != '1' {
			t.Fatalf("Normalize(%q) = %q, subscriber part must start 7 or 1 (01x included)", raw, e164)
		}
		if carrier == "" || carrier != ClassifyCarrier(msisdn) {
			t.Fatalf("Normalize(%q) carrier %q inconsistent with ClassifyCarrier", raw, carrier)
		}
		e2, m2, _, err := Normalize(e164)
		if err != nil || e2 != e164 || m2 != msisdn {
			t.Fatalf("re-normalize(%q) = (%q,%q,%v)", e164, e2, m2, err)
		}
	})
}

func BenchmarkNormalize(b *testing.B) {
	b.ReportAllocs()
	for range b.N {
		if _, _, _, err := Normalize("+254 712-345-678"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMask(b *testing.B) {
	b.ReportAllocs()
	for range b.N {
		_ = Mask("0712345678")
	}
}
