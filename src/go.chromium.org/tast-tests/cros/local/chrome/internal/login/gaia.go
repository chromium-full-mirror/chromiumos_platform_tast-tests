// Copyright 2021 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package login

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.chromium.org/tast-tests/cros/local/chrome/internal/cdputil"
	"go.chromium.org/tast-tests/cros/local/chrome/internal/config"
	"go.chromium.org/tast-tests/cros/local/chrome/internal/driver"
	"go.chromium.org/tast-tests/cros/local/network/diag"
	"go.chromium.org/tast-tests/cros/local/session"
	"go.chromium.org/tast/core/ctxutil"
	"go.chromium.org/tast/core/errors"
	"go.chromium.org/tast/core/testing"
)

// localPassword is used in OOBE login screen. When contact email approval flow is used,
// there is no password supplied by the user and this local password will be used to encrypt
// cryptohome instead.
const localPassword = "test0000"

// GaiaPasswordFieldFinder is the query selector to find the password field
// from the Gaia login page.
const GaiaPasswordFieldFinder = "input[type=password]"

// errLoginRetry is used to indicate the GAIA login procedure encountered a
// retryable error page or modal dialog and should be retried.
var errLoginRetry = errors.New("login needs retry")

// gaiaRetryErrorReasonExpr evaluates to a non-empty description when GAIA
// displays an error screen (/unknownerror, "Something went wrong", or
// "Try again") or a visible modal dialog, and to "" otherwise.
const gaiaRetryErrorReasonExpr = `(() => { ` +
	`if (window.location.href.includes('/unknownerror')) return '/unknownerror page'; ` +
	`if (document.querySelector('div[data-primary-action-label="Try again"]') !== null) return '"Try again" page'; ` +
	`const dlg = Array.from(document.querySelectorAll('[role="dialog"], [aria-modal="true"]')).find(` +
	`el => !el.hidden && !el.closest('[hidden], [aria-hidden="true"]') && ` +
	`getComputedStyle(el).visibility !== 'hidden' && el.getClientRects().length > 0); ` +
	`if (dlg) { ` +
	`const text = (dlg.innerText || dlg.textContent || '').replace(/\s+/g, ' ').trim().slice(0, 200); ` +
	`return text ? 'DOM dialog: ' + JSON.stringify(text) : 'DOM dialog'; ` +
	`} ` +
	`if (document.body?.innerText?.includes('Sorry, something went wrong there. Try again.')) return '"Something went wrong" page'; ` +
	`return ''; ` +
	`})()`

// Prefix of the prod GAIA sign in URL.
const prodGAIASignInURLPrefix = "https://accounts.google.com/"

// Prefix of the staging GAIA sign in URL.
const stagingGAIASignInURLPrefix = "https://gaiastaging.corp.google.com/"

// Prefix of the sandbox GAIA sign in URL.
const sandboxGAIASignInURLPrefix = "https://accounts.sandbox.google.com/"

// isGAIASignInURL checks if the given URL string is for GAIA sign in.
func isGAIASignInURL(u string) bool {
	return strings.HasPrefix(u, prodGAIASignInURLPrefix) ||
		strings.HasPrefix(u, stagingGAIASignInURLPrefix) ||
		strings.HasPrefix(u, sandboxGAIASignInURLPrefix)
}

// waitForGaiaSigninScreen waits for Gaia signin screen to be visible and ready
// for one poll interval.
func waitForGaiaSigninScreen(ctx context.Context, oobeConn *driver.Conn, timeout time.Duration) error {
	po := &testing.PollOptions{
		Timeout:  timeout,
		Interval: 2 * time.Second,
	}

	js := `(function() {
		gaiaSignin = $('gaia-signin');
		return !gaiaSignin.hidden && gaiaSignin.uiStep === 'online-gaia' &&
			!gaiaSignin.loadingFrameContents && gaiaSignin.showViewProcessed;
	})()`

	var last bool
	return testing.Poll(ctx, func(ctx context.Context) error {
		var current bool
		if err := oobeConn.Eval(ctx, js, &current); err != nil {
			return errors.Wrap(err, "failed to check Gaia ready")
		}

		// Consider Gaia signin screen is ready when both `current` and `last` are
		// true.
		if current && last {
			return nil
		}

		last = current
		return errors.New("gaia signin not ready")
	}, po)
}

