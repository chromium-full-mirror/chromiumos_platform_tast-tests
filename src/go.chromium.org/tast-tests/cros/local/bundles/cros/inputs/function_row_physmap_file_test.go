// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package inputs

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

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

func TestHIDScanCodeValidation(t *testing.T) {
	// Observed function_row_physmap on strongbad (homestar/star) and staryu (wugtrio/spikyrock),
	// including trailing space format emitted by kernel v5.10 hid-vivaldi.c.
	const physmap = "C0224 C0227 C0232 C029F 70046 C0070 C006F C00E2 C00EA C00E9 \n"
	tokens := parseFunctionRowPhysmap([]byte(physmap))
	if len(tokens) != 10 {
		t.Fatalf("parseFunctionRowPhysmap() returned %d tokens (%q); want 10", len(tokens), tokens)
	}
	for _, codeStr := range tokens {
		code64, err := strconv.ParseUint(codeStr, 16, 32)
		if err != nil {
			t.Fatalf("ParseUint(%q) failed: %v", codeStr, err)
		}
		if !isValidHIDScanCode(uint32(code64)) {
			t.Errorf("isValidHIDScanCode(0x%X) = false; want true", code64)
		}
	}

	if got := parseFunctionRowPhysmap([]byte("  \n")); len(got) != 0 {
		t.Errorf("parseFunctionRowPhysmap(empty) = %q; want empty", got)
	}

	// Both Zephyr (0x000B002F) and legacy STM32 (0x000100A9) TK_MICMUTE codes, plus newer
	// ChromeOS / WWCB top-row HID usages are valid.
	for _, code := range []uint32{
		0x000b002f, 0x000100a9,
		0x000c019f, 0x000c00d8, 0x000100aa, 0x0001009b,
		0x000c0223, 0x000c00d9, 0x000c02a2, 0x000c01a2,
	} {
		if !isValidHIDScanCode(code) {
			t.Errorf("isValidHIDScanCode(0x%X) = false; want true", code)
		}
	}

	// Zero and unknown HID usages should be rejected.
	for _, code := range []uint32{0x0, 0xdeadbeef, 0xea} {
		if isValidHIDScanCode(code) {
			t.Errorf("isValidHIDScanCode(0x%X) = true; want false", code)
		}
	}
}

func TestSelectKeyboardWithFunctionRowPhysmapAndHIDDetection(t *testing.T) {
	td := t.TempDir()
	servoSysPath := filepath.Join(td, "servo", "input", "input5")
	unreadableSysPath := filepath.Join(td, "broken", "input", "input4")
	vivaldiSysPath := filepath.Join(td, "spikyrock", "input", "input6")
	ps2SysPath := filepath.Join(td, "i8042", "input", "input2")

	for _, dir := range []string{
		filepath.Join(servoSysPath, "device"),
		filepath.Join(unreadableSysPath, functionRowPhysmapDevicePath), // directory triggers non-ENOENT read error
		filepath.Join(vivaldiSysPath, "device"),
		filepath.Join(ps2SysPath, "device"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	const wantContents = "C0224 C0227 C0232 C029F 70046 C0070 C006F C00E2 C00EA C00E9\n"
	if err := os.WriteFile(filepath.Join(vivaldiSysPath, functionRowPhysmapDevicePath), []byte(wantContents), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vivaldiSysPath, hidReportDescriptorDevicePath), []byte{0x05, 0x01}, 0o644); err != nil {
		t.Fatal(err)
	}

	// Servo emulator (ENOENT) and broken sibling (EISDIR) appear first; real Vivaldi keyboard should still be selected.
	gotPath, gotBytes, err := selectKeyboardWithFunctionRowPhysmap([]string{servoSysPath, unreadableSysPath, vivaldiSysPath})
	if err != nil {
		t.Fatalf("selectKeyboardWithFunctionRowPhysmap() failed: %v", err)
	}
	if gotPath != vivaldiSysPath {
		t.Errorf("selectKeyboardWithFunctionRowPhysmap() path = %q; want %q", gotPath, vivaldiSysPath)
	}
	if string(gotBytes) != wantContents {
		t.Errorf("selectKeyboardWithFunctionRowPhysmap() bytes = %q; want %q", string(gotBytes), wantContents)
	}

	if !isHIDKeyboard(vivaldiSysPath) {
		t.Errorf("isHIDKeyboard(%q) = false; want true", vivaldiSysPath)
	}
	if isHIDKeyboard(ps2SysPath) {
		t.Errorf("isHIDKeyboard(%q) = true; want false", ps2SysPath)
	}

	// Failing cases: ENOENT only, non-ENOENT read error without fallback, and empty slice.
	if _, _, err := selectKeyboardWithFunctionRowPhysmap([]string{servoSysPath, ps2SysPath}); err == nil {
		t.Errorf("selectKeyboardWithFunctionRowPhysmap(ENOENT only) succeeded; want error")
	}
	if _, _, err := selectKeyboardWithFunctionRowPhysmap([]string{unreadableSysPath}); err == nil || !strings.Contains(err.Error(), "failed to read function_row_physmap") {
		t.Errorf("selectKeyboardWithFunctionRowPhysmap(non-ENOENT) err = %v; want read error", err)
	}
	if _, _, err := selectKeyboardWithFunctionRowPhysmap(nil); err == nil {
		t.Errorf("selectKeyboardWithFunctionRowPhysmap(nil) succeeded; want error")
	}
}
