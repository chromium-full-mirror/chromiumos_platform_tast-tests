// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package firmware

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"go.chromium.org/tast-tests/cros/common/servo"
)

func TestSHA256FileRange(t *testing.T) {
	img := make([]byte, 512)
	for i := range img {
		img[i] = byte(i)
	}
	path := filepath.Join(t.TempDir(), "ec.bin")
	if err := os.WriteFile(path, img, 0644); err != nil {
		t.Fatalf("writing test image: %v", err)
	}

	wantSum := sha256.Sum256(img[0x80 : 0x80+0x40])
	wantHex := hex.EncodeToString(wantSum[:])

	for _, tc := range []struct {
		name    string
		offset  string
		size    string
		want    string
		wantErr bool
	}{
		{name: "hex range", offset: "0x00000080", size: "0x00000040", want: wantHex},
		{name: "decimal range", offset: "128", size: "64", want: wantHex},
		{name: "out of bounds", offset: "0x1f0", size: "0x40", wantErr: true},
		{name: "zero size", offset: "0x80", size: "0", wantErr: true},
		{name: "negative offset", offset: "-1", size: "0x40", wantErr: true},
		{name: "invalid offset", offset: "abc", size: "0x40", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := sha256FileRange(path, tc.offset, tc.size)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("sha256FileRange(%q, %q) = %q, want error", tc.offset, tc.size, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("sha256FileRange(%q, %q) unexpected error: %v", tc.offset, tc.size, err)
			}
			if string(got) != tc.want {
				t.Fatalf("sha256FileRange(%q, %q) = %q, want %q", tc.offset, tc.size, got, tc.want)
			}
		})
	}
}

func TestECConsoleHashRegexes(t *testing.T) {
	digest := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if m := ecConsoleHashRe.FindStringSubmatch("Digest: " + digest); m == nil || m[1] != digest {
		t.Fatalf("ecConsoleHashRe did not match digest: %v", m)
	}
	if m := ecConsoleHashRe.FindStringSubmatch("Digest: (invalid)"); m == nil || m[1] != "(invalid)" {
		t.Fatalf("ecConsoleHashRe did not match (invalid): %v", m)
	}
	for _, msg := range []string{
		"hash: command not found",
		"Command 'hash' not found or ambiguous.",
	} {
		if !ecConsoleHashNotFoundRe.MatchString(msg) {
			t.Errorf("ecConsoleHashNotFoundRe did not match %q", msg)
		}
	}
	if ecConsoleHashNotFoundRe.MatchString("Digest: " + digest) {
		t.Error("ecConsoleHashNotFoundRe unexpectedly matched digest output")
	}
}

func TestCheckGSCECCommCorruptOutput(t *testing.T) {
	re := regexp.MustCompile(reGSCECCommCorrupt)

	for _, tc := range []struct {
		name    string
		console string
		wantErr bool
	}{
		{
			name:    "cr50_success",
			console: "ec_hash            : LOADED\nboot_mode          : NORMAL\n",
		},
		{
			name:    "ti50_success",
			console: "phase : Bypass\nresponse : none\nEFS2 boot_mode : Verified\n",
		},
		{
			name:    "cr50_ccd_closed",
			console: "CCD is not opened\nAccess Denied\n",
			wantErr: true,
		},
		{
			name:    "cr50_nvmem_error",
			console: "Command returned error 4611\n",
			wantErr: true,
		},
		{
			name:    "cr50_bad_param",
			console: "Parameter 1 invalid\n",
			wantErr: true,
		},
		{
			name:    "cr50_wrong_params",
			console: "Wrong number of params\n",
			wantErr: true,
		},
		{
			name:    "cr50_invalid_arg",
			console: "Invalid argument\n",
			wantErr: true,
		},
		{
			name:    "cr50_command_not_found",
			console: "Command 'ec_comm' not found or ambiguous.\n",
			wantErr: true,
		},
		{
			name:    "ti50_access_denied",
			console: "Access Denied\n",
			wantErr: true,
		},
		{
			name:    "ti50_ccd_access",
			console: "Ccd Access\n",
			wantErr: true,
		},
		{
			name:    "ti50_corrupt_error",
			console: "Could not corrupt EC hash 5\n",
			wantErr: true,
		},
		{
			name:    "ti50_command_failed",
			console: "Command 'ec_comm' failed: ParamCount\n",
			wantErr: true,
		},
		{
			name:    "ti50_command_not_found",
			console: "Not Found\n",
			wantErr: true,
		},
		{
			name:    "ti50_bad_param",
			console: "Param1\n",
			wantErr: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := re.FindStringSubmatch(tc.console)
			if m == nil {
				t.Fatalf("reGSCECCommCorrupt did not match %q", tc.console)
			}
			err := checkGSCECCommCorruptOutput([][]string{m})
			if tc.wantErr && err == nil {
				t.Fatalf("checkGSCECCommCorruptOutput(%q) = nil, want error", m[0])
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("checkGSCECCommCorruptOutput(%q) unexpected error: %v", m[0], err)
			}
		})
	}

	if err := checkGSCECCommCorruptOutput(nil); err == nil {
		t.Error("checkGSCECCommCorruptOutput(nil) = nil, want error")
	}
	if err := checkGSCECCommCorruptOutput([][]string{{}}); err == nil {
		t.Error("checkGSCECCommCorruptOutput([][]string{{}}) = nil, want error")
	}
}

