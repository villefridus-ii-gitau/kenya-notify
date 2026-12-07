package templates

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/villefridus-ii-gitau/kenya-notify/store"
	"github.com/villefridus-ii-gitau/kenya-notify/store/nosql"
)

// FuzzCalculateSMSSegments asserts segment/cost invariants for arbitrary
// text, including mutated encoding-boundary inputs.
func FuzzCalculateSMSSegments(f *testing.F) {
	for _, seed := range []string{
		"", "Habari", "Hello 😊", strings.Repeat("é", 160), strings.Repeat("€", 80),
		strings.Repeat("x", 500), "tabs\tand\nnewlines\x00nulls",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		segs, enc, cost := CalculateSMSSegments(s)
		if enc != "GSM-7" && enc != "UCS-2" {
			t.Fatalf("encoding %q", enc)
		}
		if s == "" {
			if segs != 0 || cost != 0 {
				t.Fatalf("empty text: segs=%d cost=%v, want 0/0", segs, cost)
			}
			return
		}
		if segs < 1 || segs > utf8.RuneCountInString(s) {
			t.Fatalf("segs=%d out of range for %d runes (enc=%s)", segs, utf8.RuneCountInString(s), enc)
		}
		if diff := cost - float64(segs)*0.80; diff < -1e-9 || diff > 1e-9 {
			t.Fatalf("cost %v inconsistent with %d segments", cost, segs)
		}
	})
}

// FuzzRenderUpsert feeds mutated template bodies through Upsert+Render:
// either rejected cleanly, or rendered without ever leaking "<no value>".
func FuzzRenderUpsert(f *testing.F) {
	for _, seed := range []string{
		"Hello {{.name}}, code {{.code}}", "Habari {{.name}}", "{{.broken}", "plain text",
		"{{if .name}}yes {{.name}}{{end}}", "{{printf \"%s\" .name}}", "",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, body string) {
		ctx := context.Background()
		reg := NewRegistry(nosql.NewMemoryStore())
		tpl := &store.Template{
			TenantID: "fz", Code: "fz_tpl",
			Bodies: map[string]string{"en": body},
		}
		saved, err := reg.Upsert(ctx, tpl)
		if err != nil {
			return // rejected at save time: acceptable and expected for junk
		}
		if saved == nil {
			t.Fatal("upsert returned nil template without error")
		}
		_, rendered, _, _, err := reg.Render(ctx, "fz", "fz_tpl", "en", map[string]any{"name": "Jane", "code": "42"})
		if err != nil {
			return // execution errors (e.g. unknown fields) are fine
		}
		if strings.Contains(rendered, "<no value>") {
			t.Fatalf("missing variable leaked into rendered output from body %q", body)
		}
		if strings.TrimSpace(rendered) == "" {
			t.Fatalf("empty rendered body accepted from %q", body)
		}
	})
}

func BenchmarkCalculateSMSSegments(b *testing.B) {
	s := strings.Repeat("Habari yako, ", 40)
	b.ReportAllocs()
	for range b.N {
		_, _, _ = CalculateSMSSegments(s)
	}
}

func BenchmarkRenderOTP(b *testing.B) {
	ctx := context.Background()
	reg := NewRegistry(nosql.NewMemoryStore())
	if err := reg.SeedDefaults(ctx, "bench"); err != nil {
		b.Fatal(err)
	}
	vars := map[string]any{"code": "482910"}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, _, _, _, err := reg.Render(ctx, "bench", "otp_verify", "sw", vars); err != nil {
			b.Fatal(err)
		}
	}
}
