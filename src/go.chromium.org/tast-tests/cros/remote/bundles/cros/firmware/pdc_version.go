// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package firmware

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	fwCommon "go.chromium.org/tast-tests/cros/common/firmware"
	"go.chromium.org/tast-tests/cros/remote/firmware"
	"go.chromium.org/tast/core/errors"
	"go.chromium.org/tast/core/testing"
	"go.chromium.org/tast/core/testing/hwdep"
)

const (
	pdcDriverRealtek        = "realtek_rts54_pdc"
	pdcDriverTI             = "ti_tps6699_pdc"
	realtekMinMajorVersion  = 16
	fwupFlagHasFWSeriesByte = 1 << 1 // USB_PD_CHIP_INFO_FWUP_FLAG_HAS_FW_SERIES_BYTE
	locateChipTypePDC       = 2
	tiVersionI2CReadLen     = 5
	tiVersionI2CReg         = "0x0f"
	ectoolUnsupportedMarker = "UNSUPPORTED"
)

var (
	usbPDPowerPortRe   = regexp.MustCompile(`Port (\d+)`)
	pdChipVendorIDRe   = regexp.MustCompile(`(?m)^\s*vendor_id:\s*(\S+)`)
	pdChipProductIDRe  = regexp.MustCompile(`(?m)^\s*product_id:\s*(\S+)`)
	pdChipFWVerNumRe   = regexp.MustCompile(`(?m)^\s*fw_version(?:_number)?:\s*(?:0x)?([0-9a-fA-F]+)\s*$`)
	pdChipFWVerDecRe   = regexp.MustCompile(`(?m)^\s*fw_version_dec:\s*\[?([0-9.,\s]+)\]?`)
	pdChipFWUpFlagsRe  = regexp.MustCompile(`(?m)^\s*fw_update_flags:\s*(?:0x)?([0-9a-fA-F]+)\s*$`)
	pdChipFWNameStrRe  = regexp.MustCompile(`(?m)^\s*fw_name_str:\s*['"]?([^'"\r\n]*)['"]?`)
	pdChipDriverNameRe = regexp.MustCompile(`(?m)^\s*driver_name:\s*['"]?([^'"\r\n]*)['"]?`)
	locateChipI2CRe    = regexp.MustCompile(`Bus:\s*I2C;\s*Port:\s*(\d+);\s*Address:\s*(0x[0-9a-fA-F]+)`)
	i2cXfer5BytesRe    = regexp.MustCompile(
		`Read bytes:\s*(?:0x)?([0-9a-fA-F]+)\s+(?:0x)?([0-9a-fA-F]+)\s+(?:0x)?([0-9a-fA-F]+)\s+(?:0x)?([0-9a-fA-F]+)\s+(?:0x)?([0-9a-fA-F]+)`,
	)
)

func init() {
	testing.AddTest(&testing.Test{
		Func: PDCVersion,
		Desc: "Verify PDC firmware versions on all USB-C ports via ectool pdchipinfo",
		Contacts: []string{
			"honscheid@google.com",
			"chromeos-faft@google.com",
		},
		BugComponent: "b:792402", // ChromeOS > Platform > Enablement > Firmware > FAFT
		Attr:         []string{"group:firmware", "firmware_pd_unstable"},
		HardwareDeps: hwdep.D(hwdep.ChromeEC(), hwdep.HasPDCChip()),
		Timeout:      5 * time.Minute,
	})
}

type ectoolRunner func(ctx context.Context, args ...string) (string, error)

type pdChipInfo struct {
	vendorID           string
	productID          string
	fwVersionNumberHex string
	fwVersionDec       []int
	fwVersionString    string
	fwUpdateFlags      uint64
	hasFWUpdateFlags   bool
	fwNameStr          string
	driverName         string
	hasDriverName      bool
}

func (info *pdChipInfo) majorVersion() (int, bool) {
	if len(info.fwVersionDec) < 3 {
		return 0, false
	}
	return info.fwVersionDec[len(info.fwVersionDec)-3], true
}

func (info *pdChipInfo) hasFWSeriesByte() bool {
	return info.hasFWUpdateFlags && (info.fwUpdateFlags&fwupFlagHasFWSeriesByte) != 0
}

