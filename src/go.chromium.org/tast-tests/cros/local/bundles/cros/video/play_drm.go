// Copyright 2021 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package video

import (
	"context"

	"go.chromium.org/tast-tests/cros/common/media/caps"
	"go.chromium.org/tast-tests/cros/local/bundles/cros/video/play"
	"go.chromium.org/tast-tests/cros/local/chrome"
	"go.chromium.org/tast-tests/cros/local/graphics/expectations"
	"go.chromium.org/tast/core/testing"
	"go.chromium.org/tast/core/testing/hwdep"
)

type playDrmParams struct {
	fileName  string
	videoType play.VideoType
}

func init() {
	testing.AddTest(&testing.Test{
		Func: PlayDRM,
		Desc: "Checks HW protected DRM video playback in Chrome is working",
		Contacts: []string{
			"chromeos-gfx-video@google.com",
			"nhebert@google.com",
		},
		BugComponent: "b:168352", // ChromeOS > Platform > Graphics > Video
		SoftwareDeps: []string{"chrome"},
		Attr:         []string{"group:release-health", "release-health_gfx"},
		Params: []testing.Param{{
			Name: "l1_cencv1_h264_ctr",
			Val: playDrmParams{
				fileName:  "tulip_480p_h264_cencv1_ctr.mpd",
				videoType: play.L1DRMVideo,
			},
			ExtraAttr:         []string{"group:graphics", "graphics_video", "graphics_perbuild", "group:firmware", "firmware_cr50"},
			ExtraData:         append(play.DRMDataFiles(), "tulip_480p_h264_cencv1_ctr.mp4", "tulip_audio_aac_cencv1_ctr.mp4", "tulip_480p_h264_cencv1_ctr.mpd"),
			ExtraSoftwareDeps: []string{"protected_content", caps.HWDecodeCTRV1H264, "proprietary_codecs"},
			Fixture:           "chromeVideoWithDistinctiveIdentifier",
		}, {
			Name: "l3_cencv1_h264_ctr",
			Val: playDrmParams{
				fileName:  "tulip_480p_h264_cencv1_ctr.mpd",
				videoType: play.L3DRMVideo,
			},
			ExtraAttr:         []string{"group:graphics", "graphics_video", "graphics_perbuild"},
			ExtraData:         append(play.DRMDataFiles(), "tulip_480p_h264_cencv1_ctr.mp4", "tulip_audio_aac_cencv1_ctr.mp4", "tulip_480p_h264_cencv1_ctr.mpd"),
			ExtraSoftwareDeps: []string{"proprietary_codecs"},
			Fixture:           "chromeVideoWithDistinctiveIdentifier",
		}, {
			Name: "l1_cencv1_h264_multislice_ctr",
			Val: playDrmParams{
				fileName:  "tulip_480p_h264_multislice_cencv1_ctr.mpd",
				videoType: play.L1DRMVideo,
			},
			ExtraAttr:         []string{"group:graphics", "graphics_video", "graphics_perbuild"},
			ExtraData:         append(play.DRMDataFiles(), "tulip_480p_h264_multislice_cencv1_ctr.mp4", "tulip_audio_aac_cencv1_ctr.mp4", "tulip_480p_h264_multislice_cencv1_ctr.mpd"),
			ExtraSoftwareDeps: []string{"protected_content", caps.HWDecodeCTRV1H264, "proprietary_codecs"},
			Fixture:           "chromeVideoWithDistinctiveIdentifier",
		}, {
			Name: "l3_cencv1_h264_multislice_ctr",
			Val: playDrmParams{
				fileName:  "tulip_480p_h264_multislice_cencv1_ctr.mpd",
				videoType: play.L3DRMVideo,
			},
			ExtraAttr:         []string{"group:graphics", "graphics_video", "graphics_perbuild"},
			ExtraData:         append(play.DRMDataFiles(), "tulip_480p_h264_multislice_cencv1_ctr.mp4", "tulip_audio_aac_cencv1_ctr.mp4", "tulip_480p_h264_multislice_cencv1_ctr.mpd"),
			ExtraSoftwareDeps: []string{"proprietary_codecs"},
			Fixture:           "chromeVideoWithDistinctiveIdentifier",
		}, {
			Name: "l1_cencv3_h264_cbc",
			Val: playDrmParams{
				fileName:  "tulip_480p_h264_cencv3_cbc.mpd",
				videoType: play.L1DRMVideo,
			},
			ExtraAttr:         []string{"group:graphics", "graphics_video", "graphics_perbuild"},
			ExtraData:         append(play.DRMDataFiles(), "tulip_480p_h264_cencv3_cbc.mp4", "tulip_audio_aac_cencv3_cbc.mp4", "tulip_480p_h264_cencv3_cbc.mpd"),
			ExtraSoftwareDeps: []string{"protected_content", caps.HWDecodeCBCV3H264, "proprietary_codecs"},
			Fixture:           "chromeVideoWithDistinctiveIdentifier",
		}, {
			Name: "l3_cencv3_h264_cbc",
			Val: playDrmParams{
				fileName:  "tulip_480p_h264_cencv3_cbc.mpd",
				videoType: play.L3DRMVideo,
			},
			ExtraAttr:         []string{"group:graphics", "graphics_video", "graphics_perbuild"},
			ExtraData:         append(play.DRMDataFiles(), "tulip_480p_h264_cencv3_cbc.mp4", "tulip_audio_aac_cencv3_cbc.mp4", "tulip_480p_h264_cencv3_cbc.mpd"),
			ExtraSoftwareDeps: []string{"proprietary_codecs"},
			Fixture:           "chromeVideoWithDistinctiveIdentifier",
		}, {
			Name: "l1_cencv3_h264_ctr",
			Val: playDrmParams{
				fileName:  "tulip_480p_h264_cencv3_ctr.mpd",
				videoType: play.L1DRMVideo,
			},
			ExtraAttr:         []string{"group:graphics", "graphics_video", "graphics_perbuild"},
			ExtraData:         append(play.DRMDataFiles(), "tulip_480p_h264_cencv3_ctr.mp4", "tulip_audio_aac_cencv3_ctr.mp4", "tulip_480p_h264_cencv3_ctr.mpd"),
			ExtraSoftwareDeps: []string{"protected_content", caps.HWDecodeCTRV3H264, "proprietary_codecs"},
			Fixture:           "chromeVideoWithDistinctiveIdentifier",
		}, {
			Name: "l3_cencv3_h264_ctr",
			Val: playDrmParams{
				fileName:  "tulip_480p_h264_cencv3_ctr.mpd",
				videoType: play.L3DRMVideo,
			},
			ExtraAttr:         []string{"group:graphics", "graphics_video", "graphics_perbuild"},
			ExtraData:         append(play.DRMDataFiles(), "tulip_480p_h264_cencv3_ctr.mp4", "tulip_audio_aac_cencv3_ctr.mp4", "tulip_480p_h264_cencv3_ctr.mpd"),
			ExtraSoftwareDeps: []string{"proprietary_codecs"},
			Fixture:           "chromeVideoWithDistinctiveIdentifier",
		}, {
			Name: "l1_cencv3_h264_cbc_then_ctr",
			Val: playDrmParams{
				videoType: play.L1DRMVideo,
				fileName:  "tulip_480p_h264_cencv3_cbc_then_ctr.mpd",
			},
			ExtraAttr:         []string{"group:graphics", "graphics_video", "graphics_perbuild"},
			ExtraData:         append(play.DRMDataFiles(), "tulip_480p_h264_cencv3_cbc.mp4", "tulip_audio_aac_cencv3_cbc.mp4", "tulip_480p_h264_cencv3_ctr.mp4", "tulip_audio_aac_cencv3_ctr.mp4", "tulip_480p_h264_cencv3_cbc_then_ctr.mpd"),
			ExtraSoftwareDeps: []string{"protected_content", caps.HWDecodeCTRV3H264, "proprietary_codecs"},
			Fixture:           "chromeVideoWithDistinctiveIdentifier",
		}, {
			Name: "l3_cencv3_h264_cbc_then_ctr",
			Val: playDrmParams{
				fileName:  "tulip_480p_h264_cencv3_cbc_then_ctr.mpd",
				videoType: play.L3DRMVideo,
			},
			ExtraAttr:         []string{"group:graphics", "graphics_video", "graphics_perbuild"},
			ExtraData:         append(play.DRMDataFiles(), "tulip_480p_h264_cencv3_cbc.mp4", "tulip_audio_aac_cencv3_cbc.mp4", "tulip_480p_h264_cencv3_ctr.mp4", "tulip_audio_aac_cencv3_ctr.mp4", "tulip_480p_h264_cencv3_cbc_then_ctr.mpd"),
			ExtraSoftwareDeps: []string{"proprietary_codecs"},
			Fixture:           "chromeVideoWithDistinctiveIdentifier",
		}, {
			Name: "l1_cencv3_hevc_cbc",
			Val: playDrmParams{
				fileName:  "tulip_480p_hevc_cencv3_cbc.mpd",
				videoType: play.L1DRMVideo,
			},
			ExtraAttr:         []string{"group:graphics", "graphics_video", "graphics_perbuild"},
			ExtraData:         append(play.DRMDataFiles(), "tulip_480p_hevc_cencv3_cbc.mp4", "tulip_audio_aac_cencv3_cbc.mp4", "tulip_480p_hevc_cencv3_cbc.mpd"),
			ExtraHardwareDeps: hwdep.D(hwdep.HEVCVideoDecodingIsAllowedInChrome()),
			ExtraSoftwareDeps: []string{"protected_content", caps.HWDecodeCBCV3HEVC, "proprietary_codecs"},
			Fixture:           "chromeVideoWithDistinctiveIdentifier",
		}, {
			Name: "l1_cencv3_hevc_ctr",
			Val: playDrmParams{
				fileName:  "tulip_480p_hevc_cencv3_ctr.mpd",
				videoType: play.L1DRMVideo,
			},
			ExtraAttr:         []string{"group:graphics", "graphics_video", "graphics_perbuild"},
			ExtraData:         append(play.DRMDataFiles(), "tulip_480p_hevc_cencv3_ctr.mp4", "tulip_audio_aac_cencv3_ctr.mp4", "tulip_480p_hevc_cencv3_ctr.mpd"),
			ExtraHardwareDeps: hwdep.D(hwdep.HEVCVideoDecodingIsAllowedInChrome()),
			ExtraSoftwareDeps: []string{"protected_content", caps.HWDecodeCTRV3HEVC, "proprietary_codecs"},
			Fixture:           "chromeVideoWithDistinctiveIdentifier",
		}, {
			Name: "l1_cencv3_hevc10_cbc",
			Val: playDrmParams{
				fileName:  "tulip_480p_hevc10_cencv3_cbc.mpd",
				videoType: play.L1DRMVideo,
			},
			ExtraAttr:         []string{"group:graphics", "graphics_video", "graphics_perbuild"},
			ExtraData:         append(play.DRMDataFiles(), "tulip_480p_hevc10_cencv3_cbc.mp4", "tulip_audio_aac_cencv3_cbc.mp4", "tulip_480p_hevc10_cencv3_cbc.mpd"),
			ExtraHardwareDeps: hwdep.D(hwdep.HEVCVideoDecodingIsAllowedInChrome()),
			ExtraSoftwareDeps: []string{"protected_content", caps.HWDecodeCBCV3HEVC, "proprietary_codecs"},
			Fixture:           "chromeVideoWithDistinctiveIdentifier",
		}, {
			Name: "l1_cencv3_hevc10_ctr",
			Val: playDrmParams{
				fileName:  "tulip_480p_hevc10_cencv3_ctr.mpd",
				videoType: play.L1DRMVideo,
			},
			ExtraAttr:         []string{"group:graphics", "graphics_video", "graphics_perbuild"},
			ExtraData:         append(play.DRMDataFiles(), "tulip_480p_hevc10_cencv3_ctr.mp4", "tulip_audio_aac_cencv3_ctr.mp4", "tulip_480p_hevc10_cencv3_ctr.mpd"),
			ExtraHardwareDeps: hwdep.D(hwdep.HEVCVideoDecodingIsAllowedInChrome()),
			ExtraSoftwareDeps: []string{"protected_content", caps.HWDecodeCTRV3HEVC, "proprietary_codecs"},
			Fixture:           "chromeVideoWithDistinctiveIdentifier",
		}, {
			Name: "l1_cencv3_hevc10_4k_ctr",
			Val: playDrmParams{
				fileName:  "tulip_4k_hevc10_cencv3_ctr.mpd",
				videoType: play.L1DRMVideo,
			},
			ExtraAttr:         []string{"group:graphics", "graphics_video", "graphics_perbuild"},
			ExtraData:         append(play.DRMDataFiles(), "tulip_4k_hevc10_cencv3_ctr.mp4", "tulip_audio_aac_cencv3_ctr.mp4", "tulip_4k_hevc10_cencv3_ctr.mpd"),
			ExtraHardwareDeps: hwdep.D(hwdep.HEVCVideoDecodingIsAllowedInChrome()),
			ExtraSoftwareDeps: []string{"protected_content", caps.HWDecodeCTRV3HEVC, "proprietary_codecs"},
			Fixture:           "chromeVideoWithDistinctiveIdentifier",
		}, {
			Name: "l1_cencv3_vp9_cbc",
			Val: playDrmParams{
				fileName:  "tulip_480p_vp9_cencv3_cbc.mpd",
				videoType: play.L1DRMVideo,
			},
			ExtraAttr:         []string{"group:graphics", "graphics_video", "graphics_perbuild"},
			ExtraData:         append(play.DRMDataFiles(), "tulip_480p_vp9_cencv3_cbc.mp4", "tulip_audio_aac_cencv3_cbc.mp4", "tulip_480p_vp9_cencv3_cbc.mpd"),
			ExtraSoftwareDeps: []string{"protected_content", caps.HWDecodeCBCV3VP9, "proprietary_codecs"},
			Fixture:           "chromeVideoWithDistinctiveIdentifier",
		}, {
			Name: "l3_cencv3_vp9_cbc",
			Val: playDrmParams{
				fileName:  "tulip_480p_vp9_cencv3_cbc.mpd",
				videoType: play.L3DRMVideo,
			},
			ExtraAttr:         []string{"group:graphics", "graphics_video", "graphics_perbuild"},
			ExtraData:         append(play.DRMDataFiles(), "tulip_480p_vp9_cencv3_cbc.mp4", "tulip_audio_aac_cencv3_cbc.mp4", "tulip_480p_vp9_cencv3_cbc.mpd"),
			ExtraSoftwareDeps: []string{"proprietary_codecs"},
			Fixture:           "chromeVideoWithDistinctiveIdentifier",
		}, {
			Name: "l1_cencv3_vp9_ctr",
			Val: playDrmParams{
				fileName:  "tulip_480p_vp9_cencv3_ctr.mpd",
				videoType: play.L1DRMVideo,
			},
			ExtraAttr:         []string{"group:graphics", "graphics_video", "graphics_perbuild"},
			ExtraData:         append(play.DRMDataFiles(), "tulip_480p_vp9_cencv3_ctr.mp4", "tulip_audio_aac_cencv3_ctr.mp4", "tulip_480p_vp9_cencv3_ctr.mpd"),
			ExtraSoftwareDeps: []string{"protected_content", caps.HWDecodeCTRV3VP9, "proprietary_codecs"},
			Fixture:           "chromeVideoWithDistinctiveIdentifier",
		}, {
			Name: "l3_cencv3_vp9_ctr",
			Val: playDrmParams{
				fileName:  "tulip_480p_vp9_cencv3_ctr.mpd",
				videoType: play.L3DRMVideo,
			},
			ExtraAttr:         []string{"group:graphics", "graphics_video", "graphics_perbuild"},
			ExtraData:         append(play.DRMDataFiles(), "tulip_480p_vp9_cencv3_ctr.mp4", "tulip_audio_aac_cencv3_ctr.mp4", "tulip_480p_vp9_cencv3_ctr.mpd"),
			ExtraSoftwareDeps: []string{"proprietary_codecs"},
			Fixture:           "chromeVideoWithDistinctiveIdentifier",
		}, {
			Name: "l1_cencv3_vp92_cbc",
			Val: playDrmParams{
				fileName:  "tulip_480p_vp92_cencv3_cbc.mpd",
				videoType: play.L1DRMVideo,
			},
			ExtraAttr:         []string{"group:graphics", "graphics_video", "graphics_perbuild"},
			ExtraData:         append(play.DRMDataFiles(), "tulip_480p_vp92_cencv3_cbc.mp4", "tulip_audio_aac_cencv3_cbc.mp4", "tulip_480p_vp92_cencv3_cbc.mpd"),
			ExtraSoftwareDeps: []string{"protected_content", caps.HWDecodeCBCV3VP9, "proprietary_codecs"},
			Fixture:           "chromeVideoWithDistinctiveIdentifier",
		}, {
			Name: "l1_cencv3_vp92_ctr",
			Val: playDrmParams{
				fileName:  "tulip_480p_vp92_cencv3_ctr.mpd",
				videoType: play.L1DRMVideo,
			},
			ExtraAttr:         []string{"group:graphics", "graphics_video", "graphics_perbuild"},
			ExtraData:         append(play.DRMDataFiles(), "tulip_480p_vp92_cencv3_ctr.mp4", "tulip_audio_aac_cencv3_ctr.mp4", "tulip_480p_vp92_cencv3_ctr.mpd"),
			ExtraSoftwareDeps: []string{"protected_content", caps.HWDecodeCTRV3VP9, "proprietary_codecs"},
			Fixture:           "chromeVideoWithDistinctiveIdentifier",
		}, {
			Name: "l1_cencv3_av1_cbc",
			Val: playDrmParams{
				fileName:  "tulip_480p_av1_cencv3_cbc.mpd",
				videoType: play.L1DRMVideo,
			},
			ExtraAttr:         []string{"group:graphics", "graphics_video", "graphics_perbuild"},
			ExtraData:         append(play.DRMDataFiles(), "tulip_480p_av1_cencv3_cbc.webm", "tulip_audio_aac_cencv3_cbc.mp4", "tulip_480p_av1_cencv3_cbc.mpd"),
			ExtraSoftwareDeps: []string{"protected_content", caps.HWDecodeCBCV3AV1, "proprietary_codecs"},
			Fixture:           "chromeVideoWithDistinctiveIdentifier",
		}, {
			Name: "l3_cencv3_av1_cbc",
			Val: playDrmParams{
				fileName:  "tulip_480p_av1_cencv3_cbc.mpd",
				videoType: play.L3DRMVideo,
			},
			ExtraAttr:         []string{"group:graphics", "graphics_video", "graphics_perbuild"},
			ExtraData:         append(play.DRMDataFiles(), "tulip_480p_av1_cencv3_cbc.webm", "tulip_audio_aac_cencv3_cbc.mp4", "tulip_480p_av1_cencv3_cbc.mpd"),
			ExtraSoftwareDeps: []string{"proprietary_codecs"},
			Fixture:           "chromeVideoWithDistinctiveIdentifier",
		}, {
			Name: "l1_cencv3_av1_ctr",
			Val: playDrmParams{
				fileName:  "tulip_480p_av1_cencv3_ctr.mpd",
				videoType: play.L1DRMVideo,
			},
			ExtraAttr:         []string{"group:graphics", "graphics_video", "graphics_perbuild"},
			ExtraData:         append(play.DRMDataFiles(), "tulip_480p_av1_cencv3_ctr.webm", "tulip_audio_aac_cencv3_ctr.mp4", "tulip_480p_av1_cencv3_ctr.mpd"),
			ExtraSoftwareDeps: []string{"protected_content", caps.HWDecodeCTRV3AV1, "proprietary_codecs"},
			Fixture:           "chromeVideoWithDistinctiveIdentifier",
		}, {
			Name: "l3_cencv3_av1_ctr",
			Val: playDrmParams{
				fileName:  "tulip_480p_av1_cencv3_ctr.mpd",
				videoType: play.L3DRMVideo,
			},
			ExtraAttr:         []string{"group:graphics", "graphics_video", "graphics_perbuild"},
			ExtraData:         append(play.DRMDataFiles(), "tulip_480p_av1_cencv3_ctr.webm", "tulip_audio_aac_cencv3_ctr.mp4", "tulip_480p_av1_cencv3_ctr.mpd"),
			ExtraSoftwareDeps: []string{"proprietary_codecs"},
			Fixture:           "chromeVideoWithDistinctiveIdentifier",
		}, {
			Name: "l1_cencv3_av1_10bit_cbc",
			Val: playDrmParams{
				fileName:  "tulip_480p_av1_10bit_cencv3_cbc.mpd",
				videoType: play.L1DRMVideo,
			},
			ExtraAttr:         []string{"group:graphics", "graphics_video", "graphics_perbuild"},
			ExtraData:         append(play.DRMDataFiles(), "tulip_480p_av1_10bit_cencv3_cbc.mp4", "tulip_audio_aac_cencv3_cbc.mp4", "tulip_480p_av1_10bit_cencv3_cbc.mpd"),
			ExtraSoftwareDeps: []string{"protected_content", caps.HWDecodeCBCV3AV1, "proprietary_codecs"},
			Fixture:           "chromeVideoWithDistinctiveIdentifier",
		}, {
			Name: "l1_cencv3_av1_10bit_ctr",
			Val: playDrmParams{
				fileName:  "tulip_480p_av1_10bit_cencv3_ctr.mpd",
				videoType: play.L1DRMVideo,
			},
			ExtraAttr:         []string{"group:graphics", "graphics_video", "graphics_perbuild"},
			ExtraData:         append(play.DRMDataFiles(), "tulip_480p_av1_10bit_cencv3_ctr.webm", "tulip_audio_aac_cencv3_ctr.mp4", "tulip_480p_av1_10bit_cencv3_ctr.mpd"),
			ExtraSoftwareDeps: []string{"protected_content", caps.HWDecodeCTRV3AV1, "proprietary_codecs"},
			Fixture:           "chromeVideoWithDistinctiveIdentifier",
		}},
	})
}

// PlayDRM plays a given file in Chrome and verifies that the playback happens
// correctly and that a screenshot of the video will be solid black (which is
// another indicator of HW DRM). This will use the Shaka player to playback a
// Widevine DRM protected MPD video via MSE/EME.
func PlayDRM(ctx context.Context, s *testing.State) {
	expectation, err := expectations.GetTestExpectation(ctx, s.TestName())
	if err != nil {
		s.Fatal("Failed to load test expectation: ", err)
	}

	cr := s.FixtValue().(chrome.HasChrome).Chrome()
	testOpt := s.Param().(playDrmParams)

	const unmutePlayer = false

	if err := play.TestPlay(ctx, s, cr, testOpt.fileName, testOpt.videoType, play.VerifyHWDRMUsed, unmutePlayer); err != nil {
		if expErr := expectation.ReportError("TestPlay failed: ", err); expErr != nil {
			s.Fatal("TestPlay failed: ", err)
		}
	}
}
