// Copyright 2022 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package firmware

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	fwCommon "go.chromium.org/tast-tests/cros/common/firmware"
	"go.chromium.org/tast-tests/cros/common/servo"
	"go.chromium.org/tast-tests/cros/common/tbdep"
	"go.chromium.org/tast-tests/cros/remote/firmware"
	"go.chromium.org/tast-tests/cros/remote/firmware/fixture"

	"go.chromium.org/tast/core/ctxutil"
	"go.chromium.org/tast/core/errors"
	"go.chromium.org/tast/core/ssh"
	"go.chromium.org/tast/core/testing"
	"go.chromium.org/tast/core/testing/hwdep"
)

func init() {
	testing.AddTest(&testing.Test{
		Func: FwmpDevDisableBoot,
		Desc: "Verify that firmware management parameters (FWMP) can restrict developer mode",
		Contacts: []string{
			"chromeos-faft@google.com",
		},
		BugComponent: "b:792402", // ChromeOS > Platform > Enablement > Firmware > FAFT
		TestBedDeps:  tbdep.ServoPresentAndWorking,
		Attr:         []string{"group:firmware", "firmware_bios", "firmware_enabled", "firmware_meets_kpi", "firmware_stressed", "firmware_bios_ro", "firmware_bios_rw"},
		Timeout:      30 * time.Minute,
		Fixture:      fixture.DevMode,
		HardwareDeps: hwdep.D(hwdep.ChromeEC()),
		SoftwareDeps: []string{"tpm2"},
	})
}

