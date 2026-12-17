// Copyright 2021 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package inputs

import (
	"context"
	"time"

	"go.chromium.org/tast-tests/cros/local/chrome/ime"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/faillog"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/nodewith"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/role"
	"go.chromium.org/tast-tests/cros/local/chrome/useractions"
	"go.chromium.org/tast-tests/cros/local/input"
	"go.chromium.org/tast-tests/cros/local/inputs/fixture"
	"go.chromium.org/tast-tests/cros/local/inputs/pre"
	"go.chromium.org/tast-tests/cros/local/inputs/testserver"
	"go.chromium.org/tast-tests/cros/local/inputs/util"
	"go.chromium.org/tast/core/ctxutil"
	"go.chromium.org/tast/core/testing"
	"go.chromium.org/tast/core/testing/hwdep"
)

type capsLockTestParam struct {
	useCapsLockKey bool
}

func init() {
	testing.AddTest(&testing.Test{
		Func:         PhysicalKeyboardCapsLock,
		Desc:         "Checks that user can lock Caps on physical keyboard",
		Contacts:     []string{"essential-inputs-team@google.com"},
		BugComponent: "b:95887",
		Attr:         []string{"group:mainline", "group:input-tools", "group:hw_agnostic"},
		SoftwareDeps: []string{"inputs_deps", "chrome", "chrome_internal"},
		SearchFlags: util.SearchFlagsWithIMEAndScreenPlay(
			[]ime.InputMethod{ime.DefaultInputMethod},
			[]string{
				"screenplay-24d902b7-11e8-4d22-aa27-7ff395229099",
			}),
		Timeout: 2 * time.Minute,
		Params: []testing.Param{
			{
				Fixture:           fixture.ClamshellNonVK,
				ExtraAttr:         []string{"group:input-tools-upstream", "group:release-health", "release-health_essential_inputs"},
				ExtraHardwareDeps: hwdep.D(pre.InputsStableModels, hwdep.NoSplitModifierKeyboard()),
				Val:               capsLockTestParam{useCapsLockKey: false},
			},
			{
				Name:              "split_modifier",
				Fixture:           fixture.ClamshellNonVK,
				ExtraAttr:         []string{"informational", "group:input-tools-upstream"},
				ExtraHardwareDeps: hwdep.D(pre.InputsStableModels, hwdep.SplitModifierKeyboard()),
				Val:               capsLockTestParam{useCapsLockKey: true},
			},
			{
				Name:              "informational",
				Fixture:           fixture.ClamshellNonVK,
				ExtraAttr:         []string{"informational"},
				ExtraHardwareDeps: hwdep.D(pre.InputsUnstableModels, hwdep.NoSplitModifierKeyboard()),
				Val:               capsLockTestParam{useCapsLockKey: false},
			},
		},
	})
}

func PhysicalKeyboardCapsLock(ctx context.Context, s *testing.State) {
	cr := s.FixtValue().(fixture.FixtData).Chrome
	tconn := s.FixtValue().(fixture.FixtData).TestAPIConn
	uc := s.FixtValue().(fixture.FixtData).UserContext

	cleanupCtx := ctx
	ctx, cancel := ctxutil.Shorten(ctx, 5*time.Second)
	defer cancel()

	defer faillog.DumpUITreeWithScreenshotOnError(cleanupCtx, s.OutDir(), s.HasError, cr, "ui_tree")

	keyboard, err := input.Keyboard(ctx)
	if err != nil {
		s.Fatal("Failed to get keyboard: ", err)
	}
	defer keyboard.Close(ctx)

	ui := uiauto.New(tconn)
	capsOnImageFinder := nodewith.Name("CAPS LOCK is on").Role(role.Image)

	its, err := testserver.LaunchBrowser(ctx, cr, tconn)
	if err != nil {
		s.Fatal("Failed to launch inputs test server: ", err)
	}
	inputField := testserver.TextAreaInputField

	defer its.CloseAll(cleanupCtx)

	// Pressing the shift key by itself does not have any affect if no caps lock.
	// However if the test failed while caps lock is still enabled, shift will
	// disable it. This is just to make sure the state of the caps lock is clean
	// for the next test that uses the fixture.
	defer keyboard.AccelAction("Shift")(cleanupCtx)

	// Split-modifier keyboards (devices with a dedicated fn + Quick Insert key)
	// block Alt+Search in AcceleratorControllerImpl::CanHandleToggleCapsLock
	// and show a nudge to use fn+Quick Insert instead. Use KEY_CAPSLOCK on
	// those models so Caps Lock is toggled via CapsLockEventRewriter.
	enableCapsLockAction := keyboard.AccelAction("Alt+Search")
	if s.Param().(capsLockTestParam).useCapsLockKey {
		enableCapsLockAction = keyboard.TypeKeyAction(input.KEY_CAPSLOCK)
	}

	actionName := "PK enable caps lock, type and disable caps lock"
	if err := uiauto.UserAction(actionName,
		uiauto.Combine(actionName,
			enableCapsLockAction,
			ui.WaitUntilExists(capsOnImageFinder),
			its.Clear(inputField),
			its.ClickFieldAndWaitForActive(inputField),
			keyboard.TypeAction("abcdefghijklmnopqrstuvwxyz01234! ABCDEFGHIJKLMNOPQRSTUVWXYZ01234!"),
			util.WaitForFieldTextToBe(tconn, inputField.Finder(), "ABCDEFGHIJKLMNOPQRSTUVWXYZ01234! abcdefghijklmnopqrstuvwxyz01234!"),
			keyboard.AccelAction("Shift"),
			ui.WaitUntilGone(capsOnImageFinder),
		),
		uc,
		&useractions.UserActionCfg{
			Attributes: map[string]string{
				useractions.AttributeFeature: useractions.FeaturePKTyping,
			},
		},
	)(ctx); err != nil {
		s.Fatal("Failed to validate caps lock: ", err)
	}
}
