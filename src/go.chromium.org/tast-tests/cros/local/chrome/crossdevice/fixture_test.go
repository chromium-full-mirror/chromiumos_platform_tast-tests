// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package crossdevice

import (
	"testing"

	"go.chromium.org/tast-tests/cros/local/chrome/ash"
)

func TestIsSmartLockNotification(t *testing.T) {
	tests := []struct {
		name         string
		notification *ash.Notification
		want         bool
	}{
		{
			name: "nil_notification",
			want: false,
		},
		{
			name: "smart_lock_turned_on",
			notification: &ash.Notification{
				Title: "Smart Lock is turned on",
			},
			want: true,
		},
		{
			name: "smart_lock_phone_changed",
			notification: &ash.Notification{
				Title: "Smart Lock phone changed",
			},
			want: true,
		},
		{
			name: "unrelated_notification",
			notification: &ash.Notification{
				Title: "Connected to Google Pixel 5",
			},
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isSmartLockNotification(tc.notification); got != tc.want {
				t.Errorf("isSmartLockNotification(%+v) = %t, want %t", tc.notification, got, tc.want)
			}
		})
	}
}

func TestIsPairedNotification(t *testing.T) {
	const setupID = "cros_multi_device_setup_notification_id"
	tests := []struct {
		name         string
		notification *ash.Notification
		want         bool
	}{
		{
			name: "nil_notification",
			want: false,
		},
		{
			name: "initial_pairing_connected_to",
			notification: &ash.Notification{
				ID:      setupID,
				Title:   "Connected to Google Pixel 6",
				Message: "This Chromebook and your phone will connect automatically",
			},
			want: true,
		},
		{
			name: "host_switched_chromebook",
			notification: &ash.Notification{
				ID:      setupID,
				Title:   "Google Pixel 5 added",
				Message: "Chromebook connected to a new phone",
			},
			want: true,
		},
		{
			name: "host_switched_chromebox",
			notification: &ash.Notification{
				ID:      setupID,
				Title:   "Google Pixel 7 added",
				Message: "Chromebox connected to a new phone",
			},
			want: true,
		},
		{
			name: "new_user_setup_prompt_not_paired",
			notification: &ash.Notification{
				ID:      setupID,
				Title:   "Your devices work even better together",
				Message: "Connect your Chromebook with your phone",
			},
			want: false,
		},
		{
			name: "unrelated_added_notification_wrong_id",
			notification: &ash.Notification{
				ID:      "other_notification_id",
				Title:   "Google Pixel 5 added",
				Message: "Chromebook connected to a new phone",
			},
			want: false,
		},
		{
			name: "unrelated_connected_to_notification_wrong_id",
			notification: &ash.Notification{
				ID:      "other_notification_id",
				Title:   "Connected to GoogleGuest",
				Message: "Wi-Fi network connected",
			},
			want: false,
		},
		{
			name: "setup_id_connected_to_not_prefix",
			notification: &ash.Notification{
				ID:      setupID,
				Title:   "Not Connected to Google Pixel 6",
				Message: "This Chromebook and your phone will connect automatically",
			},
			want: false,
		},
		{
			name: "setup_id_added_title_wrong_message",
			notification: &ash.Notification{
				ID:      setupID,
				Title:   "Google Pixel 5 added",
				Message: "Something else",
			},
			want: false,
		},
		{
			name: "setup_id_wrong_title_suffix_with_paired_message",
			notification: &ash.Notification{
				ID:      setupID,
				Title:   "Google Pixel 5 added recently",
				Message: "Chromebook connected to a new phone",
			},
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isPairedNotification(tc.notification); got != tc.want {
				t.Errorf("isPairedNotification(%+v) = %t, want %t", tc.notification, got, tc.want)
			}
		})
	}
}