func FwmpDevDisableBoot(ctx context.Context, s *testing.State) {
	v := s.FixtValue().(*fixture.Value)
	h := v.Helper

	if err := h.RequireServo(ctx); err != nil {
		s.Fatal("Failed to init servo: ", err)
	}

	setFWMP := func(ctx context.Context, flags string) error {
		// TODO(b/273767236): Some models failed in holding the FWMP flags
		// without a 30 secs delay after boot-up.
		s.Logf("Sleeping for %s", 30*time.Second)
		// GoBigSleepLint: This is a temporary sleep until a better solution can be found.
		if err := testing.Sleep(ctx, 30*time.Second); err != nil {
			return errors.Wrap(err, "failed to sleep")
		}

		// Ensure any same-boot developer-disable FWMP latch is cleared before
		// setting FWMP.
		if err := s.DUT().Conn().CommandContext(ctx, "sh", "-c",
			"if [ -e /run/lockbox/fwmp_locked_flags ]; then "+
				"rm -f /run/lockbox/fwmp_locked_flags && "+
				"restart device_managementd && "+
				"gdbus wait --system org.chromium.DeviceManagement; "+
				"fi").Run(ssh.DumpLogOnError); err != nil {
			return errors.Wrap(err, "failed to reset device_managementd FWMP latch")
		}

		// Set FWMP flags in a poll to increase the chances of success.
		s.Log("Setting firmware management parameters")
		reOwnerPassword := regexp.MustCompile(`flags:\s*(0|1)`)
		var currentFlagVal [][]byte
		if err := testing.Poll(ctx, func(ctx context.Context) error {
			if err := s.DUT().Conn().CommandContext(ctx, "device_management_client", "--action=set_firmware_management_parameters", "--flags=0x"+flags).Run(ssh.DumpLogOnError); err != nil {
				return errors.Wrapf(err, "failed to set firmware management parameters with flags 0x%s", flags)
			}

			// Verify the flags have been set as expected.
			out, err := s.DUT().Conn().CommandContext(ctx, "device_management_client", "--action=get_firmware_management_parameters").Output(ssh.DumpLogOnError)
			if err != nil {
				return errors.Wrap(err, "failed to get firmware management parameter flags")
			}

			currentFlagVal = reOwnerPassword.FindSubmatch(out)
			if currentFlagVal == nil {
				return errors.Errorf("no match found with regex %q in the following output: %s", reOwnerPassword, out)
			}
			if string(currentFlagVal[1]) != flags {
				return errors.Wrapf(err, "flags haven't been set correctly: expected flags to be %q but got the following output: %s", flags, string(out))
			}

			return nil
		}, &testing.PollOptions{Timeout: 25 * time.Second, Interval: 3 * time.Second}); err != nil {
			return err
		}

		return nil
	}

	ms, err := firmware.NewModeSwitcher(ctx, h)
	if err != nil {
		s.Fatal("Failed to create mode switcher: ", err)
	}

	reOwnerPassword := regexp.MustCompile(`is_owner_password_present: (\S*)`)
	checkReadyForFWMP := func(ctx context.Context) error {
		out, err := s.DUT().Conn().CommandContext(ctx, "tpm_manager_client", "status", "--nonsensitive").Output(ssh.DumpLogOnError)
		if err != nil {
			return errors.Wrap(err, "failed to get TPM status")
		}
		ownerPasswordState := reOwnerPassword.FindSubmatch(out)
		if ownerPasswordState == nil {
			return errors.Errorf("no match found with regex %q in the following output: %s", reOwnerPassword, out)
		}
		if string(ownerPasswordState[1]) != "true" {
			return errors.Errorf("TPM owner password is not present: %s", string(out))
		}

		statusOut, err := s.DUT().Conn().CommandContext(ctx, "device_management_client", "--action=install_attributes_get_status").Output(ssh.DumpLogOnError)
		if err != nil {
			return errors.Wrap(err, "failed to get install attributes status")
		}
		if status := strings.TrimSpace(string(statusOut)); status != "FIRST_INSTALL" {
			return errors.Errorf("install attributes status is %q, want FIRST_INSTALL", status)
		}
		return nil
	}

	// Setting FWMP requires TPM owner password to be present and install
	// attributes to be in FIRST_INSTALL state. If a prior test finalized
	// install attributes or cleared the owner password, clear the TPM and
	// re-take ownership first.
	if err := checkReadyForFWMP(ctx); err != nil {
		s.Logf("DUT not ready for setting FWMP (%v); clearing TPM and taking ownership", err)
		if err := s.DUT().Conn().CommandContext(ctx, "crossystem", "clear_tpm_owner_request=1").Run(ssh.DumpLogOnError); err != nil {
			s.Fatal("Failed to set clear_tpm_owner_request=1: ", err)
		}
		if err := ms.ModeAwareReboot(ctx, firmware.WarmReset); err != nil {
			s.Fatal("Failed to reboot DUT to clear TPM: ", err)
		}
		if err := s.DUT().Conn().CommandContext(ctx, "tpm_manager_client", "take_ownership").Run(ssh.DumpLogOnError); err != nil {
			s.Fatal("Failed to take TPM ownership: ", err)
		}
		if err := testing.Poll(ctx, checkReadyForFWMP, &testing.PollOptions{Timeout: 2 * time.Minute, Interval: 3 * time.Second}); err != nil {
			s.Fatal("TPM and install attributes did not become ready after TPM clear: ", err)
		}
	}

	if h.HasAPFwState {
		closeUART, err := h.Servo.EnableUARTCapture(ctx, servo.ECUARTCapture)
		if err != nil {
			s.Fatal("Failed to enable capture EC UART: ", err)
		}
		defer func() {
			if err := closeUART(ctx); err != nil {
				s.Error("Failed to cancel capture EC UART: ", err)
			}
		}()
	}

	cleanupCtx := ctx
	ctx, cancel := ctxutil.Shorten(ctx, 10*time.Minute)
	defer cancel()

	// Set DUT in "dev mode enable" state by setting TPM flags to "0x0" at the end of the test.
	defer func(cleanupCtx context.Context) {
		s.Log("Verifying DUT is reachable")
		if !h.DUT.Connected(cleanupCtx) {
			if err := h.Servo.SetPowerState(ctx, servo.PowerStateReset); err != nil {
				s.Fatal("Failed to set power_state to reset: ", err)
			}

			if h.HasAPFwState {
				if err := h.DetectFirmwareScreen(ctx, h.Config.FirmwareScreen, fwCommon.DeveloperToNorm); err != nil {
					s.Error("Failed to detect DeveloperToNorm screen: ", err)
				}
			} else {
				s.Log("Waiting for DUT to reach the firmware screen")
				if err := h.WaitFirmwareScreen(ctx, h.Config.FirmwareScreen); err != nil {
					s.Fatal("Failed to get to firmware screen: ", err)
				}
			}

			if err := confirmContinueToNorm(ctx, h, ms); err != nil {
				s.Fatal("Failed to confirm continue to norm: ", err)
			}
		}

		s.Log("Reverting the 'dev mode disable' state on DUT at the end of test")
		if err := setFWMP(cleanupCtx, "0"); err != nil {
			s.Fatal("Failed while taking ownership and setting flags at the end of test: ", err)
		}

		// Save the firmware log file for upload to Testhaus at the end of the test.
		output, err := h.Reporter.CatFile(ctx, "/sys/firmware/log")
		if err != nil {
			s.Fatal("Failed to read firmware log: ", err)
		}
		destPath := filepath.Join(s.OutDir(), "firmware.log")
		if err := os.WriteFile(destPath, []byte(output), 0666); err != nil {
			s.Fatal("Failed to write firmware log: ", err)
		}
	}(cleanupCtx)

	// Set DUT in "dev mode disable" state by setting TPM flags to "0x1".
	if err := setFWMP(ctx, "1"); err != nil {
		s.Fatal("Failed while taking ownership and setting flags: ", err)
	}

	ownershipData, err := s.DUT().Conn().CommandContext(ctx, "hwsec-ownership-id", "id").Output(ssh.DumpLogOnError)
	if err != nil {
		s.Fatal("Failed to get ownership ID: ", err)
	}
	ownershipID := strings.TrimSpace(string(ownershipData))

	s.Log("Preserving developer tools")
	if err := s.DUT().Conn().CommandContext(ctx, "/usr/local/bin/preserve_dev_image").Run(); err != nil {
		s.Fatal("Failed to preserve developer tools: ", err)
	}

	s.Log("Attempting reboot into dev mode")
	if err := h.Servo.SetPowerState(ctx, servo.PowerStateWarmReset); err != nil {
		s.Fatal("Failed to set power_state to reset: ", err)
	}

	waitDisconnectCtx, cancelWaitConnect := context.WithTimeout(ctx, 1*time.Minute)
	defer cancelWaitConnect()
	if err := h.DUT.WaitUnreachable(waitDisconnectCtx); err != nil {
		s.Fatal("Failed to wait for DUT to become unreachable: ", err)
	}

	if h.HasAPFwState {
		if err := h.DetectFirmwareScreen(ctx, h.Config.FirmwareScreen, fwCommon.DeveloperToNorm); err != nil {
			s.Error("Failed to detect DeveloperToNorm screen: ", err)
		}
	} else {
		s.Log("Waiting for DUT to reach the firmware screen")
		if err := h.WaitFirmwareScreen(ctx, h.Config.FirmwareScreen); err != nil {
			s.Fatal("Failed to get to firmware screen: ", err)
		}
	}

	if err := ms.BypassDevMode(ctx); err != nil {
		s.Fatal("Failed to Bypass DevMode: ", err)
	}

	connectCtx, cancel := context.WithTimeout(ctx, h.Config.DelayRebootToPing)
	defer cancel()
	if err := h.WaitConnect(connectCtx); err != nil {
		// Expect DUT to be disconnected and stuck at the DeveloperToNorm screen.
		if ctx.Err() != nil || !errors.Is(err, context.DeadlineExceeded) {
			s.Fatal("Unexpected error occurred while attempting to boot DUT: ", err)
		}

		s.Log("Found DUT stuck at DeveloperToNorm screen")
		if h.Config.ModeSwitcherType == firmware.TabletDetachableSwitcher {
			s.Log("Verifying if 'Cancel' option is available")
			navigate, err := firmware.NewMenuNavigator(ctx, h)
			if err != nil {
				s.Fatal("Failed to create a new menu navigator: ", err)
			}

			s.Log("Moving to the topmost option")
			if err := firmware.MoveTo(ctx, h, navigate, 3, 0); err != nil {
				s.Fatal("Failed to move to the topmost option: ", err)
			}

			s.Log("Moving two options down")
			if err := firmware.MoveTo(ctx, h, navigate, 0, 2); err != nil {
				s.Fatal("Failed to move two options down: ", err)
			}

			if err := navigate.SelectOption(ctx); err != nil {
				s.Fatal("Failed to select option: ", err)
			}

			// If 'Cancel' option is available, moving two options down navigates to 'Power Off'
			// If 'Cancel' option is disabled, moving two options down navigates to 'Language'
			if err := h.WaitForPowerStates(ctx, firmware.PowerStateInterval, firmware.PowerStateTimeout, "G3"); err != nil {
				if ctx.Err() != nil || !errors.Is(err, context.DeadlineExceeded) {
					s.Fatal("Unexpected error when expecting the DUT at S0: ", err)
				}
			} else {
				s.Fatal("Got DUT at G3, the 'Cancel' option was found present unexpectedly")
			}
		}

		s.Log("Attempting boot into normal mode")
		if err := confirmContinueToNorm(ctx, h, ms); err != nil {
			s.Fatal("Failed to confirm continue to norm: ", err)
		}
	}

	// Check boot mode after the reboot.
	mode, err := h.Reporter.CurrentBootMode(ctx)
	if err != nil {
		s.Fatal("Failed to check boot mode: ", err)
	}
	if mode == fwCommon.BootModeDev {
		// Read the firmware log.
		out, err := h.Reporter.CatFile(ctx, "/sys/firmware/log")
		if err != nil {
			s.Fatal("Failed to read firmware log: ", err)
		}
		re := regexp.MustCompile(`[vboot_draw_|vb2ex_display_ui|ui_display].*screen=0x([0-9a-f]+),?` +
			`\s+locale=\d+,?\s+(selected_item=\d+|selected_index=\d+)?`)
		screensVisited := re.FindAllStringSubmatch(out, -1)
		// Map firmware screen ids to respective names for readability.
		var fwScreenNames = map[fwCommon.FwScreenID]string{
			// Legacy clamshell UI.
			fwCommon.LegacyBlank:            "blank",
			fwCommon.LegacyDeveloperWarning: "developerWarning",
			fwCommon.LegacyDeveloperToNorm:  "developerToNorm",
			// Legacy menu UI.
			fwCommon.LegacyDeveloperWarningMenu: "developerWarningMenu",
			fwCommon.LegacyDeveloperMenu:        "developerMenu",
			fwCommon.LegacyDeveloperToNormMenu:  "developerToNormMenu",
			fwCommon.LegacyLanguagesMenu:        "languagesMenu",
			// Menu UI.
			fwCommon.AdvancedOptions: "advancedOptions",
			fwCommon.LanguageSelect:  "languageSelect",
			fwCommon.DebugInfo:       "debugInfo",
			fwCommon.FirmwareLog:     "firmwareLog",
			fwCommon.DeveloperMode:   "developerMode",
			fwCommon.DeveloperToNorm: "developerToNorm",
		}
		var foundScreens []string
		for _, screen := range screensVisited {
			if len(screen) != 3 {
				s.Fatal("Found unexpected matches: ", screen)
			}
			screenNumber, err := strconv.ParseInt(screen[1], 16, 64)
			if err != nil {
				s.Fatalf("Failed to parse screen number for %s: %v", screen[1], err)
			}
			if name, ok := fwScreenNames[fwCommon.FwScreenID(screenNumber)]; ok {
				foundScreens = append(foundScreens, fmt.Sprintf("%s, %s", name, screen[2]))
			} else {
				foundScreens = append(foundScreens, fmt.Sprintf("screen=0x%s, %s", screen[1], screen[2]))
			}
		}

		// Document the result of fwmp when DUT boots unexpectedly into dev mode.
		combinedOutput, err := s.DUT().Conn().CommandContext(ctx, "device_management_client", "--action=get_firmware_management_parameters").CombinedOutput(ssh.DumpLogOnError)
		if err != nil {
			s.Logf("Running 'device_management_client' on DUT failed: %v, and received: %s", err, combinedOutput)
		} else {
			s.Logf("Got current fwmp result: %s", combinedOutput)
		}

		s.Fatalf("DUT booted unexpectedly into dev mode after FWMP flags set to 0x1, and went through the following firmware screens: %s", strings.Join(foundScreens, "; "))
	}

	// Confirm TPM ownership changed.
	s.Log("Checking that TPM ownership changed at the end of the test")
	if err = s.DUT().Conn().CommandContext(ctx, "hwsec-ownership-id", "diff", "--id="+ownershipID).Run(ssh.DumpLogOnError); err != nil {
		s.Fatal("While checking TPM ownership: ", err)
	}
}

