package sdk_test

import (
	"context"
	"fmt"

	sdk "github.com/villefridus-ii-gitau/kenya-notify/sdk/go"
)

func ExampleNewHub() {
	hub, err := sdk.NewHub(sdk.Config{AutoMigrate: true, SeedDefaultTemplates: true, SeedTenantID: "gck"})
	if err != nil {
		panic(err)
	}
	defer hub.Close()

	msg, err := hub.Engine.Send(context.Background(), sdk.SendRequest{
		TenantID:     "gck",
		Recipient:    "0712345678",
		Channel:      sdk.ChannelSMS,
		Locale:       "sw",
		TemplateCode: "otp_verify",
		Vars:         map[string]any{"code": "123456"},
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(msg.NormalizedPhone, msg.Carrier, msg.Status)
	// Output:
	// +254712345678 safaricom sent
}
