// Copyright 2024 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package firmware

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	fwCommon "go.chromium.org/tast-tests/cros/common/firmware"
	"go.chromium.org/tast-tests/cros/common/flashrom"
	"go.chromium.org/tast-tests/cros/common/servo"
	remote_dut "go.chromium.org/tast-tests/cros/remote/dut"
	fwpb "go.chromium.org/tast-tests/cros/services/cros/firmware"
	"go.chromium.org/tast/core/dut"
	"go.chromium.org/tast/core/errors"
	"go.chromium.org/tast/core/ssh"
	"go.chromium.org/tast/core/ssh/linuxssh"
	"go.chromium.org/tast/core/testing"
)

const shellScript = `ectool echash start rw
until ectool echash | grep 'done' ; do : ; done
echo -n "BEFORE "
ectool echash | grep "hash:"
set -x
flashrom -p ec -w "$1"
echo "FLASHROM EXIT: $?"
set +x
ectool echash start rw
until ectool echash | grep 'done' ; do sleep 1 ; done
echo -n "AFTER "
ectool echash | grep "hash:"
sync
ectool reboot_ec
`

var flashromExitCodeRe = regexp.MustCompile(`FLASHROM EXIT: (-?\d+)`)
var hashBeforeRe = regexp.MustCompile(`BEFORE hash:\s*(\S+)`)
var hashAfterRe = regexp.MustCompile(`AFTER hash:\s*(\S+)`)

// BackupState handles cleanup of a firmware backup.
type BackupState struct {
	remoteTempDir         string
	dut                   *dut.DUT
	ShouldRestoreFirmware bool
	backupPath            string
}

// Close cleans up the BackupState. You must call this as a defer immediately after BackupECFirmware.
func (bs *BackupState) Close(ctx context.Context, h *Helper) (retErr error) {
	if bs.ShouldRestoreFirmware {
		retErr = bs.Restore(ctx, h)
	}
	err := bs.dut.Conn().CommandContext(ctx, "rm", "-rf", bs.remoteTempDir).Run(ssh.DumpLogOnError)
	if err != nil {
		retErr = errors.Join(retErr, errors.Wrap(err, "failed deleting remote temp dir"))
	}
	return
}

// RemoteTempDir returns the path to the temporary directory on the DUT.
func (bs *BackupState) RemoteTempDir() string {
	return bs.remoteTempDir
}

func waitForReboot(ctx context.Context, bootID string, h *Helper, opts ...WaitConnectOption) error {
	wcOpts := append([]WaitConnectOption{ResetEthernetDongle}, opts...)
	return testing.Poll(ctx, func(ctx context.Context) error {
		if err := h.WaitConnect(ctx, wcOpts...); err != nil {
			return errors.Wrap(err, "failed to connect")
		}

		newBootID, err := h.Reporter.BootID(ctx)
		if err != nil {
			return errors.Wrap(err, "failed to get boot id")
		}

		if newBootID == bootID {
			return errors.Errorf("Boot id didn't change, got %v", newBootID)
		}

		return nil
	}, &testing.PollOptions{
		Timeout:  2 * time.Minute,
		Interval: 2 * time.Second,
	})
}

const (
	reECHashDigest   = `Digest:\s+(\([^)]+\)|[0-9a-f]{64})`
	reECHashNotFound = `(Command 'hash'|hash: command) not found( or ambiguous)?`
)

var (
	ecConsoleDigestRe       = regexp.MustCompile(`^[0-9a-f]{64}$`)
	ecConsoleHashRe         = regexp.MustCompile(reECHashDigest)
	ecConsoleHashNotFoundRe = regexp.MustCompile(reECHashNotFound)
	errECHashCmdNotFound    = errors.New("EC console hash command not found")
)

