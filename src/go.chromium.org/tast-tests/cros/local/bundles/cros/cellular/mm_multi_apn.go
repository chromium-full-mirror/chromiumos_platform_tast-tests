// Copyright 2022 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package cellular

import (
	"context"
	"time"

	"github.com/godbus/dbus/v5"

	"go.chromium.org/tast-tests/cros/common/mmconst"
	"go.chromium.org/tast-tests/cros/local/cellular"
	"go.chromium.org/tast-tests/cros/local/modemmanager"
	"go.chromium.org/tast-tests/cros/local/upstart"
	"go.chromium.org/tast/core/ctxutil"
	"go.chromium.org/tast/core/testing"
)

func init() {
	testing.AddTest(&testing.Test{
		Func:           MMMultiApn,
		LifeCycleStage: testing.LifeCycleOwnerMonitored,
		Desc:           "Verifies that Modem Manager supports multiple concurrent APN connections(multiplex)",
		Contacts:       []string{"chromeos-cellular-team@google.com", "andrewlassalle@google.com"},
		BugComponent:   "b:167157", // ChromeOS > Platform > Connectivity > Cellular
		Attr:           []string{"group:cellular", "cellular_amari_callbox", "group:release-health", "release-health_cellular"},
		Fixture:        "cellularModemManager",
		// The default 2 minutes for the test body plus 30 seconds reserved for cleanup.
		Timeout: 2*time.Minute + 30*time.Second,
	})
}

// MMMultiApn Test
func MMMultiApn(ctx context.Context, s *testing.State) {
	modem, err := modemmanager.NewModem(ctx)
	if err != nil {
		s.Fatal("Failed to create Modem: ", err)
	}
	// Clear the attach APN to use the default attach APN
	if err := modem.SetInitialEpsBearerSettings(ctx, map[string]interface{}{"apn": ""}); err != nil {
		testing.ContextLog(ctx, "Failed to clear the initial EPS bearer settings: ", err)
	}
	if err := modem.EnsureRegistered(ctx); err != nil {
		s.Fatal("Modem not registered: ", err)
	}
	operatorID, gid1, err := modem.GetOperatorAndGid1Identifiers(ctx)
	if err != nil {
		s.Fatal("Cannot get the Operator and GID1 Identifiers: ", err)
	}
	knownAPNs, err := cellular.GetKnownAPNsForOperator(operatorID, gid1)
	if err != nil {
		s.Fatal("Cannot find known APNs: ", err)
	}

	// Shorten deadline to leave time for cleanup. Disconnecting up to
	// MaxActiveMultiplexedBearers bearers and restarting ModemManager can take
	// several seconds, so reserve enough time for it even if the test times out.
	cleanupCtx := ctx
	ctx, cancel := ctxutil.Shorten(ctx, 30*time.Second)
	defer func(ctx context.Context) {
		s.Log("Disconnect")
		if err := modem.DisconnectAll(ctx); err != nil {
			testing.ContextLog(ctx, "Modem disconnect failed with: ", err)
		}
		if err := modem.DeleteAllBearers(ctx, modem); err != nil {
			testing.ContextLog(ctx, "Failed to delete bearers: ", err)
		}
		// The attach APN is stored in the modem, so restore the default one.
		if err := modem.SetInitialEpsBearerSettings(ctx, map[string]interface{}{mmconst.BearerPropertyApn: ""}); err != nil {
			testing.ContextLog(ctx, "Failed to clear the initial EPS bearer settings: ", err)
		}
		// Restart ModemManager, since te multiplex feature is still experimental in ChromeOS.
		testing.ContextLogf(ctx, "Restarting : %q", modemmanager.JobName)
		if err := upstart.RestartJob(ctx, modemmanager.JobName); err != nil {
			testing.ContextLogf(ctx, "Failed to restart job: %q, %s", modemmanager.JobName, err)
		}
		if _, err := modemmanager.NewModem(ctx); err != nil {
			testing.ContextLog(ctx, "Modem not exported after restarting ModemManager: ", err)
		}
	}(cleanupCtx)
	defer cancel()

	maxActiveBearers, err := modem.GetMaxActiveMultiplexedBearers(ctx, modem)
	if err != nil {
		s.Fatal("Failed to get MaxActiveMultiplexedBearers: ", err)
	}

	var bearerPaths = []dbus.ObjectPath{}
	usedApns := map[string]struct{}{}
	for _, knownAPN := range knownAPNs {
		mmApnInfo := knownAPN.GetAPNForModemManager()
		apnName := mmApnInfo[mmconst.BearerPropertyApn].(string)
		// Check if the APN was already used, since there are multiple entries per APN name.
		if _, exists := usedApns[apnName]; exists {
			continue
		}
		// Set the multiplex property
		mmApnInfo[mmconst.BearerPropertyMultiplex] = mmconst.BearerMultiplexSupportRequested
		testing.ContextLogf(ctx, "Creating connection number: %d with APN: %q", len(bearerPaths)+1, mmApnInfo)
		mmApnInfo[mmconst.BearerPropertyApnType] = mmconst.BearerAPNTypeDefault
		path, err := modem.Connect(ctx, mmApnInfo)
		if err != nil {
			s.Fatal("Modem connect failed with error: ", err)
		}
		testing.ContextLogf(ctx, "Created connection #%d with APN: %q on bearer: %q", len(bearerPaths)+1, apnName, path)
		bearerPaths = append(bearerPaths, path)
		usedApns[apnName] = struct{}{}
		// Check that all bearers are still connected.
		for _, bearerPath := range bearerPaths {
			bearerProps, err := modem.GetBearerProperties(ctx, bearerPath)
			if err != nil {
				s.Fatal("Failed to read bearer properties: ", err)
			}
			connected, err := bearerProps.GetBool(mmconst.BearerPropertyConnected)
			if err != nil {
				s.Fatal("Missing connected property: ", err)
			}
			if !connected {
				s.Fatalf("Bearer %q is not connected: %q", bearerPath, err)
			}
		}
		// The list of known APNs could be larger than maxActiveBearers. In that case, the test
		// should not try to create more bearers than the maximum supported by the modem.
		if uint32(len(bearerPaths)) >= maxActiveBearers {
			break
		}
	}
}
