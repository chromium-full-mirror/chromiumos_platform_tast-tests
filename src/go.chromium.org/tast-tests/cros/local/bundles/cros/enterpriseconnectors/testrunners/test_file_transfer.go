// Copyright 2024 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package testrunners

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"time"

	"go.chromium.org/tast-tests/cros/common/testexec"
	"go.chromium.org/tast-tests/cros/local/apps"
	"go.chromium.org/tast-tests/cros/local/bundles/cros/enterpriseconnectors/helpers"
	"go.chromium.org/tast-tests/cros/local/chrome"
	"go.chromium.org/tast-tests/cros/local/chrome/ash"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/faillog"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/filesapp"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/nodewith"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/role"
	"go.chromium.org/tast-tests/cros/local/cryptohome"
	"go.chromium.org/tast-tests/cros/local/input"
	"go.chromium.org/tast-tests/cros/local/policyutil"
	"go.chromium.org/tast/core/ctxutil"
	"go.chromium.org/tast/core/errors"
	"go.chromium.org/tast/core/fsutil"
	"go.chromium.org/tast/core/testing"
)

// TestFileTransfer tests the correct behavior of the enterprise connectors
// when transferring a file across file systems within the files app.
// Hereby, it is checked:
// 1. Whether a file is blocked or not
// 2. Whether the correct UI is shown
// 3. Whether the deep scan result is correct (especially relevant for AllowsImmediateDelivery==true)
func TestFileTransfer(ctx context.Context, s *testing.State, cr *chrome.Chrome, cryptohomeUsername string) {
	// Verify policy.
	tconn, err := cr.TestAPIConn(ctx)
	if err != nil {
		s.Fatal("Failed to connect to test API: ", err)
	}
	devicePolicies, err := policyutil.PoliciesFromDUT(ctx, tconn)
	if err != nil {
		s.Fatal("Failed to get device policies: ", err)
	}
	_, ok := devicePolicies.Chrome["OnFileTransferEnterpriseConnector"]
	testParams := s.Param().(helpers.FileTransferTestParams).TestParams
	if !ok && testParams.ScansEnabled {
		s.Fatal("Policy isn't set, but should be")
	}
	if ok && !testParams.ScansEnabled {
		s.Fatal("Policy is set, but shouldn't be")
	}

	// Setup test HTTP server.
	server := httptest.NewServer(http.FileServer(s.DataFileSystem()))
	defer server.Close()

	cleanupCtx := ctx
	ctx, cancel := ctxutil.Shorten(ctx, 10*time.Second)
	defer cancel()

	// Ensure that there are no windows open.
	if err := ash.CloseAllWindows(ctx, tconn); err != nil {
		s.Fatal("Failed to close all windows: ", err)
	}
	// Ensure that all windows are closed after test.
	defer ash.CloseAllWindows(cleanupCtx, tconn)

	dconn, err := cr.NewConn(ctx, "chrome://policy")
	if err != nil {
		s.Fatal("Failed to connect to chrome: ", err)
	}
	defer dconn.Close()
	defer dconn.CloseTarget(cleanupCtx)

	// Clear Downloads directory.
	downloadsPath, err := cryptohome.DownloadsPath(ctx, cryptohomeUsername)
	if err != nil {
		s.Fatal("Failed to get user's Download path: ", err)
	}
	files, err := os.ReadDir(downloadsPath)
	if err != nil {
		s.Fatal("Failed to get files from Downloads directory")
	}
	for _, file := range files {
		if err := os.RemoveAll(filepath.Join(downloadsPath, file.Name())); err != nil {
			s.Fatal("Failed to remove file: ", file.Name())
		}
	}

	// Need to wait for a valid fcm token, i.e., the proper initialization of the enterprise connectors.
	if testParams.ScansEnabled {
		s.Log("Checking for fcm token")
		downloadsPath, err := cryptohome.DownloadsPath(ctx, cryptohomeUsername)
		if err != nil {
			s.Fatal("Failed to get user's Download path: ", err)
		}
		if err := helpers.WaitForFCMTokenRegistered(ctx, cr, tconn, server, downloadsPath); err != nil {
			s.Fatal("Failed to wait for FCM token: ", err)
		}
	}

	// Create test directory if it does not yet exist.
	myFilesPath, err := cryptohome.MyFilesPath(ctx, cryptohomeUsername)
	if err != nil {
		s.Fatal("Failed to get user's MyFiles path: ", err)
	}
	testDirPath := filepath.Join(myFilesPath, "test_dir")
	if _, err := os.Stat(testDirPath); os.IsNotExist(err) {
		if err := os.Mkdir(testDirPath, 0755); err != nil {
			s.Fatal("Failed to create test folder: ", err)
		}
		// Chown is needed to allow writing to test_dir.
		// uid 1000 (chronos) and gid 1001 (chronos-access) are the same values as directories created through the files app by a logged in user.
		if err := os.Chown(testDirPath, 1000, 1001); err != nil {
			s.Fatal("Failed to chown test folder: ", err)
		}
		defer os.Remove(testDirPath)
	} else if err != nil {
		s.Fatalf("Failed to stat testDirPath(%s): %s", testDirPath, err)
	}

	fileSystem := s.Param().(helpers.FileTransferTestParams).FileSystem

	filesApp, openTestedFileSystem, closeFilesApp, err := launchFilesAppWithFileSystem(ctx, tconn, fileSystem)
	if err != nil {
		s.Fatal("Failed to launch files app: ", err)
	}
	defer closeFilesApp(cleanupCtx)

	myFilesIsSource := true
	destDirPath := filepath.Join("/media/removable", usbVolumeLabel)
	testFileParams := helpers.GetTestFileParamsWithWarn()
	if fileSystem == helpers.FileSystemTypeGDrive {
		// Note: if myFilesIsSource == false, we expect files to already exist before the test.
		// For gdrive, we use a shared drive that all test accounts can access.
		myFilesIsSource = false
		destDirPath = testDirPath
		// For drive, malware files cannot be saved server-side (they are automatically deleted), so we don't test them.
		testFileParams = helpers.WithoutMalwareFiles(testFileParams)
	}

	for _, testFileParams := range testFileParams {
		if succeeded := s.Run(ctx, testFileParams.TestName, func(ctx context.Context, s *testing.State) {
			subTestCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
			defer cancel()
			testFileTransferForFile(subTestCtx, testFileParams, testParams, cr, s, testDirPath, destDirPath, tconn, filesApp, openTestedFileSystem, myFilesIsSource)
		}); !succeeded {
			// Stop, if the subtest fails as it might have left the state unusable.
			// It also prevents showing wrong errors on tastboard.
			break
		}
	}
}

