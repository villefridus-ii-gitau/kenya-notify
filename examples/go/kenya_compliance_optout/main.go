package main

import (
	"context"
	"fmt"
	"time"

	"github.com/villefridus-ii-gitau/kenya-notify/compliance"
	"github.com/villefridus-ii-gitau/kenya-notify/provider"
	sdk "github.com/villefridus-ii-gitau/kenya-notify/sdk/go"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
)

func main() {
	now := time.Date(2026, 11, 24, 22, 15, 0, 0, compliance.EastAfricaTime)
	hub, err := sdk.NewHub(sdk.Config{
		AutoMigrate: true,
		Clock:       func() time.Time { return now },
	})
	if err != nil {
		panic(err)
	}
	defer hub.Close()
	ctx := context.Background()

	// 1. CA promotional quiet hours (22:15 EAT) auto-defers to 07:00 EAT
	sched, err := hub.Engine.Send(ctx, sdk.SendRequest{
		TenantID: "gck", Recipient: "0712345678", Channel: sdk.ChannelSMS,
		Category: store.CategoryMarketing, Body: "Annual wellness check", DeferOnQuietHours: true,
	})
	if err != nil {
		panic(err)
	}
	fmt.Printf("1. Quiet hours deferral -> status=%s scheduled_eat=%s\n", sched.Status, sched.ScheduledFor.In(compliance.EastAfricaTime).Format(time.RFC3339))

	// 2. Inbound Swahili TOKA keyword triggers DPA §37 opt-out
	_, opt, _ := hub.Engine.IngestDeliveryReport(ctx, "gck", &provider.DeliveryReport{
		Provider: "africastalking", Recipient: "+254712345678", InboundText: "TOKA",
	})
	fmt.Printf("2. Recorded DPA §37 opt-out via keyword=%s (id=%s)\n", opt.Keyword, opt.ID)

	// 3. Daytime marketing blocked; emergency escalation still delivered
	now = time.Date(2026, 11, 24, 10, 0, 0, 0, compliance.EastAfricaTime)
	_, blockedErr := hub.Engine.Send(ctx, sdk.SendRequest{
		TenantID: "gck", Recipient: "0712345678", Channel: sdk.ChannelSMS,
		Category: store.CategoryMarketing, Body: "Discount offer",
	})
	fmt.Printf("3. Marketing blocked after opt-out: %v\n", blockedErr)

	emg, emgErr := hub.Engine.Send(ctx, sdk.SendRequest{
		TenantID: "gck", Recipient: "0712345678", Channel: sdk.ChannelSMS,
		Category: store.CategoryEmergency, Body: "URGENT: Critical lab alert",
	})
	fmt.Printf("4. Emergency alert delivered: status=%s err=%v\n", emg.Status, emgErr)
}
