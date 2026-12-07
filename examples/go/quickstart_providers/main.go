// Command quickstart_providers shows the shortest setup path: supply the Meta
// WhatsApp API key and pick an SMS and an email provider.
package main

import (
	"context"
	"fmt"
	"log"
	"strings"

	kenyanotify "github.com/villefridus-ii-gitau/kenya-notify"
)

func main() {
	ctx := context.Background()

	// Discover the canonical provider names and their required credentials.
	for _, p := range kenyanotify.AvailableProviders() {
		fmt.Printf("%-16s %-9s needs %v\n", p.Name, p.Channel, p.Requires)
	}

	// Replace these placeholder values with real credentials to send live
	// messages. As shipped (ending in "...") the program below only
	// validates the configuration shape and stops before any API call,
	// instead of burning a real request on a fake key.
	const (
		metaAPIKey    = "EAAG..."
		smsAPIKey     = "mbs_..."
		emailAPIKey   = "re_..."
		phoneNumberID = "104591827364510"
	)
	placeholder := strings.HasSuffix(metaAPIKey, "...") || strings.HasSuffix(smsAPIKey, "...") || strings.HasSuffix(emailAPIKey, "...")

	client, err := kenyanotify.QuickStart(kenyanotify.QuickConfig{
		MetaAPIKey:    metaAPIKey,
		PhoneNumberID: phoneNumberID,
		SMSProvider:   "mobilesasa", // see also: textsms, statum, mspace, twilio...
		SMSCredentials: map[string]string{
			"api_key": smsAPIKey, "sender_id": "ACME",
		},
		EmailProvider: "resend", // see also: sendgrid, zoho_mail, postmark...
		EmailCredentials: map[string]string{
			"api_key": emailAPIKey, "from": "Acme <noreply@acme.co.ke>",
		},
	})
	if err != nil {
		log.Fatal(err) // all configuration problems at once
	}
	defer client.Close()

	if placeholder {
		fmt.Println("configuration shape OK; skipped live send because placeholder credentials are still in place")
		fmt.Println("replace EAAG.../mbs_.../re_... with real keys to send, or run ./examples/go/first_message for the no-keys sandbox")
		return
	}

	msg, err := client.Send(ctx, kenyanotify.SendOptions{
		To: "0712345678", Body: "Your verification code is 123456",
		Channel: kenyanotify.ChannelSMS, Fallback: []kenyanotify.Channel{kenyanotify.ChannelWhatsApp},
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(msg.ID, msg.Status, msg.Provider, msg.FailureReason)
}
