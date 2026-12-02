// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package firmware

import "strings"

// ECResult identifies an EC host command error status reported by ectool.
type ECResult int

const (
	// ECResultInvalidCommand corresponds to EC_RES_INVALID_COMMAND (1).
	ECResultInvalidCommand ECResult = 1
	// ECResultError corresponds to EC_RES_ERROR (2).
	ECResultError ECResult = 2
	// ECResultInvalidParam corresponds to EC_RES_INVALID_PARAM (3).
	ECResultInvalidParam ECResult = 3
	// ECResultAccessDenied corresponds to EC_RES_ACCESS_DENIED (4).
	ECResultAccessDenied ECResult = 4
)

var ecResultPatterns = map[ECResult][2]string{
	ECResultInvalidCommand: {"EC result 1 (INVALID_COMMAND)", "host command failed: (1) InvalidCommand"},
	ECResultError:          {"EC result 2 (ERROR)", "host command failed: (2) Error"},
	ECResultInvalidParam:   {"EC result 3 (INVALID_PARAM)", "host command failed: (3) InvalidParam"},
	ECResultAccessDenied:   {"EC result 4 (ACCESS_DENIED)", "host command failed: (4) AccessDenied"},
}

// HasECResult reports whether ectool output contains any of the given EC
// host command results in either C++ or Rust ectool format.
func HasECResult(output string, results ...ECResult) bool {
	for _, r := range results {
		patterns, ok := ecResultPatterns[r]
		if !ok {
			continue
		}
		if strings.Contains(output, patterns[0]) || strings.Contains(output, patterns[1]) {
			return true
		}
	}
	return false
}

// IsECToolHostCommandError reports whether ectool output indicates an EC host
// command failure in either C++ or Rust ectool format.
func IsECToolHostCommandError(output string) bool {
	return strings.HasPrefix(output, "EC result") || strings.Contains(output, "host command failed:")
}
