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

type ExecutorTestSuite struct {
	suite.Suite
	clock time.Time
	store providers.RuntimeStoreProvider
	exec  *Executor
}

func TestExecutorTestSuite(t *testing.T) {
	suite.Run(t, new(ExecutorTestSuite))
}

func testConfig() Config {
	return Config{
		Enabled:             true,
		PublicURL:           "http://esignet.test:8088",
		UIURL:               "http://ui.test:3000",
		ClientID:            "http://esignet.test:8088",
		WalletName:          "Mock Wallet",
		IndividualID:        "8267411574",
		CredentialType:      "otp",
		Credential:          "111111",
		AutoAdvance:         true,
		StepDelay:           10 * time.Second,
		Expiry:              3 * time.Minute,
		Outcome:             StatusCompleted,
		PendingPollSecs:     5,
		ActivePollSecs:      2,
		UserCode:            "ABC234",
		UserCodeLength:      6,
		UserCodeMaxAttempts: 2,
		UserCodeExpiry:      2 * time.Minute,
	}
}

func (ts *ExecutorTestSuite) SetupTest() {
	ts.clock = time.Date(2026, time.November, 19, 10, 0, 0, 0, time.UTC)
	ts.store = inmemory.Initialize("test")
	ts.exec = ts.newExecutor(testConfig())
}

func (ts *ExecutorTestSuite) newExecutor(cfg Config) *Executor {
	e := NewExecutor(ts.store, cfg)
	e.now = func() time.Time { return ts.clock }
	return e
}

func (ts *ExecutorTestSuite) advanceClock(d time.Duration) {
	ts.clock = ts.clock.Add(d)
}

func newNodeContext() *providers.NodeContext {
	return &providers.NodeContext{
		Context:        context.Background(),
		RuntimeData:    map[string]string{},
		UserInputs:     map[string]string{},
		NodeProperties: map[string]interface{}{},
	}
}

// execute runs the executor and fails the test on a transport-level error.
func (ts *ExecutorTestSuite) execute(ctx *providers.NodeContext) *providers.ExecutorResponse {
	resp, err := ts.exec.Execute(ctx)
	ts.Require().NoError(err)
	ts.Require().NotNil(resp)
	return resp
}

func (ts *ExecutorTestSuite) applyEvent(id string, event Event) {
	req, err := ts.exec.store.Get(context.Background(), id)
	ts.Require().NoError(err)
	ts.Require().NotNil(req)
	ts.Require().NoError(req.Apply(event, ts.clock, ts.exec.cfg))
	ts.Require().NoError(ts.exec.store.Save(context.Background(), req))
}

func (ts *ExecutorTestSuite) TestNameAndType() {
	ts.Equal(ExecutorName, ts.exec.GetName())
	ts.Equal(providers.ExecutorTypeAuthentication, ts.exec.GetType())
	ts.Nil(ts.exec.GetDefaultInputs())
	ts.Nil(ts.exec.GetPrerequisites())
	ts.Nil(ts.exec.GetRequiredInputs(nil))
	ts.Nil(ts.exec.GetExecutionPolicy(""))
	ts.True(ts.exec.HasRequiredInputs(nil, nil))
	ts.True(ts.exec.ValidatePrerequisites(nil, nil, nil))
	ts.Equal("", ts.exec.GetUserIDFromContext(nil, nil, nil))
	ts.Len(ts.exec.GetMeta().SupportedProperties, 16)
}

func (ts *ExecutorTestSuite) TestDisabledExecutorFails() {
	cfg := testConfig()
	cfg.Enabled = false
	ts.exec = ts.newExecutor(cfg)

	resp := ts.execute(newNodeContext())

	ts.Equal(providers.ExecFailure, resp.Status)
	ts.Require().NotNil(resp.Error)
	ts.Equal(disabledError.Code, resp.Error.Code)
}

