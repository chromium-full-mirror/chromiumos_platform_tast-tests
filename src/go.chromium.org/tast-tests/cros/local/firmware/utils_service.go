// Copyright 2019 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package firmware

import (
	"context"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/golang/protobuf/ptypes/empty"
	"google.golang.org/grpc"

	"go.chromium.org/tast-tests/cros/common/firmware/usb"
	"go.chromium.org/tast-tests/cros/common/testexec"
	"go.chromium.org/tast-tests/cros/local/chrome"
	"go.chromium.org/tast-tests/cros/local/chrome/ash"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/faillog"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/nodewith"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/role"
	"go.chromium.org/tast-tests/cros/local/common"
	"go.chromium.org/tast-tests/cros/local/crosconfig"
	"go.chromium.org/tast-tests/cros/local/input"
	fwpb "go.chromium.org/tast-tests/cros/services/cros/firmware"
	"go.chromium.org/tast/core/errors"
	"go.chromium.org/tast/core/testing"
)

func init() {
	testing.AddService(&testing.Service{
		Register: func(srv *grpc.Server, s *testing.ServiceState) {
			fwpb.RegisterUtilsServiceServer(srv, &UtilsService{
				s:            s,
				sharedObject: common.SharedObjectsForServiceSingleton,
			})
		},
	})
}

// UtilsService implements tast.cros.firmware.UtilsService.
type UtilsService struct {
	s            *testing.ServiceState
	cr           *chrome.Chrome
	sharedObject *common.SharedObjectsForService
}

// FindPhysicalKeyboard finds the physical keyboard path.
func (us *UtilsService) FindPhysicalKeyboard(ctx context.Context, req *empty.Empty) (*fwpb.InputDevicePath, error) {
	foundKB, path, err := input.FindPhysicalKeyboard(ctx)
	if err != nil {
		return nil, err
	} else if !foundKB {
		return nil, errors.New("no physical keyboard found")
	} else {
		return &fwpb.InputDevicePath{Path: path}, nil
	}
}

// FindPowerKeyDevice finds the power key device.
func (us *UtilsService) FindPowerKeyDevice(ctx context.Context, req *empty.Empty) (*fwpb.InputDevicePath, error) {
	foundPowerKey, path, err := input.FindPowerKeyDevice(ctx)
	if err != nil {
		return nil, err
	} else if !foundPowerKey {
		return nil, errors.New("no input device for power key found")
	} else {
		return &fwpb.InputDevicePath{Path: path}, nil
	}
}

// NewChrome starts a new Chrome session and logs in as a test user.
func (us *UtilsService) NewChrome(ctx context.Context, req *empty.Empty) (*empty.Empty, error) {
	if us.cr != nil {
		return nil, errors.New("Chrome already available")
	}

	cr, err := chrome.New(ctx)
	if err != nil {
		return nil, err
	}
	us.cr = cr
	return &empty.Empty{}, nil
}

// CloseChrome closes a Chrome session and cleans up the resources obtained by NewChrome.
func (us *UtilsService) CloseChrome(ctx context.Context, req *empty.Empty) (*empty.Empty, error) {
	if us.cr == nil {
		return nil, errors.New("Chrome not available")
	}
	err := us.cr.Close(ctx)
	us.cr = nil
	return &empty.Empty{}, err
}

// ReuseChrome reuses the existing Chrome session if there's already one.
func (us *UtilsService) ReuseChrome(ctx context.Context, req *empty.Empty) (*empty.Empty, error) {
	if us.cr != nil {
		testing.ContextLog(ctx, "Chrome already available")
		return &empty.Empty{}, nil
	}

	// First, look up the shared Chrome instance set by CheckVirtualKeyboardService (or other services).
	// Otherwise, reuse the one created by NewChrome in this service with the same options.
	us.sharedObject.ChromeMutex.Lock()
	defer us.sharedObject.ChromeMutex.Unlock()
	if us.sharedObject.Chrome != nil {
		us.cr = us.sharedObject.Chrome
	} else {
		cr, err := chrome.New(ctx, chrome.TryReuseSession())
		if err != nil {
			return nil, err
		}
		us.cr = cr
	}
	return &empty.Empty{}, nil
}

// EvalTabletMode evaluates tablet mode status.
func (us *UtilsService) EvalTabletMode(ctx context.Context, req *empty.Empty) (*fwpb.EvalTabletModeResponse, error) {
	if us.cr == nil {
		return nil, errors.New("Chrome not available")
	}
	tconn, err := us.cr.TestAPIConn(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "creating test API connection failed")
	}
	// Check if tablet mode is enabled on DUT.
	tabletModeEnabled, err := ash.TabletModeEnabled(ctx, tconn)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get tablet mode enabled status")
	}
	return &fwpb.EvalTabletModeResponse{TabletModeEnabled: tabletModeEnabled}, nil
}

// FindSingleNode finds the specific UI node based on the passed in element.
func (us *UtilsService) FindSingleNode(ctx context.Context, req *fwpb.NodeElement) (*empty.Empty, error) {
	if us.cr == nil {
		return nil, errors.New("missing chrome instance")
	}

	tconn, err := us.cr.TestAPIConn(ctx)
	if err != nil {
		return nil, err
	}

	uiauto := uiauto.New(tconn)
	uiNode := nodewith.Name(req.Name).First()

	if err := uiauto.WithTimeout(10 * time.Second).WaitUntilExists(uiNode)(ctx); err != nil {
		if err := saveLogsOnError(ctx, us, func() bool { return true }); err != nil {
			return nil, errors.Wrapf(err, "could not save logs when node %q not found", req.Name)
		}
		return nil, errors.Wrapf(err, "could not find node: %s", req.Name)
	}

	return &empty.Empty{}, nil
}