func testFileTransferForFile(
	ctx context.Context,
	testFileParams helpers.TestFileParams,
	testParams helpers.TestParams,
	cr *chrome.Chrome,
	s *testing.State,
	testDirPath, destDirPath string,
	tconn *chrome.TestConn,
	filesApp *filesapp.FilesApp,
	openTestedFileSystem func(ctx context.Context) error,
	myFilesIsSource bool,
) {
	cleanupCtx := ctx
	ctx, cancel := ctxutil.Shorten(ctx, 10*time.Second)
	defer cancel()

	keyboard, err := input.VirtualKeyboard(ctx)
	if err != nil {
		s.Fatal("Failed to get keyboard: ", err)
	}
	defer keyboard.Close(cleanupCtx)

	fileName := testFileParams.FileName

	shouldBlockTransfer := false
	if testParams.ScansEnabled && !testParams.AllowsImmediateDelivery {
		if testFileParams.IsUnscannable {
			shouldBlockTransfer = !testParams.AllowsUnscannableFiles
		} else {
			shouldBlockTransfer = testFileParams.IsBad
		}
	}

	shouldWarnTransfer := testParams.ScansEnabled && !testParams.AllowsImmediateDelivery && !shouldBlockTransfer && testFileParams.IsWarn

	defer faillog.DumpUITreeWithScreenshotOnError(cleanupCtx, s.OutDir(), s.HasError, cr, "dump_on_error")

	dconnSafebrowsing, err := helpers.GetCleanDconnSafebrowsing(ctx, cr)
	if err != nil {
		s.Fatal("Failed to get clean safe browsing page: ", err)
	}
	defer dconnSafebrowsing.Close()
	defer dconnSafebrowsing.CloseTarget(cleanupCtx)

	defer faillog.DumpUITreeWithScreenshotOnError(cleanupCtx, s.OutDir(), s.HasError, cr, "dump_on_error_safe_browsing_page")

	// Create file at test directory of MyFiles. (Note: Only if MyFiles is the source directory!)
	if myFilesIsSource {
		testFileLocation := filepath.Join(testDirPath, fileName)
		if _, err := os.Stat(testFileLocation); os.IsNotExist(err) {
			if err := fsutil.CopyFile(s.DataPath(fileName), testFileLocation); err != nil {
				s.Fatalf("Failed to copy the file to %s: %v", testFileLocation, err)
			}
			defer os.Remove(testFileLocation)
		} else if err != nil {
			s.Fatalf("Failed to stat testFileLocation(%s): %s", testFileLocation, err)
		}
	}

	ui := uiauto.New(tconn)

	if err := ui.FocusAndWait(filesapp.WindowFinder(apps.FilesSWA.ID))(ctx); err != nil {
		s.Fatal("Failed to focus files app: ", err)
	}

	// Act: Copy + paste file to the destination directory.
	if myFilesIsSource {
		if err := filesApp.OpenDir("test_dir", filesapp.FilesTitlePrefix+"test_dir")(ctx); err != nil {
			s.Fatal("Failed to open Downloads folder: ", err)
		}
	} else {
		if err := openTestedFileSystem(ctx); err != nil {
			s.Fatal("Failed to open file system: ", err)
		}
	}
	if err := filesApp.CopyFileToClipboard(fileName)(ctx); err != nil {
		s.Fatal("Failed to copy downloaded file to the clipboard: ", err)
	}

	// Ensure no leftover file exists in the destination directory on the
	// filesystem before opening it. Checking via FilesApp UI right after
	// OpenDir can match a stale DOM row from the source directory and cause
	// DeleteFileOrFolder to time out on the now-empty destination directory.
	destFilePath := filepath.Join(destDirPath, fileName)
	if err := os.Remove(destFilePath); err != nil && !os.IsNotExist(err) {
		s.Fatalf("Failed to remove existing destination file %s: %v", destFilePath, err)
	}

	// Open tested file system.
	if myFilesIsSource {
		if err := openTestedFileSystem(ctx); err != nil {
			s.Fatal("Failed to open file system: ", err)
		}
	} else {
		if err := filesApp.OpenDir("test_dir", filesapp.FilesTitlePrefix+"test_dir")(ctx); err != nil {
			s.Fatal("Failed to open Downloads folder: ", err)
		}
	}
	// Wait for any stale source-directory row for fileName to clear from the
	// file list before pasting and checking transfer results.
	if err := filesApp.WithTimeout(10 * time.Second).WaitUntilFileGone(fileName)(ctx); err != nil {
		s.Fatalf("Failed to wait for %s to be absent in destination directory: %v", fileName, err)
	}
	if err := filesApp.PasteFileFromClipboard(keyboard)(ctx); err != nil {
		s.Fatal("Failed to paste copied file: ", err)
	}

	// Delete potentially copied file.
	defer func() {
		if err := os.Remove(destFilePath); err != nil && !os.IsNotExist(err) {
			testing.ContextLogf(cleanupCtx, "Failed to remove destination file %s on cleanup: %v", destFilePath, err)
		}
	}()

	// Verify: Verify copy of file, UI and scanning results.

	// First test the deep-scanning verdict. This waits until scanning is complete if any scanning is expected.
	if testParams.ScansEnabled {
		// If scans are enabled and the content isn't unscannable, we check the deep scanning verdict.
		if err := helpers.WaitForDeepScanningVerdict(ctx, dconnSafebrowsing, helpers.ScanningTimeOut); err != nil {
			s.Fatal("Failed to wait for deep scanning verdict: ", err)
		}
		if !testFileParams.IsUnscannable {
			if err := helpers.VerifyDeepScanningVerdict(ctx, dconnSafebrowsing, testFileParams.IsBad, testFileParams.IsWarn); err != nil {
				s.Fatal("Failed to verify deep scanning verdict: ", err)
			}
		}
	}

	// Wait for transfer to complete. This should not take long, as potential scanning already finished at this point.
	if shouldBlockTransfer {
		if err := waitForFileTransferBlocked(ctx, testFileParams, filesApp); err != nil {
			s.Fatal("Failed to verify that file was blocked: ", err)
		}
	} else if shouldWarnTransfer {
		if err := waitForFileTransferWarnedAndProceed(ctx, testFileParams, filesApp); err != nil {
			s.Fatal("Failed to verify that file was warned and proceed the warning: ", err)
		}
	} else {
		if err := filesApp.WithTimeout(10 * time.Second).WaitForFile(fileName)(ctx); err != nil {
			s.Fatal("Failed to verify that file was transferred: ", err)
		}
	}
}