func (ts *ExecutorTestSuite) TestFirstEntryCreatesPendingRequest() {
	cfg := testConfig()
	cfg.WalletLogoURL = "/images/wallet_icon.svg"
	cfg.AppDownloadURL = "https://store.example/inji"
	ts.exec = ts.newExecutor(cfg)
	ctx := newNodeContext()
	ctx.Application.Name = "FynTel Telecom"

	resp := ts.execute(ctx)

	ts.Equal(providers.ExecUserInputRequired, resp.Status)
	id := ctx.RuntimeData[runtimeKeyRequestID]
	ts.Require().NotEmpty(id)
	ts.Equal(id, resp.RuntimeData[runtimeKeyRequestID])
	ts.Equal("http://esignet.test:8088/mock-wallet/"+id, resp.AdditionalData[DataWalletURI])
	ts.Equal("http://esignet.test:8088/mock-wallet/"+id+"/status", resp.AdditionalData[DataRequestURI])
	ts.Equal("http://esignet.test:8088", resp.AdditionalData[DataClientID])
	ts.Equal("Mock Wallet", resp.AdditionalData[DataWalletName])
	ts.Equal("/images/wallet_icon.svg", resp.AdditionalData[DataWalletLogoURL])
	ts.Equal("https://store.example/inji", resp.AdditionalData[DataAppDownloadURI])
	ts.Equal(string(StatusPending), resp.AdditionalData[DataStatus])
	created, err := ts.exec.store.Get(context.Background(), id)
	ts.Require().NoError(err)
	ts.Require().NotNil(created)
	ts.Equal("FynTel Telecom", created.ClientName, "the relying party name is kept for the Code Page")
	ts.Equal("5", resp.AdditionalData[DataPollInterval])
	ts.Equal(strconv.FormatInt(ts.clock.Add(3*time.Minute).UnixMilli(), 10), resp.AdditionalData[DataExpiresAt])
	ts.NotContains(resp.AdditionalData, DataFailureReason)

	stored, err := ts.exec.store.Get(context.Background(), id)
	ts.Require().NoError(err)
	ts.Require().NotNil(stored)
	ts.Equal(StatusPending, stored.Status)
	ts.Equal("ABC234", stored.UserCode)
	ts.NotEmpty(stored.ResponseCode)
	ts.False(stored.Manual)

	byCode, err := ts.exec.store.GetByResponseCode(context.Background(), stored.ResponseCode)
	ts.Require().NoError(err)
	ts.Require().NotNil(byCode)
	ts.Equal(id, byCode.ID)
}

func (ts *ExecutorTestSuite) TestRandomUserCodeWhenNoneConfigured() {
	cfg := testConfig()
	cfg.UserCode = ""
	cfg.UserCodeLength = 8
	ts.exec = ts.newExecutor(cfg)
	ctx := newNodeContext()
	ts.execute(ctx)

	stored, err := ts.exec.store.Get(context.Background(), ctx.RuntimeData[runtimeKeyRequestID])
	ts.Require().NoError(err)
	ts.Len(stored.UserCode, 8)
}

func (ts *ExecutorTestSuite) TestAutomaticTimelineReportsVerifiedThenCompletes() {
	ctx := newNodeContext()
	ts.execute(ctx)
	id := ctx.RuntimeData[runtimeKeyRequestID]

	expectations := []struct {
		after  time.Duration
		status Status
		poll   string
	}{
		{1 * time.Second, StatusPending, "5"},
		{10 * time.Second, StatusStarted, "2"},
		{20 * time.Second, StatusReceived, "2"},
		{30 * time.Second, StatusVerified, "2"},
	}
	start := ts.clock
	for _, want := range expectations {
		ts.clock = start.Add(want.after)
		resp := ts.execute(ctx)
		ts.Equal(providers.ExecUserInputRequired, resp.Status, "at +%s", want.after)
		ts.Equal(string(want.status), resp.AdditionalData[DataStatus], "at +%s", want.after)
		ts.Equal(want.poll, resp.AdditionalData[DataPollInterval], "at +%s", want.after)
		ts.Equal(id, ctx.RuntimeData[runtimeKeyRequestID], "request must not change while polling")
		ts.Equal("http://esignet.test:8088/mock-wallet/"+id, resp.AdditionalData[DataWalletURI])
	}

	// The UI has shown "verified"; the next poll hands over to the user-code prompt.
	ts.clock = start.Add(32 * time.Second)
	resp := ts.execute(ctx)

	ts.Equal(providers.ExecComplete, resp.Status)
	ts.Equal(string(StatusVerified), resp.AdditionalData[DataStatus])
	ts.Equal(strconv.FormatInt(start.Add(30*time.Second).Add(2*time.Minute).UnixMilli(), 10),
		resp.AdditionalData[DataUserCodeExpiresAt], "the user-code window starts when VERIFIED was reached")
	ts.Equal("120", resp.AdditionalData[DataUserCodeValiditySecs])
	ts.Equal("2", resp.AdditionalData[DataUserCodeAttemptsLeft], "attempts left are published from the start")
	ts.Equal(id, ctx.RuntimeData[runtimeKeyRequestID], "the user-code executor needs the request")
	ts.Empty(ctx.UserInputs, "no credentials are seeded before the user code matched")
	stored, err := ts.exec.store.Get(context.Background(), id)
	ts.Require().NoError(err)
	ts.Require().NotNil(stored)
	ts.Equal(StatusVerified, stored.Status)
	ts.True(stored.Reported)
}

