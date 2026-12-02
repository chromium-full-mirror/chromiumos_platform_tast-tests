// Copyright 2024 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package fingerprint

import (
	"fmt"
	"testing"
)

func TestFwInfoTypeKeyIDDefaultValueString(t *testing.T) {
	if got := fmt.Sprintf("%v", fwInfoTypeKeyID); got != "fwInfoTypeKeyID" {
		t.Fatalf("Printing fwInfoTypeKeyID yielded %q, want %q", got, "fwInfoTypeKeyID")
	}
}

func TestIsRawFPFrameAccessDenied(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stderr string
		want   bool
	}{
		{
			name:   "legacy_fpframe_error",
			stderr: "Fp Frame command failed with error: ACCESS_DENIED\nFailed to get FP sensor frame\n",
			want:   true,
		},
		{
			name:   "legacy_fpframe_error_with_surrounding_output",
			stderr: "warning: retrying\nFp Frame command failed with error: ACCESS_DENIED\nFailed to get FP sensor frame\n",
			want:   true,
		},
		{
			name:   "legacy_fpframe_other_error",
			stderr: "Fp Frame command failed with error: INVALID_PARAM\nFailed to get FP sensor frame\n",
			want:   false,
		},
		{
			name:   "cpp_ec_result",
			stderr: "EC result 4 (ACCESS_DENIED)\n",
			want:   true,
		},
		{
			name:   "rust_multiline_host_command_error",
			stderr: "Error: command failed\n\nCaused by:\n    host command failed: (4) AccessDenied\n",
			want:   true,
		},
		{
			name:   "other_ec_result",
			stderr: "host command failed: (3) InvalidParam\n",
			want:   false,
		},
		{
			name:   "non_ec_error",
			stderr: "ectool: command not found\n",
			want:   false,
		},
		{
			name:   "empty_stderr",
			stderr: "",
			want:   false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := isRawFPFrameAccessDenied(tc.stderr); got != tc.want {
				t.Errorf("isRawFPFrameAccessDenied(%q) = %v, want %v", tc.stderr, got, tc.want)
			}
		})
	}
}
