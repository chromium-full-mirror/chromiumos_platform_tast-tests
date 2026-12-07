// Copyright 2021 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package firmware

import (
	"context"
	"strconv"
	"strings"
	"time"

	"go.chromium.org/tast-tests/cros/common/servo"
	"go.chromium.org/tast-tests/cros/common/tbdep"
	"go.chromium.org/tast-tests/cros/remote/dut"
	"go.chromium.org/tast-tests/cros/remote/firmware"
	"go.chromium.org/tast-tests/cros/remote/firmware/fixture"
	"go.chromium.org/tast/core/errors"
	"go.chromium.org/tast/core/testing"
	"go.chromium.org/tast/core/testing/hwdep"
)

func init() {
	testing.AddTest(&testing.Test{
		Func: ECReboot,
		Desc: "Checks that device will reboot when EC gets the remote requests via UART",
		Contacts: []string{
			"chromeos-faft@google.com",
			"tij@google.com",
		},
		BugComponent: "b:792402", // ChromeOS > Platform > Enablement > Firmware > FAFT
		TestBedDeps:  tbdep.ServoPresentAndWorking,
		Attr:         []string{"group:firmware", "firmware_ec", "firmware_stressed", "firmware_meets_kpi", "firmware_ec_ro", "firmware_ec_rw"},
		Fixture:      fixture.NormalMode,
		Timeout:      20 * time.Minute,
		HardwareDeps: hwdep.D(hwdep.ChromeEC()),
	})
}
func ECReboot(ctx context.Context, s *testing.State) {
	h := s.FixtValue().(*fixture.Value).Helper
	if err := h.RequireServo(ctx); err != nil {
		s.Fatal("Failed to connect to servod")
	}
	if err := h.RequireConfig(ctx); err != nil {
		s.Fatal("Failed to get configs")
	}

	oldBootID, err := dut.ReadBootID(ctx, h.DUT.Conn())
	if err != nil {
		s.Fatal("Failed to fetch current boot ID: ", err)
	}

	initialCopy, err := h.Servo.GetString(ctx, servo.ECActiveCopy)
	if err != nil {
		s.Fatal("Failed to get initial EC active copy: ", err)
	}
	expectedCopyPrefix := "RO"
	if strings.HasPrefix(initialCopy, "RW") {
		expectedCopyPrefix = "RW"
	}

	hasEFS2, err := firmware.NewECTool(h.DUT, firmware.ECToolNameMain).HasEFS2(ctx)
	if err != nil {
		s.Log("Warning: failed to query EC EFS2 feature, assuming non-EFS2: ", err)
		hasEFS2 = false
	}
	s.Logf("Initial EC active copy: %q (expecting prefix %q), hasEFS2=%v", initialCopy, expectedCopyPrefix, hasEFS2)

	type wakeMode int
	const (
		wakeAuto wakeMode = iota
		wakePowerKey
		wakeReboot
	)

	type rebootTestCase struct {
		rebootName    string
		rebootCommand string
		wake          wakeMode
	}

	for _, tc := range []rebootTestCase{
		{"EC reboot", "reboot", wakeAuto},
		{"EC hard reboot", "reboot hard", wakeAuto},
		{"EC AP-off", "reboot ap-off", wakePowerKey},
		{"EC reboot from AP-off", "reboot ap-off", wakeReboot},
	} {
		if err := h.DUT.Conn().CommandContext(ctx, "sync").Run(); err != nil {
			s.Fatalf("Failed to sync before %s: %s", tc.rebootName, err)
		}

		h.DisconnectDUT(ctx)
		s.Logf("Rebooting via %s", tc.rebootName)
		start := time.Now()
		if err := h.Servo.RunECCommand(ctx, tc.rebootCommand); err != nil {
			s.Fatalf("Failed to reboot via %s: %s", tc.rebootName, err)
		}

		if tc.wake != wakeAuto {
			if err := waitForAPOff(ctx, h, tc.rebootName, hasEFS2 && expectedCopyPrefix == "RW"); err != nil {
				s.Fatalf("Failed waiting for AP-off after %s: %v", tc.rebootName, err)
			}
			switch tc.wake {
			case wakePowerKey:
				testing.ContextLog(ctx, "Pressing power key to turn on DUT")
				if err := h.Servo.KeypressWithDuration(ctx, servo.PowerKey, servo.Dur(h.Config.HoldPwrButtonPowerOn)); err != nil {
					s.Fatal("Failed to press power key on DUT: ", err)
				}
			case wakeReboot:
				testing.ContextLog(ctx, "Rebooting EC from AP-off to power on DUT")
				start = time.Now()
				if err := h.Servo.RunECCommand(ctx, "reboot"); err != nil {
					s.Fatalf("Failed to reboot EC from AP-off: %s", err)
				}
			default:
				s.Fatalf("Unexpected wake mode %d for %s", tc.wake, tc.rebootName)
			}
		}

		testing.ContextLog(ctx, "Waiting for S0 powerstate")
		if err := h.WaitForPowerStates(ctx, firmware.PowerStateInterval, firmware.PowerStateTimeout, "S0"); err != nil {
			s.Fatal("Failed to get S0 powerstate: ", err)
		}

		s.Log("Reestablishing connection to DUT")
		// Instanty run defer to cancel temporary context after it connects to ssh.
		func() {
			waitConnectCtx, cancelWaitConnect := context.WithTimeout(ctx, h.Config.DelayRebootToPing)
			defer cancelWaitConnect()
			if err := h.DUT.WaitConnect(waitConnectCtx); err != nil {
				s.Fatalf("Failed to reconnect to DUT after rebooting via %s: %s", tc.rebootName, err)
			}
		}()

		if err := h.Servo.CheckECActiveCopyMatch(ctx, expectedCopyPrefix); err != nil {
			s.Fatalf("Unexpected EC active copy after %s: %v", tc.rebootName, err)
		}

		newUptime, err := getECUptimeFromConsole(ctx, h)
		if err != nil {
			s.Fatal("Failed to get ec uptime: ", err)
		}
		elapsed := time.Since(start).Seconds()
		s.Logf("%s EC uptime: %.3fs, elapsed: %.3fs", tc.rebootName, newUptime, elapsed)

		// Allow 5% margin for EC low-frequency oscillator drift vs host clock.
		if newUptime > elapsed*1.05 {
			s.Fatalf("Expected uptime to reset after %s, uptime %.3fs, elapsed %.3fs", tc.rebootName, newUptime, elapsed)
		}

		newBootID, err := dut.ReadBootID(ctx, h.DUT.Conn())
		if err != nil {
			s.Fatal("Failed to fetch current boot ID: ", err)
		}

		if newBootID == oldBootID {
			s.Fatalf("Failed to reboot via %s, old boot ID (%s) is the same as new boot ID (%s)", tc.rebootName, oldBootID, newBootID)
		}

		oldBootID = newBootID
	}
}

