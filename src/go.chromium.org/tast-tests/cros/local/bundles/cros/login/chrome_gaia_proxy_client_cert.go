// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package login

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"time"

	"go.chromium.org/tast-tests/cros/common/crypto/certificate"
	"go.chromium.org/tast-tests/cros/common/dma"
	"go.chromium.org/tast-tests/cros/common/fixture"
	"go.chromium.org/tast-tests/cros/common/pci"
	"go.chromium.org/tast-tests/cros/common/pkcs11"
	"go.chromium.org/tast-tests/cros/common/policy"
	"go.chromium.org/tast-tests/cros/common/policy/fakedms"
	"go.chromium.org/tast-tests/cros/common/tape"
	"go.chromium.org/tast-tests/cros/local/chrome"
	hwseclocal "go.chromium.org/tast-tests/cros/local/hwsec"
	"go.chromium.org/tast-tests/cros/local/policyutil"
	"go.chromium.org/tast/core/ctxutil"
	"go.chromium.org/tast/core/errors"
	"go.chromium.org/tast/core/testing"
	"go.chromium.org/tast/core/testing/hwdep"
)

const proxyClientCertTestTimeout = chrome.ManagedUserLoginTimeout + 2*time.Minute

func init() {
	testing.AddTest(&testing.Test{
		Func: ChromeGAIAProxyClientCert,
		Desc: "Checks that online GAIA login and post-auth C++ checks succeed through an explicit HTTPS proxy requiring a TLS client certificate",
		Contacts: []string{
			"aidazolic@google.com",
			"chromeos-commercial-networking@google.com",
		},
		BugComponent: "b:1000044", // ChromeOS > Software > Commercial (Enterprise) > Networking
		SoftwareDeps: []string{
			"chrome",
			"chrome_internal",
			"gaia",
		},
		HardwareDeps: hwdep.D(hwdep.HasTpm()),
		Attr: []string{
			"group:mainline",
			"informational",
		},
		VarDeps: []string{
			"ui.signinProfileTestExtensionManifestKey",
		},
		Fixture: fixture.TAPEFakeDMSEnrolled,
		SearchFlags: []*testing.StringPair{
			pci.SearchFlag(&policy.DeviceLoginScreenAutoSelectCertificateForUrls{}, pci.VerifiedFunctionalityOS),
			pci.SearchFlag(&policy.DeviceSystemNetworkRequestsAutoSelectCertificateForUrls{}, pci.VerifiedFunctionalityOS),
			pci.SearchFlag(&policy.DeviceUserAllowlist{}, pci.VerifiedFunctionalityOS),
		},
		Timeout: proxyClientCertTestTimeout,
	})
}

