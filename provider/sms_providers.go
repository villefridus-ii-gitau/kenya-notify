package provider

import (
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"github.com/villefridus-ii-gitau/kenya-notify/store"
)

// SMSConfig is the common credential/configuration set for the named SMS
// providers. Providers use only the fields they need:
//
//   - TextSMS: APIKey + PartnerID
//   - Statum: Username + Password (HTTP Basic)
//   - Mobile Sasa: APIKey (Bearer mbs_... token)
//   - MSpace: APIKey + Username
//   - Twilio: Username (Account SID) + Password (Auth Token)
//   - Others: APIKey (Bearer) + SenderID
//
// Endpoint overrides the documented default and is useful for sandbox accounts
// or gateways whose URL is issued per account.
type SMSConfig struct {
	APIKey    string
	PartnerID string
	Username  string
	Password  string
	SenderID  string
	Endpoint  string
	Timeout   time.Duration
}

// defaultSMS fills shared defaults used by all named constructors.
func defaultSMS(name, endpoint string, cfg SMSConfig, format PayloadFormat) GenericSMSConfig {
	if cfg.Endpoint != "" {
		endpoint = cfg.Endpoint
	}
	return GenericSMSConfig{
		Name: name, Endpoint: endpoint, Sender: cfg.SenderID,
		Format: format, Timeout: cfg.Timeout,
	}
}

func requireCredential(name, field, value string) error {
	if strings.TrimSpace(value) == "" {
		return configError(name, store.ChannelSMS, fmt.Sprintf("%s is required", field))
	}
	return nil
}

// NewTextSMS builds the TextSMS (Kenya) REST gateway provider. The upstream
// response uses the misspelled key "respose-code", which is handled here.
func NewTextSMS(cfg SMSConfig) (*GenericSMS, error) {
	const name = "textsms"
	if err := requireCredential(name, "APIKey (apikey)", cfg.APIKey); err != nil {
		return nil, err
	}
	if err := requireCredential(name, "PartnerID", cfg.PartnerID); err != nil {
		return nil, err
	}
	p := defaultSMS(name, "https://sms.textsms.co.ke/api/services/sendsms/", cfg, PayloadJSON)
	p.PhoneFormat = "msisdn"
	p.ToField, p.MessageField = "mobile", "message"
	p.Fields = map[string]any{"apikey": cfg.APIKey, "partnerID": cfg.PartnerID, "pass_type": "plain"}
	if cfg.SenderID != "" {
		p.Fields["shortcode"] = cfg.SenderID
	}
	p.StatusPath = "responses.0.respose-code"
	p.SuccessValues = []string{"200"}
	p.IDPaths = []string{"responses.0.messageid", "messageid"}
	p.FailurePaths = []string{"responses.0.response-description", "response-description", "error"}
	return NewGenericSMS(p)
}

// NewStatumSMS builds the Statum v2 SMS gateway provider (HTTP Basic auth).
func NewStatumSMS(cfg SMSConfig) (*GenericSMS, error) {
	const name = "statum"
	if err := requireCredential(name, "Username (consumer key)", cfg.Username); err != nil {
		return nil, err
	}
	if err := requireCredential(name, "Password (consumer secret)", cfg.Password); err != nil {
		return nil, err
	}
	if err := requireCredential(name, "SenderID", cfg.SenderID); err != nil {
		return nil, err
	}
	p := defaultSMS(name, "https://api.statum.co.ke/api/v2/sms", cfg, PayloadJSON)
	p.Headers = map[string]string{"Authorization": basicAuth(cfg.Username, cfg.Password)}
	p.PhoneFormat = "msisdn"
	p.ToField, p.MessageField, p.SenderField = "phone_number", "message", "sender_id"
	p.StatusPath = "status_code"
	p.SuccessValues = []string{"200"}
	p.IDPaths = []string{"request_id"}
	p.FailurePaths = []string{"description", "error", "message"}
	return NewGenericSMS(p)
}

// NewMobileSasaSMS builds the Mobile Sasa v1 SMS provider.
func NewMobileSasaSMS(cfg SMSConfig) (*GenericSMS, error) {
	const name = "mobilesasa"
	if err := requireCredential(name, "APIKey (mbs_ token)", cfg.APIKey); err != nil {
		return nil, err
	}
	if err := requireCredential(name, "SenderID", cfg.SenderID); err != nil {
		return nil, err
	}
	p := defaultSMS(name, "https://api.mobilesasa.com/v1/send/message", cfg, PayloadJSON)
	p.Headers = map[string]string{"Authorization": "Bearer " + cfg.APIKey}
	p.ToField, p.MessageField, p.SenderField = "phone", "message", "senderID"
	p.StatusPath = "status"
	p.SuccessValues = []string{"true"}
	p.IDPaths = []string{"messageId"}
	p.FailurePaths = []string{"message", "error"}
	return NewGenericSMS(p)
}

