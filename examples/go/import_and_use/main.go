// Import-and-use example: no configuration, no CLI, no database setup.
package main

import (
	"context"
	"fmt"
	"log"

	kenyanotify "github.com/villefridus-ii-gitau/kenya-notify"
)

func main() {
	ctx := context.Background()

	// Pure functions work immediately.
	p, err := kenyanotify.Normalize("0712345678")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("normalized:", p.E164, p.Carrier)
	fmt.Println("masked:", kenyanotify.Mask(p.E164))
	segments, encoding, cost := kenyanotify.SMSSegments("Habari Kenya")
	fmt.Printf("sms: %d segment(s), %s, ~KES %.2f\n", segments, encoding, cost)

	// A one-line send uses an isolated in-memory client with sandbox providers.
	msg, err := kenyanotify.Send(ctx, "0712345678", "Hello from an imported package")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("sent:", msg.ID, msg.Status)

	// For an app, create a configured client with functional options.
	c, err := kenyanotify.New(kenyanotify.WithTemplates("demo"))
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()

	msg, err = c.Send(ctx, kenyanotify.SendOptions{
		Tenant: "demo", To: "0712345678", Template: "otp_verify",
		Vars: map[string]any{"code": "123456"}, IdempotencyKey: "example-1",
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("template send:", msg.ID, msg.Body)

	ver, err := c.VerifyAudit(ctx, "demo")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("audit chain valid:", ver.Valid, "entries:", ver.EntryCount)
}