func ChromeGAIAProxyClientCert(ctx context.Context, s *testing.State) {
	fdms := s.FixtValue().(*fakedms.FakeDMS)
	cleanupCtx := ctx
	ctx, cancel := ctxutil.Shorten(ctx, 30*time.Second)
	defer cancel()

	// 1. Lease a managed @managedchrome.com test account from TAPE.
	// @managedchrome.com includes the hosted domain ("hd") claim required by
	// policy::WildcardLoginChecker and is natively supported by FakeDMS's
	// built-in SignatureProvider.
	accountManager, tapeAccount, err := tape.NewOwnedTestAccountManager(
		ctx,
		[]byte{},
		false, /*lock*/
		tape.WithTimeout(int32(proxyClientCertTestTimeout.Seconds())),
		tape.WithPoolID(dma.TapePool(tape.DefaultManaged)),
	)
	if err != nil {
		s.Fatal("Failed to lease managed test account from TAPE: ", err)
	}
	defer func(ctx context.Context) {
		if err := accountManager.CleanUp(ctx); err != nil {
			s.Log("Failed to release TAPE test account: ", err)
		}
	}(cleanupCtx)

	gaiaCreds := chrome.Creds{User: tapeAccount.Username, Pass: tapeAccount.Password}
	parts := strings.Split(gaiaCreds.User, "@")
	if len(parts) != 2 {
		s.Fatalf("Invalid GAIA username format %q", gaiaCreds.User)
	}
	userDomain := parts[1]

	// 2. Install a client certificate + private key into the Chaps System TPM Token (slot 0).
	cleanupCert, err := installSystemSlotClientCert(ctx)
	if err != nil {
		s.Fatal("Failed to install client certificate in system token: ", err)
	}
	defer cleanupCert(cleanupCtx)

	// 3. Start a local HTTPS CONNECT proxy that requires a valid client certificate
	// issued by certificate.TestCert1().CACred during the outer TLS handshake.
	proxyHostPort, spkiBase64, getTunneledHosts, closeProxy, err := startMTLSConnectProxy()
	if err != nil {
		s.Fatal("Failed to start local mTLS CONNECT proxy: ", err)
	}
	defer closeProxy()
	s.Logf("Started local HTTPS mTLS CONNECT proxy at https://%s", proxyHostPort)

	// 4. Configure auto-select client certificate policies and DeviceUserAllowlist
	// in FakeDMS:
	// - DeviceLoginScreenAutoSelectCertificateForUrls authorizes client cert
	//   selection for the login-screen GAIA <webview> (SignInProfile).
	// - DeviceSystemNetworkRequestsAutoSelectCertificateForUrls authorizes
	//   client cert selection for SystemNetworkContext requests
	//   (OAuth2TokenInitializer and policy::WildcardLoginChecker).
	// - DeviceUserAllowlist ("*@<domain>") with a managed domain forces ChromeOS
	//   to run policy::WildcardLoginChecker in addition to OAuth2TokenInitializer
	//   after GAIA auth.
	issuerCN := certificate.TestCert1().CACred.Info.CommonName
	autoSelectRule := fmt.Sprintf(
		`{"pattern":"https://127.0.0.1","filter":{"ISSUER":{"CN":%q}}}`,
		issuerCN,
	)
	policies := []policy.Policy{
		&policy.DeviceLoginScreenAutoSelectCertificateForUrls{
			Val: []string{autoSelectRule},
		},
		&policy.DeviceSystemNetworkRequestsAutoSelectCertificateForUrls{
			Val: []*policy.DeviceSystemNetworkRequestsAutoSelectCertificateForUrlsValue{
				{
					Pattern: "https://127.0.0.1",
					Filter: &policy.DeviceSystemNetworkRequestsAutoSelectCertificateForUrlsValueFilter{
						ISSUER: &policy.DeviceSystemNetworkRequestsAutoSelectCertificateForUrlsValueFilterISSUER{
							CN: issuerCN,
						},
						// Set SUBJECT to an empty struct rather than nil because the
						// generated JSON tag lacks omitempty and Chrome's schema
						// validator rejects "SUBJECT": null.
						SUBJECT: &policy.DeviceSystemNetworkRequestsAutoSelectCertificateForUrlsValueFilterSUBJECT{},
					},
				},
			},
		},
		&policy.DeviceUserAllowlist{
			Val: []string{"*@" + userDomain},
		},
	}
	const affiliationID = "mtls-proxy-affiliation"
	pb := policy.NewBlob()
	pb.PolicyUser = gaiaCreds.User
	pb.DeviceAffiliationIds = []string{affiliationID}
	pb.UserAffiliationIds = []string{affiliationID}
	if err := pb.AddPolicies(policies); err != nil {
		s.Fatal("Failed to add policies to policy blob: ", err)
	}

	fdmsURL, err := url.Parse(fdms.URL)
	if err != nil {
		s.Fatal("Failed to parse FakeDMS URL: ", err)
	}

	// 5. Start Chrome on the login screen (DeferLogin), serve and verify device
	// policies so both client certificate auto-select policies are active, and
	// then run GAIA login through the HTTPS mTLS proxy.
	// Note: "<-loopback>" forces Chrome not to implicitly bypass 127.0.0.1, while
	// explicitly bypassing fdmsURL.Host keeps local FakeDMS HTTP fetches direct.
	opts := []chrome.Option{
		chrome.GAIALogin(gaiaCreds),
		chrome.CustomLoginTimeout(chrome.ManagedUserLoginTimeout),
		chrome.DeferLogin(),
		chrome.KeepEnrollment(),
		chrome.DMSPolicy(fdms.URL),
		chrome.LoadSigninProfileExtension(s.RequiredVar("ui.signinProfileTestExtensionManifestKey")),
		chrome.ProxyServer("https://" + proxyHostPort),
		chrome.ExtraArgs(
			"--proxy-bypass-list=<-loopback>;"+fdmsURL.Host,
			"--ignore-certificate-errors-spki-list="+spkiBase64,
		),
	}

	cr, err := chrome.New(ctx, opts...)
	if err != nil {
		s.Fatal("Failed to start Chrome on login screen: ", err)
	}
	defer cr.Close(cleanupCtx)

	loggedIn := false
	defer func(ctx context.Context) {
		var clearErr error
		if loggedIn {
			clearErr = policyutil.ServeBlobAndRefresh(ctx, fdms, cr, policy.NewBlob())
		} else {
			clearErr = policyutil.ServeBlobAndRefreshOnLoginScreen(ctx, fdms, cr, policy.NewBlob())
		}
		if clearErr != nil {
			s.Log("Failed to clear FakeDMS policies in Chrome during cleanup: ", clearErr)
		}
	}(cleanupCtx)

	tconn, err := cr.SigninProfileTestAPIConn(ctx)
	if err != nil {
		s.Fatal("Failed to connect to sign-in profile test API: ", err)
	}
	if err := policyutil.ServeBlobAndRefreshOnLoginScreen(ctx, fdms, cr, pb); err != nil {
		s.Fatal("Failed to serve and refresh policies on sign-in screen: ", err)
	}
	if err := policyutil.Verify(ctx, tconn, policies); err != nil {
		s.Fatal("Failed to verify policies on sign-in screen: ", err)
	}

	// 6. Perform online GAIA login.
	s.Log("Continuing GAIA login through mTLS HTTPS proxy")
	if err := cr.ContinueLogin(ctx); err != nil {
		s.Log("Proxy tunneled CONNECT hosts before failure: ", getTunneledHosts())
		s.Fatal("GAIA login through mTLS HTTPS proxy failed: ", err)
	}
	loggedIn = true

	// 7. Verify that the mTLS proxy tunneled both the <webview> GAIA traffic and the
	// post-auth C++ token/allowlist traffic (www.googleapis.com / oauth2.googleapis.com).
	tunneled := getTunneledHosts()
	s.Log("Proxy tunneled CONNECT hosts with verified client cert: ", tunneled)

	sawGaiaWebview := false
	sawPostAuthTokenCheck := false
	for _, host := range tunneled {
		if strings.HasPrefix(host, "accounts.google.com:") {
			sawGaiaWebview = true
		}
		if strings.HasPrefix(host, "www.googleapis.com:") || strings.HasPrefix(host, "oauth2.googleapis.com:") {
			sawPostAuthTokenCheck = true
		}
	}
	if !sawGaiaWebview {
		s.Error("Expected mTLS proxy to tunnel accounts.google.com:443, got hosts: ", tunneled)
	}
	if !sawPostAuthTokenCheck {
		s.Error("Expected mTLS proxy to tunnel post-auth C++ token checks (www.googleapis.com / oauth2.googleapis.com), got hosts: ", tunneled)
	}
}