func saveLogsOnError(ctx context.Context, us *UtilsService, hasError func() bool) error {
	tconn, err := us.cr.TestAPIConn(ctx)
	if err != nil {
		return err
	}

	outDir, ok := testing.ContextOutDir(ctx)
	if !ok {
		return errors.New("could not get the output directory")
	}
	faillog.DumpUITreeOnError(ctx, filepath.Join(outDir, "BaseECUpdate"), hasError, tconn)
	faillog.SaveScreenshotOnError(ctx, us.cr, filepath.Join(outDir, "BaseECUpdate"), hasError)
	return nil
}

// GetDetachableBaseValue retrieves the values of a few detachable-base attributes,
// such as product-id, usb-path, and vendor-id. The values are saved and returned
// in a list.
func (us *UtilsService) GetDetachableBaseValue(ctx context.Context, req *empty.Empty) (*fwpb.CrosConfigResponse, error) {
	paramsSlice := []string{"product-id", "vendor-id", "usb-path", "i2c-path"}

	crosCfgRes := fwpb.CrosConfigResponse{}

	for _, v := range paramsSlice {
		value, err := crosconfig.Get(ctx, "/detachable-base", v)
		if err != nil {
			value = ""
		}
		switch v {
		case "product-id":
			crosCfgRes.ProductId = value
		case "vendor-id":
			crosCfgRes.VendorId = value
		case "usb-path":
			crosCfgRes.UsbPath = value
		case "i2c-path":
			crosCfgRes.I2CPath = value
		}
	}
	return &crosCfgRes, nil
}

// PerformSpeedometerTest runs the speedometer test on one external website, and returns the result value.
func (us *UtilsService) PerformSpeedometerTest(ctx context.Context, req *empty.Empty) (*fwpb.SpeedometerResponse, error) {
	// Verify we have logged in.
	if us.cr == nil {
		return nil, errors.New("Chrome not available")
	}

	// Open the Speedometer website.
	conn, err := us.cr.NewConn(ctx, "https://browserbench.org/Speedometer2.0/")
	if err != nil {
		return nil, errors.Wrap(err, "failed to open Speedometer website")
	}
	defer conn.Close()

	// Connect to Test API to use it with the UI library.
	tconn, err := us.cr.TestAPIConn(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create test API connection")
	}

	// Find and click on the 'Start Test' button.
	uia := uiauto.New(tconn)
	startButton := nodewith.Name("Start Test").Role(role.Button).Onscreen()
	if err := uiauto.Combine("Click Start Test",
		uia.WaitUntilExists(startButton),
		uia.LeftClick(startButton),
	)(ctx); err != nil {
		return nil, errors.Wrap(err, "failed to find and click the start button")
	}

	// Wait for the result to appear.
	title := nodewith.Name("Runs / Minute").Role(role.Heading).Onscreen()
	if err := uia.WithTimeout(10 * time.Minute).WaitUntilExists(title)(ctx); err != nil {
		return nil, errors.Wrap(err, "failed to find the title for speedometer test result value")
	}

	// Get the result from speedometer test.
	result := nodewith.NameRegex(regexp.MustCompile(`^[0-9]+[.]?[0-9]*$`)).Role(role.InlineTextBox).First()
	resultInfo, err := uia.Info(ctx, result)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get the result value")
	}

	return &fwpb.SpeedometerResponse{Result: resultInfo.Name}, err
}

// CheckCrosConfigProperty runs 'cros_config' and checks the value for a given
// hardware property.
func (us *UtilsService) CheckCrosConfigProperty(ctx context.Context, req *fwpb.CheckCrosConfigRequest) (*fwpb.CheckCrosConfigResponse, error) {
	out, err := crosconfig.Get(ctx, req.CrosConfigPath, req.CrosConfigProperty)
	if err != nil && !crosconfig.IsNotFound(err) {
		return nil, err
	}
	return &fwpb.CheckCrosConfigResponse{CrosConfigPropertyValue: out}, nil
}

type devserverStatus struct {
	url string
	err error
}

type localRunner struct{}

func (lr *localRunner) RunCommand(ctx context.Context, asRoot bool, name string, args ...string) error {
	return testexec.CommandContext(ctx, name, args...).Run(testexec.DumpLogOnError)
}

func (lr *localRunner) RunCommandQuiet(ctx context.Context, asRoot bool, name string, args ...string) error {
	return testexec.CommandContext(ctx, name, args...).Run()
}

func (lr *localRunner) OutputCommand(ctx context.Context, asRoot bool, name string, args ...string) ([]byte, error) {
	return testexec.CommandContext(ctx, name, args...).Output(testexec.DumpLogOnError)
}

func findDevServer(ctx context.Context, devservers []string) (string, error) {
	ch := make(chan devserverStatus, len(devservers))
	cl := &http.Client{
		Transport: &http.Transport{
			MaxIdleConnsPerHost: 10,
			Proxy:               http.ProxyFromEnvironment,
		},
	}

	for _, dsURL := range devservers {
		go func(dsURL string) {
			req, err := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("%s/check_health", dsURL), nil)
			if err != nil {
				ch <- devserverStatus{dsURL, err}
				return
			}
			res, err := cl.Do(req)
			if err != nil {
				ch <- devserverStatus{dsURL, err}
				return
			}
			res.Body.Close()
			if res.StatusCode == http.StatusOK {
				ch <- devserverStatus{dsURL, nil}
			}
		}(dsURL)
	}
	for range devservers {
		s := <-ch
		if s.err != nil {
			testing.ContextLogf(ctx, "Devserver %s not healthy:%v", s.url, s.err)
			continue
		}
		return s.url, nil
	}
	return "", errors.New("no healthy devservers")
}

