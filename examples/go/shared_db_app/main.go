package main

import (
	"context"
	stdsql "database/sql"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	kenyanotify "github.com/villefridus-ii-gitau/kenya-notify"
)

func main() {
	if err := run(context.Background()); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	tmp, err := os.MkdirTemp("", "kn-shared-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	hostDB, err := stdsql.Open("sqlite", filepath.Join(tmp, "app.db"))
	if err != nil {
		return err
	}
	defer hostDB.Close()

	_, err = hostDB.ExecContext(ctx, `CREATE TABLE orders (id TEXT PRIMARY KEY);
		INSERT INTO orders (id) VALUES ('example-order');`)
	if err != nil {
		return err
	}

	// Reuse the host pool and run the example with the sandbox transport.
	startup, cancel := context.WithTimeout(ctx, 15*time.Second)
	client, err := kenyanotify.NewContext(startup,
		kenyanotify.WithSharedDB(hostDB),
		kenyanotify.WithTemplates("shop"),
	)
	cancel()
	if err != nil {
		return err
	}
	defer client.Close()

	msg, err := client.Send(ctx, kenyanotify.SendOptions{
		Tenant:         "shop",
		ActorID:        "order-service",
		To:             "0712345678",
		Locale:         "sw",
		Template:       "otp_verify",
		Vars:           map[string]any{"code": "558811"},
		IdempotencyKey: "example-order-otp",
	})
	if err != nil {
		return err
	}

	fmt.Printf("Sandbox message %s status=%s\n", msg.ID, msg.Status)
	if err := client.Close(); err != nil {
		return err
	}
	var order string
	if err := hostDB.QueryRowContext(ctx, "SELECT id FROM orders").Scan(&order); err != nil {
		return err
	}
	fmt.Printf("Host database still available for %s\n", order)
	return nil
}
