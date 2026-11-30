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

	"github.com/mosip/esignet/internal/config"
)

type ConfigTestSuite struct {
	suite.Suite
}

func TestConfigTestSuite(t *testing.T) {
	suite.Run(t, new(ConfigTestSuite))
}

func (ts *ConfigTestSuite) clearEnv() {
	for _, key := range []string{envEnabled, envPublicURL, envUIURL, envWalletName, envWalletLogoURL, envAppDownloadURL,
		envIndividualID, envCredentialType, envCredential, envAutoAdvance, envStepDelaySecs, envExpirySecs,
		envOutcome, envPendingPoll, envActivePoll, envUserCode, envUserCodeLength, envUserCodeMaxAttempts,
		envUserCodeExpirySecs} {
		ts.T().Setenv(key, "")
	}
}

func (ts *ConfigTestSuite) TestDefaultsFollowTheMockProvider() {
	ts.clearEnv()
	appCfg := &config.AppConfig{Provider: "mock", Issuer: "http://localhost:8088"}
	appCfg.Server.PublicURL = "http://localhost:8088/"
	appCfg.GateClient.Scheme = "https"
	appCfg.GateClient.Hostname = "ui.esignet.test"
	appCfg.GateClient.Port = 443

	cfg := LoadConfig(appCfg)

	ts.True(cfg.Enabled)
	ts.Equal("http://localhost:8088", cfg.PublicURL, "trailing slash is trimmed")
	ts.Equal("https://ui.esignet.test:443", cfg.UIURL)
	ts.Equal("http://localhost:8088", cfg.ClientID)
	ts.Equal(defaultWalletName, cfg.WalletName)
	ts.Empty(cfg.WalletLogoURL)
	ts.Empty(cfg.AppDownloadURL)
	ts.Equal(defaultIndividualID, cfg.IndividualID)
	ts.Equal("otp", cfg.CredentialType)
	ts.Equal("111111", cfg.Credential)
	ts.True(cfg.AutoAdvance)
	ts.Equal(10*time.Second, cfg.StepDelay)
	ts.Equal(3*time.Minute, cfg.Expiry)
	ts.Equal(StatusCompleted, cfg.Outcome)
	ts.Equal(5, cfg.PendingPollSecs)
	ts.Equal(2, cfg.ActivePollSecs)
	ts.Empty(cfg.UserCode)
	ts.Equal(6, cfg.UserCodeLength)
	ts.Equal(2, cfg.UserCodeMaxAttempts)
	ts.Equal(2*time.Minute, cfg.UserCodeExpiry)
}

func (ts *ConfigTestSuite) TestDisabledForOtherProvidersUnlessForced() {
	ts.clearEnv()
	appCfg := &config.AppConfig{Provider: "mosip", Issuer: "https://esignet.example"}

	cfg := LoadConfig(appCfg)
	ts.False(cfg.Enabled)
	ts.Equal("https://esignet.example", cfg.PublicURL, "falls back to the issuer")
	ts.Equal("http://localhost:3000", cfg.UIURL, "falls back to the gate client defaults")

	ts.T().Setenv(envEnabled, "true")
	ts.True(LoadConfig(appCfg).Enabled)

	appCfg.Provider = "mock"
	ts.T().Setenv(envEnabled, "false")
	ts.False(LoadConfig(appCfg).Enabled)
}

func (ts *ConfigTestSuite) TestEnvironmentOverrides() {
	ts.clearEnv()
	ts.T().Setenv(envPublicURL, "http://192.168.1.20:8088/")
	ts.T().Setenv(envUIURL, "http://192.168.1.20:3000/")
	ts.T().Setenv(envWalletName, "Inji Wallet")
	ts.T().Setenv(envWalletLogoURL, "/images/inji.svg")
	ts.T().Setenv(envAppDownloadURL, "https://store.example/inji")
	ts.T().Setenv(envIndividualID, "42")
	ts.T().Setenv(envCredentialType, "password")
	ts.T().Setenv(envCredential, "Mosip@123")
	ts.T().Setenv(envAutoAdvance, "false")
	ts.T().Setenv(envStepDelaySecs, "3")
	ts.T().Setenv(envExpirySecs, "60")
	ts.T().Setenv(envOutcome, "failed")
	ts.T().Setenv(envPendingPoll, "9")
	ts.T().Setenv(envActivePoll, "4")
	ts.T().Setenv(envUserCode, "abc123")
	ts.T().Setenv(envUserCodeLength, "12")
	ts.T().Setenv(envUserCodeMaxAttempts, "5")
	ts.T().Setenv(envUserCodeExpirySecs, "45")

	cfg := LoadConfig(&config.AppConfig{Provider: "mock", Issuer: "http://localhost:8088"})

	ts.Equal("http://192.168.1.20:8088", cfg.PublicURL)
	ts.Equal("http://192.168.1.20:3000", cfg.UIURL)
	ts.Equal("Inji Wallet", cfg.WalletName)
	ts.Equal("/images/inji.svg", cfg.WalletLogoURL)
	ts.Equal("https://store.example/inji", cfg.AppDownloadURL)
	ts.Equal("42", cfg.IndividualID)
	ts.Equal("password", cfg.CredentialType)
	ts.Equal("Mosip@123", cfg.Credential)
	ts.False(cfg.AutoAdvance)
	ts.Equal(3*time.Second, cfg.StepDelay)
	ts.Equal(time.Minute, cfg.Expiry)
	ts.Equal(StatusFailed, cfg.Outcome)
	ts.Equal(9, cfg.PendingPollSecs)
	ts.Equal(4, cfg.ActivePollSecs)
	ts.Equal("ABC123", cfg.UserCode, "static codes are upper-cased")
	ts.Equal(userCodeMaxLength, cfg.UserCodeLength, "length is clamped to 4–8")
	ts.Equal(5, cfg.UserCodeMaxAttempts)
	ts.Equal(45*time.Second, cfg.UserCodeExpiry)
}