// installSystemSlotClientCert imports certificate.TestCert1().ClientCred into the
// Chaps system TPM token (slot 0) and returns a cleanup function.
func installSystemSlotClientCert(ctx context.Context) (func(context.Context), error) {
	runner := hwseclocal.NewCmdRunner()
	helper, err := hwseclocal.NewHelper(runner)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create hwsec helper")
	}
	chaps, err := pkcs11.NewChaps(ctx, runner, helper.CryptohomeClient())
	if err != nil {
		return nil, errors.Wrap(err, "failed to create Chaps client")
	}

	clientCred := certificate.TestCert1().ClientCred
	_, cleanup, err := chaps.InstallSystemCertKeyPair(ctx, clientCred.PrivateKey, clientCred.Cert, "" /* objID */)
	if err != nil {
		return nil, errors.Wrap(err, "failed to install client cert/key into system slot")
	}
	return cleanup, nil
}

// startMTLSConnectProxy starts a local HTTPS proxy that requires and verifies a client
// certificate signed by certificate.TestCert1().CACred, and tunnels HTTP CONNECT requests.
func startMTLSConnectProxy() (string, string, func() []string, func(), error) {
	caPool := x509.NewCertPool()
	if !caPool.AppendCertsFromPEM([]byte(certificate.TestCert1().CACred.Cert)) {
		return "", "", nil, nil, errors.New("failed to parse TestCert1 CA certificate")
	}

	var mu sync.Mutex
	seenHosts := make(map[string]bool)
	var activeConns []io.Closer
	closed := false

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
			http.Error(w, "client certificate required", http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodConnect {
			http.Error(w, "only CONNECT is supported", http.StatusMethodNotAllowed)
			return
		}

		mu.Lock()
		seenHosts[r.Host] = true
		mu.Unlock()

		upstreamConn, err := net.DialTimeout("tcp", r.Host, 15*time.Second)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}

		hijacker, ok := w.(http.Hijacker)
		if !ok {
			upstreamConn.Close()
			http.Error(w, "hijacking not supported", http.StatusInternalServerError)
			return
		}
		clientConn, clientBuf, err := hijacker.Hijack()
		if err != nil {
			upstreamConn.Close()
			return
		}

		if _, err := clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
			clientConn.Close()
			upstreamConn.Close()
			return
		}

		mu.Lock()
		if closed {
			mu.Unlock()
			clientConn.Close()
			upstreamConn.Close()
			return
		}
		activeConns = append(activeConns, clientConn, upstreamConn)
		mu.Unlock()

		go func() {
			defer upstreamConn.Close()
			defer clientConn.Close()
			_, _ = io.Copy(upstreamConn, clientBuf.Reader)
		}()
		go func() {
			defer upstreamConn.Close()
			defer clientConn.Close()
			_, _ = io.Copy(clientConn, upstreamConn)
		}()
	})

	server := httptest.NewUnstartedServer(handler)
	server.TLS = &tls.Config{
		ClientAuth: tls.RequireAndVerifyClientCert,
		ClientCAs:  caPool,
	}
	server.StartTLS()

	spkiHash := sha256.Sum256(server.Certificate().RawSubjectPublicKeyInfo)
	spkiBase64 := base64.StdEncoding.EncodeToString(spkiHash[:])

	getTunneledHosts := func() []string {
		mu.Lock()
		defer mu.Unlock()
		hosts := make([]string, 0, len(seenHosts))
		for h := range seenHosts {
			hosts = append(hosts, h)
		}
		return hosts
	}

	closeProxy := func() {
		server.Close()
		mu.Lock()
		closed = true
		conns := activeConns
		activeConns = nil
		mu.Unlock()
		for _, c := range conns {
			_ = c.Close()
		}
	}

	return server.Listener.Addr().String(), spkiBase64, getTunneledHosts, closeProxy, nil
}