func readECRWHashInfoOnDUT(ctx context.Context, d *dut.DUT) (*hashinfo, error) {
	ec := NewECTool(d, ECToolNameMain)
	if err := ec.Command(ctx, "echash", "start", "rw").Run(ssh.DumpLogOnError); err != nil {
		return nil, errors.Wrap(err, "starting EC RW hash")
	}
	var result *hashinfo
	if err := testing.Poll(ctx, func(ctx context.Context) error {
		info, err := ec.Hash(ctx)
		if err != nil {
			return err
		}
		if info.Status != "done" {
			return errors.Errorf("echash status is %q, want done", info.Status)
		}
		result = info
		return nil
	}, &testing.PollOptions{Timeout: 15 * time.Second, Interval: 200 * time.Millisecond}); err != nil {
		return nil, errors.Wrap(err, "waiting for EC RW hash")
	}
	return result, nil
}

func readECRWHashOnDUT(ctx context.Context, d *dut.DUT) ([]byte, error) {
	info, err := readECRWHashInfoOnDUT(ctx, d)
	if err != nil {
		return nil, err
	}
	return []byte(info.Hash), nil
}

func sha256FileRange(path, offsetStr, sizeStr string) ([]byte, error) {
	offset, err := strconv.ParseInt(offsetStr, 0, 64)
	if err != nil || offset < 0 {
		return nil, errors.Errorf("invalid EC RW hash offset %q", offsetStr)
	}
	size, err := strconv.ParseInt(sizeStr, 0, 64)
	if err != nil || size <= 0 {
		return nil, errors.Errorf("invalid EC RW hash size %q", sizeStr)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.Wrap(err, "reading local EC image")
	}
	if offset > int64(len(data)) || size > int64(len(data))-offset {
		return nil, errors.Errorf("EC RW hash range [0x%x, +0x%x) exceeds image size 0x%x", offset, size, len(data))
	}
	sum := sha256.Sum256(data[offset : offset+size])
	return []byte(hex.EncodeToString(sum[:])), nil
}

