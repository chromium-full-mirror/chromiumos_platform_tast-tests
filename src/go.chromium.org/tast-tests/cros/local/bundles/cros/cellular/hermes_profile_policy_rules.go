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
		Func:           HermesProfilePolicyRules,
		Desc:           "Verifies SGP.22 v2.5 Profile Policy Rules handling (pprUpdateControl allowed and PPR1/PPR2 verified via ES10b.GetRAT)",
		Contacts:       []string{"chromeos-cellular-team@google.com", "ujjwalpande@google.com"},
		BugComponent:   "b:167157", // ChromeOS > Platform > Connectivity > Cellular
		LifeCycleStage: testing.LifeCycleOwnerMonitored,
		Attr:           []string{"group:cellular", "cellular_sim_test_esim", "cellular_unstable"},
		Fixture:        "cellularTestESIMSgp22V25",
		Timeout:        10 * time.Minute,
		TestBedDeps:    []string{tbdep.CellularModemState("NORMAL"), tbdep.Carrier("testesim")},
	})
}

// HermesProfilePolicyRules verifies SGP.22 v2.5 Section 3.1.3 Steps 7-8 and
// SGP.23 v1.16 Section 4.4.20 Profile Policy Rules behavior:
//  1. A profile with only pprUpdateControl(0) (PPR_UPDATE_CONTROL) is not
//     rejected by LPA policy-rule validation (hermesconst.ErrorUnsupported)
//     and proceeds to BPP loading (if the physical eUICC rejects standalone
//     pprUpdateControl during EuiccCard LoadBoundProfilePackage, LPA flushes
//     the error notification and resets the transaction).
//  2. A profile with PPR1 (do not disable) when an operational profile is
//     already installed is rejected by the LPA with
//     hermesconst.ErrorUnsupported and cancels the session cleanly. Note: on a
//     test eUICC whose RAT (ES10b.GetRAT) does not authorize PPR1 at all, Step
//     7b rejects the profile before the installed-profile check (Step 7c); if
//     the RAT authorizes PPR1 (with or without consent), Step 7c rejects it.
//  3. A profile with PPR2 (do not delete) is checked against ES10b.GetRAT and
//     rejected with hermesconst.ErrorUnsupported on test eUICCs where PPR2 is
//     not authorized without user consent (either Step 7b RAT rejection or
//     Step 8 consentRequired rejection).
//  4. A follow-up normal operational profile download succeeds without
//     restarting Hermes, proving clean session cancellation and recovery.
func HermesProfilePolicyRules(ctx context.Context, s *testing.State) {
	euicc, _, err := hermes.GetEUICC(ctx, true)
	if err != nil {
		s.Fatal("Unable to get Hermes test eUICC: ", err)
	}

	cleanupCtx := ctx
	// At most 2 Stork profiles are active concurrently (baseline + PPR1 in Step 2)
	// because each step eagerly cleans up its Stork session(s); reserve 2x
	// CleanupProfileTime plus ResetMemory margin.
	ctx, cancel := ctxutil.Shorten(ctx, 2*stork.CleanupProfileTime+30*time.Second)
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
	var cleanupUpdateCtrl, cleanupOperational, cleanupPPR1, cleanupPPR2, cleanupRecovery stork.CleanupSession
	var updateCtrlCleaned, operationalCleaned, ppr1Cleaned, ppr2Cleaned, recoveryCleaned bool
	defer func() {
		type storkCleanup struct {
			name    string
			fn      stork.CleanupSession
			cleaned bool
		}
		for _, c := range []storkCleanup{
			{"recovery", cleanupRecovery, recoveryCleaned},
			{"PPR2", cleanupPPR2, ppr2Cleaned},
			{"PPR1", cleanupPPR1, ppr1Cleaned},
			{"baseline operational", cleanupOperational, operationalCleaned},
			{"PPR_UPDATE_CONTROL", cleanupUpdateCtrl, updateCtrlCleaned},
		} {
			if c.fn != nil && !c.cleaned {
				if err := c.fn(cleanupCtx); err != nil {
					s.Errorf("Failed to clean up Stork %s profile: %v", c.name, err)
				}
			}
		}
	}()
	defer func() {
		if err := euicc.ResetMemory(cleanupCtx); err != nil {
			s.Error("Failed to reset test eUICC in cleanup: ", err)
		}
	}()

	// Step 1: Verify pprUpdateControl(0) is not rejected with ErrorUnsupported by LPA PPR checks.
	s.Log("Step 1: Fetching and attempting to install Stork profile with PPR_UPDATE_CONTROL")
	var acUpdateCtrl stork.ActivationCode
	acUpdateCtrl, cleanupUpdateCtrl, err = stork.FetchProfileWithPolicyRules(ctx, []string{stork.PolicyRuleUpdateControl})
	if err != nil {
		s.Fatal("Failed to fetch Stork profile with PPR_UPDATE_CONTROL: ", err)
	}

	resp := euicc.Call(ctx, hermesconst.EuiccMethodInstallProfileFromActivationCode, string(acUpdateCtrl), "")
	if dbusutil.IsDBusError(resp.Err, hermesconst.ErrorUnsupported) {
		s.Fatal("LPA unexpectedly rejected PPR_UPDATE_CONTROL with ErrorUnsupported: ", resp.Err)
	}
	if resp.Err == nil {
		if len(resp.Body) != 1 {
			s.Fatalf("InstallProfile resulted in unexpected response length: %d", len(resp.Body))
		}
		updateCtrlPath, ok := resp.Body[0].(dbus.ObjectPath)
		if !ok {
			s.Fatal("Could not parse D-Bus object path for installed PPR_UPDATE_CONTROL profile")
		}
		if err := euicc.Call(ctx, hermesconst.EuiccMethodUninstallProfile, updateCtrlPath).Err; err != nil {
			s.Fatal("Failed to uninstall PPR_UPDATE_CONTROL profile: ", err)
		}
	} else if !dbusutil.IsDBusError(resp.Err, hermesconst.ErrorUnknown) || !strings.Contains(resp.Err.Error(), "EuiccCard LoadBoundProfilePackage") || !strings.Contains(resp.Err.Error(), "(15)") {
		s.Fatalf("Unexpected error from PPR_UPDATE_CONTROL profile install: got %v, want %s containing EuiccCard LoadBoundProfilePackage (15) or success", resp.Err, hermesconst.ErrorUnknown)
	} else {
		s.Log("Physical eUICC rejected standalone PPR_UPDATE_CONTROL during BPP load as expected: ", resp.Err)
	}
	if err := hermes.CheckNumInstalledProfiles(ctx, euicc, 0); err != nil {
		s.Fatal("Expected 0 installed profiles after PPR_UPDATE_CONTROL step: ", err)
	}
	if err := cleanupUpdateCtrl(ctx); err != nil {
		s.Log("Failed to eagerly clean up Stork PPR_UPDATE_CONTROL profile: ", err)
	} else {
		updateCtrlCleaned = true
	}

	// Step 2: Install an operational profile, then verify PPR1 (do not disable) is rejected with ErrorUnsupported.
	s.Log("Step 2: Installing baseline operational profile and verifying PPR1 rejection")
	var acOperational stork.ActivationCode
	acOperational, cleanupOperational, err = stork.FetchStorkProfile(ctx)
	if err != nil {
		s.Fatal("Failed to fetch baseline operational Stork profile: ", err)
	}

	resp = euicc.Call(ctx, hermesconst.EuiccMethodInstallProfileFromActivationCode, string(acOperational), "")
	if resp.Err != nil {
		s.Fatal("Failed to install baseline operational profile: ", resp.Err)
	}
	if len(resp.Body) != 1 {
		s.Fatalf("InstallProfile resulted in unexpected response length: %d", len(resp.Body))
	}
	installedPath, ok := resp.Body[0].(dbus.ObjectPath)
	if !ok {
		s.Fatal("Could not parse D-Bus object path for installed operational profile")
	}

	var acPPR1 stork.ActivationCode
	acPPR1, cleanupPPR1, err = stork.FetchProfileWithPolicyRules(ctx, []string{stork.PolicyRuleDoNotDisable})
	if err != nil {
		s.Fatal("Failed to fetch Stork profile with PPR1: ", err)
	}

	resp = euicc.Call(ctx, hermesconst.EuiccMethodInstallProfileFromActivationCode, string(acPPR1), "")
	if !dbusutil.IsDBusError(resp.Err, hermesconst.ErrorUnsupported) {
		s.Fatalf("Unexpected error installing PPR1 profile: got %v, want %s", resp.Err, hermesconst.ErrorUnsupported)
	}
	if err := cleanupPPR1(ctx); err != nil {
		s.Log("Failed to eagerly clean up Stork PPR1 profile: ", err)
	} else {
		ppr1Cleaned = true
	}

	// Uninstall the baseline operational profile before testing PPR2 against ES10b.GetRAT.
	if err := euicc.Call(ctx, hermesconst.EuiccMethodUninstallProfile, installedPath).Err; err != nil {
		s.Fatal("Failed to uninstall baseline operational profile: ", err)
	}
	if err := hermes.CheckNumInstalledProfiles(ctx, euicc, 0); err != nil {
		s.Fatal("Expected 0 installed profiles after uninstalling baseline operational profile: ", err)
	}
	if err := cleanupOperational(ctx); err != nil {
		s.Log("Failed to eagerly clean up baseline operational Stork profile: ", err)
	} else {
		operationalCleaned = true
	}

	// Step 3: Verify PPR2 (do not delete) queries ES10b.GetRAT and is rejected with ErrorUnsupported.
	s.Log("Step 3: Fetching and attempting to install Stork profile with PPR2")
	var acPPR2 stork.ActivationCode
	acPPR2, cleanupPPR2, err = stork.FetchProfileWithPolicyRules(ctx, []string{stork.PolicyRuleDoNotDelete})
	if err != nil {
		s.Fatal("Failed to fetch Stork profile with PPR2: ", err)
	}

	resp = euicc.Call(ctx, hermesconst.EuiccMethodInstallProfileFromActivationCode, string(acPPR2), "")
	if !dbusutil.IsDBusError(resp.Err, hermesconst.ErrorUnsupported) {
		s.Fatalf("Unexpected error installing PPR2 profile: got %v, want %s", resp.Err, hermesconst.ErrorUnsupported)
	}
	if err := cleanupPPR2(ctx); err != nil {
		s.Log("Failed to eagerly clean up Stork PPR2 profile: ", err)
	} else {
		ppr2Cleaned = true
	}

	// Step 4: Verify clean session recovery after PPR1/PPR2 cancellations without restarting Hermes.
	s.Log("Step 4: Installing and uninstalling a normal operational profile to verify session recovery")
	var acRecovery stork.ActivationCode
	acRecovery, cleanupRecovery, err = stork.FetchStorkProfile(ctx)
	if err != nil {
		s.Fatal("Failed to fetch Stork recovery profile: ", err)
	}

	resp = euicc.Call(ctx, hermesconst.EuiccMethodInstallProfileFromActivationCode, string(acRecovery), "")
	if resp.Err != nil {
		s.Fatal("Failed to install operational profile after PPR rejections (session recovery failed): ", resp.Err)
	}
	if len(resp.Body) != 1 {
		s.Fatalf("InstallProfile resulted in unexpected response length: %d", len(resp.Body))
	}
	recoveryPath, ok := resp.Body[0].(dbus.ObjectPath)
	if !ok {
		s.Fatal("Could not parse D-Bus object path for recovery profile")
	}
	if err := euicc.Call(ctx, hermesconst.EuiccMethodUninstallProfile, recoveryPath).Err; err != nil {
		s.Fatal("Failed to uninstall recovery profile: ", err)
	}
	if err := cleanupRecovery(ctx); err != nil {
		s.Log("Failed to eagerly clean up Stork recovery profile: ", err)
	} else {
		recoveryCleaned = true
	}

	if err := hermes.CheckNumInstalledProfiles(ctx, euicc, 0); err != nil {
		s.Fatal("Expected 0 installed profiles after PPR test: ", err)
	}
}