func waitForFileTransferBlocked(
	ctx context.Context,
	testFileParams helpers.TestFileParams,
	filesApp *filesapp.FilesApp,
) error {
	fileName := testFileParams.FileName
	if err := filesApp.EnsureFileGone(fileName, 5*time.Second)(ctx); err != nil {
		return errors.Wrap(err, "failed to verify that file didn't appear")
	}

	filesFeedbackWindow := nodewith.Role(role.Complementary).Name("Files feedback window").First()
	if err := filesApp.Exists(filesFeedbackWindow)(ctx); err != nil {
		return errors.Wrap(err, "couldn't verify that files feedback window exists")
	}

	blockedTitle := nodewith.Role(role.StaticText).Name("File blocked from copying").Ancestor(filesFeedbackWindow).First()
	if err := filesApp.Exists(blockedTitle)(ctx); err != nil {
		return errors.Wrap(err, "couldn't verify that the right primary block message is shown")
	}

	secondaryText := nodewith.Role(role.StaticText).Name(fileName + " was blocked because of content").Ancestor(filesFeedbackWindow).First()
	if err := filesApp.Exists(secondaryText)(ctx); err != nil {
		return errors.Wrap(err, "couldn't verify that the right secondary block message is shown")
	}

	dismissButton := nodewith.Role(role.Button).Name("Dismiss").Ancestor(filesFeedbackWindow).First()
	if err := uiauto.Combine("Click dismiss button",
		filesApp.WaitUntilExists(dismissButton),
		filesApp.DoDefault(dismissButton),
		filesApp.WithTimeout(3*time.Second).WaitUntilGone(filesFeedbackWindow),
	)(ctx); err != nil {
		return errors.Wrap(err, "couldn't dismiss the files feedback window")
	}

	return nil
}

