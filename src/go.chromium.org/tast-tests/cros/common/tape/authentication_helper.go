// Copyright 2022 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package tape

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cloud.google.com/go/compute/metadata"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"

	"go.chromium.org/tast/core/dut"
	"go.chromium.org/tast/core/errors"
	"go.chromium.org/tast/core/ssh/linuxssh"
	"go.chromium.org/tast/core/testing"
)

// AuthenticationConfigJSONVar holds the name of the variable which stores
// the authentication config variables for TAPE.
const AuthenticationConfigJSONVar = "tape.authentication_config_json"

// LocalRefreshTokenVar holds the name of the variable which stores the
// local refresh Token for TAPE authentication.
const LocalRefreshTokenVar = "tape.local_refresh_token"

// dutTokenFilePath stores the path to the file on device which holds the authorization code
// which is used to authenticate with TAPE.
const dutTokenFilePath = "/tmp/tape_auth_token.json"

// AuthenticationConfig represents the data that's stored in the AuthenticationConfigJSONVar.
type AuthenticationConfig struct {
	ClientID                     string   `json:"client_id"`
	ClientSecret                 string   `json:"client_secret"`
	DroneServiceAccountLocations []string `json:"drone_service_account_locations"`
}

type tapeBaseFixt struct {
	authenticationConfigJSON string
	localRefreshToken        string
}

// NewBaseTapeFixture creates a base fixture that loads service accounts needed
// by tape from the remote host to the DUT. This fixture must be instantiated
// and extended by any test that uses TAPE. Credentials are refreshed every test
// and a valid token is written to a location on the DUT. TAPE looks for that token
// when making requests to the API.
//
// Note that tests must be < 60 minutes
// in order to use TAPE. Otherwise, when run on the server, the token will expire
// after 60 minutes and not get refreshed.
func NewBaseTapeFixture() *tapeBaseFixt {
	return &tapeBaseFixt{}
}

func (f *tapeBaseFixt) SetUp(ctx context.Context, s *testing.FixtState) interface{} {
	if ProvidedAccount.Value() != "" {
		return nil
	}
	// Save off variable data since it can't be accessed in the pre or post test functions.
	if configJSON, ok := s.Var(AuthenticationConfigJSONVar); !ok {
		s.Fatal("Authentication config variable not set")
	} else {
		f.authenticationConfigJSON = configJSON
	}

	f.localRefreshToken, _ = s.Var(LocalRefreshTokenVar)
	if err := writeToken2Device(ctx, *s.DUT(), f.authenticationConfigJSON, f.localRefreshToken); err != nil {
		s.Fatal("Failed to write token to device: ", err)
	}

	return nil
}
func (f *tapeBaseFixt) TearDown(ctx context.Context, s *testing.FixtState) {
	// TODO(b/204845193): workaround as fixture do not recover connection.
	if err := s.DUT().Connect(ctx); err != nil {
		s.Fatal("Failed to reconnect to DUT: ", err)
	}

	// Remove the Token file.
	if ProvidedAccount.Value() == "" {
		if _, err := s.DUT().Conn().CommandContext(ctx, "rm", "-f", dutTokenFilePath).Output(); err != nil {
			s.Fatal("Failed to remove Token file: ", err)
		}
	}
}
func (f *tapeBaseFixt) Reset(ctx context.Context) error { return nil }
func (f *tapeBaseFixt) PreTest(ctx context.Context, s *testing.FixtTestState) {
	if ProvidedAccount.Value() != "" {
		return
	}
	if err := writeToken2Device(ctx, *s.DUT(), f.authenticationConfigJSON, f.localRefreshToken); err != nil {
		s.Fatal("Failed to write token to device: ", err)
	}
}
func (f *tapeBaseFixt) PostTest(ctx context.Context, s *testing.FixtTestState) {}

const (
	gceMetadataHostEnv = "GCE_METADATA_HOST"
	// metadataTokenRefreshWindow is the cached lifetime for metadata OIDC tokens
	// so oauth2.ReuseTokenSource refreshes them well before their 1h expiry.
	metadataTokenRefreshWindow = 45 * time.Minute
)

// isOnGCE reports whether GCE or LUCI metadata is available. Overridden in unit tests.
var isOnGCE = func() bool {
	return os.Getenv(gceMetadataHostEnv) != "" || metadata.OnGCE()
}

// deprecatedServiceAccountPath is skipped by hostTokenSource so CloudBots and
// VMLab switch to metadata server OIDC tokens immediately even while tape.yaml
// or release branches still list service-account-chromeos.json. Overridden in
// unit tests.
var deprecatedServiceAccountPath = "/creds/service_accounts/service-account-chromeos.json"

type metadataIDTokenSource struct {
	audience string
	client   *metadata.Client
}

