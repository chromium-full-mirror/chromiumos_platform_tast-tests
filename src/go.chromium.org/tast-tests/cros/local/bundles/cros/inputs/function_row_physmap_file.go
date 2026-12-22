// Copyright 2024 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package inputs

import (
	"context"
	"encoding/binary"
	"fmt"
	"math/bits"
	"os"
	"path"
	"runtime"
	"strconv"
	"strings"

	"go.chromium.org/tast-tests/cros/local/input"
	"go.chromium.org/tast/core/errors"
	"go.chromium.org/tast/core/testing"
	"go.chromium.org/tast/core/testing/hwdep"
)

const (
	// minimum number of scan codes that are expected in the function_row_physmap file
	minimumNumExpectedCodes = 10

	// path to the function_row_physmap file in the device's sys path
	functionRowPhysmapDevicePath = "device/function_row_physmap"

	// path to the HID report_descriptor file present on HID keyboards (e.g. USB HID Vivaldi)
	hidReportDescriptorDevicePath = "device/report_descriptor"

	// path to the ARM keyboard's row and columns properties in its device tree
	armKeyboardRowsPath    = "device/of_node/keypad,num-rows"
	armKeyboardColumnsPath = "device/of_node/keypad,num-columns"
)

// HID Vivaldi usage codes taken from:
// https://source.chromium.org/chromiumos/chromiumos/codesearch/+/main:src/platform/ec/zephyr/subsys/usbd_service/hid_vivaldi.c
// https://source.chromium.org/chromiumos/chromiumos/codesearch/+/main:src/platform/ec-legacy/chip/stm32/usb_hid_keyboard.c
// and Linux kernel drivers/hid/hid-input.c for newer ChromeOS / WWCB top-row action keys.
var validHIDScanCodes = [...]uint32{
	0x000c0224, /* TK_BACK / KEY_BACK */
	0x000c0225, /* TK_FORWARD / KEY_FORWARD */
	0x000c0227, /* TK_REFRESH / KEY_REFRESH */
	0x000c0232, /* TK_FULLSCREEN / KEY_FULL_SCREEN */
	0x000c029f, /* TK_OVERVIEW / KEY_SCALE */
	0x000c0070, /* TK_BRIGHTNESS_DOWN / KEY_BRIGHTNESSDOWN */
	0x000c006f, /* TK_BRIGHTNESS_UP / KEY_BRIGHTNESSUP */
	0x000c00e2, /* TK_VOL_MUTE / KEY_MUTE */
	0x000c00ea, /* TK_VOL_DOWN / KEY_VOLUMEDOWN */
	0x000c00e9, /* TK_VOL_UP / KEY_VOLUMEUP */
	0x00070046, /* TK_SNAPSHOT / KEY_SYSRQ */
	0x000c02d0, /* TK_PRIVACY_SCRN_TOGGLE / KEY_PRIVACY_SCREEN_TOGGLE */
	0x000c007a, /* TK_KBD_BKLIGHT_DOWN / KEY_KBDILLUMDOWN */
	0x000c0079, /* TK_KBD_BKLIGHT_UP / KEY_KBDILLUMUP */
	0x000c00cd, /* TK_PLAY_PAUSE / KEY_PLAYPAUSE */
	0x000c00b5, /* TK_NEXT_TRACK / KEY_NEXTSONG */
	0x000c00b6, /* TK_PREV_TRACK / KEY_PREVIOUSSONG */
	0x000c007c, /* TK_KBD_BKLIGHT_TOGGLE / KEY_KBDILLUMTOGGLE */
	0x000b002f, /* TK_MICMUTE (Zephyr hid_vivaldi.c) */
	0x000100a9, /* TK_MICMUTE (legacy STM32 usb_hid_keyboard.c) */
	0x000c019f, /* TK_MENU / KEY_CONTROLPANEL */
	0x000c00d8, /* TK_DICTATE / KEY_DICTATE */
	0x000100aa, /* TK_ACCESSIBILITY / KEY_ACCESSIBILITY */
	0x0001009b, /* TK_DONOTDISTURB / KEY_DO_NOT_DISTURB */
	0x000c0223, /* TK_HOME / KEY_HOMEPAGE */
	0x000c00d9, /* KEY_EMOJI_PICKER */
	0x000c02a2, /* KEY_ALL_APPLICATIONS */
	0x000c01a2, /* KEY_APPSELECT */
}

