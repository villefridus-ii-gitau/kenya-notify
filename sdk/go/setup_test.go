package sdk_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	sdk "github.com/villefridus-ii-gitau/kenya-notify/sdk/go"
)

func TestSDKQuickStart(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"responses": []any{map[string]any{
			"respose-code": 200, "messageid": "22",
		}}})
	}))
	defer srv.Close()

	c, err := sdk.QuickStart(sdk.QuickConfig{
		MetaAPIKey: "tok", PhoneNumberID: "1",
		SMSProvider: "textsms",
		SMSCredentials: map[string]string{
			"api_key": "k", "partner_id": "p", "endpoint": srv.URL,
		},
	}, sdk.WithRateLimit(5))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	msg, err := c.SendText(context.Background(), "0712345678", "Hi")
	if err != nil || msg.Provider != "textsms" {
		t.Fatalf("sdk quick start: %+v err=%v", msg, err)
	}
	if len(sdk.AvailableProviders()) < 20 {
		t.Fatalf("sdk catalog too small: %d", len(sdk.AvailableProviders()))
	}
}
