// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package graphics

import (
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"go.chromium.org/tast/core/errors"
)

func TestDRMModeCardResSize(t *testing.T) {
	const wantSize = 64
	if got := unsafe.Sizeof(drmModeCardRes{}); got != wantSize {
		t.Fatalf("unsafe.Sizeof(drmModeCardRes{}) = %d, want %d", got, wantSize)
	}
}

func TestFilterKMSDisplayCards(t *testing.T) {
	crtcsByPath := map[string]uint32{
		"/dev/dri/card0":       0, // e.g. vgem without CRTCs
		"/dev/dri/card0-eDP-1": 2, // non-card connector name; must be skipped by regex
		"/dev/dri/card1":       3,
		"/dev/dri/card2":       1,
		"/dev/dri/renderD128":  2, // render node; must be skipped by regex
	}
	candidates := []string{
		"/dev/dri/card2",
		"/dev/dri/card0",
		"/dev/dri/card0-eDP-1",
		"/dev/dri/renderD128",
		"/dev/dri/card1",
		"/dev/dri/card9",
	}

	got, err := filterKMSDisplayCards(candidates, func(path string) (uint32, error) {
		if path == "/dev/dri/card0-eDP-1" || path == "/dev/dri/renderD128" {
			t.Errorf("crtcCount unexpectedly called for non-card path %q", path)
		}
		count, ok := crtcsByPath[path]
		if !ok {
			return 0, errors.New("open failed")
		}
		return count, nil
	})
	if err != nil {
		t.Fatalf("filterKMSDisplayCards(%v) returned unexpected error: %v", candidates, err)
	}

	want := []string{"/dev/dri/card1", "/dev/dri/card2"}
	if !slices.Equal(got, want) {
		t.Errorf("filterKMSDisplayCards(%v) = %v, want %v", candidates, got, want)
	}

	noCRTCCandidates := []string{"/dev/dri/card0"}
	if gotCards, err := filterKMSDisplayCards(noCRTCCandidates, func(string) (uint32, error) {
		return 0, nil
	}); err == nil {
		t.Errorf("filterKMSDisplayCards(%v) = %v, nil; want error when no card has CRTCs", noCRTCCandidates, gotCards)
	}
}

