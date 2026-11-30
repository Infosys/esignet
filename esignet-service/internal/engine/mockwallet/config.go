/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. If a copy of the MPL was not distributed with this
 * file, You can obtain one at https://mozilla.org/MPL/2.0/.
 */

package mockwallet

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/mosip/esignet/internal/config"
)

const (
	envEnabled             = "MOSIP_ESIGNET_MOCK_WALLET_ENABLED"
	envPublicURL           = "MOSIP_ESIGNET_MOCK_WALLET_PUBLIC_URL"
	envUIURL               = "MOSIP_ESIGNET_MOCK_WALLET_UI_URL"
	envWalletName          = "MOSIP_ESIGNET_MOCK_WALLET_NAME"
	envWalletLogoURL       = "MOSIP_ESIGNET_MOCK_WALLET_LOGO_URL"
	envAppDownloadURL      = "MOSIP_ESIGNET_MOCK_WALLET_APP_DOWNLOAD_URL"
	envIndividualID        = "MOSIP_ESIGNET_MOCK_WALLET_INDIVIDUAL_ID"
	envCredentialType      = "MOSIP_ESIGNET_MOCK_WALLET_CREDENTIAL_TYPE"
	envCredential          = "MOSIP_ESIGNET_MOCK_WALLET_CREDENTIAL"
	envAutoAdvance         = "MOSIP_ESIGNET_MOCK_WALLET_AUTO_ADVANCE"
	envStepDelaySecs       = "MOSIP_ESIGNET_MOCK_WALLET_STEP_DELAY_SECS"
	envExpirySecs          = "MOSIP_ESIGNET_MOCK_WALLET_EXPIRY_SECS"
	envOutcome             = "MOSIP_ESIGNET_MOCK_WALLET_OUTCOME"
	envPendingPoll         = "MOSIP_ESIGNET_MOCK_WALLET_PENDING_POLL_SECS"
	envActivePoll          = "MOSIP_ESIGNET_MOCK_WALLET_ACTIVE_POLL_SECS"
	envUserCode            = "MOSIP_ESIGNET_MOCK_WALLET_USER_CODE"
	envUserCodeLength      = "MOSIP_ESIGNET_MOCK_WALLET_USER_CODE_LENGTH"
	envUserCodeMaxAttempts = "MOSIP_ESIGNET_MOCK_WALLET_USER_CODE_MAX_ATTEMPTS"
	envUserCodeExpirySecs  = "MOSIP_ESIGNET_MOCK_WALLET_USER_CODE_EXPIRY_SECS"

	// Node property names (flow yaml `properties:`) that override the env defaults per node.
	propWalletName          = "walletName"
	propWalletLogoURL       = "walletLogoUrl"
	propAppDownloadURI      = "appDownloadUri"
	propIndividualID        = "individualId"
	propCredentialType      = "credentialType"
	propCredential          = "credential"
	propAutoAdvance         = "autoAdvance"
	propStepDelaySecs       = "stepDelaySecs"
	propExpirySecs          = "expirySecs"
	propOutcome             = "outcome"
	propPendingPoll         = "pendingPollSecs"
	propActivePoll          = "activePollSecs"
	propUserCode            = "userCode"
	propUserCodeLength      = "userCodeLength"
	propUserCodeMaxAttempts = "userCodeMaxAttempts"
	propUserCodeExpirySecs  = "userCodeExpirySecs"

	mockProviderName = "mock"

	defaultWalletName = "Inji Wallet"
	// defaultIndividualID is the mock-identity-system test identity used by api-test
	// (api-test/data/config/config.mock.json).
	defaultIndividualID   = "8267411574"
	defaultCredentialType = "otp"
	// defaultCredential is mock-identity-system's static OTP.
	defaultCredential          = "111111"
	defaultStepDelay           = 10 * time.Second
	defaultExpiry              = 3 * time.Minute
	defaultPendingPoll         = 5
	defaultActivePoll          = 2
	defaultUserCodeLength      = 6
	defaultUserCodeMaxAttempts = 2
	defaultUserCodeExpiry      = 2 * time.Minute
	defaultGateScheme          = "http"
	defaultGateHostname        = "localhost"
	defaultGatePort            = 3000
	userCodeMinLength          = 4
	userCodeMaxLength          = 8
)