// Scan codes taken from the action_keymaps array:
// https://source.chromium.org/chromiumos/chromiumos/codesearch/+/main:src/third_party/coreboot/src/acpi/acpigen_ps2_keybd.c
var validAMDScanCodes = [...]uint32{
	0xea, /* KEY_BACK */
	0xe9, /* KEY_FORWARD */
	0xe7, /* KEY_REFRESH */
	0x91, /* KEY_FULL_SCREEN */
	0x92, /* KEY_SCALE */
	0xa0, /* KEY_MUTE */
	0xae, /* KEY_VOLUMEDOWN */
	0xb0, /* KEY_VOLUMEUP */
	0x9a, /* KEY_PLAYPAUSE */
	0x99, /* KEY_NEXTSONG */
	0x90, /* KEY_PREVIOUSSONG */
	0x93, /* KEY_SYSRQ */
	0x94, /* KEY_BRIGHTNESSDOWN */
	0x95, /* KEY_BRIGHTNESSUP */
	0x97, /* KEY_KBDILLUMDOWN */
	0x98, /* KEY_KBDILLUMUP */
	0x96, /* KEY_PRIVACY_SCREEN_TOGGLE */
	0x9b, /* KEY_MICMUTE */
	0x9e, /* KEY_KBDILLUMTOGGLE */
	0xdd, /* KEY_CONTROLPANEL */
	0xa7, /* KEY_DICTATE */
	0xa9, /* KEY_ACCESSIBILITY */
	0xa8, /* KEY_DO_NOT_DISTURB */
}

// keyboardInfo holds information necessary for validating an ARM keyboard's
// function_row_physmap file.
type keyboardInfo struct {
	numColumns uint32
	numRows    uint32
	shift      uint32
}

func init() {
	testing.AddTest(&testing.Test{
		Func: FunctionRowPhysmapFile,
		Desc: "Validate the contents of the function_row_physmap file",
		Contacts: []string{
			"chromeos-tango@google.com",
		},
		BugComponent: "b:167212", // ChromeOS > Platform > baseOS > Input
		Attr:         []string{"group:mainline", "informational"},
		HardwareDeps: hwdep.D(
			hwdep.CustomTopRowKeyboard(),
			// TODO(b/598311235): Move these exclusions into hwdep.CustomTopRowKeyboard()
			// and custom_top_row_keyboard in platform/tast.
			// Exclude non-Vivaldi models not yet covered there:
			// - hana (MT8173 Oak/Elm pre-2020 board; elm is excluded, hana was missed)
			// - kukui (non-Vivaldi Hammer detachable bases)
			// - staryu starmie/wyrdeer (non-Vivaldi jewel/whitebeard Hammer bases; wugtrio uses Vivaldi)
			// - remaining zork models (#undef CONFIG_KEYBOARD_VIVALDI; only woomax supports Vivaldi)
			hwdep.SkipOnModel(
				"birch", "hana", "hanawl", "maple", "maple14", "sycamore", "sycamore360", "telesu",
				"kakadu", "katsu", "kodama", "krane", "kukui",
				"starmie", "wyrdeer",
				"dalboz", "jelboz", "morphius", "shuboz", "trembyle",
			),
		),
		SoftwareDeps: []string{
			"custom_top_row_keyboard",
		},
	})
}