// confirmContinueToNorm attempts to boot the DUT to normal mode
// when dev mode is blocked by the fwmp flags.
func confirmContinueToNorm(ctx context.Context, h *firmware.Helper, ms *firmware.ModeSwitcher) error {
	menuNavigator, err := firmware.NewMenuNavigator(ctx, h)
	if err != nil {
		return errors.Wrap(err, "failed to create a new menu navigator")
	}

	testing.ContextLog(ctx, "Bypassing DeveloperToNorm screen")
	switch h.Config.ModeSwitcherType {
	case firmware.MenuSwitcher:
		// When dev mode is blocked by the fwmp flags, we have observed
		// different scenarios at the DeveloperToNorm screen. Depending on the FW
		// versions, some would show a dialog, while some others have the "Cancel"
		// highlighted as the default option. We found that pressing the esc key,
		// in combination with the power button, or enter key, works for all of these
		// scenarios in booting the DUT to normal mode.
		testing.ContextLog(ctx, "Pressing <esc> key")
		if err := h.Servo.PressKey(ctx, "<esc>", servo.DurTab); err != nil {
			return errors.Wrap(err, "failed to press \"<esc>\"")
		}
		fallthrough
	case firmware.KeyboardDevSwitcher:
		if err := menuNavigator.SelectOption(ctx); err != nil {
			return errors.Wrap(err, "failed to select option")
		}
	case firmware.TabletDetachableSwitcher:
		if err := ms.TriggerDevToNormal(ctx); err != nil {
			return errors.Wrap(err, "failed to select option")
		}
	default:
		return errors.Wrapf(err, "unsupported mode switcher type %s", h.Config.ModeSwitcherType)
	}

	connectCtx, cancel := context.WithTimeout(ctx, h.Config.DelayRebootToPing)
	defer cancel()
	if err := h.WaitConnect(connectCtx, firmware.ResetEthernetDongle); err != nil {
		return err
	}

	return nil
}