func waitForAPOff(ctx context.Context, h *firmware.Helper, rebootName string, waitForEFS2RW bool) error {
	if err := h.WaitForPowerStates(ctx, firmware.PowerStateInterval, firmware.PowerStateTimeout, "G3", "S5"); err != nil {
		return errors.Wrap(err, "failed to get G3 or S5 powerstate")
	}
	if waitForEFS2RW {
		testing.ContextLog(ctx, "Waiting for EC to jump to RW via EFS2 while AP is off")
		if err := testing.Poll(ctx, func(ctx context.Context) error {
			activeCopy, err := h.Servo.GetString(ctx, servo.ECActiveCopy)
			if err != nil {
				return errors.Wrap(err, "failed to get ec_active_copy")
			}
			if !strings.HasPrefix(activeCopy, "RW") {
				return errors.Errorf("expected EC active copy RW after EFS2, got %q", activeCopy)
			}
			return nil
		}, &testing.PollOptions{Timeout: 20 * time.Second, Interval: time.Second}); err != nil {
			return errors.Wrap(err, "EC did not jump to RW in ap-off")
		}
	}
	// GoBigSleepLint: wait for EC boot and AP-off settle before power press
	if err := testing.Sleep(ctx, h.Config.ECBootToPwrButton); err != nil {
		return errors.Wrap(err, "failed to sleep for EC boot to power button delay")
	}
	powerState, err := h.Servo.GetECSystemPowerState(ctx)
	if err != nil {
		return errors.Wrap(err, "failed to verify power state remained in G3 or S5")
	}
	trimmedState := strings.TrimPrefix(powerState, "AP_POWER_STATE_")
	if !strings.EqualFold(trimmedState, "G3") && !strings.EqualFold(trimmedState, "S5") {
		return errors.Errorf("expected DUT to stay in G3 or S5 after %s, got %q", rebootName, powerState)
	}
	return nil
}

func getECUptimeFromConsole(ctx context.Context, h *firmware.Helper) (float64, error) {
	testing.ContextLog(ctx, "Getting current ec uptime")
	// Try using ectool uptimeinfo to get uptime.
	uptime, err := firmware.NewECTool(h.DUT, firmware.ECToolNameMain).GetECUptime(ctx)
	if err == nil {
		return uptime, nil
	}
	testing.ContextLog(ctx, "Failed to get uptime from ectool, falling back to ec console cmd 'gettime'")

	var out [][]string
	// If ectool uptimeinfo didn't work, try parsing from the ec console with gettime cmd.
	out, err = h.Servo.RunECCommandGetOutput(ctx, "gettime", []string{`Time:\s*\S+\s*=\s*(\d+\.\d+)\s*s`})
	if err != nil {
		// Many commands in ec console don't log uptime, powerinfo seems to generally work and doesn't
		// have very long output to that might get interrupted so it's a reasonable choice for teritary backup.
		testing.ContextLog(ctx, "Failed to get uptime from 'gettime' cmd, falling back to ec console cmd 'powerinfo'")
		out, err = h.Servo.RunECCommandGetOutput(ctx, "powerinfo", []string{`(\d+\.\d+) power state`})
		if err != nil {
			return -1.0, errors.Wrap(err, "failed to get uptime from ec")
		}
	}

	uptime, err = strconv.ParseFloat(out[0][1], 64)
	if err != nil {
		return -1.0, errors.Wrapf(err, "failed to parse ec uptime to float, got %s", out[0][1])
	}

	return uptime, nil
}