// FlashUSBDrive flashes a test image on a usb drive.
// - Find the USB device in /dev/sd*, make sure it is removable by reading /sys/block/sdX/removable
// - Find a healthy devserver
// - Stage the OS image
// - Extract the OS image and write it to /dev/sdX
// - sync /dev/sdX
// - blockdev --rereadpt /dev/sdX
func (us *UtilsService) FlashUSBDrive(ctx context.Context, req *fwpb.FlashUSBDriveRequest) (*empty.Empty, error) {
	artifactsURL := strings.TrimSuffix(req.GetGsPath(), "/")

	files, err := os.ReadDir("/dev")
	if err != nil {
		return nil, errors.Wrap(err, "failed to read /dev")
	}

	usbDevice := ""
	for _, file := range files {
		if strings.HasPrefix(file.Name(), "sd") && len(file.Name()) == 3 {
			testing.ContextLogf(ctx, "Found usb drive: /dev/%s", file.Name())
			removeable := fmt.Sprintf("/sys/block/%s/removable", file.Name())
			f, err := os.Open(removeable)
			if err != nil {
				return nil, errors.Wrapf(err, "failed to open %s", removeable)
			}
			buf := make([]byte, 1)
			c, err := f.Read(buf)
			if err != nil {
				return nil, errors.Wrapf(err, "failed to read %s", removeable)
			}
			if c == 1 && buf[0] == '1' {
				usbDevice = fmt.Sprintf("/dev/%s", file.Name())
				break
			}
		}
	}
	usbRelease, _, err := usb.ValidateUSBImage(ctx, usbDevice, "/media/usbkey", &localRunner{})
	if err != nil {
		return nil, errors.Wrapf(err, "failed to verify %s", usbDevice)
	}
	if usbRelease != "" && strings.HasSuffix(artifactsURL, usbRelease) {
		testing.ContextLogf(ctx, "USB drive version is already correct %s", usbRelease)
		return &empty.Empty{}, nil
	}

	devserverURL, err := findDevServer(ctx, req.GetDevserver())
	if err != nil {
		return nil, errors.Wrap(err, "failed to find devserver")
	}

	cl := &http.Client{
		Transport: &http.Transport{
			MaxIdleConnsPerHost: 10,
			Proxy:               http.ProxyFromEnvironment,
		},
	}
	stagingURL := fmt.Sprintf("%s/stage?archive_url=%s&files=chromiumos_test_image.tar.xz", devserverURL, artifactsURL)
	testing.ContextLogf(ctx, "Staging image %q", stagingURL)
	httpReq, err := http.NewRequestWithContext(ctx, "GET", stagingURL, nil)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to stage file at %q", stagingURL)
	}
	res, err := cl.Do(httpReq)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to stage file at %q", stagingURL)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, errors.Errorf("failed to stage file at %q: %v", stagingURL, res.StatusCode)
	}
	testImageURL := fmt.Sprintf("%s/extract/%s/chromiumos_test_image.tar.xz?file=chromiumos_test_image.bin", devserverURL, strings.TrimPrefix(artifactsURL, "gs://"))
	if err := func() (retErr error) {
		defer func() {
			testing.ContextLogf(ctx, "Syncing %s", usbDevice)
			if err := testexec.CommandContext(ctx, "sync", usbDevice).Run(testexec.DumpLogOnError); err != nil {
				retErr = errors.Join(retErr, err)
			}
			if err := testexec.CommandContext(ctx, "blockdev", "--rereadpt", usbDevice).Run(testexec.DumpLogOnError); err != nil {
				retErr = errors.Join(retErr, err)
			}
		}()
		testing.ContextLogf(ctx, "Flashing test OS image to USB from %q", testImageURL)
		httpReq, err = http.NewRequestWithContext(ctx, "GET", testImageURL, nil)
		if err != nil {
			return err
		}
		res, err = cl.Do(httpReq)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return err
		}
		outF, err := os.OpenFile(usbDevice, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		defer outF.Close()

		bytes, err := io.Copy(outF, res.Body)
		if err != nil {
			return err
		}
		if res.ContentLength >= 0 && bytes != res.ContentLength {
			return errors.Errorf("failed to write all data, got %d, want %d", bytes, res.ContentLength)
		}
		return nil
	}(); err != nil {
		return nil, errors.Wrapf(err, "failed to download %q", testImageURL)
	}

	// ensure that image was successfully flashed by reading back OS version
	usbRelease, _, err = usb.ValidateUSBImage(ctx, usbDevice, "/media/usbkey", &localRunner{})
	if err != nil {
		return nil, errors.Wrapf(err, "failed to verify %s", usbDevice)
	}
	if usbRelease != "" && strings.HasSuffix(artifactsURL, usbRelease) {
		testing.ContextLogf(ctx, "Successfully flashed %q from %q", usbDevice, testImageURL)
		return &empty.Empty{}, nil
	}
	return nil, errors.Errorf("wrong version on %s after flashing, got %s, want %s", usbDevice, usbRelease, artifactsURL)
}

type imageCandidate struct {
	GSURL     string
	Filenames []string
}

const firmwareImageArchivePrefix = "gs://firmware-image-archive/"

// A url like gs://chromeos-image-archive/firmware-brya-14505.B-branch/R100-14505.832.0-1-8730368903603296945/brya/firmware_from_source.tar.bz2
// becomes gs://firmware-image-archive/brya/firmware-brya-14505.B/14505.832.0/omnigul.14505.832.0.tar.bz2
var legacyURLWithDirRE = regexp.MustCompile(`^gs://(?:chromeos|firmware)-image-archive/(?:([^/]+)/)?(firmware-[^/]*?)(?:-branch(?:-firmware)?)?/(?:R\d+-)?(\d+\.\d+\.\d+)[-\d]*/(?:([^/]+)/)?firmware_from_source\.tar\.bz2$`)

// A url like gs://chromeos-image-archive/firmware-brya-14505.B-branch/R100-14505.832.0-1-8730368903603296945/brya/firmware_from_source.tar.bz2
// becomes gs://firmware-image-archive/firmware-brya-14505.B/14505.832.0/omnigul.14505.832.0.tar.bz2
var legacyURLRE = regexp.MustCompile(`^gs://(?:chromeos|firmware)-image-archive/(?:([^/]+)/)?(firmware-[^/]*?)(?:-branch(?:-firmware)?)?/(?:R\d+-)?(\d+\.\d+\.\d+)[-\d]*/.*`)

