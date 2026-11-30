/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. If a copy of the MPL was not distributed with this
 * file, You can obtain one at https://mozilla.org/MPL/2.0/.
 */

// Package mockwallet simulates an OpenID4VP wallet login for local development and UI
// testing. It consists of two flow executors — eSignetMockWalletExecutor, which issues a fake
// presentation request, renders it as QR data for oidc-ui's QR_CODE component and advances
// its status on every poll, and eSignetMockWalletUserCodeExecutor, which checks the one-time
// user code the desktop user types after the phone finished — plus a tiny "mock wallet" web
// page that a phone can open by scanning the QR code to drive the same request by hand, and
// a stand-in for the /openid4vp/user-code endpoint that the phone's "Code Page" calls.
//
// It is NOT an OpenID4VP implementation: no wallet protocol runs and no credential is
// verified. Once the user code matches, the executor hands a pre-configured individual id
// and credential to the flow's regular CredentialsAuthExecutor node, so the rest of the
// login (consent, tokens, userinfo) runs for real against the configured identity provider.
package mockwallet

import (
	"crypto/rand"
	"errors"
	"math/big"
	"time"

	"github.com/thunder-id/thunderid/pkg/thunderidengine/common"
	"github.com/thunder-id/thunderid/pkg/thunderidengine/providers"
)

const (
	// ExecutorName is the QR / polling executor name referenced from flow yaml.
	ExecutorName = "eSignetMockWalletExecutor"
	// UserCodeExecutorName is the user-code verification executor name referenced from flow yaml.
	UserCodeExecutorName = "eSignetMockWalletUserCodeExecutor"

	// storeNamespace isolates mock wallet requests in the shared runtime store.
	storeNamespace providers.RuntimeStoreNamespace = "mock:openid4vp"
	// responseCodeKeyPrefix indexes requests by their response code (Code Page lookups).
	responseCodeKeyPrefix = "rc:"

	// runtimeKeyRequestID carries the active mock request id across polls of one flow session.
	runtimeKeyRequestID = "mockWalletRequestId"

	// usernameInput is the identifier esignet flows use for the individual id (see
	// data/flows/flow-esignet.yaml and internal/engine/mock).
	usernameInput = "username"
	// UserCodeInput is the flow input identifier carrying the typed user code.
	UserCodeInput = "user_code"

	// RoutePrefix is the HTTP path prefix of the mock wallet endpoints.
	RoutePrefix = "/mock-wallet"
	// UserCodeAPIPath stands in for the real OpenID4VP user-code endpoint (mosip/esignet#2563).
	UserCodeAPIPath = "/openid4vp/user-code"
	// CodePagePath is the oidc-ui route that shows the user code on the phone.
	CodePagePath = "/user-code"
	// ResponseCodeParam is the query/fragment parameter carrying the response code.
	ResponseCodeParam = "response_code"
)

// additionalData keys shared with oidc-ui (oidc-ui/src/components/QrCodeComponent/QrCodeModel.tsx
// and UserCodeComponent/UserCodeModel.ts). The first three match what ThunderID's
// OpenID4VPVerifyExecutor emits; the rest are the esignet extensions documented in oidc-ui/README.md.
const (
	DataWalletURI         = "openid4vpWalletUri"
	DataClientID          = "openid4vpClientId"
	DataRequestURI        = "openid4vpRequestUri"
	DataStatus            = "openid4vpStatus"
	DataExpiresAt         = "openid4vpExpiresAt"
	DataPollInterval      = "openid4vpPollInterval"
	DataFailureReason     = "openid4vpFailureReason"
	DataWalletName        = "openid4vpWalletName"
	DataWalletLogoURL     = "openid4vpWalletLogoUrl"
	DataAppDownloadURI    = "openid4vpAppDownloadUri"
	DataUserCodeExpiresAt = "openid4vpUserCodeExpiresAt"
	// DataUserCodeError is set (to "INVALID") when the typed user code did not match, so the
	// USER_CODE renderer can show the "code doesn't match" error (UXD Desktop 17).
	// DataUserCodeAttemptsLeft carries the remaining attempts from the first render on ("n
	// attempts left" pill under the countdown), and DataUserCodeValiditySecs the full lifetime of
	// a code in seconds, which words the expired screen ("a code works for one minute only").
	DataUserCodeError        = "openid4vpUserCodeError"
	DataUserCodeAttemptsLeft = "openid4vpUserCodeAttemptsLeft"
	DataUserCodeValiditySecs = "openid4vpUserCodeValiditySecs"
	userCodeErrorInvalid     = "INVALID"
)

