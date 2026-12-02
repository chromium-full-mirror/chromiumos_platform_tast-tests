// Copyright 2022 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package https

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"

	"go.chromium.org/tast-tests/cros/local/certpageutils"
	"go.chromium.org/tast-tests/cros/local/chrome"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/nodewith"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/role"
	"go.chromium.org/tast-tests/cros/local/cryptohome"
	"go.chromium.org/tast/core/errors"
)

const caCommonName = "TastCA"

// The ServerConfiguration structure that stores all information to start the https server.
type ServerConfiguration struct {
	Headers               map[string]string
	ServerKeyPath         string
	ServerCertificatePath string
	HostedFilesBasePath   string
	CaCertificatePath     string
	PatternHandlers       []patternHandler // See HandleFunc().
}

func copyFile(source, destination string) error {
	bytesRead, err := os.ReadFile(source)
	os.WriteFile(destination, bytesRead, 0644)
	if err != nil {
		return errors.Wrap(err, "failed to copy file")
	}
	return nil
}

type handlerFunction func(w http.ResponseWriter, r *http.Request)

type patternHandler struct {
	pattern string
	handler handlerFunction
}

type httpsHandler struct {
	serverID        int
	patternHandlers []patternHandler
}

// HandleFunc sets a custom HTTP handler function for a specific file.
// HandleFunc needs to be called before StartServer(). When the relative path of a requested file exactly matches
// |pattern|, e.g. "/index.html", the server will use the ResponseWriter to set all required HTTPS
// headers and then call the handlerFunction instead of directly serving the requested file.
func (config *ServerConfiguration) HandleFunc(pattern string, fun handlerFunction) {
	config.PatternHandlers = append(config.PatternHandlers, patternHandler{pattern, fun})
}

func (handler httpsHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	for _, server := range servers {
		if server.handler.serverID != handler.serverID {
			continue
		}
		for key, value := range server.ServerConfiguration.Headers {
			w.Header().Set(key, value)
		}
		path := r.URL.String()
		for _, ph := range handler.patternHandlers {
			if ph.pattern == path {
				ph.handler(w, r)
				return
			}
		}
		b, err := os.ReadFile(server.ServerConfiguration.HostedFilesBasePath + "/" + path[1:])
		if err != nil {
			w.WriteHeader(404)
		} else {
			w.WriteHeader(200)
			w.Write([]byte(b))
		}
	}
}

// The Server structure contains all meta data and control objects for a https server.
type Server struct {
	ServerConfiguration ServerConfiguration
	server              *http.Server
	Address             string
	Error               error
	handler             httpsHandler
}

var servers []Server

// Close shuts down a server that was started with the StartServer function.
func (server Server) Close() error {
	return server.server.Close()
}

// StartServer starts up an https server without blocking.
// Returns a Server instance containing
// - the server configuration,
// - the base address,
// - an error object in case the server could not be started.
func StartServer(config ServerConfiguration) Server {
	server := Server{
		ServerConfiguration: config,
		server:              &http.Server{},
		Address:             "",
		Error:               nil,
		handler:             httpsHandler{patternHandlers: config.PatternHandlers, serverID: len(servers)},
	}
	address, err := net.ResolveTCPAddr("tcp", "localhost:0")
	if err != nil {
		server.Error = err
		return server
	}
	listener, err := net.ListenTCP("tcp", address)
	if err != nil {
		server.Error = err
		return server
	}
	server.server.Handler = &server.handler
	go server.server.ServeTLS(listener, config.ServerCertificatePath, config.ServerKeyPath)
	server.Address = fmt.Sprintf("https://localhost:%d", listener.Addr().(*net.TCPAddr).Port)
	servers = append(servers, server)
	return server
}

// ConfigureChromeToAcceptCertificate adds the specified CA certificate to the authorities configuration of chrome.
// The server certificate will then be accepted by chrome without complaining about security.
func ConfigureChromeToAcceptCertificate(ctx context.Context, config ServerConfiguration, cr *chrome.Chrome, tconn *chrome.TestConn) error {
	// Don't add certificate if it already exists.
	if certExists, err := CertificateExists(ctx, cr, tconn, caCommonName); err != nil {
		return errors.Wrap(err, "failed to check if certificate exists")
	} else if certExists {
		return nil
	}

	_, caCertFileName := filepath.Split(config.CaCertificatePath)

	// Copy the certificate file to a local Downloads directory.
	downloadsPath, err := cryptohome.DownloadsPath(ctx, cr.NormalizedUser())
	if err != nil {
		return errors.Wrap(err, "failed to retrieve user's Downloads path")
	}
	certDest := filepath.Join(downloadsPath, caCertFileName)
	if err := copyFile(config.CaCertificatePath, certDest); err != nil {
		return errors.Wrap(err, "failed to copy certificate")
	}

	if err := importCACertificate(ctx, cr, tconn, caCertFileName); err != nil {
		return err
	}

	// Check if addition was successful.
	if certExists, err := CertificateExists(ctx, cr, tconn, caCommonName); err != nil {
		return errors.Wrap(err, "failed to add certificate")
	} else if !certExists {
		return errors.Errorf("failed to add certificate with name %q", caCommonName)
	}

	return nil
}

func importCACertificate(ctx context.Context, cr *chrome.Chrome, tconn *chrome.TestConn, caCertFileName string) error {
	// Open the certificates page directly and close its tab on return so it does not leak across steps.
	conn, err := cr.NewConn(ctx, certpageutils.CertificatesPageURL)
	if err != nil {
		return errors.Wrap(err, "failed to open certificates page")
	}
	defer conn.Close()
	defer conn.CloseTarget(ctx)

	ui := uiauto.New(tconn)
	// chrome://settings/certificates redirects directly to chrome://certificate-manager on ChromeOS.
	if err := certpageutils.ImportCACertNewUI(ctx, ui, caCertFileName); err != nil {
		return errors.Wrap(err, "failed to import CA cert")
	}
	// Wait for the imported certificate to appear before closing the tab; closing the
	// WebContents early destroys UserCertSource and cancels the asynchronous file-dialog import.
	if err := ui.WaitUntilExists(nodewith.NameContaining(caCommonName).Role(role.StaticText))(ctx); err != nil {
		return errors.Wrapf(err, "failed to wait for imported certificate %q to appear", caCommonName)
	}
	// 'Import to Trusted Certificates' inherently trusts the certificate for identifying websites,
	// so no further trust configuration is needed.
	return nil
}

// CertificateExists returns whether the certificate already exists.
func CertificateExists(ctx context.Context, cr *chrome.Chrome, tconn *chrome.TestConn, certName string) (bool, error) {
	// Open the certificates page directly and close its tab on return so it does not leak across checks.
	conn, err := cr.NewConn(ctx, certpageutils.CertificatesPageURL)
	if err != nil {
		return false, errors.Wrap(err, "failed to open certificates page")
	}
	defer conn.Close()
	defer conn.CloseTarget(ctx)

	ui := uiauto.New(tconn)
	// chrome://settings/certificates redirects directly to chrome://certificate-manager on ChromeOS.
	isFound, err := certpageutils.IsCACertOrgExistsNewUI(ctx, ui, certName)
	if err != nil {
		return false, errors.Wrap(err, "failed to check if cert org exists")
	}
	// Based on IsCACertOrgExistsNewUI, the cert details aren't accurately scanned, just if the org is there.
	return isFound, nil
}
