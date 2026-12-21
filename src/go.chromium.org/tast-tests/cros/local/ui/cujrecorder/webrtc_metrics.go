// Copyright 2023 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package cujrecorder

import "go.chromium.org/tast-tests/cros/common/perf"

// MetricInfo records the unit, direction and aggregation mode (average vs. sum) of the histogram.
type MetricInfo map[string]struct {
	Unit      string
	Direction perf.Direction
	Average   bool
}

// WebRTCMetricInfo records the WebRTC metrics.
var WebRTCMetricInfo = MetricInfo{
	// Total dropped frames
	"WebRTC.Video.DroppedFrames.Capturer":     {"count", perf.SmallerIsBetter, false},
	"WebRTC.Video.DroppedFrames.Encoder":      {"count", perf.SmallerIsBetter, false},
	"WebRTC.Video.DroppedFrames.EncoderQueue": {"count", perf.SmallerIsBetter, false},
	"WebRTC.Video.DroppedFrames.Ratelimiter":  {"count", perf.SmallerIsBetter, false},
	"WebRTC.Video.DroppedFrames.Receiver":     {"count", perf.SmallerIsBetter, false},

	// FPS / frame rate
	"WebRTC.Video.DecodedFramesPerSecond":           {"fps", perf.BiggerIsBetter, true},
	"WebRTC.Video.InputFramesPerSecond":             {"fps", perf.BiggerIsBetter, true},
	"WebRTC.Video.RenderFramesPerSecond":            {"fps", perf.BiggerIsBetter, true},
	"WebRTC.Video.Screenshare.InputFramesPerSecond": {"fps", perf.BiggerIsBetter, true},
	"WebRTC.Video.Screenshare.SentFramesPerSecond":  {"fps", perf.BiggerIsBetter, true},
	"WebRTC.Video.SentFramesPerSecond":              {"fps", perf.BiggerIsBetter, true},
	"WebRTC.Video.HarmonicFrameRate":                {"fps", perf.BiggerIsBetter, true},

	// Percentages
	"WebRTC.Video.BandwidthLimitedResolutionInPercent":             {"percent", perf.SmallerIsBetter, true},
	"WebRTC.Video.CpuLimitedResolutionInPercent":                   {"percent", perf.SmallerIsBetter, true},
	"WebRTC.Video.QualityLimitedResolutionInPercent":               {"percent", perf.SmallerIsBetter, true},
	"WebRTC.Video.Screenshare.BandwidthLimitedResolutionInPercent": {"percent", perf.SmallerIsBetter, true},
	"WebRTC.Video.Screenshare.QualityLimitedResolutionInPercent":   {"percent", perf.SmallerIsBetter, true},
	"WebRTC.Video.Screenshare.SentToInputFpsRatioPercent":          {"percent", perf.BiggerIsBetter, true},
	"WebRTC.Video.SentToInputFpsRatioPercent":                      {"percent", perf.BiggerIsBetter, true},
	"WebRTC.Video.TimeInHdPercentage":                              {"percent", perf.BiggerIsBetter, true},

	// Rates and per-stream average counts
	"WebRTC.Video.NumberResolutionDownswitchesPerMinute":           {"count_per_minute", perf.SmallerIsBetter, true},
	"WebRTC.Video.BandwidthLimitedResolutionsDisabled":             {"count", perf.SmallerIsBetter, true},
	"WebRTC.Video.QualityLimitedResolutionDownscales":              {"count", perf.SmallerIsBetter, true},
	"WebRTC.Video.Screenshare.BandwidthLimitedResolutionsDisabled": {"count", perf.SmallerIsBetter, true},
	"WebRTC.Video.Screenshare.QualityLimitedResolutionDownscales":  {"count", perf.SmallerIsBetter, true},
}

// WebRTCMetrics returns WebRTC common metrics which are required to be collected by conference CUJ tests.
func WebRTCMetrics() []MetricConfig {
	var configs []MetricConfig
	for name, info := range WebRTCMetricInfo {
		configs = append(configs, NewCustomMetricConfig(name, info.Unit, info.Direction))
	}
	return configs
}
