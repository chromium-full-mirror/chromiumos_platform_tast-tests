// Copyright 2024 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package cellular

import (
	"context"
	"time"

	"go.chromium.org/tast-tests/cros/common/perf"
	"go.chromium.org/tast-tests/cros/common/shillconst"
	"go.chromium.org/tast-tests/cros/local/cellular"
	"go.chromium.org/tast-tests/cros/local/modemfwd"
	"go.chromium.org/tast-tests/cros/local/modemmanager"
	"go.chromium.org/tast/core/ctxutil"
	"go.chromium.org/tast/core/errors"
	"go.chromium.org/tast/core/testing"
	"go.chromium.org/tast/core/testing/cellularconst"
	"go.chromium.org/tast/core/testing/hwdep"
)

// powerUpTimeout is how long to wait for each of the Powered and Scanning
// properties after enabling cellular, on top of waiting for cellular to be
// enabled. Powering up from off takes about 30s on FM101 before the modem is
// back on the bus, longer than helper.Enable waits.
// Shared by the test body and the cleanup.
const powerUpTimeout = 90 * time.Second

func init() {
	testing.AddTest(&testing.Test{
		Func:         ModemPowerOffVerification,
		Desc:         "Verifies that modem can be powered off and then on properly",
		Contacts:     []string{"cros-cellular-core@google.com", "rmao@google.com"},
		BugComponent: "b:167157", // ChromeOS > Platform > Connectivity > Cellular
		Attr:         []string{"group:cellular", "cellular_unstable", "group:cellular_crosbolt", "cellular_crosbolt_perf_nightly"},
		Fixture:      "cellular",
		Timeout:      9 * time.Minute,
		HardwareDeps: hwdep.D(hwdep.CellularModemType(cellularconst.ModemTypeFM101)),
		SoftwareDeps: []string{"modemfwd"},
	})
}

func ModemPowerOffVerification(ctx context.Context, s *testing.State) {
	perfValues := perf.NewValues()
	helper := s.FixtValue().(*cellular.FixtData).Helper

	// Reserve time for the cleanup, so the modem is restored even if the test
	// body times out. This covers the main restore waits (finishing a disable,
	// shill dropping the modem, the modem powering up and connecting) plus
	// stopping modemfwd. The restore context is capped so that stopping
	// modemfwd always gets to run, even if a restore step hits its own worst
	// case.
	cleanupCtx := ctx
	ctx, cancel := ctxutil.Shorten(ctx, 4*time.Minute)
	defer cancel()

	// Whether the test may have stopped while shill was still disabling
	// cellular. The cleanup waits for that to finish only in that case, since
	// Scanning is also true while cellular is being enabled.
	disableInProgress := false

	defer func(ctx context.Context) {
		// Restore the modem before stopping modemfwd, since modemfwd is the one
		// powering the modem back on when cellular is enabled.
		// Keep time to stop modemfwd even if restoring takes all the rest.
		restoreCtx, restoreCancel := ctxutil.Shorten(ctx, 10*time.Second)
		defer restoreCancel()
		if err := restoreModemAfterPowerOff(restoreCtx, helper, disableInProgress); err != nil {
			s.Error("Failed to restore the modem: ", err)
		}
		if _, err := modemfwd.Stop(ctx); err != nil {
			s.Error("Failed to stop modemfwd: ", err)
		}
	}(cleanupCtx)

	// Modemfwd is initially stopped in the fixture setup. start it for modem power
	// on off
	if err := modemfwd.StartAndWaitForQuiescence(ctx); err != nil {
		s.Fatal("Modemfwd failed during initialization (precondition): ", err)
	}

	if err := helper.EnsureEnabled(ctx); err != nil {
		s.Fatal("Modem EnsureEnabled failed (precondition): ", err)
	}

	// Disable cellular fails in case a modem start is in progress. Retry solves the issue.
	disableInProgress = true
	if err := testing.Poll(ctx, func(ctx context.Context) error {
		if _, err := helper.Disable(ctx); err != nil {
			s.Log("Failed to disable modem, retrying: ", err)
			return err
		}
		return nil
	}, &testing.PollOptions{
		// Disable waits for shill properties internally, so keep the timeout
		// well above how long a single successful Disable takes.
		Timeout:  time.Minute,
		Interval: 2 * time.Second,
	}); err != nil {
		s.Fatal("Failed to disable modem: ", err)
	}
	// helper.Disable returns once Scanning is false, i.e. the disable is done.
	disableInProgress = false

	// Modem is expected to be turned off when the power off hysteresis
	// timer expires after modem is disabled.
	s.Log("Checking to make sure modem disappears from the bus")
	if err := testing.Poll(ctx, func(ctx context.Context) error {
		present, err := modemmanager.IsModemPresent(ctx)
		if err != nil {
			return err
		}
		if present {
			return errors.New("modem did not disappear")
		}
		return nil
	}, &testing.PollOptions{
		Timeout:  2 * time.Minute,
		Interval: 500 * time.Millisecond,
	}); err != nil {
		s.Fatal("Modem power off failed: ", err)
	}
	if err := waitForShillToDropModem(ctx, helper); err != nil {
		s.Fatal("Shill did not drop the powered off modem: ", err)
	}

	s.Log("Confirmed modem is powered off. Now enable cellular to turn on the modem")
	// |powerUpTime|: time from power up is triggered to the modem is
	// in enabled state.
	powerUpTime, err := helper.EnableWithTimeout(ctx, powerUpTimeout)
	if err != nil {
		s.Fatal("Failed to enable modem: ", err)
	}
	s.Logf("Modem power up time (till reaching enabled state): %5.2f(s)", powerUpTime.Seconds())

	perfValues.Append(perf.Metric{
		Name:      "modem_power_up_time",
		Unit:      "seconds",
		Direction: perf.SmallerIsBetter,
		Multiple:  true,
	}, powerUpTime.Seconds())

	if err := perfValues.Save(s.OutDir()); err != nil {
		s.Fatal("Failed saving perf data: ", err)
	}
}

