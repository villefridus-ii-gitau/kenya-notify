// Package verify executes end-to-end HTTP and database verification checks
// against Kenya Notify: Kenyan phone normalization, bilingual en/sw rendering,
// idempotent dispatch, DPA §37 opt-out enforcement, inbound STOP/TOKA webhooks,
// audit chain verification, and SQL table discovery.
package verify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"time"

	"github.com/villefridus-ii-gitau/kenya-notify/notify"
	"github.com/villefridus-ii-gitau/kenya-notify/provider"
	"github.com/villefridus-ii-gitau/kenya-notify/routes"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
	sqlstore "github.com/villefridus-ii-gitau/kenya-notify/store/sql"
)

// CheckResult captures a single verification check result.
type CheckResult struct {
	Name    string `json:"name"`
	Passed  bool   `json:"passed"`
	Details string `json:"details,omitempty"`
	Error   string `json:"error,omitempty"`
}

// VerificationReport summarizes end-to-end verification execution.
type VerificationReport struct {
	TenantID  string        `json:"tenant_id"`
	Passed    bool          `json:"passed"`
	Total     int           `json:"total"`
	PassedCnt int           `json:"passed_count"`
	FailedCnt int           `json:"failed_count"`
	StoreInfo string        `json:"store_info"`
	Tables    []string      `json:"tables,omitempty"`
	Checks    []CheckResult `json:"checks"`
}

// FormatText returns a clean terminal-friendly verification report.
func (r *VerificationReport) FormatText() string {
	if r == nil {
		return "=== Kenya Notify Verification [FAIL] (no report) ===\n"
	}
	var sb strings.Builder
	status := "PASS"
	if !r.Passed {
		status = "FAIL"
	}
	fmt.Fprintf(&sb, "=== Kenya Notify Verification [%s] (tenant=%s store=%s) ===\n", status, r.TenantID, r.StoreInfo)
	fmt.Fprintf(&sb, "Checks: %d total (%d passed, %d failed)\n", r.Total, r.PassedCnt, r.FailedCnt)
	if len(r.Tables) > 0 {
		fmt.Fprintf(&sb, "DB Tables (%d): %s\n", len(r.Tables), strings.Join(r.Tables, ", "))
	}
	sb.WriteString("\n")
	for _, c := range r.Checks {
		tag := "PASS"
		if !c.Passed {
			tag = "FAIL"
		}
		fmt.Fprintf(&sb, "[%s] %s", tag, c.Name)
		if c.Details != "" {
			fmt.Fprintf(&sb, " — %s", c.Details)
		}
		sb.WriteByte('\n')
		if c.Error != "" {
			fmt.Fprintf(&sb, "  x ERROR: %s\n", c.Error)
		}
	}
	return sb.String()
}

// Options configures a Runner targeting BaseURL or an in-process http.Handler.
type Options struct {
	BaseURL     string
	Handler     http.Handler
	Hub         *notify.NotifyHub
	TenantID    string
	HTTPClient  *http.Client
	BearerToken string
}

// Runner executes live Kenya Notify HTTP & database checks.
type Runner struct {
	opts Options
}

