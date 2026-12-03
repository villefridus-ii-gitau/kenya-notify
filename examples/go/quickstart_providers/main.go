// Command quickstart_providers shows the shortest setup path: supply the Meta
// WhatsApp API key and pick an SMS and an email provider.
package main

import (
	"context"
	"fmt"
	"log"

	kenyanotify "github.com/villefridus-ii-gitau/kenya-notify"
)

func main() {
	ctx := context.Background()

	// Discover the canonical provider names and their required credentials.
	for _, p := range kenyanotify.AvailableProviders() {
		fmt.Printf("%-16s %-9s needs %v\n", p.Name, p.Channel, p.Requires)
	}

	client, err := kenyanotify.QuickStart(kenyanotify.QuickConfig{
		MetaAPIKey:    "EAAG...",
		PhoneNumberID: "104591827364510",
		SMSProvider:   "mobilesasa", // see also: textsms, statum, mspace, twilio...
		SMSCredentials: map[string]string{
			"api_key": "mbs_...", "sender_id": "ACME",
		},
		EmailProvider: "resend", // see also: sendgrid, zoho_mail, postmark...
		EmailCredentials: map[string]string{
			"api_key": "re_...", "from": "Acme <noreply@acme.co.ke>",
		},
	})
	if err != nil {
		log.Fatal(err) // all configuration problems at once
	}
	defer client.Close()

	msg, err := client.Send(ctx, kenyanotify.SendOptions{
		To: "0712345678", Body: "Your verification code is 123456",
		Channel: kenyanotify.ChannelSMS, Fallback: []kenyanotify.Channel{kenyanotify.ChannelWhatsApp},
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(msg.ID, msg.Status, msg.Provider, msg.FailureReason)
}
