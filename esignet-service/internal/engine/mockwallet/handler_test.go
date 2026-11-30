/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. If a copy of the MPL was not distributed with this
 * file, You can obtain one at https://mozilla.org/MPL/2.0/.
 */

package mockwallet

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/thunder-id/thunderid/pkg/thunderidengine/providers"

	"github.com/mosip/esignet/internal/engine/runtimestores/inmemory"
)

type HandlerTestSuite struct {
	suite.Suite
	clock   time.Time
	store   providers.RuntimeStoreProvider
	handler *Handler
	mux     *http.ServeMux
}

func TestHandlerTestSuite(t *testing.T) {
	suite.Run(t, new(HandlerTestSuite))
}

func (ts *HandlerTestSuite) SetupTest() {
	ts.clock = time.Date(2026, time.November, 19, 10, 0, 0, 0, time.UTC)
	ts.store = inmemory.Initialize("test")
	ts.handler = NewHandler(ts.store, testConfig())
	ts.handler.now = func() time.Time { return ts.clock }
	ts.mux = http.NewServeMux()
	ts.handler.RegisterRoutes(ts.mux)
}

func (ts *HandlerTestSuite) seedRequest(status Status) *Request {
	nowMs := ts.clock.UnixMilli()
	req := &Request{
		ID:           "11111111-2222-3333-4444-555555555555",
		Status:       status,
		CreatedAt:    nowMs,
		UpdatedAt:    nowMs,
		ExpiresAt:    ts.clock.Add(3 * time.Minute).UnixMilli(),
		UserCode:     "ABC234",
		ResponseCode: "rc-aaaa-bbbb",
		ClientName:   "FynTel Telecom",
	}
	ts.Require().NoError(ts.handler.store.Save(context.Background(), req))
	return req
}

func (ts *HandlerTestSuite) do(method, path string, headers map[string]string, body ...string) *httptest.ResponseRecorder {
	var reader *strings.Reader
	if len(body) > 0 {
		reader = strings.NewReader(body[0])
	} else {
		reader = strings.NewReader("")
	}
	r := httptest.NewRequest(method, path, reader)
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	ts.mux.ServeHTTP(w, r)
	return w
}

func (ts *HandlerTestSuite) decodeStatus(w *httptest.ResponseRecorder) statusResponse {
	var body statusResponse
	ts.Require().NoError(json.Unmarshal(w.Body.Bytes(), &body))
	return body
}

func (ts *HandlerTestSuite) TestPageRendersPendingRequestWithActions() {
	req := ts.seedRequest(StatusPending)

	w := ts.do(http.MethodGet, RoutePrefix+"/"+req.ID, nil)

	ts.Equal(http.StatusOK, w.Code)
	ts.Contains(w.Header().Get("Content-Type"), "text/html")
	ts.Equal("no-store", w.Header().Get("Cache-Control"))
	body := w.Body.String()
	ts.Contains(body, "Mock Wallet")
	ts.Contains(body, ">PENDING<")
	ts.Contains(body, "Open request")
	ts.Contains(body, "Share credential")
	ts.Contains(body, "Reject")
	ts.Contains(body, `action="http://esignet.test:8088/mock-wallet/`+req.ID+`/share"`)
	ts.Contains(body, `http-equiv="refresh"`)
	ts.NotContains(body, "ABC 234", "the code is only shown once the wallet responded")
}

func (ts *HandlerTestSuite) TestPageShowsTheCodeAndTheCodePageLinkOnceShared() {
	req := ts.seedRequest(StatusReceived)

	w := ts.do(http.MethodGet, RoutePrefix+"/"+req.ID, nil)

	ts.Equal(http.StatusOK, w.Code)
	body := w.Body.String()
	ts.Contains(body, "ABC 234")
	ts.Contains(body, "Never share this code")
	ts.Contains(body, `href="http://ui.test:3000/user-code#response_code=rc-aaaa-bbbb"`)
	ts.NotContains(body, "Share credential")
}