func (ts *ExecutorTestSuite) TestFailedOutcomeIsReportedOnceThenRestarts() {
	cfg := testConfig()
	cfg.Outcome = StatusFailed
	ts.exec = ts.newExecutor(cfg)
	ctx := newNodeContext()
	ts.execute(ctx)
	first := ctx.RuntimeData[runtimeKeyRequestID]

	ts.advanceClock(30 * time.Second)
	resp := ts.execute(ctx)

	ts.Equal(providers.ExecUserInputRequired, resp.Status)
	ts.Equal(string(StatusFailed), resp.AdditionalData[DataStatus])
	ts.Contains(resp.AdditionalData[DataFailureReason], "configured to fail")
	ts.Equal(first, ctx.RuntimeData[runtimeKeyRequestID])

	// The UI stops polling on FAILED; the next submission is the user coming back to the step.
	ts.advanceClock(time.Second)
	resp = ts.execute(ctx)

	ts.Equal(providers.ExecUserInputRequired, resp.Status)
	ts.Equal(string(StatusPending), resp.AdditionalData[DataStatus])
	ts.NotEqual(first, ctx.RuntimeData[runtimeKeyRequestID])
	ts.NotContains(resp.AdditionalData, DataFailureReason)
}

func (ts *ExecutorTestSuite) TestExpiredRequestIsReportedThenRefreshed() {
	cfg := testConfig()
	cfg.AutoAdvance = false
	ts.exec = ts.newExecutor(cfg)
	ctx := newNodeContext()
	ts.execute(ctx)
	first := ctx.RuntimeData[runtimeKeyRequestID]

	ts.advanceClock(2 * time.Minute)
	resp := ts.execute(ctx)
	ts.Equal(string(StatusPending), resp.AdditionalData[DataStatus], "no auto-advance: still pending before expiry")

	ts.advanceClock(time.Minute + time.Second)
	resp = ts.execute(ctx)
	ts.Equal(providers.ExecUserInputRequired, resp.Status)
	ts.Equal(string(StatusExpired), resp.AdditionalData[DataStatus])

	resp = ts.execute(ctx)
	ts.Equal(string(StatusPending), resp.AdditionalData[DataStatus])
	ts.NotEqual(first, ctx.RuntimeData[runtimeKeyRequestID])
}

func (ts *ExecutorTestSuite) TestWalletEventsOverrideTheAutomaticTimeline() {
	ctx := newNodeContext()
	ts.execute(ctx)
	id := ctx.RuntimeData[runtimeKeyRequestID]

	ts.advanceClock(2 * time.Second)
	ts.applyEvent(id, EventOpen)
	resp := ts.execute(ctx)
	ts.Equal(string(StatusStarted), resp.AdditionalData[DataStatus])

	// Far past where the automatic timeline would have finished: a manual request waits.
	ts.advanceClock(60 * time.Second)
	resp = ts.execute(ctx)
	ts.Equal(string(StatusStarted), resp.AdditionalData[DataStatus])

	ts.applyEvent(id, EventShare)
	resp = ts.execute(ctx)
	ts.Equal(string(StatusReceived), resp.AdditionalData[DataStatus])

	// Server-side verification then proceeds after StepDelay from the share.
	ts.advanceClock(9 * time.Second)
	resp = ts.execute(ctx)
	ts.Equal(string(StatusReceived), resp.AdditionalData[DataStatus])
	ts.advanceClock(time.Second)
	resp = ts.execute(ctx)
	ts.Equal(providers.ExecUserInputRequired, resp.Status)
	ts.Equal(string(StatusVerified), resp.AdditionalData[DataStatus])
	resp = ts.execute(ctx)
	ts.Equal(providers.ExecComplete, resp.Status)
}

