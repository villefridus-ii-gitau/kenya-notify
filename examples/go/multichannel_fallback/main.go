package main

import (
	"context"
	"fmt"

	"github.com/villefridus-ii-gitau/kenya-notify/provider"
	sdk "github.com/villefridus-ii-gitau/kenya-notify/sdk/go"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
)

func main() {
	wa := provider.NewMockProvider(store.ChannelWhatsApp, "whatsapp_cloud")
	wa.FailNext = 1 // simulate temporary Meta API 5xx outage
	sms := provider.NewMockProvider(store.ChannelSMS, "africastalking")

	hub, err := sdk.NewHub(sdk.Config{
		AutoMigrate:          true,
		SeedDefaultTemplates: true,
		SeedTenantID:         "gck",
		Providers:            []provider.Provider{wa, sms},
	})
	if err != nil {
		panic(err)
	}
	defer hub.Close()

	msg, err := hub.Engine.Send(context.Background(), sdk.SendRequest{
		TenantID:         "gck",
		Recipient:        "0712345678",
		Channel:          sdk.ChannelWhatsApp,
		FallbackChannels: []sdk.Channel{sdk.ChannelSMS},
		Locale:           "sw",
		TemplateCode:     "appointment_reminder",
		Vars:             map[string]any{"patient_name": "Jane", "caregiver_name": "Nurse Grace", "visit_time": "14:00 EAT"},
	})
	if err != nil {
		panic(err)
	}
	fmt.Printf("1. Sent via fallback channel=%s provider=%s attempts=%d\n", msg.ActiveChannel, msg.Provider, len(msg.Attempts))
	fmt.Printf("2. Swahili body (%d segment): %s\n", msg.Segments, msg.Body)
}