// connectToSingleGAIAWebview polls until it finds a matching WebView target with the specified
// TargetMatcher function, creates a connection to it and finds the username field, or until timeout.
// Returns the last polled error. An error is returned if the TargetMatcher finds more or less than one
// targets, if it fails to connect to the found webview or if the username field can't be found.
func connectToSingleGAIAWebview(ctx context.Context, sess *driver.Session, targetMatcher cdputil.TargetMatcher, timeout time.Duration) (*driver.Conn, error) {
	po := &testing.PollOptions{Timeout: timeout}
	var conn *driver.Conn
	if err := testing.Poll(ctx, func(ctx context.Context) error {
		var err error
		var target *driver.Target

		if targets, err := sess.FindTargets(ctx, targetMatcher); err != nil {
			return err
		} else if len(targets) != 1 {
			return errors.Errorf("got %d GAIA targets; want 1", len(targets))
		} else {
			target = targets[0]
		}

		conn, err = sess.TryNewConnForTarget(ctx, driver.MatchTargetID(target.TargetID))
		if err != nil {
			return errors.Wrap(sess.Watcher().ReplaceErr(err), "failed to connect to target")
		}

		// Try to find the username field using the new connection, close the connection in case of a failure.
		noUsername := true
		if err = conn.Eval(ctx, "document.querySelector('#identifierId') == null", &noUsername); err != nil || noUsername {
			conn.Close()
			return errors.Wrap(err, "failed to wait for GAIA title")
		}

		return nil
	}, po); err != nil {
		return nil, errors.Wrap(sess.Watcher().ReplaceErr(err),
			"failed to connect to single GAIA webview")
	}

	return conn, nil
}

// waitForSingleGAIAWebView waits until it finds a matching WebView target with
// the specified TargetMatcher function, or until timeout. Returns an error if
// the TargetMatcher finds more than one target matching the requirements.
// Used by automation to identify the correct GAIA WebView targets on the
// ChromeOS oobe. ChromeOS oobe typically have multiple different GAIA WebView
// targets simultaneously.
func waitForSingleGAIAWebView(ctx context.Context, sess *driver.Session, targetMatcher cdputil.TargetMatcher, timeout time.Duration) (*driver.Target, error) {
	testing.ContextLog(ctx, "Waiting for GAIA webview")
	po := &testing.PollOptions{Timeout: timeout}
	var target *driver.Target
	if err := testing.Poll(ctx, func(ctx context.Context) error {
		if targets, err := sess.FindTargets(ctx, targetMatcher); err != nil {
			return err
		} else if len(targets) != 1 {
			allTargets, allTargetsErr := sess.FindTargets(ctx, func(t *driver.Target) bool { return true })
			if allTargetsErr != nil {
				return errors.Errorf("got %d GAIA targets; want 1. Failed to get all targets: %v", len(targets), allTargetsErr)
			}

			var allTargetDetails []string
			for _, t := range allTargets {
				details := fmt.Sprintf("{ TargetID: %q, Title: %q, URL: %q }", t.TargetID, t.Title, t.URL)
				allTargetDetails = append(allTargetDetails, details)
			}

			return errors.Errorf("got %d GAIA targets; want 1. All targets: %v", len(targets), allTargetDetails)
		} else {
			target = targets[0]
			return nil
		}
	}, po); err != nil {
		return nil, errors.Wrap(sess.Watcher().ReplaceErr(err),
			"GAIA webview not found")
	}

	return target, nil
}

// MatchSignInGAIAWebView returns a function that matches GAIA sign in webview
// targets. The strategy for identifying a GAIA sign in target is copied from
// the Catapult telemetry project's oobe.py script.
func MatchSignInGAIAWebView(ctx context.Context, sess *driver.Session) cdputil.TargetMatcher {
	return func(t *driver.Target) bool {
		if t.Type != "webview" || !isGAIASignInURL(t.URL) {
			return false
		}

		gaiaConn, err := sess.TryNewConnForTarget(ctx, driver.MatchTargetID(t.TargetID))
		if err != nil {
			return false
		}
		defer gaiaConn.Close()

		isGAIA := false
		jsEval := fmt.Sprintf(`
			(function () {
				bases = document.getElementsByTagName('base');
				if (bases.length == 0) {
					return false;
				}
				href = bases[0].href;
				return (href.indexOf(%q) == 0 ||
					href.indexOf(%q) == 0 ||
					href.indexOf(%q) == 0);
			})()
		`, prodGAIASignInURLPrefix, stagingGAIASignInURLPrefix, sandboxGAIASignInURLPrefix)
		if err = gaiaConn.Eval(ctx, jsEval, &isGAIA); err != nil {
			return false
		}

		return isGAIA
	}
}