func (ts *HandlerTestSuite) TestPageForTerminalRequestHasNoActions() {
	req := ts.seedRequest(StatusCompleted)

	w := ts.do(http.MethodGet, RoutePrefix+"/"+req.ID, nil)

	ts.Equal(http.StatusOK, w.Code)
	body := w.Body.String()
	ts.Contains(body, ">COMPLETED<")
	ts.NotContains(body, "Share credential")
	ts.NotContains(body, `http-equiv="refresh"`)
}

func (ts *HandlerTestSuite) TestPageShowsExpiredWhenPastExpiry() {
	req := ts.seedRequest(StatusReceived)
	ts.clock = ts.clock.Add(4 * time.Minute)

	w := ts.do(http.MethodGet, RoutePrefix+"/"+req.ID, nil)

	ts.Equal(http.StatusOK, w.Code)
	ts.Contains(w.Body.String(), ">EXPIRED<")
	ts.NotContains(w.Body.String(), "ABC 234")
}

func (ts *HandlerTestSuite) TestUnknownAndInvalidIDs() {
	w := ts.do(http.MethodGet, RoutePrefix+"/11111111-2222-3333-4444-555555555555", nil)
	ts.Equal(http.StatusNotFound, w.Code)

	w = ts.do(http.MethodGet, RoutePrefix+"/not%20valid!/status", nil)
	ts.Equal(http.StatusBadRequest, w.Code)

	w = ts.do(http.MethodPost, RoutePrefix+"/11111111-2222-3333-4444-555555555555/share", nil)
	ts.Equal(http.StatusNotFound, w.Code)
	ts.Contains(w.Header().Get("Content-Type"), "application/json")
}

func (ts *HandlerTestSuite) TestStatusEndpointReturnsJSON() {
	req := ts.seedRequest(StatusStarted)

	w := ts.do(http.MethodGet, RoutePrefix+"/"+req.ID+"/status", nil)

	ts.Equal(http.StatusOK, w.Code)
	body := ts.decodeStatus(w)
	ts.Equal(req.ID, body.ID)
	ts.Equal(StatusStarted, body.Status)
	ts.Equal(req.ExpiresAt, body.ExpiresAt)
	ts.False(body.Manual)
	ts.Empty(body.ResponseCode, "the response code is private until the wallet responded")
}

func (ts *HandlerTestSuite) TestEventWithJSONAcceptReturnsNewStatus() {
	req := ts.seedRequest(StatusPending)

	w := ts.do(http.MethodPost, RoutePrefix+"/"+req.ID+"/share", map[string]string{"Accept": "application/json"})

	ts.Equal(http.StatusOK, w.Code)
	body := ts.decodeStatus(w)
	ts.Equal(StatusReceived, body.Status)
	ts.True(body.Manual)
	ts.Equal("rc-aaaa-bbbb", body.ResponseCode)
	ts.Equal("http://ui.test:3000/user-code#response_code=rc-aaaa-bbbb", body.CodePageURL)

	stored, err := ts.handler.store.Get(context.Background(), req.ID)
	ts.Require().NoError(err)
	ts.Equal(StatusReceived, stored.Status)
	ts.True(stored.Manual)
}

func (ts *HandlerTestSuite) TestEventFromFormRedirectsBackToPage() {
	req := ts.seedRequest(StatusPending)

	w := ts.do(http.MethodPost, RoutePrefix+"/"+req.ID+"/open", nil)

	ts.Equal(http.StatusSeeOther, w.Code)
	ts.Equal("http://esignet.test:8088/mock-wallet/"+req.ID, w.Header().Get("Location"))
}

func (ts *HandlerTestSuite) TestInvalidTransitionIsConflict() {
	req := ts.seedRequest(StatusReceived)

	w := ts.do(http.MethodPost, RoutePrefix+"/"+req.ID+"/open", map[string]string{"Accept": "application/json"})
	ts.Equal(http.StatusConflict, w.Code)
	ts.Contains(w.Body.String(), "not allowed")

	w = ts.do(http.MethodPost, RoutePrefix+"/"+req.ID+"/dance", nil)
	ts.Equal(http.StatusConflict, w.Code)
}

