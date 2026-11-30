/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. If a copy of the MPL was not distributed with this
 * file, You can obtain one at https://mozilla.org/MPL/2.0/.
 */

package executors

import (
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/mosip/esignet/internal/config"
	"github.com/mosip/esignet/internal/engine/mockwallet"
	"github.com/mosip/esignet/internal/engine/runtimestores/inmemory"
)

func (ts *InitTestSuite) TestInitializeRegistersAllExecutors() {
	t := ts.T()
	clientSvc := newTestClientService(&stubClientQuerier{}, nil, 0, nil)
	registered := Initialize(&config.AppConfig{}, &fakeAuthnProvider{}, clientSvc, passthroughResourceServerProvider(),
		inmemory.Initialize("test"))

	if len(registered) != 6 {
		t.Fatalf("len(registered) = %d, want 6", len(registered))
	}

	userCode, ok := registered[mockwallet.UserCodeExecutorName]
	if !ok {
		t.Fatal("expected mock wallet user-code executor to be registered")
	}
	if userCode.GetName() != mockwallet.UserCodeExecutorName {
		t.Errorf("GetName() = %q, want %q", userCode.GetName(), mockwallet.UserCodeExecutorName)
	}

	mockWallet, ok := registered[mockwallet.ExecutorName]
	if !ok {
		t.Fatal("expected mock wallet executor to be registered")
	}
	if mockWallet.GetName() != mockwallet.ExecutorName {
		t.Errorf("GetName() = %q, want %q", mockWallet.GetName(), mockwallet.ExecutorName)
	}

	clearInputs, ok := registered[ExecutorNameEsignetClearInputs]
	if !ok {
		t.Fatal("expected clear-inputs executor to be registered")
	}
	if clearInputs.GetName() != ExecutorNameEsignetClearInputs {
		t.Errorf("GetName() = %q, want %q", clearInputs.GetName(), ExecutorNameEsignetClearInputs)
	}

	otp, ok := registered[ExecutorNameEsignetOTP]
	if !ok {
		t.Fatal("expected otp executor to be registered")
	}
	if otp.GetName() != ExecutorNameEsignetOTP {
		t.Errorf("GetName() = %q, want %q", otp.GetName(), ExecutorNameEsignetOTP)
	}

	authz, ok := registered[ExecutorNameEsignetAuthorization]
	if !ok {
		t.Fatal("expected authorization executor to be registered")
	}
	if authz.GetName() != ExecutorNameEsignetAuthorization {
		t.Errorf("GetName() = %q, want %q", authz.GetName(), ExecutorNameEsignetAuthorization)
	}

	transactionID, ok := registered[ExecutorNameEsignetTransactionID]
	if !ok {
		t.Fatal("expected transaction-id executor to be registered")
	}
	if transactionID.GetName() != ExecutorNameEsignetTransactionID {
		t.Errorf("GetName() = %q, want %q", transactionID.GetName(), ExecutorNameEsignetTransactionID)
	}
}

type InitTestSuite struct {
	suite.Suite
}

func TestInitTestSuite(t *testing.T) {
	suite.Run(t, new(InitTestSuite))
}
