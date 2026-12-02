// Copyright 2021 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

// Package fixture implements fixtures for firmware tests.
package fixture

import (
	"context"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	common "go.chromium.org/tast-tests/cros/common/firmware"
	"go.chromium.org/tast-tests/cros/common/servo"
	"go.chromium.org/tast-tests/cros/remote/firmware"
	"go.chromium.org/tast-tests/cros/remote/firmware/reporters"
	pb "go.chromium.org/tast-tests/cros/services/cros/firmware"
	"go.chromium.org/tast/core/ctxutil"
	"go.chromium.org/tast/core/errors"
	"go.chromium.org/tast/core/ssh"
	"go.chromium.org/tast/core/testing"
)

// Fixture names for the tests to use.
const (
	FirmwareBase            = "firmwareBase"
	FirmwareBackupAP        = "firmwareBackupAP"
	BootModeBase            = "bootMode"
	NormalMode              = BootModeBase + "." + "Normal"
	DevMode                 = BootModeBase + "." + "Dev"
	DevModeGBB              = BootModeBase + "." + "DevGBB"
	DevModeWPEnabledZeroGBB = BootModeBase + "." + "DevWPEnabledZeroGBB"
	USBDevModeNoServices    = BootModeBase + "." + "USBDevNoServices"
	USBDevModeGBBNoServices = BootModeBase + "." + "USBDevGBBNoServices"
	USBDevModeGBB           = BootModeBase + "." + "USBDevGBB"
	DevRecModeNoServices    = BootModeBase + "." + "DevRecNoServices"
	RecModeNoServices       = BootModeBase + "." + "RecNoServices"
	RecModeCopyServices     = BootModeBase + "." + "RecModeCopyServices"
	USBDevModeWithReinstall = "bootModeUSBDevGBBAndReinstall"
)

func bootModeFixtureName(val string) string {
	v, _ := strings.CutPrefix(val, BootModeBase+".")
	return v
}

// BootModeFixtureWithAPBackup returns name of bootMode* fixture with AP firmware auto-backup support.
func BootModeFixtureWithAPBackup(val string) string {
	return val + "-apBackup"
}

type bootModeFixtureParam struct {
	Name         string
	SetUpTimeout time.Duration
	Val          bootModeParamVal
}

func prepareBootModeFixtures(params []bootModeFixtureParam) []testing.FixtureParam {
	var out = []testing.FixtureParam{}
	for _, p := range params {
		bootModeVal := p.Val
		bootModeVal.supportFWBackup = false
		bootMode := testing.FixtureParam{
			Name:         p.Name,
			Parent:       FirmwareBase,
			SetUpTimeout: p.SetUpTimeout,
			Val:          bootModeVal,
		}
		out = append(out, bootMode)

		bootModeWithAPBackupVal := p.Val
		bootModeWithAPBackupVal.supportFWBackup = true
		bootModeWithAPBackup := testing.FixtureParam{
			Name:         BootModeFixtureWithAPBackup(p.Name),
			Parent:       FirmwareBackupAP,
			SetUpTimeout: p.SetUpTimeout,
			Val:          bootModeWithAPBackupVal,
		}
		out = append(out, bootModeWithAPBackup)
	}
	return out
}

func init() {
	testing.AddFixture(&testing.Fixture{
		Name:            FirmwareBase,
		Desc:            "Basic common fixture",
		Contacts:        []string{"tast-fw-library-reviewers@google.com", "czapiga@google.com"},
		BugComponent:    "b:792402", // ChromeOS > Platform > Enablement > Firmware > FAFT
		Impl:            &impl{value: &BaseValue{}},
		Vars:            []string{"servo", "dutHostname", "powerunitHostname", "powerunitOutlet", "hydraHostname", "noSSH"},
		SetUpTimeout:    10 * time.Second,
		ResetTimeout:    10 * time.Second,
		PreTestTimeout:  10 * time.Minute,
		PostTestTimeout: 1 * time.Minute,
		TearDownTimeout: 10 * time.Second,
		Data:            []string{firmware.ConfigFile},
	})
	testing.AddFixture(&testing.Fixture{
		Name:            FirmwareBackupAP,
		Desc:            "Backup AP firmware and provide copy to tests",
		Contacts:        []string{"tast-fw-library-reviewers@google.com", "czapiga@google.com"},
		BugComponent:    "b:792402", // ChromeOS > Platform > Enablement > Firmware > FAFT
		Impl:            &firmwareBackupAPImpl{value: &FirmwareBackupAPValue{}},
		Vars:            []string{"servo", "dutHostname", "noSSH"},
		SetUpTimeout:    2 * time.Minute,
		PreTestTimeout:  30 * time.Minute, // Backup via servo can take a long time.
		PostTestTimeout: 30 * time.Minute, // Firmware restore in case of failure can take some time.
		TearDownTimeout: 30 * time.Minute,
		Data:            []string{firmware.ConfigFile},
		Parent:          FirmwareBase,
	})
	testing.AddFixture(&testing.Fixture{
		Name:            BootModeBase,
		Desc:            "Boot into selected boot-mode",
		Contacts:        []string{"tast-fw-library-reviewers@google.com", "jbettis@google.com", "czapiga@google.com"},
		BugComponent:    "b:792402", // ChromeOS > Platform > Enablement > Firmware > FAFT
		Impl:            &bootModeImpl{value: &Value{}},
		Vars:            []string{"servo", "dutHostname", "firmware.no_ec_sync", "firmware.skipFlashUSB", "noSSH"},
		ResetTimeout:    10 * time.Second,
		PreTestTimeout:  30 * time.Minute,
		PostTestTimeout: 10 * time.Minute,
		TearDownTimeout: 10 * time.Minute,
		Data:            []string{firmware.ConfigFile},
		Parent:          FirmwareBase,
		Params: prepareBootModeFixtures([]bootModeFixtureParam{
			{
				// Reboot into normal mode before test
				Name:         bootModeFixtureName(NormalMode),
				Val:          newBootModeFixture(common.BootModeNormal, false, true),
				SetUpTimeout: 10 * time.Second,
			},
			{
				// Reboot into dev mode before test
				Name:         bootModeFixtureName(DevMode),
				Val:          newBootModeFixture(common.BootModeDev, false, true),
				SetUpTimeout: 10 * time.Second,
			},
			{
				// Reboot into dev mode using GBB flags before test
				Name:         bootModeFixtureName(DevModeGBB),
				Val:          newBootModeFixture(common.BootModeDev, true, true),
				SetUpTimeout: 10 * time.Second,
			},
			{
				// Reboot while ensuring HW and SW write protect are enabled and that GBB is set to zero. Device must already be in developer mode
				Name:         bootModeFixtureName(DevModeWPEnabledZeroGBB),
				Val:          newBootModeWPEnabledZeroGBBFixture(),
				SetUpTimeout: 10 * time.Second,
			},
			{
				// Reboot into usb-dev mode before test, ServiceDeps are not supported
				Name:         bootModeFixtureName(USBDevModeNoServices),
				Val:          newBootModeFixture(common.BootModeUSBDev, false, false),
				SetUpTimeout: 60 * time.Minute, // USB key setup is slow
			},
			{
				// Reboot into usb-dev mode using GBB flags before test, ServiceDeps are not supported
				Name:         bootModeFixtureName(USBDevModeGBBNoServices),
				Val:          newBootModeFixture(common.BootModeUSBDev, true, false),
				SetUpTimeout: 60 * time.Minute, // USB key setup is slow
			},
			{
				// Reboot into dev recovery mode before test, ServiceDeps are not supported
				Name:         bootModeFixtureName(DevRecModeNoServices),
				Val:          newBootModeFixture(common.BootModeRecovery, true, false),
				SetUpTimeout: 60 * time.Minute, // USB key setup is slow
			},
			{
				// Reboot into recovery mode before test, ServiceDeps are not supported
				Name:         bootModeFixtureName(RecModeNoServices),
				Val:          newBootModeFixture(common.BootModeRecovery, false, false),
				SetUpTimeout: 60 * time.Minute, // USB key setup is slow
			},
			{
				// Reboot into recovery mode before test, ServiceDeps are not supported
				Name:         bootModeFixtureName(RecModeCopyServices),
				Val:          newBootModeFixture(common.BootModeRecovery, false, true),
				SetUpTimeout: 60 * time.Minute, // USB key setup is slow
			},
			{
				// Reboot into usb-dev mode using GBB flags before test
				Name:         bootModeFixtureName(USBDevModeGBB),
				Val:          newBootModeFixture(common.BootModeUSBDev, true, true),
				SetUpTimeout: 60 * time.Minute, // USB key setup is slow
			},
		}),
	})
	testing.AddFixture(&testing.Fixture{
		Name:            USBDevModeWithReinstall,
		Desc:            "Reboot into usb dev mode before test, and reinstall ChromeOS after last test",
		Contacts:        []string{"tast-fw-library-reviewers@google.com", "jbettis@google.com"},
		BugComponent:    "b:792402", // ChromeOS > Platform > Enablement > Firmware > FAFT
		Impl:            &reinstall{},
		Parent:          USBDevModeGBB,
		TearDownTimeout: 30 * time.Minute,
	})
}

