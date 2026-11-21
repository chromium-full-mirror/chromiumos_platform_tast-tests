// Copyright 2021 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.chromium.org/tast-tests/cros/local/chrome"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/faillog"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/nodewith"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/role"
	"go.chromium.org/tast-tests/cros/local/crash"
	"go.chromium.org/tast/core/ctxutil"
	"go.chromium.org/tast/core/errors"
	"go.chromium.org/tast/core/testing"
)

type webUIJSErrorsParams struct {
	fieldTrialConfigMode chrome.FieldTrialConfigMode
}

func init() {
	testing.AddTest(&testing.Test{
		Func:         WebUIJSErrors,
		Desc:         "Checks that Chrome's WebUI JavaScript Error Reporting works on ChromeOS",
		Contacts:     []string{"chromeos-data-eng@google.com", "troywang@google.com"},
		BugComponent: "b:1032705",
		Attr:         []string{"group:mainline", "group:hw_agnostic"},
		SoftwareDeps: []string{"chrome", "chrome_internal"},
		Timeout:      chrome.MinLoginTimeout + 3*time.Minute,
		Params: []testing.Param{{
			Val: webUIJSErrorsParams{
				fieldTrialConfigMode: chrome.FieldTrialConfigDefault,
			},
		}, {
			Name: "field_trial_on",
			Val: webUIJSErrorsParams{
				fieldTrialConfigMode: chrome.FieldTrialConfigEnable,
			},
		}, {
			Name: "field_trial_off",
			Val: webUIJSErrorsParams{
				fieldTrialConfigMode: chrome.FieldTrialConfigDisable,
			},
		}},
	})
}

// checkJavaScriptError checks that a JavaScript error report was created.
// It confirms that an error report with a JavaScript stack file (.js_stack) was
// created in the crash directories crashDir. It confirms that the meta file
// contains the line "upload_var_error_message=" followed by the
// expectedErrorMessage and that the stack contains the expectedStackEntries in
// the order given.
func checkJavaScriptError(ctx, cleanupCtx context.Context, crashDirs []string, outDir, expectedErrorMessage string,
	expectedStackEntries []string) error {
	const (
		metaRegex  = `jserror\.\d{8}\.\d{6}\.\d+\.\d+\.meta`
		stackRegex = `jserror\.\d{8}\.\d{6}\.\d+\.\d+\.js_stack`
		logRegex   = `jserror\.\d{8}\.\d{6}\.\d+\.\d+\.chrome.txt.gz`

		expectedType               = "upload_var_type=JavascriptError"
		expectedPayloadPrefix      = "payload="
		expectedLogPrefix          = "upload_file_chrome.txt="
		expectedErrorMessagePrefix = "upload_var_error_message="
	)

	crashFileMap, err := crash.WaitForCrashFiles(ctx, crashDirs, []string{metaRegex, stackRegex, logRegex})
	if err != nil {
		return errors.Wrapf(err, "WaitForCrashFiles failed for directory %s", crashDirs)
	}
	defer crash.RemoveAllFiles(cleanupCtx, crashFileMap)

	metas := crashFileMap[metaRegex]
	stacks := crashFileMap[stackRegex]
	logs := crashFileMap[logRegex]
	// We should have only generated one error report for each JavaScript error
	// test. We don't expect multiple error reports for a single JavaScript error.
	// This should be safe since we're only navigating to a single page so
	// there shouldn't be outside JavaScript errors. (Any errors from the login
	// page would have been removed when we did SetUpCrashTest) Only JavaScript
	// errors should produce error reports that start with jserror so we aren't
	// vulnerable to unrelated selinux violations or segfaults confusing us.
	if len(metas) != 1 || len(stacks) != 1 || len(logs) != 1 {
		crash.MoveFilesToOut(ctx, outDir, metas...)
		crash.MoveFilesToOut(ctx, outDir, stacks...)
		crash.MoveFilesToOut(ctx, outDir, logs...)
		return errors.New("multiple JS Errors found")
	}

	metaContents, err := os.ReadFile(metas[0])
	if err != nil {
		return errors.Wrap(err, "couldn't read meta file")
	}

	if !strings.Contains(string(metaContents), expectedErrorMessagePrefix+expectedErrorMessage) {
		crash.MoveFilesToOut(ctx, outDir, metas[0])
		return errors.Errorf("didn't find expected meta var: %q. Leaving for debugging: %s", expectedErrorMessagePrefix+expectedErrorMessage, metas[0])
	}
	if !strings.Contains(string(metaContents), expectedType) {
		crash.MoveFilesToOut(ctx, outDir, metas[0])
		return errors.Errorf("didn't find expected meta var: %q. Leaving for debugging: %s", expectedType, metas[0])
	}
	expectedPayload := expectedPayloadPrefix + filepath.Base(stacks[0])
	if !strings.Contains(string(metaContents), expectedPayload) {
		crash.MoveFilesToOut(ctx, outDir, metas[0])
		return errors.Errorf("didn't find expected meta payload: %q. Leaving for debugging: %s", expectedPayload, metas[0])
	}
	expectedLogUpload := expectedLogPrefix + filepath.Base(logs[0])
	if !strings.Contains(string(metaContents), expectedLogUpload) {
		crash.MoveFilesToOut(ctx, outDir, metas[0])
		return errors.Errorf("didn't find expected meta log upload: %q. Leaving for debugging: %s", expectedLogUpload, metas[0])
	}

	stackContents, err := os.ReadFile(stacks[0])
	if err != nil {
		return errors.Wrap(err, "couldn't read stack file")
	}
	previousLocation := -1
	for _, expectedStackEntry := range expectedStackEntries {
		location := strings.Index(string(stackContents), expectedStackEntry)
		if location == -1 {
			crash.MoveFilesToOut(ctx, outDir, stacks[0])
			return errors.Errorf("didn't find expected text in stack: %q. Leaving for debugging: %s", expectedStackEntry, stacks[0])
		}
		if location < previousLocation {
			return errors.Errorf("stack is out of order; %q too early. Leaving for debugging: %s", expectedStackEntry, stacks[0])
		}
		previousLocation = location
	}

	return nil
}

