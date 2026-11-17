// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package cellular

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func setupSysfsDevice(t *testing.T, dir, subsys, driver, wakeup string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatalf("Failed to mkdir %s: %v", dir, err)
	}
	if subsys != "" {
		if err := os.Symlink(filepath.Join("../../../bus", subsys), filepath.Join(dir, "subsystem")); err != nil {
			t.Fatalf("Failed to create subsystem symlink in %s: %v", dir, err)
		}
	}
	if driver != "" {
		if err := os.Symlink(filepath.Join("../../../bus", subsys, "drivers", driver), filepath.Join(dir, "driver")); err != nil {
			t.Fatalf("Failed to create driver symlink in %s: %v", dir, err)
		}
	}
	if wakeup != "" {
		powerDir := filepath.Join(dir, "power")
		if err := os.MkdirAll(powerDir, 0755); err != nil {
			t.Fatalf("Failed to mkdir %s: %v", powerDir, err)
		}
		if err := os.WriteFile(filepath.Join(powerDir, "wakeup"), []byte(wakeup), 0644); err != nil {
			t.Fatalf("Failed to write wakeup in %s: %v", dir, err)
		}
	}
}

func TestPCIXHCIWakeupPaths(t *testing.T) {
	t.Run("IntelPCIXHCIModem", func(t *testing.T) {
		root := t.TempDir()
		pciPrefix := filepath.Join(root, "sys", "devices", "pci")
		xhciDir := filepath.Join(root, "sys", "devices", "pci0000:00", "0000:00:14.0")
		rootHubDir := filepath.Join(xhciDir, "usb3")
		modemDir := filepath.Join(rootHubDir, "3-3")
		ifaceDir := filepath.Join(modemDir, "3-3:1.0")

		setupSysfsDevice(t, xhciDir, "pci", "xhci_hcd", "enabled\n")
		setupSysfsDevice(t, rootHubDir, "usb", "usb", "enabled\n")
		setupSysfsDevice(t, modemDir, "usb", "usb", "disabled\n")
		setupSysfsDevice(t, ifaceDir, "usb", "cdc_mbim", "")

		got := pciXHCIWakeupPaths(ifaceDir, pciPrefix)
		want := []string{
			filepath.Join(rootHubDir, "power", "wakeup"),
			filepath.Join(xhciDir, "power", "wakeup"),
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("pciXHCIWakeupPaths() = %v, want %v", got, want)
		}
	})

	t.Run("StopsAtPCIXHCIController", func(t *testing.T) {
		root := t.TempDir()
		pciPrefix := filepath.Join(root, "sys", "devices", "pci")
		bridgeDir := filepath.Join(root, "sys", "devices", "pci0000:00", "0000:00:08.1")
		xhciDir := filepath.Join(bridgeDir, "0000:03:00.3")
		rootHubDir := filepath.Join(xhciDir, "usb2")
		ifaceDir := filepath.Join(rootHubDir, "2-3", "2-3:1.0")

		setupSysfsDevice(t, bridgeDir, "pci", "pcieport", "enabled\n")
		setupSysfsDevice(t, xhciDir, "pci", "xhci_hcd", "enabled\n")
		setupSysfsDevice(t, rootHubDir, "usb", "usb", "disabled\n")
		setupSysfsDevice(t, ifaceDir, "usb", "cdc_mbim", "")

		got := pciXHCIWakeupPaths(ifaceDir, pciPrefix)
		want := []string{filepath.Join(xhciDir, "power", "wakeup")}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("pciXHCIWakeupPaths() = %v, want %v", got, want)
		}
	})

	t.Run("ARMPlatformXHCIUntouched", func(t *testing.T) {
		root := t.TempDir()
		pciPrefix := filepath.Join(root, "sys", "devices", "pci")
		xhciDir := filepath.Join(root, "sys", "devices", "platform", "soc", "11260000.usb")
		rootHubDir := filepath.Join(xhciDir, "usb1")
		hubDir := filepath.Join(rootHubDir, "1-1")
		ifaceDir := filepath.Join(hubDir, "1-1.4", "1-1.4:1.0")

		setupSysfsDevice(t, xhciDir, "platform", "xhci-mtk", "enabled\n")
		setupSysfsDevice(t, rootHubDir, "usb", "usb", "enabled\n")
		setupSysfsDevice(t, hubDir, "usb", "usb", "enabled\n")
		setupSysfsDevice(t, ifaceDir, "usb", "cdc_mbim", "")

		if got := pciXHCIWakeupPaths(ifaceDir, pciPrefix); len(got) != 0 {
			t.Errorf("pciXHCIWakeupPaths() = %v, want empty", got)
		}
	})

	t.Run("PCIeNonXHCIModemUntouched", func(t *testing.T) {
		root := t.TempDir()
		pciPrefix := filepath.Join(root, "sys", "devices", "pci")
		bridgeDir := filepath.Join(root, "sys", "devices", "pci0000:00", "0000:00:1d.0")
		modemDir := filepath.Join(bridgeDir, "0000:02:00.0")

		setupSysfsDevice(t, bridgeDir, "pci", "pcieport", "enabled\n")
		setupSysfsDevice(t, modemDir, "pci", "mtk_t7xx", "enabled\n")

		if got := pciXHCIWakeupPaths(modemDir, pciPrefix); len(got) != 0 {
			t.Errorf("pciXHCIWakeupPaths() = %v, want empty", got)
		}
	})

	t.Run("ARMPlatformHostedPCIUntouched", func(t *testing.T) {
		root := t.TempDir()
		pciPrefix := filepath.Join(root, "sys", "devices", "pci")
		xhciDir := filepath.Join(root, "sys", "devices", "platform", "soc", "112f0000.pcie", "pci0000:00", "0000:00:00.0")
		ifaceDir := filepath.Join(xhciDir, "usb1", "1-1", "1-1:1.0")

		setupSysfsDevice(t, xhciDir, "pci", "xhci_hcd", "enabled\n")
		setupSysfsDevice(t, ifaceDir, "usb", "cdc_mbim", "")

		if got := pciXHCIWakeupPaths(ifaceDir, pciPrefix); len(got) != 0 {
			t.Errorf("pciXHCIWakeupPaths() = %v, want empty", got)
		}
	})
}