// BaseValue contains fields used by firmwareBase fixture.
type BaseValue struct {
	Helper *firmware.Helper
}

// FirmwareBackupAPValue contains fields used by the firmwareBackup fixture.
type FirmwareBackupAPValue struct {
	Helper        *firmware.Helper
	BackupManager *FirmwareBackupManager
}

// Value contains fields that are useful for tests.
// BackupManager field is optional and will be populated only for fixtures with firmwareBackup fixture as their parent.
type Value struct {
	BootMode      common.BootMode
	GBBFlags      *pb.GBBFlagsState
	Helper        *firmware.Helper
	ForcesDevMode bool
	ForceZeroGBB  bool
	ForceWPEnable bool
	BackupManager *FirmwareBackupManager // Optional field for boot mode fixtures with firmware backup support
}

// impl contains fields that are useful for Fixture methods.
type impl struct {
	value       *BaseValue
	disallowSSH bool
}

type firmwareBackupAPImpl struct {
	value       *FirmwareBackupAPValue
	disallowSSH bool
}

// bootModeImpl contains fields used by bootMode fixtures.
type bootModeImpl struct {
	value           *Value
	disallowSSH     bool
	origBootMode    *common.BootMode
	origGBBFlags    *pb.GBBFlagsState
	copyTastFiles   bool
	supportFWBackup bool
}

type bootModeParamVal struct {
	mode            common.BootMode
	forceDev        bool
	copyTastFiles   bool
	zeroGBB         bool
	forceWPEnable   bool
	supportFWBackup bool
}

func newBootModeFixture(mode common.BootMode, forceDev, copyTastFiles bool) bootModeParamVal {
	return bootModeParamVal{
		mode:            mode,
		forceDev:        forceDev,
		copyTastFiles:   copyTastFiles,
		zeroGBB:         false,
		forceWPEnable:   false,
		supportFWBackup: false,
	}
}

func newBootModeWPEnabledZeroGBBFixture() bootModeParamVal {
	return bootModeParamVal{
		mode:            common.BootModeDev,
		forceDev:        false,
		copyTastFiles:   true,
		zeroGBB:         true,
		forceWPEnable:   true,
		supportFWBackup: false,
	}
}

func varToBool(s *testing.FixtState, varName string) (bool, error) {
	value := false
	valueStr, ok := s.Var(varName)
	if ok {
		var err error
		value, err = strconv.ParseBool(valueStr)
		if err != nil {
			return false, errors.Errorf("invalid value for var %v: got %q, want true/false", varName, valueStr)
		}
	}
	return value, nil
}

// SetUp is called by the framework to set up the environment with possibly heavy-weight
// operations.
func (i *impl) SetUp(ctx context.Context, s *testing.FixtState) interface{} {
	var err error
	i.disallowSSH, err = varToBool(s, "noSSH")
	if err != nil {
		s.Fatal("noSSH: ", err)
	}
	if s.DUT() == nil {
		i.disallowSSH = true
	}

	s.Log("Creating a new firmware Helper instance for fixture: ", i.String())
	i.initHelper(ctx, s)

	i.value.Helper.CheckECCrash = true
	i.value.Helper.CheckWatchdogInfo = true

	return i.value
}