// A url like gs://firmware-image-archive/firmware-ec-R135-16209.5.B/16209.5.25/ or gs://chromeos-image-archive/firmware-zephyr-postsubmit/R136-16217.0.0-108800-8720748254242768705/
// with a trailing slash needs the version number extracted so we can append the single target tar file.
var versionedDirRE = regexp.MustCompile(`^(gs://.*)/((?:R\d+-)?(\d+\.\d+\.\d+)[-\d]*)/$`)

// boardBranchRE extracts the board name from a per-board firmware branch such as
// "firmware-corsola-15194.B", "firmware-android-nissa-15217.B", or
// "firmware-nissa-target-nissa-15217.B".
var boardBranchRE = regexp.MustCompile(`^firmware-(?:android-)?([a-z0-9_]+)(?:-target-[^-]+)?-\d+`)

// legacyECBaseboards maps legacy CROS-EC boards whose EC build.mk sets
// BASEBOARD to the baseboard directory where older branches uploaded artifacts.
var legacyECBaseboards = map[string]string{
	"constitution": "brask",
	"icarus":       "kukui",
	"jacuzzi":      "kukui",
	"puff":         "hatch",
	"strongbad":    "trogdor",
}

// The legacy builder (i.e. firmware-brya-14505.B) creates files using the coreboot name
// gs://firmware-image-archive/firmware-brya-14505.B/14505.846.0/omnigul.14505.846.0.tar.bz2
// gs://firmware-image-archive/firmware-brya-14505.B/14505.846.0/omnigul.EC.14505.846.0.tar.bz2

var titleCaseRe = regexp.MustCompile(`[a-zA-Z]+`)

// titleCase converts string to capitalize every word, using the same weird rules as python's titlecase() function.
// I.e. wonka's_chocolate becomes Wonka'S_Chocolate.
func titleCase(s string) string {
	idxs := titleCaseRe.FindAllStringIndex(s, -1)
	fixed := []rune(s)
	for _, r := range idxs {
		fixed[r[0]] = unicode.ToUpper(fixed[r[0]])
	}
	return string(fixed)
}

func normalizeFirmwareBranch(branch string) string {
	branch = strings.TrimSuffix(branch, "-branch-firmware")
	branch = strings.TrimSuffix(branch, "-branch")
	return branch
}

func extractBoardFromBranch(branch string) string {
	m := boardBranchRE.FindStringSubmatch(branch)
	if m == nil {
		return ""
	}
	switch m[1] {
	case "ec", "ap", "android", "zephyr", "ish":
		return ""
	default:
		return m[1]
	}
}

func appendUniqueString(dst []string, s string) []string {
	if s == "" || slices.Contains(dst, s) {
		return dst
	}
	return append(dst, s)
}

func isPostsubmitArchiveDir(dir string) bool {
	return strings.Contains(dir, "-postsubmit/") || strings.Contains(dir, "-postsubmit-")
}

func supportsLegacyBCSArchive(dir string) bool {
	return !strings.Contains(dir, "/firmware-R") &&
		!strings.Contains(dir, "/firmware-ap-R") &&
		!strings.Contains(dir, "/firmware-ec-R") &&
		!strings.Contains(dir, "/firmware-ec-legacy-R") &&
		!strings.Contains(dir, "/firmware-android-R") &&
		!strings.Contains(dir, "/firmware-zephyr-") &&
		!isPostsubmitArchiveDir(dir)
}

func supportsUnversionedECArchive(dir string) bool {
	return strings.Contains(dir, "/firmware-ec-R") && !isPostsubmitArchiveDir(dir)
}