// FlashECViaServo copies dutImagePath from the DUT to the Servo host, flashes
// it with flash_ec while keeping the AP off in G3 (--try_apshutdown) so early
// AP software sync cannot overwrite EC RW, and returns the post-flash EC RW
// SHA-256 hex digest read from the EC console (or computed from the --verify
// checked image when the EC console omits the 'hash' command).
func FlashECViaServo(ctx context.Context, h *Helper, dutImagePath string) (hashAfter []byte, retErr error) {
	if err := h.RequireServo(ctx); err != nil {
		return nil, errors.Wrap(err, "requiring servo")
	}
	localTmpDir, err := os.MkdirTemp("", "ecflash-*")
	if err != nil {
		return nil, errors.Wrap(err, "creating local temp dir")
	}
	defer func() {
		retErr = errors.Join(retErr, os.RemoveAll(localTmpDir))
	}()
	localImagePath := filepath.Join(localTmpDir, "ec.bin")
	if err := linuxssh.GetFile(ctx, h.DUT.Conn(), dutImagePath, localImagePath, linuxssh.DereferenceSymlinks); err != nil {
		return nil, errors.Wrap(err, "copying EC image from DUT")
	}
	rwHashInfo, rwHashErr := readECRWHashInfoOnDUT(ctx, h.DUT)
	if rwHashErr != nil {
		testing.ContextLog(ctx, "Failed to read EC RW hash range before flash_ec: ", rwHashErr)
	}

	servoTmpOut, err := h.ServoProxy.OutputCommand(ctx, true, "mktemp", "-d", "/tmp/ecflash.XXXXXX")
	if err != nil {
		return nil, errors.Wrap(err, "creating servo temp dir")
	}
	servoTmpDir := strings.TrimSpace(string(servoTmpOut))
	defer func() {
		rmCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		if err := h.ServoProxy.RunCommand(rmCtx, true, "rm", "-rf", servoTmpDir); err != nil {
			retErr = errors.Join(retErr, errors.Wrap(err, "removing servo temp dir"))
		}
	}()
	servoImagePath := filepath.Join(servoTmpDir, "ec.bin")
	if err := h.ServoProxy.PutFiles(ctx, true, map[string]string{localImagePath: servoImagePath}); err != nil {
		return nil, errors.Wrap(err, "copying EC image to servo host")
	}

	if err := h.DisconnectDUT(ctx); err != nil {
		testing.ContextLog(ctx, "Failed to disconnect DUT before flash_ec: ", err)
	}

	servoPowerRestored := false
	defer func() {
		if servoPowerRestored {
			return
		}
		restoreCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		if err := h.RestoreServoPower(restoreCtx); err != nil {
			testing.ContextLog(ctx, "Failed to restore servo power after flash_ec: ", err)
		}
	}()

	args := []string{
		fmt.Sprintf("--port=%d", h.ServoProxy.GetPort()),
		fmt.Sprintf("--image=%s", servoImagePath),
		"--verify",
		"--try_apshutdown",
	}
	var flashErr error
	for attempt := 1; attempt <= 2; attempt++ {
		flashErr = h.ServoProxy.RunCommand(ctx, true, "flash_ec", args...)
		if flashErr == nil {
			break
		}
		testing.ContextLogf(ctx, "flash_ec attempt %d failed: %v", attempt, flashErr)
	}
	if flashErr != nil {
		return nil, errors.Wrap(flashErr, "running flash_ec on servo host")
	}
	if err := h.RestoreServoPower(ctx); err != nil {
		testing.ContextLog(ctx, "Failed to restore servo power after flash_ec: ", err)
	} else {
		servoPowerRestored = true
	}

	pollErr := testing.Poll(ctx, func(ctx context.Context) error {
		out, err := h.Servo.RunECCommandGetOutput(ctx, "hash", []string{`(` + reECHashDigest + `|` + reECHashNotFound + `)`})
		if err != nil {
			return errors.Wrap(err, "reading hash from EC console")
		}
		if ecConsoleHashNotFoundRe.MatchString(out[0][0]) {
			return testing.PollBreak(errECHashCmdNotFound)
		}
		m := ecConsoleHashRe.FindStringSubmatch(out[0][0])
		if m == nil {
			return errors.Errorf("unexpected EC hash output: %q", out[0][0])
		}
		val := strings.TrimSpace(m[1])
		if !ecConsoleDigestRe.MatchString(val) {
			if val == "(invalid)" || val == "(aborting)" {
				_ = h.Servo.RunECCommand(ctx, "hash rw")
			}
			return errors.Errorf("EC hash not ready: %s", val)
		}
		hashAfter = []byte(val)
		return nil
	}, &testing.PollOptions{Timeout: 30 * time.Second, Interval: time.Second})
	if errors.Is(pollErr, errECHashCmdNotFound) {
		if rwHashErr != nil {
			return nil, errors.Wrap(rwHashErr, "EC console 'hash' command unavailable and pre-flash ectool echash failed")
		}
		hashAfter, err = sha256FileRange(localImagePath, rwHashInfo.Offset, rwHashInfo.Size)
		if err != nil {
			return nil, errors.Wrap(err, "computing fallback EC RW hash from verified image")
		}
		testing.ContextLogf(ctx, "EC console 'hash' command unavailable; using verified image SHA-256 over [%s, +%s): %s", rwHashInfo.Offset, rwHashInfo.Size, hashAfter)
		return hashAfter, nil
	}
	if pollErr != nil {
		return nil, errors.Wrap(pollErr, "polling post-flash EC hash over servo")
	}
	return hashAfter, nil
}

func ecSectionMatches(ctx context.Context, d *dut.DUT, currPath, backupPath, workDir, section string) (bool, error) {
	currSec := filepath.Join(workDir, fmt.Sprintf("curr_%s.bin", section))
	backupSec := filepath.Join(workDir, fmt.Sprintf("backup_%s.bin", section))
	defer func() {
		_ = d.Conn().CommandContext(ctx, "rm", "-f", currSec, backupSec).Run()
	}()
	if err := d.Conn().CommandContext(ctx, "futility", "dump_fmap", "-x", currPath, fmt.Sprintf("%s:%s", section, currSec)).Run(ssh.DumpLogOnError); err != nil {
		return false, errors.Wrapf(err, "extracting %s from current EC image", section)
	}
	if err := d.Conn().CommandContext(ctx, "futility", "dump_fmap", "-x", backupPath, fmt.Sprintf("%s:%s", section, backupSec)).Run(ssh.DumpLogOnError); err != nil {
		return false, errors.Wrapf(err, "extracting %s from backup EC image", section)
	}
	if err := d.Conn().CommandContext(ctx, "cmp", "-s", currSec, backupSec).Run(); err != nil {
		return false, nil
	}
	return true, nil
}