// SetUp performs firmware backup before tests start.
func (i *firmwareBackupAPImpl) SetUp(ctx context.Context, s *testing.FixtState) interface{} {
	var err error
	i.disallowSSH, err = varToBool(s, "noSSH")
	if err != nil {
		s.Fatal("noSSH: ", err)
	}
	if s.DUT() == nil {
		i.disallowSSH = true
	}

	// Get Helper from parent fixture
	i.value.Helper = s.ParentValue().(*BaseValue).Helper

	tempDir, err := os.MkdirTemp("", "fwBackup*")
	if err != nil {
		s.Fatal("Failed to create temporary directory for firmware backups: ", err)
	}

	i.value.BackupManager = NewFirmwareBackupManager(tempDir)

	dut := i.value.Helper.DUT
	if i.disallowSSH {
		dut = nil
	} else {
		i.value.Helper.CloseRPCConnection(ctx)
		connectTimeout, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		if err := i.value.Helper.WaitConnect(connectTimeout); err != nil {
			s.Error("Test did not run")
			s.Fatal("Failed to connect to DUT: ", err)
		}
	}

	if err := i.value.Helper.RequireServo(ctx); err != nil {
		s.Error("Test did not run")
		s.Fatal("Failed to connect to servod: ", err)
	}

	s.Log("Backing up AP firmware")
	if err := i.value.BackupManager.backupFirmware(ctx, dut, i.value.Helper.ServoProxy, FirmwareAP); err != nil {
		os.RemoveAll(tempDir)
		s.Fatal("Failed to backup AP firmware: ", err)
	}

	return i.value
}

// SetUp is called by the framework to set up the environment with possibly heavy-weight
// operations.
func (i *bootModeImpl) SetUp(ctx context.Context, s *testing.FixtState) interface{} {
	var err error
	i.disallowSSH, err = varToBool(s, "noSSH")
	if err != nil {
		s.Fatal("noSSH: ", err)
	}
	if s.DUT() == nil {
		i.disallowSSH = true
	}

	v := s.Param().(bootModeParamVal)
	i.value.BootMode = v.mode
	i.value.ForcesDevMode = v.forceDev
	i.value.ForceWPEnable = v.forceWPEnable
	i.value.ForceZeroGBB = v.zeroGBB
	i.copyTastFiles = v.copyTastFiles
	i.supportFWBackup = v.supportFWBackup

	if i.supportFWBackup {
		p := s.ParentValue().(*FirmwareBackupAPValue)
		i.value.Helper = p.Helper
		i.value.BackupManager = p.BackupManager
	} else {
		i.value.Helper = s.ParentValue().(*BaseValue).Helper
	}

	if i.copyTastFiles {
		i.value.Helper.AllowServices()
	} else {
		i.value.Helper.DisallowServices()
	}

	if i.disallowSSH {
		s.Log("Skipping GBB and reboot because noSSH var was set")
		return i.value
	}

	if i.value.ForceZeroGBB {
		i.value.GBBFlags = &pb.GBBFlagsState{Clear: common.AllGBBFlags()}
		return i.value
	}

	flags := pb.GBBFlagsState{Clear: common.NonpreciousGBBFlags(), Set: common.FAFTGBBFlags()}
	if i.value.ForcesDevMode {
		common.GBBAddFlag(&flags, pb.GBBFlag_FORCE_DEV_SWITCH_ON, pb.GBBFlag_DEV_SCREEN_SHORT_DELAY)
		if i.value.BootMode == common.BootModeUSBDev {
			common.GBBAddFlag(&flags, pb.GBBFlag_FORCE_DEV_BOOT_USB)
		}
	}
	noECSync, err := varToBool(s, "firmware.no_ec_sync")
	if err != nil {
		s.Fatal("ECSync: ", err)
	}
	if noECSync {
		common.GBBAddFlag(&flags, pb.GBBFlag_DISABLE_EC_SOFTWARE_SYNC)
		s.Log("User selected to disable EC software sync")
	}
	i.value.GBBFlags = &flags
	// If rebooting to recovery mode, verify the usb key.
	if i.value.BootMode == common.BootModeRecovery || i.value.BootMode == common.BootModeUSBDev {
		if err := i.value.Helper.RequireServo(ctx); err != nil {
			s.Error("Test did not run")
			s.Fatal("Failed to connect to servod: ", err)
		}
		i.value.Helper.CloseRPCConnection(ctx)
		connectTimeout, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		if err := i.value.Helper.WaitConnect(connectTimeout); err != nil {
			s.Error("Test did not run")
			s.Fatal("Failed to connect to DUT: ", err)
		}
		skipFlashUSB := false
		skipFlashUSB, err = varToBool(s, "firmware.skipFlashUSB")
		if err != nil {
			s.Fatal("SkipFlashUSB: ", err)
		}
		cs := s.CloudStorage()
		if skipFlashUSB {
			cs = nil
		}
		if err := i.value.Helper.SetupUSBKey(ctx, cs); err != nil {
			s.Fatal("Failed to setup USB key: ", err)
		}
	}
	return i.value
}

// Reset is called by the framework after each test (except for the last one) to do a
// light-weight reset of the environment to the original state.
func (i *impl) Reset(ctx context.Context) error {
	// Close the servo connection. This does not restore the pd role; see ensureServoCharging.
	i.value.Helper.CloseServo(ctx)
	// Close the RPC client in case the DUT rebooted at some point, and it doesn't recover well.
	i.value.Helper.CloseRPCConnection(ctx)
	// Reset after every test to retry for next test.
	i.value.Helper.CheckECCrash = true
	i.value.Helper.CheckWatchdogInfo = true
	return nil
}

// Reset is called by the framework after each test (except for the last one) to do a
// light-weight reset of the environment to the original state.
func (i *firmwareBackupAPImpl) Reset(ctx context.Context) error {
	// Close the servo connection. This does not restore the pd role; see ensureServoCharging.
	i.value.Helper.CloseServo(ctx)
	// Close the RPC client in case the DUT rebooted at some point, and it doesn't recover well.
	i.value.Helper.CloseRPCConnection(ctx)
	return nil
}

// Reset is called by the framework after each test (except for the last one) to do a
// light-weight reset of the environment to the original state.
func (i *bootModeImpl) Reset(ctx context.Context) error {
	// Close the servo connection. This does not restore the pd role; see ensureServoCharging.
	i.value.Helper.CloseServo(ctx)
	// Close the RPC client in case the DUT rebooted at some point, and it doesn't recover well.
	i.value.Helper.CloseRPCConnection(ctx)
	return nil
}