// firmwareArchiveDirCandidates expands a versioned directory prefix (such as
// "gs://firmware-image-archive/firmware-nissa-15217.B") and version directory
// (verDir, with normalized shortVer) into ordered, deduplicated full directory
// prefixes including the version segment:
//   - allDirs: every directory to search for standard versioned .tar.bz2 archives.
//   - primaryDirs: directories on non-alternated branches (used for legacy BCS
//     .tbz2 and unversioned .EC.tar.bz2 filenames).
//
// For gs://firmware-image-archive/ URLs, canonical
// {board}/{normalized_branch}/{shortVer} directories are ordered before
// unprefixed legacy fallbacks (b/594867851).
func firmwareArchiveDirCandidates(dirPrefix, verDir, shortVer string, isEC bool, hintBoards ...string) (allDirs, primaryDirs []string) {
	rawFull := dirPrefix + "/" + verDir
	rest, isFIA := strings.CutPrefix(dirPrefix, firmwareImageArchivePrefix)
	if !isFIA {
		allDirs = appendUniqueString(allDirs, rawFull)
		primaryDirs = appendUniqueString(primaryDirs, rawFull)
		if isEC {
			if strings.Contains(dirPrefix, "firmware-ec-R") {
				allDirs = appendUniqueString(allDirs, strings.Replace(dirPrefix, "firmware-ec-R", "firmware-ec-legacy-R", 1)+"/"+verDir)
			} else if strings.Contains(dirPrefix, "firmware-ec-legacy-R") {
				allDirs = appendUniqueString(allDirs, strings.Replace(dirPrefix, "firmware-ec-legacy-R", "firmware-ec-R", 1)+"/"+verDir)
			}
		}
		return allDirs, primaryDirs
	}

	parts := strings.Split(rest, "/")
	var prefixBoard, rawBranch string
	switch len(parts) {
	case 1:
		rawBranch = parts[0]
	case 2:
		prefixBoard = parts[0]
		rawBranch = parts[1]
	default:
		return []string{rawFull}, []string{rawFull}
	}
	if !strings.HasPrefix(rawBranch, "firmware-") {
		return []string{rawFull}, []string{rawFull}
	}

	branch := normalizeFirmwareBranch(rawBranch)
	type branchSpec struct {
		name      string
		isPrimary bool
	}
	var branches []branchSpec
	addBranch := func(name string, isPrimary bool) {
		if name == "" {
			return
		}
		for i := range branches {
			if branches[i].name == name {
				if isPrimary {
					branches[i].isPrimary = true
				}
				return
			}
		}
		branches = append(branches, branchSpec{name: name, isPrimary: isPrimary})
	}

	addBranch(branch, true)
	if isEC {
		if strings.HasPrefix(branch, "firmware-ec-R") {
			addBranch(strings.Replace(branch, "firmware-ec-R", "firmware-ec-legacy-R", 1), false)
		} else if strings.HasPrefix(branch, "firmware-ec-legacy-R") {
			addBranch(strings.Replace(branch, "firmware-ec-legacy-R", "firmware-ec-R", 1), false)
		}
	} else if idx := strings.Index(branch, "-target-"); idx != -1 {
		if lastHyphen := strings.LastIndex(branch, "-"); lastHyphen >= idx+len("-target-") {
			addBranch(branch[:idx]+branch[lastHyphen:], true)
		}
	}

	var allHintBoards []string
	allHintBoards = appendUniqueString(allHintBoards, prefixBoard)
	for _, b := range hintBoards {
		allHintBoards = appendUniqueString(allHintBoards, b)
	}
	hasLegacyBaseboard := false
	for _, b := range allHintBoards {
		baseboard, ok := legacyECBaseboards[b]
		if !ok {
			continue
		}
		hasLegacyBaseboard = true
		if strings.Contains(branch, fmt.Sprintf("firmware-%s-", baseboard)) {
			addBranch(strings.Replace(branch, fmt.Sprintf("firmware-%s-", baseboard), fmt.Sprintf("firmware-%s-", b), 1), true)
		}
		if strings.Contains(branch, fmt.Sprintf("firmware-%s-", b)) {
			addBranch(strings.Replace(branch, fmt.Sprintf("firmware-%s-", b), fmt.Sprintf("firmware-%s-", baseboard), 1), true)
		}
	}

	boardsForBranch := func(br string) []string {
		var boards []string
		for _, b := range allHintBoards {
			boards = appendUniqueString(boards, b)
		}
		boards = appendUniqueString(boards, extractBoardFromBranch(br))
		if isEC && strings.HasPrefix(br, "firmware-ec-") {
			for _, b := range allHintBoards {
				if baseboard, ok := legacyECBaseboards[b]; ok {
					boards = appendUniqueString(boards, baseboard)
				}
			}
		}
		return boards
	}

	if isEC && strings.HasPrefix(branch, "firmware-ec-") {
		for i, b := range boardsForBranch(branch) {
			for _, br := range branches {
				if strings.HasPrefix(br.name, "firmware-ec-R") && i > 0 && hasLegacyBaseboard {
					continue
				}
				dir := firmwareImageArchivePrefix + b + "/" + br.name + "/" + shortVer
				allDirs = appendUniqueString(allDirs, dir)
				if br.isPrimary {
					primaryDirs = appendUniqueString(primaryDirs, dir)
				}
			}
		}
	} else {
		for _, br := range branches {
			for _, b := range boardsForBranch(br.name) {
				dir := firmwareImageArchivePrefix + b + "/" + br.name + "/" + shortVer
				allDirs = appendUniqueString(allDirs, dir)
				if br.isPrimary {
					primaryDirs = appendUniqueString(primaryDirs, dir)
				}
			}
		}
	}

	if prefixBoard == "" {
		for _, br := range branches {
			if strings.Contains(br.name, "-target-") && len(allDirs) > 0 {
				continue
			}
			dir := firmwareImageArchivePrefix + br.name + "/" + shortVer
			allDirs = appendUniqueString(allDirs, dir)
			if br.isPrimary {
				primaryDirs = appendUniqueString(primaryDirs, dir)
			}
		}
	} else if isEC && strings.HasPrefix(branch, "firmware-ec-") {
		legacyBranch := strings.Replace(branch, "firmware-ec-R", "firmware-ec-legacy-R", 1)
		allDirs = appendUniqueString(allDirs, firmwareImageArchivePrefix+legacyBranch+"/"+shortVer)
	}

	return allDirs, primaryDirs
}

