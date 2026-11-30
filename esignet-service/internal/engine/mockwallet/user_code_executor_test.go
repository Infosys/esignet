/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. If a copy of the MPL was not distributed with this
 * file, You can obtain one at https://mozilla.org/MPL/2.0/.
 */

package mockwallet

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/thunder-id/thunderid/pkg/thunderidengine/providers"

	"github.com/mosip/esignet/internal/engine/runtimestores/inmemory"
)

type UserCodeExecutorTestSuite struct {
	suite.Suite
	clock time.Time
	store providers.RuntimeStoreProvider
	exec  *UserCodeExecutor
}

func TestUserCodeExecutorTestSuite(t *testing.T) {
	suite.Run(t, new(UserCodeExecutorTestSuite))
}

func (ts *UserCodeExecutorTestSuite) SetupTest() {
	ts.clock = time.Date(2026, time.November, 19, 10, 0, 0, 0, time.UTC)
	ts.store = inmemory.Initialize("test")
	ts.exec = ts.newExecutor(testConfig())
}

func (ts *UserCodeExecutorTestSuite) newExecutor(cfg Config) *UserCodeExecutor {
	e := NewUserCodeExecutor(ts.store, cfg)
	e.now = func() time.Time { return ts.clock }
	return e
}

// seed stores a request in the given status and returns a node context bound to it with the
// typed code (if any) in UserInputs.
func (ts *UserCodeExecutorTestSuite) seed(status Status, typed string) (*providers.NodeContext, *Request) {
	nowMs := ts.clock.UnixMilli()
	req := &Request{
		ID: "req-1", Status: status, CreatedAt: nowMs, UpdatedAt: nowMs,
		ExpiresAt: ts.clock.Add(2 * time.Minute).UnixMilli(), UserCode: "ABC234", ResponseCode: "rc-1",
		Reported: true,
	}
	ts.Require().NoError(ts.exec.store.Save(context.Background(), req))
	ctx := newNodeContext()
	ctx.RuntimeData[runtimeKeyRequestID] = req.ID
	if typed != "" {
		ctx.UserInputs[UserCodeInput] = typed
	}
	return ctx, req
}

func (ts *UserCodeExecutorTestSuite) execute(ctx *providers.NodeContext) *providers.ExecutorResponse {
	resp, err := ts.exec.Execute(ctx)
	ts.Require().NoError(err)
	ts.Require().NotNil(resp)
	return resp
}

func (ts *UserCodeExecutorTestSuite) stored(id string) *Request {
	req, err := ts.exec.store.Get(context.Background(), id)
	ts.Require().NoError(err)
	return req
}

func (ts *UserCodeExecutorTestSuite) TestNameTypeAndInputs() {
	ts.Equal(UserCodeExecutorName, ts.exec.GetName())
	ts.Equal(providers.ExecutorTypeAuthentication, ts.exec.GetType())
	ts.Equal([]providers.Input{userCodeDefaultInput}, ts.exec.GetDefaultInputs())
	ts.Nil(ts.exec.GetPrerequisites())
	ts.Nil(ts.exec.GetExecutionPolicy(""))
	ts.True(ts.exec.ValidatePrerequisites(nil, nil, nil))
	ts.Equal("", ts.exec.GetUserIDFromContext(nil, nil, nil))
	ts.Len(ts.exec.GetMeta().SupportedProperties, 16)

	ctx := newNodeContext()
	ts.Equal([]providers.Input{userCodeDefaultInput}, ts.exec.GetRequiredInputs(ctx))
	ts.False(ts.exec.HasRequiredInputs(ctx, nil))
	ctx.NodeInputs = []providers.Input{{Identifier: UserCodeInput, Type: providers.InputTypeText, Required: true, Ref: "x"}}
	ts.Equal(ctx.NodeInputs, ts.exec.GetRequiredInputs(ctx))
	ctx.UserInputs[UserCodeInput] = "ABC234"
	ts.True(ts.exec.HasRequiredInputs(ctx, nil))
	ts.False(ts.exec.HasRequiredInputs(nil, nil))
}

func (ts *UserCodeExecutorTestSuite) TestDisabled() {
	cfg := testConfig()
	cfg.Enabled = false
	ts.exec = ts.newExecutor(cfg)

	resp := ts.execute(newNodeContext())

	ts.Equal(providers.ExecFailure, resp.Status)
	ts.Equal(disabledError.Code, resp.Error.Code)
}

func (ts *UserCodeExecutorTestSuite) TestWithoutVerifiedRequestFails() {
	resp := ts.execute(newNodeContext())
	ts.Equal(providers.ExecFailure, resp.Status)
	ts.Equal(noActiveRequestError.Code, resp.Error.Code)

	ctx, _ := ts.seed(StatusReceived, "ABC234")
	resp = ts.execute(ctx)
	ts.Equal(providers.ExecFailure, resp.Status)
	ts.Equal(noActiveRequestError.Code, resp.Error.Code)
}

