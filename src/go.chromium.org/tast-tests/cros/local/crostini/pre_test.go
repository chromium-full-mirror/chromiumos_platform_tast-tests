// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package crostini

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"golang.org/x/sys/unix"

	"go.chromium.org/tast-tests/cros/local/crostini/ui/settings"
	"go.chromium.org/tast-tests/cros/local/vm"
)

func TestFormatStatfsUsageLines(t *testing.T) {
	const blocksPerGiB = (1024 * 1024 * 1024) / 4096

	for _, tc := range []struct {
		name      string
		stateful  unix.Statfs_t
		encrypted unix.Statfs_t
		want      []string
	}{
		{
			name:      "distinct_sizes",
			stateful:  unix.Statfs_t{Bsize: 4096, Blocks: 50 * blocksPerGiB, Bfree: 40 * blocksPerGiB},
			encrypted: unix.Statfs_t{Bsize: 4096, Blocks: 15 * blocksPerGiB, Bfree: 12 * blocksPerGiB},
			want: []string{
				"Disk usage report:",
				"  stateful:   10.0 GB /  50.0 GB ( 40.0 GB free)",
				"  encrypted:   3.0 GB /  15.0 GB ( 12.0 GB free)",
			},
		},
		{
			name:      "blocks_equal_bfree",
			stateful:  unix.Statfs_t{Bsize: 4096, Blocks: 8 * blocksPerGiB, Bfree: 8 * blocksPerGiB},
			encrypted: unix.Statfs_t{Bsize: 4096, Blocks: 4 * blocksPerGiB, Bfree: 4 * blocksPerGiB},
			want: []string{
				"Disk usage report:",
				"  stateful:    0.0 GB /   8.0 GB (  8.0 GB free)",
				"  encrypted:   0.0 GB /   4.0 GB (  4.0 GB free)",
			},
		},
		{
			name:      "blocks_less_than_bfree",
			stateful:  unix.Statfs_t{Bsize: 4096, Blocks: 2 * blocksPerGiB, Bfree: 5 * blocksPerGiB},
			encrypted: unix.Statfs_t{Bsize: 4096, Blocks: 1 * blocksPerGiB, Bfree: 3 * blocksPerGiB},
			want: []string{
				"Disk usage report:",
				"  stateful:    0.0 GB /   2.0 GB (  5.0 GB free)",
				"  encrypted:   0.0 GB /   1.0 GB (  3.0 GB free)",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := formatStatfsUsageLines(tc.stateful, tc.encrypted)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("formatStatfsUsageLines(%+v, %+v) mismatch (-want +got):\n%s", tc.stateful, tc.encrypted, diff)
			}
		})
	}
}

func TestReportDiskUsageForRoots(t *testing.T) {
	statefulDir := t.TempDir()
	encryptedDir := t.TempDir()

	lines, err := formatDiskUsageLines(statefulDir, encryptedDir)
	if err != nil {
		t.Fatalf("formatDiskUsageLines(%q, %q) failed: %v", statefulDir, encryptedDir, err)
	}
	if len(lines) != 3 {
		t.Fatalf("formatDiskUsageLines(%q, %q) returned %d lines (%q); want 3", statefulDir, encryptedDir, len(lines), lines)
	}
	if lines[0] != "Disk usage report:" {
		t.Errorf("formatDiskUsageLines(%q, %q)[0] = %q; want %q", statefulDir, encryptedDir, lines[0], "Disk usage report:")
	}
	if !strings.HasPrefix(lines[1], "  stateful:  ") || !strings.HasSuffix(lines[1], " free)") {
		t.Errorf("formatDiskUsageLines(%q, %q)[1] = %q; want prefix %q and suffix %q", statefulDir, encryptedDir, lines[1], "  stateful:  ", " free)")
	}
	if !strings.HasPrefix(lines[2], "  encrypted: ") || !strings.HasSuffix(lines[2], " free)") {
		t.Errorf("formatDiskUsageLines(%q, %q)[2] = %q; want prefix %q and suffix %q", statefulDir, encryptedDir, lines[2], "  encrypted: ", " free)")
	}

	if err := reportDiskUsageForRoots(context.Background(), statefulDir, encryptedDir); err != nil {
		t.Errorf("reportDiskUsageForRoots(%q, %q) failed: %v", statefulDir, encryptedDir, err)
	}

	missingStateful := filepath.Join(t.TempDir(), "missing-stateful")
	if err := reportDiskUsageForRoots(context.Background(), missingStateful, encryptedDir); err == nil || !strings.Contains(err.Error(), missingStateful) {
		t.Errorf("reportDiskUsageForRoots(%q, %q) = %v; want error containing %q", missingStateful, encryptedDir, err, missingStateful)
	}
	missingEncrypted := filepath.Join(t.TempDir(), "missing-encrypted")
	if err := reportDiskUsageForRoots(context.Background(), statefulDir, missingEncrypted); err == nil || !strings.Contains(err.Error(), missingEncrypted) {
		t.Errorf("reportDiskUsageForRoots(%q, %q) = %v; want error containing %q", statefulDir, missingEncrypted, err, missingEncrypted)
	}
}

type stubTestingState struct {
	dataDir string
}

func (s stubTestingState) DataPath(p string) string {
	return filepath.Join(s.dataDir, p)
}

func TestGetInstallerOptions(t *testing.T) {
	st := stubTestingState{dataDir: "/tmp/tast-data"}

	for _, tc := range []struct {
		name           string
		largeContainer bool
		wantMinDisk    uint64
		wantSoftMin    bool
		wantRootfsSub  string
	}{
		{
			name:           "regular",
			largeContainer: false,
			wantMinDisk:    0,
			wantSoftMin:    false,
			wantRootfsSub:  "crostini_test_container_rootfs_bookworm_",
		},
		{
			name:           "large_container",
			largeContainer: true,
			wantMinDisk:    8 * settings.SizeGB,
			wantSoftMin:    true,
			wantRootfsSub:  "crostini_app_test_container_rootfs_bookworm_",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := GetInstallerOptions(st, vm.DebianBookworm, tc.largeContainer, "testuser")
			if got.MinDiskSize != tc.wantMinDisk {
				t.Errorf("GetInstallerOptions(largeContainer=%t).MinDiskSize = %d, want %d", tc.largeContainer, got.MinDiskSize, tc.wantMinDisk)
			}
			if got.IsSoftMinimum != tc.wantSoftMin {
				t.Errorf("GetInstallerOptions(largeContainer=%t).IsSoftMinimum = %t, want %t", tc.largeContainer, got.IsSoftMinimum, tc.wantSoftMin)
			}
			if !strings.Contains(got.ContainerRootfsPath, tc.wantRootfsSub) {
				t.Errorf("GetInstallerOptions(largeContainer=%t).ContainerRootfsPath = %q, want substring %q", tc.largeContainer, got.ContainerRootfsPath, tc.wantRootfsSub)
			}
		})
	}
}