// getAPCandidateURLs returns a list of urls and files to extract. Try them in order.
func getAPCandidateURLs(ctx context.Context, gsPath, board, model string, buildTargets *fwpb.FirmwareBuildTargetsResponse) ([]imageCandidate, error) {
	var candidates []imageCandidate
	corebootName := buildTargets.GetCorebootName()
	apFilenames := []string{fmt.Sprintf("image-%v.bin", corebootName), "image.bin"}

	// If the url matches versionedDirRE, try the single target tarfile, but don't fallback to the other patterns.
	if m := versionedDirRE.FindStringSubmatch(gsPath); m != nil {
		if corebootName == "" {
			return candidates, nil
		}
		allDirs, primaryDirs := firmwareArchiveDirCandidates(m[1], m[2], m[3], false, board)
		for _, dir := range allDirs {
			candidates = append(candidates, imageCandidate{
				GSURL:     fmt.Sprintf("%[1]s/%[3]s.%[2]s.tar.bz2", dir, m[3], corebootName),
				Filenames: apFilenames,
			})
		}
		capitalCorebootName := titleCase(corebootName)
		for _, dir := range primaryDirs {
			if !supportsLegacyBCSArchive(dir) {
				continue
			}
			candidates = append(candidates, imageCandidate{
				GSURL:     fmt.Sprintf("%[1]s/%[3]s.%[2]s.tbz2", dir, m[3], capitalCorebootName),
				Filenames: apFilenames,
			})
		}
		return candidates, nil
	}
	// If the url matches legacyURLWithDirRE/legacyURLRE, and we have a coreboot name, try the single target tarfile.
	if corebootName != "" {
		var prefixBoard, branch, ver, urlBoard string
		if m := legacyURLWithDirRE.FindStringSubmatch(gsPath); m != nil {
			prefixBoard, branch, ver, urlBoard = m[1], m[2], m[3], m[4]
		} else if m := legacyURLRE.FindStringSubmatch(gsPath); m != nil {
			prefixBoard, branch, ver = m[1], m[2], m[3]
		}
		if branch != "" {
			allDirs, primaryDirs := firmwareArchiveDirCandidates(firmwareImageArchivePrefix+branch, ver, ver, false, urlBoard, prefixBoard, board)
			for _, dir := range allDirs {
				candidates = append(candidates, imageCandidate{
					GSURL:     fmt.Sprintf("%[1]s/%[3]s.%[2]s.tar.bz2", dir, ver, corebootName),
					Filenames: apFilenames,
				})
			}
			capitalCorebootName := titleCase(corebootName)
			for _, dir := range primaryDirs {
				if !supportsLegacyBCSArchive(dir) {
					continue
				}
				candidates = append(candidates, imageCandidate{
					GSURL:     fmt.Sprintf("%[1]s/%[3]s.%[2]s.tbz2", dir, ver, capitalCorebootName),
					Filenames: apFilenames,
				})
			}
		}
	}
	// Then fallback to the giant tarball.
	var filenames []string
	if corebootName != "" {
		filenames = append(filenames, fmt.Sprintf("image-%v.bin", corebootName))
	}
	if len(model) > 0 {
		filenames = append(filenames, fmt.Sprintf("image-%v.bin", model))
	}
	if len(board) > 0 {
		filenames = append(filenames, fmt.Sprintf("image-%v.bin", board))
	}
	filenames = append(filenames, "image.bin")
	filenames = append(filenames, "bios.bin")
	candidates = append(candidates, imageCandidate{
		GSURL:     gsPath,
		Filenames: filenames,
	})
	return candidates, nil
}

// getECCandidateURLs returns a list of urls and files to extract. Try them in order.
func getECCandidateURLs(ctx context.Context, gsPath, board, model string, buildTargets *fwpb.FirmwareBuildTargetsResponse) ([]imageCandidate, error) {
	var candidates []imageCandidate

	if strings.Contains(gsPath, "/firmware-ap-R") {
		gsPath = strings.Replace(gsPath, "/firmware-ap-R", "/firmware-ec-R", 1)
	} else if strings.Contains(gsPath, "/firmware-android-R") {
		gsPath = strings.Replace(gsPath, "/firmware-android-R", "/firmware-ec-R", 1)
	}

	standaloneECName := buildTargets.GetStandaloneEcName()
	ecName := buildTargets.GetLegacyEcName()
	// The "standalone" builders that just build zephyr ECs use a different naming scheme.
	if strings.Contains(gsPath, "/firmware-ec-R") || strings.Contains(gsPath, "/firmware-R") || strings.Contains(gsPath, "/firmware-zephyr-") {
		ecName = standaloneECName
	}
	ecNameForDir := func(dir string) string {
		if strings.Contains(dir, "/firmware-ec-R") && standaloneECName != "" {
			return standaloneECName
		}
		return ecName
	}

	// If the url matches versionedDirRE, try the single target tarfile, but don't fallback to the other patterns.
	if m := versionedDirRE.FindStringSubmatch(gsPath); m != nil {
		if ecName == "" && standaloneECName == "" {
			return candidates, nil
		}
		allDirs, primaryDirs := firmwareArchiveDirCandidates(m[1], m[2], m[3], true, board)
		for _, dir := range allDirs {
			name := ecNameForDir(dir)
			if name == "" {
				continue
			}
			candidates = append(candidates, imageCandidate{
				GSURL:     fmt.Sprintf("%[1]s/%[3]s.EC.%[2]s.tar.bz2", dir, m[3], name),
				Filenames: []string{"ec.bin"},
			})
		}
		for _, dir := range primaryDirs {
			if !supportsLegacyBCSArchive(dir) {
				continue
			}
			name := ecNameForDir(dir)
			if name == "" {
				continue
			}
			candidates = append(candidates, imageCandidate{
				GSURL:     fmt.Sprintf("%[1]s/%[3]s_EC.%[2]s.tbz2", dir, m[3], titleCase(name)),
				Filenames: []string{"ec.bin"},
			})
		}
		// Some old builds have no version.
		for _, dir := range primaryDirs {
			if !supportsUnversionedECArchive(dir) {
				continue
			}
			name := ecNameForDir(dir)
			if name == "" {
				continue
			}
			candidates = append(candidates, imageCandidate{
				GSURL:     fmt.Sprintf("%[1]s/%[2]s.EC.tar.bz2", dir, name),
				Filenames: []string{"ec.bin"},
			})
		}
		return candidates, nil
	}
	// If the url matches legacyURLWithDirRE/legacyURLRE, and we have an EC name, try the single target tarfile.
	if ecName != "" || standaloneECName != "" {
		var prefixBoard, branch, ver, urlBoard string
		if m := legacyURLWithDirRE.FindStringSubmatch(gsPath); m != nil {
			prefixBoard, branch, ver, urlBoard = m[1], m[2], m[3], m[4]
		} else if m := legacyURLRE.FindStringSubmatch(gsPath); m != nil {
			prefixBoard, branch, ver = m[1], m[2], m[3]
		}
		if branch != "" {
			allDirs, primaryDirs := firmwareArchiveDirCandidates(firmwareImageArchivePrefix+branch, ver, ver, true, urlBoard, prefixBoard, board)
			for _, dir := range allDirs {
				name := ecNameForDir(dir)
				if name == "" {
					continue
				}
				candidates = append(candidates, imageCandidate{
					GSURL:     fmt.Sprintf("%[1]s/%[3]s.EC.%[2]s.tar.bz2", dir, ver, name),
					Filenames: []string{"ec.bin"},
				})
			}
			for _, dir := range primaryDirs {
				if !supportsLegacyBCSArchive(dir) {
					continue
				}
				name := ecNameForDir(dir)
				if name == "" {
					continue
				}
				candidates = append(candidates, imageCandidate{
					GSURL:     fmt.Sprintf("%[1]s/%[3]s_EC.%[2]s.tbz2", dir, ver, titleCase(name)),
					Filenames: []string{"ec.bin"},
				})
			}
		}
	}
	// Then fallback to the giant tarball.
	var filenames []string
	if ecName != "" {
		filenames = append(filenames, path.Join(ecName, "ec.bin"))
	}
	if len(model) > 0 {
		filenames = append(filenames, path.Join(model, "ec.bin"))
	}
	if len(board) > 0 {
		filenames = append(filenames, path.Join(board, "ec.bin"))
	}
	filenames = append(filenames, "ec.bin")
	candidates = append(candidates, imageCandidate{
		GSURL:     gsPath,
		Filenames: filenames,
	})
	return candidates, nil
}