// Restore restores the backed-up EC firmware to the DUT. When EC software sync
// is enabled in GBB flags, Restore avoids writing EC_RW directly and instead
// only restores WP_RO in-place (if WP_RO changed) and cold-reboots so AP EC
// software sync restores EC_RW.
func (bs *BackupState) Restore(ctx context.Context, h *Helper) error {
	if !bs.dut.Connected(ctx) {
		if err := h.EnsureDUTBooted(ctx); err != nil {
			return errors.Wrap(err, "ensuring DUT booted before EC restore")
		}
	}

	gbbFlags, gbbErr := fwCommon.GetGBBFlags(ctx, bs.dut)
	if gbbErr == nil && !fwCommon.GBBFlagsContains(gbbFlags, fwpb.GBBFlag_DISABLE_EC_SOFTWARE_SYNC) {
		ms, err := NewModeSwitcher(ctx, h)
		if err != nil {
			return errors.Wrap(err, "creating mode switcher for EC restore")
		}
		if err := h.RequireServo(ctx); err == nil {
			if activeCopy, err := h.Servo.GetString(ctx, servo.ECActiveCopy); err == nil && !strings.HasPrefix(activeCopy, "RW") {
				testing.ContextLogf(ctx, "EC active copy is %q with software sync enabled; cold-rebooting into RW before checking WP_RO", activeCopy)
				if err := ms.ModeAwareReboot(ctx, ColdReset); err != nil {
					return errors.Wrap(err, "cold-rebooting EC into RW")
				}
			}
		}

		var flashromCfg flashrom.Config
		flashromInst, probeCtx, shutdown, _, err := flashromCfg.
			FlashromInit(flashrom.VerbosityInfo).
			ProgrammerInit(flashrom.ProgrammerEc, "").
			SetDut(bs.dut).
			Probe(ctx)
		if err != nil {
			return errors.Join(errors.Wrap(err, "probing EC flashrom for restore"), shutdown())
		}

		currPath := filepath.Join(bs.remoteTempDir, "ec_current.bin")
		if _, err := flashromInst.Read(probeCtx, currPath, nil); err != nil {
			return errors.Join(errors.Wrap(err, "reading current EC firmware"), shutdown())
		}
		defer func() {
			_ = bs.dut.Conn().CommandContext(ctx, "rm", "-f", currPath).Run()
		}()

		wpROMatches, err := ecSectionMatches(probeCtx, bs.dut, currPath, bs.backupPath, bs.remoteTempDir, "WP_RO")
		if err != nil {
			return errors.Join(err, shutdown())
		}
		ecRWMatches, err := ecSectionMatches(probeCtx, bs.dut, currPath, bs.backupPath, bs.remoteTempDir, "EC_RW")
		if err != nil {
			return errors.Join(err, shutdown())
		}

		needReboot := !ecRWMatches
		if !wpROMatches {
			testing.ContextLog(probeCtx, "EC software sync is enabled; restoring only WP_RO via flashrom")
			if err := h.SetECWriteProtect(probeCtx, false); err != nil {
				return errors.Join(errors.Wrap(err, "disabling EC write protect before WP_RO restore"), shutdown())
			}
			if _, err := flashromInst.Write(probeCtx, bs.backupPath, true, false, "", []string{"WP_RO"}); err != nil {
				return errors.Join(errors.Wrap(err, "restoring EC WP_RO via flashrom"), shutdown())
			}
			needReboot = true
		}
		if err := shutdown(); err != nil {
			return errors.Wrap(err, "shutting down EC flashrom after restore")
		}
		if needReboot {
			testing.ContextLog(ctx, "Cold-rebooting DUT so AP EC software sync restores EC_RW")
			if err := ms.ModeAwareReboot(ctx, ColdReset); err != nil {
				return errors.Wrap(err, "cold-rebooting DUT to sync EC_RW")
			}
		}
		bs.ShouldRestoreFirmware = false
		return nil
	}

	_, _, err := bs.Flash(ctx, h, bs.backupPath)
	if err != nil {
		return errors.Wrap(err, "failed to restore ec")
	}

	bs.ShouldRestoreFirmware = false
	return nil
}