func waitForFileTransferWarnedAndProceed(
	ctx context.Context,
	testFileParams helpers.TestFileParams,
	filesApp *filesapp.FilesApp,
) error {
	fileName := testFileParams.FileName

	// If a file is warned, it shouldn't be copied yet.
	if err := filesApp.EnsureFileGone(fileName, 5*time.Second)(ctx); err != nil {
		return errors.Wrap(err, "failed to verify that file didn't appear")
	}

	filesFeedbackWindow := nodewith.Role(role.Complementary).Name("Files feedback window").First()
	if err := filesApp.Exists(filesFeedbackWindow)(ctx); err != nil {
		return errors.Wrap(err, "couldn't verify that files feedback window exists")
	}

	warnedTitle := nodewith.Role(role.StaticText).Name("Review is required before copying").Ancestor(filesFeedbackWindow).First()
	if err := filesApp.Exists(warnedTitle)(ctx); err != nil {
		return errors.Wrap(err, "couldn't verify that the right primary warn message is shown")
	}

	secondaryText := nodewith.Role(role.StaticText).Name(fileName + " may contain sensitive content").Ancestor(filesFeedbackWindow).First()
	if err := filesApp.Exists(secondaryText)(ctx); err != nil {
		return errors.Wrap(err, "couldn't verify that the right secondary warn message is shown")
	}

	proceedButton := nodewith.Role(role.Button).Name("Copy anyway").Ancestor(filesFeedbackWindow).First()
	if err := uiauto.Combine("Click proceed button",
		filesApp.WaitUntilExists(proceedButton),
		filesApp.DoDefault(proceedButton),
		// A successful copy will dismiss the files feedback window after 4s, we wait until it's gone.
		filesApp.WithTimeout(10*time.Second).WaitUntilGone(filesFeedbackWindow),
	)(ctx); err != nil {
		return errors.Wrap(err, "couldn't proceed with the transfer")
	}

	if err := filesApp.WithTimeout(3 * time.Second).WaitForFile(fileName)(ctx); err != nil {
		return errors.Wrap(err, "failed to verify that file was transferred")
	}

	return nil
}