// PreTest is called by the framework before each test to do a light-weight set up for the test.
func (i *impl) PreTest(ctx context.Context, s *testing.FixtTestState) {
	if err := i.value.Helper.RequireServo(ctx); err != nil {
		s.Error("Test did not run")
		s.Fatal("Failed to connect to servo: ", err)
	}
	// Write an echo to servod, just to make the test name appear in the logs.
	if _, err := i.value.Helper.Servo.Echo(ctx, fmt.Sprintf("Test start: %s", s.TestName())); err != nil {
		s.Error("Test did not run")
		s.Fatal("Servo echo failed: ", err)
	}
	// Initiate test states
	if err := i.value.Helper.Servo.SetOnOff(ctx, servo.ECUARTCapture, servo.Off); err != nil {
		s.Fatal("Failed reset EC UART capturing state to off state: ", err)
	}
	// Check whether servo_micro connection exists, if it does not, attempt
	// to open CCD with all capabilities set to factory settings. If CCD is
	// locked, transitioning the dut from one mode to another might fail,
	// returning one error that says "EC: No data was sent from the pty".
	hasServoMicro, err := i.value.Helper.Servo.HasServoMicro(ctx)
	if err != nil {
		s.Fatal("Failed to check for servo_micro connection: ", err)
	}
	if !hasServoMicro {
		s.Log("Ensuring CCD open, testlab enabled")
		if err := i.value.Helper.OpenCCD(ctx, true /* ensureTestlab */, false /* resetCCD */); err != nil {
			s.Error("Test did not run")
			s.Fatal("Failed to set CCD open: ", err)
		}
	}
	hasC2D2, err := i.value.Helper.Servo.HasC2D2(ctx)
	if err != nil {
		s.Fatal("Failed to check for C2D2 connection: ", err)
	}
	if hasC2D2 {
		if err := i.value.Helper.Servo.SetCCDCapability(ctx, map[servo.CCDCap]servo.CCDCapState{
			servo.OverrideWP:     servo.CapAlways,
			servo.GscFullConsole: servo.CapAlways,
			servo.RebootECAP:     servo.CapAlways,
		}); err != nil {
			s.Log("Failed to set CCD capability: ", err)
		}
	}

	// Make sure the lid is open
	if ok, err := i.value.Helper.Servo.HasControl(ctx, string(servo.LidOpen)); err != nil {
		s.Fatalf("Failed to check control %s: %v", servo.LidOpen, err)
	} else if ok {
		if err := i.value.Helper.Servo.SetString(ctx, servo.LidOpen, string(servo.LidOpenYes)); err != nil {
			s.Fatal("Failed to open lid: ", err)
		}
	}

	// Check whether the DUT has a CrOS EC that can talk through servo UART.
	// If CrOS EC exists, check for ec responsiveness. Fail the test as
	// "test did not run" if ec is not responsive because a non-responsive EC
	// would cause failure in communicating information from/to the EC, and
	// there are a good number of such commands used in FAFT tests.
	supportCrosEC, err := i.value.Helper.Servo.GetString(ctx, servo.SupportCrosECComm)
	if err != nil {
		s.Logf("Failed to get value for %s: %v", servo.SupportCrosECComm, err)
	}
	if supportCrosEC == "yes" {
		// If CrOS ec exists, verify that ec is responsive.
		s.Log("Sending an ec command to check if ec is responsive")
		if err := testing.Poll(ctx, func(ctx context.Context) error {
			if _, err := i.value.Helper.Servo.RunECCommandGetOutput(ctx, "version", []string{`[^\x00]+`}); err != nil {
				return errors.Wrap(err, "ec not responsive")
			}
			return nil
		}, &testing.PollOptions{Interval: 2 * time.Second, Timeout: 2 * time.Minute}); err != nil {
			s.Error("Test did not run")
			s.Fatal("Sending ec command failed: ", err)
		}
		s.Log("EC is active")
	}

	// Only get/check EC crash logs if ssh is allow, has cros EC, and is explicitly enabled..
	if !i.disallowSSH && supportCrosEC == "yes" && i.value.Helper.CheckECCrash {
		connectTimeout, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		if err := i.value.Helper.WaitConnect(connectTimeout); err != nil {
			s.Log("Failed to connect to dut before test to clear ec crashes: ", err)
			i.value.Helper.CheckECCrash = false
		} else {
			s.Logf("Updating EC crash cache before test %s", s.TestName())
			if err := i.value.Helper.UpdateECCrashCache(ctx); err != nil {
				s.Log("Failed to update EC crash cache: ", err)
				// Couldn't update EC cache, don't check for crash files in post test.
				i.value.Helper.CheckECCrash = false
			}

		}
	}

	// Check watchdog info if allowed.
	if !i.disallowSSH && supportCrosEC == "yes" && i.value.Helper.CheckWatchdogInfo {
		connectTimeout, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		if err := i.value.Helper.WaitConnect(connectTimeout); err != nil {
			s.Log("Failed to connect to dut before test to reset watchdog info: ", err)
			i.value.Helper.CheckWatchdogInfo = false
		} else {
			s.Logf("Resetting watchdog info before test %s", s.TestName())
			if err := i.value.Helper.ResetWatchdogInfo(ctx); err != nil {
				s.Log("Failed to reset watchdog info: ", err)
				i.value.Helper.CheckWatchdogInfo = false
			}
		}
	}

	// Check if the DUT supports the EC_CMD_AP_FW_STATE host command and store the result in h.HasAPFwState.
	// If supported, detects the firmware screen from the ec console.
	// Otherwise, use the delay strategy to ensure the DUT is on the correct firmware screen.
	if err := i.value.Helper.SupportAPFwState(ctx, s.Features("")); err != nil {
		// Unable to verify the firmware version. Set h.HasAPFwState to false and continue the test.
		s.Error("Failed to check if DUT support APFwState: ", err)
	}
}

// PreTest is called by the framework before each test to do a light-weight set up for the test.
func (i *firmwareBackupAPImpl) PreTest(ctx context.Context, s *testing.FixtTestState) {
	// Nothing to do here.
}

