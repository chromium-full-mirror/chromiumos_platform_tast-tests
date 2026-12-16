// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package shill

import (
	"context"
	"strings"
	"testing"
	"time"

	"go.chromium.org/tast/core/errors"
)

func TestDisableTechnologyForTestingWithTimeoutRejectsNonPositive(t *testing.T) {
	ctx := context.Background()
	var m Manager
	for _, d := range []time.Duration{0, -time.Millisecond, -time.Second} {
		fn, err := m.DisableTechnologyForTestingWithTimeout(ctx, TechnologyEthernet, d)
		if err == nil {
			t.Errorf("expected error for enableWaitTime=%v, got nil", d)
		}
		if fn != nil {
			t.Errorf("expected nil callback for enableWaitTime=%v", d)
		}
	}
}

func TestPollEnableTechnologyWaitsForDevice(t *testing.T) {
	ctx := context.Background()
	polls := 0
	enabled := false
	enableCalls := 0

	err := pollEnableTechnology(
		ctx,
		TechnologyEthernet,
		5*time.Second,
		time.Millisecond,
		// hasDevices
		func(context.Context) (bool, error) {
			polls++
			return polls >= 5, nil
		},
		// isEnabled
		func(context.Context) (bool, error) {
			return enabled, nil
		},
		// enable
		func(context.Context) error {
			enableCalls++
			enabled = true
			return nil
		},
	)
	if err != nil {
		t.Fatalf("pollEnableTechnology failed: %v", err)
	}
	if enableCalls != 1 {
		t.Fatalf("expected 1 enable call, got %d", enableCalls)
	}
	if !enabled {
		t.Fatal("expected technology to be enabled")
	}
}

func TestPollEnableTechnologyRetriesAfterTransientEnableError(t *testing.T) {
	ctx := context.Background()
	attempt := 0
	enabled := false
	enableCalls := 0

	// Simulate eth0 visible on the first check, then deregistering right before
	// EnableTechnology so shill aborts the D-Bus call with DBus.Error.Failed,
	// staying absent briefly, and then re-registering.
	err := pollEnableTechnology(
		ctx,
		TechnologyEthernet,
		5*time.Second,
		time.Millisecond,
		// hasDevices
		func(context.Context) (bool, error) {
			attempt++
			return attempt != 2 && attempt != 3, nil
		},
		// isEnabled
		func(context.Context) (bool, error) {
			return enabled, nil
		},
		// enable
		func(context.Context) error {
			enableCalls++
			if enableCalls == 1 {
				return errors.New("org.freedesktop.DBus.Error.Failed")
			}
			enabled = true
			return nil
		},
	)
	if err != nil {
		t.Fatalf("pollEnableTechnology failed: %v", err)
	}
	if enableCalls != 2 {
		t.Fatalf("expected 2 enable calls, got %d", enableCalls)
	}
	if !enabled {
		t.Fatal("expected technology to be enabled after retry")
	}
}

func TestPollEnableTechnologyRetriesAfterNoOpEnable(t *testing.T) {
	ctx := context.Background()
	enabled := false
	enableCalls := 0

	// Simulate shill returning nil without enabling (e.g., WiFi with 0 devices
	// after deregistering between device check and EnableTechnology).
	err := pollEnableTechnology(
		ctx,
		TechnologyWifi,
		5*time.Second,
		time.Millisecond,
		// hasDevices
		func(context.Context) (bool, error) {
			return true, nil
		},
		// isEnabled
		func(context.Context) (bool, error) {
			return enabled, nil
		},
		// enable
		func(context.Context) error {
			enableCalls++
			if enableCalls == 1 {
				return nil
			}
			enabled = true
			return nil
		},
	)
	if err != nil {
		t.Fatalf("pollEnableTechnology failed: %v", err)
	}
	if enableCalls != 2 {
		t.Fatalf("expected 2 enable calls, got %d", enableCalls)
	}
	if !enabled {
		t.Fatal("expected technology to be enabled after no-op retry")
	}
}

func TestPollEnableTechnologyCallsEnableWhenAlreadyEnabled(t *testing.T) {
	ctx := context.Background()
	enableCalls := 0

	// Even when Manager.IsEnabled already reports true (e.g., another device of
	// the same technology is enabled, or the device is still mid-disable),
	// pollEnableTechnology must still call enable and retry if it fails.
	err := pollEnableTechnology(
		ctx,
		TechnologyEthernet,
		5*time.Second,
		time.Millisecond,
		// hasDevices
		func(context.Context) (bool, error) {
			return true, nil
		},
		// isEnabled
		func(context.Context) (bool, error) {
			return true, nil
		},
		// enable
		func(context.Context) error {
			enableCalls++
			if enableCalls == 1 {
				return errors.New("cannot enable while the device is disabling")
			}
			return nil
		},
	)
	if err != nil {
		t.Fatalf("pollEnableTechnology failed: %v", err)
	}
	if enableCalls != 2 {
		t.Fatalf("expected 2 enable calls, got %d", enableCalls)
	}
}

func TestPollEnableTechnologyTimeoutWhenDeviceMissing(t *testing.T) {
	ctx := context.Background()
	deviceChecks := 0
	enableCalls := 0

	err := pollEnableTechnology(
		ctx,
		TechnologyEthernet,
		30*time.Millisecond,
		5*time.Millisecond,
		// hasDevices
		func(context.Context) (bool, error) {
			deviceChecks++
			return false, nil
		},
		// isEnabled
		func(context.Context) (bool, error) {
			return false, nil
		},
		// enable
		func(context.Context) error {
			enableCalls++
			return nil
		},
	)
	if err == nil {
		t.Fatal("expected timeout error when device never registers, got nil")
	}
	if !strings.Contains(err.Error(), "no devices found for ethernet") {
		t.Fatalf("expected error to mention missing ethernet devices, got: %v", err)
	}
	if deviceChecks == 0 {
		t.Fatal("expected hasDevices to be called at least once")
	}
	if enableCalls != 0 {
		t.Fatalf("expected 0 enable calls when device never registers, got %d", enableCalls)
	}
}

func TestPollEnableTechnologyPreCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	deviceChecks := 0
	enableCalls := 0

	err := pollEnableTechnology(
		ctx,
		TechnologyEthernet,
		5*time.Second,
		time.Millisecond,
		// hasDevices
		func(context.Context) (bool, error) {
			deviceChecks++
			return true, nil
		},
		// isEnabled
		func(context.Context) (bool, error) {
			return false, nil
		},
		// enable
		func(context.Context) error {
			enableCalls++
			return nil
		},
	)
	if err == nil {
		t.Fatal("expected error for pre-cancelled context, got nil")
	}
	if deviceChecks != 0 || enableCalls != 0 {
		t.Fatalf("expected no callbacks on pre-cancelled context, got deviceChecks=%d enableCalls=%d", deviceChecks, enableCalls)
	}
}