// flashViaECRO flashes imagePath in-band on ECs that lack EC_FEATURE_EXEC_IN_RAM
// without triggering flashrom's RW->RO sysjump: WP_RO (if changed) is written
// while running in RW, then the DUT cold-reboots into EC RO to write EC_RW and
// cold-reboots once more so AP EC software sync (if enabled) runs normally.
func (bs *BackupState) flashViaECRO(ctx context.Context, h *Helper, imagePath string) (hashBefore, hashAfter []byte, retErr error) {
	if err := h.RequireServo(ctx); err != nil {
		return nil, nil, errors.Wrap(err, "requiring servo")
	}
	ms, err := NewModeSwitcher(ctx, h)
	if err != nil {
		return nil, nil, errors.Wrap(err, "creating mode switcher")
	}
	hashBefore, err = readECRWHashOnDUT(ctx, bs.dut)
	if err != nil {
		return nil, nil, err
	}

	activeCopy, err := h.Servo.GetString(ctx, servo.ECActiveCopy)
	if err != nil {
		return nil, nil, errors.Wrap(err, "reading EC active copy")
	}

	wpROChanged := false
	if imagePath != bs.backupPath {
		wpROMatches, err := ecSectionMatches(ctx, bs.dut, imagePath, bs.backupPath, bs.remoteTempDir, "WP_RO")
		if err != nil {
			return nil, nil, err
		}
		wpROChanged = !wpROMatches
	} else {
		var flashromCfg flashrom.Config
		flashromInst, probeCtx, shutdown, _, err := flashromCfg.
			FlashromInit(flashrom.VerbosityInfo).
			ProgrammerInit(flashrom.ProgrammerEc, "").
			SetDut(bs.dut).
			Probe(ctx)
		if err != nil {
			return nil, nil, errors.Join(errors.Wrap(err, "probing EC flashrom to check WP_RO"), shutdown())
		}
		currPath := filepath.Join(bs.remoteTempDir, "ec_current_flash.bin")
		if _, err := flashromInst.Read(probeCtx, currPath, nil); err != nil {
			return nil, nil, errors.Join(errors.Wrap(err, "reading current EC firmware to check WP_RO"), shutdown())
		}
		wpROMatches, matchErr := ecSectionMatches(probeCtx, bs.dut, currPath, imagePath, bs.remoteTempDir, "WP_RO")
		_ = bs.dut.Conn().CommandContext(probeCtx, "rm", "-f", currPath).Run()
		if err := shutdown(); err != nil {
			return nil, nil, errors.Join(matchErr, errors.Wrap(err, "shutting down EC flashrom after WP_RO check"))
		}
		if matchErr != nil {
			return nil, nil, matchErr
		}
		wpROChanged = !wpROMatches
	}

	if wpROChanged {
		if strings.HasPrefix(activeCopy, "RW") {
			if err := h.SetECWriteProtect(ctx, false); err != nil {
				return nil, nil, errors.Wrap(err, "disabling EC write protect before WP_RO write")
			}
			activeCopy, err = h.Servo.GetString(ctx, servo.ECActiveCopy)
			if err != nil {
				return nil, nil, errors.Wrap(err, "reading EC active copy after disabling write protect")
			}
		}
		if !strings.HasPrefix(activeCopy, "RW") {
			bootID, err := remote_dut.ReadBootID(ctx, bs.dut.Conn())
			if err != nil {
				return nil, nil, errors.Wrap(err, "failed to get bootid")
			}
			bs.ShouldRestoreFirmware = true
			hashAfter, err = FlashECViaServo(ctx, h, imagePath)
			if err != nil {
				return nil, nil, err
			}
			h.PowerOnDUT(ctx)
			testing.ContextLog(ctx, "Wait for reboot after servo EC flash")
			if err := waitForReboot(ctx, bootID, h, SkipPDRoleSnk); err != nil {
				return nil, nil, errors.Wrap(err, "DUT didn't reboot after servo EC flash")
			}
			return hashBefore, hashAfter, nil
		}
		testing.ContextLog(ctx, "EC WP_RO changed; flashing WP_RO in-place while running in RW")
		bs.ShouldRestoreFirmware = true
		var flashromCfg flashrom.Config
		flashromInst, probeCtx, shutdown, _, err := flashromCfg.
			FlashromInit(flashrom.VerbosityInfo).
			ProgrammerInit(flashrom.ProgrammerEc, "").
			SetDut(bs.dut).
			Probe(ctx)
		if err != nil {
			return nil, nil, errors.Join(errors.Wrap(err, "probing EC flashrom for WP_RO write"), shutdown())
		}
		if _, err := flashromInst.Write(probeCtx, imagePath, true, false, "", []string{"WP_RO"}); err != nil {
			return nil, nil, errors.Join(errors.Wrap(err, "writing EC WP_RO via flashrom"), shutdown())
		}
		if err := shutdown(); err != nil {
			return nil, nil, errors.Wrap(err, "shutting down EC flashrom after WP_RO write")
		}
	}

	needClearDisableSync := false
	if activeCopy != "RO" {
		prevGBBFlags, err := fwCommon.GetGBBFlags(ctx, bs.dut)
		if err != nil {
			return nil, nil, errors.Wrap(err, "getting GBB flags before entering EC RO")
		}
		if !fwCommon.GBBFlagsContains(prevGBBFlags, fwpb.GBBFlag_DISABLE_EC_SOFTWARE_SYNC) {
			testing.ContextLog(ctx, "Temporarily setting DISABLE_EC_SOFTWARE_SYNC to boot into EC RO")
			setSync := fwpb.GBBFlagsState{Set: []fwpb.GBBFlag{fwpb.GBBFlag_DISABLE_EC_SOFTWARE_SYNC}}
			if _, err := fwCommon.ClearAndSetGBBFlags(ctx, bs.dut, &setSync); err != nil {
				return nil, nil, errors.Wrap(err, "setting DISABLE_EC_SOFTWARE_SYNC")
			}
			needClearDisableSync = true
			defer func() {
				if !needClearDisableSync {
					return
				}
				clearCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
				defer cancel()
				if !bs.dut.Connected(clearCtx) {
					return
				}
				clearSync := fwpb.GBBFlagsState{Clear: []fwpb.GBBFlag{fwpb.GBBFlag_DISABLE_EC_SOFTWARE_SYNC}}
				if _, err := fwCommon.ClearAndSetGBBFlags(clearCtx, bs.dut, &clearSync); err != nil {
					retErr = errors.Join(retErr, errors.Wrap(err, "clearing temporary DISABLE_EC_SOFTWARE_SYNC"))
				}
			}()
		}

		testing.ContextLog(ctx, "Rebooting DUT into EC RO to flash EC_RW in-band")
		if err := ms.ModeAwareReboot(ctx, APOffInRO, VerifyECRO); err != nil {
			return nil, nil, errors.Wrap(err, "rebooting into EC RO")
		}
		if err := h.Servo.CheckECActiveCopyMatch(ctx, "RO"); err != nil {
			return nil, nil, errors.Wrap(err, "EC did not remain in RO after booting")
		}
	}

	testing.ContextLog(ctx, "Writing EC_RW via flashrom while running in EC RO")
	bs.ShouldRestoreFirmware = true
	var flashromCfg flashrom.Config
	flashromInst, probeCtx, shutdown, _, err := flashromCfg.
		FlashromInit(flashrom.VerbosityInfo).
		ProgrammerInit(flashrom.ProgrammerEc, "").
		SetDut(bs.dut).
		Probe(ctx)
	if err != nil {
		return nil, nil, errors.Join(errors.Wrap(err, "probing EC flashrom for EC_RW write"), shutdown())
	}
	if _, err := flashromInst.Write(probeCtx, imagePath, true, false, "", []string{"EC_RW"}); err != nil {
		return nil, nil, errors.Join(errors.Wrap(err, "writing EC_RW via flashrom"), shutdown())
	}
	if err := shutdown(); err != nil {
		return nil, nil, errors.Wrap(err, "shutting down EC flashrom after EC_RW write")
	}

	hashAfter, err = readECRWHashOnDUT(ctx, bs.dut)
	if err != nil {
		return nil, nil, errors.Wrap(err, "reading post-flash EC RW hash")
	}

	if needClearDisableSync {
		testing.ContextLog(ctx, "Clearing temporary DISABLE_EC_SOFTWARE_SYNC before cold reboot")
		clearSync := fwpb.GBBFlagsState{Clear: []fwpb.GBBFlag{fwpb.GBBFlag_DISABLE_EC_SOFTWARE_SYNC}}
		if _, err := fwCommon.ClearAndSetGBBFlags(ctx, bs.dut, &clearSync); err != nil {
			return nil, nil, errors.Wrap(err, "clearing DISABLE_EC_SOFTWARE_SYNC")
		}
		needClearDisableSync = false
	}

	testing.ContextLog(ctx, "Cold-rebooting DUT after EC_RW flash")
	if err := ms.ModeAwareReboot(ctx, ColdReset, WaitSoftwareSync); err != nil {
		return nil, nil, errors.Wrap(err, "cold-rebooting DUT after EC_RW flash")
	}
	return hashBefore, hashAfter, nil
}

