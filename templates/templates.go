// Package templates manages multilingual (English 'en' & Kiswahili 'sw') notification
// templates and calculates Kenyan GSM-7 vs UCS-2 SMS segment counts & estimated KES cost.
package templates

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"text/template"
	"time"

	"github.com/villefridus-ii-gitau/kenya-notify/internal/id"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
)

// Registry stores and renders bilingual notification templates.
type Registry struct {
	store store.Store
}

// ErrInvalidTemplate marks a template that failed input validation.
var ErrInvalidTemplate = errors.New("invalid template")

// NewRegistry constructs a template registry backed by st.
func NewRegistry(st store.Store) *Registry {
	return &Registry{store: st}
}

// Upsert creates or updates a multilingual template.
func (r *Registry) Upsert(ctx context.Context, tpl *store.Template) (*store.Template, error) {
	if tpl == nil || tpl.TenantID == "" || strings.TrimSpace(tpl.Code) == "" {
		return nil, fmt.Errorf("%w: tenant_id and template code are required", ErrInvalidTemplate)
	}
	if len(tpl.Bodies) == 0 {
		return nil, fmt.Errorf("%w: at least one locale body (e.g. 'en' or 'sw') is required", ErrInvalidTemplate)
	}
	if tpl.ID == "" {
		tpl.ID = id.New("tpl")
	}
	if tpl.Category == "" {
		tpl.Category = store.CategoryTransactional
	}
	if !tpl.Category.Valid() {
		return nil, fmt.Errorf("%w: unknown template category", ErrInvalidTemplate)
	}
	tpl.Code = strings.TrimSpace(tpl.Code)
	tpl.UpdatedAt = time.Now().UTC()
	if err := r.store.SaveTemplate(ctx, tpl); err != nil {
		return nil, err
	}
	return tpl, nil
}

// Render renders template code in locale ('sw' or 'en', falling back to 'en' then any locale).
func (r *Registry) Render(ctx context.Context, tenantID, code, locale string, vars map[string]any) (subject string, body string, usedLocale string, cat store.Category, err error) {
	tpl, err := r.store.GetTemplate(ctx, tenantID, code)
	if err != nil {
		return "", "", "", "", err
	}
	loc := strings.ToLower(strings.TrimSpace(locale))
	if loc == "" {
		loc = "en"
	}
	bodyTmpl, ok := tpl.Bodies[loc]
	if !ok {
		if fb, okEn := tpl.Bodies["en"]; okEn {
			loc = "en"
			bodyTmpl = fb
		} else {
			for k, v := range tpl.Bodies {
				loc = k
				bodyTmpl = v
				break
			}
		}
	}
	body, err = execTmpl("body", bodyTmpl, vars)
	if err != nil {
		return "", "", "", "", err
	}
	if subjTmpl := tpl.Subjects[loc]; subjTmpl != "" {
		subject, err = execTmpl("subject", subjTmpl, vars)
		if err != nil {
			return "", "", "", "", err
		}
	}
	return subject, body, loc, tpl.Category, nil
}

func execTmpl(name, src string, vars map[string]any) (string, error) {
	t, err := template.New(name).Option("missingkey=zero").Parse(src)
	if err != nil {
		return "", fmt.Errorf("parsing %s template: %w", name, err)
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, vars); err != nil {
		return "", fmt.Errorf("executing %s template: %w", name, err)
	}
	return buf.String(), nil
}