type tiFullVersion struct {
	series uint8
	major  uint8
	minor  uint8
	patch  uint8
	source string
}

func (v tiFullVersion) String() string {
	return fmt.Sprintf(
		"series=0x%02X, version=%d.%d.%d (0x%02X%02X%02X%02X, via %s)",
		v.series, v.major, v.minor, v.patch, v.series, v.major, v.minor, v.patch, v.source,
	)
}

// PDCVersion queries ectool pdchipinfo for each USB-C port on the DUT and
// verifies the PDC firmware version for supported PDC drivers.
func PDCVersion(ctx context.Context, s *testing.State) {
	ec := firmware.NewECTool(s.DUT(), firmware.ECToolNameMain)
	runner := func(ctx context.Context, args ...string) (string, error) {
		out, err := ec.Command(ctx, args...).CombinedOutput()
		return string(out), err
	}

	ports, err := listUSBPDPortsFromECTool(ctx, runner)
	if err != nil {
		s.Fatal("Failed to list USB-C ports: ", err)
	}

	if err := verifyPDCVersions(ctx, ports, runner); err != nil {
		s.Fatal("PDC version verification failed: ", err)
	}
}

func listUSBPDPortsFromECTool(ctx context.Context, run ectoolRunner) ([]int, error) {
	out, err := run(ctx, "usbpdpower")
	if err != nil {
		return nil, errors.Wrapf(err, "failed to run ectool usbpdpower (output=%q)", out)
	}
	matches := usbPDPowerPortRe.FindAllStringSubmatch(out, -1)
	if len(matches) == 0 {
		return nil, errors.Errorf("could not find any USB-PD ports in ectool usbpdpower output: %q", out)
	}

	ports := make([]int, 0, len(matches))
	for _, m := range matches {
		p, err := strconv.Atoi(m[1])
		if err != nil {
			return nil, errors.Wrapf(err, "failed to parse port ID %q", m[1])
		}
		ports = append(ports, p)
	}
	return ports, nil
}

// verifyPDCVersions verifies all provided USB-C ports on a PDC-equipped DUT.
func verifyPDCVersions(ctx context.Context, ports []int, run ectoolRunner) error {
	checkedPorts := 0
	for _, port := range ports {
		out, err := run(ctx, "pdchipinfo", strconv.Itoa(port))
		if err != nil {
			if fwCommon.HasECResult(out, fwCommon.ECResultInvalidParam) {
				testing.ContextLogf(ctx, "Port %d returned InvalidParam; ignoring", port)
				continue
			}
			return errors.Wrapf(err, "ectool pdchipinfo %d failed (output=%q)", port, out)
		}

		info := parsePDChipInfo(out)
		testing.ContextLogf(
			ctx,
			"Port %d PDC info: fw_version=%s, fw_name_str=%s, VID=%s, PID=%s, driver_name=%s",
			port,
			defaultMissing(info.fwVersionString),
			defaultMissing(info.fwNameStr),
			defaultMissing(info.vendorID),
			defaultMissing(info.productID),
			defaultMissing(info.driverName),
		)

		if !info.hasDriverName || info.driverName == ectoolUnsupportedMarker {
			return errors.Errorf("port %d is missing a supported 'driver_name:' in ectool pdchipinfo output (got %q)", port, defaultMissing(info.driverName))
		}

		checkedPorts++
		if err := verifyPortPDC(ctx, port, info, run); err != nil {
			return err
		}
	}

	if checkedPorts == 0 {
		return errors.New("no valid USB-C ports responded to ectool pdchipinfo")
	}
	return nil
}