// PreTest is called by the framework before each test to do a light-weight set up for the test.
func (i *bootModeImpl) PreTest(ctx context.Context, s *testing.FixtTestState) {
	if i.disallowSSH {
		return
	}

	// The GBB flags might prevent booting into the correct mode, so check the boot mode,
	// then save the GBB flags, then set the GBB flags, and finally reboot into the right mode.
	mode, err := i.value.Helper.Reporter.CurrentBootMode(ctx)
	if err != nil {
		s.Fatal("Failed to get current boot mode: ", err)
	}

	// TODO(b/417498481): There are many tests failing to transition from dev to normal mode. Log the tpm versions.
	tpmVers, err := i.value.Helper.Reporter.Crossystem(ctx, reporters.CrossystemParamTpmFwVer, reporters.CrossystemParamTpmKernelVer)
	if err != nil {
		s.Fatal("Failed to get tpm vers: ", err)
	}
	s.Logf("%s=%s, %s=%s", reporters.CrossystemParamTpmFwVer, tpmVers[reporters.CrossystemParamTpmFwVer], reporters.CrossystemParamTpmKernelVer, tpmVers[reporters.CrossystemParamTpmKernelVer])

	if err := i.value.Helper.RequireConfig(ctx); err != nil {
		s.Fatal("Failed to read config: ", err)
	}
	if mode != common.BootModeRecovery && mode != common.BootModeUSBDev && i.value.Helper.Config.HasECCapability(firmware.ECBattery) {
		// Ensure that the charger is attached before boot mode transition. If it's not,
		// some machines, for example lazor and limozeen, might enter the hibernation state
		// due to being idle at G3.
		if err := firmware.PollToSetChargerStatus(ctx, i.value.Helper, true); err != nil {
			s.Log("Failed to attach charger: ", err)
		}
		if !i.value.Helper.DUT.Connected(ctx) {
			s.Log("DUT not reachable after setting charger status; reconnecting")
			i.value.Helper.CloseRPCConnection(ctx)
			connectTimeout, cancel := context.WithTimeout(ctx, i.value.Helper.Config.DelayRebootToPing)
			defer cancel()
			if err := i.value.Helper.WaitConnect(connectTimeout, firmware.ResetEthernetDongle); err != nil {
				s.Log("Failed to reconnect to dut after changing charger status: ", err)
			}
		}
	}

	// If this is the first PreTest invocation, save the starting boot mode.
	// This isn't in SetUp to avoid reading CurrentBootMode twice.
	if i.origBootMode == nil {
		s.Logf("Saving boot mode %q for restoration upon completion of all tests under this fixture", mode)
		i.origBootMode = &mode
	}

	curr, err := common.GetGBBFlags(ctx, i.value.Helper.DUT)
	if err != nil {
		s.Fatal("Failed to read GBB flags: ", err)
	}

	// If this is the first PreTest invocation, save the starting GBB flags.
	// This isn't in SetUp to avoid reading GetGBBFlags twice. (It's very slow)
	if i.origGBBFlags == nil {
		i.origGBBFlags = common.CopyGBBFlags(curr)
		i.value.GBBFlags = common.GBBFlagsStateClearSet(curr, i.value.GBBFlags)
		// For backwards compatibility with Tauto FAFT tests, firmware.no_ec_sync=true will leave DISABLE_EC_SOFTWARE_SYNC set after the test is over. See b/194807451
		// TODO(jbettis): Consider revisiting this flag with something better.
		if common.GBBFlagsContains(i.value.GBBFlags, pb.GBBFlag_DISABLE_EC_SOFTWARE_SYNC) {
			common.GBBAddFlag(i.origGBBFlags, pb.GBBFlag_DISABLE_EC_SOFTWARE_SYNC)
		}
		testing.ContextLogf(ctx, "Saving GBB flags %+v for restoration upon completion of all tests under this fixture", i.origGBBFlags.Set)
	}

	rebootRequired := false
	var opts []firmware.ModeSwitchOption
	if common.GBBFlagsStatesEqual(i.value.GBBFlags, curr) {
		s.Log("GBBFlags are already proper")
	} else {
		s.Log("Pretest setting GBB flags to ", i.value.GBBFlags.Set)
		if err := common.SetGBBFlags(ctx, i.value.Helper.DUT, i.value.GBBFlags.Set); err != nil {
			s.Log("Disabling write protect to allow GBB flags to be set")
			if err := ensureWPDisabled(ctx, i.value.Helper); err != nil {
				s.Fatal("Failed to ensure WP disabled: ", err)
			}

			if err := common.SetGBBFlags(ctx, i.value.Helper.DUT, i.value.GBBFlags.Set); err != nil {
				s.Fatal("SetGBBFlags failed: ", err)
			}
		}
		if common.GBBFlagsChanged(curr, i.value.GBBFlags, common.RebootRequiredGBBFlags()) {
			opts = append(opts, firmware.RebootForGBBFlagsChanged)
			rebootRequired = true
		}
	}

	if mode != i.value.BootMode {
		testing.ContextLogf(ctx, "Current boot mode is %q, rebooting to %q to satisfy fixture", mode, i.value.BootMode)
		rebootRequired = true
	}

	if rebootRequired {
		opts = append(opts, firmware.AssumeGBBFlagsCorrect)
		if i.value.ForcesDevMode {
			opts = append(opts, firmware.AllowGBBForce)
		}
		// Only copy the tast files if it is allowed, and also if we are in the boot mode we started in.
		if i.copyTastFiles && mode == *i.origBootMode {
			opts = append(opts, firmware.CopyTastFiles)
		}

		if i.value.BootMode == common.BootModeRecovery {
			if err := ensureWPDisabled(ctx, i.value.Helper); err != nil {
				s.Fatal("Failed to ensure WP disabled: ", err)
			}
		}

		if err := rebootToMode(ctx, i.value.Helper, i.value.BootMode, opts...); err != nil {
			if _, ok := err.(*firmware.GBBChangedRebootTimeoutError); ok {
				s.Error("Test did not run")
				s.Fatal("Failed to reconnect to DUT for GBB/boot mode change: ", err)
			}
			s.Fatalf("Failed to reboot to mode %q: %s", i.value.BootMode, err)
		}
	}

	if i.value.ForceWPEnable {
		s.Log("Enabling software and hardware write protect")
		if err := i.value.Helper.DUT.Conn().CommandContext(ctx, "futility", "flash", "--wp-enable").Run(); err != nil {
			s.Fatal("Failed to enable software write protect: ", err)
		}
		if err := i.value.Helper.Servo.SetFWWPState(ctx, servo.FWWPStateForceOn); err != nil {
			s.Fatal("Failed to enable write protect: ", err)
		}
	}
}

