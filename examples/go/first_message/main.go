// Your first Kenya Notify program.
//
// Run it with:  go run ./examples/go/first_message
//
// It uses the built-in sandbox, so you need no API keys and no messages are
// actually delivered. This is the safest place to start learning.
package main

import (
	"context"
	"fmt"
	"log"

	kenyanotify "github.com/villefridus-ii-gitau/kenya-notify"
)

func main() {
	// Step 1: understand a Kenyan phone number.
	// Any of these formats work: 0712345678, +254712345678, 254712345678, 712345678.
	phone, err := kenyanotify.Normalize("0712345678")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Phone: %s (network: %s)\n", phone.E164, phone.Carrier)

	// Step 2: see how many SMS parts a message needs and what it might cost.
	segments, encoding, costKES := kenyanotify.SMSSegments("Habari, karibu!")
	fmt.Printf("SMS: %d part(s), encoding %s, about KES %.2f\n", segments, encoding, costKES)

	// Step 3: send a message. The sandbox pretends to send it and records it.
	// In a real app you would use kenyanotify.QuickStart with your API keys.
	message, err := kenyanotify.Send(context.Background(), "0712345678", "Habari, karibu!")
	if err != nil {
		log.Fatal(err)
	}

	// Step 4: read the result. Status "sent" means the provider accepted it;
	// a delivery report later changes it to "delivered" or "failed".
	fmt.Printf("Message %s: status=%s, provider=%s\n", message.ID, message.Status, message.Provider)
}
