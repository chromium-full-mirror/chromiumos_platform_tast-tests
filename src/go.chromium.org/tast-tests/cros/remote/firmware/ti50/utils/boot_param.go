// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package utils

import (
	"bytes"
	"encoding/binary"

	"go.chromium.org/tast/core/errors"
)

const (
	// BootParamVersionedSeedCompat is the DTB compatible string for the
	// persistent versioned_seed blob inside BootParam ReservedMem.
	BootParamVersionedSeedCompat = "google,versioned-seed"

	bootParamReservedMemKey  = 5
	resMemDesktopTrustyVM    = "desktop-trusty"
	resMemHeaderEntrySize    = 20
	resMemExpectedFlags      = 1
	versionedSeedKeyBytes    = 32
	expectedVersionedSeedVer = uint32(2)
)

var resMemSizes = map[string]int{
	"google,early-entropy":       64,
	"google,session-key-seed":    32,
	"google,auth-token-key-seed": 32,
	BootParamVersionedSeedCompat: versionedSeedKeyBytes + 4,
}

// ParseBootParamReservedMem extracts CBOR key 5 (ReservedMem) from a BootParam
// v1 structure and validates all four desktop-trusty pvmfw entries, returning
// each blob keyed by its DTB compatible string.
func ParseBootParamReservedMem(bootParamBin []byte) (map[string][]byte, error) {
	resMemBytes, err := bootParamResMem(bootParamBin)
	if err != nil {
		return nil, err
	}
	return parseReservedMem(resMemBytes)
}

// bootParamResMem returns CBOR key 5 (ReservedMem) from a BootParam v1 map.
func bootParamResMem(bin []byte) ([]byte, error) {
	c := newCborChecker(bin)
	if err := c.checkHeaderMajor(cborMajorMap); err != nil {
		return nil, err
	}
	n, err := c.headerValue()
	if err != nil {
		return nil, err
	}
	for range n {
		if err := c.checkHeaderMajor(cborMajorUint); err != nil {
			return nil, err
		}
		key, err := c.headerValue()
		if err != nil {
			return nil, err
		}
		if key == bootParamReservedMemKey {
			return c.bytes()
		}
		if _, err := c.takeItemAsCbor(); err != nil {
			return nil, err
		}
	}
	return nil, errors.New("BootParam has no ReservedMem (key 5)")
}

func readNullTerminatedString(payload []byte, offset uint32) (string, error) {
	if uint64(offset) >= uint64(len(payload)) {
		return "", errors.Errorf("string offset %d out of range (len=%d)", offset, len(payload))
	}
	tail := payload[offset:]
	end := bytes.IndexByte(tail, 0)
	if end < 0 {
		return "", errors.Errorf("string at offset %d is not null-terminated", offset)
	}
	return string(tail[:end]), nil
}

func isAllZero(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}

// parseReservedMemEntry decodes one 20-byte pvmfw_cfg_rmem_hdr entry.
// Every entry has its strings and blob bounds validated; entries matching a
// required desktop-trusty compat string in resMemSizes are also checked for
// flags, VM name, exact size, non-zero secret contents, and version. Unknown
// entries (such as optional google,ids) return an empty compat string so the
// caller skips them.
func parseReservedMemEntry(hdr, payload []byte) (string, []byte, error) {
	vmNameOff := binary.LittleEndian.Uint32(hdr[0:4])
	blobOff := binary.LittleEndian.Uint32(hdr[4:8])
	blobSize := binary.LittleEndian.Uint32(hdr[8:12])
	compatOff := binary.LittleEndian.Uint32(hdr[12:16])
	flags := binary.LittleEndian.Uint32(hdr[16:20])

	vmName, err := readNullTerminatedString(payload, vmNameOff)
	if err != nil {
		return "", nil, errors.Wrap(err, "read vm_name")
	}
	compat, err := readNullTerminatedString(payload, compatOff)
	if err != nil {
		return "", nil, errors.Wrap(err, "read compat")
	}
	blobEnd := uint64(blobOff) + uint64(blobSize)
	if blobEnd > uint64(len(payload)) {
		return "", nil, errors.Errorf("%q blob [%d:%d] out of bounds (payload len=%d)", compat, blobOff, blobEnd, len(payload))
	}
	wantSize, required := resMemSizes[compat]
	if !required {
		return "", nil, nil
	}
	if flags != resMemExpectedFlags {
		return "", nil, errors.Errorf("%q flags=%d, want %d", compat, flags, resMemExpectedFlags)
	}
	if vmName != resMemDesktopTrustyVM {
		return "", nil, errors.Errorf("%q vm_name=%q, want %q", compat, vmName, resMemDesktopTrustyVM)
	}
	if uint64(blobSize) != uint64(wantSize) {
		return "", nil, errors.Errorf("%q size=%d, want %d", compat, blobSize, wantSize)
	}
	blob := bytes.Clone(payload[blobOff:blobEnd])
	if err := validateReservedMemBlob(compat, blob); err != nil {
		return "", nil, err
	}
	return compat, blob, nil
}

func validateReservedMemBlob(compat string, blob []byte) error {
	secret := blob
	if compat == BootParamVersionedSeedCompat {
		secret = blob[:versionedSeedKeyBytes]
		ver := binary.LittleEndian.Uint32(blob[versionedSeedKeyBytes:])
		if ver != expectedVersionedSeedVer {
			return errors.Errorf("%s version=%d, want %d", compat, ver, expectedVersionedSeedVer)
		}
	}
	if isAllZero(secret) {
		return errors.Errorf("%s is all zeros", compat)
	}
	return nil
}

func parseReservedMem(resMemBytes []byte) (map[string][]byte, error) {
	if len(resMemBytes) < 4 {
		return nil, errors.Errorf("ReservedMem too short: %d bytes", len(resMemBytes))
	}
	count := binary.LittleEndian.Uint32(resMemBytes[0:4])
	if int(count) < len(resMemSizes) {
		return nil, errors.Errorf("ReservedMem count=%d, want at least %d", count, len(resMemSizes))
	}
	payloadBase := uint64(4) + uint64(count)*resMemHeaderEntrySize
	if uint64(len(resMemBytes)) < payloadBase {
		return nil, errors.Errorf("ReservedMem truncated headers: need %d bytes, have %d", payloadBase, len(resMemBytes))
	}

	payload := resMemBytes[payloadBase:]
	blobs := make(map[string][]byte, len(resMemSizes))
	for i := range int(count) {
		off := 4 + i*resMemHeaderEntrySize
		compat, blob, err := parseReservedMemEntry(resMemBytes[off:off+resMemHeaderEntrySize], payload)
		if err != nil {
			return nil, errors.Wrapf(err, "entry %d", i)
		}
		if compat == "" {
			continue
		}
		if _, dup := blobs[compat]; dup {
			return nil, errors.Errorf("entry %d: duplicate ReservedMem entry %q", i, compat)
		}
		blobs[compat] = blob
	}
	if len(blobs) != len(resMemSizes) {
		return nil, errors.Errorf("ReservedMem missing required entries: got %d, want %d", len(blobs), len(resMemSizes))
	}
	return blobs, nil
}