// performGAIALogin waits for and interacts with the GAIA webview to perform login.
// This function is heavily based on NavigateGaiaLogin() in Catapult's
// telemetry/telemetry/internal/backends/chrome/oobe.py.
func performGAIALogin(ctx context.Context, cfg *config.Config, sess *driver.Session, oobeConn *driver.Conn) (retErr error) {
	cleanupCtx := ctx
	ctx, cancel := ctxutil.Shorten(ctx, 10*time.Second)
	defer cancel()
	defer func(ctx context.Context) {
		if retErr != nil {
			// Dump network info on connectivity check failure for troubleshooting.
			if err := diag.DUTConnectionCheckAndDump(ctx, diag.CheckAttemptTimeout+time.Second); err != nil {
				testing.ContextLog(ctx, "Failed to check network connection after performGAIALogin failed: ", err)
			} else {
				testing.ContextLog(ctx, "Network connection check after performGAIALogin succeeded")
			}
		}
	}(cleanupCtx)
	if err := oobeConn.Call(ctx, nil, "OobeAPI.skipToLoginForTesting"); err != nil {
		return err
	}

	var url string
	if err := oobeConn.Eval(ctx, "window.location.href", &url); err != nil {
		return err
	}

	if strings.HasPrefix(url, "chrome://oobe/gaia-signin") && !cfg.ReauthMode() {
		// Force show GAIA webview even if the cryptohome exists. When there is an existing
		// user on the device, the login screen would be chrome://oobe/gaia-signin instead
		// of the accounts.google.com webview. Use OobeAPI.showGaiaDialog to open that
		// webview so we can reuse the same login logic below.
		testing.ContextLogf(ctx, "Found %s, force opening GAIA webview", url)
		if err := oobeConn.Call(ctx, nil, "OobeAPI.showGaiaDialog"); err != nil {
			return err
		}

		// If user creation screen asks whether to add an account for "You" or "A child",
		// click the for "You" option and then click the "Next" button.
		testing.ContextLog(ctx, "Clicking next button on user creation screen")
		err := oobeConn.Call(ctx, nil, `() => {
		  const elem = document.querySelector('user-creation-element');
		  if (!elem || !elem.shadowRoot) {
		    // This is not an error because user creation screen is not always shown.
		    return;
		  }
		  const selfSignInButton = elem.shadowRoot.getElementById('selfButton');
		  if (!selfSignInButton) {
		    throw new Error('For personal use cr-button not found on user creation screen');
		  }
		  selfSignInButton.click();
		  const nextButton = elem.shadowRoot.querySelector('oobe-next-button');
		  if (!nextButton) {
		    throw new Error('Next button not found on user creation screen');
		  }
		  nextButton.click();
		}`)
		if err != nil {
			return err
		}
	}

	// Waits for Gaia screen to be visible and ready.
	testing.ContextLog(ctx, "Waiting for GAIA signin screen")
	if err := waitForGaiaSigninScreen(ctx, oobeConn, pollOpts.Timeout); err != nil {
		return errors.Wrap(err, "failed to wait for Gaia signin screen ready")
	}

	gaiaConn, err := connectToSingleGAIAWebview(ctx, sess, MatchSignInGAIAWebView(ctx, sess), pollOpts.Timeout)
	if err != nil {
		return errors.Wrap(sess.Watcher().ReplaceErr(err), "failed to connect to GAIA webview")
	}
	defer func() {
		if gaiaConn != nil {
			gaiaConn.Close()
		}
	}()

	testing.ContextLog(ctx, "Performing GAIA login")
	const maxGAIALoginAttempts = 3
	for attempt := 1; attempt <= maxGAIALoginAttempts; attempt++ {
		err = performGAIALoginAttempt(ctx, cfg, sess, oobeConn, gaiaConn)
		if err == nil {
			return nil
		}
		if !errors.Is(err, errLoginRetry) || ctx.Err() != nil {
			return err
		}
		if attempt == maxGAIALoginAttempts {
			return errors.Wrapf(err, "GAIA login failed after %d attempts", maxGAIALoginAttempts)
		}
		testing.ContextLogf(ctx, "GAIA login hit retryable error (attempt %d/%d): %v; reloading authenticator", attempt, maxGAIALoginAttempts, err)
		gaiaConn.Close()
		gaiaConn = nil
		gaiaConn, err = reloadGAIAAuthenticator(ctx, sess, oobeConn)
		if err != nil {
			return err
		}
	}
	return nil
}