// PostTest is called by the framework after each test to tear down changes PreTest made.
func (i *impl) PostTest(ctx context.Context, s *testing.FixtTestState) {
	if err := i.value.Helper.RequireServo(ctx); err != nil {
		s.Fatal("Failed to connect to servod: ", err)
	}

	supportCrosEC, err := i.value.Helper.Servo.GetString(ctx, servo.SupportCrosECComm)
	if err != nil {
		s.Logf("Failed to get value for %s: %v", servo.SupportCrosECComm, err)
	}

	// Check EC crash logs if ssh is allowed and has cros EC and pretest successfully cached previous crash files.
	if !i.disallowSSH && supportCrosEC == "yes" && i.value.Helper.CheckECCrash {
		checkAndLogECCrashes(ctx, s, i)
	}

	// Check watchdog info if allowed.
	if !i.disallowSSH && supportCrosEC == "yes" && i.value.Helper.CheckWatchdogInfo {
		checkAndLogWatchdogInfo(ctx, s, i)
	}
}

func checkAndLogECCrashes(ctx context.Context, s *testing.FixtTestState, i *impl) {
	connectTimeout, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := i.value.Helper.WaitConnect(connectTimeout); err != nil {
		s.Log("Failed to reconnect to dut to check ec crashes after test: ", err)
		// If no ssh connection available to DUT, skip check.
		return
	}

	crashLogs, err := i.value.Helper.GetNewECCrashes(ctx)
	if err != nil {
		s.Error("Failed to get latest ec crash logs: ", err)
		return
	}
	if len(crashLogs) == 0 {
		s.Logf("No unexpected EC crashes during %s", s.TestName())
		return
	}

	for crashName, listOfCrashFiles := range crashLogs {
		i.value.Helper.SaveECCrash(ctx, crashName, listOfCrashFiles, s)
	}
}

func checkAndLogWatchdogInfo(ctx context.Context, s *testing.FixtTestState, i *impl) {
	connectTimeout, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := i.value.Helper.WaitConnect(connectTimeout); err != nil {
		s.Log("Failed to reconnect to dut to check watchdog info after test: ", err)
		// If no ssh connection available to DUT, skip check.
		return
	}

	i.value.Helper.LogWatchdogInfo(ctx, s)
}

// PostTest is called by the framework after each test to tear down changes PreTest made.
// If a child fixture could not bring the DUT back, it restores the AP RW firmware backup
// over servo so a test that corrupted the firmware does not leave the DUT unbootable.
func (i *firmwareBackupAPImpl) PostTest(ctx context.Context, s *testing.FixtTestState) {
	h, b := i.value.Helper, i.value.BackupManager
	if i.disallowSSH || h == nil || h.DUT == nil || b == nil || !b.IsBackupAvailable(FirmwareAP) {
		return
	}
	restore := func(ctx context.Context) error {
		// Reserve budget for the trailing boot() attempt if servo flashing stalls.
		restoreCtx, cancel := ctxutil.Shorten(ctx, 4*time.Minute)
		defer cancel()
		return b.RestoreAPRWViaServo(restoreCtx, h)
	}
	// Bound each boot attempt so a bricked DUT leaves enough of PostTestTimeout to flash.
	boot := func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		return h.EnsureDUTBooted(ctx)
	}
	if err := restoreAPIfOffline(ctx, h.DUT.Connected, restore, boot); err != nil {
		s.Error("DUT is offline after restoring AP RW firmware backup: ", err)
	}
}

// restoreAPIfOffline restores the AP RW firmware if the DUT is not connected and cannot be
// booted, then boots it. A boot attempt comes first since the SSH connection may just be stale.
func restoreAPIfOffline(ctx context.Context, connected func(context.Context) bool, restore, boot func(context.Context) error) error {
	if connected(ctx) {
		return nil
	}
	err := boot(ctx)
	if err == nil {
		return nil
	}
	testing.ContextLog(ctx, "DUT is offline after test, restoring AP RW firmware backup: ", err)
	if err := restore(ctx); err != nil {
		return errors.Wrap(err, "failed to restore AP RW firmware")
	}
	return boot(ctx)
}

// PostTest is called by the framework after each test to tear down changes PreTest made.
func (i *bootModeImpl) PostTest(ctx context.Context, s *testing.FixtTestState) {
	// Clear any simulated EC key left latched by the test so it cannot affect
	// subsequent tests sharing this fixture.
	defer func() {
		if err := i.value.Helper.ClearECSimulatedKeys(ctx); err != nil {
			testing.ContextLog(ctx, "Failed to clear simulated EC keys after test: ", err)
		}
	}()
	if err := i.value.Helper.EnsureDUTBooted(ctx); err != nil {
		s.Fatal("DUT is offline after test end: ", err)
	}
	if !i.disallowSSH {
		// Restarting UI logs out any potential chrome sessions logged in during a test.
		if err := i.value.Helper.RestartUI(ctx); err != nil {
			s.Fatal("Failed to restart ui after test end: ", err)
		}
	}
}

// ensureServoCharging puts a servo that a test left in sink mode back to charging the DUT.
// mode is the boot mode the DUT is in: when booted from USB, changing the pd role reboots it.
// DUTs without a battery are skipped, matching PreTest. Failures are only logged:
// EnsureDUTBooted still restores power if the DUT is unreachable.
func ensureServoCharging(ctx context.Context, v *Value, mode common.BootMode) {
	if mode == common.BootModeRecovery || mode == common.BootModeUSBDev {
		return
	}
	if v.Helper.Config != nil && !v.Helper.Config.HasECCapability(firmware.ECBattery) {
		return
	}
	if err := v.Helper.RestoreServoPower(ctx); err != nil {
		testing.ContextLog(ctx, "Failed to restore servo charging: ", err)
	}
}

// TearDown is called by the framework to tear down the environment SetUp set up.
func (i *impl) TearDown(ctx context.Context, s *testing.FixtState) {
	i.closeHelper(ctx, s)
}

// TearDown is called by the framework to tear down the environment SetUp set up.
func (i *firmwareBackupAPImpl) TearDown(ctx context.Context, s *testing.FixtState) {
	i.value.BackupManager.cleanup()
	os.RemoveAll(i.value.BackupManager.remoteBackupDir)
}

