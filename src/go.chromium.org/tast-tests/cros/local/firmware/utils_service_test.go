// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package firmware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/google/go-cmp/cmp"

	fwpb "go.chromium.org/tast-tests/cros/services/cros/firmware"
)

func TestGetAPCandidateURLs(t *testing.T) {
	for index, td := range []struct {
		url, board, model string
		config            *fwpb.FirmwareBuildTargetsResponse
		expected          []imageCandidate
	}{
		{
			"gs://chromeos-image-archive/firmware-ap-postsubmit/R150-16689.0.0-84695-8681180813530564017/tanjiro/firmware_from_source.tar.bz2",
			"tanjiro",
			"sapphire",
			&fwpb.FirmwareBuildTargetsResponse{
				CorebootName:        "sapphire",
				StandaloneEcName:    "sapphire",
				LegacyEcName:        "sapphire",
				FirmwareManifestKey: "sapphire",
			},
			[]imageCandidate{
				{
					GSURL:     "gs://firmware-image-archive/tanjiro/firmware-ap-postsubmit/16689.0.0/sapphire.16689.0.0.tar.bz2",
					Filenames: []string{"image-sapphire.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-ap-postsubmit/16689.0.0/sapphire.16689.0.0.tar.bz2",
					Filenames: []string{"image-sapphire.bin", "image.bin"},
				},
				{
					GSURL: "gs://chromeos-image-archive/firmware-ap-postsubmit/R150-16689.0.0-84695-8681180813530564017/tanjiro/firmware_from_source.tar.bz2",
					Filenames: []string{
						"image-sapphire.bin", "image-sapphire.bin", "image-tanjiro.bin", "image.bin",
						"bios.bin",
					},
				},
			},
		},
		{
			"gs://firmware-image-archive/firmware-skywalker-16378.B/16378.100.0/",
			"skywalker",
			"obiwan",
			&fwpb.FirmwareBuildTargetsResponse{
				CorebootName:        "obiwan",
				StandaloneEcName:    "obiwan",
				LegacyEcName:        "obiwan",
				FirmwareManifestKey: "obiwan",
			},
			[]imageCandidate{
				{
					GSURL:     "gs://firmware-image-archive/skywalker/firmware-skywalker-16378.B/16378.100.0/obiwan.16378.100.0.tar.bz2",
					Filenames: []string{"image-obiwan.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-skywalker-16378.B/16378.100.0/obiwan.16378.100.0.tar.bz2",
					Filenames: []string{"image-obiwan.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/skywalker/firmware-skywalker-16378.B/16378.100.0/Obiwan.16378.100.0.tbz2",
					Filenames: []string{"image-obiwan.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-skywalker-16378.B/16378.100.0/Obiwan.16378.100.0.tbz2",
					Filenames: []string{"image-obiwan.bin", "image.bin"},
				},
			},
		},
		// Trailing -branch suffix must be stripped when building firmware-image-archive paths (b/594867851).
		{
			"gs://firmware-image-archive/firmware-nissa-15217.1193.B-branch/R109-15217.1193.15-1-8682007339977041537/nissa/firmware_from_source.tar.bz2",
			"nissa",
			"guren",
			&fwpb.FirmwareBuildTargetsResponse{
				CorebootName:        "guren",
				StandaloneEcName:    "guren",
				LegacyEcName:        "guren",
				FirmwareManifestKey: "guren",
			},
			[]imageCandidate{
				{
					GSURL:     "gs://firmware-image-archive/nissa/firmware-nissa-15217.1193.B/15217.1193.15/guren.15217.1193.15.tar.bz2",
					Filenames: []string{"image-guren.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-nissa-15217.1193.B/15217.1193.15/guren.15217.1193.15.tar.bz2",
					Filenames: []string{"image-guren.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/nissa/firmware-nissa-15217.1193.B/15217.1193.15/Guren.15217.1193.15.tbz2",
					Filenames: []string{"image-guren.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-nissa-15217.1193.B/15217.1193.15/Guren.15217.1193.15.tbz2",
					Filenames: []string{"image-guren.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-nissa-15217.1193.B-branch/R109-15217.1193.15-1-8682007339977041537/nissa/firmware_from_source.tar.bz2",
					Filenames: []string{"image-guren.bin", "image-guren.bin", "image-nissa.bin", "image.bin", "bios.bin"},
				},
			},
		},
		// Baseboard branch (firmware-trogdor-13577.B) with board=strongbad searches strongbad, trogdor, and board branch.
		{
			"gs://firmware-image-archive/firmware-trogdor-13577.B/13577.194.0/",
			"strongbad",
			"coachz",
			&fwpb.FirmwareBuildTargetsResponse{
				CorebootName:        "coachz",
				StandaloneEcName:    "coachz",
				LegacyEcName:        "coachz",
				FirmwareManifestKey: "coachz",
			},
			[]imageCandidate{
				{
					GSURL:     "gs://firmware-image-archive/strongbad/firmware-trogdor-13577.B/13577.194.0/coachz.13577.194.0.tar.bz2",
					Filenames: []string{"image-coachz.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/trogdor/firmware-trogdor-13577.B/13577.194.0/coachz.13577.194.0.tar.bz2",
					Filenames: []string{"image-coachz.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/strongbad/firmware-strongbad-13577.B/13577.194.0/coachz.13577.194.0.tar.bz2",
					Filenames: []string{"image-coachz.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-trogdor-13577.B/13577.194.0/coachz.13577.194.0.tar.bz2",
					Filenames: []string{"image-coachz.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-strongbad-13577.B/13577.194.0/coachz.13577.194.0.tar.bz2",
					Filenames: []string{"image-coachz.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/strongbad/firmware-trogdor-13577.B/13577.194.0/Coachz.13577.194.0.tbz2",
					Filenames: []string{"image-coachz.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/trogdor/firmware-trogdor-13577.B/13577.194.0/Coachz.13577.194.0.tbz2",
					Filenames: []string{"image-coachz.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/strongbad/firmware-strongbad-13577.B/13577.194.0/Coachz.13577.194.0.tbz2",
					Filenames: []string{"image-coachz.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-trogdor-13577.B/13577.194.0/Coachz.13577.194.0.tbz2",
					Filenames: []string{"image-coachz.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-strongbad-13577.B/13577.194.0/Coachz.13577.194.0.tbz2",
					Filenames: []string{"image-coachz.bin", "image.bin"},
				},
			},
		},
		// Sibling board (staryu on firmware-corsola-15194.B) searches both staryu/ and corsola/.
		{
			"gs://firmware-image-archive/firmware-corsola-15194.B/15194.119.0/",
			"staryu",
			"starmie",
			&fwpb.FirmwareBuildTargetsResponse{
				CorebootName:        "starmie",
				StandaloneEcName:    "starmie",
				LegacyEcName:        "starmie",
				FirmwareManifestKey: "starmie",
			},
			[]imageCandidate{
				{
					GSURL:     "gs://firmware-image-archive/staryu/firmware-corsola-15194.B/15194.119.0/starmie.15194.119.0.tar.bz2",
					Filenames: []string{"image-starmie.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/corsola/firmware-corsola-15194.B/15194.119.0/starmie.15194.119.0.tar.bz2",
					Filenames: []string{"image-starmie.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-corsola-15194.B/15194.119.0/starmie.15194.119.0.tar.bz2",
					Filenames: []string{"image-starmie.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/staryu/firmware-corsola-15194.B/15194.119.0/Starmie.15194.119.0.tbz2",
					Filenames: []string{"image-starmie.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/corsola/firmware-corsola-15194.B/15194.119.0/Starmie.15194.119.0.tbz2",
					Filenames: []string{"image-starmie.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-corsola-15194.B/15194.119.0/Starmie.15194.119.0.tbz2",
					Filenames: []string{"image-starmie.bin", "image.bin"},
				},
			},
		},
		// Trailing -branch-firmware suffix is stripped.
		{
			"gs://chromeos-image-archive/firmware-rex-15709.B-branch-firmware/R122-15709.59.0/rex/firmware_from_source.tar.bz2",
			"rex",
			"karis",
			&fwpb.FirmwareBuildTargetsResponse{
				CorebootName:        "karis",
				StandaloneEcName:    "karis",
				LegacyEcName:        "karis",
				FirmwareManifestKey: "karis",
			},
			[]imageCandidate{
				{
					GSURL:     "gs://firmware-image-archive/rex/firmware-rex-15709.B/15709.59.0/karis.15709.59.0.tar.bz2",
					Filenames: []string{"image-karis.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-rex-15709.B/15709.59.0/karis.15709.59.0.tar.bz2",
					Filenames: []string{"image-karis.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/rex/firmware-rex-15709.B/15709.59.0/Karis.15709.59.0.tbz2",
					Filenames: []string{"image-karis.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-rex-15709.B/15709.59.0/Karis.15709.59.0.tbz2",
					Filenames: []string{"image-karis.bin", "image.bin"},
				},
				{
					GSURL:     "gs://chromeos-image-archive/firmware-rex-15709.B-branch-firmware/R122-15709.59.0/rex/firmware_from_source.tar.bz2",
					Filenames: []string{"image-karis.bin", "image-karis.bin", "image-rex.bin", "image.bin", "bios.bin"},
				},
			},
		},
		// -target- AP branch strips -target-<name> and keeps canonical {board}/ first.
		{
			"gs://chromeos-image-archive/firmware-nissa-target-nissa-15217.B-branch/R109-15217.1314.0-1-8674247636071666689/nissa/firmware_from_source.tar.bz2",
			"nissa",
			"glassway",
			&fwpb.FirmwareBuildTargetsResponse{
				CorebootName:        "glassway_hdmi_ufs",
				StandaloneEcName:    "glassway",
				LegacyEcName:        "glassway_hdmi_ufs",
				FirmwareManifestKey: "glassway",
			},
			[]imageCandidate{
				{
					GSURL:     "gs://firmware-image-archive/nissa/firmware-nissa-target-nissa-15217.B/15217.1314.0/glassway_hdmi_ufs.15217.1314.0.tar.bz2",
					Filenames: []string{"image-glassway_hdmi_ufs.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/nissa/firmware-nissa-15217.B/15217.1314.0/glassway_hdmi_ufs.15217.1314.0.tar.bz2",
					Filenames: []string{"image-glassway_hdmi_ufs.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-nissa-15217.B/15217.1314.0/glassway_hdmi_ufs.15217.1314.0.tar.bz2",
					Filenames: []string{"image-glassway_hdmi_ufs.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/nissa/firmware-nissa-target-nissa-15217.B/15217.1314.0/Glassway_Hdmi_Ufs.15217.1314.0.tbz2",
					Filenames: []string{"image-glassway_hdmi_ufs.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/nissa/firmware-nissa-15217.B/15217.1314.0/Glassway_Hdmi_Ufs.15217.1314.0.tbz2",
					Filenames: []string{"image-glassway_hdmi_ufs.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-nissa-15217.B/15217.1314.0/Glassway_Hdmi_Ufs.15217.1314.0.tbz2",
					Filenames: []string{"image-glassway_hdmi_ufs.bin", "image.bin"},
				},
				{
					GSURL:     "gs://chromeos-image-archive/firmware-nissa-target-nissa-15217.B-branch/R109-15217.1314.0-1-8674247636071666689/nissa/firmware_from_source.tar.bz2",
					Filenames: []string{"image-glassway_hdmi_ufs.bin", "image-glassway.bin", "image-nissa.bin", "image.bin", "bios.bin"},
				},
			},
		},
		// Milestone firmware_from_source URL for a sibling board preserves the URL subdir board (corsola) before board (staryu).
		{
			"gs://chromeos-image-archive/firmware-ap-R158-16868.3.B-branch/R158-16868.3.20-1-8667000000000000004/corsola/firmware_from_source.tar.bz2",
			"staryu",
			"starmie",
			&fwpb.FirmwareBuildTargetsResponse{
				CorebootName:        "starmie",
				StandaloneEcName:    "starmie",
				LegacyEcName:        "starmie",
				FirmwareManifestKey: "starmie",
			},
			[]imageCandidate{
				{
					GSURL:     "gs://firmware-image-archive/corsola/firmware-ap-R158-16868.3.B/16868.3.20/starmie.16868.3.20.tar.bz2",
					Filenames: []string{"image-starmie.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/staryu/firmware-ap-R158-16868.3.B/16868.3.20/starmie.16868.3.20.tar.bz2",
					Filenames: []string{"image-starmie.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-ap-R158-16868.3.B/16868.3.20/starmie.16868.3.20.tar.bz2",
					Filenames: []string{"image-starmie.bin", "image.bin"},
				},
				{
					GSURL:     "gs://chromeos-image-archive/firmware-ap-R158-16868.3.B-branch/R158-16868.3.20-1-8667000000000000004/corsola/firmware_from_source.tar.bz2",
					Filenames: []string{"image-starmie.bin", "image-starmie.bin", "image-staryu.bin", "image.bin", "bios.bin"},
				},
			},
		},
		// Already board-prefixed versionedDirRE for AP does not add unprefixed fallbacks or .tbz2 on milestone branches.
		{
			"gs://firmware-image-archive/calypso/firmware-ap-R158-16868.3.B/16868.3.20/",
			"calypso",
			"ojal",
			&fwpb.FirmwareBuildTargetsResponse{
				CorebootName:        "ojal",
				StandaloneEcName:    "mensa",
				LegacyEcName:        "ojal",
				FirmwareManifestKey: "ojal",
			},
			[]imageCandidate{
				{
					GSURL:     "gs://firmware-image-archive/calypso/firmware-ap-R158-16868.3.B/16868.3.20/ojal.16868.3.20.tar.bz2",
					Filenames: []string{"image-ojal.bin", "image.bin"},
				},
			},
		},
		// Versioned dir with -branch and Rxx-ver-M-BBID normalizes both without raw -branch fallback.
		{
			"gs://firmware-image-archive/firmware-nissa-15217.1193.B-branch/R109-15217.1193.15-1-8682007339977041537/",
			"nissa",
			"guren",
			&fwpb.FirmwareBuildTargetsResponse{
				CorebootName:        "guren",
				StandaloneEcName:    "guren",
				LegacyEcName:        "guren",
				FirmwareManifestKey: "guren",
			},
			[]imageCandidate{
				{
					GSURL:     "gs://firmware-image-archive/nissa/firmware-nissa-15217.1193.B/15217.1193.15/guren.15217.1193.15.tar.bz2",
					Filenames: []string{"image-guren.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-nissa-15217.1193.B/15217.1193.15/guren.15217.1193.15.tar.bz2",
					Filenames: []string{"image-guren.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/nissa/firmware-nissa-15217.1193.B/15217.1193.15/Guren.15217.1193.15.tbz2",
					Filenames: []string{"image-guren.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-nissa-15217.1193.B/15217.1193.15/Guren.15217.1193.15.tbz2",
					Filenames: []string{"image-guren.bin", "image.bin"},
				},
			},
		},
		// Non-firmware-image-archive versioned dir stays in its original bucket without board prefixing.
		{
			"gs://chromeos-image-archive/firmware-zephyr-postsubmit/R136-16217.0.0-108800-8720748254242768705/",
			"nissa",
			"glassway",
			&fwpb.FirmwareBuildTargetsResponse{
				CorebootName:        "glassway",
				StandaloneEcName:    "glassway",
				LegacyEcName:        "glassway_hdmi_ufs",
				FirmwareManifestKey: "glassway",
			},
			[]imageCandidate{
				{
					GSURL:     "gs://chromeos-image-archive/firmware-zephyr-postsubmit/R136-16217.0.0-108800-8720748254242768705/glassway.16217.0.0.tar.bz2",
					Filenames: []string{"image-glassway.bin", "image.bin"},
				},
			},
		},
		// Reverse baseboard rewrite (firmware-strongbad -> firmware-trogdor).
		{
			"gs://firmware-image-archive/firmware-strongbad-13577.B/13577.194.0/",
			"strongbad",
			"coachz",
			&fwpb.FirmwareBuildTargetsResponse{
				CorebootName:        "coachz",
				StandaloneEcName:    "coachz",
				LegacyEcName:        "coachz",
				FirmwareManifestKey: "coachz",
			},
			[]imageCandidate{
				{
					GSURL:     "gs://firmware-image-archive/strongbad/firmware-strongbad-13577.B/13577.194.0/coachz.13577.194.0.tar.bz2",
					Filenames: []string{"image-coachz.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/strongbad/firmware-trogdor-13577.B/13577.194.0/coachz.13577.194.0.tar.bz2",
					Filenames: []string{"image-coachz.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/trogdor/firmware-trogdor-13577.B/13577.194.0/coachz.13577.194.0.tar.bz2",
					Filenames: []string{"image-coachz.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-strongbad-13577.B/13577.194.0/coachz.13577.194.0.tar.bz2",
					Filenames: []string{"image-coachz.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-trogdor-13577.B/13577.194.0/coachz.13577.194.0.tar.bz2",
					Filenames: []string{"image-coachz.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/strongbad/firmware-strongbad-13577.B/13577.194.0/Coachz.13577.194.0.tbz2",
					Filenames: []string{"image-coachz.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/strongbad/firmware-trogdor-13577.B/13577.194.0/Coachz.13577.194.0.tbz2",
					Filenames: []string{"image-coachz.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/trogdor/firmware-trogdor-13577.B/13577.194.0/Coachz.13577.194.0.tbz2",
					Filenames: []string{"image-coachz.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-strongbad-13577.B/13577.194.0/Coachz.13577.194.0.tbz2",
					Filenames: []string{"image-coachz.bin", "image.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-trogdor-13577.B/13577.194.0/Coachz.13577.194.0.tbz2",
					Filenames: []string{"image-coachz.bin", "image.bin"},
				},
			},
		},
	} {
		candidates, err := getAPCandidateURLs(context.Background(), td.url, td.board, td.model, td.config)
		if err != nil {
			t.Fatal("Unexpected error: ", err)
		}
		if !cmp.Equal(td.expected, candidates) {
			t.Fatalf("[%d]For url %q, got wrong candidates: %s", index, td.url, cmp.Diff(td.expected, candidates))
		}
	}
}

func TestGetECCandidateURLs(t *testing.T) {
	for index, td := range []struct {
		url, board, model string
		config            *fwpb.FirmwareBuildTargetsResponse
		expected          []imageCandidate
	}{
		{
			"gs://chromeos-image-archive/firmware-ap-postsubmit/R150-16689.0.0-84695-8681180813530564017/tanjiro/firmware_from_source.tar.bz2",
			"tanjiro",
			"sapphire",
			&fwpb.FirmwareBuildTargetsResponse{
				CorebootName:        "sapphire",
				StandaloneEcName:    "sapphire",
				LegacyEcName:        "sapphire",
				FirmwareManifestKey: "sapphire",
			},
			[]imageCandidate{
				{
					GSURL:     "gs://firmware-image-archive/tanjiro/firmware-ap-postsubmit/16689.0.0/sapphire.EC.16689.0.0.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-ap-postsubmit/16689.0.0/sapphire.EC.16689.0.0.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL: "gs://chromeos-image-archive/firmware-ap-postsubmit/R150-16689.0.0-84695-8681180813530564017/tanjiro/firmware_from_source.tar.bz2",
					Filenames: []string{
						"sapphire/ec.bin", "sapphire/ec.bin", "tanjiro/ec.bin", "ec.bin",
					},
				},
			},
		},
		{
			"gs://firmware-image-archive/firmware-skywalker-16378.B/16378.100.0/",
			"skywalker",
			"obiwan",
			&fwpb.FirmwareBuildTargetsResponse{
				CorebootName:        "obiwan",
				StandaloneEcName:    "obiwan",
				LegacyEcName:        "obiwan",
				FirmwareManifestKey: "obiwan",
			},
			[]imageCandidate{
				{
					GSURL:     "gs://firmware-image-archive/skywalker/firmware-skywalker-16378.B/16378.100.0/obiwan.EC.16378.100.0.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-skywalker-16378.B/16378.100.0/obiwan.EC.16378.100.0.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/skywalker/firmware-skywalker-16378.B/16378.100.0/Obiwan_EC.16378.100.0.tbz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-skywalker-16378.B/16378.100.0/Obiwan_EC.16378.100.0.tbz2",
					Filenames: []string{"ec.bin"},
				},
			},
		},
		{
			"gs://firmware-image-archive/firmware-ec-R145-16552.2.B/16552.2.22/",
			"skywalker",
			"obiwan",
			&fwpb.FirmwareBuildTargetsResponse{
				CorebootName:        "obiwan",
				StandaloneEcName:    "obiwan",
				LegacyEcName:        "obiwan",
				FirmwareManifestKey: "obiwan",
			},
			[]imageCandidate{
				{
					GSURL:     "gs://firmware-image-archive/skywalker/firmware-ec-R145-16552.2.B/16552.2.22/obiwan.EC.16552.2.22.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/skywalker/firmware-ec-legacy-R145-16552.2.B/16552.2.22/obiwan.EC.16552.2.22.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-ec-R145-16552.2.B/16552.2.22/obiwan.EC.16552.2.22.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-ec-legacy-R145-16552.2.B/16552.2.22/obiwan.EC.16552.2.22.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/skywalker/firmware-ec-R145-16552.2.B/16552.2.22/obiwan.EC.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-ec-R145-16552.2.B/16552.2.22/obiwan.EC.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
			},
		},
		// Trailing -branch suffix must be stripped on firmware-image-archive firmware_from_source URLs (b/594867851).
		{
			"gs://firmware-image-archive/firmware-nissa-15217.1193.B-branch/R109-15217.1193.15-1-8682007339977041537/nissa/firmware_from_source.tar.bz2",
			"nissa",
			"guren",
			&fwpb.FirmwareBuildTargetsResponse{
				CorebootName:        "guren",
				StandaloneEcName:    "guren",
				LegacyEcName:        "guren",
				FirmwareManifestKey: "guren",
			},
			[]imageCandidate{
				{
					GSURL:     "gs://firmware-image-archive/nissa/firmware-nissa-15217.1193.B/15217.1193.15/guren.EC.15217.1193.15.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-nissa-15217.1193.B/15217.1193.15/guren.EC.15217.1193.15.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/nissa/firmware-nissa-15217.1193.B/15217.1193.15/Guren_EC.15217.1193.15.tbz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-nissa-15217.1193.B/15217.1193.15/Guren_EC.15217.1193.15.tbz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-nissa-15217.1193.B-branch/R109-15217.1193.15-1-8682007339977041537/nissa/firmware_from_source.tar.bz2",
					Filenames: []string{"guren/ec.bin", "guren/ec.bin", "nissa/ec.bin", "ec.bin"},
				},
			},
		},
		// Milestone firmware-ap-R* maps to firmware-ec-R* and uses StandaloneEcName.
		{
			"gs://firmware-image-archive/calypso/firmware-ap-R158-16868.3.B/16868.3.20/",
			"calypso",
			"ojal",
			&fwpb.FirmwareBuildTargetsResponse{
				CorebootName:        "ojal",
				StandaloneEcName:    "mensa",
				LegacyEcName:        "ojal",
				FirmwareManifestKey: "ojal",
			},
			[]imageCandidate{
				{
					GSURL:     "gs://firmware-image-archive/calypso/firmware-ec-R158-16868.3.B/16868.3.20/mensa.EC.16868.3.20.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/calypso/firmware-ec-legacy-R158-16868.3.B/16868.3.20/mensa.EC.16868.3.20.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-ec-legacy-R158-16868.3.B/16868.3.20/mensa.EC.16868.3.20.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/calypso/firmware-ec-R158-16868.3.B/16868.3.20/mensa.EC.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
			},
		},
		// Zephyr EC board with StandaloneEcName != LegacyEcName on firmware-ec-legacy-R* uses StandaloneEcName on alternated firmware-ec-R*.
		{
			"gs://firmware-image-archive/firmware-ec-legacy-R158-16868.3.B/16868.3.20/",
			"calypso",
			"ojal",
			&fwpb.FirmwareBuildTargetsResponse{
				CorebootName:        "ojal",
				StandaloneEcName:    "mensa",
				LegacyEcName:        "ojal",
				FirmwareManifestKey: "ojal",
			},
			[]imageCandidate{
				{
					GSURL:     "gs://firmware-image-archive/calypso/firmware-ec-legacy-R158-16868.3.B/16868.3.20/ojal.EC.16868.3.20.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/calypso/firmware-ec-R158-16868.3.B/16868.3.20/mensa.EC.16868.3.20.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-ec-legacy-R158-16868.3.B/16868.3.20/ojal.EC.16868.3.20.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-ec-R158-16868.3.B/16868.3.20/mensa.EC.16868.3.20.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
			},
		},
		// Milestone firmware-android-R* maps to firmware-ec-R*.
		{
			"gs://firmware-image-archive/firmware-android-R158-16868.3.B/16868.3.20/",
			"fatcat",
			"ruby",
			&fwpb.FirmwareBuildTargetsResponse{
				CorebootName:        "ruby",
				StandaloneEcName:    "ruby",
				LegacyEcName:        "ruby",
				FirmwareManifestKey: "ruby",
			},
			[]imageCandidate{
				{
					GSURL:     "gs://firmware-image-archive/fatcat/firmware-ec-R158-16868.3.B/16868.3.20/ruby.EC.16868.3.20.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/fatcat/firmware-ec-legacy-R158-16868.3.B/16868.3.20/ruby.EC.16868.3.20.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-ec-R158-16868.3.B/16868.3.20/ruby.EC.16868.3.20.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-ec-legacy-R158-16868.3.B/16868.3.20/ruby.EC.16868.3.20.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/fatcat/firmware-ec-R158-16868.3.B/16868.3.20/ruby.EC.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-ec-R158-16868.3.B/16868.3.20/ruby.EC.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
			},
		},
		// Legacy EC baseboard mapping (strongbad -> trogdor) under board-prefixed firmware-ec-legacy-R*.
		{
			"gs://firmware-image-archive/strongbad/firmware-ec-legacy-R157-16852.2.B/16852.2.2/",
			"strongbad",
			"wormdingler",
			&fwpb.FirmwareBuildTargetsResponse{
				CorebootName:        "wormdingler",
				StandaloneEcName:    "wormdingler",
				LegacyEcName:        "wormdingler",
				FirmwareManifestKey: "wormdingler",
			},
			[]imageCandidate{
				{
					GSURL:     "gs://firmware-image-archive/strongbad/firmware-ec-legacy-R157-16852.2.B/16852.2.2/wormdingler.EC.16852.2.2.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/strongbad/firmware-ec-R157-16852.2.B/16852.2.2/wormdingler.EC.16852.2.2.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/trogdor/firmware-ec-legacy-R157-16852.2.B/16852.2.2/wormdingler.EC.16852.2.2.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-ec-legacy-R157-16852.2.B/16852.2.2/wormdingler.EC.16852.2.2.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
			},
		},
		// Sibling board milestone firmware_from_source URL resolves canonical corsola/firmware-ec-R* first.
		{
			"gs://chromeos-image-archive/firmware-ap-R158-16868.3.B-branch/R158-16868.3.20-1-8667000000000000004/corsola/firmware_from_source.tar.bz2",
			"staryu",
			"starmie",
			&fwpb.FirmwareBuildTargetsResponse{
				CorebootName:        "starmie",
				StandaloneEcName:    "starmie",
				LegacyEcName:        "starmie",
				FirmwareManifestKey: "starmie",
			},
			[]imageCandidate{
				{
					GSURL:     "gs://firmware-image-archive/corsola/firmware-ec-R158-16868.3.B/16868.3.20/starmie.EC.16868.3.20.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/corsola/firmware-ec-legacy-R158-16868.3.B/16868.3.20/starmie.EC.16868.3.20.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/staryu/firmware-ec-R158-16868.3.B/16868.3.20/starmie.EC.16868.3.20.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/staryu/firmware-ec-legacy-R158-16868.3.B/16868.3.20/starmie.EC.16868.3.20.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-ec-R158-16868.3.B/16868.3.20/starmie.EC.16868.3.20.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-ec-legacy-R158-16868.3.B/16868.3.20/starmie.EC.16868.3.20.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://chromeos-image-archive/firmware-ec-R158-16868.3.B-branch/R158-16868.3.20-1-8667000000000000004/corsola/firmware_from_source.tar.bz2",
					Filenames: []string{"starmie/ec.bin", "starmie/ec.bin", "staryu/ec.bin", "ec.bin"},
				},
			},
		},
		// Milestone postsubmit firmware-ec-R*-postsubmit omits both .tbz2 and unversioned .EC.tar.bz2.
		{
			"gs://firmware-image-archive/brox/firmware-ec-R158-postsubmit/16868.0.0/",
			"brox",
			"jubilant",
			&fwpb.FirmwareBuildTargetsResponse{
				CorebootName:        "jubilant",
				StandaloneEcName:    "jubilant",
				LegacyEcName:        "jubilant",
				FirmwareManifestKey: "jubilant",
			},
			[]imageCandidate{
				{
					GSURL:     "gs://firmware-image-archive/brox/firmware-ec-R158-postsubmit/16868.0.0/jubilant.EC.16868.0.0.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/brox/firmware-ec-legacy-R158-postsubmit/16868.0.0/jubilant.EC.16868.0.0.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-ec-legacy-R158-postsubmit/16868.0.0/jubilant.EC.16868.0.0.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
			},
		},
		// Legacy EC baseboard (strongbad -> trogdor) starting from milestone firmware-ap-R* still searches trogdor/firmware-ec-legacy-R*.
		{
			"gs://firmware-image-archive/strongbad/firmware-ap-R157-16852.2.B/16852.2.2/",
			"strongbad",
			"wormdingler",
			&fwpb.FirmwareBuildTargetsResponse{
				CorebootName:        "wormdingler",
				StandaloneEcName:    "wormdingler",
				LegacyEcName:        "wormdingler",
				FirmwareManifestKey: "wormdingler",
			},
			[]imageCandidate{
				{
					GSURL:     "gs://firmware-image-archive/strongbad/firmware-ec-R157-16852.2.B/16852.2.2/wormdingler.EC.16852.2.2.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/strongbad/firmware-ec-legacy-R157-16852.2.B/16852.2.2/wormdingler.EC.16852.2.2.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/trogdor/firmware-ec-legacy-R157-16852.2.B/16852.2.2/wormdingler.EC.16852.2.2.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-ec-legacy-R157-16852.2.B/16852.2.2/wormdingler.EC.16852.2.2.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/strongbad/firmware-ec-R157-16852.2.B/16852.2.2/wormdingler.EC.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
			},
		},
		// Board-prefixed single-target AP tarball passed as EC URL resolves canonical firmware-ec-R* EC candidates.
		{
			"gs://firmware-image-archive/calypso/firmware-ap-R158-16868.3.B/16868.3.20/ojal.16868.3.20.tar.bz2",
			"calypso",
			"ojal",
			&fwpb.FirmwareBuildTargetsResponse{
				CorebootName:        "ojal",
				StandaloneEcName:    "mensa",
				LegacyEcName:        "ojal",
				FirmwareManifestKey: "ojal",
			},
			[]imageCandidate{
				{
					GSURL:     "gs://firmware-image-archive/calypso/firmware-ec-R158-16868.3.B/16868.3.20/mensa.EC.16868.3.20.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/calypso/firmware-ec-legacy-R158-16868.3.B/16868.3.20/mensa.EC.16868.3.20.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-ec-R158-16868.3.B/16868.3.20/mensa.EC.16868.3.20.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/firmware-ec-legacy-R158-16868.3.B/16868.3.20/mensa.EC.16868.3.20.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
				{
					GSURL:     "gs://firmware-image-archive/calypso/firmware-ec-R158-16868.3.B/16868.3.20/ojal.16868.3.20.tar.bz2",
					Filenames: []string{"mensa/ec.bin", "ojal/ec.bin", "calypso/ec.bin", "ec.bin"},
				},
			},
		},
		// Unified firmware-R* milestone and -postsubmit-firmware omit both .tbz2 and unversioned .EC.tar.bz2.
		{
			"gs://firmware-image-archive/nissa/firmware-R135-16209.5.B/16209.5.25/",
			"nissa",
			"glassway",
			&fwpb.FirmwareBuildTargetsResponse{
				CorebootName:        "glassway",
				StandaloneEcName:    "glassway",
				LegacyEcName:        "glassway_hdmi_ufs",
				FirmwareManifestKey: "glassway",
			},
			[]imageCandidate{
				{
					GSURL:     "gs://firmware-image-archive/nissa/firmware-R135-16209.5.B/16209.5.25/glassway.EC.16209.5.25.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
			},
		},
		{
			"gs://chromeos-image-archive/firmware-zephyr-postsubmit-firmware/R140-16367.0.0/",
			"nissa",
			"glassway",
			&fwpb.FirmwareBuildTargetsResponse{
				CorebootName:        "glassway",
				StandaloneEcName:    "glassway",
				LegacyEcName:        "glassway_hdmi_ufs",
				FirmwareManifestKey: "glassway",
			},
			[]imageCandidate{
				{
					GSURL:     "gs://chromeos-image-archive/firmware-zephyr-postsubmit-firmware/R140-16367.0.0/glassway.EC.16367.0.0.tar.bz2",
					Filenames: []string{"ec.bin"},
				},
			},
		},
	} {
		candidates, err := getECCandidateURLs(context.Background(), td.url, td.board, td.model, td.config)
		if err != nil {
			t.Fatal("Unexpected error: ", err)
		}
		if !cmp.Equal(td.expected, candidates) {
			t.Fatalf("[%d]For url %q, got wrong candidates: %s", index, td.url, cmp.Diff(td.expected, candidates))
		}
	}
}

func TestExtractFileRetriesHTTP500(t *testing.T) {
	origDelay := extractRetryDelay
	extractRetryDelay = 0
	t.Cleanup(func() { extractRetryDelay = origDelay })

	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			http.Error(w, "transient cache error", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte("ec-payload"))
	}))
	defer srv.Close()

	devserverURL, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "ec.bin")
	if err := os.WriteFile(dest, []byte("stale-longer-existing-bytes"), 0644); err != nil {
		t.Fatal(err)
	}
	ok, err := extractFile(context.Background(), dest, "ec.bin", "gs://firmware-image-archive/nissa/firmware-nissa-15217.B/15217.941.0/pujjoniru.EC.15217.941.0.tar.bz2", devserverURL, srv.Client())
	if err != nil || !ok {
		t.Fatalf("extractFile() = (%v, %v), want (true, nil)", ok, err)
	}
	if gotAttempts := attempts.Load(); gotAttempts != 2 {
		t.Fatalf("got %d HTTP attempts, want 2", gotAttempts)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "ec-payload" {
		t.Fatalf("extracted payload = %q, want %q", got, "ec-payload")
	}

	var notFoundAttempts atomic.Int32
	notFoundSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		notFoundAttempts.Add(1)
		http.NotFound(w, r)
	}))
	defer notFoundSrv.Close()
	notFoundURL, err := url.Parse(notFoundSrv.URL)
	if err != nil {
		t.Fatal(err)
	}
	ok, err = extractFile(context.Background(), filepath.Join(t.TempDir(), "missing.bin"), "ec.bin", "gs://firmware-image-archive/nissa/firmware-nissa-15217.B/15217.941.0/missing.tar.bz2", notFoundURL, notFoundSrv.Client())
	if err != nil || ok {
		t.Fatalf("extractFile(404) = (%v, %v), want (false, nil)", ok, err)
	}
	if gotAttempts := notFoundAttempts.Load(); gotAttempts != 1 {
		t.Fatalf("got %d HTTP attempts on 404, want 1", gotAttempts)
	}
}
