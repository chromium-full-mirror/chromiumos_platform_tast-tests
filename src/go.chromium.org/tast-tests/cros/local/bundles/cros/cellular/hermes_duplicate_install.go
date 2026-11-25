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

// reusableStorkTestProfileAC is a static reusable GSMA TS.48 TEST-class
// profile hosted on Stork (prod.smdp-plus.rsp.goog).
//
// Why this test deviates from dynamic stork.FetchStorkProfile:
// Stork's /gts/startGtsSession API only creates non-reusable "Android GTS
// test Profile" orders. Because Hermes flushes SendNotifications immediately
// upon installation, Stork transitions dynamic GTS orders to INSTALLED and
// rejects a second download at ES9+.AuthenticateClient before Hermes can
// reach EuiccCard::LoadBoundProfilePackage. A reusable profile allows Stork
// to serve the BPP a second time so the physical eUICC returns 0xBF37
// ErrorReason=9 (iccidAlreadyInUse) during sequential BPP loading.
const reusableStorkTestProfileAC = stork.SMDPActivationCodePrefix + "3TD6-8L82-HUE1-LVN6"

func init() {
	testing.AddTest(&testing.Test{
		Func:           HermesDuplicateInstall,
		Desc:           "Verifies SGP.22 v2.5 sequential LoadBoundProfilePackage ErrorReason=9 early-stop on duplicate ICCID and subsequent install recovery",
		Contacts:       []string{"chromeos-cellular-team@google.com", "ujjwalpande@google.com"},
		BugComponent:   "b:167157", // ChromeOS > Platform > Connectivity > Cellular
		LifeCycleStage: testing.LifeCycleOwnerMonitored,
		Attr:           []string{"group:cellular", "cellular_sim_test_esim", "cellular_unstable"},
		Fixture:        "cellularTestESIMSgp22V25",
		Timeout:        5 * time.Minute,
		TestBedDeps:    []string{tbdep.CellularModemState("NORMAL"), tbdep.Carrier("testesim")},
	})
}