func newMetadataIDTokenSource(audience string) oauth2.TokenSource {
	return oauth2.ReuseTokenSource(nil, &metadataIDTokenSource{
		audience: audience,
		client:   metadata.NewClient(nil),
	})
}

func (m *metadataIDTokenSource) Token() (*oauth2.Token, error) {
	suffix := "instance/service-accounts/default/identity?audience=" + url.QueryEscape(m.audience) + "&format=full"
	idToken, err := m.client.Get(suffix)
	if err != nil {
		return nil, errors.Wrap(err, "failed to fetch OIDC token from metadata server")
	}
	idToken = strings.TrimSpace(idToken)
	if idToken == "" {
		return nil, errors.New("metadata server returned an empty OIDC token")
	}
	return &oauth2.Token{
		AccessToken: idToken,
		TokenType:   "Bearer",
		Expiry:      time.Now().Add(metadataTokenRefreshWindow),
	}, nil
}

// hostTokenSource returns an oauth2.TokenSource for authenticating to TAPE from
// the test runner host. It prefers non-deprecated service account key files at
// keyFilePaths (keeping on-prem Anthos drones, Satlab/S4P, and PVS on
// skylab-drone.json) and falls back to OIDC ID tokens from the metadata server
// (such as LUCI's GCE_METADATA_HOST server on CloudBots and VMLab).
func hostTokenSource(ctx context.Context, keyFilePaths []string) (oauth2.TokenSource, error) {
	for _, path := range keyFilePaths {
		if path == "" || filepath.Clean(path) == deprecatedServiceAccountPath {
			continue
		}
		if _, err := os.Stat(path); err != nil {
			continue
		}
		testing.ContextLogf(ctx, "Using service account credentials for TAPE authentication: %s", path)
		sa, err := os.ReadFile(path)
		if err != nil {
			return nil, errors.Wrapf(err, "failed to read content of service account located at: %s", path)
		}
		ts, err := createTokenSource(ctx, sa)
		if err != nil {
			return nil, errors.Wrapf(err, "failed to create Token source from service account located at: %s", path)
		}
		return ts, nil
	}

	if isOnGCE() {
		ts := newMetadataIDTokenSource(tapeAudience)
		if _, err := ts.Token(); err != nil {
			return nil, errors.Wrap(err, "failed to find credentials for TAPE authentication")
		}
		testing.ContextLog(ctx, "Using metadata server OIDC token for TAPE authentication")
		return ts, nil
	}

	return nil, errors.New("failed to find a service account or metadata server to use for authentication")
}

func writeToken2Device(ctx context.Context, dut dut.DUT, authConfig, localRefreshToken string) error {
	// Parse the configuration variable.
	var config AuthenticationConfig
	if err := json.Unmarshal([]byte(authConfig), &config); err != nil {
		return errors.Wrap(err, "failed to unmarshal config")
	}

	// Clear out the path where the Token will live on the DUT.
	if _, err := dut.Conn().CommandContext(ctx, "rm", "-f", dutTokenFilePath).Output(); err != nil {
		return errors.Wrap(err, "failed to remove existing token file")
	}

	// Get a token source to use for authentication based on the provided information.
	var tokenJSON []byte
	if TapeToken.Value() != "" {
		tokenJSON = []byte(TapeToken.Value())
	} else {
		var tokenSource oauth2.TokenSource
		var err error
		if localRefreshToken != "" {
			// If any local credentials were provided, write them directly.
			testing.ContextLog(ctx, "Using user credentials for TAPE authentication")
			tokenSource = oauth2.ReuseTokenSource(nil, &jwtToken{
				conf: &oauth2.Config{
					ClientID:     config.ClientID,
					ClientSecret: config.ClientSecret,
					Endpoint:     google.Endpoint,
					RedirectURL:  "urn:ietf:wg:oauth:2.0:oob",
					Scopes:       []string{"openid email"},
				},
				audience: tapeAudience,
				refresh: &oauth2.Token{
					TokenType:    "Bearer",
					RefreshToken: localRefreshToken,
				},
			})
		} else {
			tokenSource, err = hostTokenSource(ctx, config.DroneServiceAccountLocations)
			if err != nil {
				return err
			}
		}

		// Make sure the Token source was set.
		if tokenSource == nil {
			return errors.New("failed to create a token source for TAPE")
		}

		// Serialize the content.
		t, err := tokenSource.Token()
		if err != nil {
			return errors.Wrap(err, "failed to create a Token for the provided Token source")
		}

		tokenJSON, err = json.Marshal(t)
		if err != nil {
			return errors.Wrap(err, "failed to marshal Token")
		}
	}
	if err := linuxssh.WriteFile(ctx, dut.Conn(), dutTokenFilePath, tokenJSON, 0644); err != nil {
		return errors.Wrap(err, "failed to write local refresh Token to DUT")
	}
	return nil
}