func FunctionRowPhysmapFile(ctx context.Context, s *testing.State) {
	// Find all physical keyboard /sys/devices paths so lab USB keyboard emulators
	// (such as Google Servo LUFA Keyboard Emulator) do not shadow a DUT's real
	// Vivaldi keyboard.
	keyboardSysPaths, err := input.FindPhysicalKeyboardSysPaths(ctx)
	if err != nil {
		s.Fatal("Failed to query system for physical keyboards: ", err)
	}
	if len(keyboardSysPaths) == 0 {
		s.Fatal("No physical keyboard connected")
	}

	keyboardSysPath, fileBytes, err := selectKeyboardWithFunctionRowPhysmap(keyboardSysPaths)
	if err != nil {
		// This file will not be present for non-Vivaldi devices.
		s.Fatal("Failed to read function_row_physmap file: ", err)
	}

	// Convert the file contents to a string to later be parsed into hex numbers.
	// Use strings.Fields so trailing spaces (emitted by kernel v5.10 hid-vivaldi/atkbd)
	// and empty files do not produce empty scan code tokens.
	fileContents := strings.TrimSpace(string(fileBytes))
	s.Log("Contents of the function_row_physmap file: ", fileContents)

	scanCodeStrs := parseFunctionRowPhysmap(fileBytes)

	if len(scanCodeStrs) < minimumNumExpectedCodes {
		s.Errorf("Not enough scan codes are present (have %d, need at least %d)", len(scanCodeStrs), minimumNumExpectedCodes)
	}

	keyboardInfo := &keyboardInfo{}
	isHID := isHIDKeyboard(keyboardSysPath)
	isArmMatrix := !isHID && (runtime.GOARCH == "arm" || runtime.GOARCH == "arm64")
	s.Logf("Validating function_row_physmap from %s (hid=%v, armMatrix=%v)", keyboardSysPath, isHID, isArmMatrix)
	if isArmMatrix {
		// ARM cros_ec_keyb matrix keyboards use rows and columns from the
		// device tree to encode scancodes, whereas HID Vivaldi keyboards
		// report 32-bit HID usage codes and have no of_node matrix.
		err = populateKeyboardInfo(keyboardInfo, keyboardSysPath)
		if err != nil {
			s.Fatal("Failed to populate keyboard info: ", err)
		}
	}

	nonZero := false
	for _, scanCodeStr := range scanCodeStrs {
		// Decode each scan code into a 4-byte hex number.
		scanCode64, err := strconv.ParseUint(scanCodeStr, 16, 32)
		if err != nil {
			s.Errorf("Failed to parse scan code %s: %v", scanCodeStr, err)
			continue
		}

		scanCode := uint32(scanCode64)
		if scanCode != 0 {
			// Record that not all scan codes are zero.
			nonZero = true
		}

		if isHID {
			if !isValidHIDScanCode(scanCode) {
				s.Errorf("'%X' is not a valid HID scan code", scanCode)
			}
		} else if isArmMatrix {
			if !isValidARMScanCode(scanCode, keyboardInfo) {
				s.Errorf("'%X' is not a valid scan code", scanCode)
			}
		} else {
			if !isValidAMDScanCode(scanCode) {
				s.Errorf("'%X' is not a valid scan code", scanCode)
			}
		}
	}

	if !nonZero {
		// The function_row_physmap file can contain all zeros when there is a failure in parsing
		// the HID report for the device.
		s.Fatal("function_row_physmap file contains all zeros")
	}
}

// parseFunctionRowPhysmap splits the contents of function_row_physmap into hex
// scan code tokens, tolerating trailing whitespace and empty files.
func parseFunctionRowPhysmap(fileBytes []byte) []string {
	return strings.Fields(strings.TrimSpace(string(fileBytes)))
}

