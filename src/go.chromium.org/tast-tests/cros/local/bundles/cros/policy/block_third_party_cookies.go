// Copyright 2021 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package policy

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go.chromium.org/tast-tests/cros/common/fixture"
	"go.chromium.org/tast-tests/cros/common/pci"
	"go.chromium.org/tast-tests/cros/common/policy"
	"go.chromium.org/tast-tests/cros/common/policy/fakedms"
	"go.chromium.org/tast-tests/cros/local/chrome"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/checked"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/faillog"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/nodewith"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/restriction"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/role"
	"go.chromium.org/tast-tests/cros/local/https"
	"go.chromium.org/tast-tests/cros/local/policyutil"
	"go.chromium.org/tast/core/ctxutil"
	"go.chromium.org/tast/core/testing"
)

func init() {
	testing.AddTest(&testing.Test{
		Func: BlockThirdPartyCookies,
		Desc: "Test the behavior of BlockThirdPartyCookies policy: check if third party cookies are allowed based on policy value",
		Contacts: []string{
			"cros-engprod-muc@google.com",
			"snijhara@google.com", // Test author
			"phweiss@google.com",  // Test author
		},
		BugComponent: "b:1263917",
		SoftwareDeps: []string{"chrome"},
		Attr:         []string{"group:golden_tier", "group:hw_agnostic"},
		Fixture:      fixture.ChromePolicyLoggedIn,
		Data: []string{
			"third_party_cookies.html",
			"third_party_cookies.js",
			"certificate.pem",
			"key.pem",
			"cert_for_127.0.0.1.pem",
			"key_for_127.0.0.1.pem",
			"ca-cert.pem",
		},
		Timeout: 4 * time.Minute,
		SearchFlags: []*testing.StringPair{
			pci.SearchFlag(&policy.BlockThirdPartyCookies{}, pci.VerifiedFunctionalityUI),
		},
	})
}