// HermesDuplicateInstall verifies SGP.22 v2.5 sequential 1-APDU
// LoadBoundProfilePackage error handling on real eUICC hardware:
// re-installing an already-installed reusable Stork TS.48 profile triggers
// eUICC ErrorReason=9 (iccidAlreadyInUse) via per-APDU 0xBF37 ErrorResult
// scanning, surfaces org.chromium.Hermes.Error.Unknown containing "(9)"
// without colliding with ErrorTestProfileInProd or legacy MalformedResponse,
// flushes the inline notification, and leaves Hermes recoverable.
func HermesDuplicateInstall(ctx context.Context, s *testing.State) {
	euicc, _, err := hermes.GetEUICC(ctx, true)
	if err != nil {
		s.Fatal("Unable to get Hermes test eUICC: ", err)
	}

	cleanupCtx := ctx
	ctx, cancel := ctxutil.Shorten(ctx, stork.CleanupProfileTime+30*time.Second)
	defer cancel()

	// hermes.GetEUICC(ctx, true) only queries IsTestEuicc to locate the test
	// eUICC slot; enable UseTestCerts explicitly for Stork SM-DP+ TLS certs.
	if err := euicc.Call(ctx, hermesconst.EuiccMethodUseTestCerts, true).Err; err != nil {
		s.Fatal("Failed to use test certs: ", err)
	}

	// Register Stork recovery session cleanup BEFORE the eUICC reset defer so
	// LIFO execution wipes profiles (and delivers delete notifications) before
	// ending the Stork session.
	var cleanupRecovery stork.CleanupSession
	defer func() {
		if cleanupRecovery != nil {
			if err := cleanupRecovery(cleanupCtx); err != nil {
				s.Error("Failed to clean up recovery Stork profile: ", err)
			}
		}
	}()

	// Ensure both field-loaded test profiles (requires test mode enabled in
	// Lpa::ResetMemory) and operational profiles are wiped on exit, then
	// restore test mode to false last.
	defer func() {
		if err := euicc.Call(cleanupCtx, hermesconst.EuiccMethodSetTestMode, true).Err; err != nil {
			s.Error("Failed to enable test mode for cleanup reset: ", err)
		} else if err := euicc.Call(cleanupCtx, hermesconst.EuiccMethodResetMemory, hermesconst.ResetMemoryDeleteFieldLoadedTestProfiles).Err; err != nil {
			s.Error("Failed to reset field-loaded test profiles in cleanup: ", err)
		}
		if err := euicc.ResetMemory(cleanupCtx); err != nil {
			s.Error("Failed to reset operational profiles in cleanup: ", err)
		}
		if err := euicc.Call(cleanupCtx, hermesconst.EuiccMethodSetTestMode, false).Err; err != nil {
			s.Error("Failed to restore test mode to false in cleanup: ", err)
		}
	}()

	// Enable test mode before ResetMemory(ResetMemoryDeleteFieldLoadedTestProfiles)
	// because Lpa::ResetMemory rejects kDeleteFieldLoadedTestProfiles when
	// test_mode_enabled_ is false (e.g., after an earlier fixture test called
	// SetTestMode(false)).
	if err := euicc.Call(ctx, hermesconst.EuiccMethodSetTestMode, true).Err; err != nil {
		s.Fatal("Failed to enable test mode: ", err)
	}
	if err := euicc.Call(ctx, hermesconst.EuiccMethodResetMemory, hermesconst.ResetMemoryDeleteFieldLoadedTestProfiles).Err; err != nil {
		s.Fatal("Failed to reset field-loaded test profiles on test eUICC: ", err)
	}
	if err := euicc.ResetMemory(ctx); err != nil {
		s.Fatal("Failed to reset operational profiles on test eUICC: ", err)
	}

	// Step 1: Install the reusable Stork TS.48 profile (with test mode enabled).
	s.Log("Step 1: Installing reusable Stork TS.48 profile")

	resp := euicc.Call(ctx, hermesconst.EuiccMethodInstallProfileFromActivationCode, reusableStorkTestProfileAC, "")
	if resp.Err != nil {
		s.Fatal("Failed to install reusable Stork TS.48 profile: ", resp.Err)
	}
	if len(resp.Body) != 1 {
		s.Fatalf("Initial InstallProfile returned unexpected response length: %d", len(resp.Body))
	}
	profilePath, ok := resp.Body[0].(dbus.ObjectPath)
	if !ok {
		s.Fatal("Could not parse D-Bus object path for initial installed profile")
	}
	if err := hermes.CheckNumInstalledProfiles(ctx, euicc, 1); err != nil {
		s.Fatal("Expected 1 installed profile after initial install: ", err)
	}

	// Step 2: Re-attempt installation with the same reusable activation code
	// while the profile is still installed. Under SGP.22 v2.5,
	// LoadBoundProfilePackage stops on the first 0xBF37 ErrorResult with
	// ErrorReason=9 (iccidAlreadyInUse), flushes the inline notification, and
	// surfaces org.chromium.Hermes.Error.Unknown containing "(9)".
	s.Log("Step 2: Re-installing reusable profile to trigger LoadBoundProfilePackage ErrorReason=9")
	resp = euicc.Call(ctx, hermesconst.EuiccMethodInstallProfileFromActivationCode, reusableStorkTestProfileAC, "")
	isUnknownErr := dbusutil.IsDBusError(resp.Err, hermesconst.ErrorUnknown)
	hasBPPDetail := resp.Err != nil && strings.Contains(resp.Err.Error(), "EuiccCard LoadBoundProfilePackage") && strings.Contains(resp.Err.Error(), "(9)")
	if !isUnknownErr || !hasBPPDetail {
		s.Fatalf("Unexpected error on duplicate ICCID install: got %v, want %s containing EuiccCard LoadBoundProfilePackage (9)", resp.Err, hermesconst.ErrorUnknown)
	}
	if err := hermes.CheckNumInstalledProfiles(ctx, euicc, 1); err != nil {
		s.Fatal("Expected 1 installed profile after duplicate install rejection: ", err)
	}

	// Step 3: Uninstall the test profile, restore test mode to false, and
	// verify a fresh dynamic Stork Operational profile installs and uninstalls
	// cleanly without restarting Hermes.
	s.Log("Step 3: Uninstalling test profile and verifying recovery with a fresh Stork Operational profile")
	if err := euicc.Call(ctx, hermesconst.EuiccMethodUninstallProfile, profilePath).Err; err != nil {
		s.Fatal("Failed to uninstall initial test profile: ", err)
	}
	if err := hermes.CheckNumInstalledProfiles(ctx, euicc, 0); err != nil {
		s.Fatal("Expected 0 installed profiles after uninstalling initial test profile: ", err)
	}
	if err := euicc.Call(ctx, hermesconst.EuiccMethodSetTestMode, false).Err; err != nil {
		s.Fatal("Failed to disable test mode before recovery install: ", err)
	}

	var acRecovery stork.ActivationCode
	acRecovery, cleanupRecovery, err = stork.FetchStorkProfile(ctx)
	if err != nil {
		s.Fatal("Failed to fetch recovery Stork profile: ", err)
	}

	resp = euicc.Call(ctx, hermesconst.EuiccMethodInstallProfileFromActivationCode, string(acRecovery), "")
	if resp.Err != nil {
		s.Fatal("Follow-up install failed after duplicate-ICCID BPP error: ", resp.Err)
	}
	if len(resp.Body) != 1 {
		s.Fatalf("Follow-up InstallProfile returned unexpected response length: %d", len(resp.Body))
	}
	recoveredPath, ok := resp.Body[0].(dbus.ObjectPath)
	if !ok {
		s.Fatal("Could not parse D-Bus object path for recovered profile")
	}
	if err := euicc.Call(ctx, hermesconst.EuiccMethodUninstallProfile, recoveredPath).Err; err != nil {
		s.Fatal("Failed to uninstall recovered profile: ", err)
	}
	if err := hermes.CheckNumInstalledProfiles(ctx, euicc, 0); err != nil {
		s.Fatal("Expected 0 installed profiles after recovery uninstall: ", err)
	}
}
