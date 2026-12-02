// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package firmware

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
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