// Flash flashes a file to the firmware. The file must already be on the DUT.
func (bs *BackupState) Flash(ctx context.Context, h *Helper, imagePath string) (hashBefore, hashAfter []byte, retErr error) {
	testing.ContextLogf(ctx, "Flashing EC firmware: %q", imagePath)
	bootID, err := remote_dut.ReadBootID(ctx, bs.dut.Conn())
	if err != nil {
		return nil, nil, errors.Wrap(err, "failed to get bootid")
	}

	losesPower, err := h.LosesPowerOnECReset(ctx)
	if err != nil {
		return nil, nil, errors.Wrap(err, "checking if DUT loses power on EC reset")
	}
	if losesPower {
		bs.ShouldRestoreFirmware = true
		hashBefore, err = readECRWHashOnDUT(ctx, bs.dut)
		if err != nil {
			return nil, nil, err
		}
		hashAfter, err = FlashECViaServo(ctx, h, imagePath)
		if err != nil {
			return nil, nil, err
		}
		h.PowerOnDUT(ctx)
		testing.ContextLog(ctx, "Wait for reboot after servo EC flash")
		if err := waitForReboot(ctx, bootID, h, SkipPDRoleSnk); err != nil {
			return nil, nil, errors.Wrap(err, "DUT didn't reboot after servo EC flash")
		}
		return hashBefore, hashAfter, nil
	}
	hasExecInRAM, err := NewECTool(bs.dut, ECToolNameMain).HasExecInRAM(ctx)
	if err != nil {
		return nil, nil, errors.Wrap(err, "checking EC_FEATURE_EXEC_IN_RAM")
	}
	if !hasExecInRAM {
		return bs.flashViaECRO(ctx, h, imagePath)
	}

	bs.ShouldRestoreFirmware = true
	if err := bs.dut.Conn().CommandContext(ctx, "bash", "-c", fmt.Sprintf("stdbuf -oL -eL nohup '%[1]s/ecflash.sh' '%[2]s' &>'%[1]s/ecflash.log' & exit", bs.RemoteTempDir(), imagePath)).Run(ssh.DumpLogOnError); err != nil {
		return nil, nil, errors.Wrap(err, "failed running ec flash")
	}
	h.CloseRPCConnection(ctx)

	testing.ContextLog(ctx, "Wait for reboot")
	if err := waitForReboot(ctx, bootID, h); err != nil {
		retErr = errors.Wrap(err, "DUT didn't reboot")
	}
	out, err := linuxssh.ReadFile(ctx, h.DUT.Conn(), fmt.Sprintf("%s/ecflash.log", bs.RemoteTempDir()))
	if err != nil {
		return nil, nil, errors.Join(retErr, errors.Wrap(err, "failed to read ecflash.log"))
	}
	if m := flashromExitCodeRe.FindSubmatch(out); m == nil || string(m[1]) != "0" {
		testing.ContextLogf(ctx, "ecflash.log:%s", out)
		return nil, nil, errors.Join(retErr, errors.Wrap(err, "flashrom failed"))
	}
	m := hashBeforeRe.FindSubmatch(out)
	if m == nil {
		return nil, nil, errors.Join(retErr, errors.Errorf("failed to get hash before flash: %s", string(out)))
	}
	hashBefore = m[1]
	m = hashAfterRe.FindSubmatch(out)
	if m == nil {
		return nil, nil, errors.Join(retErr, errors.Errorf("failed to get hash after flash: %s", string(out)))
	}
	hashAfter = m[1]
	return hashBefore, hashAfter, retErr
}

