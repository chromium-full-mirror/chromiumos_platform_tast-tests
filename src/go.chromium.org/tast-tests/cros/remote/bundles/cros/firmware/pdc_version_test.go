// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package firmware

import (
	"context"
	"fmt"
	"strings"
	gotesting "testing"

	"go.chromium.org/tast/core/errors"
)

const (
	sampleRealtekCEctoolPass = `vendor_id: 0x18d1
product_id: 0x5070
device_id: 0x0
fw_version: 0x101404
fw_version_dec: 0.0.0.0.0.16.20.4
min_req_fw_version: 0x0
fw_update_flags: 0x0000
fw_name_str: 'GOOG0511'
driver_name: 'realtek_rts54_pdc'
`
	sampleRealtekRustEctoolFail = "vendor_id: 0x18d1\n" +
		"product_id: 0x5075\n" +
		"device_id: 0x0\n" +
		"fw_version_number: 0000000000004204\n" +
		"fw_version_dec: [0, 0, 0, 0, 0, 0, 66, 4]\n" +
		"min_req_fw_version: 0000000000000000\n" +
		"fw_update_flags: 0x0\n" +
		"fw_name_str: 'GOOG0H10\x00\x00\x00\x00\x00'\n" +
		"driver_name: 'realtek_rts54_pdc\x00\x00\x00\x00\x00\x00\x00\x00'\n"
	sampleTINoSeriesFlagCEctool = `vendor_id: 0x18d1
product_id: 0x507c
device_id: 0x0
fw_version: 0x132006
fw_version_dec: 0.0.0.0.0.19.32.6
min_req_fw_version: 0x0
fw_update_flags: 0x0001
fw_name_str: 'GOOG0Q51'
driver_name: 'ti_tps6699_pdc'
`
	sampleNonPDCUnsupported = `vendor_id: 0x416
product_id: 0xc301
device_id: 0x1
fw_version: UNSUPPORTED
min_req_fw_version: 0x0
fw_update_flags: UNSUPPORTED
fw_name_str: UNSUPPORTED
driver_name: UNSUPPORTED
`
	sampleNonPDCMissingLine = `vendor_id: 0x416
product_id: 0xc301
device_id: 0x1
fw_version: UNSUPPORTED
min_req_fw_version: 0000000000000000
`
	sampleUnknownDriver = `vendor_id: 0x18d1
product_id: 0x5099
device_id: 0x0
fw_version_dec: 0.0.0.0.0.20.1.0
min_req_fw_version: 0x0
fw_name_str: 'GOOG9999'
driver_name: 'unknown_vendor_pdc'
`
)

func tiOutputWithSeriesByte(fwVersion, fwUpdateFlags string) string {
	return fmt.Sprintf(`vendor_id: 0x18d1
product_id: 0x507c
device_id: 0x0
fw_version: %s
fw_version_dec: 0.0.0.0.0.19.32.6
min_req_fw_version: 0x0
fw_update_flags: %s
fw_name_str: 'GOOG0Q51'
driver_name: 'ti_tps6699_pdc'
`, fwVersion, fwUpdateFlags)
}

func TestParsePDChipInfo(t *gotesting.T) {
	info := parsePDChipInfo(sampleRealtekCEctoolPass)
	if info.vendorID != "0x18d1" || info.productID != "0x5070" {
		t.Fatalf("unexpected VID/PID: %q / %q", info.vendorID, info.productID)
	}
	if info.fwVersionNumberHex != "101404" {
		t.Fatalf("fwVersionNumberHex = %q, want 101404", info.fwVersionNumberHex)
	}
	if info.fwVersionString != "16.20.4" {
		t.Fatalf("fwVersionString = %q, want 16.20.4", info.fwVersionString)
	}
	major, ok := info.majorVersion()
	if !ok || major != 16 {
		t.Fatalf("majorVersion() = (%d, %v), want (16, true)", major, ok)
	}
	if !info.hasFWUpdateFlags || info.fwUpdateFlags != 0 || info.hasFWSeriesByte() {
		t.Fatalf("unexpected fwUpdateFlags: val=%#x has=%v hasSeries=%v", info.fwUpdateFlags, info.hasFWUpdateFlags, info.hasFWSeriesByte())
	}
	if info.fwNameStr != "GOOG0511" || info.driverName != "realtek_rts54_pdc" || !info.hasDriverName {
		t.Fatalf("unexpected fwNameStr/driverName: %q / %q (has=%v)", info.fwNameStr, info.driverName, info.hasDriverName)
	}

	rustInfo := parsePDChipInfo(sampleRealtekRustEctoolFail)
	if rustInfo.fwNameStr != "GOOG0H10" || rustInfo.driverName != "realtek_rts54_pdc" {
		t.Fatalf("expected trimmed strings, got %q / %q", rustInfo.fwNameStr, rustInfo.driverName)
	}
	if rustInfo.fwVersionString != "0.66.4" {
		t.Fatalf("rustInfo.fwVersionString = %q, want 0.66.4", rustInfo.fwVersionString)
	}
}

