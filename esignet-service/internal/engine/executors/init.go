/*
 * This Source Code Form is subject to the terms of the Mozilla Public
 * License, v. 2.0. If a copy of the MPL was not distributed with this
 * file, You can obtain one at https://mozilla.org/MPL/2.0/.
 */

package executors

import (
	"github.com/mosip/esignet/internal/clientmgmt"
	"github.com/mosip/esignet/internal/config"
	"github.com/mosip/esignet/internal/engine/mockwallet"
	"github.com/mosip/esignet/internal/engine/shared"

	"github.com/thunder-id/thunderid/pkg/thunderidengine/providers"
)

// Initialize builds the map of executors registered for this engine, keyed by executor name.
// runtimeStore backs executors that keep state outside the flow session (the mock wallet).
func Initialize(
	appConfig *config.AppConfig,
	authnProvider shared.ConsolidatedAuthnProvider,
	clientSvc *clientmgmt.Service,
	resourceSvc providers.ResourceServerProvider,
	runtimeStore providers.RuntimeStoreProvider,
) map[string]providers.Executor {
	mockWalletCfg := mockwallet.LoadConfig(appConfig)
	executors := map[string]providers.Executor{
		ExecutorNameEsignetClearInputs:   NewClearInputsExecutor(),
		ExecutorNameEsignetOTP:           NewOtpExecutor(authnProvider),
		ExecutorNameEsignetAuthorization: NewAuthorizationExecutor(clientSvc, resourceSvc),
		ExecutorNameEsignetTransactionID: NewTransactionIDExecutor(appConfig),
		// Local-testing stand-in for the OpenID4VP verifier; it refuses to run unless enabled
		// (MOSIP_ESIGNET_AUTHN_PROVIDER=mock or MOSIP_ESIGNET_MOCK_WALLET_ENABLED=true).
		mockwallet.ExecutorName:         mockwallet.NewExecutor(runtimeStore, mockWalletCfg),
		mockwallet.UserCodeExecutorName: mockwallet.NewUserCodeExecutor(runtimeStore, mockWalletCfg),
	}
	return executors
}
