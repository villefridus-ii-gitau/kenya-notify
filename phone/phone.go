// Package phone normalizes, validates, classifies by Kenyan carrier, and masks
// Kenyan mobile numbers across MSISDN, E.164 (+254...), and local (07.../01...) formats.
package phone

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// ErrInvalidKenyanPhone is returned when a phone number cannot be normalized as Kenyan (+2547... or +2541...).
var ErrInvalidKenyanPhone = errors.New("invalid Kenyan phone number")

// Normalize converts Kenyan phone numbers (e.g. 0712345678, 712345678, 254712345678, +254112345678)
// into canonical E.164 ("+254XXXXXXXXX"), MSISDN ("254XXXXXXXXX"), and carrier classification.
func Normalize(raw string) (e164 string, msisdn string, carrier string, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", "", fmt.Errorf("%w: empty input", ErrInvalidKenyanPhone)
	}
	var digits strings.Builder
	for _, r := range trimmed {
		if unicode.IsDigit(r) {
			digits.WriteRune(r)
		} else if r == '+' || r == ' ' || r == '-' || r == '(' || r == ')' {
			continue
		} else {
			return "", "", "", fmt.Errorf("%w: invalid character %q", ErrInvalidKenyanPhone, r)
		}
	}
	d := digits.String()
	switch {
	case strings.HasPrefix(d, "254") && len(d) == 12:
		msisdn = d
	case strings.HasPrefix(d, "0") && len(d) == 10:
		msisdn = "254" + d[1:]
	case (strings.HasPrefix(d, "7") || strings.HasPrefix(d, "1")) && len(d) == 9:
		msisdn = "254" + d
	default:
		return "", "", "", fmt.Errorf("%w: %q", ErrInvalidKenyanPhone, raw)
	}
	sub := msisdn[3:]
	if sub[0] != '7' && sub[0] != '1' {
		return "", "", "", fmt.Errorf("%w: expected 07xx or 01xx prefix in %q", ErrInvalidKenyanPhone, raw)
	}
	e164 = "+" + msisdn
	carrier = ClassifyCarrier(msisdn)
	return e164, msisdn, carrier, nil
}

// ClassifyCarrier infers the Kenyan mobile network operator from its prefix.
func ClassifyCarrier(msisdn string) string {
	d := strings.TrimPrefix(strings.TrimSpace(msisdn), "+")
	if strings.HasPrefix(d, "0") && len(d) == 10 {
		d = "254" + d[1:]
	}
	if !strings.HasPrefix(d, "254") || len(d) != 12 {
		return "unknown"
	}
	p3 := d[3:6]
	switch {
	case p3 >= "700" && p3 <= "729", p3 >= "740" && p3 <= "743", p3 >= "745" && p3 <= "746",
		p3 == "748", p3 >= "757" && p3 <= "759", p3 >= "768" && p3 <= "769",
		p3 >= "790" && p3 <= "799", p3 >= "110" && p3 <= "115":
		return "safaricom"
	case p3 >= "730" && p3 <= "739", p3 >= "750" && p3 <= "756", p3 == "762",
		p3 >= "780" && p3 <= "789", p3 >= "100" && p3 <= "108":
		return "airtel"
	case p3 >= "770" && p3 <= "779":
		return "telkom"
	case p3 >= "763" && p3 <= "767":
		return "equitel"
	case p3 == "747":
		return "faiba"
	default:
		return "unknown"
	}
}

// Mask redacts the middle digits of a Kenyan phone number for safe logs/UI.
func Mask(raw string) string {
	e164, _, _, err := Normalize(raw)
	if err != nil {
		if len(raw) <= 4 {
			return "****"
		}
		return raw[:2] + "***" + raw[len(raw)-2:]
	}
	return e164[:7] + "***" + e164[len(e164)-3:]
}