// performGAIALoginAttempt runs one GAIA login attempt and returns errLoginRetry
// if Google Accounts displays a retryable error page/modal dialog or stalls on
// the username screen.
func performGAIALoginAttempt(ctx context.Context, cfg *config.Config, sess *driver.Session, oobeConn, gaiaConn *driver.Conn) error {
	creds := cfg.Creds()

	if cfg.ReauthMode() {
		testing.ContextLog(ctx, "Skip filling in the username due to ReauthMode flag")
	} else {
		// Fill in username.
		if err := insertGAIAField(ctx, gaiaConn, "#identifierId", creds.User); err != nil {
			return errors.Wrap(err, "failed to fill username field")
		}
	}
	if err := oobeConn.Call(ctx, nil, "Oobe.clickGaiaPrimaryButtonForTesting"); err != nil {
		return errors.Wrap(err, "failed to click on the primary action button")
	}

	// Check if the username screen is gone (or a retryable error page or
	// modal is displayed on non-SAML logins) and retry via reload if it stalls.
	usernameGoneExpr := `document.querySelector('[aria-label="Email or phone"]')===null`
	if cfg.LoginMode() != config.SAMLLogin {
		usernameGoneExpr += ` || (` + gaiaRetryErrorReasonExpr + `) !== ''`
	}
	if waitErr := gaiaConn.WaitForExprWithTimeout(ctx, usernameGoneExpr, time.Minute); waitErr != nil {
		if prefix, rest, ok := strings.Cut(waitErr.Error(), "; last error follows: "); ok && strings.HasSuffix(rest, "is false") {
			// Avoid including overly verbose JS expressions in error messages when
			// a simple JS condition evaluates to false.
			waitErr = errors.New(prefix)
		}
		if ctx.Err() != nil {
			return errors.Wrap(waitErr, "failed to wait for username screen to go away")
		}
		return errors.Wrapf(errLoginRetry, "failed to wait for username screen to go away (%v)", waitErr)
	}

	if cfg.LoginMode() == config.SAMLLogin {
		if err := gaiaConn.WaitForExpr(ctx, "document.querySelector('title').innerHTML != 'Sign in - Google Accounts'"); err != nil {
			return errors.Wrap(err, "failed to wait for SAML page to be loaded")
		}
		return nil
	}

	authType, err := getAuthType(ctx, gaiaConn)
	if err != nil {
		if errors.Is(err, errLoginRetry) {
			return err
		}
		return errors.Wrap(err, "could not determine the authentication type for this account")
	}

	// Skip authentication for SAML flows and give back the current context.
	if cfg.LoginMode() == config.SAMLLogin {
		return nil
	}

	// Fill in password / contact email.
	if authType == config.PasswordAuth {
		testing.ContextLog(ctx, "This account uses password authentication")
		if creds.Pass == "" {
			return errors.New("please supply a password with chrome.Auth()")
		}
		if cfg.ReauthMode() {
			// TODO(b/293118052): Remove this when the bug is fixed.
			// GoBigSleepLint: Temporary workaround until the Gaia bug is fixed.
			if err := testing.Sleep(ctx, 2*time.Second); err != nil {
				return errors.Wrap(err, "failed to sleep before entring password")
			}
		}
		if err := insertGAIAField(ctx, gaiaConn, GaiaPasswordFieldFinder, creds.Pass); err != nil {
			return errors.Wrap(err, "failed to fill in password field")
		}
	} else if authType == config.ContactAuth {
		testing.ContextLog(ctx, "This account uses contact email authentication")
		if creds.Contact == "" {
			return errors.New("please supply a contact email with chrome.Contact()")
		}
		if err := insertGAIAField(ctx, gaiaConn, "input[name=email]", creds.Contact); err != nil {
			return errors.Wrap(err, "failed to fill in contact email field")
		}
	} else {
		return errors.Errorf("got an invalid authentication type (%q) for this account", authType)
	}
	// TODO(b/314070066): Remove this when the bug is fixed.
	// GoBigSleepLint: Temporary workaround until the Gaia bug is fixed.
	if err := testing.Sleep(ctx, 2*time.Second); err != nil {
		return errors.Wrap(err, "failed to sleep before pressing login")
	}
	if err := oobeConn.Call(ctx, nil, "Oobe.clickGaiaPrimaryButtonForTesting"); err != nil {
		return errors.Wrap(err, "failed to click on the primary action button")
	}

	// Wait for OOBE to advance past the password screen on regular logins.
	// Unicorn logins stay on online-gaia for parent selection handled below.
	if authType == config.PasswordAuth && creds.ParentUser == "" {
		if err := waitForPasswordSubmission(ctx, sess, oobeConn, gaiaConn); err != nil {
			return err
		}
	}

	// Wait for contact email approval and fill in local password.
	if authType == config.ContactAuth {
		testing.ContextLog(ctx, "Please go to https://g.co/verifyaccount to approve the login request")
		testing.ContextLog(ctx, "Waiting for approval")
		if err := oobeConn.WaitForExpr(ctx, "OobeAPI.screens.ConfirmSamlPasswordScreen.isVisible()"); err != nil {
			return errors.Wrap(err, "failed to wait for OOBE password screen")
		}
		testing.ContextLog(ctx, "The login request is approved. Entering local password")
		if err := oobeConn.Call(ctx, nil, `(pw) => { OobeAPI.screens.ConfirmSamlPasswordScreen.enterManualPasswords(pw); }`, localPassword); err != nil {
			return errors.Wrap(err, "failed to fill in local password field")
		}
	}

	// Perform Unicorn login if parent user given.
	if creds.ParentUser != "" {
		if err := performUnicornParentLogin(ctx, cfg, sess, oobeConn, gaiaConn); err != nil {
			return err
		}
	}

	return nil
}

