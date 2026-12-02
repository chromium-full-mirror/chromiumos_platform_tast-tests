// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package tape

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func generateTestServiceAccountJSON(t *testing.T, tokenURL string) []byte {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey() failed: %v", err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("x509.MarshalPKCS8PrivateKey() failed: %v", err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})

	sa := map[string]string{
		"type":         "service_account",
		"client_email": "test-sa@example.iam.gserviceaccount.com",
		"private_key":  string(pemBytes),
		"token_uri":    tokenURL,
	}
	b, err := json.Marshal(sa)
	if err != nil {
		t.Fatalf("json.Marshal() failed: %v", err)
	}
	return b
}

func makeFakeJWT() string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"exp":%d}`, time.Now().Add(time.Hour).Unix())))
	return header + "." + claims + ".sig"
}

func TestHostTokenSourcePrefersServiceAccountFile(t *testing.T) {
	var metaCalls int32
	metaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&metaCalls, 1)
		w.Write([]byte("unexpected-metadata-id-token\n"))
	}))
	defer metaSrv.Close()
	t.Setenv(gceMetadataHostEnv, metaSrv.Listener.Addr().String())

	fakeJWT := makeFakeJWT()
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id_token":%q,"token_type":"Bearer","expires_in":3600}`, fakeJWT)
	}))
	defer tokenSrv.Close()

	saPath := filepath.Join(t.TempDir(), "skylab-drone.json")
	if err := os.WriteFile(saPath, generateTestServiceAccountJSON(t, tokenSrv.URL), 0600); err != nil {
		t.Fatalf("os.WriteFile() failed: %v", err)
	}

	ts, err := hostTokenSource(context.Background(), []string{"/nonexistent/missing.json", saPath})
	if err != nil {
		t.Fatalf("hostTokenSource() unexpected error: %v", err)
	}

	tok, err := ts.Token()
	if err != nil {
		t.Fatalf("ts.Token() unexpected error: %v", err)
	}
	if got, want := tok.AccessToken, fakeJWT; got != want {
		t.Errorf("tok.AccessToken = %q, want %q", got, want)
	}
	if got := atomic.LoadInt32(&metaCalls); got != 0 {
		t.Errorf("metadata server call count = %d, want 0 when keyfile exists", got)
	}
}

func TestHostTokenSourceFallsBackToMetadataWhenKeyFileMissing(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if got, want := r.Header.Get("Metadata-Flavor"), "Google"; got != want {
			t.Errorf("Metadata-Flavor header = %q, want %q", got, want)
		}
		if got, want := r.URL.Path, "/computeMetadata/v1/instance/service-accounts/default/identity"; got != want {
			t.Errorf("request path = %q, want %q", got, want)
		}
		if got, want := r.URL.Query().Get("audience"), tapeAudience; got != want {
			t.Errorf("audience query = %q, want %q", got, want)
		}
		if got, want := r.URL.Query().Get("format"), "full"; got != want {
			t.Errorf("format query = %q, want %q", got, want)
		}
		w.Write([]byte("fake-metadata-id-token\n"))
	}))
	defer srv.Close()

	t.Setenv(gceMetadataHostEnv, srv.Listener.Addr().String())

	ts, err := hostTokenSource(context.Background(), []string{"/nonexistent/skylab-drone.json"})
	if err != nil {
		t.Fatalf("hostTokenSource() unexpected error: %v", err)
	}

	tok, err := ts.Token()
	if err != nil {
		t.Fatalf("ts.Token() unexpected error: %v", err)
	}
	if got, want := tok.AccessToken, "fake-metadata-id-token"; got != want {
		t.Errorf("tok.AccessToken = %q, want %q", got, want)
	}
	if got, want := tok.TokenType, "Bearer"; got != want {
		t.Errorf("tok.TokenType = %q, want %q", got, want)
	}
	// ReuseTokenSource should reuse the token fetched during validation in hostTokenSource.
	if got, want := atomic.LoadInt32(&calls), int32(1); got != want {
		t.Errorf("metadata server call count = %d, want %d", got, want)
	}
}

func TestHostTokenSourceSkipsDeprecatedServiceAccount(t *testing.T) {
	deprecatedPath := filepath.Join(t.TempDir(), "service-account-chromeos.json")
	if err := os.WriteFile(deprecatedPath, []byte(`{"invalid":"should not be read"}`), 0600); err != nil {
		t.Fatalf("os.WriteFile() failed: %v", err)
	}
	origDeprecated := deprecatedServiceAccountPath
	deprecatedServiceAccountPath = deprecatedPath
	t.Cleanup(func() { deprecatedServiceAccountPath = origDeprecated })

	metaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("metadata-token-over-deprecated-sa\n"))
	}))
	defer metaSrv.Close()
	t.Setenv(gceMetadataHostEnv, metaSrv.Listener.Addr().String())

	ts, err := hostTokenSource(context.Background(), []string{"/nonexistent/skylab-drone.json", deprecatedPath})
	if err != nil {
		t.Fatalf("hostTokenSource() unexpected error: %v", err)
	}

	tok, err := ts.Token()
	if err != nil {
		t.Fatalf("ts.Token() unexpected error: %v", err)
	}
	if got, want := tok.AccessToken, "metadata-token-over-deprecated-sa"; got != want {
		t.Errorf("tok.AccessToken = %q, want %q", got, want)
	}
}

func TestHostTokenSourceErrorsWhenNoSourceAvailable(t *testing.T) {
	origIsOnGCE := isOnGCE
	isOnGCE = func() bool { return false }
	t.Cleanup(func() { isOnGCE = origIsOnGCE })

	if _, err := hostTokenSource(context.Background(), []string{"/nonexistent/skylab-drone.json"}); err == nil {
		t.Fatal("hostTokenSource() succeeded, want error when metadata and key files are unavailable")
	}
}