// NewMSpaceSMS builds the MSpace bulk SMS REST v2 provider.
func NewMSpaceSMS(cfg SMSConfig) (*GenericSMS, error) {
	const name = "mspace"
	if err := requireCredential(name, "APIKey", cfg.APIKey); err != nil {
		return nil, err
	}
	if err := requireCredential(name, "Username", cfg.Username); err != nil {
		return nil, err
	}
	if err := requireCredential(name, "SenderID", cfg.SenderID); err != nil {
		return nil, err
	}
	p := defaultSMS(name, "https://api.mspace.co.ke/smsapi/v2/sendtext", cfg, PayloadJSON)
	p.Headers = map[string]string{"apikey": cfg.APIKey}
	p.PhoneFormat = "msisdn"
	p.ToField, p.MessageField, p.SenderField = "recipient", "message", "senderId"
	p.Fields = map[string]any{"username": cfg.Username}
	p.StatusPath = "0.status"
	p.SuccessValues = []string{"successful", "success"}
	p.IDPaths = []string{"0.messageId", "messageId", "0.messageid"}
	p.FailurePaths = []string{"0.message", "message", "error"}
	return NewGenericSMS(p)
}

// NewAfricasTalkingSMSV2 is an alias constructor kept for callers that want all
// providers created through the same credential struct. It delegates to the
// original Africa's Talking provider.
func NewAfricasTalkingSMSV2(cfg SMSConfig) (*AfricasTalkingSMS, error) {
	if err := requireCredential("africastalking", "Username", cfg.Username); err != nil {
		return nil, err
	}
	if err := requireCredential("africastalking", "APIKey", cfg.APIKey); err != nil {
		return nil, err
	}
	atCfg := AfricasTalkingConfig{Username: cfg.Username, APIKey: cfg.APIKey, SenderID: cfg.SenderID, Timeout: cfg.Timeout}
	if cfg.Endpoint != "" {
		atCfg.BaseURL = strings.TrimSuffix(cfg.Endpoint, "/version1/messaging")
	}
	return NewAfricasTalkingSMS(atCfg), nil
}

// NewSafaricomSMSV2 creates the direct Safaricom-compatible JSON gateway.
func NewSafaricomSMSV2(cfg SMSConfig) (*SafaricomSMS, error) {
	if err := requireCredential("safaricom_sms", "Endpoint", cfg.Endpoint); err != nil {
		return nil, err
	}
	return NewSafaricomSMS(SafaricomSMSConfig{Endpoint: cfg.Endpoint, Token: cfg.APIKey, SenderID: cfg.SenderID, Timeout: cfg.Timeout}), nil
}

// newBearerGateway builds a provider for gateways whose public contract is a
// standard JSON POST with Bearer auth and to/message/sender fields. The default
// endpoint is a documented template; pass cfg.Endpoint for your account URL.
func newBearerGateway(name, endpoint string, cfg SMSConfig) (*GenericSMS, error) {
	if err := requireCredential(name, "APIKey", cfg.APIKey); err != nil {
		return nil, err
	}
	p := defaultSMS(name, endpoint, cfg, PayloadJSON)
	p.Headers = map[string]string{"Authorization": "Bearer " + cfg.APIKey}
	p.ToField, p.MessageField, p.SenderField = "to", "message", "sender"
	p.SuccessValues = []string{"true", "success", "successful", "ok", "200"}
	p.IDPaths = []string{"messageId", "message_id", "id", "data.id", "responses.0.messageid"}
	return NewGenericSMS(p)
}

// NewHostPinnacleSMS builds the HostPinnacle (CA-licensed Kenya) SMS provider.
func NewHostPinnacleSMS(cfg SMSConfig) (*GenericSMS, error) {
	return newBearerGateway("hostpinnacle", "https://smsportal.hostpinnacle.co.ke/api/sms/send", cfg)
}

// NewHostrahaSMS builds the Hostraha pan-African SMS gateway provider.
func NewHostrahaSMS(cfg SMSConfig) (*GenericSMS, error) {
	return newBearerGateway("hostraha", "https://api.hostraha.co.ke/v1/sms/send", cfg)
}

// NewCelcomAfricaSMS builds the Celcom Africa bulk SMS provider.
func NewCelcomAfricaSMS(cfg SMSConfig) (*GenericSMS, error) {
	return newBearerGateway("celcom", "https://api.celcomafrica.com/v1/sms/send", cfg)
}

// NewTalkSasaSMS builds the TalkSasa bulk SMS provider.
func NewTalkSasaSMS(cfg SMSConfig) (*GenericSMS, error) {
	return newBearerGateway("talksasa", "https://api.talksasa.com/v1/sms/send", cfg)
}

// NewBulkitSMS builds the Bulkit multi-channel messaging provider.
func NewBulkitSMS(cfg SMSConfig) (*GenericSMS, error) {
	return newBearerGateway("bulkit", "https://api.bulkitsms.com/v1/sms/send", cfg)
}

// NewXcobeanSMS builds the Xcobean unified messaging SMS provider.
func NewXcobeanSMS(cfg SMSConfig) (*GenericSMS, error) {
	return newBearerGateway("xcobean", "https://api.xcobean.africa/v1/sms/send", cfg)
}

func basicAuth(user, pass string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
}
