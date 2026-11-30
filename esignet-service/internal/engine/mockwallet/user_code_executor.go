/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. If a copy of the MPL was not distributed with this
 * file, You can obtain one at https://mozilla.org/MPL/2.0/.
 */

package mockwallet

import (
	"strconv"
	"strings"
	"time"

	"github.com/thunder-id/thunderid/pkg/thunderidengine/common"
	"github.com/thunder-id/thunderid/pkg/thunderidengine/providers"

	applog "github.com/mosip/esignet/internal/log"
)

// userCodeDefaultInput is what the executor asks for when the node declares no inputs.
var userCodeDefaultInput = providers.Input{
	Identifier: UserCodeInput,
	Type:       providers.InputTypeText,
	Required:   true,
}

// UserCodeExecutor is the eSignetMockWalletUserCodeExecutor flow executor: the desktop half of
// the mock's user-code step (mosip/esignet#2563, "user code"). It compares the code typed on
// the desktop with the code the phone was shown for the flow session's VERIFIED request.
//
//   - no code yet            → ExecUserInputRequired (the node's onIncomplete prompt asks for it)
//   - wrong code             → attempt counted; ExecUserInputRequired with an error, or
//     ExecFailure once UserCodeMaxAttempts wrong codes were entered
//   - code expired           → ExecFailure
//   - matching code          → request COMPLETED, the configured identity and credential are
//     written to UserInputs for the following CredentialsAuthExecutor node, ExecComplete
type UserCodeExecutor struct {
	store *Store
	cfg   Config
	now   func() time.Time
}

var _ providers.Executor = (*UserCodeExecutor)(nil)

// NewUserCodeExecutor creates the executor on top of the engine's runtime store.
func NewUserCodeExecutor(rs providers.RuntimeStoreProvider, cfg Config) *UserCodeExecutor {
	return &UserCodeExecutor{store: NewStore(rs), cfg: cfg, now: time.Now}
}

// GetName implements providers.Executor.
func (e *UserCodeExecutor) GetName() string { return UserCodeExecutorName }

// GetType implements providers.Executor.
func (e *UserCodeExecutor) GetType() providers.ExecutorType {
	return providers.ExecutorTypeAuthentication
}

// GetDefaultInputs implements providers.Executor.
func (e *UserCodeExecutor) GetDefaultInputs() []providers.Input {
	return []providers.Input{userCodeDefaultInput}
}

// GetPrerequisites implements providers.Executor.
func (e *UserCodeExecutor) GetPrerequisites() []providers.Input { return nil }

// GetRequiredInputs implements providers.Executor.
func (e *UserCodeExecutor) GetRequiredInputs(ctx *providers.NodeContext) []providers.Input {
	if ctx != nil && len(ctx.NodeInputs) > 0 {
		return ctx.NodeInputs
	}
	return e.GetDefaultInputs()
}

// GetExecutionPolicy implements providers.Executor.
func (e *UserCodeExecutor) GetExecutionPolicy(_ string) *providers.ExecutionPolicy { return nil }

// HasRequiredInputs implements providers.Executor.
func (e *UserCodeExecutor) HasRequiredInputs(ctx *providers.NodeContext, _ *providers.ExecutorResponse) bool {
	return ctx != nil && strings.TrimSpace(ctx.UserInputs[UserCodeInput]) != ""
}

// ValidatePrerequisites implements providers.Executor.
func (e *UserCodeExecutor) ValidatePrerequisites(_ *providers.NodeContext, _ *providers.ExecutorResponse,
	_ providers.AuthnProviderManager) bool {
	return true
}

// GetUserIDFromContext implements providers.Executor.
func (e *UserCodeExecutor) GetUserIDFromContext(_ *providers.NodeContext, _ *providers.ExecutorResponse,
	_ providers.AuthnProviderManager) string {
	return ""
}

// GetMeta implements providers.Executor.
func (e *UserCodeExecutor) GetMeta() *providers.ExecutorMeta {
	return &providers.ExecutorMeta{SupportedProperties: supportedProperties()}
}

