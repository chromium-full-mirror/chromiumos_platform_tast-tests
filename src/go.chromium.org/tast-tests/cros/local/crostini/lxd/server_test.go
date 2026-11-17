// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package lxd

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestMakeImagesJSONItems(t *testing.T) {
	dir := t.TempDir()
	metadataPath := filepath.Join(dir, "lxd.tar.xz")
	rootfsPath := filepath.Join(dir, "rootfs.squashfs")

	// Use non-64-byte-aligned sizes spanning multiple io.Copy chunks so SHA-256
	// block boundaries straddle metadata and rootfs in the combined digest.
	metadataBytes := bytes.Repeat([]byte("meta-"), 21)    // 105 bytes
	rootfsBytes := bytes.Repeat([]byte("rootfs-"), 10003) // 70,021 bytes

	if err := os.WriteFile(metadataPath, metadataBytes, 0600); err != nil {
		t.Fatalf("os.WriteFile(%q) failed: %v", metadataPath, err)
	}
	if err := os.WriteFile(rootfsPath, rootfsBytes, 0600); err != nil {
		t.Fatalf("os.WriteFile(%q) failed: %v", rootfsPath, err)
	}

	testProduct := product("fakeversion", "arm64")
	items, err := makeImagesJSONItems(metadataPath, rootfsPath, testProduct)
	if err != nil {
		t.Fatalf("makeImagesJSONItems(%q, %q, %q) failed: %v", metadataPath, rootfsPath, testProduct, err)
	}

	wantMetaSum := sha256.Sum256(metadataBytes)
	wantRootfsSum := sha256.Sum256(rootfsBytes)
	combinedBytes := append(append([]byte(nil), metadataBytes...), rootfsBytes...)
	wantCombinedSum := sha256.Sum256(combinedBytes)

	productPrefix := "images/debian/fakeversion/arm64/default/" + fakeVersionName + "/"
	want := map[string]*imagesJSONItem{
		"lxd.tar.xz": {
			Path:                   productPrefix + "lxd.tar.xz",
			Size:                   len(metadataBytes),
			Ftype:                  "lxd.tar.xz",
			Sha256:                 hex.EncodeToString(wantMetaSum[:]),
			CombinedSquashFsSha256: hex.EncodeToString(wantCombinedSum[:]),
		},
		"root.squashfs": {
			Path:   productPrefix + "rootfs.squashfs",
			Size:   len(rootfsBytes),
			Ftype:  "squashfs",
			Sha256: hex.EncodeToString(wantRootfsSum[:]),
		},
	}
	if diff := cmp.Diff(want, items); diff != "" {
		t.Errorf("makeImagesJSONItems(%q, %q, %q) mismatch (-want +got):\n%s", metadataPath, rootfsPath, testProduct, diff)
	}

	missingPath := filepath.Join(dir, "missing")
	for _, tc := range []struct {
		meta, rootfs string
	}{
		{meta: missingPath, rootfs: rootfsPath},
		{meta: metadataPath, rootfs: missingPath},
	} {
		if got, err := makeImagesJSONItems(tc.meta, tc.rootfs, testProduct); err == nil { // if NO error
			t.Errorf("makeImagesJSONItems(%q, %q, %q) = (%v, nil), want non-nil error", tc.meta, tc.rootfs, testProduct, got)
		}
	}
}
