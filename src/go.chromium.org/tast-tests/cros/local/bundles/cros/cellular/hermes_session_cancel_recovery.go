// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package cellular

import (
	"context"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"

	"go.chromium.org/tast-tests/cros/common/hermesconst"
	"go.chromium.org/tast-tests/cros/common/tbdep"
	"go.chromium.org/tast-tests/cros/local/dbusutil"
	"go.chromium.org/tast-tests/cros/local/hermes"
	"go.chromium.org/tast-tests/cros/local/stork"
	"go.chromium.org/tast/core/ctxutil"
	"go.chromium.org/tast/core/testing"
)

func init() {
	testing.AddTest(&testing.Test{
		Func:           HermesSessionCancelRecovery,
		Desc:           "Verifies SGP.22 v2.5 RSP transaction reset on AuthenticateClient failure, session cancellation on TEST-profile rejection, and subsequent download recovery",
		Contacts:       []string{"chromeos-cellular-team@google.com", "ujjwalpande@google.com"},
		BugComponent:   "b:167157", // ChromeOS > Platform > Connectivity > Cellular
		LifeCycleStage: testing.LifeCycleOwnerMonitored,
		Attr:           []string{"group:cellular", "cellular_sim_test_esim", "cellular_unstable"},
		Fixture:        "cellularTestESIMSgp22V25",
		Timeout:        5 * time.Minute,
		TestBedDeps:    []string{tbdep.CellularModemState("NORMAL"), tbdep.Carrier("testesim")},
	})
}

