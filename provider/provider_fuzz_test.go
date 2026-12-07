package provider

import (
	"net/url"
	"testing"
)

// FuzzParseWhatsAppWebhook feeds mutated Meta webhook payloads to the
// parser: it must never panic and must only emit whatsapp_cloud reports
// with timestamps.
func FuzzParseWhatsAppWebhook(f *testing.F) {
	for _, seed := range []string{
		`{"object":"whatsapp_business_account","entry":[{"changes":[{"value":{"statuses":[{"id":"wamid.1","status":"delivered","timestamp":"1700000000","recipient_id":"254712345678"}]}}]}]}`,
		`{"object":"whatsapp_business_account","entry":[{"changes":[{"value":{"messages":[{"from":"254712345678","id":"wamid.2","timestamp":"1700000000","type":"text","text":{"body":"STOP"}}]}}]}]}`,
		`{}`, `[]`, `null`, ``, `{"entry":`,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		reports, err := ParseWhatsAppWebhook(raw)
		if err != nil {
			return
		}
		for _, rep := range reports {
			if rep == nil {
				t.Fatal("nil report emitted")
			}
			if rep.Provider != "whatsapp_cloud" {
				t.Fatalf("unexpected provider %q", rep.Provider)
			}
			if rep.OccurredAt.IsZero() {
				t.Fatalf("report for %q has zero timestamp", rep.ProviderMessageID)
			}
		}
	})
}

// FuzzParseAfricasTalkingWebhook hammers the form parser with mutated
// DLR/inbound payloads (including case-variant keys).
func FuzzParseAfricasTalkingWebhook(f *testing.F) {
	for _, seed := range []string{
		"id=abc&status=delivered&phoneNumber=%2B254712345678",
		"from=%2B254712345678&text=STOP&id=in1",
		"ID=x&Status=FAILED&PhoneNumber=0712345678&failureReason=busy",
		"", "&&&",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		form, err := url.ParseQuery(raw)
		if err != nil {
			form = url.Values{}
		}
		rep := ParseAfricasTalkingWebhook(form)
		if rep == nil || rep.Provider != "africastalking" {
			t.Fatalf("bad report: %+v", rep)
		}
		if rep.OccurredAt.IsZero() {
			t.Fatal("zero timestamp")
		}
	})
}

// FuzzParseTwilioWebhook hammers the Twilio status-callback parser.
func FuzzParseTwilioWebhook(f *testing.F) {
	for _, seed := range []string{
		"MessageSid=SM1&MessageStatus=delivered&To=%2B254712345678",
		"messagesid=SM2&messagestatus=failed&errorcode=30003",
		"", "MessageStatus=",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		form, err := url.ParseQuery(raw)
		if err != nil {
			form = url.Values{}
		}
		rep := ParseTwilioWebhook(form)
		if rep == nil || rep.Provider != "twilio" {
			t.Fatalf("bad report: %+v", rep)
		}
		if rep.OccurredAt.IsZero() {
			t.Fatal("zero timestamp")
		}
	})
}

// FuzzParseJSONWebhook feeds arbitrary JSON to the generic webhook mapper.
func FuzzParseJSONWebhook(f *testing.F) {
	for _, seed := range []string{
		`{"sid":"x1","state":"delivered","to":"0712345678"}`,
		`[{"sid":"x2"}]`, `{}`, `null`, `{"sid":123}`,
	} {
		f.Add([]byte(seed))
	}
	m := WebhookFieldMap{
		IDPath: "sid", StatusPath: "state", RecipientPath: "to", TextPath: "text", FailurePath: "error",
		StatusSuccess: []string{"delivered"}, StatusFailed: []string{"failed"},
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		rep := ParseJSONWebhook("customgw", raw, m)
		if rep == nil || rep.Provider != "customgw" {
			t.Fatalf("bad report: %+v", rep)
		}
		if rep.OccurredAt.IsZero() {
			t.Fatal("zero timestamp")
		}
	})
}

// FuzzDecodeJSONObject hammers the permissive JSON/path helpers behind
// the generic SMS/email gateways with arbitrary bytes.
func FuzzDecodeJSONObject(f *testing.F) {
	for _, seed := range []string{
		`{"a":{"b":[1,2,{"c":"x"}]}}`, `[{"status":"ok"}]`, `"scalar"`, `123`, ``,
	} {
		f.Add([]byte(seed))
	}
	paths := []string{"a.b.2.c", "0.status", "status", "a.b.99.c", "responses.0.messageid", ""}
	f.Fuzz(func(t *testing.T, raw []byte) {
		obj := decodeJSONObject(raw)
		for _, p := range paths {
			_, _ = lookupPath(obj, p)
			_ = firstPath(obj, []string{p})
		}
	})
}

func BenchmarkParseWhatsAppWebhook(b *testing.B) {
	raw := []byte(`{"object":"whatsapp_business_account","entry":[{"changes":[{"value":{"statuses":[{"id":"wamid.1","status":"delivered","timestamp":"1700000000","recipient_id":"254712345678"},{"id":"wamid.2","status":"read","timestamp":"1700000000","recipient_id":"254733445566"}],"messages":[{"from":"254700000000","id":"wamid.3","timestamp":"1700000000","type":"text","text":{"body":"STOP"}}]}}]}]}`)
	b.ReportAllocs()
	for range b.N {
		_, _ = ParseWhatsAppWebhook(raw)
	}
}

func BenchmarkLookupCatalog(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, ok := LookupCatalog("Mobile Sasa"); !ok {
			b.Fatal("expected mobilesasa to resolve")
		}
	}
}

func BenchmarkSuggestProviderName(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = SuggestProviderName("moblesasa")
	}
}
