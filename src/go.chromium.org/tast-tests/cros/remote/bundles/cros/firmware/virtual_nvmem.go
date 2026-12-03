// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package firmware

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"go.chromium.org/tast-tests/cros/remote/firmware/fixture"
	"go.chromium.org/tast/core/dut"
	"go.chromium.org/tast/core/errors"
	"go.chromium.org/tast/core/ssh"
	"go.chromium.org/tast/core/testing"
	"go.chromium.org/tast/core/testing/hwdep"
)

const (
	virtualNvmemReadSuccess           string = "NVRAM_RESULT_SUCCESS"
	virtualNvmemReadSpaceDoesNotExist string = "NVRAM_RESULT_SPACE_DOES_NOT_EXIST"
)

var (
	virtualNvmemRE = regexp.MustCompile(`result: ([A-Z_]*)\s+data: ([0-9A-F]*)\n`)
)

type virtualNvmemResult struct {
	status    string
	data      string
	length    int
	allZeroes bool
	allFs     bool
}
type virtualNvmemParam struct {
	space     int
	status    string
	length    int
	minLength int
	okZeroes  bool
	okFs      bool
	onlyNt    bool
}

func init() {
	testing.AddTest(&testing.Test{
		Func:         VirtualNvmem,
		Desc:         "Verifies virtual nvmem spaces",
		Attr:         []string{"firmware_cr50", "group:firmware"},
		Contacts:     []string{"cros-hwsec@google.com", "mruthven@google.com"},
		BugComponent: "b:1188704",
		SoftwareDeps: []string{"tpm", "no_tpm_dynamic"},
		Fixture:      fixture.NormalMode,
		Timeout:      10 * time.Minute,
		Params: []testing.Param{{
			Name: "board_id",
			Val: virtualNvmemParam{
				space:  0,
				length: 24,
				status: virtualNvmemReadSuccess,
			},
		}, {
			Name: "sn_data",
			Val: virtualNvmemParam{
				space:  1,
				length: 32,
				status: virtualNvmemReadSuccess,
				okFs:   true,
			},
		}, {
			Name: "g2f_cert",
			Val: virtualNvmemParam{
				space:     2,
				minLength: 600,
				status:    virtualNvmemReadSuccess,
			},
		}, {
			Name: "rsu_dev_id",
			Val: virtualNvmemParam{
				space:  3,
				length: 64,
				status: virtualNvmemReadSuccess,
			},
		}, {
			Name:              "rma_cr50",
			ExtraHardwareDeps: hwdep.D(hwdep.HasGSCCr50()),
			Val: virtualNvmemParam{
				space:  4,
				length: 0,
				status: virtualNvmemReadSuccess,
			},
		}, {
			Name:              "rma_ti50",
			ExtraHardwareDeps: hwdep.D(hwdep.HasGSCTi50()),
			Val: virtualNvmemParam{
				space:  4,
				status: virtualNvmemReadSpaceDoesNotExist,
			},
		}, {
			Name:              "wv_rot_cr50",
			ExtraHardwareDeps: hwdep.D(hwdep.HasGSCCr50()),
			Val: virtualNvmemParam{
				space:  5,
				length: 0,
				status: virtualNvmemReadSuccess,
			},
		}, {
			Name:              "wv_rot_ti50",
			ExtraHardwareDeps: hwdep.D(hwdep.HasGSCTi50()),
			Val: virtualNvmemParam{
				space:    5,
				length:   192,
				okZeroes: true,
				status:   virtualNvmemReadSuccess,
			},
		}, {
			Name: "factory_config",
			Val: virtualNvmemParam{
				space:    6,
				length:   16,
				status:   virtualNvmemReadSuccess,
				okZeroes: true,
			},
		}, {
			Name:              "wv_rot_cert_cr50",
			ExtraHardwareDeps: hwdep.D(hwdep.HasGSCCr50()),
			Val: virtualNvmemParam{
				space:  7,
				length: 0,
				status: virtualNvmemReadSuccess,
			},
		}, {
			Name:              "wv_rot_cert_ti50",
			ExtraHardwareDeps: hwdep.D(hwdep.HasGSCTi50()),
			Val: virtualNvmemParam{
				space:     7,
				minLength: 1000,
				status:    virtualNvmemReadSuccess,
			},
		}, {
			Name:              "cik_cert_cr50",
			ExtraHardwareDeps: hwdep.D(hwdep.HasGSCCr50()),
			Val: virtualNvmemParam{
				space:  8,
				length: 0,
				status: virtualNvmemReadSuccess,
			},
		}, {
			Name:              "cik_cert_ti50",
			ExtraHardwareDeps: hwdep.D(hwdep.HasGSCTi50()),
			Val: virtualNvmemParam{
				space:     8,
				minLength: 900,
				status:    virtualNvmemReadSuccess,
			},
		}, {
			Name: "dc",
			Val: virtualNvmemParam{
				space:     9,
				minLength: 1000,
				status:    virtualNvmemReadSuccess,
			},
		}, {
			Name: "bp",
			Val: virtualNvmemParam{
				space:  10,
				length: 0,
				status: "NVRAM_RESULT_OPERATION_DISABLED",
			},
		}, {
			Name:              "uds_cert_cr50",
			ExtraHardwareDeps: hwdep.D(hwdep.HasGSCCr50()),
			Val: virtualNvmemParam{
				space:  11,
				length: 0,
				status: virtualNvmemReadSuccess,
			},
		}, {
			Name:              "uds_cert_ti50",
			ExtraHardwareDeps: hwdep.D(hwdep.HasGSCTi50()),
			Val: virtualNvmemParam{
				space:     11,
				minLength: 1100,
				status:    virtualNvmemReadSuccess,
				onlyNt:    true,
			},
		}, {
			Name:              "ccd_flags_cr50",
			ExtraHardwareDeps: hwdep.D(hwdep.HasGSCCr50()),
			Val: virtualNvmemParam{
				space:  12,
				length: 0,
				status: virtualNvmemReadSuccess,
			},
		}, {
			Name:              "ccd_flags_ti50",
			ExtraHardwareDeps: hwdep.D(hwdep.HasGSCTi50()),
			Val: virtualNvmemParam{
				space:    12,
				length:   2,
				status:   virtualNvmemReadSuccess,
				okZeroes: true,
			},
		}},
	})
}

