/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. If a copy of the MPL was not distributed with this
 * file, You can obtain one at https://mozilla.org/MPL/2.0/.
 */

package mockwallet

import (
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type ModelTestSuite struct {
	suite.Suite
	now time.Time
	cfg Config
}

func TestModelTestSuite(t *testing.T) {
	suite.Run(t, new(ModelTestSuite))
}

func (ts *ModelTestSuite) SetupTest() {
	ts.now = time.Date(2026, time.November, 19, 10, 0, 0, 0, time.UTC)
	ts.cfg = testConfig()
}

func (ts *ModelTestSuite) newRequest(status Status) *Request {
	nowMs := ts.now.UnixMilli()
	return &Request{ID: "r1", Status: status, CreatedAt: nowMs, UpdatedAt: nowMs,
		ExpiresAt: ts.now.Add(3 * time.Minute).UnixMilli(), UserCode: "ABC234", ResponseCode: "rc-1"}
}

func (ts *ModelTestSuite) TestTerminalAndSuccessor() {
	for _, s := range []Status{StatusPending, StatusStarted, StatusReceived, StatusVerified} {
		ts.False(s.IsTerminal(), string(s))
	}
	for _, s := range []Status{StatusCompleted, StatusFailed, StatusExpired} {
		ts.True(s.IsTerminal(), string(s))
		ts.Equal(s, s.successor(StatusVerified), "terminal statuses have no successor")
	}
	ts.Equal(StatusStarted, StatusPending.successor(StatusVerified))
	ts.Equal(StatusReceived, StatusStarted.successor(StatusVerified))
	ts.Equal(StatusVerified, StatusReceived.successor(StatusVerified))
	ts.Equal(StatusFailed, StatusReceived.successor(StatusFailed))
	ts.Equal(StatusVerified, StatusVerified.successor(StatusVerified), "VERIFIED ends the QR phase")
}

func (ts *ModelTestSuite) TestCodeShown() {
	ts.False(ts.newRequest(StatusPending).CodeShown())
	ts.False(ts.newRequest(StatusStarted).CodeShown())
	ts.True(ts.newRequest(StatusReceived).CodeShown())
	ts.True(ts.newRequest(StatusVerified).CodeShown())
	ts.False(ts.newRequest(StatusCompleted).CodeShown())
}

func (ts *ModelTestSuite) TestApplyTransitions() {
	cases := []struct {
		from  Status
		event Event
		want  Status
		ok    bool
	}{
		{StatusPending, EventOpen, StatusStarted, true},
		{StatusStarted, EventOpen, StatusStarted, false},
		{StatusPending, EventShare, StatusReceived, true},
		{StatusStarted, EventShare, StatusReceived, true},
		{StatusReceived, EventShare, StatusReceived, false},
		{StatusReceived, EventReject, StatusFailed, true},
		{StatusVerified, EventReject, StatusVerified, false},
		{StatusReceived, EventVerify, StatusVerified, true},
		{StatusPending, EventVerify, StatusVerified, true},
		{StatusVerified, EventVerify, StatusVerified, false},
		{StatusPending, EventExpire, StatusExpired, true},
		{StatusCompleted, EventOpen, StatusCompleted, false},
		{StatusFailed, EventVerify, StatusFailed, false},
		{StatusPending, Event("nonsense"), StatusPending, false},
	}
	for _, c := range cases {
		req := ts.newRequest(c.from)
		err := req.Apply(c.event, ts.now.Add(time.Second), ts.cfg)
		if c.ok {
			ts.NoError(err, "%s + %s", c.from, c.event)
			ts.True(req.Manual, "%s + %s", c.from, c.event)
			ts.Equal(ts.now.Add(time.Second).UnixMilli(), req.UpdatedAt)
		} else {
			ts.ErrorIs(err, ErrInvalidTransition, "%s + %s", c.from, c.event)
			ts.False(req.Manual, "a rejected event leaves the request untouched")
		}
		ts.Equal(c.want, req.Status, "%s + %s", c.from, c.event)
	}
}

func (ts *ModelTestSuite) TestVerifyStartsTheUserCodeWindow() {
	req := ts.newRequest(StatusReceived)
	req.Reported = true

	ts.Require().NoError(req.Apply(EventVerify, ts.now.Add(time.Second), ts.cfg))

	ts.Equal(StatusVerified, req.Status)
	ts.False(req.Reported, "VERIFIED has to be reported to the UI once")
	ts.Equal(ts.now.Add(time.Second).Add(ts.cfg.UserCodeExpiry).UnixMilli(), req.ExpiresAt)
}

func (ts *ModelTestSuite) TestAdvanceAutomaticTimelineEndsInVerified() {
	req := ts.newRequest(StatusPending)

	ts.False(req.advance(ts.cfg, ts.now.Add(9*time.Second)))
	ts.Equal(StatusPending, req.Status)

	ts.True(req.advance(ts.cfg, ts.now.Add(10*time.Second)))
	ts.Equal(StatusStarted, req.Status)

	// Skipping polls is fine: the status is a function of elapsed time, not of poll count.
	ts.True(req.advance(ts.cfg, ts.now.Add(31*time.Second)))
	ts.Equal(StatusVerified, req.Status)
	ts.Equal(ts.now.Add(31*time.Second).Add(ts.cfg.UserCodeExpiry).UnixMilli(), req.ExpiresAt,
		"VERIFIED resets the expiry to the user-code window")

	ts.False(req.advance(ts.cfg, ts.now.Add(time.Minute)), "VERIFIED waits for the user code")
	ts.Equal(StatusVerified, req.Status)
}

func (ts *ModelTestSuite) TestAdvanceRespectsManualModeAndOutcome() {
	cfg := ts.cfg
	cfg.Outcome = StatusFailed

	manual := ts.newRequest(StatusPending)
	manual.Manual = true
	ts.False(manual.advance(cfg, ts.now.Add(time.Minute)), "a manual PENDING request waits for the wallet")

	shared := ts.newRequest(StatusReceived)
	shared.Manual = true
	ts.False(shared.advance(cfg, ts.now.Add(9*time.Second)))
	ts.True(shared.advance(cfg, ts.now.Add(10*time.Second)))
	ts.Equal(StatusFailed, shared.Status)
	ts.Contains(shared.FailureReason, "configured to fail")

	cfg.AutoAdvance = false
	idle := ts.newRequest(StatusPending)
	ts.False(idle.advance(cfg, ts.now.Add(time.Minute)), "without auto-advance only events move a request")
}

func (ts *ModelTestSuite) TestAdvanceExpiry() {
	req := ts.newRequest(StatusPending)
	ts.True(req.advance(ts.cfg, ts.now.Add(3*time.Minute)))
	ts.Equal(StatusExpired, req.Status)

	manual := ts.cfg
	manual.AutoAdvance = false
	for _, status := range []Status{StatusStarted, StatusReceived} {
		scanned := ts.newRequest(status)
		ts.False(scanned.advance(manual, ts.now.Add(3*time.Minute)),
			"a scanned request is with the wallet and no longer expires: %s", status)
		ts.Equal(status, scanned.Status)
	}

	verified := ts.newRequest(StatusVerified)
	ts.True(verified.advance(ts.cfg, ts.now.Add(3*time.Minute)))
	ts.Equal(StatusFailed, verified.Status, "an expired user code fails the request (#2563)")
	ts.Contains(verified.FailureReason, "expired")

	done := ts.newRequest(StatusCompleted)
	ts.False(done.advance(ts.cfg, ts.now.Add(time.Hour)), "terminal requests never move")
}

func (ts *ModelTestSuite) TestNewUserCode() {
	code, err := newUserCode(8)
	ts.Require().NoError(err)
	ts.Len(code, 8)
	for _, ch := range code {
		ts.Contains(userCodeAlphabet, string(ch))
	}
	short, err := newUserCode(0)
	ts.Require().NoError(err)
	ts.Len(short, defaultUserCodeLength)
}
