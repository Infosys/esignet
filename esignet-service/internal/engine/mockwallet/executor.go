/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. If a copy of the MPL was not distributed with this
 * file, You can obtain one at https://mozilla.org/MPL/2.0/.
 */

package mockwallet

import (
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/thunder-id/thunderid/pkg/thunderidengine/providers"

	applog "github.com/mosip/esignet/internal/log"
)

// Executor is the eSignetMockWalletExecutor flow executor: the QR / polling half of the mock.
//
// First entry (no active request in RuntimeData) creates a request and returns
// ExecUserInputRequired with the QR data in AdditionalData; the node's onIncomplete prompt
// renders it. Every later entry is a poll from that prompt's QR component: the request is
// advanced (see Request.advance) and re-rendered with its current status. VERIFIED is reported
// once (the UI shows its "verified" screen) and the following poll returns ExecComplete, so the
// flow moves on to the user-code prompt (see UserCodeExecutor). A FAILED or EXPIRED status is
// reported once too; the next submission starts a fresh request.
type Executor struct {
	store *Store
	cfg   Config
	now   func() time.Time
}

var _ providers.Executor = (*Executor)(nil)

// NewExecutor creates the executor on top of the engine's runtime store.
func NewExecutor(rs providers.RuntimeStoreProvider, cfg Config) *Executor {
	return &Executor{store: NewStore(rs), cfg: cfg, now: time.Now}
}

// GetName implements providers.Executor.
func (e *Executor) GetName() string { return ExecutorName }

// GetType implements providers.Executor.
func (e *Executor) GetType() providers.ExecutorType { return providers.ExecutorTypeAuthentication }

// GetDefaultInputs implements providers.Executor.
func (e *Executor) GetDefaultInputs() []providers.Input { return nil }

// GetPrerequisites implements providers.Executor.
func (e *Executor) GetPrerequisites() []providers.Input { return nil }

// GetRequiredInputs implements providers.Executor.
func (e *Executor) GetRequiredInputs(_ *providers.NodeContext) []providers.Input { return nil }

// GetExecutionPolicy implements providers.Executor.
func (e *Executor) GetExecutionPolicy(_ string) *providers.ExecutionPolicy { return nil }

// HasRequiredInputs implements providers.Executor.
func (e *Executor) HasRequiredInputs(_ *providers.NodeContext, _ *providers.ExecutorResponse) bool {
	return true
}

// ValidatePrerequisites implements providers.Executor.
func (e *Executor) ValidatePrerequisites(_ *providers.NodeContext, _ *providers.ExecutorResponse,
	_ providers.AuthnProviderManager) bool {
	return true
}

// GetUserIDFromContext implements providers.Executor.
func (e *Executor) GetUserIDFromContext(_ *providers.NodeContext, _ *providers.ExecutorResponse,
	_ providers.AuthnProviderManager) string {
	return ""
}

// GetMeta implements providers.Executor.
func (e *Executor) GetMeta() *providers.ExecutorMeta {
	return &providers.ExecutorMeta{SupportedProperties: supportedProperties()}
}

func supportedProperties() []providers.ExecutorSupportedProperties {
	return []providers.ExecutorSupportedProperties{
		{Property: propWalletName},
		{Property: propWalletLogoURL},
		{Property: propAppDownloadURI},
		{Property: propIndividualID},
		{Property: propCredentialType},
		{Property: propCredential},
		{Property: propAutoAdvance},
		{Property: propStepDelaySecs},
		{Property: propExpirySecs},
		{Property: propOutcome},
		{Property: propPendingPoll},
		{Property: propActivePoll},
		{Property: propUserCode},
		{Property: propUserCodeLength},
		{Property: propUserCodeMaxAttempts},
		{Property: propUserCodeExpirySecs},
	}
}