// selectKeyboardWithFunctionRowPhysmap finds the first physical keyboard sysfs path
// that exposes device/function_row_physmap and returns its path and contents.
func selectKeyboardWithFunctionRowPhysmap(sysPaths []string) (string, []byte, error) {
	var checked []string
	var readErrs []string
	for _, sysPath := range sysPaths {
		physmapPath := path.Join(sysPath, functionRowPhysmapDevicePath)
		fileBytes, err := os.ReadFile(physmapPath)
		if err == nil {
			return sysPath, fileBytes, nil
		}
		checked = append(checked, physmapPath)
		if !errors.Is(err, os.ErrNotExist) {
			readErrs = append(readErrs, fmt.Sprintf("%s: %v", physmapPath, err))
		}
	}
	if len(readErrs) > 0 {
		return "", nil, errors.Errorf("failed to read function_row_physmap (%s; checked: %s)", strings.Join(readErrs, "; "), strings.Join(checked, ", "))
	}
	return "", nil, errors.Errorf("no physical keyboard exposes function_row_physmap (checked: %s)", strings.Join(checked, ", "))
}

// isHIDKeyboard reports whether the keyboard at keyboardSysPath is backed by a
// Linux HID device (which exposes device/report_descriptor and uses hid-vivaldi-common).
func isHIDKeyboard(keyboardSysPath string) bool {
	_, err := os.Stat(path.Join(keyboardSysPath, hidReportDescriptorDevicePath))
	return err == nil
}

// populateKeyboardInfo reads the keyboard's rows and columns properties from
// its device tree and populates the provided keyboardInfo.
func populateKeyboardInfo(keyboardInfo *keyboardInfo, keyboardSysPath string) error {
	// Read keyboard rows.
	keyboardRowsFile := path.Join(keyboardSysPath, armKeyboardRowsPath)
	numRowsBytes, err := os.ReadFile(keyboardRowsFile)
	if err != nil {
		return errors.Wrap(err, "failed to read keyboard's num-rows property")
	}
	keyboardInfo.numRows = binary.BigEndian.Uint32(numRowsBytes)

	// Read keyboard columns.
	keyboardColumnsFile := path.Join(keyboardSysPath, armKeyboardColumnsPath)
	numColumnsBytes, err := os.ReadFile(keyboardColumnsFile)
	if err != nil {
		return errors.Wrap(err, "failed to read keyboard's num-columns property")
	}
	keyboardInfo.numColumns = binary.BigEndian.Uint32(numColumnsBytes)

	// Keyboard shift is ceil(log2(numColumns)), matching Linux kernel's
	// get_count_order(cols) in drivers/input/keyboard/cros_ec_keyb.c.
	keyboardInfo.shift = armRowShift(keyboardInfo.numColumns)

	return nil
}

// armRowShift returns ceil(log2(numColumns)), matching Linux get_count_order().
func armRowShift(numColumns uint32) uint32 {
	if numColumns <= 1 {
		return 0
	}
	return uint32(bits.Len32(numColumns - 1))
}

// isValidARMScanCode decodes the provided ARM-encoded scan code into its row
// and column and validates that both the row and column are less than the
// keyboard's total number of rows and columns, respectively.
//
// As seen in the MATRIX_SCAN_CODE definition at the link below, each scan code
// is encoded as follows:
// scanCode = (row << shift) + col
//
// https://source.chromium.org/chromiumos/chromiumos/codesearch/+/main:src/third_party/kernel/upstream/include/linux/input/matrix_keypad.h
func isValidARMScanCode(scanCode uint32, keyboardInfo *keyboardInfo) bool {
	row := scanCode >> keyboardInfo.shift
	col := scanCode & ((1 << keyboardInfo.shift) - 1)
	return row < keyboardInfo.numRows && col < keyboardInfo.numColumns
}

// isValidAMDScanCode checks if the provided scan code is in the array of known
// AMD Vivaldi scan codes.
func isValidAMDScanCode(scanCode uint32) bool {
	for _, validScanCode := range validAMDScanCodes {
		if scanCode == validScanCode {
			return true
		}
	}

	return false
}

// isValidHIDScanCode checks if the provided scan code is in the array of
// known HID Vivaldi usage codes.
func isValidHIDScanCode(scanCode uint32) bool {
	for _, validScanCode := range validHIDScanCodes {
		if scanCode == validScanCode {
			return true
		}
	}

	return false
}
