// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package graphics

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"go.chromium.org/tast-tests/cros/local/chrome"
	"go.chromium.org/tast-tests/cros/local/chrome/ash/ashproc"
	"go.chromium.org/tast-tests/cros/local/chrome/display"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/faillog"
	"go.chromium.org/tast-tests/cros/local/graphics"
	"go.chromium.org/tast-tests/cros/local/syslog"
	"go.chromium.org/tast-tests/cros/local/upstart"
	"go.chromium.org/tast/core/ctxutil"
	"go.chromium.org/tast/core/errors"
	"go.chromium.org/tast/core/testing"
)

const (
	// Linux DRM UAPI ioctl numbers from <drm/drm.h> and <drm/drm_mode.h>.
	// All ChromeOS architectures use the asm-generic ioctl encoding.
	drmIoctlSetMaster        = 0x641e
	drmIoctlDropMaster       = 0x641f
	drmIoctlModeGetResources = 0xc04064a0

	// Hold DRM_MASTER for >3s after observing Chrome inside OpenDrmDevice() so
	// the >=3s authentication wait requirement holds regardless of
	// kLogAuthFailDelayMs or CPU/VM startup speed.
	postContentionHoldDuration = 3100 * time.Millisecond
	minExpectedAuthWait        = 3000 * time.Millisecond

	// At kAuthFailSleepMs = 100ms per failed attempt in OpenDrmDevice(), >=3s of
	// DRM_MASTER contention requires well over 11 authentication attempts.
	minExpectedAuthAttempts = 11
)

// drmModeCardRes matches struct drm_mode_card_res in <drm/drm_mode.h> (64B).
type drmModeCardRes struct {
	fbIDPtr        uint64
	crtcIDPtr      uint64
	connectorIDPtr uint64
	encoderIDPtr   uint64
	countFBs       uint32
	countCRTCs     uint32
	countConns     uint32
	countEncoders  uint32
	minWidth       uint32
	maxWidth       uint32
	minHeight      uint32
	maxHeight      uint32
}

var (
	drmCardBaseNameRE = regexp.MustCompile(`^card\d+$`)
	succeededAuthRE   = regexp.MustCompile(`Succeeded authenticating (/dev/dri/card\d+) in (\d+) ms with (\d+) attempt\(s\)`)
)

func init() {
	testing.AddTest(&testing.Test{
		Func:         DRMMasterHandoff,
		Desc:         "Verifies Chrome cold-boot startup waits for DRM master release and completes modesetting",
		Contacts:     []string{"yoshiki@chromium.org", "chromeos-gfx@google.com"},
		BugComponent: "b:188154", // ChromeOS > Platform > Graphics > Display
		Attr:         []string{"group:mainline", "informational", "group:hw_agnostic", "hw_agnostic_vm_stable"},
		SoftwareDeps: []string{"chrome"},
		Fixture:      "gpuWatchHangs",
		Timeout:      5 * time.Minute,
	})
}

type drmMasterHoldResult struct {
	browserPID  int32
	releaseTime time.Time
	err         error
}

type drmAuthSummary struct {
	cardPath string
	waitTime time.Duration
	attempts int
}

