// Copyright 2021 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package cellular

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.chromium.org/tast-tests/cros/common/shillconst"
	"go.chromium.org/tast-tests/cros/common/testexec"
	"go.chromium.org/tast-tests/cros/local/cellular"
	"go.chromium.org/tast-tests/cros/local/power/suspend"
	"go.chromium.org/tast-tests/cros/local/shill"
	"go.chromium.org/tast/core/testing"
	"go.chromium.org/tast/core/testing/hwdep"
)

type persistEnabledTestParams struct {
	enabledState bool
}

func init() {
	testing.AddTest(&testing.Test{
		Func:         ShillSuspendResumePersistEnabled,
		Desc:         "Verifies that cellular maintains enabled state around Suspend/Resume",
		Contacts:     []string{"chromeos-cellular-team@google.com", "danielwinkler@google.com"},
		BugComponent: "b:167157", // ChromeOS > Platform > Connectivity > Cellular
		Attr:         []string{"group:cellular", "cellular_sim_active", "cellular_carrier_agnostic", "group:release-health", "release-health_cellular"},
		Fixture:      "cellularSuspendLocal",
		Timeout:      2 * time.Minute,
		// TODO(b/217106877): Skip on herobrine as S/R is unstable
		HardwareDeps: hwdep.D(hwdep.SkipOnPlatform("herobrine")),
		Params: []testing.Param{{
			Name: "enabled",
			Val: persistEnabledTestParams{
				enabledState: true,
			},
		}, {
			Name: "disabled",
			Val: persistEnabledTestParams{
				enabledState: false,
			},
		}},
	})
}

func ShillSuspendResumePersistEnabled(ctx context.Context, s *testing.State) {
	params := s.Param().(persistEnabledTestParams)

	helper := s.FixtValue().(*cellular.FixtData).Helper

	restoreWakeup := disableModemHostWakeup(ctx, s, helper.Device)
	defer restoreWakeup()

	// Apply required enabled state
	if params.enabledState {
		if _, err := helper.Enable(ctx); err != nil {
			s.Fatal("Unable to enable Cellular: ", err)
		}
	} else {
		if _, err := helper.Disable(ctx); err != nil {
			s.Fatal("Unable to disable Cellular: ", err)
		}
	}

	// Request suspend for 10 seconds.
	// Use wake up timeout to ensure device recovery.
	if _, err := suspend.Request(ctx, suspend.Delay(0), suspend.For(10*time.Second), suspend.WakeUpTimeout(15*time.Second)); err != nil {
		s.Fatal("Failed to perform system suspend (precondition): ", err)
	}

	// Verify enabled setting persisted
	if err := helper.Device.WaitForProperty(ctx, shillconst.DevicePropertyPowered, params.enabledState, shillconst.DefaultTimeout); err != nil {
		s.Fatal("Failed to set enabled to ", params.enabledState, ": ", err)
	}

	// Return to enabled state and confirm service available
	if _, err := helper.Enable(ctx); err != nil {
		s.Fatal("Failed to re-enable modem after resume: ", err)
	}

	if _, err := helper.FindServiceForDevice(ctx); err != nil {
		s.Fatal("Unable to find Cellular Service after resume: ", err)
	}
}

const sysDevicesPCIPrefix = "/sys/devices/pci"

// disableModemHostWakeup temporarily disables system wakeup on sysfs ancestors
// of the modem's network interface up to and including its PCI xHCI host
// controller during RTC-timed suspend, so spurious USB 3.0 link wakeups from
// modems such as Fibocom L850-GL do not cause hcd_pci_suspend to abort s2idle
// with -EBUSY (-16). Only devices under /sys/devices/pci* with a PCI xHCI
// (xhci_hcd) ancestor are modified; non-PCI controllers (e.g. ARM platform
// xHCI) and non-xHCI PCIe modems are left untouched.
func disableModemHostWakeup(ctx context.Context, s *testing.State, dev *shill.Device) func() {
	props, err := dev.GetProperties(ctx)
	if err != nil {
		s.Log("Unable to read shill device properties for wakeup override: ", err)
		return func() {}
	}
	ifName, err := props.GetString(shillconst.DevicePropertyInterface)
	if err != nil || ifName == "" {
		return func() {}
	}
	devPath, err := filepath.EvalSymlinks(filepath.Join("/sys/class/net", ifName, "device"))
	if err != nil {
		return func() {}
	}

	wakeupPaths := pciXHCIWakeupPaths(devPath, sysDevicesPCIPrefix)
	if len(wakeupPaths) == 0 {
		s.Logf("No enabled PCI xHCI wakeup paths to disable for %s", devPath)
	}
	var toRestore []string
	for _, wakeupPath := range wakeupPaths {
		if err := os.WriteFile(wakeupPath, []byte("disabled"), 0644); err != nil {
			s.Errorf("Failed to disable wakeup at %s: %v", wakeupPath, err)
			continue
		}
		s.Logf("Temporarily disabled wakeup at %s", wakeupPath)
		toRestore = append(toRestore, wakeupPath)
	}
	return func() {
		restoreFailed := false
		for _, p := range toRestore {
			if err := os.WriteFile(p, []byte("enabled"), 0644); err != nil {
				s.Errorf("Failed to restore wakeup at %s: %v", p, err)
				restoreFailed = true
				continue
			}
			s.Logf("Restored wakeup at %s", p)
		}
		if restoreFailed {
			if err := testexec.CommandContext(ctx, "reboot").Run(); err != nil {
				s.Error("Failed to reboot DUT after wakeup restore failure: ", err)
			}
		}
	}
}

// pciXHCIAncestor returns the sysfs path of the nearest PCI xHCI host
// controller ancestor of devPath under pciPrefix (e.g., /sys/devices/pci), or
// "" if devPath is not under a PCI xHCI controller.
func pciXHCIAncestor(devPath, pciPrefix string) string {
	devPath = filepath.Clean(devPath)
	dir := devPath
	for strings.HasPrefix(dir, pciPrefix) {
		subsys, err := os.Readlink(filepath.Join(dir, "subsystem"))
		if err == nil && filepath.Base(subsys) == "pci" {
			driver, err := os.Readlink(filepath.Join(dir, "driver"))
			if err == nil && filepath.Base(driver) == "xhci_hcd" {
				return dir
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

// pciXHCIWakeupPaths returns the sysfs power/wakeup paths currently set to
// "enabled" on devPath and its ancestors up to and including its PCI xHCI host
// controller under pciPrefix, or nil if devPath is not under a PCI xHCI
// controller.
func pciXHCIWakeupPaths(devPath, pciPrefix string) []string {
	devPath = filepath.Clean(devPath)
	xhciDir := pciXHCIAncestor(devPath, pciPrefix)
	if xhciDir == "" {
		return nil
	}

	var paths []string
	dir := devPath
	for {
		wakeupPath := filepath.Join(dir, "power", "wakeup")
		if data, err := os.ReadFile(wakeupPath); err == nil && strings.TrimSpace(string(data)) == "enabled" {
			paths = append(paths, wakeupPath)
		}
		if dir == xhciDir {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir || !strings.HasPrefix(parent, xhciDir) {
			break
		}
		dir = parent
	}
	return paths
}