// TearDown is called by the framework to tear down the environment SetUp set up.
func (i *bootModeImpl) TearDown(ctx context.Context, s *testing.FixtState) {
	defer func(ctx context.Context) {
		i.origBootMode = nil
		i.origGBBFlags = nil
	}(ctx)
	// Tests, recovery/USB-dev fixtures (RebootToMode's DFP fallback) and WaitConnect can leave
	// servo in snk. Restore charging last, even if TearDown fails, based on the boot mode the
	// DUT is actually in. If that is unknown, restore anyway: the DUT is likely unreachable.
	// Reserve time for it, since EnsureDUTBooted can use up ctx on an offline DUT.
	cleanupCtx := ctx
	ctx, cancel := ctxutil.Shorten(ctx, time.Minute)
	defer cancel()
	defer func(ctx context.Context) {
		mode := i.value.BootMode
		if !i.disallowSSH {
			if i.value.Helper.DUT != nil && i.value.Helper.DUT.Connected(ctx) {
				modeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
				defer cancel()
				var err error
				if mode, err = i.value.Helper.Reporter.CurrentBootMode(modeCtx); err != nil {
					testing.ContextLog(ctx, "Failed to get boot mode to restore servo charging: ", err)
					mode = common.BootModeUnspecified
				}
			} else {
				mode = common.BootModeUnspecified
			}
		}
		// Clear any simulated EC key left latched by the test or teardown so it
		// cannot persist across AP reboots into subsequent suites. Reconnect
		// servod first in case CloseServo ran before an earlier TearDown error.
		if err := i.value.Helper.RequireServo(ctx); err != nil {
			testing.ContextLog(ctx, "Failed to reconnect to servod to clear simulated EC keys: ", err)
		} else if err := i.value.Helper.ClearECSimulatedKeys(ctx); err != nil {
			testing.ContextLog(ctx, "Failed to clear simulated EC keys during teardown: ", err)
		}
		ensureServoCharging(ctx, i.value, mode)
	}(cleanupCtx)

	// Close the servo connection, unless we are booted from USB, to reset watchdogs, etc.
	if i.value.BootMode != common.BootModeRecovery && i.value.BootMode != common.BootModeUSBDev {
		i.value.Helper.CloseServo(ctx)
	}
	// Close the RPC client in case the DUT rebooted at some point, and it doesn't recover well.
	i.value.Helper.CloseRPCConnection(ctx)

	if err := i.value.Helper.EnsureDUTBooted(ctx); err != nil {
		s.Fatal("DUT is offline after test end: ", err)
	}

	if i.disallowSSH {
		return
	}

	if err := i.value.Helper.RequireServo(ctx); err != nil {
		s.Fatal("Failed to connect to servod: ", err)
	}

	// Disable software and hardware write protect here so we can update GBB flags if needed
	if err := ensureWPDisabled(ctx, i.value.Helper); err != nil {
		s.Fatal("Failed to ensure WP disabled: ", err)
	}

	rebootRequired := false
	toMode := common.BootModeUnspecified
	setGBBFlagsAfterReboot := false
	if i.origBootMode != nil {
		mode, err := i.value.Helper.Reporter.CurrentBootMode(ctx)
		if err != nil {
			s.Fatal("Failed to get boot mode: ", err)
		}
		if mode != *i.origBootMode {
			s.Logf("Restoring boot mode from %q to %q", mode, *i.origBootMode)
			rebootRequired = true
			toMode = *i.origBootMode
		}
	}

	if i.origGBBFlags != nil {
		curr, err := common.GetGBBFlags(ctx, i.value.Helper.DUT)
		if err != nil {
			s.Fatal("Getting current GBB Flags failed: ", err)
		}

		if !common.GBBFlagsStatesEqual(i.origGBBFlags, curr) {
			tempGBBFlags := common.CopyGBBFlags(i.origGBBFlags)

			// If we need to reboot the boot mode, we must have common.FAFTGBBFlags() set, but then we might have to restore the GBB flags again.
			if rebootRequired {
				common.GBBAddFlag(tempGBBFlags, common.FAFTGBBFlags()...)
				setGBBFlagsAfterReboot = !common.GBBFlagsStatesEqual(tempGBBFlags, i.origGBBFlags)
			}

			s.Log("Setting GBB flags to ", tempGBBFlags.Set)
			if _, err := common.ClearAndSetGBBFlags(ctx, i.value.Helper.DUT, tempGBBFlags); err != nil {
				s.Fatal("Restore GBB flags failed: ", err)
			}
			if common.GBBFlagsChanged(curr, tempGBBFlags, common.RebootRequiredGBBFlags()) {
				s.Log("Resetting DUT due to GBB flag change in fixture")
				rebootRequired = true
			}
		}
	}

	if rebootRequired {
		opts := []firmware.ModeSwitchOption{firmware.AssumeGBBFlagsCorrect}
		if i.origGBBFlags != nil {
			if common.GBBFlagsContains(i.origGBBFlags, pb.GBBFlag_FORCE_DEV_SWITCH_ON) {
				opts = append(opts, firmware.AllowGBBForce)
			}
		}
		if err := rebootToMode(ctx, i.value.Helper, toMode, opts...); err != nil {
			s.Errorf("Failed to reboot to mode %q: %s", toMode, err)
		}
		// Make sure the DUT is booted, just in case the rebootToMode failed.
		if err := i.value.Helper.EnsureDUTBooted(ctx); err != nil {
			s.Fatal("DUT is offline after test end: ", err)
		}
		if setGBBFlagsAfterReboot {
			s.Log("Setting GBB flags to ", i.origGBBFlags.Set)
			if _, err := common.ClearAndSetGBBFlags(ctx, i.value.Helper.DUT, i.origGBBFlags); err != nil {
				s.Fatal("Restore GBB flags failed: ", err)
			}
		}
	}
}

// String identifies this fixture.
func (i *impl) String() string {
	return "firmware-base"
}

// String identifies this fixture.
func (i *bootModeImpl) String() string {
	name := string(i.value.BootMode)
	if i.value.ForcesDevMode {
		name += "-gbb"
	}
	return name
}

