// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package inputs

import "testing"

func TestARMRowShiftAndScanCodeValidation(t *testing.T) {
	tests := []struct {
		name       string
		numRows    uint32
		numColumns uint32
		wantShift  uint32
		scanCode   uint32
		wantValid  bool
	}{
		{
			name:       "power-of-two columns (16)",
			numRows:    8,
			numColumns: 16,
			wantShift:  4,
			scanCode:   (4 << 4) + 15,
			wantValid:  true,
		},
		{
			name:       "non-power-of-two columns (18) matches kernel 0x84",
			numRows:    8,
			numColumns: 18,
			wantShift:  5,
			scanCode:   0x84, // row=4, col=4 -> (4 << 5) + 4
			wantValid:  true,
		},
		{
			name:       "non-power-of-two columns (13) col >= 8",
			numRows:    8,
			numColumns: 13,
			wantShift:  4,
			scanCode:   (3 << 4) + 12,
			wantValid:  true,
		},
		{
			name:       "out-of-range row rejected",
			numRows:    8,
			numColumns: 18,
			wantShift:  5,
			scanCode:   (8 << 5) + 0,
			wantValid:  false,
		},
		{
			name:       "out-of-range column rejected",
			numRows:    8,
			numColumns: 18,
			wantShift:  5,
			scanCode:   (4 << 5) + 18,
			wantValid:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotShift := armRowShift(tc.numColumns)
			if gotShift != tc.wantShift {
				t.Fatalf("armRowShift(%d) = %d; want %d", tc.numColumns, gotShift, tc.wantShift)
			}
			info := &keyboardInfo{
				numRows:    tc.numRows,
				numColumns: tc.numColumns,
				shift:      gotShift,
			}
			if got := isValidARMScanCode(tc.scanCode, info); got != tc.wantValid {
				t.Errorf("isValidARMScanCode(0x%X, %+v) = %v; want %v", tc.scanCode, info, got, tc.wantValid)
			}
		})
	}
}