// VirtualNvmem verifies virtual nvmem spaces.
func VirtualNvmem(ctx context.Context, s *testing.State) {
	h := s.FixtValue().(*fixture.Value).Helper
	param := s.Param().(virtualNvmemParam)
	if param.space > 31 {
		s.Fatal("Update nvmem read command to support spaces greater than 31")
	}

	if param.onlyNt {
		if isNt, err := isGscNT(ctx, h.DUT); err != nil {
			s.Fatal("Failed to check GSC type: ", err)
		} else if !isNt {
			// Ti50 NT only virtual nvmem spaces still return success on Ti50 DT devices, but there's no data.
			param.length = 0
			param.minLength = 0
		}
	}

	output, err := readVirtualNvmem(ctx, h.DUT, param.space)
	if err != nil {
		s.Fatal("Failed to read virtual nvmem: ", err)
	}
	s.Logf("out: %+v", output)
	if output.status != param.status {
		s.Errorf("Unexpected status: expected %s got %s", param.status, output.status)
	}
	if param.minLength != 0 {
		if output.length < param.minLength {
			s.Errorf("Data too short: expected %d got %d", param.minLength, output.length)
		}
	} else if output.length != param.length {
		s.Errorf("Unexpected data len: expected %d got %d", param.length, output.length)
	}
	if output.allZeroes && !param.okZeroes {
		s.Error("Data contained all 0s")
	}
	if output.allFs && !param.okFs {
		s.Error("Data contained all Fs")
	}
}

// isGscNT returns true if it's a NT device.
func isGscNT(ctx context.Context, d *dut.DUT) (bool, error) {
	output, err := d.Conn().CommandContext(ctx, "gsctool", "-af").Output(ssh.DumpLogOnError)
	if err != nil {
		return false, err
	}
	return strings.Contains(string(output), "device: NT"), nil
}

// readVirtualNvmem runs the command to read the virtual nvmem space.
func readVirtualNvmem(ctx context.Context, d *dut.DUT, space int) (virtualNvmemResult, error) {
	result := virtualNvmemResult{}
	index := fmt.Sprintf("--index=0x3fff%02x", space)
	output, err := d.Conn().CommandContext(ctx, "tpm_manager_client", "read_space", index, "--file=/tmp/virtual_nvmem.txt").Output(ssh.DumpLogOnError)
	if err != nil {
		return result, err
	}
	m := virtualNvmemRE.FindStringSubmatch(string(output))
	if m == nil {
		return result, errors.Errorf("failed to find %s match in output: %s", virtualNvmemRE, output)
	}
	result.status = m[1]
	result.data = m[2]
	result.length = len(result.data)
	result.allZeroes = result.length > 0 && strings.Count(result.data, "0") == result.length
	result.allFs = result.length > 0 && strings.Count(result.data, "F") == result.length
	return result, nil
}
