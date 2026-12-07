// Package templates manages multilingual (English 'en' & Kiswahili 'sw') notification
// templates and calculates Kenyan GSM-7 vs UCS-2 SMS segment counts & estimated KES cost.
package templates

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sort"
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

// Upsert creates or updates a multilingual template. Tenant, code, category
// and locale keys are normalized (trimmed/lower-cased, common English/Swahili
// spellings mapped to en/sw), and every body/subject is parsed now so a
// broken template fails at save time instead of at send time.
func (r *Registry) Upsert(ctx context.Context, tpl *store.Template) (*store.Template, error) {
	if r == nil || r.store == nil {
		return nil, fmt.Errorf("%w: template registry is not configured (nil store)", ErrInvalidTemplate)
	}
	if tpl == nil {
		return nil, fmt.Errorf("%w: template is required", ErrInvalidTemplate)
	}
	tpl.TenantID = strings.TrimSpace(tpl.TenantID)
	tpl.Code = strings.ToLower(strings.TrimSpace(tpl.Code))
	tpl.ID = strings.TrimSpace(tpl.ID)
	if tpl.TenantID == "" || tpl.Code == "" {
		return nil, fmt.Errorf("%w: tenant_id and template code are required", ErrInvalidTemplate)
	}
	if len(tpl.Code) > 128 {
		return nil, fmt.Errorf("%w: template code must be at most 128 bytes", ErrInvalidTemplate)
	}
	if len(tpl.Bodies) == 0 {
		return nil, fmt.Errorf("%w: at least one locale body (e.g. 'en' or 'sw') is required", ErrInvalidTemplate)
	}
	tpl.Category = store.Category(strings.ToLower(strings.TrimSpace(string(tpl.Category))))
	if tpl.Category == "" {
		tpl.Category = store.CategoryTransactional
	}
	if !tpl.Category.Valid() {
		if hint := suggestCategory(string(tpl.Category)); hint != "" {
			return nil, fmt.Errorf("%w: unknown template category %q (valid: transactional, service, marketing, emergency); did you mean %q?", ErrInvalidTemplate, tpl.Category, hint)
		}
		return nil, fmt.Errorf("%w: unknown template category %q (valid: transactional, service, marketing, emergency)", ErrInvalidTemplate, tpl.Category)
	}
	bodies, err := normalizeLocaleBodies(tpl.Bodies, true)
	if err != nil {
		return nil, err
	}
	tpl.Bodies = bodies
	subjects, err := normalizeLocaleBodies(tpl.Subjects, false)
	if err != nil {
		return nil, err
	}
	tpl.Subjects = subjects
	// Parse now: a template that cannot be parsed must not be stored and
	// then fail (or worse, silently mis-send) at delivery time.
	for loc, src := range tpl.Bodies {
		if _, err := template.New("body").Option("missingkey=error").Parse(src); err != nil {
			return nil, fmt.Errorf("%w: parsing body template for locale %q: %w", ErrInvalidTemplate, loc, err)
		}
	}
	for loc, src := range tpl.Subjects {
		if _, err := template.New("subject").Option("missingkey=error").Parse(src); err != nil {
			return nil, fmt.Errorf("%w: parsing subject template for locale %q: %w", ErrInvalidTemplate, loc, err)
		}
	}
	if tpl.ID == "" {
		tpl.ID = id.New("tpl")
	}
	tpl.UpdatedAt = time.Now().UTC()
	if err := r.store.SaveTemplate(ctx, tpl); err != nil {
		return nil, err
	}
	return tpl, nil
}

// normalizeLocaleKey maps a user-supplied locale spelling to its canonical
// stored key: "EN", "en-US", "en_US" and "english" all become "en";
// "Sw", "sw-KE", "swahili" and "kiswahili" become "sw". Other locales are
// lower-cased and trimmed but otherwise preserved (e.g. "fr").
func normalizeLocaleKey(raw string) string {
	k := strings.ToLower(strings.TrimSpace(raw))
	k = strings.ReplaceAll(k, "_", "-")
	base := k
	if i := strings.Index(k, "-"); i >= 0 {
		base = k[:i]
	}
	switch base {
	case "en", "eng", "english":
		return "en"
	case "sw", "swa", "swahili", "kiswahili":
		return "sw"
	}
	return k
}