func TestListUSBPDPortsFromECTool(t *gotesting.T) {
	run := func(_ context.Context, args ...string) (string, error) {
		if len(args) == 1 && args[0] == "usbpdpower" {
			return "Port 0: Disconnected\nPort 1: SNK Charger PD 20000mV / 3250mA\nPort 2: Disconnected\n", nil
		}
		return "", errors.New("unexpected command")
	}
	ports, err := listUSBPDPortsFromECTool(context.Background(), run)
	if err != nil {
		t.Fatalf("listUSBPDPortsFromECTool() unexpected error: %v", err)
	}
	if len(ports) != 3 || ports[0] != 0 || ports[1] != 1 || ports[2] != 2 {
		t.Fatalf("ports = %v, want [0 1 2]", ports)
	}
}

func TestVerifyPDCVersions(t *gotesting.T) {
	type mockResp struct {
		out string
		err error
	}

	makeRunner := func(m map[string]mockResp) ectoolRunner {
		return func(_ context.Context, args ...string) (string, error) {
			key := strings.Join(args, " ")
			resp, ok := m[key]
			if !ok {
				return "", errors.Errorf("unexpected ectool command: %s", key)
			}
			return resp.out, resp.err
		}
	}

	for _, tc := range []struct {
		name       string
		ports      []int
		responses  map[string]mockResp
		wantErrSub string
	}{
		{
			name:  "realtek major >= 16 passes",
			ports: []int{0, 1},
			responses: map[string]mockResp{
				"pdchipinfo 0": {out: sampleRealtekCEctoolPass},
				"pdchipinfo 1": {out: sampleRealtekCEctoolPass},
			},
		},
		{
			name:  "realtek major < 16 fails",
			ports: []int{0},
			responses: map[string]mockResp{
				"pdchipinfo 0": {out: sampleRealtekRustEctoolFail},
			},
			wantErrSub: "must be >= 16",
		},
		{
			name:  "TI via series flag prod 0x00 and 0xF2 passes",
			ports: []int{0, 1},
			responses: map[string]mockResp{
				"pdchipinfo 0": {out: tiOutputWithSeriesByte("0x132006", "0x0002")},
				"pdchipinfo 1": {out: tiOutputWithSeriesByte("0xf200000000132006", "0x0003")},
			},
		},
		{
			name:  "TI via series flag RC 0xC0 fails",
			ports: []int{0},
			responses: map[string]mockResp{
				"pdchipinfo 0": {out: tiOutputWithSeriesByte("0xc000000000132006", "0x0002")},
			},
			wantErrSub: "test or RC firmware",
		},
		{
			name:  "TI via series flag test 0xE2 fails",
			ports: []int{0},
			responses: map[string]mockResp{
				"pdchipinfo 0": {out: tiOutputWithSeriesByte("e200000000132006", "0x2")},
			},
			wantErrSub: "test or RC firmware",
		},
		{
			name:  "TI via series flag unknown series fails",
			ports: []int{0},
			responses: map[string]mockResp{
				"pdchipinfo 0": {out: tiOutputWithSeriesByte("0x9900000000132006", "0x0002")},
			},
			wantErrSub: "unknown firmware series",
		},
		{
			name:  "TI without series flag ignores byte 7 and falls back to i2cxfer",
			ports: []int{0, 1},
			responses: map[string]mockResp{
				"pdchipinfo 0":          {out: tiOutputWithSeriesByte("0xe000000000132006", "0x0001")},
				"locatechip 2 0":        {out: "Bus: I2C; Port: 1; Address: 0x24 (7-bit format)\n"},
				"i2cxfer 1 0x24 5 0x0f": {out: "Read bytes: 0x04 0x06 0x20 0x13 00\n"},
				"pdchipinfo 1":          {out: sampleTINoSeriesFlagCEctool},
				"locatechip 2 1":        {out: "Bus: I2C; Port: 1; Address: 0x20 (7-bit format)\n"},
				"i2cxfer 1 0x20 5 0x0f": {out: "Read bytes: 0x04 0x06 0x20 0x13 0xf2\n"},
			},
		},
		{
			name:  "TI fallback to i2cxfer test series 0xe0 fails",
			ports: []int{0},
			responses: map[string]mockResp{
				"pdchipinfo 0":          {out: sampleTINoSeriesFlagCEctool},
				"locatechip 2 0":        {out: "Bus: I2C; Port: 1; Address: 0x24 (7-bit format)\n"},
				"i2cxfer 1 0x24 5 0x0f": {out: "Read bytes: 0x04 0x06 0x20 0x13 0xe0\n"},
			},
			wantErrSub: "test or RC firmware",
		},
		{
			name:  "TI fallback i2cxfer invalid length byte 0x00 fails",
			ports: []int{0},
			responses: map[string]mockResp{
				"pdchipinfo 0":          {out: sampleTINoSeriesFlagCEctool},
				"locatechip 2 0":        {out: "Bus: I2C; Port: 1; Address: 0x24 (7-bit format)\n"},
				"i2cxfer 1 0x24 5 0x0f": {out: "Read bytes: 0x00 0x00 0x00 0x00 0x00\n"},
			},
			wantErrSub: "unexpected TI version I2C length byte 0x00",
		},
		{
			name:  "TI fallback locatechip failure fails",
			ports: []int{0},
			responses: map[string]mockResp{
				"pdchipinfo 0":   {out: sampleTINoSeriesFlagCEctool},
				"locatechip 2 0": {out: "Index too large\n", err: errors.New("exit status 1")},
			},
			wantErrSub: "locatechip 2 0 failed",
		},
		{
			name:  "missing driver_name fails",
			ports: []int{0, 1},
			responses: map[string]mockResp{
				"pdchipinfo 0": {out: sampleNonPDCMissingLine},
			},
			wantErrSub: "missing a supported 'driver_name:'",
		},
		{
			name:  "UNSUPPORTED driver_name fails",
			ports: []int{0, 1},
			responses: map[string]mockResp{
				"pdchipinfo 0": {out: sampleNonPDCUnsupported},
			},
			wantErrSub: "missing a supported 'driver_name:'",
		},
		{
			name:  "unknown driver_name fails",
			ports: []int{0},
			responses: map[string]mockResp{
				"pdchipinfo 0": {out: sampleUnknownDriver},
			},
			wantErrSub: "unknown PDC driver_name",
		},
		{
			name:  "INVALID_PARAM and InvalidParam ports are ignored",
			ports: []int{0, 1, 2},
			responses: map[string]mockResp{
				"pdchipinfo 0": {out: sampleRealtekCEctoolPass},
				"pdchipinfo 1": {out: "EC result 3 (INVALID_PARAM)\n", err: errors.New("exit status 3")},
				"pdchipinfo 2": {out: "Error: InvalidParam\n\nCaused by:\n    host command failed: (3) InvalidParam\n", err: errors.New("exit status 1")},
			},
		},
		{
			name:  "non-InvalidParam pdchipinfo error fails",
			ports: []int{0, 1},
			responses: map[string]mockResp{
				"pdchipinfo 0": {out: sampleRealtekCEctoolPass},
				"pdchipinfo 1": {out: "EC result 2 (ERROR)\n", err: errors.New("exit status 2")},
			},
			wantErrSub: "ectool pdchipinfo 1 failed",
		},
		{
			name:  "all ports InvalidParam fails",
			ports: []int{0, 1},
			responses: map[string]mockResp{
				"pdchipinfo 0": {out: "EC result 3 (INVALID_PARAM)\n", err: errors.New("exit status 3")},
				"pdchipinfo 1": {out: "Error: InvalidParam\n\nCaused by:\n    host command failed: (3) InvalidParam\n", err: errors.New("exit status 1")},
			},
			wantErrSub: "no valid USB-C ports",
		},
	} {
		t.Run(tc.name, func(t *gotesting.T) {
			err := verifyPDCVersions(context.Background(), tc.ports, makeRunner(tc.responses))
			if tc.wantErrSub != "" {
				if err == nil {
					t.Fatalf("verifyPDCVersions() = nil, want error containing %q", tc.wantErrSub)
				}
				if !strings.Contains(err.Error(), tc.wantErrSub) {
					t.Fatalf("verifyPDCVersions() error = %q, want substring %q", err.Error(), tc.wantErrSub)
				}
				return
			}
			if err != nil {
				t.Fatalf("verifyPDCVersions() unexpected error: %v", err)
			}
		})
	}
}