// Execute implements providers.Executor.
func (e *Executor) Execute(ctx *providers.NodeContext) (*providers.ExecutorResponse, error) {
	execResp := newResponse(ctx)
	if !e.cfg.Enabled {
		applog.GetLogger().Warn(ctx.Context, "mock wallet executor invoked while disabled")
		execResp.Status = providers.ExecFailure
		execResp.Error = disabledError
		return execResp, nil
	}
	ensureMaps(ctx)

	cfg := e.cfg.withNodeProperties(ctx.NodeProperties)
	now := e.now()
	logger := applog.GetLogger()

	req, err := e.store.Get(ctx.Context, ctx.RuntimeData[runtimeKeyRequestID])
	if err != nil {
		return nil, err
	}
	// Start over when there is no usable request: never started, lost from the store, already
	// completed, or a failure the UI has already shown (the user came back to the step).
	if req == nil || req.Status == StatusCompleted || (req.Status.IsTerminal() && req.Reported) {
		req, err = e.initiate(ctx, cfg, now)
		if err != nil {
			return nil, err
		}
		logger.Info(ctx.Context, "mock wallet request created",
			applog.String("requestId", req.ID), applog.String("walletUri", cfg.walletURI(req.ID)), applog.String("response code", req.ResponseCode))
		e.render(execResp, req, cfg)
		execResp.Status = providers.ExecUserInputRequired
		return execResp, nil
	}

	changed := req.advance(cfg, now)

	switch req.Status {
	case StatusVerified:
		if req.Reported {
			// The UI has shown "verified"; hand over to the user-code prompt.
			execResp.AdditionalData[DataStatus] = string(req.Status)
			execResp.AdditionalData[DataUserCodeExpiresAt] = strconv.FormatInt(req.ExpiresAt, 10)
			execResp.AdditionalData[DataUserCodeValiditySecs] = cfg.userCodeValiditySecs()
			execResp.AdditionalData[DataUserCodeAttemptsLeft] = strconv.Itoa(cfg.UserCodeMaxAttempts - req.UserCodeAttempts)
			execResp.AdditionalData[DataWalletName] = cfg.WalletName
			execResp.RuntimeData[runtimeKeyRequestID] = req.ID
			logger.Info(ctx.Context, "mock wallet request verified; awaiting user code",
				applog.String("requestId", req.ID), applog.String("userCode", req.UserCode))
			execResp.Status = providers.ExecComplete
			return execResp, nil
		}
		req.Reported = true
		changed = true
	case StatusFailed, StatusExpired:
		req.Reported = true
		changed = true
	}

	if changed {
		if err := e.store.Save(ctx.Context, req); err != nil {
			return nil, err
		}
		logger.Debug(ctx.Context, "mock wallet request advanced",
			applog.String("requestId", req.ID), applog.String("status", string(req.Status)))
	}
	e.render(execResp, req, cfg)
	execResp.Status = providers.ExecUserInputRequired
	return execResp, nil
}

// initiate creates and stores a fresh PENDING request bound to this flow session.
func (e *Executor) initiate(ctx *providers.NodeContext, cfg Config, now time.Time) (*Request, error) {
	code, err := cfg.userCode()
	if err != nil {
		return nil, err
	}
	nowMs := now.UnixMilli()
	req := &Request{
		ID:           uuid.NewString(),
		Status:       StatusPending,
		CreatedAt:    nowMs,
		UpdatedAt:    nowMs,
		ExpiresAt:    now.Add(cfg.Expiry).UnixMilli(),
		UserCode:     code,
		ResponseCode: uuid.NewString(),
		ClientName:   ctx.Application.Name,
	}
	if err := e.store.Save(ctx.Context, req); err != nil {
		return nil, err
	}
	ctx.RuntimeData[runtimeKeyRequestID] = req.ID
	return req, nil
}

// render fills the response with the QR / status data the UI's QR_CODE component consumes.
func (e *Executor) render(execResp *providers.ExecutorResponse, req *Request, cfg Config) {
	execResp.RuntimeData[runtimeKeyRequestID] = req.ID
	execResp.AdditionalData[DataWalletURI] = cfg.walletURI(req.ID)
	execResp.AdditionalData[DataRequestURI] = cfg.requestURI(req.ID)
	execResp.AdditionalData[DataClientID] = cfg.ClientID
	execResp.AdditionalData[DataWalletName] = cfg.WalletName
	if cfg.WalletLogoURL != "" {
		execResp.AdditionalData[DataWalletLogoURL] = cfg.WalletLogoURL
	}
	if cfg.AppDownloadURL != "" {
		execResp.AdditionalData[DataAppDownloadURI] = cfg.AppDownloadURL
	}
	execResp.AdditionalData[DataStatus] = string(req.Status)
	execResp.AdditionalData[DataExpiresAt] = strconv.FormatInt(req.ExpiresAt, 10)
	poll := cfg.ActivePollSecs
	if req.Status == StatusPending {
		poll = cfg.PendingPollSecs
	}
	execResp.AdditionalData[DataPollInterval] = strconv.Itoa(poll)
	if req.FailureReason != "" {
		execResp.AdditionalData[DataFailureReason] = req.FailureReason
	}
}

func newResponse(ctx *providers.NodeContext) *providers.ExecutorResponse {
	return &providers.ExecutorResponse{
		AdditionalData: make(map[string]string),
		RuntimeData:    make(map[string]string),
		AuthUser:       ctx.AuthUser,
	}
}

func ensureMaps(ctx *providers.NodeContext) {
	if ctx.RuntimeData == nil {
		ctx.RuntimeData = make(map[string]string)
	}
	if ctx.UserInputs == nil {
		ctx.UserInputs = make(map[string]string)
	}
}
