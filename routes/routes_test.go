package routes

import "testing"

func TestRoutesAndTypoSuggestion(t *testing.T) {
	all, err := ResolvePredefined("all")
	if err != nil || len(all) < 12 {
		t.Fatalf("ResolvePredefined(all): len=%d err=%v", len(all), err)
	}
	if _, err := ResolvePredefined("nonexistent"); err == nil {
		t.Fatalf("expected error on unknown category")
	}
	if sug := SuggestClosestPath("/v1/mesages", []string{PathHealth, PathMessages, PathOptOuts}); sug != PathMessages {
		t.Fatalf("expected suggestion %s, got %q", PathMessages, sug)
	}
	if got := NormalizePrefix(" api/notify/ "); got != "/api/notify" {
		t.Fatalf("NormalizePrefix mismatch: %q", got)
	}
}