// HermesSessionCancelRecovery verifies that failed RSP downloads under
// SGP.22 v2.5 properly clean up local LPA transaction state (resetting without
// CancelSession on ES9+.AuthenticateClient failure per Section 5.6.5, and
// executing ES10b/ES9+.CancelSession with kPostponed on disallowed TEST
// profile rejection in kAuthenticated) so an immediate follow-up Operational
// profile download succeeds without restarting Hermes.
func HermesSessionCancelRecovery(ctx context.Context, s *testing.State) {
	euicc, _, err := hermes.GetEUICC(ctx, true)
	if err != nil {
		s.Fatal("Unable to get Hermes test eUICC: ", err)
	}

	cleanupCtx := ctx
	// Only one Stork session is active at a time because acTestClass is cleaned
	// up eagerly before Step 3; reserve one CleanupProfileTime plus ResetMemory margin.
	ctx, cancel := ctxutil.Shorten(ctx, stork.CleanupProfileTime+30*time.Second)
	defer cancel()

	// hermes.GetEUICC(ctx, true) only queries IsTestEuicc to locate the test
	// eUICC slot; enable UseTestCerts explicitly for Stork SM-DP+ TLS certs.
	if err := euicc.Call(ctx, hermesconst.EuiccMethodUseTestCerts, true).Err; err != nil {
		s.Fatal("Failed to use test certs: ", err)
	}
	if err := euicc.ResetMemory(ctx); err != nil {
		s.Fatal("Failed to reset test eUICC: ", err)
	}

	// Register Stork session cleanups BEFORE the eUICC reset defer so LIFO
	// execution wipes profiles (and delivers delete notifications) before
	// ending Stork sessions.
	var cleanupTestClass, cleanupValid stork.CleanupSession
	testClassCleaned := false
	defer func() {
		if cleanupValid != nil {
			if err := cleanupValid(cleanupCtx); err != nil {
				s.Error("Failed to clean up valid Operational Stork profile: ", err)
			}
		}
		if cleanupTestClass != nil && !testClassCleaned {
			if err := cleanupTestClass(cleanupCtx); err != nil {
				s.Error("Failed to clean up TEST-class Stork profile: ", err)
			}
		}
	}()
	defer func() {
		if err := euicc.ResetMemory(cleanupCtx); err != nil {
			s.Error("Failed to reset test eUICC in cleanup: ", err)
		}
	}()

	// Step 2 specifically verifies ErrorTestProfileInProd by attempting to
	// install a TEST-class profile under test_mode=false; explicitly enforce
	// false here rather than assuming prior fixture state (unlike Operational-
	// only tests).
	if err := euicc.Call(ctx, hermesconst.EuiccMethodSetTestMode, false).Err; err != nil {
		s.Fatal("Failed to set test mode to false: ", err)
	}

	// Step 1: Trigger ES9+.AuthenticateClient failure with an unknown MatchingID.
	// stork.SMDPActivationCodePrefix ("1$prod.smdp-plus.rsp.goog$") includes the
	// Stork SM-DP+ server address so InitiateAuthentication and AuthenticateServer
	// succeed before AuthenticateClient rejects the unknown MatchingID; per
	// SGP.22 v2.5 Section 5.6.5 the LPA resets its transaction locally without
	// invoking CancelSession.
	const invalidMatchingIDCode = stork.SMDPActivationCodePrefix + "INVALID-MATCHING-ID"
	s.Log("Step 1: Installing with invalid MatchingID to verify transaction reset on AuthenticateClient failure")
	resp := euicc.Call(ctx, hermesconst.EuiccMethodInstallProfileFromActivationCode, invalidMatchingIDCode, "")
	if !dbusutil.IsDBusError(resp.Err, hermesconst.ErrorMalformedResponse) || !strings.Contains(resp.Err.Error(), "Smdp AuthenticateClient") {
		s.Fatalf("Unexpected error for invalid MatchingID: got %v, want %s containing Smdp AuthenticateClient", resp.Err, hermesconst.ErrorMalformedResponse)
	}
	if err := hermes.CheckNumInstalledProfiles(ctx, euicc, 0); err != nil {
		s.Fatal("Expected 0 installed profiles after invalid MatchingID failure: ", err)
	}

	// Step 2: Trigger TEST profile class rejection in ExecuteDownload (CancelSession with kPostponed).
	s.Log("Step 2: Fetching and attempting to install TEST-class Stork profile")
	var acTestClass stork.ActivationCode
	acTestClass, cleanupTestClass, err = stork.FetchProfileWithClass(ctx, stork.ProfileClassTest)
	if err != nil {
		s.Fatal("Failed to fetch TEST-class Stork profile: ", err)
	}

	resp = euicc.Call(ctx, hermesconst.EuiccMethodInstallProfileFromActivationCode, string(acTestClass), "")
	if !dbusutil.IsDBusError(resp.Err, hermesconst.ErrorTestProfileInProd) {
		s.Fatalf("Unexpected error for TEST-class profile: got %v, want %s", resp.Err, hermesconst.ErrorTestProfileInProd)
	}
	if err := hermes.CheckNumInstalledProfiles(ctx, euicc, 0); err != nil {
		s.Fatal("Expected 0 installed profiles after TEST-class rejection: ", err)
	}
	if err := cleanupTestClass(ctx); err != nil {
		s.Log("Failed to eagerly clean up TEST-class Stork profile: ", err)
	} else {
		testClassCleaned = true
	}

	// Step 3: Verify immediate recovery by installing a valid Operational profile without restarting Hermes.
	s.Log("Step 3: Verifying transaction and eUICC session recovery by installing valid Operational profile")
	var acValid stork.ActivationCode
	acValid, cleanupValid, err = stork.FetchStorkProfile(ctx)
	if err != nil {
		s.Fatal("Failed to fetch valid Operational Stork profile: ", err)
	}

	resp = euicc.Call(ctx, hermesconst.EuiccMethodInstallProfileFromActivationCode, string(acValid), "")
	if resp.Err != nil {
		s.Fatal("Failed to install valid profile after previous cancelled sessions: ", resp.Err)
	}
	if len(resp.Body) != 1 {
		s.Fatalf("InstallProfile resulted in unexpected response length: %d", len(resp.Body))
	}
	profilePath, ok := resp.Body[0].(dbus.ObjectPath)
	if !ok {
		s.Fatal("Could not parse D-Bus object path for installed profile")
	}

	if err := hermes.CheckNumInstalledProfiles(ctx, euicc, 1); err != nil {
		s.Fatal("Expected 1 installed profile after recovery install: ", err)
	}
	if err := euicc.Call(ctx, hermesconst.EuiccMethodUninstallProfile, profilePath).Err; err != nil {
		s.Fatal("Failed to uninstall recovered profile: ", err)
	}
	if err := hermes.CheckNumInstalledProfiles(ctx, euicc, 0); err != nil {
		s.Fatal("Expected 0 installed profiles after recovery uninstall: ", err)
	}
}