// reloadGAIAAuthenticator reloads the GAIA authenticator webview, resets modal
// dialog navigation state on OOBE, and reconnects to the GAIA webview.
func reloadGAIAAuthenticator(ctx context.Context, sess *driver.Session, oobeConn *driver.Conn) (*driver.Conn, error) {
	// Clear clickPrimaryActionButtonForTesting before reloading so a pending
	// test click does not fire prematurely on the reloaded screen.
	if err := oobeConn.Call(ctx, nil, `() => {
		const gaiaSignin = $('gaia-signin');
		const gaiaDialog = gaiaSignin.shadowRoot?.querySelector('#signin-frame-dialog');
		if (gaiaDialog) gaiaDialog.clickPrimaryActionButtonForTesting = false;
		gaiaSignin.doReload();
	}`); err != nil {
		return nil, errors.Wrap(err, "failed to reload GAIA signin screen")
	}
	if err := waitForGaiaSigninScreen(ctx, oobeConn, pollOpts.Timeout); err != nil {
		return nil, errors.Wrap(err, "failed to wait for reloaded GAIA signin screen")
	}
	// Reset navigationEnabled (via show()) after the reloaded frame commits because
	// GAIA's 'dialogShown' disables it and Authenticator.reload() does not emit 'dialogHidden'.
	if err := oobeConn.Call(ctx, nil, `() => $('gaia-signin').shadowRoot?.querySelector('#signin-frame-dialog')?.show()`); err != nil {
		return nil, errors.Wrap(err, "failed to reset GAIA dialog navigation")
	}
	gaiaConn, err := connectToSingleGAIAWebview(ctx, sess, MatchSignInGAIAWebView(ctx, sess), pollOpts.Timeout)
	if err != nil {
		return nil, errors.Wrap(err, "failed to reconnect to GAIA webview")
	}
	return gaiaConn, nil
}