func parsePDChipInfo(output string) pdChipInfo {
	var info pdChipInfo
	info.vendorID, _ = extractRegexGroup(pdChipVendorIDRe, output)
	info.productID, _ = extractRegexGroup(pdChipProductIDRe, output)
	info.fwVersionNumberHex, _ = extractRegexGroup(pdChipFWVerNumRe, output)
	info.fwNameStr, _ = extractRegexGroup(pdChipFWNameStrRe, output)
	info.driverName, info.hasDriverName = extractRegexGroup(pdChipDriverNameRe, output)

	if flagsHex, ok := extractRegexGroup(pdChipFWUpFlagsRe, output); ok && flagsHex != "" {
		if flags, err := strconv.ParseUint(flagsHex, 16, 64); err == nil {
			info.fwUpdateFlags = flags
			info.hasFWUpdateFlags = true
		}
	}

	if rawVer, ok := extractRegexGroup(pdChipFWVerDecRe, output); ok && rawVer != "" {
		fields := strings.FieldsFunc(rawVer, func(r rune) bool {
			return r == ',' || r == '.' || r == ' ' || r == '\t'
		})
		nums := make([]int, 0, len(fields))
		valid := true
		for _, f := range fields {
			n, err := strconv.Atoi(f)
			if err != nil {
				valid = false
				break
			}
			nums = append(nums, n)
		}
		if valid && len(nums) > 0 {
			info.fwVersionDec = nums
			if len(nums) >= 3 {
				info.fwVersionString = fmt.Sprintf(
					"%d.%d.%d",
					nums[len(nums)-3],
					nums[len(nums)-2],
					nums[len(nums)-1],
				)
			} else {
				info.fwVersionString = rawVer
			}
		}
	}
	return info
}

func verifyPortPDC(ctx context.Context, port int, info pdChipInfo, run ectoolRunner) error {
	switch info.driverName {
	case pdcDriverRealtek:
		return verifyRealtekPDC(port, info)
	case pdcDriverTI:
		return verifyTIPDC(ctx, port, info, run)
	default:
		return errors.Errorf("port %d has unknown PDC driver_name: %q", port, info.driverName)
	}
}

func verifyRealtekPDC(port int, info pdChipInfo) error {
	major, ok := info.majorVersion()
	if !ok {
		return errors.Errorf("port %d (%s): failed to parse major version from fw_version_dec", port, info.driverName)
	}
	if major < realtekMinMajorVersion {
		return errors.Errorf(
			"port %d (%s): Realtek PDC major version %d (FW %s) must be >= %d",
			port, info.driverName, major, info.fwVersionString, realtekMinMajorVersion,
		)
	}
	return nil
}

func verifyTIPDC(ctx context.Context, port int, info pdChipInfo, run ectoolRunner) error {
	fullVer, ok := parseTIVersionFromChipInfo(info)
	if !ok {
		if info.hasFWSeriesByte() {
			testing.ContextLogf(
				ctx,
				"Port %d (%s): USB_PD_CHIP_INFO_FWUP_FLAG_HAS_FW_SERIES_BYTE is set (fw_update_flags=0x%x) but fw_version_number (%q) is missing or unparsable; falling back to I2C transfer",
				port, info.driverName, info.fwUpdateFlags, defaultMissing(info.fwVersionNumberHex),
			)
		} else {
			flagsStr := "<missing>"
			if info.hasFWUpdateFlags {
				flagsStr = fmt.Sprintf("0x%x", info.fwUpdateFlags)
			}
			testing.ContextLogf(
				ctx,
				"Port %d (%s): USB_PD_CHIP_INFO_FWUP_FLAG_HAS_FW_SERIES_BYTE not set (fw_update_flags=%s); falling back to I2C transfer",
				port, info.driverName, flagsStr,
			)
		}
		var err error
		fullVer, err = readTIVersionViaI2C(ctx, port, run)
		if err != nil {
			return errors.Wrapf(err, "port %d (%s): failed to obtain full TI PDC FW version", port, info.driverName)
		}
	}

	testing.ContextLogf(ctx, "Port %d (%s): Full TI PDC FW: %s", port, info.driverName, fullVer)

	switch fullVer.series {
	case 0x00, 0xF2:
		testing.ContextLogf(ctx, "Port %d (%s): TI PDC production firmware verified (%s)", port, info.driverName, fullVer)
		return nil
	case 0xC0, 0xC2, 0xE0, 0xE2:
		return errors.Errorf("port %d (%s): TI PDC is running test or RC firmware (%s)", port, info.driverName, fullVer)
	default:
		return errors.Errorf("port %d (%s): TI PDC has unknown firmware series (%s)", port, info.driverName, fullVer)
	}
}