// CalculateSMSSegments computes GSM-7 (160/153) vs UCS-2 (70/67) segment count and estimated KES cost (~KES 0.80/segment).
func CalculateSMSSegments(text string) (segments int, encoding string, estimatedCostKES float64) {
	const gsmBasic = "@£$¥èéùìòÇ\nØø\rÅåΔ_ΦΓΛΩΠΨΣΘΞÆæßÉ !\"#¤%&'()*+,-./0123456789:;<=>?¡ABCDEFGHIJKLMNOPQRSTUVWXYZÄÖÑÜ§¿abcdefghijklmnopqrstuvwxyzäöñüà"
	const gsmExtended = "\f^{}\\[~]|€"
	isGSM7 := true
	septets, units := 0, 0
	gsmParts, unicodeParts := 1, 1
	gsmUsed, unicodeUsed := 0, 0
	for _, r := range text {
		unicodeWidth := 1
		if r > 0xFFFF {
			unicodeWidth = 2
		}
		units += unicodeWidth
		if unicodeUsed+unicodeWidth > 67 {
			unicodeParts++
			unicodeUsed = 0
		}
		unicodeUsed += unicodeWidth

		gsmWidth := 1
		switch {
		case strings.ContainsRune(gsmBasic, r):
		case strings.ContainsRune(gsmExtended, r):
			gsmWidth = 2
		default:
			isGSM7 = false
			continue
		}
		septets += gsmWidth
		if gsmUsed+gsmWidth > 153 {
			gsmParts++
			gsmUsed = 0
		}
		gsmUsed += gsmWidth
	}
	if isGSM7 {
		encoding = "GSM-7"
		if septets <= 160 {
			segments = 1
		} else {
			segments = gsmParts
		}
	} else {
		encoding = "UCS-2"
		if units <= 70 {
			segments = 1
		} else {
			segments = unicodeParts
		}
	}
	return segments, encoding, float64(segments) * 0.80
}

// SeedDefaults installs bilingual English & Swahili healthcare/fintech starter templates.
func (r *Registry) SeedDefaults(ctx context.Context, tenantID string) error {
	defaults := []*store.Template{
		{
			TenantID: tenantID,
			Code:     "otp_verify",
			Category: store.CategoryTransactional,
			Subjects: map[string]string{"en": "Verification Code", "sw": "Nambari ya Uthibitisho"},
			Bodies: map[string]string{
				"en": "Your verification code is {{.code}}. Valid for 10 minutes. Do not share it.",
				"sw": "Nambari yako ya uthibitisho ni {{.code}}. Inatumika kwa dakika 10. Usimpe mtu mwingine.",
			},
		},
		{
			TenantID: tenantID,
			Code:     "appointment_reminder",
			Category: store.CategoryService,
			Subjects: map[string]string{"en": "Home Care Visit Reminder", "sw": "Ukumbusho wa Huduma ya Nyumbani"},
			Bodies: map[string]string{
				"en": "Hello {{.patient_name}}, caregiver {{.caregiver_name}} will arrive on {{.visit_time}}.",
				"sw": "Habari {{.patient_name}}, mlezi {{.caregiver_name}} atafika tarehe {{.visit_time}}.",
			},
		},
		{
			TenantID: tenantID,
			Code:     "payment_receipt",
			Category: store.CategoryTransactional,
			Subjects: map[string]string{"en": "M-Pesa Receipt {{.receipt}}", "sw": "Risiti ya M-Pesa {{.receipt}}"},
			Bodies: map[string]string{
				"en": "Confirmed. Received KES {{.amount}} for {{.reference}}. M-Pesa Ref: {{.receipt}}.",
				"sw": "Imethibitishwa. Tumepokea KES {{.amount}} kwa {{.reference}}. Nambari ya M-Pesa: {{.receipt}}.",
			},
		},
		{
			TenantID: tenantID,
			Code:     "shift_alert",
			Category: store.CategoryTransactional,
			Subjects: map[string]string{"en": "Shift Assigned", "sw": "Zamu Imepangwa"},
			Bodies: map[string]string{
				"en": "Shift {{.shift_id}} confirmed at {{.location}} starting {{.start_time}}.",
				"sw": "Zamu {{.shift_id}} imethibitishwa katika {{.location}} kuanzia {{.start_time}}.",
			},
		},
		{
			TenantID: tenantID,
			Code:     "emergency_escalation",
			Category: store.CategoryEmergency,
			Subjects: map[string]string{"en": "URGENT Escalation Alert", "sw": "TAHADHARI YA DHARURA"},
			Bodies: map[string]string{
				"en": "URGENT: Incident {{.incident_id}} for patient {{.patient_id}}. Immediate response required.",
				"sw": "DHARURA: Tukio {{.incident_id}} kwa mgonjwa {{.patient_id}}. Hatua ya haraka inahitajika.",
			},
		},
	}
	for _, tpl := range defaults {
		if _, err := r.store.GetTemplate(ctx, tenantID, tpl.Code); err == nil {
			continue
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if _, err := r.Upsert(ctx, tpl); err != nil {
			return err
		}
	}
	return nil
}