// createStageURL returns the URL to stage a gsPath. Pass to curl on the DUT.
func createStageURL(ctx context.Context, gsPath string, cacheServer url.URL) (url.URL, error) {
	gsURL, err := url.Parse(gsPath)
	if err != nil {
		return url.URL{}, err
	}
	stagingURL := cacheServer
	stagingURL.Path = "/stage"
	v := url.Values{}
	v.Set("files", path.Base(gsURL.Path))
	gsURL.Path = path.Dir(gsURL.Path)
	v.Set("archive_url", gsURL.String())
	stagingURL.RawQuery = v.Encode()
	return stagingURL, nil
}

// createExtractURL returns the URL to extract a file from a gsPath. Pass to curl on the DUT.
func createExtractURL(ctx context.Context, gsPath, fileInArchive string, cacheServer url.URL) (url.URL, error) {
	gsPathURL, err := url.Parse(gsPath)
	if err != nil {
		return url.URL{}, errors.Wrapf(err, "failed to parse %q", gsPath)
	}
	extractURL := cacheServer
	extractURL.Path = fmt.Sprintf("/extract/%s%s", gsPathURL.Host, gsPathURL.Path)
	v := url.Values{}
	v.Set("file", fileInArchive)
	extractURL.RawQuery = v.Encode()
	return extractURL, nil
}

var curlErrorRE *regexp.Regexp = regexp.MustCompile(`The requested URL returned error: (\d+)`)

func stageFile(ctx context.Context, gsPath string, devserverURL *url.URL, cl *http.Client) (bool, error) {
	testing.ContextLogf(ctx, "Staging %q", gsPath)
	url, err := createStageURL(ctx, gsPath, *devserverURL)
	if err != nil {
		return false, errors.Wrapf(err, "failed to stage file at %q", url.String())
	}
	httpReq, err := http.NewRequestWithContext(ctx, "GET", url.String(), nil)
	if err != nil {
		return false, errors.Wrapf(err, "failed to stage file at %q", url.String())
	}
	res, err := cl.Do(httpReq)
	if err != nil {
		return false, errors.Wrapf(err, "failed to stage file at %q", url.String())
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		body, _ := io.ReadAll(res.Body)
		testing.ContextLogf(ctx, "not found at %q: %v %s", url.String(), res.StatusCode, html.UnescapeString(string(body)))
		return false, nil
	}
	if res.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(res.Body)
		return false, errors.Errorf("failed to stage file at %q: %v %s", url.String(), res.StatusCode, html.UnescapeString(string(body)))
	}

	testing.ContextLogf(ctx, "Stage of %q success", gsPath)
	return true, nil
}

var extractRetryDelay = time.Second

// extractFile calls the cache server to extract a file to the DUT, and retries on 5xx http errors.
// Returns false, nil on 404 errors. Returns an error on all other errors.
func extractFile(ctx context.Context, destPath, filename, gsPath string, devserverURL *url.URL, cl *http.Client) (bool, error) {
	testing.ContextLogf(ctx, "Trying %q", filename)
	url, err := createExtractURL(ctx, gsPath, filename, *devserverURL)
	if err != nil {
		return false, errors.Wrapf(err, "no url for %q", filename)
	}
	var lastError error
	lastError = errors.New("this will never happen")
	for i := 0; i < 5; i++ {
		ok, retryable, err := func() (ok, retryable bool, retErr error) {
			httpReq, err := http.NewRequestWithContext(ctx, "GET", url.String(), nil)
			if err != nil {
				return false, false, errors.Wrapf(err, "failed to extract file at %q", url.String())
			}
			res, err := cl.Do(httpReq)
			if err != nil {
				return false, false, errors.Wrapf(err, "failed to extract file at %q", url.String())
			}
			defer res.Body.Close()
			if res.StatusCode == http.StatusNotFound {
				body, _ := io.ReadAll(res.Body)
				testing.ContextLogf(ctx, "not found at %q: %v %s", url.String(), res.StatusCode, html.UnescapeString(string(body)))
				return false, false, nil
			}
			if res.StatusCode >= 500 && res.StatusCode < 600 {
				body, _ := io.ReadAll(res.Body)
				return false, true, errors.Errorf("failed to extract file at %q: %v %s", url.String(), res.StatusCode, html.UnescapeString(string(body)))
			}
			if res.StatusCode != http.StatusOK {
				body, _ := io.ReadAll(res.Body)
				return false, false, errors.Errorf("failed to extract file at %q: %v %s", url.String(), res.StatusCode, html.UnescapeString(string(body)))
			}
			outFile, err := os.OpenFile(destPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0644)
			if err != nil {
				return false, false, errors.Wrapf(err, "open %q", destPath)
			}
			defer func() {
				if closeErr := outFile.Close(); closeErr != nil {
					retErr = errors.Join(retErr, errors.Wrapf(closeErr, "close %q", destPath))
				}
				if retErr != nil {
					_ = os.Remove(destPath)
					ok = false
				}
			}()

			if _, err := io.Copy(outFile, res.Body); err != nil {
				return false, false, errors.Wrapf(err, "extract %q", filename)
			}
			return true, false, nil
		}()
		if retryable {
			lastError = err
			testing.ContextLog(ctx, "Retryable error: ", lastError)
			if i < 4 && extractRetryDelay > 0 {
				timer := time.NewTimer(extractRetryDelay)
				select {
				case <-ctx.Done():
					timer.Stop()
					return false, ctx.Err()
				case <-timer.C:
				}
			}
			continue
		}
		if err != nil {
			return false, err
		}
		if ok {
			testing.ContextLog(ctx, "Success: ", destPath)
		}
		return ok, nil
	}
	return false, lastError
}