func (ts *UserCodeExecutorTestSuite) TestMissingCodeAsksForIt() {
	ctx, req := ts.seed(StatusVerified, "")

	resp := ts.execute(ctx)

	ts.Equal(providers.ExecUserInputRequired, resp.Status)
	ts.Nil(resp.Error)
	ts.Equal([]providers.Input{userCodeDefaultInput}, resp.Inputs)
	ts.Equal(strconv.FormatInt(req.ExpiresAt, 10), resp.AdditionalData[DataUserCodeExpiresAt])
	ts.Equal("120", resp.AdditionalData[DataUserCodeValiditySecs])
	ts.Equal("2", resp.AdditionalData[DataUserCodeAttemptsLeft])
	ts.Equal(string(StatusVerified), resp.AdditionalData[DataStatus])
}

func (ts *UserCodeExecutorTestSuite) TestWrongCodeCountsAttemptsThenFails() {
	ctx, req := ts.seed(StatusVerified, "zzzzzz")

	resp := ts.execute(ctx)

	ts.Equal(providers.ExecUserInputRequired, resp.Status)
	ts.Require().NotNil(resp.Error)
	ts.Equal(invalidUserCodeError.Code, resp.Error.Code)
	ts.Equal("1", resp.Error.ErrorDescription.Params["attemptsLeft"])
	ts.Equal("INVALID", resp.AdditionalData[DataUserCodeError])
	ts.Equal("1", resp.AdditionalData[DataUserCodeAttemptsLeft])
	ts.Equal(strconv.FormatInt(req.ExpiresAt, 10), resp.AdditionalData[DataUserCodeExpiresAt])
	ts.NotContains(ctx.UserInputs, UserCodeInput, "the wrong value must not be resubmitted")
	ts.Equal(1, ts.stored(req.ID).UserCodeAttempts)

	ctx.UserInputs[UserCodeInput] = "yyyyyy"
	resp = ts.execute(ctx)

	ts.Equal(providers.ExecFailure, resp.Status)
	ts.Equal(tooManyAttemptsError.Code, resp.Error.Code)
	ts.Equal(StatusFailed, ts.stored(req.ID).Status)
	ts.Empty(ctx.UserInputs[usernameInput])
}

func (ts *UserCodeExecutorTestSuite) TestExpiredCodeFails() {
	ctx, req := ts.seed(StatusVerified, "ABC234")
	ts.clock = ts.clock.Add(2*time.Minute + time.Second)

	resp := ts.execute(ctx)

	ts.Equal(providers.ExecFailure, resp.Status)
	ts.Equal(userCodeExpiredError.Code, resp.Error.Code)
	ts.Equal(StatusFailed, ts.stored(req.ID).Status)
}

func (ts *UserCodeExecutorTestSuite) TestMatchingCodeCompletesAndSeedsCredentials() {
	ctx, req := ts.seed(StatusVerified, " abc234 ")

	resp := ts.execute(ctx)

	ts.Equal(providers.ExecComplete, resp.Status)
	ts.Equal(string(StatusCompleted), resp.AdditionalData[DataStatus])
	ts.Equal("8267411574", ctx.UserInputs[usernameInput])
	ts.Equal("111111", ctx.UserInputs["otp"])
	ts.NotContains(ctx.UserInputs, UserCodeInput)
	ts.NotContains(ctx.RuntimeData, runtimeKeyRequestID)
	ts.Nil(ts.stored(req.ID), "completed request is removed from the store")
	byCode, err := ts.exec.store.GetByResponseCode(context.Background(), req.ResponseCode)
	ts.Require().NoError(err)
	ts.Nil(byCode, "the response-code index is removed too")
}

func (ts *UserCodeExecutorTestSuite) TestNodePropertiesChooseTheCredential() {
	ctx, _ := ts.seed(StatusVerified, "ABC234")
	ctx.NodeProperties = map[string]interface{}{
		"individualId":   "1234567890",
		"credentialType": "password",
		"credential":     "Mosip@123",
	}

	resp := ts.execute(ctx)

	ts.Equal(providers.ExecComplete, resp.Status)
	ts.Equal("1234567890", ctx.UserInputs[usernameInput])
	ts.Equal("Mosip@123", ctx.UserInputs["password"])
	ts.NotContains(ctx.UserInputs, "otp")
}

func (ts *UserCodeExecutorTestSuite) TestMissingIndividualIDFails() {
	cfg := testConfig()
	cfg.IndividualID = ""
	ts.exec = ts.newExecutor(cfg)
	ctx, _ := ts.seed(StatusVerified, "ABC234")

	resp := ts.execute(ctx)

	ts.Equal(providers.ExecFailure, resp.Status)
	ts.Equal(individualIDNotConfiguredError.Code, resp.Error.Code)
	ts.Empty(ctx.UserInputs[usernameInput])
}