// Execute implements providers.Executor.
func (e *UserCodeExecutor) Execute(ctx *providers.NodeContext) (*providers.ExecutorResponse, error) {
	execResp := newResponse(ctx)
	if !e.cfg.Enabled {
		applog.GetLogger().Warn(ctx.Context, "mock wallet user-code executor invoked while disabled")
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
	if req == nil || req.Status != StatusVerified {
		logger.Warn(ctx.Context, "mock wallet user code submitted without a verified request")
		execResp.Status = providers.ExecFailure
		execResp.Error = noActiveRequestError
		return execResp, nil
	}
	logger.Debug(ctx.Context, "mock wallet user code expected",
		applog.String("requestId", req.ID), applog.String("userCode", req.UserCode))
	if now.UnixMilli() >= req.ExpiresAt {
		req.Status = StatusFailed
		req.FailureReason = "The code expired before it was entered."
		e.save(ctx, req)
		execResp.Status = providers.ExecFailure
		execResp.Error = userCodeExpiredError
		return execResp, nil
	}

	execResp.AdditionalData[DataUserCodeExpiresAt] = strconv.FormatInt(req.ExpiresAt, 10)
	execResp.AdditionalData[DataUserCodeValiditySecs] = cfg.userCodeValiditySecs()
	execResp.AdditionalData[DataUserCodeAttemptsLeft] = strconv.Itoa(cfg.UserCodeMaxAttempts - req.UserCodeAttempts)
	execResp.AdditionalData[DataStatus] = string(req.Status)
	execResp.AdditionalData[DataWalletName] = cfg.WalletName

	typed := strings.ToUpper(strings.TrimSpace(ctx.UserInputs[UserCodeInput]))
	if typed == "" {
		execResp.Status = providers.ExecUserInputRequired
		execResp.Inputs = e.GetRequiredInputs(ctx)
		return execResp, nil
	}

	if typed != strings.ToUpper(req.UserCode) {
		req.UserCodeAttempts++
		attemptsLeft := cfg.UserCodeMaxAttempts - req.UserCodeAttempts
		// Make the prompt ask again instead of resubmitting the same wrong value.
		delete(ctx.UserInputs, UserCodeInput)
		if attemptsLeft <= 0 {
			req.Status = StatusFailed
			req.FailureReason = "Too many wrong codes."
			e.save(ctx, req)
			logger.Info(ctx.Context, "mock wallet user code attempts exhausted", applog.String("requestId", req.ID))
			execResp.Status = providers.ExecFailure
			execResp.Error = tooManyAttemptsError
			return execResp, nil
		}
		e.save(ctx, req)
		logger.Debug(ctx.Context, "mock wallet user code mismatch",
			applog.String("requestId", req.ID), applog.Int("attemptsLeft", attemptsLeft))
		execResp.Status = providers.ExecUserInputRequired
		execResp.Inputs = e.GetRequiredInputs(ctx)
		execResp.AdditionalData[DataUserCodeError] = userCodeErrorInvalid
		execResp.AdditionalData[DataUserCodeAttemptsLeft] = strconv.Itoa(attemptsLeft)
		execResp.Error = common.CustomServiceError(invalidUserCodeError, common.I18nMessage{
			Key:          invalidUserCodeError.ErrorDescription.Key,
			DefaultValue: invalidUserCodeError.ErrorDescription.DefaultValue,
			Params:       map[string]string{"attemptsLeft": strconv.Itoa(attemptsLeft)},
		})
		return execResp, nil
	}

	if cfg.IndividualID == "" {
		execResp.Status = providers.ExecFailure
		execResp.Error = individualIDNotConfiguredError
		return execResp, nil
	}

	// Hand the pre-configured identity to the following CredentialsAuthExecutor node, which
	// reads its inputs from UserInputs.
	ctx.UserInputs[usernameInput] = cfg.IndividualID
	ctx.UserInputs[cfg.CredentialType] = cfg.Credential
	delete(ctx.UserInputs, UserCodeInput)
	delete(ctx.RuntimeData, runtimeKeyRequestID)
	req.Status = StatusCompleted
	if err := e.store.Delete(ctx.Context, req); err != nil {
		logger.Warn(ctx.Context, "mock wallet request cleanup failed", applog.Error(err))
	}
	logger.Info(ctx.Context, "mock wallet request completed", applog.String("requestId", req.ID))
	execResp.AdditionalData[DataStatus] = string(StatusCompleted)
	execResp.Status = providers.ExecComplete
	return execResp, nil
}

func (e *UserCodeExecutor) save(ctx *providers.NodeContext, req *Request) {
	req.UpdatedAt = e.now().UnixMilli()
	if err := e.store.Save(ctx.Context, req); err != nil {
		applog.GetLogger().Warn(ctx.Context, "mock wallet request save failed", applog.Error(err))
	}
}