func checkPageLoadError(ctx, cleanupCtx context.Context, crashDirs []string, outDir string) error {
	testing.ContextLog(ctx, "Checking for crash files after bad page load")

	const (
		expectedFunction1    = "logsErrorDuringPageLoadInner"
		expectedFunction2    = "logsErrorDuringPageLoadOuter"
		expectedErrorMessage = "WebUI JS Error: printing error on page load"
	)
	if err := checkJavaScriptError(ctx, cleanupCtx, crashDirs, outDir, expectedErrorMessage, []string{expectedFunction1, expectedFunction2}); err != nil {
		return err
	}

	return nil
}

func checkLoggedError(ctx, cleanupCtx context.Context, ui *uiauto.Context, crashDirs []string, outDir string) error {
	testing.ContextLog(ctx, "Checking for crash files after JavaScripts logs an error")

	btn := nodewith.Role(role.Button).Attribute("htmlId", "error-button")
	if err := ui.DoDefault(btn)(ctx); err != nil {
		return errors.Wrap(err, "failed to click error-button")
	}

	const (
		expectedFunction1    = "logsErrorFromButtonClickInner"
		expectedFunction2    = "logsErrorFromButtonClickHandler"
		expectedErrorMessage = "WebUI JS Error: printing error on button click"
	)

	if err := checkJavaScriptError(ctx, cleanupCtx, crashDirs, outDir, expectedErrorMessage, []string{expectedFunction1, expectedFunction2}); err != nil {
		return err
	}

	return nil
}

func checkUncaughtExceptionError(ctx, cleanupCtx context.Context, ui *uiauto.Context, crashDirs []string, outDir string) error {
	testing.ContextLog(ctx, "Checking for crash files after JavaScripts throws an unhandled exception")

	btn := nodewith.Role(role.Button).Attribute("htmlId", "exception-button")
	if err := ui.DoDefault(btn)(ctx); err != nil {
		return errors.Wrap(err, "failed to click exception-button")
	}

	const (
		expectedFunction1    = "throwExceptionInner"
		expectedFunction2    = "throwExceptionHandler"
		expectedErrorMessage = "Uncaught Error: WebUI JS Error: exception button clicked"
	)

	if err := checkJavaScriptError(ctx, cleanupCtx, crashDirs, outDir, expectedErrorMessage, []string{expectedFunction1, expectedFunction2}); err != nil {
		return err
	}

	return nil
}