func BlockThirdPartyCookies(ctx context.Context, s *testing.State) {
	cr := s.FixtValue().(chrome.HasChrome).Chrome()
	fdms := s.FixtValue().(fakedms.HasFakeDMS).FakeDMS()

	// Reserve ten seconds for cleanup.
	cleanupCtx := ctx
	ctx, cancel := ctxutil.Shorten(ctx, 10*time.Second)
	defer cancel()

	// radioButtonNames is a list of UI element names in the cookies settings page.
	// The order of the strings should follow the order in the settings page.
	// wantRestriction and wantChecked entries are expected to follow this order as well.
	radioButtonNames := []string{
		"Allow third-party cookies",
		"Block third-party cookies",
	}

	// TODO(crbug.com/1298550): Don't rely on all files being in same directory.
	baseDirectory, _ := filepath.Split(s.DataPath("certificate.pem"))
	localhostConfiguration := https.ServerConfiguration{
		ServerKeyPath:         s.DataPath("key.pem"),
		ServerCertificatePath: s.DataPath("certificate.pem"),
		CaCertificatePath:     s.DataPath("ca-cert.pem"),
		HostedFilesBasePath:   baseDirectory,
	}

	// This certificate is signed with the same CA key, but specifies 127.0.0.1 instead of
	// localhost as Subject Alternative Name.
	IPConfiguration := https.ServerConfiguration{
		ServerKeyPath:         s.DataPath("key_for_127.0.0.1.pem"),
		ServerCertificatePath: s.DataPath("cert_for_127.0.0.1.pem"),
		CaCertificatePath:     s.DataPath("ca-cert.pem"),
		HostedFilesBasePath:   baseDirectory,
	}

	tconn, err := cr.TestAPIConn(ctx)
	if err != nil {
		s.Fatal("Failed to get TestConn: ", err)
	}

	// For third_party_cookies.html, we need to insert the right port number to the other server into the HTML.
	path := s.DataPath("third_party_cookies.html")
	htmlBuffer, err := os.ReadFile(path)
	if err != nil {
		s.Fatal("Couldn't read .html template file")
	}
	htmlContent := string(htmlBuffer)

	// Read third_party_cookies.js, because we need to write it in our custom handler that also sets the cookies.
	jsPath := s.DataPath("third_party_cookies.js")
	jsBuffer, err := os.ReadFile(jsPath)
	if err != nil {
		s.Fatal("Couldn't read .js file")
	}
	jsContent := string(jsBuffer)

	const (
		firstPartyCookieName  = "coooookie"
		firstPartyCookieValue = "tasty"
		thirdPartyCookieName  = "token"
		thirdPartyCookieValue = "some_token"
	)

	var cookieState struct {
		mu                  sync.Mutex
		firstPartyReqCount  int
		gotFirstPartyCookie bool
		thirdPartyReqCount  int
		gotThirdPartyCookie bool
	}

	// Serve the modified HTML content instead of the original file.
	IPConfiguration.HandleFunc("/third_party_cookies.html", func(w http.ResponseWriter, req *http.Request) {
		// Disable caching so repeated loads always hit the server and carry current cookies.
		w.Header().Set("Cache-Control", "no-store")
		c, err := req.Cookie(firstPartyCookieName)
		hasCookie := err == nil && c.Value == firstPartyCookieValue
		cookieState.mu.Lock()
		cookieState.firstPartyReqCount++
		cookieState.gotFirstPartyCookie = hasCookie
		cookieState.mu.Unlock()
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, htmlContent)
	})

	// Serve the unmodified js content and set the third-party cookie.
	localhostConfiguration.HandleFunc("/third_party_cookies.js", func(w http.ResponseWriter, req *http.Request) {
		// Disable caching so the second page load re-requests this script to verify cookie transmission.
		w.Header().Set("Cache-Control", "no-store")
		c, err := req.Cookie(thirdPartyCookieName)
		hasCookie := err == nil && c.Value == thirdPartyCookieValue
		cookieState.mu.Lock()
		cookieState.thirdPartyReqCount++
		cookieState.gotThirdPartyCookie = hasCookie
		cookieState.mu.Unlock()

		// SameSite and Secure are mandatory for third-party cookies, that's why we are using https.
		cookie := &http.Cookie{
			Name:     thirdPartyCookieName,
			Value:    thirdPartyCookieValue,
			MaxAge:   3000,
			Domain:   "localhost",
			SameSite: http.SameSiteNoneMode,
			Secure:   true,
		}
		http.SetCookie(w, cookie)
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, jsContent)
	})

	// Start both servers.
	// First party.
	ipServer := https.StartServer(IPConfiguration)
	if ipServer.Error != nil {
		s.Fatal("Could not start first-party HTTPS server: ", ipServer.Error)
	}
	defer ipServer.Close()

	// Third party.
	localhostServer := https.StartServer(localhostConfiguration)
	if localhostServer.Error != nil {
		s.Fatal("Could not start third-party HTTPS server: ", localhostServer.Error)
	}
	defer localhostServer.Close()

	ipPort := ipServer.Address[strings.LastIndex(ipServer.Address, ":")+1:]
	localhostPort := localhostServer.Address[strings.LastIndex(localhostServer.Address, ":")+1:]

	// Provide the third-party server's port in the html file.
	htmlContent = strings.Replace(htmlContent, "LOCALHOST_PORT", localhostPort, 1)

	// Clear any policies left active by a preceding test in the shared fixture before opening certificate settings.
	if err := policyutil.ResetChrome(ctx, fdms, cr); err != nil {
		s.Fatal("Failed to reset Chrome before certificate setup: ", err)
	}

	// Import the test CA certificate once for all subtests; ResetChrome preserves user certificates.
	if err := https.ConfigureChromeToAcceptCertificate(ctx, localhostConfiguration, cr, tconn); err != nil {
		faillog.DumpUITreeWithScreenshotWithTestAPIOnError(cleanupCtx, s.OutDir(), func() bool { return true }, tconn, "ui_tree_cert_setup")
		s.Fatal("Failed to set certificate: ", err)
	}

	// Clear cookies via the browsingData API because policyutil.ResetChrome preserves browser cookies.
	clearCookies := func(ctx context.Context) error {
		return tconn.Eval(ctx, `tast.promisify(tast.bind(chrome.browsingData, 'removeCookies'))({"since": 0})`, nil)
	}

	testURL := "https://127.0.0.1:" + ipPort + "/third_party_cookies.html"

	for _, param := range []struct {
		name            string                    // name is the name of the test case.
		wantRestriction []restriction.Restriction // The expected restriction states of the radio buttons in
		// radioButtonNames.
		wantChecked []checked.Checked // The expected checked states of the radio buttons in
		// radioButtonNames.
		wantCookie bool                           // Whether the third-party cookie should be successfully set.
		policy     *policy.BlockThirdPartyCookies // policy is the policy we test.
	}{
		{
			name:            "unset",
			wantRestriction: []restriction.Restriction{restriction.None, restriction.None},
			wantChecked:     []checked.Checked{checked.True, checked.False}, // Changed from False, False to reflect new defaults
			wantCookie:      true,
			policy:          &policy.BlockThirdPartyCookies{Stat: policy.StatusUnset},
		},
		{
			name:            "allow",
			wantRestriction: []restriction.Restriction{restriction.Disabled, restriction.Disabled},
			wantChecked:     []checked.Checked{checked.True, checked.False},
			wantCookie:      true,
			policy:          &policy.BlockThirdPartyCookies{Val: false},
		},
		{
			name:            "block",
			wantRestriction: []restriction.Restriction{restriction.Disabled, restriction.Disabled},
			wantChecked:     []checked.Checked{checked.False, checked.True},
			wantCookie:      false,
			policy:          &policy.BlockThirdPartyCookies{Val: true},
		},
	} {
		s.Run(ctx, param.name, func(ctx context.Context, s *testing.State) {
			// Perform cleanup.
			if err := policyutil.ResetChrome(ctx, fdms, cr); err != nil {
				s.Fatal("Failed to clean up: ", err)
			}
			if err := clearCookies(ctx); err != nil {
				s.Fatal("Failed to clear cookies: ", err)
			}
			defer func() {
				if err := clearCookies(cleanupCtx); err != nil {
					s.Log("Failed to clear cookies during cleanup: ", err)
				}
			}()

			// Update policies.
			if err := policyutil.ServeAndVerify(ctx, fdms, cr, []policy.Policy{param.policy}); err != nil {
				s.Fatal("Failed to update policies: ", err)
			}

			var openConns []*chrome.Conn
			defer func() {
				for i := len(openConns) - 1; i >= 0; i-- {
					openConns[i].CloseTarget(cleanupCtx)
					openConns[i].Close()
				}
			}()
			// Register faillog after tab cleanup defer so LIFO dumps the active page before closing any tab.
			defer faillog.DumpUITreeWithScreenshotWithTestAPIOnError(cleanupCtx, s.OutDir(), s.HasError, tconn, "ui_tree_"+param.name)

			// Open cookies settings page.
			conn, err := cr.NewConn(ctx, "chrome://settings/cookies")
			if err != nil {
				s.Fatal("Failed to open cookies settings: ", err)
			}
			openConns = append(openConns, conn)

			ui := uiauto.New(tconn)

			allowAllRadio := nodewith.Role(role.RadioButton).NameStartingWith("Allow third-party cookies")

			if err := ui.WithTimeout(15 * time.Second).WaitUntilExists(allowAllRadio)(ctx); err != nil {
				s.Fatal("Failed to find cookies settings UI elements: ", err)
			}

			// Cookies UI is shown. Check the state of the radio buttons.
			for i, radioButtonName := range radioButtonNames {
				if err := policyutil.CurrentPage(cr).
					SelectNode(ctx, nodewith.
						Role(role.RadioButton).
						Name(radioButtonName)).
					Restriction(param.wantRestriction[i]).
					Checked(param.wantChecked[i]).
					Verify(); err != nil {
					s.Errorf("Unexpected settings state for the %q button: %v", radioButtonName, err)
				}
			}

			cookieState.mu.Lock()
			cookieState.firstPartyReqCount = 0
			cookieState.gotFirstPartyCookie = false
			cookieState.thirdPartyReqCount = 0
			cookieState.gotThirdPartyCookie = false
			cookieState.mu.Unlock()

			// Load page that sets one 127.0.0.1 first-party cookie and one localhost third-party cookie.
			conn2, err := cr.NewConn(ctx, testURL)
			if err != nil {
				s.Fatal("Failed to connect to the browser: ", err)
			}
			openConns = append(openConns, conn2)

			var docCookie string
			if err := conn2.Eval(ctx, "document.cookie", &docCookie); err != nil {
				s.Fatal("Failed to read first-party cookie: ", err)
			}
			if !strings.Contains(docCookie, firstPartyCookieName+"="+firstPartyCookieValue) {
				s.Errorf("First-party cookie not found in document.cookie: got %q", docCookie)
			}

			cookieState.mu.Lock()
			firstReqCount1 := cookieState.firstPartyReqCount
			gotFirstParty1 := cookieState.gotFirstPartyCookie
			thirdReqCount1 := cookieState.thirdPartyReqCount
			gotThirdParty1 := cookieState.gotThirdPartyCookie
			cookieState.mu.Unlock()
			if firstReqCount1 != 1 {
				s.Fatalf("Unexpected first-party page request count on initial load: got %d, want 1", firstReqCount1)
			}
			if gotFirstParty1 {
				s.Error("Unexpected first-party cookie sent on initial load before cookie was set")
			}
			if thirdReqCount1 != 1 {
				s.Fatalf("Unexpected third-party script request count on initial load: got %d, want 1", thirdReqCount1)
			}
			if gotThirdParty1 {
				s.Error("Unexpected third-party cookie sent on initial load before cookie was set")
			}

			// Load the page a second time to verify whether the first-party and third-party cookies are sent back.
			conn3, err := cr.NewConn(ctx, testURL)
			if err != nil {
				s.Fatal("Failed to connect to the browser: ", err)
			}
			openConns = append(openConns, conn3)

			cookieState.mu.Lock()
			firstReqCount2 := cookieState.firstPartyReqCount
			gotFirstParty2 := cookieState.gotFirstPartyCookie
			thirdReqCount2 := cookieState.thirdPartyReqCount
			gotThirdParty2 := cookieState.gotThirdPartyCookie
			cookieState.mu.Unlock()

			if firstReqCount2 != 2 {
				s.Fatalf("Unexpected first-party page request count on second load: got %d, want 2", firstReqCount2)
			}
			if !gotFirstParty2 {
				s.Error("First-party cookie was not sent on second page load")
			}
			if thirdReqCount2 != 2 {
				s.Fatalf("Unexpected third-party script request count on second load: got %d, want 2", thirdReqCount2)
			}
			if gotThirdParty2 != param.wantCookie {
				s.Errorf("Unexpected third-party cookie state: got %v, want %v", gotThirdParty2, param.wantCookie)
			}
		})
	}
}
