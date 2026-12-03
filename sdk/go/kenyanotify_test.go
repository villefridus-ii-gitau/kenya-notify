package sdk_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	sdk "github.com/villefridus-ii-gitau/kenya-notify/sdk/go"
	"github.com/villefridus-ii-gitau/kenya-notify/verify"
)

func TestKenyaNotifyGoSDK(t *testing.T) {
	ctx := context.Background()
	hub, err := sdk.NewHub(sdk.Config{AutoMigrate: true, SeedDefaultTemplates: true, SeedTenantID: "gck"})
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()

	mux := http.NewServeMux()
	if _, err := sdk.Mount(mux, hub, sdk.MountOptions{Prefix: "/api/notify"}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(mux)
	defer srv.Close()

	if _, err := hub.Engine.Send(ctx, sdk.SendRequest{
		TenantID: "gck", Recipient: "bad-phone", Channel: sdk.ChannelSMS, Body: "Test",
	}); !errors.Is(err, sdk.ErrInvalidKenyanPhone) {
		t.Fatalf("expected ErrInvalidKenyanPhone, got %v", err)
	}

	rep, err := sdk.NewVerifier(verify.Options{
		BaseURL: srv.URL + "/api/notify", Hub: hub, TenantID: "sdk-gck",
	}).RunAll(ctx)
	if err != nil || !rep.Passed {
		t.Fatalf("SDK verifier failed: %v\n%s", err, rep.FormatText())
	}
}