func checkUnhandledPromiseRejectionError(ctx, cleanupCtx context.Context, ui *uiauto.Context, crashDirs []string, outDir string) error {
	testing.ContextLog(ctx, "Checking for crash files after JavaScripts doesn't handle a promise rejection")

	btn := nodewith.Role(role.Button).Attribute("htmlId", "promise-button")
	if err := ui.DoDefault(btn)(ctx); err != nil {
		return errors.Wrap(err, "failed to click promise-button")
	}

	const (
		expectedStack        = "No Stack"
		expectedErrorMessage = "Uncaught (in promise) WebUI JS Error: The rejector always rejects!"
	)

	if err := checkJavaScriptError(ctx, cleanupCtx, crashDirs, outDir, expectedErrorMessage, []string{expectedStack}); err != nil {
		return err
	}

	return nil
}

func WebUIJSErrors(ctx context.Context, s *testing.State) {
	cleanupCtx := ctx
	ctx, cancel := ctxutil.Shorten(ctx, 5*time.Second)
	defer cancel()

	params := s.Param().(webUIJSErrorsParams)
	const vModuleFlags = "--vmodule=chrome_js_error_report_processor=3,web_ui_impl=3,web_ui_main_frame_observer=3,webui_js_error_ui=3"
	chromeOpts := []chrome.Option{chrome.ExtraArgs(vModuleFlags)}
	if params.fieldTrialConfigMode != chrome.FieldTrialConfigDefault {
		chromeOpts = append(chromeOpts, chrome.FieldTrialConfig(params.fieldTrialConfigMode))
	}
	cr, err := chrome.New(ctx, chromeOpts...)
	if err != nil {
		s.Fatal("Chrome login failed: ", err)
	}
	defer cr.Close(cleanupCtx)

	// Grab a screenshot and a ui tree dump *before* the browser is closed by the
	// defer's. This helps debug issues where it seems like the page closes too
	// soon.
	errorShortName := "unknown"
	s.AttachErrorHandlers(
		func(errMsg string) {
			faillog.DumpUITreeWithScreenshotOnError(cleanupCtx, s.OutDir(), s.HasError, cr, errorShortName+"_error")
		},
		func(errMsg string) {
			faillog.DumpUITreeWithScreenshotOnError(cleanupCtx, s.OutDir(), s.HasError, cr, "fatal")
		})

	if err := crash.SetUpCrashTest(ctx, crash.WithMockConsent()); err != nil {
		s.Fatal("SetUpCrashTest failed: ", err)
	}
	defer crash.TearDownCrashTest(cleanupCtx)

	// Enable access to internal webui page.
	tconn, err := cr.TestAPIConn(ctx)
	if err != nil {
		s.Fatal("Getting test API connection failed: ", err)
	}
	if err = tconn.Call(ctx, nil, "tast.promisify(chrome.autotestPrivate.setAllowedPref)", "internal_only_uis_enabled", true); err != nil {
		s.Fatal("Failed to set internal_only_uis_enabled: ", err)
	}

	conn, err := cr.NewConn(ctx, "chrome://webuijserror")
	if err != nil {
		s.Fatal("Chrome navigation failed: ", err)
	}
	defer conn.Close()

	crashDirs, err := crash.GetDaemonStoreCrashDirs(ctx)
	if err != nil {
		s.Fatal("Couldn't get daemon store dirs path: ", err)
	}

	// The accessibility tree of the new page can take longer than the default
	// 15s timeout to become available on VMs.
	ui := uiauto.New(tconn).WithTimeout(30 * time.Second)

	if err := checkPageLoadError(ctx, cleanupCtx, crashDirs, s.OutDir()); err != nil {
		errorShortName = "page_load"
		s.Error("checkPageLoadError failed: ", err)
	}
	if err := checkLoggedError(ctx, cleanupCtx, ui, crashDirs, s.OutDir()); err != nil {
		errorShortName = "log_error"
		s.Error("checkLoggedError failed: ", err)
	}
	if err := checkUncaughtExceptionError(ctx, cleanupCtx, ui, crashDirs, s.OutDir()); err != nil {
		errorShortName = "exception"
		s.Error("checkUncaughtExceptionError failed: ", err)
	}
	if err := checkUnhandledPromiseRejectionError(ctx, cleanupCtx, ui, crashDirs, s.OutDir()); err != nil {
		errorShortName = "promise_rejection"
		s.Error("checkUnhandledPromiseRejectionError failed: ", err)
	}

}