// initHelper ensures that the impl has a working Helper instance.
func (i *impl) initHelper(ctx context.Context, s *testing.FixtState) {
	if i.value.Helper == nil {
		servoSpec, _ := s.Var("servo")

		if i.disallowSSH {
			i.value.Helper = firmware.NewHelperWithoutDUT(s.DataPath(firmware.ConfigFile), servoSpec, s.KeyFile(), s.KeyDir())
			i.value.Helper.DisallowServices()
			id := s.Features("").GetHardware().GetDeprecatedDeviceConfig().GetId()
			if id != nil {
				i.value.Helper.OverridePlatform(ctx, id.GetPlatform(), id.GetModel())
			} else {
				testing.ContextLog(ctx, "Platform/Host unknown, set -hwdeps='deprecated_device_config<id<platform:\"board\" model:\"model\">'")
			}
		} else {
			dutHostname, _ := s.Var("dutHostname")
			if dutHostname == "" {
				host, _, err := net.SplitHostPort(s.DUT().HostName())
				if err != nil {
					testing.ContextLogf(ctx, "Failed to extract DUT hostname from %q, use --var=dutHostname to set", s.DUT().HostName())
				}
				dutHostname = host
			}
			powerunitHostname, _ := s.Var("powerunitHostname")
			powerunitOutlet, _ := s.Var("powerunitOutlet")
			hydraHostname, _ := s.Var("hydraHostname")
			i.value.Helper = firmware.NewHelper(s.DUT(), s.RPCHint(), s.DataPath(firmware.ConfigFile), servoSpec, dutHostname, powerunitHostname, powerunitOutlet, hydraHostname)
		}
	}
}

// closeHelper closes and nils any existing Helper instance.
func (i *impl) closeHelper(ctx context.Context, s *testing.FixtState) {
	if i.value.Helper == nil {
		return
	}
	if err := i.value.Helper.Close(ctx); err != nil {
		s.Fatal("Failed to close helper: ", err)
	}
	i.value.Helper = nil
}

// rebootToMode reboots to the specified mode using the ModeSwitcher, it assumes the helper is present.
func rebootToMode(ctx context.Context, h *firmware.Helper, mode common.BootMode, opts ...firmware.ModeSwitchOption) error {
	ms, err := firmware.NewModeSwitcher(ctx, h)
	if err != nil {
		return errors.Wrap(err, "failed to create mode switcher")
	}
	checkPowerState := func() string {
		powerState := "unknown"
		testing.ContextLog(ctx, "Checking for the DUT's power state")
		if hasEC, err := h.Servo.HasControl(ctx, string(servo.ECSystemPowerState)); err != nil {
			testing.ContextLog(ctx, "Failed to check for chrome ec: ", err)
			return powerState
		} else if hasEC {
			out, err := h.Servo.GetECSystemPowerState(ctx)
			if err != nil {
				testing.ContextLog(ctx, "Failed to check for power state: ", err)
				return powerState
			}
			powerState = out
		}
		return powerState
	}
	if mode == common.BootModeUnspecified {
		if err := ms.ModeAwareReboot(ctx, firmware.WarmReset, opts...); err != nil {
			powerState := checkPowerState()
			return errors.Wrapf(err, "failed to warm reboot, got power state %s", powerState)
		}
		return nil
	}
	if err := ms.RebootToMode(ctx, mode, opts...); err != nil {
		powerState := checkPowerState()
		if _, ok := err.(*firmware.GBBChangedRebootTimeoutError); ok {
			return err
		}
		return errors.Wrapf(err, "failed to reboot to mode %q, got power state %s", mode, powerState)
	}

	return nil
}

// ensureWPDisabled checks the write protect state and disables it if necessary.
func ensureWPDisabled(ctx context.Context, h *firmware.Helper) error {
	// Read the hardware WP state, and disable if necessary
	if val, err := h.Servo.GetString(ctx, servo.FWWPState); err != nil {
		return errors.Wrap(err, "failed to query write protect")
	} else if val == string(servo.FWWPStateOn) || val == string(servo.FWWPStateForceOn) {
		testing.ContextLog(ctx, "Ensuring CCD open, testlab enabled, and capabilities set to factory settings")
		if err := h.OpenCCD(ctx, true, true); err != nil {
			return errors.Wrap(err, "failed to set CCD open")
		}
		if err := h.Servo.SetFWWPState(ctx, servo.FWWPStateForceOff); err != nil {
			return errors.Wrap(err, "failed to disable write protect")
		}
		if err := h.DUT.Conn().CommandContext(ctx, "futility", "flash", "--wp-disable").Run(); err != nil {
			return errors.Wrap(err, "failed to disable software write protect")
		}
		// A reboot is required after changing the wp state.
		ms, err := firmware.NewModeSwitcher(ctx, h)
		if err != nil {
			return errors.Wrap(err, "failed to create mode switcher")
		}
		if err := ms.ModeAwareReboot(ctx, firmware.WarmReset); err != nil {
			return errors.Wrap(err, "failed to warm reboot")
		}
	}

	return nil
}

type reinstall struct {
	parentValue *Value
}

func (r *reinstall) SetUp(ctx context.Context, s *testing.FixtState) interface{} {
	r.parentValue = s.ParentValue().(*Value)
	return r.parentValue
}

func (r *reinstall) Reset(ctx context.Context) error {
	return nil
}

func (r *reinstall) PreTest(ctx context.Context, s *testing.FixtTestState) {
}

func (r *reinstall) PostTest(ctx context.Context, s *testing.FixtTestState) {
}

func (r *reinstall) TearDown(ctx context.Context, s *testing.FixtState) {
	mode, err := r.parentValue.Helper.Reporter.CurrentBootMode(ctx)
	if err != nil {
		s.Fatal("Failed to get current boot mode: ", err)
	}

	if mode != r.parentValue.BootMode {
		testing.ContextLogf(ctx, "Current boot mode is %q, rebooting to %q to satisfy fixture", mode, r.parentValue.BootMode)
		var opts []firmware.ModeSwitchOption
		if r.parentValue.ForcesDevMode {
			opts = append(opts, firmware.AllowGBBForce)
		}
		if err := rebootToMode(ctx, r.parentValue.Helper, r.parentValue.BootMode, opts...); err != nil {
			s.Fatalf("Failed to reboot to mode %q: %s", r.parentValue.BootMode, err)
		}
	}
	s.Log("Reinstalling ChromeOS")
	cmd := r.parentValue.Helper.DUT.Conn().CommandContext(ctx, "/usr/sbin/chromeos-install", "--yes")
	if err := cmd.Run(ssh.DumpLogOnError); err != nil {
		s.Fatal("Failed to reinstall ChromeOS: ", err)
	}
	r.parentValue.Helper.DUTHasNoTastFilesInternalDisk()
}