// DRMMasterHandoff holds DRM_MASTER across Chrome cold-boot startup for >3s and
// verifies that Ozone's OpenDrmDevice waits for DRM_MASTER release rather than
// falling back to an unauthenticated FD and failing initial modesetting.
func DRMMasterHandoff(ctx context.Context, s *testing.State) {
	cleanupCtx := ctx
	ctx, cancel := ctxutil.Shorten(ctx, 30*time.Second)
	defer cancel()

	// Ensure frecon is on VT1 rather than holding display control on VT2.
	if err := graphics.OpenVT1(ctx); err != nil {
		s.Fatal("Failed to switch to VT1: ", err)
	}

	s.Log("Stopping ui job before acquiring DRM_MASTER")
	if err := upstart.StopJob(ctx, "ui"); err != nil {
		s.Fatal("Failed to stop ui job: ", err)
	}

	var cr *chrome.Chrome
	defer func() {
		// Restore ui if the test aborts before chrome.New leaves Chrome running.
		if cr == nil {
			if err := upstart.EnsureJobRunning(cleanupCtx, "ui"); err != nil {
				s.Error("Failed to restore ui job during cleanup: ", err)
			}
		}
	}()

	cardPaths, err := discoverKMSDisplayCards()
	if err != nil {
		s.Fatal("Failed to find KMS display cards: ", err)
	}
	s.Log("Acquiring DRM_MASTER on KMS display cards: ", cardPaths)

	releaseDRMMasters, err := acquireDRMMasters(ctx, cardPaths)
	if err != nil {
		s.Fatal("Failed to acquire DRM_MASTER: ", err)
	}
	defer func() {
		if err := releaseDRMMasters(); err != nil {
			s.Error("Failed to release DRM_MASTER during cleanup: ", err)
		}
	}()

	holdCtx, cancelHold := context.WithCancel(ctx)
	holdCh := make(chan drmMasterHoldResult, 1)
	go func() {
		pid, releaseTime, holdErr := holdDRMMasterDuringChromeStartup(holdCtx, releaseDRMMasters)
		holdCh <- drmMasterHoldResult{
			browserPID:  pid,
			releaseTime: releaseTime,
			err:         holdErr,
		}
	}()
	// Ensure the holder goroutine is canceled and joined before cleanup defers
	// (such as releaseDRMMasters) run on any exit path.
	joined := false
	defer func() {
		cancelHold()
		if !joined {
			<-holdCh
		}
	}()

	s.Log("Starting Chrome while DRM_MASTER is held")
	cr, err = chrome.New(
		ctx,
		chrome.ExtraArgs("--vmodule=drm_display_host_manager=1,screen_manager=1"),
	)
	chromeReadyTime := time.Now()
	if err != nil {
		// Cancel holdCtx before joining so an early chrome.New error does not
		// block for the full poll timeout.
		cancelHold()
		res := <-holdCh
		joined = true
		if res.err != nil {
			s.Error("DRM_MASTER holder failed: ", res.err)
		}
		s.Fatal("Failed to start Chrome while DRM_MASTER was held: ", err)
	}
	defer cr.Close(cleanupCtx)

	res := <-holdCh
	joined = true
	if res.err != nil {
		s.Fatal("Failed while holding DRM_MASTER across Chrome startup: ", res.err)
	}
	if chromeReadyTime.Before(res.releaseTime) {
		s.Fatalf("Chrome finished startup (%v) before DRM_MASTER was released (%v)", chromeReadyTime, res.releaseTime)
	}

	tconn, err := cr.TestAPIConn(ctx)
	if err != nil {
		s.Fatal("Failed to connect to test API: ", err)
	}
	defer faillog.DumpUITreeOnError(cleanupCtx, s.OutDir(), s.HasError, tconn)

	logBytes, err := os.ReadFile(cr.LogFilename())
	if err != nil {
		s.Fatalf("Failed to read Chrome log %s: %v", cr.LogFilename(), err)
	}
	summary, err := verifyChromeDRMLog(string(logBytes), res.browserPID)
	if err != nil {
		s.Fatal("Chrome DRM handoff log verification failed: ", err)
	}
	s.Logf("Chrome authenticated %s in %v (%d attempts) after DRM_MASTER release", summary.cardPath, summary.waitTime, summary.attempts)

	infos, err := display.GetInfo(ctx, tconn)
	if err != nil {
		s.Fatal("Failed to query display info: ", err)
	}
	if len(infos) == 0 {
		s.Fatal("Chrome reported zero active displays after DRM_MASTER handoff")
	}
	for _, info := range infos {
		mode, err := info.GetSelectedMode()
		if err != nil {
			s.Errorf("Display %s (%s) has no selected mode after handoff: %v", info.ID, info.Name, err)
			continue
		}
		s.Logf("Verified active display %s (%s): %dx%d", info.ID, info.Name, mode.WidthInNativePixels, mode.HeightInNativePixels)
	}
}

func discoverKMSDisplayCards() ([]string, error) {
	candidates, err := filepath.Glob("/dev/dri/card*")
	if err != nil {
		return nil, errors.Wrap(err, "failed to glob /dev/dri/card*")
	}
	return filterKMSDisplayCards(candidates, queryCardCRTCCount)
}

// filterKMSDisplayCards selects /dev/dri/card<N> nodes that expose at least one
// CRTC, matching Ozone's GetValidDisplayCards() so render-only or virtual nodes
// like vgem are ignored while cards at card0 or card1+ are covered.
func filterKMSDisplayCards(candidates []string, crtcCount func(string) (uint32, error)) ([]string, error) {
	sorted := slices.Clone(candidates)
	slices.Sort(sorted)

	var kmsCards []string
	for _, path := range sorted {
		if !drmCardBaseNameRE.MatchString(filepath.Base(path)) {
			continue
		}
		count, err := crtcCount(path)
		if err != nil || count == 0 {
			continue
		}
		kmsCards = append(kmsCards, path)
	}
	if len(kmsCards) == 0 {
		return nil, errors.New("no KMS display cards with CRTCs found under /dev/dri")
	}
	return kmsCards, nil
}

