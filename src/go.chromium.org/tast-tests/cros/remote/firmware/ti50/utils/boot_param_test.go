// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package utils

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

type testResMemEntry struct {
	compat string
	data   []byte
}

func buildTestResMem(entries ...testResMemEntry) []byte {
	var blobs, stringsBuf, out bytes.Buffer
	type offsets struct{ off, size uint32 }
	blobMeta := make([]offsets, len(entries))
	for i, e := range entries {
		blobMeta[i] = offsets{uint32(blobs.Len()), uint32(len(e.data))}
		blobs.Write(e.data)
	}

	appendStr := func(s string) uint32 {
		off := uint32(blobs.Len() + stringsBuf.Len())
		stringsBuf.WriteString(s)
		stringsBuf.WriteByte(0)
		return off
	}
	vmOff := appendStr(resMemDesktopTrustyVM)

	writeU32 := func(v uint32) {
		var b [4]byte
		binary.LittleEndian.PutUint32(b[:], v)
		out.Write(b[:])
	}
	writeU32(uint32(len(entries)))
	for i, e := range entries {
		writeU32(vmOff)
		writeU32(blobMeta[i].off)
		writeU32(blobMeta[i].size)
		writeU32(appendStr(e.compat))
		writeU32(resMemExpectedFlags)
	}
	out.Write(blobs.Bytes())
	out.Write(stringsBuf.Bytes())
	return out.Bytes()
}

func buildTestBootParam(resMem []byte) []byte {
	var out bytes.Buffer
	out.Write([]byte{cborMajorMap | 3, cborMajorUint | 1, cborMajorUint | 1})
	out.Write([]byte{cborMajorUint | 4, cborMajorBstr | 1, 0xaa})
	out.Write([]byte{cborMajorUint | 5, cborMajorBstr | 25})
	var l [2]byte
	binary.BigEndian.PutUint16(l[:], uint16(len(resMem)))
	out.Write(l[:])
	out.Write(resMem)
	return out.Bytes()
}

func seqBytes(start byte, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = start + byte(i)
	}
	return b
}

func versionedSeedBlob(seed []byte, ver uint32) []byte {
	out := append(bytes.Clone(seed), 0, 0, 0, 0)
	binary.LittleEndian.PutUint32(out[len(seed):], ver)
	return out
}

func defaultTestResMemEntries() []testResMemEntry {
	return []testResMemEntry{
		{"google,early-entropy", seqBytes(0x10, 64)},
		{"google,session-key-seed", seqBytes(0x50, 32)},
		{"google,auth-token-key-seed", seqBytes(0x70, 32)},
		{BootParamVersionedSeedCompat, versionedSeedBlob(seqBytes(0x90, 32), expectedVersionedSeedVer)},
	}
}

func TestParseBootParamReservedMemValid(t *testing.T) {
	base := defaultTestResMemEntries()
	withExtra := append(append([]testResMemEntry{}, base...), testResMemEntry{"google,ids", []byte{1, 2, 3, 4}})

	for _, tc := range []struct {
		name    string
		entries []testResMemEntry
	}{
		{"four_entries", base},
		{"extra_optional_entry", withExtra},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseBootParamReservedMem(buildTestBootParam(buildTestResMem(tc.entries...)))
			if err != nil {
				t.Fatalf("ParseBootParamReservedMem failed: %v", err)
			}
			for _, want := range base {
				if !bytes.Equal(got[want.compat], want.data) {
					t.Errorf("%s mismatch: got %x want %x", want.compat, got[want.compat], want.data)
				}
			}
		})
	}
}

func TestParseBootParamReservedMemErrors(t *testing.T) {
	base := defaultTestResMemEntries()
	validResMem := buildTestResMem(base...)

	withOverride := func(idx int, data []byte) []byte {
		entries := append([]testResMemEntry{}, base...)
		entries[idx].data = data
		return buildTestResMem(entries...)
	}

	// Corrupt entry 0's blob_offset to point past the payload end.
	oobResMem := bytes.Clone(validResMem)
	binary.LittleEndian.PutUint32(oobResMem[8:12], 0xffff)

	// Point entry 2's compat_offset to entry 1's compat string (duplicate compat).
	dupCompatResMem := bytes.Clone(validResMem)
	copy(dupCompatResMem[4+2*resMemHeaderEntrySize+12:4+2*resMemHeaderEntrySize+16],
		validResMem[4+resMemHeaderEntrySize+12:4+resMemHeaderEntrySize+16])

	errCases := []struct {
		name    string
		resMem  []byte
		wantErr string
	}{
		{"wrong_versioned_seed_version", withOverride(3, versionedSeedBlob(seqBytes(0x90, 32), 1)), "version=1"},
		{"all_zero_versioned_seed", withOverride(3, versionedSeedBlob(make([]byte, 32), expectedVersionedSeedVer)), "google,versioned-seed is all zeros"},
		{"all_zero_session_seed", withOverride(1, make([]byte, 32)), "google,session-key-seed is all zeros"},
		{"oob_blob_offset", oobResMem, "out of bounds"},
		{"duplicate_compat", dupCompatResMem, "duplicate ReservedMem entry"},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseBootParamReservedMem(buildTestBootParam(tc.resMem))
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("got err=%v, want substring %q", err, tc.wantErr)
			}
		})
	}
}
