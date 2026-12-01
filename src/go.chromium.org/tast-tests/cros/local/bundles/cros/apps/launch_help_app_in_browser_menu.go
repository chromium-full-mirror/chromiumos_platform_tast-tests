// Copyright 2020 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package apps

import (
	"context"

	"go.chromium.org/tast-tests/cros/local/bundles/cros/apps/fixture"
	"go.chromium.org/tast-tests/cros/local/bundles/cros/apps/pre"
	"go.chromium.org/tast-tests/cros/local/chrome"
	"go.chromium.org/tast-tests/cros/local/chrome/apps/helpapp"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/faillog"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/nodewith"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/role"
	"go.chromium.org/tast/core/testing"
	"go.chromium.org/tast/core/testing/hwdep"
)

func init() {
	testing.AddTest(&testing.Test{
		Func: LaunchHelpAppInBrowserMenu,
		Desc: "Help app can be launched in browser menu",
		Contacts: []string{
			"showoff-eng@google.com",
		},
		BugComponent: "b:690873",
		SoftwareDeps: []string{"chrome", "chrome_internal"},
		Params: []testing.Param{
			{
				Name:              "stable_fieldtrial_testing_config_off",
				ExtraHardwareDeps: hwdep.D(pre.AppsStableModels),
				ExtraAttr:         []string{"group:mainline"},
				Fixture:           fixture.LoggedInFieldTrialConfigDisable,
			}, {
				Name:              "stable_fieldtrial_testing_config_on",
				ExtraHardwareDeps: hwdep.D(pre.AppsStableModels),
				// TODO(b/344964853): remove 'informational' when failures are resolved.
				ExtraAttr: []string{"group:mainline", "group:chrome_uprev_cbx", "informational"},
				Fixture:   fixture.LoggedInFieldTrialConfigEnable,
			}, {
				Name:              "unstable",
				ExtraHardwareDeps: hwdep.D(pre.AppsUnstableModels),
				// b:238260020 - disable aged (>1y) unpromoted informational tests
				// ExtraAttr:         []string{"group:mainline", "informational"},
				Fixture: fixture.LoggedIn,
			},
		},
	})
}

// LaunchHelpAppInBrowserMenu verifies launching Help app in chrome browser three dot menu.
func LaunchHelpAppInBrowserMenu(ctx context.Context, s *testing.State) {
	cr := s.FixtValue().(fixture.FixtData).Chrome
	tconn := s.FixtValue().(fixture.FixtData).TestAPIConn

	defer faillog.DumpUITreeOnError(ctx, s.OutDir(), s.HasError, tconn)

	conn, err := cr.NewConn(ctx, chrome.BlankURL)
	if err != nil {
		s.Fatal("Failed to lunch a new browser: ", err)
	}
	defer conn.Close()

	ui := uiauto.New(tconn)

	browserAppMenuButtonFinder := nodewith.ClassName("BrowserAppMenuButton").Role(role.PopUpButton)
	helpFooterButtonFinder := nodewith.ClassName("AppMenuFooterButton").Name("Help")
	// TODO(b/488043623): Remove the legacy MenuItemView fallback once
	// kAppMenuGlowUp is fully rolled out and the flag is cleaned up.
	helpMenuItemFinder := nodewith.ClassName("MenuItemView").Name("Help")
	getHelpMenuItemFinder := nodewith.Role(role.MenuItem).Name("Get Help")

	openHelpSubmenu := uiauto.NamedAction("open Help submenu", func(ctx context.Context) error {
		found, err := ui.FindAnyExists(ctx, helpFooterButtonFinder, helpMenuItemFinder)
		if err != nil {
			return err
		}
		if found == helpFooterButtonFinder {
			// With kAppMenuGlowUp enabled, Help is a pinned footer button
			// (always visible on screen) whose submenu is opened via
			// MenuController mouse handling rather than accessible DoDefault.
			return ui.LeftClick(helpFooterButtonFinder)(ctx)
		}
		// In the legacy app menu, the help menu item may not be on the screen
		// when the DUT has a small display area (e.g., krane) and thus the user
		// needs to scroll to find it. It seems that in the UI tree this item is
		// still visible, and we don't have a good way to simulate the scroll
		// action. Use DoDefault instead of LeftClick here so that it can be
		// "clicked" even if it's not on the screen.
		return ui.DoDefault(helpMenuItemFinder)(ctx)
	})

	if err := uiauto.Combine("launch Help app from Chrome browser",
		ui.LeftClick(browserAppMenuButtonFinder),
		openHelpSubmenu,
		ui.LeftClick(getHelpMenuItemFinder),
		helpapp.NewContext(cr, tconn).WaitForApp(),
	)(ctx); err != nil {
		s.Fatal("Failed to launch or render Help app from Chrome browser menu: ", err)
	}
}