func queryCardCRTCCount(cardPath string) (uint32, error) {
	f, err := os.OpenFile(cardPath, os.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	var res drmModeCardRes
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, f.Fd(), drmIoctlModeGetResources, uintptr(unsafe.Pointer(&res)))
	if errno != 0 {
		return 0, errno
	}
	return res.countCRTCs, nil
}

// acquireDRMMasters opens each card in cardPaths and acquires DRM_MASTER on it.
// The returned release callback drops DRM_MASTER and closes all opened FDs;
// subsequent calls are no-ops, and it must not be called concurrently.
func acquireDRMMasters(ctx context.Context, cardPaths []string) (func() error, error) {
	var files []*os.File
	release := func(dropDRMMaster bool) error {
		var errs []error
		for _, f := range files {
			if dropDRMMaster {
				if dropErr := unix.IoctlSetInt(int(f.Fd()), drmIoctlDropMaster, 0); dropErr != nil {
					errs = append(errs, errors.Wrapf(dropErr, "DRM_IOCTL_DROP_MASTER failed on %s", f.Name()))
				}
			}
			if closeErr := f.Close(); closeErr != nil {
				errs = append(errs, errors.Wrapf(closeErr, "close failed on %s", f.Name()))
			}
		}
		files = nil
		return errors.Join(errs...)
	}

	ok := false
	defer func() {
		if !ok {
			// Closing each FD releases DRM_MASTER in the kernel for earlier
			// cards without issuing DRM_IOCTL_DROP_MASTER on an FD whose
			// DRM_IOCTL_SET_MASTER failed.
			if err := release(false); err != nil {
				testing.ContextLog(ctx, "Failed to clean up opened DRM devices: ", err)
			}
		}
	}()

	for _, path := range cardPaths {
		f, err := os.OpenFile(path, os.O_RDWR|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, errors.Wrapf(err, "failed to open %s", path)
		}
		files = append(files, f)
		if err := unix.IoctlSetInt(int(f.Fd()), drmIoctlSetMaster, 0); err != nil {
			return nil, errors.Wrapf(err, "DRM_IOCTL_SET_MASTER failed on %s", path)
		}
	}

	ok = true
	return func() error {
		return release(true)
	}, nil
}

func holdDRMMasterDuringChromeStartup(ctx context.Context, releaseDRMMasters func() error) (int32, time.Time, error) {
	// Release DRM_MASTER on early exit so concurrent chrome.New does not remain
	// blocked inside OpenDrmDevice() until its startup timeout.
	defer func() {
		if err := releaseDRMMasters(); err != nil {
			testing.ContextLog(ctx, "Failed to release DRM_MASTER: ", err)
		}
	}()

	// Wait specifically for the testing Ash-Chrome browser spawned by
	// EnableChromeTesting (--remote-debugging-port=0), ignoring the transient
	// stock browser that restartSession launches and immediately SIGKILLs.
	var browserPID int32
	if err := testing.Poll(ctx, func(ctx context.Context) error {
		proc, err := ashproc.Root()
		if err != nil {
			return err
		}
		// Chrome flattens /proc/<pid>/cmdline into space-separated text via
		// SetProcessTitleFromCommandLine, so split Cmdline() on whitespace.
		cmdline, err := proc.Cmdline()
		if err != nil {
			return err
		}
		if !slices.Contains(strings.Fields(cmdline), "--remote-debugging-port=0") {
			return errors.New("testing ash-chrome root process not yet started")
		}
		browserPID = proc.Pid
		return nil
	}, &testing.PollOptions{Interval: 50 * time.Millisecond, Timeout: 2 * time.Minute}); err != nil {
		return 0, time.Time{}, errors.Wrap(err, "failed waiting for testing Chrome process")
	}

	// Wait until the testing browser logs its first rate-limited
	// OpenDrmDevice() retry so the hold duration starts while Chrome is
	// actively contending for DRM_MASTER.
	if err := testing.Poll(ctx, func(ctx context.Context) error {
		logBytes, err := os.ReadFile(syslog.ChromeLogFile)
		if err != nil {
			return err
		}
		logText := string(logBytes)
		if line, ok := findPIDLogLineContaining(logText, browserPID, "proceeding with unauthenticated device"); ok {
			return testing.PollBreak(errors.Errorf("Chrome fell back to unauthenticated DRM device before DRM_MASTER release: %s", line))
		}
		if _, ok := findPIDLogLineContaining(logText, browserPID, "Failed to authenticate:"); ok {
			return nil
		}
		if _, ok := findPIDLogLineContaining(logText, browserPID, "Failed to get magic cookie to authenticate:"); ok {
			return nil
		}
		return errors.New("waiting for Chrome OpenDrmDevice authentication retry log")
	}, &testing.PollOptions{Interval: 50 * time.Millisecond, Timeout: 30 * time.Second}); err != nil {
		return browserPID, time.Time{}, errors.Wrap(err, "failed waiting for Chrome OpenDrmDevice contention")
	}

	// GoBigSleepLint: Hold DRM_MASTER >3s while Chrome retries OpenDrmDevice.
	if err := testing.Sleep(ctx, postContentionHoldDuration); err != nil {
		return browserPID, time.Time{}, errors.Wrap(err, "interrupted while holding DRM_MASTER")
	}

	releaseTime := time.Now()
	if err := releaseDRMMasters(); err != nil {
		return browserPID, releaseTime, err
	}
	return browserPID, releaseTime, nil
}