// ExtractAPFirmwareImage downloads and extracts AP firmware images from devservers.
// This code matches the logic in infra/go/src/infra/cros/cmd/provision/cros-fw-provision/service/common.go:PickAndExtractMainImage
// TODO: Figure out how to share the code.
func (us *UtilsService) ExtractAPFirmwareImage(ctx context.Context, req *fwpb.ExtractFirmwareImageRequest) (*fwpb.ExtractFirmwareImageResponse, error) {
	retVal := &fwpb.ExtractFirmwareImageResponse{}
	devserver, err := findDevServer(ctx, req.GetPreferredDevserver())
	if err != nil {
		testing.ContextLog(ctx, "No working preferred devservers: ", err)
		devserver, err = findDevServer(ctx, req.GetBackupDevserver())
		if err != nil {
			return nil, errors.Wrap(err, "failed to find devserver")
		}
	}
	testing.ContextLogf(ctx, "Found a working devserver at %s", devserver)
	devserverURL, err := url.Parse(devserver)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to parse %q", devserver)
	}

	// Short circuit if we already downloaded the image
	_, err = os.Stat(req.Dest)
	if err == nil {
		testing.ContextLogf(ctx, "File already downloaded: %s", req.Dest)
		return retVal, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, errors.Wrap(err, "failed to check dest")
	}
	candidates, err := getAPCandidateURLs(ctx, req.Url, req.Board, req.Model, req.BuildTargets)
	if err != nil {
		return nil, errors.Wrap(err, "failed to calculate candidates")
	}
	cl := &http.Client{
		Transport: &http.Transport{
			MaxIdleConnsPerHost: 10,
			Proxy:               http.ProxyFromEnvironment,
		},
	}
	for _, candidate := range candidates {
		ok, err := stageFile(ctx, candidate.GSURL, devserverURL, cl)
		if err != nil {
			return nil, errors.Wrap(err, "failed to stage")
		}
		if !ok {
			continue
		}
		for _, filename := range candidate.Filenames {
			ok, err := extractFile(ctx, req.Dest, filename, candidate.GSURL, devserverURL, cl)
			if err != nil {
				return nil, errors.Wrap(err, "failed to extract")
			}
			if ok {
				return retVal, nil
			}
		}
	}
	return nil, errors.Errorf("could not find an AP image in any of: %v", candidates)
}

// ExtractECFirmwareImage downloads and extracts EC firmware images from devservers.
// This code matches the logic in infra/go/src/infra/cros/cmd/provision/cros-fw-provision/service/common.go:PickAndExtractECImage
// TODO: Figure out how to share the code.
func (us *UtilsService) ExtractECFirmwareImage(ctx context.Context, req *fwpb.ExtractFirmwareImageRequest) (*fwpb.ExtractFirmwareImageResponse, error) {
	retVal := &fwpb.ExtractFirmwareImageResponse{}
	devserver, err := findDevServer(ctx, req.GetPreferredDevserver())
	if err != nil {
		testing.ContextLog(ctx, "No working preferred devservers: ", err)
		devserver, err = findDevServer(ctx, req.GetBackupDevserver())
		if err != nil {
			return nil, errors.Wrap(err, "failed to find devserver")
		}
	}
	testing.ContextLogf(ctx, "Found a working devserver at %s", devserver)
	devserverURL, err := url.Parse(devserver)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to parse %q", devserver)
	}

	// Short circuit if we already downloaded the image
	_, err = os.Stat(req.Dest)
	if err == nil {
		testing.ContextLogf(ctx, "File already downloaded: %s", req.Dest)
		return retVal, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, errors.Wrap(err, "failed to check dest")
	}
	candidates, err := getECCandidateURLs(ctx, req.Url, req.Board, req.Model, req.BuildTargets)
	if err != nil {
		return nil, errors.Wrap(err, "failed to calculate candidates")
	}
	cl := &http.Client{
		Transport: &http.Transport{
			MaxIdleConnsPerHost: 10,
			Proxy:               http.ProxyFromEnvironment,
		},
	}
	for _, candidate := range candidates {
		ok, err := stageFile(ctx, candidate.GSURL, devserverURL, cl)
		if err != nil {
			return nil, errors.Wrap(err, "failed to stage")
		}
		if !ok {
			continue
		}
		for _, filename := range candidate.Filenames {
			ok, err := extractFile(ctx, req.Dest, filename, candidate.GSURL, devserverURL, cl)
			if err != nil {
				return nil, errors.Wrap(err, "failed to extract ec.bin")
			}
			if !ok {
				continue
			}
			// Try to get ec.config also
			ecConfigFilename := strings.Replace(filename, ".bin", ".config", 1)
			ecConfigDest := strings.Replace(req.Dest, ".bin", ".config", 1)
			ok, err = extractFile(ctx, ecConfigDest, ecConfigFilename, candidate.GSURL, devserverURL, cl)
			if err != nil {
				return nil, errors.Wrap(err, "failed to extract ec.config")
			}
			return retVal, nil
		}
	}
	return nil, errors.Errorf("could not find an EC image in any of: %v", candidates)
}