func launchFilesAppWithFileSystem(ctx context.Context, tconn *chrome.TestConn, fileSystem helpers.FileSystemType) (filesApp *filesapp.FilesApp, openTestedFileSystem, cancel func(ctx context.Context) error, err error) {
	if fileSystem == helpers.FileSystemTypeUSB {
		return launchFilesAppWithFormattedUsb(ctx, tconn)
	}
	if fileSystem == helpers.FileSystemTypeGDrive {
		return launchFilesAppWithDrive(ctx, tconn)
	}
	return nil, nil, nil, errors.Errorf("invalid fileSystemType: %s", fileSystem)
}

func launchFilesAppWithDrive(ctx context.Context, tconn *chrome.TestConn) (filesApp *filesapp.FilesApp, openTestedFileSystem, cancel func(ctx context.Context) error, err error) {
	filesApp, err = filesapp.Launch(ctx, tconn)
	if err != nil {
		return nil, nil, nil, errors.Wrap(err, "failed to launch the Files App")
	}
	cleanupFunc := func(ctx context.Context) error {
		if err := filesApp.Close(ctx); err != nil {
			return errors.Wrap(err, "failed to close files app")
		}
		return nil
	}
	openDriveFS := func(ctx context.Context) error {
		if err := filesApp.OpenDrive()(ctx); err != nil {
			return errors.Wrap(err, "failed to open drive")
		}
		if err := filesApp.OpenPath("Files - Shared drives", "Shared drives", "tast input data")(ctx); err != nil {
			return errors.Wrap(err, "failed to open tast input data directory")
		}
		return nil
	}

	return filesApp, openDriveFS, cleanupFunc, nil
}