// BackupECFirmware makes a backup of the EC. Returns a BackupState object which must be closed.
// Caution: Set backupState.ShouldRestoreFirmware = true if you have corrupted the EC firmware in some way.
// Example:
//
//	backupState, err := firmware.BackupECFirmware(ctx, h)
//	if err != nil {
//		s.Fatal("Failed to backup: ", err)
//	}
//	defer func() {
//		retErr = errors.Join(backupState.Close(cleanupCtx, h), retErr)
//	}
func BackupECFirmware(ctx context.Context, h *Helper) (*BackupState, error) {
	backupState := BackupState{
		dut: h.DUT,
	}

	out, err := h.DUT.Conn().CommandContext(ctx, "mktemp", "-d", "-p", "/usr/local/tmp", "-t", "fwimgXXXXXX").Output(ssh.DumpLogOnError)
	if err != nil {
		return nil, errors.Wrap(err, "failed creating remote temp dir")
	}
	backupState.remoteTempDir = strings.TrimSuffix(string(out), "\n")

	if err := linuxssh.WriteFile(ctx, h.DUT.Conn(), fmt.Sprintf("%s/ecflash.sh", backupState.RemoteTempDir()), []byte(shellScript), 0755); err != nil {
		return nil, errors.Join(errors.Wrap(err, "failed to write flash script"), backupState.Close(ctx, h))
	}

	testing.ContextLog(ctx, "Backup EC firmware")
	backupState.backupPath = fmt.Sprintf("%s/ec_backup.bin", backupState.remoteTempDir)
	var flashromCfg flashrom.Config
	flashromInst, probeCtx, shutdown, _, err := flashromCfg.
		FlashromInit(flashrom.VerbosityInfo).
		ProgrammerInit(flashrom.ProgrammerEc, "").
		SetDut(h.DUT).
		Probe(ctx)
	if err != nil {
		return nil, errors.Join(errors.Wrap(err, "probing EC flashrom"), shutdown(), backupState.Close(ctx, h))
	}
	if _, err := flashromInst.Read(probeCtx, backupState.backupPath, nil); err != nil {
		return nil, errors.Join(errors.Wrap(err, "failed taking ec backup"), shutdown(), backupState.Close(ctx, h))
	}
	if err := shutdown(); err != nil {
		return nil, errors.Join(errors.Wrap(err, "shutting down EC flashrom"), backupState.Close(ctx, h))
	}
	return &backupState, nil
}