// Config holds the mock wallet settings. Everything is env-driven (MOSIP_ESIGNET_MOCK_WALLET_*)
// and most values can be overridden per flow node through its properties.
type Config struct {
	// Enabled gates the executors and the HTTP endpoints. Defaults to true only when the
	// authn provider is "mock".
	Enabled bool
	// PublicURL is the externally reachable base URL encoded in the QR code; a phone on the
	// same network must be able to open it. Defaults to the server's public URL.
	PublicURL string
	// UIURL is the oidc-ui base URL the mock wallet page links the phone to for the Code Page.
	// Defaults to the gate client (MOSIP_ESIGNET_OIDC_UI_*) settings.
	UIURL string
	// ClientID is reported as openid4vpClientId (the issuer, as the verifier identifier).
	ClientID string
	// WalletName is shown by the UI ("Scan the QR code with <WalletName>").
	WalletName string
	// WalletLogoURL, when set, is drawn in the middle of the QR code by the UI.
	WalletLogoURL string
	// AppDownloadURL, when set, is the store link behind "Don't have <WalletName>? Download now".
	AppDownloadURL string
	// IndividualID is the identity logged in once the user code matched.
	IndividualID string
	// CredentialType is the flow input identifier the credential is handed over as ("otp",
	// "password", ...). It must match the credential input of the CredentialsAuthExecutor node
	// that follows the user-code node in the flow.
	CredentialType string
	// Credential is the value handed over under CredentialType.
	Credential string
	// AutoAdvance makes a request walk its lifecycle by itself (no phone needed).
	AutoAdvance bool
	// StepDelay is the time between automatic lifecycle steps.
	StepDelay time.Duration
	// Expiry is how long a request can be scanned before it expires.
	Expiry time.Duration
	// Outcome is the end of the automatic QR timeline: COMPLETED (reach VERIFIED, default) or FAILED.
	Outcome Status
	// PendingPollSecs / ActivePollSecs are advertised to the UI as openid4vpPollInterval while
	// the request is PENDING, respectively once the wallet has picked it up.
	PendingPollSecs int
	ActivePollSecs  int
	// UserCode, when set, is used for every request instead of a random code (hands-off tests).
	UserCode string
	// UserCodeLength is the length of generated codes (4–8).
	UserCodeLength int
	// UserCodeMaxAttempts is how many wrong codes fail the request (mosip/esignet#2563: 2).
	UserCodeMaxAttempts int
	// UserCodeExpiry bounds the time between VERIFIED and the code being entered.
	UserCodeExpiry time.Duration
}

// LoadConfig reads the mock wallet settings from the environment, deriving defaults from the
// application config.
func LoadConfig(appCfg *config.AppConfig) Config {
	cfg := Config{
		WalletName:          defaultWalletName,
		IndividualID:        defaultIndividualID,
		CredentialType:      defaultCredentialType,
		Credential:          defaultCredential,
		AutoAdvance:         true,
		StepDelay:           defaultStepDelay,
		Expiry:              defaultExpiry,
		Outcome:             StatusCompleted,
		PendingPollSecs:     defaultPendingPoll,
		ActivePollSecs:      defaultActivePoll,
		UserCodeLength:      defaultUserCodeLength,
		UserCodeMaxAttempts: defaultUserCodeMaxAttempts,
		UserCodeExpiry:      defaultUserCodeExpiry,
		UIURL:               fmt.Sprintf("%s://%s:%d", defaultGateScheme, defaultGateHostname, defaultGatePort),
	}
	if appCfg != nil {
		cfg.Enabled = appCfg.Provider == mockProviderName
		cfg.PublicURL = appCfg.Server.PublicURL
		if cfg.PublicURL == "" {
			cfg.PublicURL = appCfg.Issuer
		}
		cfg.ClientID = appCfg.Issuer
		if appCfg.GateClient.Hostname != "" {
			scheme := appCfg.GateClient.Scheme
			if scheme == "" {
				scheme = defaultGateScheme
			}
			cfg.UIURL = scheme + "://" + appCfg.GateClient.Hostname
			if appCfg.GateClient.Port > 0 {
				cfg.UIURL += ":" + strconv.Itoa(appCfg.GateClient.Port)
			}
		}
	}

	cfg.Enabled = envBool(envEnabled, cfg.Enabled)
	cfg.PublicURL = strings.TrimRight(envString(envPublicURL, cfg.PublicURL), "/")
	cfg.UIURL = strings.TrimRight(envString(envUIURL, cfg.UIURL), "/")
	cfg.WalletName = envString(envWalletName, cfg.WalletName)
	cfg.WalletLogoURL = envString(envWalletLogoURL, cfg.WalletLogoURL)
	cfg.AppDownloadURL = envString(envAppDownloadURL, cfg.AppDownloadURL)
	cfg.IndividualID = envString(envIndividualID, cfg.IndividualID)
	cfg.CredentialType = envString(envCredentialType, cfg.CredentialType)
	cfg.Credential = envString(envCredential, cfg.Credential)
	cfg.AutoAdvance = envBool(envAutoAdvance, cfg.AutoAdvance)
	cfg.StepDelay = secondsOr(envString(envStepDelaySecs, ""), cfg.StepDelay)
	cfg.Expiry = secondsOr(envString(envExpirySecs, ""), cfg.Expiry)
	cfg.Outcome = parseOutcome(envString(envOutcome, ""), cfg.Outcome)
	cfg.PendingPollSecs = intOr(envString(envPendingPoll, ""), cfg.PendingPollSecs)
	cfg.ActivePollSecs = intOr(envString(envActivePoll, ""), cfg.ActivePollSecs)
	cfg.UserCode = strings.ToUpper(envString(envUserCode, cfg.UserCode))
	cfg.UserCodeLength = clampInt(intOr(envString(envUserCodeLength, ""), cfg.UserCodeLength), userCodeMinLength, userCodeMaxLength)
	cfg.UserCodeMaxAttempts = intOr(envString(envUserCodeMaxAttempts, ""), cfg.UserCodeMaxAttempts)
	cfg.UserCodeExpiry = secondsOr(envString(envUserCodeExpirySecs, ""), cfg.UserCodeExpiry)
	return cfg
}

