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
		Func:           HermesConfirmationCode,
		Desc:           "Verifies SGP.22 v2.5 confirmation code missing, refused retry, and max attempts error handling on Hermes D-Bus",
		Contacts:       []string{"chromeos-cellular-team@google.com", "ujjwalpande@google.com"},
		BugComponent:   "b:167157", // ChromeOS > Platform > Connectivity > Cellular
		LifeCycleStage: testing.LifeCycleOwnerMonitored,
		Attr:           []string{"group:cellular", "cellular_sim_test_esim", "cellular_unstable"},
		Fixture:        "cellularTestESIMSgp22V25",
		Timeout:        5 * time.Minute,
		TestBedDeps:    []string{tbdep.CellularModemState("NORMAL"), tbdep.Carrier("testesim")},
	})
}

// HermesConfirmationCode verifies that Hermes surfaces NeedConfirmationCode
// when a profile with ccRequiredFlag=true is installed without a confirmation
// code, maps SGP.22 v2.5 refused confirmation codes (8.2.7 / 3.8, code=304) to
// MalformedResponse while keeping the SM-DP+ profile order open for retry, and
// resets local transaction state when confirmation code retries are exhausted
// (8.2.7 / 6.4, code=300) as Stork closes the profile order server-side.
func HermesConfirmationCode(ctx context.Context, s *testing.State) {
	euicc, _, err := hermes.GetEUICC(ctx, true)
	if err != nil {
		s.Fatal("Unable to get Hermes test eUICC: ", err)
	}

	cleanupCtx := ctx
	// Only one Stork session is active at a time because acRetry is cleaned up
	// eagerly before Case 2; reserve one CleanupProfileTime plus ResetMemory margin.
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
	var cleanupRetry, cleanupExhaust stork.CleanupSession
	retryCleaned := false
	defer func() {
		if cleanupExhaust != nil {
			if err := cleanupExhaust(cleanupCtx); err != nil {
				s.Error("Failed to clean up Stork max-attempts profile: ", err)
			}
		}
		if cleanupRetry != nil && !retryCleaned {
			if err := cleanupRetry(cleanupCtx); err != nil {
				s.Error("Failed to clean up Stork retry profile: ", err)
			}
		}
	}()
	defer func() {
		if err := euicc.ResetMemory(cleanupCtx); err != nil {
			s.Error("Failed to reset test eUICC in cleanup: ", err)
		}
	}()

	const (
		correctCode   = "0909"
		incorrectCode = "9090"
	)

	// Case 1: Missing confirmation code -> wrong confirmation code -> retry with correct confirmation code.
	var acRetry stork.ActivationCode
	acRetry, cleanupRetry, err = stork.FetchStorkProfileWithCustomConfirmationCode(ctx, correctCode, 2)
	if err != nil {
		s.Fatal("Failed to fetch Stork profile for retry test: ", err)
	}

	s.Log("Step 1: Installing without confirmation code (expecting NeedConfirmationCode via ccRequiredFlag)")
	resp := euicc.Call(ctx, hermesconst.EuiccMethodInstallProfileFromActivationCode, string(acRetry), "")
	if !dbusutil.IsDBusError(resp.Err, hermesconst.ErrorNeedConfirmationCode) {
		s.Fatalf("Unexpected error on missing confirmation code: got %v, want %s", resp.Err, hermesconst.ErrorNeedConfirmationCode)
	}

	s.Log("Step 2: Installing with wrong confirmation code (expecting MalformedResponse with SGP.22 v2.5 code 304)")
	resp = euicc.Call(ctx, hermesconst.EuiccMethodInstallProfileFromActivationCode, string(acRetry), incorrectCode)
	if !dbusutil.IsDBusError(resp.Err, hermesconst.ErrorMalformedResponse) || !strings.Contains(resp.Err.Error(), "(304)") {
		s.Fatalf("Unexpected error on refused confirmation code: got %v, want %s containing (304)", resp.Err, hermesconst.ErrorMalformedResponse)
	}

	s.Log("Step 3: Retrying install on same activation code with correct confirmation code")
	resp = euicc.Call(ctx, hermesconst.EuiccMethodInstallProfileFromActivationCode, string(acRetry), correctCode)
	if resp.Err != nil {
		s.Fatal("Failed to install profile on retry with correct confirmation code: ", resp.Err)
	}
	if len(resp.Body) != 1 {
		s.Fatalf("InstallProfile resulted in unexpected response length: %d", len(resp.Body))
	}
	profilePath, ok := resp.Body[0].(dbus.ObjectPath)
	if !ok {
		s.Fatal("Could not parse D-Bus object path for installed profile")
	}
	if err := euicc.Call(ctx, hermesconst.EuiccMethodUninstallProfile, profilePath).Err; err != nil {
		s.Fatal("Failed to uninstall profile after confirmation code retry: ", err)
	}
	if err := cleanupRetry(ctx); err != nil {
		s.Log("Failed to eagerly clean up Stork retry profile: ", err)
	} else {
		retryCleaned = true
	}

	// Case 2: Exhausting maxConfirmationCodeAttempts resets local transaction state
	// while Stork closes the profile order server-side (no CancelSession on ES9+.GetBoundProfilePackage failure).
	var acExhaust stork.ActivationCode
	acExhaust, cleanupExhaust, err = stork.FetchStorkProfileWithCustomConfirmationCode(ctx, correctCode, 1)
	if err != nil {
		s.Fatal("Failed to fetch Stork profile for max-attempts test: ", err)
	}

	// In Stork, maxConfirmationCodeAttempts=1 allows 1 failed retry before closing
	// the order (throws REACH_MAX_CONFIRMATION_CODE_ATTEMPTS when attempts > max):
	// - Attempt 1 returns SGP.22 8.2.7 / 3.8 (Refused, code=304) -> ErrorMalformedResponse,
	//   keeping the profile order open for retry.
	// - Attempt 2 returns SGP.22 8.2.7 / 6.4 (Max retries exceeded, code=300) ->
	//   ErrorMalformedResponse; Lpa resets transaction_ locally (without
	//   CancelSession per SGP.22 v2.5) while Stork closes the order server-side.
	s.Log("Step 4: Exhausting maxConfirmationCodeAttempts=1 with wrong confirmation code")
	resp = euicc.Call(ctx, hermesconst.EuiccMethodInstallProfileFromActivationCode, string(acExhaust), incorrectCode)
	if !dbusutil.IsDBusError(resp.Err, hermesconst.ErrorMalformedResponse) || !strings.Contains(resp.Err.Error(), "(304)") {
		s.Fatalf("Attempt 1: unexpected error: got %v, want %s containing (304)", resp.Err, hermesconst.ErrorMalformedResponse)
	}

	resp = euicc.Call(ctx, hermesconst.EuiccMethodInstallProfileFromActivationCode, string(acExhaust), incorrectCode)
	if !dbusutil.IsDBusError(resp.Err, hermesconst.ErrorMalformedResponse) || !strings.Contains(resp.Err.Error(), "(300)") {
		s.Fatalf("Attempt 2: unexpected error: got %v, want %s containing (300)", resp.Err, hermesconst.ErrorMalformedResponse)
	}

	s.Log("Step 5: Verifying profile order is closed after max attempts exceeded")
	resp = euicc.Call(ctx, hermesconst.EuiccMethodInstallProfileFromActivationCode, string(acExhaust), correctCode)
	if !dbusutil.IsDBusError(resp.Err, hermesconst.ErrorMalformedResponse) {
		s.Fatalf("Unexpected error on closed profile order: got %v, want %s", resp.Err, hermesconst.ErrorMalformedResponse)
	}
	if err := hermes.CheckNumInstalledProfiles(ctx, euicc, 0); err != nil {
		s.Fatal("Expected 0 installed profiles after confirmation code test: ", err)
	}
}