// waitForPasswordSubmission waits until OOBE advances past the password screen
// or GAIA surfaces a retryable error page/modal dialog (returning errLoginRetry).
func waitForPasswordSubmission(ctx context.Context, sess *driver.Session, oobeConn, gaiaConn *driver.Conn) error {
	// Check loadingFrameContents before uiStep !== 'online-gaia' because
	// GaiaSigninElement switches uiStep to 'loading' while loading frame contents.
	const oobeStateJS = `(() => {
		const gaiaSignin = $('gaia-signin');
		if (!gaiaSignin || gaiaSignin.hidden || gaiaSignin.authCompleted) return 'done';
		if (gaiaSignin.loadingFrameContents) return 'loading';
		if (gaiaSignin.uiStep !== 'online-gaia') return 'done';
		// Compare against false explicitly so renaming the private member
		// falls back to 'pending' rather than triggering spurious retries.
		return gaiaSignin.navigationEnabled === false ? 'retry' : 'pending';
	})()`
	err := testing.Poll(ctx, func(ctx context.Context) error {
		var state string
		if err := oobeConn.Eval(ctx, oobeStateJS, &state); err != nil {
			// OOBE target closing right after password submission means login succeeded.
			t, findErr := getFirstTargetWithPrefix(ctx, sess, oobePrefix)
			if findErr != nil {
				return testing.PollBreak(errors.Wrap(findErr, "failed to find OOBE target"))
			}
			if t == nil {
				return nil
			}
			return errors.Wrap(err, "failed to evaluate OOBE state")
		}
		switch state {
		case "done":
			return nil
		case "retry":
			var detail string
			if err := gaiaConn.Eval(ctx, gaiaRetryErrorReasonExpr, &detail); err == nil && detail != "" {
				return testing.PollBreak(errors.Wrapf(errLoginRetry, "OOBE navigation disabled (%s)", detail))
			}
			return testing.PollBreak(errors.Wrap(errLoginRetry, "OOBE navigation disabled"))
		case "loading":
			return errors.New("waiting for GAIA frame to finish loading")
		}
		var retryReason string
		if err := gaiaConn.Eval(ctx, gaiaRetryErrorReasonExpr, &retryReason); err != nil {
			// The GAIA webview may detach as OOBE completes login; the next
			// poll observes OOBE's done or dismissed state.
			return errors.Wrap(err, "failed to evaluate GAIA webview state")
		}
		if retryReason != "" {
			return testing.PollBreak(errors.Wrap(errLoginRetry, retryReason))
		}
		return errors.New("waiting for GAIA password submission to complete")
	}, &testing.PollOptions{Interval: 100 * time.Millisecond, Timeout: 60 * time.Second})
	if err == nil || errors.Is(err, errLoginRetry) {
		return err
	}
	return sess.Watcher().ReplaceErr(err)
}

// getAuthType determines the authentication type by checking whether the current page
// is expecting a password or contact email input.
// If the current page is at a retryable error screen or shows a modal dialog, it returns errLoginRetry.
func getAuthType(ctx context.Context, gaiaConn *driver.Conn) (config.AuthType, error) {
	const retry = "retry"

	const query = `
	(function() {
		const retryReason = ` + gaiaRetryErrorReasonExpr + `;
		if (retryReason) {
			return {type: 'retry', reason: retryReason};
		}
		if (document.getElementById('password')) {
			return {type: 'password'};
		}
		if (document.getElementsByName('email').length > 0) {
			return {type: 'contact'};
		}
		return {type: ''};
	})();
	`
	type authResult struct {
		Type   config.AuthType `json:"type"`
		Reason string          `json:"reason"`
	}
	var res authResult
	if err := testing.Poll(ctx, func(ctx context.Context) error {
		res = authResult{}
		if err := gaiaConn.Eval(ctx, query, &res); err != nil {
			return err
		}
		if res.Type == config.PasswordAuth || res.Type == config.ContactAuth || res.Type == retry {
			return nil
		}
		return errors.New("failed to locate password or contact input field")
	}, pollOpts); err != nil {
		return config.UnknownAuth, err
	}

	if res.Type == retry {
		return config.UnknownAuth, errors.Wrap(errLoginRetry, res.Reason)
	}
	return res.Type, nil
}

// insertGAIAField fills a field of the GAIA login form.
func insertGAIAField(ctx context.Context, gaiaConn *driver.Conn, selector, value string) error {
	// Wait until element exists.
	waitExpr := fmt.Sprintf("document.querySelector(%q) !== null", selector)
	if err := gaiaConn.WaitForExpr(ctx, waitExpr); err != nil {
		return errors.Wrapf(err, "failed to wait for %q element", selector)
	}

	// Fill the field and trigger input/change events so page listeners react to the update.
	fillJS := fmt.Sprintf(`
		(selector, value) => {
			const field = document.querySelector(selector);
			if (!field) return { ok: false, reason: "not_found" };

			try {
				field.focus();
				field.value = "";
				field.value = value;
				field.dispatchEvent(new Event('input', { bubbles: true }));
				field.dispatchEvent(new Event('change', { bubbles: true }));
				field.blur();
				return { ok: field.value === value };
			} catch (e) {
				return { ok: false, reason: e.toString() };
			}
		}
	`)

	// The GAIA login form sometimes fails to register the input value.
	// This loop retries the input up to 3 times if the value is not correctly set.
	const retryCount = 3
	for i := 0; i < retryCount; i++ {
		var (
			result map[string]any
			reason string
		)
		if err := gaiaConn.Call(ctx, &result, fillJS, selector, value); err != nil {
			reason = err.Error()
		} else if ok, _ := result["ok"].(bool); ok {
			return nil
		} else if r, ok := result["reason"].(string); ok {
			reason = r
		}
		testing.ContextLogf(ctx, "Failed to fill %q (attempt %d/%d): %s", selector, i+1, retryCount, reason)
	}

	return errors.Errorf("failed to fill %q after %d attempts", selector, retryCount)
}

