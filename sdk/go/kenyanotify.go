// Package sdk provides the public Go SDK facade for Kenya Notify.
package sdk

import (
	"context"
	"net/http"

	"github.com/villefridus-ii-gitau/kenya-notify/api"
	"github.com/villefridus-ii-gitau/kenya-notify/compliance"
	"github.com/villefridus-ii-gitau/kenya-notify/engine"
	"github.com/villefridus-ii-gitau/kenya-notify/notify"
	"github.com/villefridus-ii-gitau/kenya-notify/phone"
	"github.com/villefridus-ii-gitau/kenya-notify/routes"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
	sqlstore "github.com/villefridus-ii-gitau/kenya-notify/store/sql"
	"github.com/villefridus-ii-gitau/kenya-notify/verify"
)

type Hub = notify.NotifyHub
type Config = notify.Config
type SendRequest = engine.SendRequest
type Channel = store.Channel
type Category = store.Category
type MountOptions = api.MountOptions
type RouteSpec = routes.RouteSpec
type VerifyReport = verify.VerificationReport

const (
	DialectPostgres = sqlstore.DialectPostgres
	DialectMySQL    = sqlstore.DialectMySQL
	DialectSQLite   = sqlstore.DialectSQLite

	ChannelSMS      = store.ChannelSMS
	ChannelWhatsApp = store.ChannelWhatsApp
	ChannelEmail    = store.ChannelEmail
	ChannelPush     = store.ChannelPush
)

var (
	ErrRecipientOptedOut  = compliance.ErrRecipientOptedOut
	ErrQuietHoursBlocked  = compliance.ErrQuietHoursBlocked
	ErrRateLimitExceeded  = compliance.ErrRateLimitExceeded
	ErrInvalidKenyanPhone = phone.ErrInvalidKenyanPhone
)

// NewHub initializes a Kenya Notify hub backed by shared DB, dedicated DB, SplitStore, or memory.
func NewHub(cfg Config) (*Hub, error) { return notify.New(cfg) }

// NewHubContext initializes a Kenya Notify hub using ctx for setup.
func NewHubContext(ctx context.Context, cfg Config) (*Hub, error) {
	return notify.NewContext(ctx, cfg)
}

// Mount attaches Kenya Notify endpoints onto a host *http.ServeMux.
func Mount(mux *http.ServeMux, h *Hub, opts MountOptions) (*api.Server, error) {
	return api.Mount(mux, h, opts)
}

// NewVerifier creates an end-to-end verification runner.
func NewVerifier(opts verify.Options) *verify.Runner { return verify.NewRunner(opts) }
