// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package firmware

import "testing"

func TestHasECResult(t *testing.T) {
	for _, tc := range []struct {
		name    string
		output  string
		results []ECResult
		want    bool
	}{
		{
			name:    "cpp_invalid_command",
			output:  "EC result 1 (INVALID_COMMAND)\n",
			results: []ECResult{ECResultInvalidCommand},
			want:    true,
		},
		{
			name:    "cpp_error",
			output:  "EC result 2 (ERROR)\n",
			results: []ECResult{ECResultError},
			want:    true,
		},
		{
			name:    "cpp_invalid_param",
			output:  "EC result 3 (INVALID_PARAM)\n",
			results: []ECResult{ECResultInvalidParam},
			want:    true,
		},
		{
			name:    "cpp_access_denied",
			output:  "EC result 4 (ACCESS_DENIED)\n",
			results: []ECResult{ECResultAccessDenied},
			want:    true,
		},
		{
			name:    "rust_multiline_error",
			output:  "Error: command failed\n\nCaused by:\n    host command failed: (2) Error\n",
			results: []ECResult{ECResultError},
			want:    true,
		},
		{
			name:    "rust_multiline_invalid_param",
			output:  "Error: failed to get CBI\n\nCaused by:\n    host command failed: (3) InvalidParam\n",
			results: []ECResult{ECResultInvalidParam},
			want:    true,
		},
		{
			name:    "rust_multiline_access_denied",
			output:  "Error: command failed\n\nCaused by:\n    host command failed: (4) AccessDenied\n",
			results: []ECResult{ECResultAccessDenied},
			want:    true,
		},
		{
			name:    "matches_any_of_multiple_results",
			output:  "host command failed: (1) InvalidCommand\n",
			results: []ECResult{ECResultInvalidCommand, ECResultError},
			want:    true,
		},
		{
			name:    "matches_later_of_multiple_results",
			output:  "host command failed: (2) Error\n",
			results: []ECResult{ECResultInvalidCommand, ECResultError},
			want:    true,
		},
		{
			name:    "different_ec_result_does_not_match",
			output:  "host command failed: (4) AccessDenied\n",
			results: []ECResult{ECResultInvalidParam},
			want:    false,
		},
		{
			name:    "unknown_ec_result_does_not_match",
			output:  "EC result 99 (UNKNOWN)\n",
			results: []ECResult{ECResult(99)},
			want:    false,
		},
		{
			name:    "skips_unknown_ec_result_and_matches_later_result",
			output:  "EC result 3 (INVALID_PARAM)\n",
			results: []ECResult{ECResult(99), ECResultInvalidParam},
			want:    true,
		},
		{
			name:    "no_results_specified",
			output:  "EC result 1 (INVALID_COMMAND)\n",
			results: nil,
			want:    false,
		},
		{
			name:    "non_ec_error_does_not_match",
			output:  "ectool: command not found\n",
			results: []ECResult{ECResultInvalidCommand, ECResultInvalidParam},
			want:    false,
		},
		{
			name:    "empty_output",
			output:  "",
			results: []ECResult{ECResultInvalidParam},
			want:    false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := HasECResult(tc.output, tc.results...); got != tc.want {
				t.Errorf("HasECResult(%q, %v) = %v, want %v", tc.output, tc.results, got, tc.want)
			}
		})
	}
}

func TestIsECToolHostCommandError(t *testing.T) {
	for _, tc := range []struct {
		name   string
		output string
		want   bool
	}{
		{
			name:   "cpp_ec_result",
			output: "EC result 2 (ERROR)\n",
			want:   true,
		},
		{
			name:   "rust_multiline_host_command_error",
			output: "Error: failed to get GPIO\n\nCaused by:\n    host command failed: (2) Error\n",
			want:   true,
		},
		{
			name:   "cpp_ioctl_midstring_ec_result",
			output: "ioctl -1, errno 110 (Connection timed out), EC result 0 (SUCCESS)\n",
			want:   false,
		},
		{
			name:   "non_ec_error",
			output: "ectool: command not found\n",
			want:   false,
		},
		{
			name:   "empty_output",
			output: "",
			want:   false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsECToolHostCommandError(tc.output); got != tc.want {
				t.Errorf("IsECToolHostCommandError(%q) = %v, want %v", tc.output, got, tc.want)
			}
		})
	}
}