func TestVerifyChromeDRMLog(t *testing.T) {
	const targetPID int32 = 4321

	validLog := strings.Join([]string{
		// Pre-session lines from an earlier killed browser/GPU process must be ignored.
		"2026-11-24T10:00:00.100000Z WARNING chrome[4300:4300]: [drm_display_host_manager.cc(186)] Failed to authenticate /dev/dri/card0 after 10 attempt(s); proceeding with unauthenticated device",
		"2026-11-24T10:00:00.150000Z VERBOSE1 chrome[4310:4315]: [screen_manager.cc(393)] Test-modeset failed.",
		// Target session lines: include shorter durations both before and after the primary card.
		"2026-11-24T10:00:01.200000Z ERROR chrome[4321:4321]: [drm_display_host_manager.cc(172)] Failed to authenticate: /dev/dri/card0 with errno: 13 after 11 attempt(s)",
		"2026-11-24T10:00:04.300000Z VERBOSE1 chrome[4321:4330]: [drm_display_host_manager.cc(190)] Succeeded authenticating /dev/dri/card1 in 2 ms with 1 attempt(s)",
		"2026-11-24T10:00:04.350000Z VERBOSE1 chrome[4321:4321]: [drm_display_host_manager.cc(190)] Succeeded authenticating /dev/dri/card0 in 4150 ms with 42 attempt(s)",
		"2026-11-24T10:00:04.400000Z VERBOSE1 chrome[4321:4331]: [drm_display_host_manager.cc(190)] Succeeded authenticating /dev/dri/card2 in 5 ms with 1 attempt(s)",
		"2026-11-24T10:00:04.450000Z VERBOSE1 chrome[4399:4405]: [screen_manager.cc(393)] Test-modeset succeeded.",
	}, "\n")

	summary, err := verifyChromeDRMLog(validLog, targetPID)
	if err != nil {
		t.Fatalf("verifyChromeDRMLog(validLog, %d) failed: %v", targetPID, err)
	}
	want := drmAuthSummary{
		cardPath: "/dev/dri/card0",
		waitTime: 4150 * time.Millisecond,
		attempts: 42,
	}
	if summary != want {
		t.Errorf("verifyChromeDRMLog(validLog, %d) = %+v, want %+v", targetPID, summary, want)
	}

	cases := []struct {
		name    string
		logText string
		wantErr string
	}{
		{
			name:    "unauthenticated_fallback",
			logText: "2026-11-24T10:00:01.000000Z WARNING chrome[4321:4321]: Failed to authenticate /dev/dri/card0 after 10 attempt(s); proceeding with unauthenticated device",
			wantErr: "proceeding with unauthenticated device",
		},
		{
			name: "take_control_failure",
			logText: "2026-11-24T10:00:04.350000Z VERBOSE1 chrome[4321:4321]: Succeeded authenticating /dev/dri/card0 in 3500 ms with 36 attempt(s)\n" +
				"2026-11-24T10:00:04.500000Z ERROR chrome[4321:4321]: TakeControl failed. Displays are not controlled externally.",
			wantErr: "TakeControl failed",
		},
		{
			name: "browser_display_config_failure",
			logText: "2026-11-24T10:00:04.350000Z VERBOSE1 chrome[4321:4321]: Succeeded authenticating /dev/dri/card0 in 3500 ms with 36 attempt(s)\n" +
				"2026-11-24T10:00:04.500000Z ERROR chrome[4321:4321]: Display configuration failed. No modeset was attempted.",
			wantErr: "Display configuration failed",
		},
		{
			name: "gpu_test_modeset_failure",
			logText: "2026-11-24T10:00:04.350000Z VERBOSE1 chrome[4321:4321]: Succeeded authenticating /dev/dri/card0 in 3500 ms with 36 attempt(s)\n" +
				"2026-11-24T10:00:04.500000Z VERBOSE1 chrome[4399:4405]: [screen_manager.cc(393)] Test-modeset failed.",
			wantErr: "Test-modeset failed.",
		},
		{
			name: "gpu_modeset_commit_failure",
			logText: "2026-11-24T10:00:04.350000Z VERBOSE1 chrome[4321:4321]: Succeeded authenticating /dev/dri/card0 in 3500 ms with 36 attempt(s)\n" +
				"2026-11-24T10:00:04.500000Z ERROR chrome[4399:4405]: [hardware_display_plane_manager_atomic.cc(291)] Failed to commit properties for modeset.: Permission denied (13)",
			wantErr: "Failed to commit properties for modeset",
		},
		{
			name:    "wait_too_short",
			logText: "2026-11-24T10:00:01.500000Z VERBOSE1 chrome[4321:4321]: Succeeded authenticating /dev/dri/card0 in 1200 ms with 13 attempt(s)",
			wantErr: "expected >= 3s of DRM_MASTER contention",
		},
		{
			name:    "too_few_attempts",
			logText: "2026-11-24T10:00:04.350000Z VERBOSE1 chrome[4321:4321]: Succeeded authenticating /dev/dri/card0 in 3500 ms with 10 attempt(s)",
			wantErr: "expected >= 11 retry attempts",
		},
		{
			name:    "missing_success_log",
			logText: "2026-11-24T10:00:01.200000Z ERROR chrome[4321:4321]: Failed to authenticate: /dev/dri/card0 with errno: 13 after 11 attempt(s)",
			wantErr: "no 'Succeeded authenticating' log line found",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := verifyChromeDRMLog(tc.logText, targetPID)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("verifyChromeDRMLog(%q, %d) error = %v, want substring %q", tc.logText, targetPID, err, tc.wantErr)
			}
		})
	}
}