func TestCorruptGSCECHash(t *testing.T) {
	for _, tc := range []struct {
		name       string
		uartResp   string
		faultCmd   bool
		wantErrSub string
	}{
		{
			name:     "success",
			uartResp: "[('EFS2 boot_mode : Verified', 'EFS2 boot_mode : Verified')]",
		},
		{
			name:       "access_denied",
			uartResp:   "[('Access Denied', 'Access Denied')]",
			wantErrSub: "Access Denied",
		},
		{
			name:       "tuple_with_none_capture_groups",
			uartResp:   "[('Param1', 'Param1', 'Param1', None, '1')]",
			wantErrSub: "Param1",
		},
		{
			name:       "servod_fault",
			faultCmd:   true,
			wantErrSub: "running GSC ec_comm corrupt",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := newFakeServod(map[string]string{
				string(servo.GSCUARTRegexp): "None",
				string(servo.GSCUARTCmd):    tc.uartResp,
			})
			fs.onSet = func(ctrl, val string, controls map[string]string) error {
				if ctrl == string(servo.GSCUARTCmd) {
					if val != "ec_comm corrupt" {
						t.Errorf("gsc_uart_cmd = %q; want %q", val, "ec_comm corrupt")
					}
					controls[ctrl] = tc.uartResp
					return nil
				}
				controls[ctrl] = val
				return nil
			}
			if tc.faultCmd {
				fs.faultOn[string(servo.GSCUARTCmd)+":ec_comm corrupt"] = true
			}
			defer fs.close()

			h := NewHelperWithoutDUT("", fs.spec(), "", "")
			if err := h.RequireServo(t.Context()); err != nil {
				t.Fatalf("RequireServo failed: %v", err)
			}
			defer h.CloseServo(context.Background())

			err := corruptGSCECHash(t.Context(), h.Servo)
			if tc.wantErrSub == "" {
				if err != nil {
					t.Fatalf("corruptGSCECHash unexpected error: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantErrSub) {
				t.Fatalf("corruptGSCECHash error = %v; want substring %q", err, tc.wantErrSub)
			}

			fs.mu.Lock()
			gotLog := append([]string(nil), fs.setLog...)
			fs.mu.Unlock()
			if len(gotLog) != 3 {
				t.Fatalf("unexpected setLog (%d entries): %v", len(gotLog), gotLog)
			}
			wantRegexp := string(servo.GSCUARTRegexp) + ":['" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(reGSCECCommCorrupt) + "']"
			if gotLog[0] != wantRegexp {
				t.Errorf("setLog[0] = %q; want %q", gotLog[0], wantRegexp)
			}
			if gotLog[1] != string(servo.GSCUARTCmd)+":ec_comm corrupt" {
				t.Errorf("setLog[1] = %q; want %q", gotLog[1], string(servo.GSCUARTCmd)+":ec_comm corrupt")
			}
			if gotLog[2] != string(servo.GSCUARTRegexp)+":None" {
				t.Errorf("setLog[2] = %q; want %q", gotLog[2], string(servo.GSCUARTRegexp)+":None")
			}
		})
	}
}