func launchFilesAppWithFormattedUsb(ctx context.Context, tconn *chrome.TestConn) (filesApp *filesapp.FilesApp, openTestedFileSystem, cancel func(ctx context.Context) error, err error) {
	cleanupCtx := ctx
	ctx, ctxCancel := ctxutil.Shorten(ctx, 10*time.Second)
	defer ctxCancel()

	// Open the Files app to cleanup USB devices. Closed at relaunch or Chrome reset.
	filesApp, err = filesapp.Launch(ctx, tconn)
	if err != nil {
		return nil, nil, nil, errors.Wrap(err, "failed to launch the Files App")
	}

	// Eject all USB devices if some are still around.
	if err := filesApp.EjectAll()(ctx); err != nil {
		return nil, nil, nil, errors.Wrap(err, "failed to eject")
	}

	// Create the virtual USB device.
	if err := setupVirtualUSBDevice(ctx); err != nil {
		return nil, nil, nil, errors.Wrap(err, "failed to setup virtual USB device")
	}

	success := false

	cleanupFunc := func(ctx context.Context) error {
		defer cleanupVirtualUSBDevice(ctx)

		// Reserve budget for cleanupVirtualUSBDevice so best-effort UI cleanup
		// cannot starve kernel module teardown.
		uiCleanupCtx, uiCancel := ctxutil.Shorten(ctx, 3*time.Second)
		defer uiCancel()

		// The cleanup is best-effort and uses a fresh FilesApp instance
		// to avoid acting on a stale or closed window from the main test logic.
		fa, err := filesapp.Launch(uiCleanupCtx, tconn)
		if err != nil {
			testing.ContextLog(ctx, "Failed to launch FilesApp for cleanup, skipping UI cleanup: ", err)
			return nil
		}
		defer fa.Close(uiCleanupCtx)

		ejectCtx, ejectCancel := context.WithTimeout(uiCleanupCtx, 10*time.Second)
		defer ejectCancel()
		if err := fa.EjectAll()(ejectCtx); err != nil {
			testing.ContextLog(ctx, "Failed to eject disks during cleanup: ", err)
		}
		return nil
	}
	defer func(ctx context.Context) {
		if !success {
			cleanupFunc(ctx)
		}
	}(cleanupCtx)

	if err := filesApp.WithTimeout(30 * time.Second).OpenUSBDrive()(ctx); err != nil {
		return nil, nil, nil, errors.Wrap(err, "failed to open unformatted USB drive")
	}
	if err := filesApp.FormatDevice()(ctx); err != nil {
		return nil, nil, nil, errors.Wrap(err, "failed to format USB drive")
	}
	testing.ContextLog(ctx, "USB drive is formatted")

	success = true

	filesAppOpenUSB := func(ctx context.Context) error {
		if err := filesApp.OpenUSBDriveWithName(usbVolumeLabel)(ctx); err != nil {
			return errors.Wrap(err, "failed to open formatted USB drive")
		}
		return nil
	}

	return filesApp, filesAppOpenUSB, cleanupFunc, nil
}

// Constants to create a virtual USB drive.
const (
	usbVID          = "dddd"
	usbPID          = "ffff"
	usbManufacturer = "Tast"
	usbProduct      = "VirtualTestUSBDrive"
	usbSerialNumber = "12345"
	usbVolumeLabel  = "UNTITLED"
)

// setupVirtualUSBDevice creates a virtual USB drive.
func setupVirtualUSBDevice(ctx context.Context) error {
	// The file could be absent, so ignoring IsNotExist errors.
	if err := os.Remove("/tmp/backing_file"); err != nil && !os.IsNotExist(err) {
		return errors.Wrap(err, "error when trying to remove /tmp/backing_file")
	}

	if err := testexec.CommandContext(ctx, "modprobe",
		"dummy_hcd").Run(testexec.DumpLogOnError); err != nil {
		return errors.Wrap(err, "fail to load dummy_hcd module")
	}

	if err := testexec.CommandContext(ctx, "dd", "bs=1024", "count=64", "if=/dev/zero",
		"of=/tmp/backing_file").Run(testexec.DumpLogOnError); err != nil {
		return errors.Wrap(err, "fail to create temporary backing_file")
	}

	if err := testexec.CommandContext(ctx, "modprobe", "g_mass_storage",
		"file=/tmp/backing_file", "idVendor=0x"+usbVID, "idProduct=0x"+usbPID,
		"iManufacturer="+usbManufacturer, "iProduct="+usbProduct,
		"iSerialNumber="+usbSerialNumber).Run(testexec.DumpLogOnError); err != nil {
		return errors.Wrap(err, "fail to create virtual USB storage")
	}

	return nil
}

// cleanupVirtualUSBDevice removes previously created virtual USB drive and the backing file.
func cleanupVirtualUSBDevice(ctx context.Context) error {
	if err := testexec.CommandContext(ctx, "modprobe", "g_mass_storage", "-r").Run(testexec.DumpLogOnError); err != nil {
		testing.ContextLog(ctx, "Failed to remove g_mass_storage module: ", err)
	}
	if err := testexec.CommandContext(ctx, "modprobe", "dummy_hcd", "-r").Run(testexec.DumpLogOnError); err != nil {
		testing.ContextLog(ctx, "Failed to remove dummy_hcd module: ", err)
	}

	// The file could be absent, so ignoring IsNotExist errors.
	if err := os.Remove("/tmp/backing_file"); err != nil && !os.IsNotExist(err) {
		return errors.Wrap(err, "error when trying to remove /tmp/backing_file")
	}
	return nil
}