func (ts *ExecutorTestSuite) TestRejectEventFailsTheRequest() {
	ctx := newNodeContext()
	ts.execute(ctx)
	ts.applyEvent(ctx.RuntimeData[runtimeKeyRequestID], EventReject)

	resp := ts.execute(ctx)

	ts.Equal(providers.ExecUserInputRequired, resp.Status)
	ts.Equal(string(StatusFailed), resp.AdditionalData[DataStatus])
	ts.Contains(resp.AdditionalData[DataFailureReason], "rejected")
}

func (ts *ExecutorTestSuite) TestVerifyEventShortCircuits() {
	ctx := newNodeContext()
	ts.execute(ctx)
	ts.applyEvent(ctx.RuntimeData[runtimeKeyRequestID], EventVerify)

	resp := ts.execute(ctx)
	ts.Equal(providers.ExecUserInputRequired, resp.Status)
	ts.Equal(string(StatusVerified), resp.AdditionalData[DataStatus])

	resp = ts.execute(ctx)
	ts.Equal(providers.ExecComplete, resp.Status)
}

func (ts *ExecutorTestSuite) TestNodePropertiesOverrideConfig() {
	ctx := newNodeContext()
	ctx.NodeProperties = map[string]interface{}{
		"walletName":      "Inji",
		"walletLogoUrl":   "/inji.png",
		"appDownloadUri":  "https://store.example/inji",
		"stepDelaySecs":   float64(1), // yaml numbers may arrive as float64 after a JSON round trip
		"pendingPollSecs": 7,
		"activePollSecs":  "1",
		"userCode":        "zz99zz",
	}

	resp := ts.execute(ctx)
	ts.Equal("Inji", resp.AdditionalData[DataWalletName])
	ts.Equal("/inji.png", resp.AdditionalData[DataWalletLogoURL])
	ts.Equal("https://store.example/inji", resp.AdditionalData[DataAppDownloadURI])
	ts.Equal("7", resp.AdditionalData[DataPollInterval])
	stored, err := ts.exec.store.Get(context.Background(), ctx.RuntimeData[runtimeKeyRequestID])
	ts.Require().NoError(err)
	ts.Equal("ZZ99ZZ", stored.UserCode)

	ts.advanceClock(3 * time.Second)
	resp = ts.execute(ctx)
	ts.Equal(string(StatusVerified), resp.AdditionalData[DataStatus])
	ts.Equal("1", resp.AdditionalData[DataPollInterval])
}

func (ts *ExecutorTestSuite) TestUnknownRequestIDStartsOver() {
	ctx := newNodeContext()
	ctx.RuntimeData[runtimeKeyRequestID] = "lost-from-store"

	resp := ts.execute(ctx)

	ts.Equal(providers.ExecUserInputRequired, resp.Status)
	ts.Equal(string(StatusPending), resp.AdditionalData[DataStatus])
	ts.NotEqual("lost-from-store", ctx.RuntimeData[runtimeKeyRequestID])
}

func (ts *ExecutorTestSuite) TestCompletedRequestStartsOver() {
	ctx := newNodeContext()
	ts.execute(ctx)
	id := ctx.RuntimeData[runtimeKeyRequestID]
	req, err := ts.exec.store.Get(context.Background(), id)
	ts.Require().NoError(err)
	req.Status = StatusCompleted
	ts.Require().NoError(ts.exec.store.Save(context.Background(), req))

	resp := ts.execute(ctx)

	ts.Equal(string(StatusPending), resp.AdditionalData[DataStatus])
	ts.NotEqual(id, ctx.RuntimeData[runtimeKeyRequestID])
}

func (ts *ExecutorTestSuite) TestNilMapsInContextAreTolerated() {
	ctx := &providers.NodeContext{Context: context.Background()}

	resp := ts.execute(ctx)

	ts.Equal(providers.ExecUserInputRequired, resp.Status)
	ts.NotEmpty(ctx.RuntimeData[runtimeKeyRequestID])
}