func NewRunner(opts Options) *Runner {
	if opts.TenantID == "" {
		opts.TenantID = "verify-notify"
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{
			Timeout: 15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	return &Runner{opts: opts}
}

func (r *Runner) RunAll(ctx context.Context) (*VerificationReport, error) {
	if r == nil {
		return nil, fmt.Errorf("verify: runner is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	baseURL := strings.TrimRight(strings.TrimSpace(r.opts.BaseURL), "/")
	if baseURL != "" {
		u, err := url.Parse(baseURL)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return nil, fmt.Errorf("verify: BaseURL %q must be an http(s) URL with a host (e.g. http://localhost:8092)", r.opts.BaseURL)
		}
	}
	remote := baseURL != ""
	if baseURL == "" {
		if r.opts.Handler == nil {
			return nil, fmt.Errorf("verify.Runner requires BaseURL or Handler")
		}
		baseURL = "http://localhost"
	}

	rep := &VerificationReport{TenantID: r.opts.TenantID, Passed: true}
	if r.opts.Hub != nil && r.opts.Hub.Store != nil {
		rep.StoreInfo = r.opts.Hub.Store.DriverInfo()
		if sqlSt, ok := extractSQLStore(r.opts.Hub.Store); ok {
			if tables, err := sqlSt.DiscoverTables(ctx); err == nil {
				rep.Tables = tables
			}
		}
	}

	record := func(name string, err error, details string) {
		cr := CheckResult{Name: name, Passed: err == nil, Details: details}
		if err != nil {
			cr.Error = err.Error()
			rep.Passed = false
			rep.FailedCnt++
		} else {
			rep.PassedCnt++
		}
		rep.Total++
		rep.Checks = append(rep.Checks, cr)
	}

	// 1. Health endpoint
	code, body, err := r.callJSON(ctx, http.MethodGet, baseURL+routes.PathHealth, nil)
	if err == nil && code != 200 {
		err = fmt.Errorf("expected HTTP 200, got %d (%s)", code, string(body))
	}
	record("Health endpoint", err, routes.PathHealth)

	// 2. Smart 404 typo suggestion
	code, body, err = r.callJSON(ctx, http.MethodGet, baseURL+"/v1/mesages", nil)
	if err == nil && (code != 404 || !strings.Contains(string(body), routes.PathMessages)) {
		err = fmt.Errorf("expected 404 suggesting %s, got %d (%s)", routes.PathMessages, code, string(body))
	}
	record("Smart 404 route typo suggestion", err, "/v1/mesages -> "+routes.PathMessages)

	// 3. Kenyan Phone Normalization & Carrier Detection
	code, body, err = r.callJSON(ctx, http.MethodPost, baseURL+routes.PathPhoneNormalize, map[string]any{"phone": "0712345678"})
	if err == nil && (code != 200 || jsonStringField(body, "e164") != "+254712345678" || jsonStringField(body, "carrier") != "safaricom") {
		err = fmt.Errorf("unexpected phone normalization: %d %s", code, string(body))
	}
	record("Kenyan MSISDN normalize & carrier classification", err, "0712345678 -> +254712345678 (safaricom)")

	if remote {
		return rep, nil
	}

	// 4. Upsert + Render Bilingual EN/SW Template
	code, body, err = r.callJSON(ctx, http.MethodPost, baseURL+routes.PathTemplates, map[string]any{
		"tenant_id": r.opts.TenantID,
		"code":      "verify_visit",
		"category":  "service",
		"subjects":  map[string]string{"en": "Visit", "sw": "Ziara"},
		"bodies": map[string]string{
			"en": "Hello {{.name}}, nurse arrives at {{.time}}.",
			"sw": "Habari {{.name}}, muuguzi atafika saa {{.time}}.",
		},
	})
	if err == nil && code != 201 {
		err = fmt.Errorf("template upsert failed: %d %s", code, string(body))
	} else if err == nil {
		code, body, err = r.callJSON(ctx, http.MethodPost, baseURL+routes.PathTemplatesRender, map[string]any{
			"tenant_id": r.opts.TenantID, "code": "verify_visit", "locale": "sw",
			"vars": map[string]any{"name": "Jane", "time": "10:00"},
		})
		if err == nil && (code != 200 || !strings.Contains(jsonStringField(body, "body"), "Habari Jane")) {
			err = fmt.Errorf("sw template render failed: %d %s", code, string(body))
		}
	}
	record("Bilingual en/sw template upsert & render", err, "verify_visit (sw)")

	// 5. Idempotent Dispatch
	idem := fmt.Sprintf("ver-idk-%d", time.Now().UnixNano())
	code, body, err = r.callJSON(ctx, http.MethodPost, baseURL+routes.PathMessages, map[string]any{
		"tenant_id": r.opts.TenantID, "recipient": "0712345678", "channel": "sms",
		"template_code": "verify_visit", "locale": "sw", "vars": map[string]any{"name": "Jane", "time": "10:00"},
		"idempotency_key": idem,
	})
	var msgID string
	if err == nil && code == 201 {
		msgID = jsonStringField(body, "id")
		code2, body2, err2 := r.callJSON(ctx, http.MethodPost, baseURL+routes.PathMessages, map[string]any{
			"tenant_id": r.opts.TenantID, "recipient": "0712345678", "channel": "sms",
			"template_code": "verify_visit", "locale": "sw", "vars": map[string]any{"name": "Jane", "time": "10:00"},
			"idempotency_key": idem,
		})
		if err2 != nil || code2 != 201 || jsonStringField(body2, "id") != msgID {
			err = fmt.Errorf("idempotency mismatch: id1=%s id2=%s code2=%d err=%v", msgID, jsonStringField(body2, "id"), code2, err2)
		}
	} else if err == nil {
		err = fmt.Errorf("send message returned %d: %s", code, string(body))
	}
	record("Idempotent SMS dispatch", err, msgID)

	// 6. Africa's Talking DLR + Inbound TOKA Opt-Out & DPA §37 Enforcement
	form := url.Values{}
	form.Set("from", "+254799001122")
	form.Set("text", "TOKA")
	whCode, whBody, whErr := r.callForm(ctx, baseURL+routes.PathWebhookAfricasTalking+"?tenant_id="+url.QueryEscape(r.opts.TenantID), form)
	if whErr == nil && whCode != 200 {
		whErr = fmt.Errorf("AT webhook failed: %d %s", whCode, string(whBody))
	}
	if whErr == nil {
		// Marketing SMS to +254799001122 MUST now be blocked (422)
		bCode, _, bErr := r.callJSON(ctx, http.MethodPost, baseURL+routes.PathMessages, map[string]any{
			"tenant_id": r.opts.TenantID, "recipient": "0799001122", "channel": "sms",
			"category": "marketing", "body": "Promo offer",
		})
		if bErr != nil || bCode != 422 {
			whErr = fmt.Errorf("expected 422 blocking opted-out marketing message after TOKA, got %d err=%v", bCode, bErr)
		}
	}
	record("DPA §37 inbound TOKA opt-out & marketing block", whErr, "+254799001122 opted out via TOKA")

	// 7. Hash-chained audit log integrity
	code, body, err = r.callJSON(ctx, http.MethodGet, baseURL+routes.PathAuditVerify+"?tenant_id="+url.QueryEscape(r.opts.TenantID), nil)
	if err == nil && (code != 200 || !jsonBoolField(body, "valid")) {
		err = fmt.Errorf("audit verify failed: %d %s", code, string(body))
	}
	record("Hash-chained audit log integrity", err, "SHA-256 chain valid")

	return rep, nil
}

func (r *Runner) callJSON(ctx context.Context, method, endpoint string, payload any) (int, []byte, error) {
	var bodyReader io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bodyReader)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return r.do(req)
}

func (r *Runner) callForm(ctx context.Context, endpoint string, form url.Values) (int, []byte, error) {
	encoded := form.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(encoded))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if r.opts.Hub != nil {
		secret := r.opts.Hub.WebhookSecrets.AfricasTalkingSecret
		req.Header.Set("X-Kenya-Notify-Signature", provider.SignSharedSecret(secret, []byte(encoded)))
	}
	return r.do(req)
}

func (r *Runner) do(req *http.Request) (int, []byte, error) {
	if r.opts.BearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+r.opts.BearerToken)
	}
	if r.opts.BaseURL == "" {
		rec := httptest.NewRecorder()
		req.RequestURI = req.URL.RequestURI()
		r.opts.Handler.ServeHTTP(rec, req)
		return rec.Code, rec.Body.Bytes(), nil
	}
	resp, err := r.opts.HTTPClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	const maxResponse = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if len(raw) > maxResponse {
		return 0, nil, fmt.Errorf("verification response exceeds %d bytes", maxResponse)
	}
	return resp.StatusCode, raw, err
}

func jsonBoolField(body []byte, field string) bool {
	var m map[string]any
	if json.Unmarshal(body, &m) != nil {
		return false
	}
	v, _ := m[field].(bool)
	return v
}

func jsonStringField(body []byte, field string) string {
	var m map[string]any
	if json.Unmarshal(body, &m) != nil {
		return ""
	}
	v, _ := m[field].(string)
	return v
}

func extractSQLStore(st store.Store) (*sqlstore.Store, bool) {
	if s, ok := st.(*sqlstore.Store); ok {
		return s, true
	}
	if sp, ok := st.(*store.SplitStore); ok {
		if s, ok := sp.Primary.(*sqlstore.Store); ok {
			return s, true
		}
	}
	return nil, false
}