func (ts *ConfigTestSuite) TestInvalidEnvValuesFallBackToDefaults() {
	ts.clearEnv()
	ts.T().Setenv(envStepDelaySecs, "zero")
	ts.T().Setenv(envExpirySecs, "-5")
	ts.T().Setenv(envOutcome, "MAYBE")
	ts.T().Setenv(envAutoAdvance, "yes please")
	ts.T().Setenv(envUserCodeLength, "2")

	cfg := LoadConfig(&config.AppConfig{Provider: "mock"})

	ts.Equal(defaultStepDelay, cfg.StepDelay)
	ts.Equal(defaultExpiry, cfg.Expiry)
	ts.Equal(StatusCompleted, cfg.Outcome)
	ts.True(cfg.AutoAdvance)
	ts.Equal(userCodeMinLength, cfg.UserCodeLength)
}

func (ts *ConfigTestSuite) TestNodePropertiesOverrideAndTolerateYamlTypes() {
	base := testConfig()

	cfg := base.withNodeProperties(map[string]interface{}{
		propWalletName:          "Inji",
		propWalletLogoURL:       "/logo.png",
		propAppDownloadURI:      "https://store.example/x",
		propAutoAdvance:         false,
		propStepDelaySecs:       2,
		propExpirySecs:          float64(90),
		propOutcome:             "FAILED",
		propPendingPoll:         int64(8),
		propActivePoll:          "   ",
		propIndividualID:        "",
		propUserCode:            "zz9999",
		propUserCodeLength:      4,
		propUserCodeMaxAttempts: "3",
		propUserCodeExpirySecs:  30,
	})

	ts.Equal("Inji", cfg.WalletName)
	ts.Equal("/logo.png", cfg.WalletLogoURL)
	ts.Equal("https://store.example/x", cfg.AppDownloadURL)
	ts.False(cfg.AutoAdvance)
	ts.Equal(2*time.Second, cfg.StepDelay)
	ts.Equal(90*time.Second, cfg.Expiry)
	ts.Equal(StatusFailed, cfg.Outcome)
	ts.Equal(8, cfg.PendingPollSecs)
	ts.Equal(base.ActivePollSecs, cfg.ActivePollSecs, "blank property keeps the default")
	ts.Equal(base.IndividualID, cfg.IndividualID, "empty property keeps the default")
	ts.Equal("ZZ9999", cfg.UserCode)
	ts.Equal(4, cfg.UserCodeLength)
	ts.Equal(3, cfg.UserCodeMaxAttempts)
	ts.Equal(30*time.Second, cfg.UserCodeExpiry)
	ts.Equal(base, base.withNodeProperties(nil), "nil properties are a no-op")
}

func (ts *ConfigTestSuite) TestURIsAndCodes() {
	cfg := testConfig()
	ts.Equal("http://esignet.test:8088/mock-wallet/abc", cfg.walletURI("abc"))
	ts.Equal("http://esignet.test:8088/mock-wallet/abc/status", cfg.requestURI("abc"))
	ts.Equal("http://ui.test:3000/user-code#response_code=rc", cfg.codePageURL("rc"))
	ts.Equal(StatusVerified, cfg.finalStatus())
	cfg.Outcome = StatusFailed
	ts.Equal(StatusFailed, cfg.finalStatus())

	cfg.UserCode = "FIXED1"
	code, err := cfg.userCode()
	ts.Require().NoError(err)
	ts.Equal("FIXED1", code)

	cfg.UserCode = ""
	cfg.UserCodeLength = 8
	code, err = cfg.userCode()
	ts.Require().NoError(err)
	ts.Len(code, 8)
}