// parseTIVersionFromChipInfo extracts the full 4-byte TI PDC version from
// fw_version_number when USB_PD_CHIP_INFO_FWUP_FLAG_HAS_FW_SERIES_BYTE is set
// in fw_update_flags (byte 7 is the series byte; bytes [2..0] are major, minor,
// patch).
func parseTIVersionFromChipInfo(info pdChipInfo) (tiFullVersion, bool) {
	if !info.hasFWSeriesByte() || info.fwVersionNumberHex == "" {
		return tiFullVersion{}, false
	}
	val, err := strconv.ParseUint(info.fwVersionNumberHex, 16, 64)
	if err != nil {
		return tiFullVersion{}, false
	}
	return tiFullVersion{
		series: uint8((val >> 56) & 0xFF),
		major:  uint8((val >> 16) & 0xFF),
		minor:  uint8((val >> 8) & 0xFF),
		patch:  uint8(val & 0xFF),
		source: "fw_version_number",
	}, true
}

func readTIVersionViaI2C(ctx context.Context, port int, run ectoolRunner) (tiFullVersion, error) {
	locateOut, err := run(ctx, "locatechip", strconv.Itoa(locateChipTypePDC), strconv.Itoa(port))
	if err != nil {
		return tiFullVersion{}, errors.Wrapf(err, "ectool locatechip %d %d failed (output=%q)", locateChipTypePDC, port, locateOut)
	}

	locMatch := locateChipI2CRe.FindStringSubmatch(locateOut)
	if locMatch == nil {
		return tiFullVersion{}, errors.Errorf("failed to parse I2C bus/address from ectool locatechip output: %q", locateOut)
	}
	i2cPort := locMatch[1]
	i2cAddr := locMatch[2]

	xferOut, err := run(ctx, "i2cxfer", i2cPort, i2cAddr, strconv.Itoa(tiVersionI2CReadLen), tiVersionI2CReg)
	if err != nil {
		return tiFullVersion{}, errors.Wrapf(
			err,
			"ectool i2cxfer %s %s %d %s failed (output=%q)",
			i2cPort, i2cAddr, tiVersionI2CReadLen, tiVersionI2CReg, xferOut,
		)
	}

	xferMatch := i2cXfer5BytesRe.FindStringSubmatch(xferOut)
	if xferMatch == nil {
		return tiFullVersion{}, errors.Errorf("failed to parse 5-byte TI version from ectool i2cxfer output: %q", xferOut)
	}

	parseHexByte := func(s string) (uint8, error) {
		v, err := strconv.ParseUint(s, 16, 8)
		if err != nil {
			return 0, err
		}
		return uint8(v), nil
	}
	length, err := parseHexByte(xferMatch[1])
	if err != nil {
		return tiFullVersion{}, errors.Wrapf(err, "failed to parse length byte %q", xferMatch[1])
	}
	if length != 0x04 {
		return tiFullVersion{}, errors.Errorf("unexpected TI version I2C length byte 0x%02x (expected 0x04) in output: %q", length, xferOut)
	}
	patch, err := parseHexByte(xferMatch[2])
	if err != nil {
		return tiFullVersion{}, errors.Wrapf(err, "failed to parse patch byte %q", xferMatch[2])
	}
	minor, err := parseHexByte(xferMatch[3])
	if err != nil {
		return tiFullVersion{}, errors.Wrapf(err, "failed to parse minor byte %q", xferMatch[3])
	}
	major, err := parseHexByte(xferMatch[4])
	if err != nil {
		return tiFullVersion{}, errors.Wrapf(err, "failed to parse major byte %q", xferMatch[4])
	}
	series, err := parseHexByte(xferMatch[5])
	if err != nil {
		return tiFullVersion{}, errors.Wrapf(err, "failed to parse series byte %q", xferMatch[5])
	}

	return tiFullVersion{
		series: series,
		major:  major,
		minor:  minor,
		patch:  patch,
		source: "i2cxfer",
	}, nil
}

func extractRegexGroup(re *regexp.Regexp, s string) (string, bool) {
	m := re.FindStringSubmatch(s)
	if m == nil {
		return "", false
	}
	val, _, _ := strings.Cut(m[1], "\x00")
	return strings.TrimSpace(val), true
}

func defaultMissing(s string) string {
	if s == "" {
		return "<missing>"
	}
	return s
}