func normalizeLocaleBodies(in map[string]string, isBody bool) (map[string]string, error) {
	out := make(map[string]string, len(in))
	for rawKey, src := range in {
		key := normalizeLocaleKey(rawKey)
		if key == "" {
			return nil, fmt.Errorf("%w: locale key must not be empty", ErrInvalidTemplate)
		}
		if isBody && strings.TrimSpace(src) == "" {
			return nil, fmt.Errorf("%w: body for locale %q is empty", ErrInvalidTemplate, rawKey)
		}
		if !isBody && strings.TrimSpace(src) == "" {
			continue // an empty subject locale is treated as absent
		}
		if prev, exists := out[key]; exists && prev != src {
			return nil, fmt.Errorf("%w: locales %q collide after normalization to %q with different text", ErrInvalidTemplate, rawKey, key)
		}
		out[key] = src
	}
	if isBody && len(out) == 0 {
		return nil, fmt.Errorf("%w: at least one non-empty locale body (e.g. 'en' or 'sw') is required", ErrInvalidTemplate)
	}
	return out, nil
}

var validCategories = []string{"transactional", "service", "marketing", "emergency"}

func suggestCategory(v string) string {
	if len(v) > 64 {
		return ""
	}
	best, bestDist := "", 1<<30
	for _, c := range validCategories {
		d := levenshtein(v, c)
		if d < bestDist {
			best, bestDist = c, d
		}
	}
	if bestDist <= 3 {
		return best
	}
	return ""
}

func levenshtein(a, b string) int {
	la, lb := len(a), len(b)
	prev := make([]int, lb+1)
	cur := make([]int, lb+1)
	for j := 0; j <= lb; j++ {
		prev[j] = j
	}
	for i := 1; i <= la; i++ {
		cur[0] = i
		for j := 1; j <= lb; j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = minInt(cur[j-1]+1, minInt(prev[j]+1, prev[j-1]+cost))
		}
		prev, cur = cur, prev
	}
	return prev[lb]
}

func minInt(a, b int) int {
	if b < a {
		return b
	}
	return a
}

// Render renders template code in locale ('sw' or 'en', falling back to 'en' then any locale).
// Locale spellings such as "english", "en-US", "swahili" and "SW" are
// normalized, template codes are matched case-insensitively, and a missing
// template variable is an error rather than a silently sent "<no value>".
func (r *Registry) Render(ctx context.Context, tenantID, code, locale string, vars map[string]any) (subject string, body string, usedLocale string, cat store.Category, err error) {
	if r == nil || r.store == nil {
		return "", "", "", "", fmt.Errorf("%w: template registry is not configured (nil store)", ErrInvalidTemplate)
	}
	tenantID = strings.TrimSpace(tenantID)
	code = strings.TrimSpace(code)
	tpl, err := r.lookup(ctx, tenantID, code)
	if err != nil {
		return "", "", "", "", err
	}
	if tpl == nil {
		return "", "", "", "", fmt.Errorf("%w: template %q not found for tenant %q", store.ErrNotFound, code, tenantID)
	}
	cat = store.Category(strings.ToLower(strings.TrimSpace(string(tpl.Category))))
	if cat == "" {
		cat = store.CategoryTransactional
	}
	if !cat.Valid() {
		return "", "", "", "", fmt.Errorf("%w: template %q has unknown category %q", ErrInvalidTemplate, tpl.Code, tpl.Category)
	}
	bodies := normalizedBodies(tpl.Bodies, true)
	if len(bodies) == 0 {
		return "", "", "", "", fmt.Errorf("%w: template %q has no message bodies", ErrInvalidTemplate, tpl.Code)
	}
	subjects := normalizedBodies(tpl.Subjects, false)
	loc, bodyTmpl := pickLocale(bodies, locale)
	body, err = execTmpl("body", bodyTmpl, vars)
	if err != nil {
		return "", "", "", "", err
	}
	if strings.TrimSpace(body) == "" {
		return "", "", "", "", fmt.Errorf("%w: template %q renders an empty message body", ErrInvalidTemplate, tpl.Code)
	}
	if subjTmpl, ok := subjects[loc]; ok && subjTmpl != "" {
		subject, err = execTmpl("subject", subjTmpl, vars)
		if err != nil {
			return "", "", "", "", err
		}
	} else if subjTmpl, ok := subjects["en"]; ok && subjTmpl != "" && loc != "en" {
		subject, err = execTmpl("subject", subjTmpl, vars)
		if err != nil {
			return "", "", "", "", err
		}
	}
	return subject, body, loc, cat, nil
}