// Status is the lifecycle state of a mock presentation request (mosip/esignet#2563).
type Status string

// Request statuses, in lifecycle order. FAILED and EXPIRED can follow any non-terminal state.
// VERIFIED means the (mock) credential check passed and the desktop is waiting for the user
// code; COMPLETED is reached once that code matched.
const (
	StatusPending   Status = "PENDING"
	StatusStarted   Status = "STARTED"
	StatusReceived  Status = "RECEIVED"
	StatusVerified  Status = "VERIFIED"
	StatusCompleted Status = "COMPLETED"
	StatusFailed    Status = "FAILED"
	StatusExpired   Status = "EXPIRED"
)

// IsTerminal reports whether no further transition is possible from s.
func (s Status) IsTerminal() bool {
	return s == StatusCompleted || s == StatusFailed || s == StatusExpired
}

// successor returns the next status on the automatic timeline. The QR phase ends in
// `final` (VERIFIED on the happy path, FAILED when the mock is configured to fail); COMPLETED
// is only ever set by the user-code executor.
func (s Status) successor(final Status) Status {
	switch s {
	case StatusPending:
		return StatusStarted
	case StatusStarted:
		return StatusReceived
	case StatusReceived:
		return final
	default:
		return s
	}
}

// Event is a wallet-side action applied to a request through the mock wallet page/API.
type Event string

// Events accepted by POST /mock-wallet/{id}/{event}.
const (
	// EventOpen simulates the wallet opening the request (PENDING -> STARTED).
	EventOpen Event = "open"
	// EventShare simulates the wallet submitting a presentation (-> RECEIVED); the executor
	// then moves RECEIVED -> VERIFIED on a later poll.
	EventShare Event = "share"
	// EventReject simulates the user declining in the wallet (-> FAILED).
	EventReject Event = "reject"
	// EventVerify jumps straight to VERIFIED (handy for scripted tests).
	EventVerify Event = "verify"
	// EventExpire marks the request EXPIRED immediately.
	EventExpire Event = "expire"
)