// withNodeProperties returns a copy of c with the node's `properties:` applied on top.
func (c Config) withNodeProperties(props map[string]interface{}) Config {
	if len(props) == 0 {
		return c
	}
	c.WalletName = propString(props, propWalletName, c.WalletName)
	c.WalletLogoURL = propString(props, propWalletLogoURL, c.WalletLogoURL)
	c.AppDownloadURL = propString(props, propAppDownloadURI, c.AppDownloadURL)
	c.IndividualID = propString(props, propIndividualID, c.IndividualID)
	c.CredentialType = propString(props, propCredentialType, c.CredentialType)
	c.Credential = propString(props, propCredential, c.Credential)
	c.AutoAdvance = parseBool(propString(props, propAutoAdvance, ""), c.AutoAdvance)
	c.StepDelay = secondsOr(propString(props, propStepDelaySecs, ""), c.StepDelay)
	c.Expiry = secondsOr(propString(props, propExpirySecs, ""), c.Expiry)
	c.Outcome = parseOutcome(propString(props, propOutcome, ""), c.Outcome)
	c.PendingPollSecs = intOr(propString(props, propPendingPoll, ""), c.PendingPollSecs)
	c.ActivePollSecs = intOr(propString(props, propActivePoll, ""), c.ActivePollSecs)
	c.UserCode = strings.ToUpper(propString(props, propUserCode, c.UserCode))
	c.UserCodeLength = clampInt(intOr(propString(props, propUserCodeLength, ""), c.UserCodeLength), userCodeMinLength, userCodeMaxLength)
	c.UserCodeMaxAttempts = intOr(propString(props, propUserCodeMaxAttempts, ""), c.UserCodeMaxAttempts)
	c.UserCodeExpiry = secondsOr(propString(props, propUserCodeExpirySecs, ""), c.UserCodeExpiry)
	return c
}

// userCodeValiditySecs is the user-code lifetime in whole seconds, as published to the UI.
func (c Config) userCodeValiditySecs() string {
	return strconv.Itoa(int(c.UserCodeExpiry / time.Second))
}

// finalStatus is the status the QR phase ends in on the automatic timeline.
func (c Config) finalStatus() Status {
	if c.Outcome == StatusFailed {
		return StatusFailed
	}
	return StatusVerified
}

// walletURI is the URL encoded in the QR code: the mock wallet page for the request.
func (c Config) walletURI(requestID string) string {
	return c.PublicURL + RoutePrefix + "/" + requestID
}

// requestURI is reported as openid4vpRequestUri: the request's JSON status endpoint.
func (c Config) requestURI(requestID string) string {
	return c.walletURI(requestID) + "/status"
}

// codePageURL is the oidc-ui Code Page link for a request, with the response code in the
// fragment as mosip/esignet#2563 specifies.
func (c Config) codePageURL(responseCode string) string {
	return c.UIURL + CodePagePath + "#" + ResponseCodeParam + "=" + responseCode
}

// userCode returns the code for a new request: the configured static one or a random one.
func (c Config) userCode() (string, error) {
	if c.UserCode != "" {
		return c.UserCode, nil
	}
	return newUserCode(c.UserCodeLength)
}

func envString(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	return parseBool(os.Getenv(key), fallback)
}

func parseBool(raw string, fallback bool) bool {
	v, err := strconv.ParseBool(strings.TrimSpace(raw))
	if err != nil {
		return fallback
	}
	return v
}

func secondsOr(raw string, fallback time.Duration) time.Duration {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n <= 0 {
		return fallback
	}
	return time.Duration(n) * time.Second
}

func intOr(raw string, fallback int) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

func clampInt(n, lo, hi int) int {
	if n < lo {
		return lo
	}
	if n > hi {
		return hi
	}
	return n
}

func parseOutcome(raw string, fallback Status) Status {
	switch Status(strings.ToUpper(strings.TrimSpace(raw))) {
	case StatusCompleted, StatusVerified:
		return StatusCompleted
	case StatusFailed:
		return StatusFailed
	default:
		return fallback
	}
}

// propString renders a node property of any scalar yaml type as a string.
func propString(props map[string]interface{}, key, fallback string) string {
	switch v := props[key].(type) {
	case string:
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	case bool:
		return strconv.FormatBool(v)
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case float64:
		return strconv.FormatInt(int64(v), 10)
	}
	return fallback
}