// waitForShillToDropModem waits for shill to clear the cellular Device's
// DBus.Object after ModemManager stopped exporting the modem. Shill drops the
// modem a bit after ModemManager does, and enabling cellular before that makes
// shill try to start the removed modem instead of waiting for it to be powered
// up, which fails the enable.
func waitForShillToDropModem(ctx context.Context, helper *cellular.Helper) error {
	return helper.Device.WaitForProperty(ctx, shillconst.DevicePropertyDBusObject, "", 10*time.Second)
}

// restoreModemAfterPowerOff enables cellular, which waits for the modem to come
// back, and connects to the default cellular service, so the modem is left
// powered on and attached to the network. disableInProgress tells whether the
// test may have stopped while shill was still disabling cellular.
func restoreModemAfterPowerOff(ctx context.Context, helper *cellular.Helper, disableInProgress bool) error {
	const (
		disableDoneTimeout = 30 * time.Second
		modemCheckTimeout  = 5 * time.Second
		connectTimeout     = 60 * time.Second
	)

	// Shill rejects enabling while it is disabling, and EnableWithTimeout does
	// not check the EnableTechnology error, so wait for the disable to finish.
	if disableInProgress {
		if err := helper.Device.WaitForProperty(ctx, shillconst.DevicePropertyScanning, false, disableDoneTimeout); err != nil {
			return errors.Wrap(err, "failed to wait for an ongoing cellular disable to finish")
		}
	}
	// The test may have stopped after the modem was powered off but before
	// shill dropped it. IsModemPresent waits for the ModemManager service until
	// its context expires, so bound it.
	checkCtx, checkCancel := context.WithTimeout(ctx, modemCheckTimeout)
	present, err := modemmanager.IsModemPresent(checkCtx)
	checkCancel()
	if err == nil && !present {
		if err := waitForShillToDropModem(ctx, helper); err != nil {
			return errors.Wrap(err, "shill did not drop the powered off modem")
		}
	}
	if _, err := helper.EnableWithTimeout(ctx, powerUpTimeout); err != nil {
		return errors.Wrap(err, "failed to enable cellular")
	}
	service, err := helper.FindServiceForDevice(ctx)
	if err != nil {
		return errors.Wrap(err, "failed to find the default cellular service")
	}
	if err := helper.ConnectToServiceWithTimeout(ctx, service, connectTimeout); err != nil {
		return errors.Wrap(err, "failed to connect to the default cellular service")
	}
	return nil
}
