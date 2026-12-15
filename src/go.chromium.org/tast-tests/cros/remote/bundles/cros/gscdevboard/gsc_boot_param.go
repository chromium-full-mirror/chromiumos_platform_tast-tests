// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package gscdevboard

import (
	"bytes"
	"context"
	"encoding/hex"
	"regexp"
	"time"

	"github.com/google/go-tpm/tpm2"

	"go.chromium.org/tast-tests/cros/common/firmware/ti50"
	"go.chromium.org/tast-tests/cros/remote/firmware/ti50/fixture"
	"go.chromium.org/tast-tests/cros/remote/firmware/ti50/utils"
	"go.chromium.org/tast/core/ctxutil"
	"go.chromium.org/tast/core/testing"
)

var (
	// Boot param test output if verification passed.
	successRE = regexp.MustCompile(`SUCCESS!`)
)

func init() {
	testing.AddTest(&testing.Test{
		Func:    GSCBootParam,
		Desc:    "Verify boot_params_test and ReservedMem / versioned_seed checks succeed",
		Timeout: 30 * time.Second,
		Contacts: []string{
			"cros-hwsec@google.com", // CrOS GSC Developers
			"aluo@google.com",       // Test Author
		},
		BugComponent: "b:715469", // ChromeOS > Platform > System > Hardware Security > HwSec GSC > Ti50
		Attr: []string{"group:gsc",
			"gsc_h1_shield", "gsc_dt_shield", "gsc_ot_shield",
			"gsc_image_ti50", "gsc_nightly"},
		Fixture: fixture.GSCOpenCCD,
	})
}

func readBootParam(s *testing.State, tpm *utils.TpmHelper) []byte {
	nh, size, err := nvReadPublic(tpm, bootParams)
	if err != nil {
		s.Fatal("NV_ReadPublic failed: ", err)
	}
	readCmd := tpm2.NVRead{AuthHandle: ti50.RootPlatformHandle, NVIndex: nh, Size: size}
	resp, err := readCmd.Execute(tpm)
	if err != nil {
		s.Fatal("NV_Read failed: ", err)
	}
	if len(resp.Data.Buffer) != int(size) {
		s.Fatalf("NV_Read returned %d bytes, want %d", len(resp.Data.Buffer), size)
	}
	return resp.Data.Buffer
}

func verifyReservedMemEqual(s *testing.State, phase string, want, got map[string][]byte) {
	for compat, blob := range want {
		if !bytes.Equal(blob, got[compat]) {
			s.Fatalf("ReservedMem %s changed %s", compat, phase)
		}
	}
}

func verifyReservedMemAfterTpmReset(s *testing.State, before, after map[string][]byte) {
	for compat, blob := range before {
		same := bytes.Equal(blob, after[compat])
		if compat == utils.BootParamVersionedSeedCompat && !same {
			s.Fatalf("%s changed across TPM Reset", compat)
		} else if compat != utils.BootParamVersionedSeedCompat && same {
			s.Fatalf("%s did not rotate across TPM Reset", compat)
		}
	}
}

// GSCBootParam verifies boot_param_test passes and validates ReservedMem
// (including seed persistence across S3 and rotation on TPM Reset).
func GSCBootParam(ctx context.Context, s *testing.State) {
	b := utils.NewDevboardHelper(s, s.FixtValue().(*fixture.Value))
	i := ti50.MustOpenCrOSImage(ctx, b, s, b.TestbedType)
	defer i.Close(ctx)

	// Reserve 15 seconds after tpm startup for test
	tpmCtx, cancel := ctxutil.Shorten(ctx, 15*time.Second)
	defer cancel()

	tpm := b.ResetAndTpmStartupForBus(tpmCtx, i, ti50.TpmBusSpi, ti50.CCDModeOn, ti50.FfClamshell)
	bootParamBin := readBootParam(s, tpm)

	output, dice, testMs, err := b.BootParamTest(ctx, bootParamBin, true, true)
	if err != nil {
		s.Fatal("boot_param_test error: ", err)
	}

	s.Logf("boot_param_test output: %s", output)
	s.Logf("boot_param_test dice: %s", hex.EncodeToString(dice))
	s.Logf("boot_param_test took %d ms", testMs)

	if successRE.FindSubmatch(output) == nil {
		s.Fatal("boot_param_test unsuccessful")
	}

	rm1, err := utils.ParseBootParamReservedMem(bootParamBin)
	if err != nil {
		s.Fatal("Failed to validate ReservedMem: ", err)
	}
	s.Logf("ReservedMem versioned_seed: %s", hex.EncodeToString(rm1[utils.BootParamVersionedSeedCompat]))

	// A second read within the same boot must return identical ReservedMem blobs
	// (raw BootParam bytes differ because the DICE ECDSA signature uses a fresh nonce).
	rm2, err := utils.ParseBootParamReservedMem(readBootParam(s, tpm))
	if err != nil {
		s.Fatal("Failed to validate second ReservedMem read: ", err)
	}
	verifyReservedMemEqual(s, "within the same boot", rm1, rm2)

	// Across AP S3 (Shutdown(STATE) -> PLT_RST -> Startup(STATE)), all four
	// ReservedMem seeds must survive unchanged.
	b.SimulateApS3(ctx, tpm)
	rmS3, err := utils.ParseBootParamReservedMem(readBootParam(s, tpm))
	if err != nil {
		s.Fatal("Failed to validate post-S3 ReservedMem: ", err)
	}
	verifyReservedMemEqual(s, "across AP S3", rm1, rmS3)

	// Across a TPM Reset (AP reboot: PLT_RST pulse + Startup(CLEAR), GSC keeps
	// running), versioned_seed must persist unchanged while per-boot seeds rotate.
	b.GpioSet(ctx, ti50.GpioTi50PltRstL, false)
	b.GpioSet(ctx, ti50.GpioTi50PltRstL, true)
	b.WaitForTpmStartup(ctx, tpm)
	rmReset, err := utils.ParseBootParamReservedMem(readBootParam(s, tpm))
	if err != nil {
		s.Fatal("Failed to validate post-reset ReservedMem: ", err)
	}
	verifyReservedMemAfterTpmReset(s, rm1, rmReset)
}