// performUnicornParentLogin Logs in a parent account and accepts Unicorn permissions.
// This function is heavily based on NavigateUnicornLogin() in Catapult's
// telemetry/telemetry/internal/backends/chrome/oobe.py.
func performUnicornParentLogin(ctx context.Context, cfg *config.Config, sess *driver.Session, oobeConn, gaiaConn *driver.Conn) error {
	creds := cfg.Creds()

	normalizedParentUser, err := session.NormalizeEmail(creds.ParentUser, false)
	if err != nil {
		return errors.Wrapf(err, "failed to normalize email %q", creds.ParentUser)
	}

	testing.ContextLogf(ctx, "Clicking button that matches parent email: %q", normalizedParentUser)
	findButtonText := func(ctx context.Context, selector string) ([]string, error) {
		var ret []string
		err := gaiaConn.Call(ctx, &ret, `(selector) => {
		  const buttons = document.querySelectorAll(selector);
		  if (buttons === null){
		    throw new Error('no buttons found on screen');
		  }
		  return [...buttons].map(button=>button.textContent);
		}`, selector)
		return ret, err
	}

	clickButton := func(ctx context.Context, selector, text string) error {
		return gaiaConn.Call(ctx, nil, `(selector, text) => {
		  const buttons = document.querySelectorAll(selector);
		  if (buttons === null){
		    throw new Error('no buttons found on screen');
		  }
		  for (const button of buttons) {
		    if (button.textContent.indexOf(text) !== -1) {
		      button.click();
		      return;
		    }
		  }
		  throw new Error(text + ' button not found');
		}`, selector, text)
	}
	if err := testing.Poll(ctx, func(ctx context.Context) error {
		buttons, err := findButtonText(ctx, "[data-email]")
		if err != nil {
			return err
		}
	NextButton:
		for _, button := range buttons {
			if len(button) < len(normalizedParentUser) {
				continue NextButton
			}
			// The end of button text contains the email.
			// Trim email to be the same length as normalizedParentUser.
			potentialEmail := button[len(button)-len(normalizedParentUser):]

			// Compare email to parent.
			for i := range normalizedParentUser {
				// Ignore wildcards.
				if potentialEmail[i] == '*' {
					continue
				}
				if potentialEmail[i] != normalizedParentUser[i] {
					continue NextButton
				}
			}

			// Button matches. Click it.
			return clickButton(ctx, "[data-email]", button)
		}
		return errors.New("no button matches email")
	}, pollOpts); err != nil {
		return errors.Wrap(sess.Watcher().ReplaceErr(err), "failed to select parent user")
	}

	testing.ContextLog(ctx, "Typing parent password")
	if err := insertGAIAField(ctx, gaiaConn, GaiaPasswordFieldFinder, creds.ParentPass); err != nil {
		return err
	}
	// TODO(b/314070066): Remove this when the bug is fixed.
	// GoBigSleepLint: Temporary workaround until the Gaia bug is fixed.
	if err := testing.Sleep(ctx, 2*time.Second); err != nil {
		return errors.Wrap(err, "failed to sleep before pressing login")
	}
	if err := oobeConn.Call(ctx, nil, "Oobe.clickGaiaPrimaryButtonForTesting"); err != nil {
		return errors.Wrap(err, "failed to click on the primary action button")
	}

	testing.ContextLog(ctx, "Accepting Unicorn permissions")
	if err := testing.Poll(ctx, func(ctx context.Context) error {
		return clickButton(ctx, "button", "agree")
	}, pollOpts); err != nil {
		return errors.Wrap(sess.Watcher().ReplaceErr(err), "failed to accept Unicorn permissions")
	}

	return nil
}