func (ts *HandlerTestSuite) TestRejectAndVerifyEvents() {
	req := ts.seedRequest(StatusStarted)

	w := ts.do(http.MethodPost, RoutePrefix+"/"+req.ID+"/reject", map[string]string{"Accept": "application/json"})
	ts.Equal(http.StatusOK, w.Code)
	body := ts.decodeStatus(w)
	ts.Equal(StatusFailed, body.Status)
	ts.Contains(body.FailureReason, "rejected")
	ts.Contains(ts.do(http.MethodGet, RoutePrefix+"/"+req.ID, nil).Body.String(), "rejected in the wallet")

	other := ts.seedRequest(StatusPending)
	w = ts.do(http.MethodPost, RoutePrefix+"/"+other.ID+"/verify", map[string]string{"Accept": "application/json"})
	ts.Equal(http.StatusOK, w.Code)
	ts.Equal(StatusVerified, ts.decodeStatus(w).Status)
}

func (ts *HandlerTestSuite) TestUserCodeEndpoint() {
	// missing / malformed response code
	w := ts.do(http.MethodGet, UserCodeAPIPath, nil)
	ts.Equal(http.StatusBadRequest, w.Code)
	w = ts.do(http.MethodGet, UserCodeAPIPath+"?response_code=bad%20code", nil)
	ts.Equal(http.StatusBadRequest, w.Code)

	// unknown
	w = ts.do(http.MethodGet, UserCodeAPIPath+"?response_code=nope", nil)
	ts.Equal(http.StatusNotFound, w.Code)
	ts.Contains(w.Body.String(), "invalid_response_code")

	// known but the wallet has not responded yet
	req := ts.seedRequest(StatusStarted)
	w = ts.do(http.MethodGet, UserCodeAPIPath+"?response_code="+req.ResponseCode, nil)
	ts.Equal(http.StatusConflict, w.Code)

	// ready: GET with query and POST with a JSON body both work
	req = ts.seedRequest(StatusVerified)
	w = ts.do(http.MethodGet, UserCodeAPIPath+"?response_code="+req.ResponseCode, map[string]string{"Origin": "http://ui.test:3000"})
	ts.Equal(http.StatusOK, w.Code)
	ts.Equal("http://ui.test:3000", w.Header().Get("Access-Control-Allow-Origin"))
	ts.Equal("true", w.Header().Get("Access-Control-Allow-Credentials"))
	var body userCodeResponse
	ts.Require().NoError(json.Unmarshal(w.Body.Bytes(), &body))
	ts.Equal("ABC234", body.UserCode)
	ts.Equal(req.ExpiresAt, body.ExpiresAt)
	ts.Equal(StatusVerified, body.Status)
	ts.Equal("http://esignet.test:8088", body.ClientID)
	ts.Equal("FynTel Telecom", body.ClientName)

	w = ts.do(http.MethodPost, UserCodeAPIPath, map[string]string{"Content-Type": "application/json"},
		`{"response_code":"`+req.ResponseCode+`"}`)
	ts.Equal(http.StatusOK, w.Code)
	w = ts.do(http.MethodPost, UserCodeAPIPath, map[string]string{"Content-Type": "application/json"},
		`{"responseCode":"`+req.ResponseCode+`"}`)
	ts.Equal(http.StatusOK, w.Code)

	// gone once the request is over or expired
	ts.clock = ts.clock.Add(4 * time.Minute)
	w = ts.do(http.MethodGet, UserCodeAPIPath+"?response_code="+req.ResponseCode, nil)
	ts.Equal(http.StatusGone, w.Code)
}

func (ts *HandlerTestSuite) TestUserCodePreflight() {
	w := ts.do(http.MethodOptions, UserCodeAPIPath, map[string]string{
		"Origin":                        "http://ui.test:3000",
		"Access-Control-Request-Method": "GET",
	})

	ts.Equal(http.StatusNoContent, w.Code)
	ts.Equal("http://ui.test:3000", w.Header().Get("Access-Control-Allow-Origin"))
	ts.Contains(w.Header().Get("Access-Control-Allow-Methods"), "GET")
	ts.Contains(w.Header().Get("Access-Control-Allow-Headers"), "X-XSRF-TOKEN")

	plain := ts.do(http.MethodOptions, UserCodeAPIPath, nil)
	ts.Empty(plain.Header().Get("Access-Control-Allow-Origin"), "no Origin, no CORS headers")
}