func pidTag(pid int32) string {
	return fmt.Sprintf("[%d:", pid)
}

func findPIDLogLineContaining(logText string, pid int32, substr string) (string, bool) {
	tag := pidTag(pid)
	for _, line := range strings.Split(logText, "\n") {
		if strings.Contains(line, tag) && strings.Contains(line, substr) {
			return strings.TrimSpace(line), true
		}
	}
	return "", false
}

// verifyChromeDRMLog validates that the Chrome session rooted at browserPID
// waited >= minExpectedAuthWait to authenticate the primary DRM device without
// falling back to an unauthenticated FD or failing display control / modeset.
func verifyChromeDRMLog(logText string, browserPID int32) (drmAuthSummary, error) {
	browserForbidden := []string{
		"proceeding with unauthenticated device",
		"TakeControl failed",
		"failed to pass test-modeset entirely",
		"Display configuration failed. No modeset was attempted.",
	}
	for _, forbidden := range browserForbidden {
		if line, ok := findPIDLogLineContaining(logText, browserPID, forbidden); ok {
			return drmAuthSummary{}, errors.Errorf("unexpected browser DRM error in Chrome log: %s", line)
		}
	}

	// GPU-process DRM master and modesetting errors carry the GPU child PID
	// rather than browserPID. Because session_manager SIGKILLs and reaps the
	// previous browser process group before spawning browserPID, all lines from
	// the first browserPID log entry onward belong to this testing session.
	sessionForbidden := []string{
		"Test-modeset failed.",
		"Modeset commit failed",
		"Failed to commit properties for modeset",
		"Drm set master failed",
		"Failed to take control of the display",
	}

	tag := pidTag(browserPID)
	sessionStarted := false
	var best drmAuthSummary
	found := false
	for _, line := range strings.Split(logText, "\n") {
		isBrowserLine := strings.Contains(line, tag)
		if isBrowserLine {
			sessionStarted = true
		}
		if !sessionStarted {
			continue
		}

		for _, forbidden := range sessionForbidden {
			if strings.Contains(line, forbidden) {
				return drmAuthSummary{}, errors.Errorf("unexpected GPU/DRM modeset error in Chrome log: %s", strings.TrimSpace(line))
			}
		}

		if !isBrowserLine {
			continue
		}
		m := succeededAuthRE.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		ms, err := strconv.Atoi(m[2])
		if err != nil {
			return drmAuthSummary{}, errors.Wrapf(err, "invalid duration in log line %q", line)
		}
		attempts, err := strconv.Atoi(m[3])
		if err != nil {
			return drmAuthSummary{}, errors.Wrapf(err, "invalid attempt count in log line %q", line)
		}
		candidate := drmAuthSummary{
			cardPath: m[1],
			waitTime: time.Duration(ms) * time.Millisecond,
			attempts: attempts,
		}
		if !found || candidate.waitTime > best.waitTime {
			best = candidate
			found = true
		}
	}

	if !found {
		return drmAuthSummary{}, errors.Errorf("no 'Succeeded authenticating' log line found for Chrome pid %d", browserPID)
	}
	if best.waitTime < minExpectedAuthWait {
		return drmAuthSummary{}, errors.Errorf("Chrome authenticated %s in %v; expected >= %v of DRM_MASTER contention", best.cardPath, best.waitTime, minExpectedAuthWait)
	}
	if best.attempts < minExpectedAuthAttempts {
		return drmAuthSummary{}, errors.Errorf("Chrome authenticated %s in %d attempt(s); expected >= %d retry attempts", best.cardPath, best.attempts, minExpectedAuthAttempts)
	}
	return best, nil
}
