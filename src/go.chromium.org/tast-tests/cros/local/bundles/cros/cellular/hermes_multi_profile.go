// Copyright 2021 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package cellular

import (
	"context"
	"time"

	"go.chromium.org/tast-tests/cros/common/hermesconst"
	"go.chromium.org/tast-tests/cros/local/hermes"
	"go.chromium.org/tast/core/ctxutil"
	"go.chromium.org/tast/core/testing"
)

func init() {
	testing.AddTest(&testing.Test{
		Func:         HermesMultiProfile,
		Desc:         "Iterates over profiles in an eUICC and enables them. At least 1 profile must be preinstalled",
		Contacts:     []string{"chromeos-cellular-team@google.com"},
		BugComponent: "b:167157", // ChromeOS > Platform > Connectivity > Cellular
		Attr:         []string{"group:cellular", "cellular_sim_prod_esim", "group:release-health", "release-health_cellular"},
		Fixture:      "cellular",
		Timeout:      10 * time.Minute,
	})
}

func HermesMultiProfile(ctx context.Context, s *testing.State) {
	// Reserve time to restore the initially enabled profile.
	cleanupCtx := ctx
	ctx, cancel := ctxutil.Shorten(ctx, time.Minute)
	defer cancel()

	euicc, _, err := hermes.GetEUICC(ctx, false)
	if err != nil {
		s.Fatal("Unable to get Hermes euicc: ", err)
	}

	profiles, err := euicc.InstalledProfiles(ctx, true)
	if err != nil {
		s.Fatal("Failed to get installed profiles: ", err)
	}
	if len(profiles) < 1 {
		s.Fatal("No profiles found on euicc. Expected atleast one installed profile")
	}

	s.Log("Looking for enabled profile before test begins")
	p, err := euicc.EnabledProfile(ctx)
	if err != nil {
		s.Fatal("Could not read profile status: ", err)
	}
	// Restore the initial eSIM state so that the test does not leave the DUT
	// with a different (possibly inactive) profile enabled, or with no profile
	// enabled, which breaks subsequent tests and lab SIM audits.
	defer func(ctx context.Context) {
		if err := euicc.RestoreEnabledProfile(ctx, p); err != nil {
			s.Error("Failed to restore initially enabled profile: ", err)
		}
	}(cleanupCtx)

	// Disable all profiles before starting the test
	if p != nil {
		s.Logf("Disabling profile %s", p.String())
		if err := p.Call(ctx, hermesconst.ProfileMethodDisable).Err; err != nil {
			s.Fatalf("Failed to disable %s: %s", p.String(), err)
		}
	}

	for _, profile := range profiles {
		s.Logf("Enabling profile %s", profile.String())
		if err := profile.Call(ctx, hermesconst.ProfileMethodEnable).Err; err != nil {
			s.Fatalf("Failed to enable %s: %s", profile.String(), err)
		}
		if err := hermes.CheckProperty(ctx, profile.DBusObject, hermesconst.ProfilePropertyState, int32(hermesconst.ProfileStateEnabled)); err != nil {
			s.Fatal("Failed to check profile state: ", err)
		}
		s.Logf("Disabling profile %s", profile.String())
		if err := profile.Call(ctx, hermesconst.ProfileMethodDisable).Err; err != nil {
			s.Fatalf("Failed to disable %s: %s", profile.String(), err)
		}
		if err := hermes.CheckProperty(ctx, profile.DBusObject, hermesconst.ProfilePropertyState, int32(hermesconst.ProfileStateDisabled)); err != nil {
			s.Fatal("Failed to check profile state: ", err)
		}
	}

	s.Log("Enabling profiles back to back without disabling them")
	for _, profile := range profiles {
		v, err := profile.IsTestProfile(ctx)
		if err != nil {
			s.Fatalf("Failed to check class of %s: %s", profile.String(), err)
		}
		if v {
			// certain eUICC's have trouble implicitly disabling test profiles
			// thus we skip them. These eUICC's will need a FW update.
			// Blocked on b/169946663. Workaround the issue since test profiles
			// are not visible to the user.
			continue
		}
		s.Logf("Enabling profile %s", profile.String())
		if err := profile.Call(ctx, hermesconst.ProfileMethodEnable).Err; err != nil {
			s.Fatalf("Failed to enable %s: %s", profile.String(), err)
		}
		if err := hermes.CheckProperty(ctx, profile.DBusObject, hermesconst.ProfilePropertyState, int32(hermesconst.ProfileStateEnabled)); err != nil {
			s.Fatal("Failed to check profile state: ", err)
		}
	}
}