// lookup finds a template by exact code first, then case-insensitively
// (covering codes stored before codes were normalized to lower case).
func (r *Registry) lookup(ctx context.Context, tenantID, code string) (*store.Template, error) {
	tpl, err := r.store.GetTemplate(ctx, tenantID, code)
	if err == nil && tpl != nil {
		return tpl, nil
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	lower := strings.ToLower(code)
	if lower != code {
		tpl, err = r.store.GetTemplate(ctx, tenantID, lower)
		if err == nil && tpl != nil {
			return tpl, nil
		}
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
	}
	list, listErr := r.store.ListTemplates(ctx, tenantID)
	if listErr != nil {
		return nil, store.ErrNotFound
	}
	for _, t := range list {
		if t != nil && strings.EqualFold(strings.TrimSpace(t.Code), code) {
			return t, nil
		}
	}
	return nil, store.ErrNotFound
}

// normalizedBodies re-keys stored bodies through normalizeLocaleKey so
// templates written before normalization (e.g. keyed "EN") still render.
// Keys are visited in sorted order so collisions resolve deterministically.
func normalizedBodies(in map[string]string, body bool) map[string]string {
	out := make(map[string]string, len(in))
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := in[k]
		if !body && strings.TrimSpace(v) == "" {
			continue
		}
		key := normalizeLocaleKey(k)
		if key == "" {
			continue
		}
		if _, exists := out[key]; !exists {
			out[key] = v
		}
	}
	return out
}

func pickLocale(bodies map[string]string, requested string) (string, string) {
	want := normalizeLocaleKey(requested)
	if want == "" {
		want = "en"
	}
	if body, ok := bodies[want]; ok {
		return want, body
	}
	base := want
	if i := strings.Index(want, "-"); i >= 0 {
		base = normalizeLocaleKey(want[:i])
		if body, ok := bodies[base]; ok {
			return base, body
		}
	}
	if body, ok := bodies["en"]; ok {
		return "en", body
	}
	keys := make([]string, 0, len(bodies))
	for k := range bodies {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	k := keys[0]
	return k, bodies[k]
}

func execTmpl(name, src string, vars map[string]any) (string, error) {
	// missingkey=error: a typoed variable name (e.g. "cod" for "code") must
	// fail the send with an actionable error instead of delivering a
	// message containing "<no value>".
	t, err := template.New(name).Option("missingkey=error").Parse(src)
	if err != nil {
		return "", fmt.Errorf("%w: parsing %s template: %w", ErrInvalidTemplate, name, err)
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, vars); err != nil {
		return "", fmt.Errorf("%w: executing %s template: %w", ErrInvalidTemplate, name, err)
	}
	return buf.String(), nil
}

// CalculateSMSSegments computes GSM-7 (160/153) vs UCS-2 (70/67) segment count and estimated KES cost (~KES 0.80/segment).
// Empty text has zero segments and zero estimated cost.
func CalculateSMSSegments(text string) (segments int, encoding string, estimatedCostKES float64) {
	if text == "" {
		return 0, "GSM-7", 0
	}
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
	if r == nil || r.store == nil {
		return fmt.Errorf("%w: template registry is not configured (nil store)", ErrInvalidTemplate)
	}
	tenantID = strings.TrimSpace(tenantID)
	if tenantID == "" {
		tenantID = "default"
	}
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