// Request is the persisted state of one mock presentation request. Timestamps are Unix
// milliseconds so they serialize unambiguously and can be handed to the UI as-is.
type Request struct {
	ID        string `json:"id"`
	Status    Status `json:"status"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
	// ExpiresAt bounds the QR phase; once VERIFIED it is reset to bound the user-code phase.
	ExpiresAt int64 `json:"expiresAt"`
	// Manual is set once a wallet-page event has been applied; from then on the automatic
	// timeline no longer moves the request, only events and the post-RECEIVED verification do.
	Manual bool `json:"manual"`
	// Reported is set once a VERIFIED/FAILED/EXPIRED status has been surfaced to the UI. For
	// VERIFIED the next poll completes the QR step; for failures the next submission of the
	// poll action starts a fresh request instead of re-reporting the old one.
	Reported      bool   `json:"reported"`
	FailureReason string `json:"failureReason,omitempty"`
	// UserCode is the one-time code shown on the phone and typed on the desktop.
	UserCode string `json:"userCode"`
	// ResponseCode is what the wallet hands to the phone's Code Page to fetch UserCode.
	ResponseCode string `json:"responseCode"`
	// ClientName is the relying party the login is for, shown on the Code Page.
	ClientName string `json:"clientName,omitempty"`
	// UserCodeAttempts counts wrong codes typed on the desktop.
	UserCodeAttempts int `json:"userCodeAttempts"`
}

// ErrInvalidTransition is returned when an event is not allowed from the request's status.
var ErrInvalidTransition = errors.New("mockwallet: event not allowed in current status")

// Apply transitions the request according to a wallet event. It returns ErrInvalidTransition
// when the event is not valid for the current status; the request is left untouched then.
func (r *Request) Apply(event Event, now time.Time, cfg Config) error {
	if r.Status.IsTerminal() {
		return ErrInvalidTransition
	}
	nowMs := now.UnixMilli()
	switch event {
	case EventOpen:
		if r.Status != StatusPending {
			return ErrInvalidTransition
		}
		r.Status = StatusStarted
	case EventShare:
		if r.Status != StatusPending && r.Status != StatusStarted {
			return ErrInvalidTransition
		}
		r.Status = StatusReceived
	case EventReject:
		if r.Status == StatusVerified {
			return ErrInvalidTransition
		}
		r.Status = StatusFailed
		r.FailureReason = "The request was rejected in the wallet."
	case EventVerify:
		if r.Status == StatusVerified {
			return ErrInvalidTransition
		}
		r.enterVerified(now, cfg)
	case EventExpire:
		r.Status = StatusExpired
	default:
		return ErrInvalidTransition
	}
	r.Manual = true
	r.UpdatedAt = nowMs
	return nil
}

// enterVerified moves the request to VERIFIED and starts the user-code expiry window.
func (r *Request) enterVerified(now time.Time, cfg Config) {
	r.Status = StatusVerified
	r.Reported = false
	r.ExpiresAt = now.Add(cfg.UserCodeExpiry).UnixMilli()
}

// CodeShown reports whether the phone may see the user code (the wallet has responded).
func (r *Request) CodeShown() bool {
	return r.Status == StatusReceived || r.Status == StatusVerified
}

// advance moves the request along its timeline without a wallet event, as the executor does
// on every poll. It returns true when the status changed. Rules:
//
//   - past ExpiresAt a PENDING request becomes EXPIRED and a VERIFIED one FAILED (per
//     mosip/esignet#2563 an expired user code fails the request); a STARTED or RECEIVED
//     request is already with the wallet, so the QR expiry no longer applies to it;
//   - in automatic mode (cfg.AutoAdvance, no manual event yet) the status is a pure function of
//     the time elapsed since creation: one lifecycle step per cfg.StepDelay, ending in VERIFIED
//     (or FAILED when cfg.Outcome says so);
//   - after a manual "share" the server-side part (RECEIVED -> VERIFIED/FAILED) still runs by
//     itself after cfg.StepDelay.
func (r *Request) advance(cfg Config, now time.Time) bool {
	if r.Status.IsTerminal() {
		return false
	}
	nowMs := now.UnixMilli()
	if nowMs >= r.ExpiresAt {
		switch r.Status {
		case StatusPending:
			r.Status = StatusExpired
			r.UpdatedAt = nowMs
			return true
		case StatusVerified:
			r.Status = StatusFailed
			r.FailureReason = "The code expired before it was entered."
			r.UpdatedAt = nowMs
			return true
		}
		// STARTED / RECEIVED: the wallet has the request; it finishes on its own timeline.
	}
	if r.Status == StatusVerified {
		return false
	}

	final := cfg.finalStatus()
	next := r.Status
	switch {
	case r.Manual:
		if r.Status == StatusReceived &&
			time.Duration(nowMs-r.UpdatedAt)*time.Millisecond >= cfg.StepDelay {
			next = r.Status.successor(final)
		}
	case cfg.AutoAdvance:
		steps := int((time.Duration(nowMs-r.CreatedAt) * time.Millisecond) / cfg.StepDelay)
		next = StatusPending
		for i := 0; i < steps && next != StatusVerified && !next.IsTerminal(); i++ {
			next = next.successor(final)
		}
	}

	if next == r.Status {
		return false
	}
	switch next {
	case StatusVerified:
		r.enterVerified(now, cfg)
	case StatusFailed:
		r.Status = StatusFailed
		r.FailureReason = "Mock wallet is configured to fail verification (MOSIP_ESIGNET_MOCK_WALLET_OUTCOME=FAILED)."
	default:
		r.Status = next
	}
	r.UpdatedAt = nowMs
	return true
}

// userCodeAlphabet avoids characters that are easy to confuse when read off a phone.
const userCodeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// newUserCode returns a random code of the given length from userCodeAlphabet.
func newUserCode(length int) (string, error) {
	if length <= 0 {
		length = defaultUserCodeLength
	}
	code := make([]byte, length)
	max := big.NewInt(int64(len(userCodeAlphabet)))
	for i := range code {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		code[i] = userCodeAlphabet[n.Int64()]
	}
	return string(code), nil
}

// disabledError is returned by the executors when the mock wallet is switched off but a flow
// still routes to them, so a misconfigured deployment fails loudly instead of logging someone in.
var disabledError = &common.ServiceError{
	Code: "mock_wallet_disabled",
	Type: common.ClientErrorType,
	Error: common.I18nMessage{
		Key:          "flows.executor.errors.mock_wallet_disabled",
		DefaultValue: "Wallet login is not available",
	},
	ErrorDescription: common.I18nMessage{
		Key:          "flows.executor.errors.mock_wallet_disabled_desc",
		DefaultValue: "The mock wallet executor is disabled (MOSIP_ESIGNET_MOCK_WALLET_ENABLED)",
	},
}

// individualIDNotConfiguredError is returned when a request completes but no identity to log
// in with has been configured.
var individualIDNotConfiguredError = &common.ServiceError{
	Code: "mock_wallet_individual_id_missing",
	Type: common.ClientErrorType,
	Error: common.I18nMessage{
		Key:          "flows.executor.errors.mock_wallet_individual_id_missing",
		DefaultValue: "Wallet login is not configured",
	},
	ErrorDescription: common.I18nMessage{
		Key:          "flows.executor.errors.mock_wallet_individual_id_missing_desc",
		DefaultValue: "Set MOSIP_ESIGNET_MOCK_WALLET_INDIVIDUAL_ID (or the node's individualId property) to the identity the mock wallet logs in",
	},
}

// noActiveRequestError is returned by the user-code executor when the flow session has no
// verified wallet request to check the code against.
var noActiveRequestError = &common.ServiceError{
	Code: "mock_wallet_no_request",
	Type: common.ClientErrorType,
	Error: common.I18nMessage{
		Key:          "flows.executor.errors.mock_wallet_no_request",
		DefaultValue: "No wallet login in progress",
	},
	ErrorDescription: common.I18nMessage{
		Key:          "flows.executor.errors.mock_wallet_no_request_desc",
		DefaultValue: "Scan the QR code with your wallet first, then enter the code shown on your phone",
	},
}

// invalidUserCodeError is returned (with the remaining attempts as a parameter) when the typed
// code does not match; the flow re-prompts for the code.
var invalidUserCodeError = common.ServiceError{
	Code: "mock_wallet_invalid_user_code",
	Type: common.ClientErrorType,
	Error: common.I18nMessage{
		Key:          "flows.executor.errors.invalid_user_code",
		DefaultValue: "Incorrect code",
	},
	ErrorDescription: common.I18nMessage{
		Key:          "flows.executor.errors.invalid_user_code_desc",
		DefaultValue: "Incorrect code, {{param(attemptsLeft)}} attempt(s) left",
	},
}

// tooManyAttemptsError ends the flow after the configured number of wrong codes.
var tooManyAttemptsError = &common.ServiceError{
	Code: "mock_wallet_too_many_attempts",
	Type: common.ClientErrorType,
	Error: common.I18nMessage{
		Key:          "flows.executor.errors.user_code_too_many_attempts",
		DefaultValue: "Too many attempts",
	},
	ErrorDescription: common.I18nMessage{
		Key:          "flows.executor.errors.user_code_too_many_attempts_desc",
		DefaultValue: "The code was entered incorrectly too many times. Start again",
	},
}

// userCodeExpiredError ends the flow when the code was not entered in time.
var userCodeExpiredError = &common.ServiceError{
	Code: "mock_wallet_user_code_expired",
	Type: common.ClientErrorType,
	Error: common.I18nMessage{
		Key:          "flows.executor.errors.user_code_expired",
		DefaultValue: "Code expired",
	},
	ErrorDescription: common.I18nMessage{
		Key:          "flows.executor.errors.user_code_expired_desc",
		DefaultValue: "The code expired before it was entered. Start again",
	},
}
