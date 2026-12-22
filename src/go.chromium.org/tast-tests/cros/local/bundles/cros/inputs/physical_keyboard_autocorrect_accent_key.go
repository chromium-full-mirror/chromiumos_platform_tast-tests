// Copyright 2022 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package inputs

import (
	"context"
	"fmt"
	"time"

	"go.chromium.org/tast-tests/cros/local/chrome"
	"go.chromium.org/tast-tests/cros/local/chrome/ime"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/faillog"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/imesettings"
	"go.chromium.org/tast-tests/cros/local/chrome/useractions"
	"go.chromium.org/tast-tests/cros/local/input"
	"go.chromium.org/tast-tests/cros/local/inputs/fixture"
	"go.chromium.org/tast-tests/cros/local/inputs/pre"
	"go.chromium.org/tast-tests/cros/local/inputs/testserver"
	"go.chromium.org/tast-tests/cros/local/inputs/util"
	"go.chromium.org/tast/core/ctxutil"
	"go.chromium.org/tast/core/errors"
	"go.chromium.org/tast/core/testing"
	"go.chromium.org/tast/core/testing/hwdep"
)

func init() {
	testing.AddTest(&testing.Test{
		Func: PhysicalKeyboardAutocorrectAccentKey,
		Desc: "Checks that physical keyboard with accent keys can perform typing with autocorrects",
		Contacts: []string{
			// PoC
			"essential-inputs-team@google.com",
		},
		BugComponent: "b:95887",
		Attr:         []string{"group:mainline", "group:input-tools", "group:hw_agnostic"},
		SoftwareDeps: []string{"inputs_deps", "chrome", "chrome_internal"},
		Timeout:      5 * time.Minute,
		Params: []testing.Param{
			{
				Fixture:           fixture.ClamshellNonVK,
				ExtraHardwareDeps: hwdep.D(pre.InputsStableModels),
				ExtraAttr:         []string{"group:input-tools-upstream", "group:release-health", "release-health_essential_inputs"},
			},
			{
				Name:              "informational",
				Fixture:           fixture.ClamshellNonVK,
				ExtraHardwareDeps: hwdep.D(pre.InputsUnstableModels),
				ExtraAttr:         []string{"informational"},
			},
		},
	})
}

func PhysicalKeyboardAutocorrectAccentKey(ctx context.Context, s *testing.State) {
	cr := s.FixtValue().(fixture.FixtData).Chrome
	tconn := s.FixtValue().(fixture.FixtData).TestAPIConn
	uc := s.FixtValue().(fixture.FixtData).UserContext

	cleanupCtx := ctx
	ctx, cancel := ctxutil.Shorten(ctx, 5*time.Second)
	defer cancel()

	defer faillog.DumpUITreeWithScreenshotOnError(cleanupCtx, s.OutDir(), s.HasError, cr, "ui_tree")

	its, err := testserver.LaunchBrowser(ctx, cr, tconn)
	if err != nil {
		s.Fatal("Failed to launch inputs test server: ", err)
	}
	defer its.CloseAll(cleanupCtx)

	inputMethod := ime.FrenchFrance

	// Install French and enable PK auto-correction before activating so that
	// NativeInputMethodEngineObserver::OnActivate connects to the native Mojo
	// IME service and starts downloading/loading the fr-FR FST language pack.
	// Wait for isInputMethodReadyForTesting instead of using Activate's fixed
	// 17s sleep, which can expire before the fr-FR language pack download
	// completes.
	if err := uiauto.NamedCombine(fmt.Sprintf("set current input method to: %q with PK autocorrect", inputMethod),
		inputMethod.Install(tconn),
		imesettings.SetPKAutoCorrection(uc, inputMethod, imesettings.AutoCorrectionOn),
		inputMethod.SetCurrentInputMethod(tconn),
		waitForPKAutocorrectReady(tconn, inputMethod, 60*time.Second),
	)(ctx); err != nil {
		s.Fatalf("Failed to set current input method to %q: %v", inputMethod, err)
	}
	uc.SetAttribute(useractions.AttributeInputMethod, inputMethod.Name)

	kb, err := input.Keyboard(ctx)
	if err != nil {
		s.Fatal("Failed to get keyboard: ", err)
	}
	defer kb.Close(cleanupCtx)

	defer func(ctx context.Context) {
		if err := inputMethod.ResetSettings(tconn)(ctx); err != nil {
			// Only log errors in cleanup.
			s.Log("Failed to reset IME settings: ", err)
		}
	}(cleanupCtx)

	inputField := testserver.TextAreaInputField

	const (
		typeKeys            = "d2jq"
		inputString         = "déja"
		autocorrectedString = "déjà"
	)

	action := uiauto.Combine("validate PK autocorrect with accent keys",
		its.ClearThenClickFieldAndWaitForActive(inputField),
		kb.TypeAction(typeKeys),
		util.WaitForFieldTextToBe(tconn, inputField.Finder(), inputString),
		kb.AccelAction("space"),
		util.WaitForFieldTextToBe(tconn, inputField.Finder(), autocorrectedString+" "),
	)

	if err := uiauto.UserAction("PK input accent keys with auto-correct on",
		action,
		uc,
		&useractions.UserActionCfg{
			Attributes: map[string]string{
				useractions.AttributeInputField:   string(inputField),
				useractions.AttributeFeature:      useractions.FeatureAutoCorrection,
				useractions.AttributeTestScenario: fmt.Sprintf(`Input %q get %q`, inputString, autocorrectedString),
			}},
	)(ctx); err != nil {
		s.Fatal("Failed to validate PK autocorrect with accent keys: ", err)
	}
}

// waitForPKAutocorrectReady polls until im is active and its native Mojo PK
// autocorrect decoder (e.g., fr-FR FST language pack) reports ready via
// chrome.autotestPrivate.isInputMethodReadyForTesting.
func waitForPKAutocorrectReady(tconn *chrome.TestConn, im ime.InputMethod, timeout time.Duration) uiauto.Action {
	return func(ctx context.Context) error {
		fullyQualifiedIMEID, err := im.FullyQualifiedIMEID(ctx, tconn)
		if err != nil {
			return errors.Wrapf(err, "failed to get fully qualified IME ID of %q", im)
		}
		start := time.Now()
		if err := testing.Poll(ctx, func(ctx context.Context) error {
			currentIME, err := ime.CurrentInputMethod(ctx, tconn)
			if err != nil {
				return errors.Wrap(err, "failed to get current IME")
			}
			if currentIME != fullyQualifiedIMEID {
				return errors.Errorf("current IME is %q; want %q", currentIME, fullyQualifiedIMEID)
			}
			var ready bool
			if err := tconn.Call(ctx, &ready, `tast.promisify(chrome.autotestPrivate.isInputMethodReadyForTesting)`); err != nil {
				return errors.Wrap(err, "failed to check input method readiness")
			}
			if !ready {
				return errors.Errorf("input method %q is not ready yet", im.ID)
			}
			return nil
		}, &testing.PollOptions{Timeout: timeout, Interval: 200 * time.Millisecond}); err != nil {
			return err
		}
		testing.ContextLogf(ctx, "Input method %q became ready in %v", im.ID, time.Since(start))
		return nil
	}
}
