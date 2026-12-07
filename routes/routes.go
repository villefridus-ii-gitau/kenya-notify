// Package routes provides canonical endpoint constants, category discovery, and smart typo suggestions.
package routes

import (
	"fmt"
	"strings"
)

const (
	PathHealth                = "/health"
	PathRoutes                = "/v1/routes"
	PathPhoneNormalize        = "/v1/phone/normalize"
	PathMessages              = "/v1/messages"
	PathMessagesBatch         = "/v1/messages/batch"
	PathMessagesProcessSched  = "/v1/messages/process-scheduled"
	PathTemplates             = "/v1/templates"
	PathTemplatesRender       = "/v1/templates/render"
	PathOptOuts               = "/v1/optouts"
	PathOptOutsCheck          = "/v1/optouts/check"
	PathWebhookAfricasTalking = "/v1/webhooks/africastalking"
	PathWebhookWhatsApp       = "/v1/webhooks/whatsapp"
	PathWebhookGeneric        = "/v1/webhooks/generic"
	PathAudit                 = "/v1/audit"
	PathAuditVerify           = "/v1/audit/verify"
	PathVerifyRun             = "/v1/verify/run"
	PathUI                    = "/ui/"
)

// RouteSpec describes a predefined Kenya Notify API route.
type RouteSpec struct {
	ID          string `json:"id"`
	Category    string `json:"category"`
	Method      string `json:"method"`
	Path        string `json:"path"`
	Description string `json:"description"`
}

var registry = []RouteSpec{
	{ID: "system.health", Category: "system", Method: "GET", Path: PathHealth, Description: "Service liveness"},
	{ID: "system.routes", Category: "system", Method: "GET", Path: PathRoutes, Description: "List predefined routes"},
	{ID: "system.verify", Category: "system", Method: "POST", Path: PathVerifyRun, Description: "Execute an isolated sandbox verification suite"},
	{ID: "phone.normalize", Category: "messages", Method: "POST", Path: PathPhoneNormalize, Description: "Normalize Kenyan MSISDN (+254...) and identify carrier"},
	{ID: "messages.list_or_send", Category: "messages", Method: "GET/POST", Path: PathMessages, Description: "List notifications or dispatch with fallback & DPA/CA checks"},
	{ID: "messages.batch", Category: "messages", Method: "POST", Path: PathMessagesBatch, Description: "Dispatch bulk notifications"},
	{ID: "messages.process_scheduled", Category: "messages", Method: "POST", Path: PathMessagesProcessSched, Description: "Flush due scheduled/quiet-hour deferred messages"},
	{ID: "templates.manage", Category: "templates", Method: "GET/POST", Path: PathTemplates, Description: "List or upsert bilingual (en/sw) templates"},
	{ID: "templates.render", Category: "templates", Method: "POST", Path: PathTemplatesRender, Description: "Preview template rendering and SMS segment/KES estimate"},
	{ID: "optouts.manage", Category: "optouts", Method: "GET/POST", Path: PathOptOuts, Description: "List or record DPA §37 opt-outs (STOP/TOKA)"},
	{ID: "optouts.check", Category: "optouts", Method: "GET", Path: PathOptOutsCheck, Description: "Check whether recipient has an active opt-out"},
	{ID: "webhooks.africastalking", Category: "webhooks", Method: "POST", Path: PathWebhookAfricasTalking, Description: "Ingest Africa's Talking DLR and two-way STOP/TOKA webhooks"},
	{ID: "webhooks.whatsapp", Category: "webhooks", Method: "POST", Path: PathWebhookWhatsApp, Description: "Ingest Meta WhatsApp Cloud webhook (HMAC X-Hub-Signature-256)"},
	{ID: "webhooks.generic", Category: "webhooks", Method: "POST", Path: PathWebhookGeneric, Description: "Ingest generic JSON DLR / inbound reply event"},
	{ID: "audit.list", Category: "audit", Method: "GET", Path: PathAudit, Description: "List redacted audit trail"},
	{ID: "audit.verify", Category: "audit", Method: "GET", Path: PathAuditVerify, Description: "Verify SHA-256 hash chain"},
}

// AllRoutes returns a copy of all predefined routes.
func AllRoutes() []RouteSpec {
	out := make([]RouteSpec, len(registry))
	copy(out, registry)
	return out
}

// ResolvePredefined returns routes matching category ("all" or empty returns all).
func ResolvePredefined(category string) ([]RouteSpec, error) {
	c := strings.ToLower(strings.TrimSpace(category))
	if c == "" || c == "all" {
		return AllRoutes(), nil
	}
	var out []RouteSpec
	for _, r := range registry {
		if r.Category == c {
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		if hint := suggestCategory(c); hint != "" {
			return nil, fmt.Errorf("unknown route category %q; did you mean %q? (available: all, system, messages, templates, optouts, webhooks, audit)", category, hint)
		}
		return nil, fmt.Errorf("unknown route category %q (available: all, system, messages, templates, optouts, webhooks, audit)", category)
	}
	return out, nil
}

// NormalizePrefix cleans a URL mount prefix such as "/api/notify".
func NormalizePrefix(prefix string) string {
	p := strings.TrimSpace(prefix)
	if p == "" || p == "/" {
		return ""
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return strings.TrimRight(p, "/")
}

var routeCategories = []string{"system", "messages", "templates", "optouts", "webhooks", "audit"}

func suggestCategory(v string) string {
	if len(v) > 64 {
		return ""
	}
	best, bestDist := "", 1<<30
	for _, c := range routeCategories {
		if d := levenshtein(v, c); d < bestDist {
			best, bestDist = c, d
		}
	}
	if bestDist <= 2 {
		return best
	}
	return ""
}

// SuggestClosestPath returns the closest route path for typoed URLs.
func SuggestClosestPath(target string, candidates []string) string {
	bestDist := 999
	best := ""
	t := strings.ToLower(target)
	for _, c := range candidates {
		if len(c)-len(t) > 6 || len(t)-len(c) > 6 {
			continue
		}
		d := levenshtein(t, strings.ToLower(c))
		if d < bestDist {
			bestDist = d
			best = c
		}
	}
	if bestDist <= 6 {
		return best
	}
	return ""
}

func levenshtein(a, b string) int {
	la, lb := len(a), len(b)
	dp := make([]int, lb+1)
	for j := 0; j <= lb; j++ {
		dp[j] = j
	}
	for i := 1; i <= la; i++ {
		prev := dp[0]
		dp[0] = i
		for j := 1; j <= lb; j++ {
			cur := dp[j]
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			m := dp[j] + 1
			if dp[j-1]+1 < m {
				m = dp[j-1] + 1
			}
			if prev+cost < m {
				m = prev + cost
			}
			dp[j] = m
			prev = cur
		}
	}
	return dp[lb]
}
