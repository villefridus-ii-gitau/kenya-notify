package phone

import (
	"errors"
	"testing"
)

func TestNormalizeClassifyAndMask(t *testing.T) {
	cases := []struct {
		in      string
		e164    string
		msisdn  string
		carrier string
	}{
		{"0712345678", "+254712345678", "254712345678", "safaricom"},
		{"+254 112 345 678", "+254112345678", "254112345678", "safaricom"},
		{"733112233", "+254733112233", "254733112233", "airtel"},
		{"0101223344", "+254101223344", "254101223344", "airtel"},
		{"0771998877", "+254771998877", "254771998877", "telkom"},
		{"254763445566", "+254763445566", "254763445566", "equitel"},
		{"0747123456", "+254747123456", "254747123456", "faiba"},
		{"0712.345.678", "+254712345678", "254712345678", "safaricom"},
		{"0712\t345 678", "+254712345678", "254712345678", "safaricom"},
		{"00254712345678", "+254712345678", "254712345678", "safaricom"},
		{"+254-712-345-678", "+254712345678", "254712345678", "safaricom"},
	}
	for _, tc := range cases {
		e164, msisdn, carrier, err := Normalize(tc.in)
		if err != nil {
			t.Fatalf("Normalize(%q) failed: %v", tc.in, err)
		}
		if e164 != tc.e164 || msisdn != tc.msisdn || carrier != tc.carrier {
			t.Fatalf("Normalize(%q) = (%q,%q,%q), want (%q,%q,%q)", tc.in, e164, msisdn, carrier, tc.e164, tc.msisdn, tc.carrier)
		}
	}

	if got := Mask("0712345678"); got != "+254712***678" {
		t.Fatalf("Mask mismatch: %q", got)
	}

	for _, bad := range []string{"", "0812345678", "12345", "+447911123456", "071234abcd", "++254712345678", "07+12345678", "2547123456789", "0025471234567", "0712/345678"} {
		if _, _, _, err := Normalize(bad); !errors.Is(err, ErrInvalidKenyanPhone) {
			t.Fatalf("expected ErrInvalidKenyanPhone for %q, got %v", bad, err)
		}
	}
}
