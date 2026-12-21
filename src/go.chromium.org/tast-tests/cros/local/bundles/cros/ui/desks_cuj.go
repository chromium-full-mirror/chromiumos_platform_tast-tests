// Copyright 2022 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package ui

import (
	"context"
	"time"

	"go.chromium.org/tast-tests/cros/local/chrome"
	"go.chromium.org/tast-tests/cros/local/chrome/cuj"
	"go.chromium.org/tast-tests/cros/local/ui/cujrecorder"
	"go.chromium.org/tast-tests/cros/local/ui/deskscuj"
	"go.chromium.org/tast/core/testing"
	"go.chromium.org/tast/core/testing/hwdep"
)

func init() {
	testing.AddTest(&testing.Test{
		Func:         DesksCUJ,
		Desc:         "Measures the performance of critical user journey for virtual desks",
		Contacts:     []string{"cros-sw-perf@google.com", "vincentchiang@chromium.org"},
		BugComponent: "b:1045832",
		SoftwareDeps: []string{"chrome"},
		HardwareDeps: hwdep.D(hwdep.InternalDisplay()),
		Data:         []string{cujrecorder.SystemTraceConfigFile},
		Vars: []string{
			// Parsable test duration, like 10m or 60s, to run the test. This
			// duration is split into 3 sections, where each of the 3 sections
			// of the test gets a third of the total run time. The overall test
			// timeout is still 30 minutes, so command-line test durations must
			// still run in less than that total time. Test time defaults to
			// 10 minutes.
			"ui.DesksCUJ.duration",
		},
		// TODO(b/341597363): Extend the timeout for waiting for the page to load.
		// If the page loading time becomes shorter in the future, the case timeout
		// time can be shortened.
		Timeout: 50 * time.Minute,
		Params: []testing.Param{
			{
				Val:       deskscuj.TestParam{},
				ExtraAttr: []string{"group:cuj", "group:crosbolt", "crosbolt_release_gates"},
				Fixture:   "loggedInToCUJUser",
			}, {
				Name:      "arc_disabled",
				Val:       deskscuj.TestParam{},
				ExtraAttr: []string{"group:cuj"},
				Fixture:   "loggedInToCUJUserDisableARC",
			},

			// Experimental variants.
			{
				Name:      "field_trials",
				ExtraAttr: []string{"group:cuj", "cuj_experimental"},
				Val:       deskscuj.TestParam{},
				Fixture:   "loggedInToCUJUserWithFieldTrials",
			},
			{
				Name:      "battery_saver",
				ExtraAttr: []string{"group:cuj"},
				Val:       deskscuj.TestParam{},
				Fixture:   "loggedInToCUJUserWithBatterySaver",
			},
			// Omnibox variants (go/desks-omnibox-cuj, b/572006779).
			{
				Name:      "omnibox",
				Val:       deskscuj.TestParam{Omnibox: true},
				Fixture:   "loggedInToCUJUserDisableARC",
				ExtraAttr: []string{"group:cuj", "cuj_experimental"},
			},
			// ARC on, like the release gate, so that the milestone check
			// runs under realistic memory pressure.
			{
				Name:      "omnibox_heavy",
				Val:       deskscuj.TestParam{Omnibox: true, KeepHeavySites: true},
				Fixture:   "loggedInToCUJUser",
				ExtraAttr: []string{"group:cuj", "cuj_experimental"},
			},
			// The omnibox variant with each WebUI Omnibox config, so an
			// A/B is two test names and the fixture sets the features.
			// Like omnibox, these fixtures have ARC disabled, for low noise
			// per-CL A/Bs.
			{
				Name:      "omnibox_webui_disabled",
				Val:       deskscuj.TestParam{Omnibox: true},
				Fixture:   "loggedInToCUJUserWebUIOmniboxDisabled",
				ExtraAttr: []string{"group:cuj", "cuj_experimental"},
			},
			{
				Name:      "omnibox_popup",
				Val:       deskscuj.TestParam{Omnibox: true},
				Fixture:   "loggedInToCUJUserWebUIOmniboxPopupEnabledOnly",
				ExtraAttr: []string{"group:cuj", "cuj_experimental"},
			},
			{
				Name:      "omnibox_popup_optimized",
				Val:       deskscuj.TestParam{Omnibox: true},
				Fixture:   "loggedInToCUJUserWebUIOmniboxPopupEnabledAndOptimized",
				ExtraAttr: []string{"group:cuj", "cuj_experimental"},
			},
			{
				Name:      "omnibox_popup_shared",
				Val:       deskscuj.TestParam{Omnibox: true},
				Fixture:   "loggedInToCUJUserWebUIOmniboxPopupShared",
				ExtraAttr: []string{"group:cuj", "cuj_experimental"},
			},
			{
				Name:      "omnibox_full_popup",
				Val:       deskscuj.TestParam{Omnibox: true},
				Fixture:   "loggedInToCUJUserWebUIOmniboxFullPopupEnabledOnly",
				ExtraAttr: []string{"group:cuj", "cuj_experimental"},
			},
			{
				Name:      "omnibox_full_popup_optimized",
				Val:       deskscuj.TestParam{Omnibox: true},
				Fixture:   "loggedInToCUJUserWebUIOmniboxFullPopupEnabledAndOptimized",
				ExtraAttr: []string{"group:cuj", "cuj_experimental"},
			},
			// TODO(b/292249282): Remove when Vulkan is launched on brya, volteer, and skyrim
			{
				Name:              "vulkan",
				Val:               deskscuj.TestParam{},
				Fixture:           "loggedInToCUJUserVulkan",
				ExtraAttr:         []string{"group:cuj"},
				ExtraHardwareDeps: hwdep.D(hwdep.Model("redrix", "drobit", "frostflow")),
			},
			// TODO(b/570204454): Remove once the WebUI Omnibox experiment is
			// complete.
			{
				Name:      "webui_omnibox_disabled",
				ExtraAttr: []string{"group:cuj", "cuj_experimental"},
				Val:       deskscuj.TestParam{},
				Fixture:   "loggedInToCUJUserWebUIOmniboxDisabled",
			},
			{
				Name:      "webui_omnibox_popup_enabled",
				ExtraAttr: []string{"group:cuj", "cuj_experimental"},
				Val:       deskscuj.TestParam{},
				Fixture:   "loggedInToCUJUserWebUIOmniboxPopupEnabledOnly",
			},
			{
				Name:      "webui_omnibox_full_popup_enabled",
				ExtraAttr: []string{"group:cuj", "cuj_experimental"},
				Val:       deskscuj.TestParam{},
				Fixture:   "loggedInToCUJUserWebUIOmniboxFullPopupEnabledOnly",
			},
			{
				Name:      "webui_omnibox_popup_optimized",
				ExtraAttr: []string{"group:cuj", "cuj_experimental"},
				Val:       deskscuj.TestParam{},
				Fixture:   "loggedInToCUJUserWebUIOmniboxPopupEnabledAndOptimized",
			},
			{
				Name:      "webui_omnibox_full_popup_optimized",
				ExtraAttr: []string{"group:cuj", "cuj_experimental"},
				Val:       deskscuj.TestParam{},
				Fixture:   "loggedInToCUJUserWebUIOmniboxFullPopupEnabledAndOptimized",
			},
			// TODO(b/575873460): Remove once the shake to locate experiment is
			// complete.
			{
				Name:      "shake_to_locate_active_disabled",
				ExtraAttr: []string{"group:cuj", "cuj_experimental"},
				Val:       deskscuj.TestParam{ActiveMouseShake: true},
				Fixture:   "loggedInToCUJUserShakeToLocateDisabled",
			},
			{
				Name:      "shake_to_locate_active_enabled",
				ExtraAttr: []string{"group:cuj", "cuj_experimental"},
				Val:       deskscuj.TestParam{ActiveMouseShake: true},
				Fixture:   "loggedInToCUJUserShakeToLocateEnabled",
			},
		},
	})
}

func DesksCUJ(ctx context.Context, s *testing.State) {
	cuj.WriteMetadataFile(ctx, s.TestName())

	// Ensured the DesksCUJ test params are properly formed.
	testParam := s.Param().(deskscuj.TestParam)
	cr := s.FixtValue().(chrome.HasChrome).Chrome()

	pv, err := deskscuj.Run(ctx, cr, testParam, s.Var, s.OutDir(), s.DataPath(cujrecorder.SystemTraceConfigFile))
	if err != nil {
		s.Fatal("Failed to run DesksCUJ: ", err)
	}
	if err := pv.Save(s.OutDir()); err != nil {
		s.Error("Failed to save the perf data: ", err)
	}
}
