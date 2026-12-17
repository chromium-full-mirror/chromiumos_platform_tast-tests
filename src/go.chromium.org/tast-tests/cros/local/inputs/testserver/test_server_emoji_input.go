// Copyright 2021 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package testserver

import (
	"fmt"
	"time"

	"go.chromium.org/tast-tests/cros/local/chrome/ime/emojipicker"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/nodewith"
	"go.chromium.org/tast-tests/cros/local/chrome/uiauto/role"
	"go.chromium.org/tast-tests/cros/local/chrome/useractions"
	"go.chromium.org/tast-tests/cros/local/input"
	"go.chromium.org/tast-tests/cros/local/inputs/util"
)

var emojiMenuFinder = nodewith.NameStartingWith("Emoji")

// TriggerEmojiPickerFromContextMenu launches emoji picker from context menu.
func (its *InputsTestServer) TriggerEmojiPickerFromContextMenu(inputField InputField) uiauto.Action {
	return uiauto.Combine("launches emoji picker from context menu",
		its.RightClickFieldAndWaitForActive(inputField),
		its.ui.LeftClick(emojiMenuFinder),
		emojipicker.WaitUntilExists(its.tconn),
	)
}

// DismissGifNudgeOverlay returns a user action to dismiss gif nudge overlay in PK emoji picker.
func (its *InputsTestServer) DismissGifNudgeOverlay() uiauto.Action {
	ui := emojipicker.NewUICtx(its.tconn)
	return uiauto.Combine("Dismiss gif nudge overlay",
		// Give the emoji picker a chance to fully render the search field.
		ui.WaitUntilExists(emojipicker.SearchFieldFinder),
		// Note: A real mouse click is necessary here rather than DoDefault:
		// 1. It dispatches a pointer event to dismiss the GIF nudge overlay in WebUI.
		// 2. It activates and focuses the search box as the active TextInputClient in Ash IME.
		//    EmojiPageHandler's InsertObserver in Chromium requires the emoji picker to have
		//    text input focus so that closing the picker registers two focus changes (picker blur,
		//    then target field focus) before inserting the emoji (see emoji_page_handler.cc).
		ui.LeftClick(emojipicker.SearchFieldFinder),
		// Wait for the nudge overlay to be dismissed.
		ui.WaitUntilGone(emojipicker.NudgeOverlay),
	)
}

// InputEmojiWithEmojiPicker returns a user action to input Emoji with PK emoji picker on E14s test server.
func (its *InputsTestServer) InputEmojiWithEmojiPicker(uc *useractions.UserContext, inputField InputField, emojiChar string) uiauto.Action {
	emojiCharFinder := emojipicker.NodeFinder.Name(emojiChar).First()
	ui := emojipicker.NewUICtx(its.tconn)

	action := uiauto.Combine(fmt.Sprintf("input emoji with emoji picker on field %v", inputField),
		its.Clear(inputField),
		its.TriggerEmojiPickerFromContextMenu(inputField),
		its.DismissGifNudgeOverlay(),
		// Select item from emoji picker.
		ui.LeftClick(emojiCharFinder),
		// Wait for input value to test emoji.
		util.WaitForFieldTextToBe(uc.TestAPIConn(), inputField.Finder(), emojiChar),
	)

	return uiauto.UserAction(
		"Input Emoji with Emoji Picker",
		action,
		uc,
		&useractions.UserActionCfg{
			Attributes: map[string]string{
				useractions.AttributeFeature:      useractions.FeatureEmojiPicker,
				useractions.AttributeInputField:   string(inputField),
				useractions.AttributeTestScenario: fmt.Sprintf("Input %q into %q field via emoji picker", emojiChar, string(inputField)),
			},
			Tags: []useractions.ActionTag{
				useractions.ActionTagEssentialInputs,
			},
		})
}

// InputEmojiWithEmojiPickerSearch returns a user action to input Emoji with PK emoji picker on E14s test server using search.
func (its *InputsTestServer) InputEmojiWithEmojiPickerSearch(uc *useractions.UserContext, inputField InputField, keyboard *input.KeyboardEventWriter, searchString, emojiChar string) uiauto.Action {
	emojiResultFinder := emojipicker.NodeFinder.NameStartingWith(emojiChar).Role(role.StaticText).First()
	ui := emojipicker.NewUICtx(its.tconn)

	action := uiauto.Combine(fmt.Sprintf("input emoji with emoji picker on field %v", inputField),
		its.Clear(inputField),
		its.TriggerEmojiPickerFromContextMenu(inputField),
		its.DismissGifNudgeOverlay(),
		uiauto.IfFailThen(
			ui.Exists(emojipicker.SearchFieldFinder.Focused()),
			ui.LeftClickUntil(emojipicker.SearchFieldFinder, ui.WithTimeout(2*time.Second).WaitUntilExists(emojipicker.SearchFieldFinder.Focused())),
		),
		keyboard.TypeAction(searchString),
		ui.WithTimeout(10*time.Second).WaitUntilExists(emojiResultFinder),
		ui.LeftClickUntil(emojiResultFinder, ui.WithTimeout(5*time.Second).WaitUntilGone(emojipicker.RootFinder)),
		// Wait for input value to be test Emoji.
		util.WaitForFieldTextToBe(uc.TestAPIConn(), inputField.Finder(), emojiChar),
	)

	return uiauto.UserAction(
		"Input Emoji by search in Emoji Picker",
		action,
		uc,
		&useractions.UserActionCfg{
			Attributes: map[string]string{
				useractions.AttributeFeature:      useractions.FeatureEmojiPicker,
				useractions.AttributeInputField:   string(inputField),
				useractions.AttributeTestScenario: fmt.Sprintf("Search %q for %q then submit", searchString, emojiChar),
			},
			Tags: []useractions.ActionTag{
				useractions.ActionTagEssentialInputs,
			},
		})
}

// InputGifWithEmojiPickerSearch returns a user action to input GIF with PK emoji picker on E14S test server using search.
func (its *InputsTestServer) InputGifWithEmojiPickerSearch(uc *useractions.UserContext, inputField InputField, keyboard *input.KeyboardEventWriter, searchString string) uiauto.Action {

	emojiResultFinder := emojipicker.NodeFinder.Role(role.Button).NameContaining("GIF").First()
	ui := emojipicker.NewUICtx(its.tconn)

	action := uiauto.Combine(fmt.Sprintf("input emoji with emoji picker on field %v", inputField),
		its.Clear(inputField),
		its.TriggerEmojiPickerFromContextMenu(inputField),
		its.DismissGifNudgeOverlay(),
		uiauto.IfFailThen(
			ui.Exists(emojipicker.SearchFieldFinder.Focused()),
			ui.LeftClickUntil(emojipicker.SearchFieldFinder, ui.WithTimeout(2*time.Second).WaitUntilExists(emojipicker.SearchFieldFinder.Focused())),
		),
		keyboard.TypeAction(searchString),
		ui.WithTimeout(15*time.Second).WaitUntilExists(emojiResultFinder),
		ui.LeftClickUntil(emojiResultFinder, ui.WithTimeout(5*time.Second).WaitUntilGone(emojipicker.RootFinder)),
		its.WaitUntilFieldContainsImages(inputField),
	)

	return uiauto.UserAction(
		"Input GIF by search in Emoji Picker",
		action,
		uc,
		&useractions.UserActionCfg{
			Attributes: map[string]string{
				useractions.AttributeFeature:      useractions.FeatureEmojiPicker,
				useractions.AttributeInputField:   string(inputField),
				useractions.AttributeTestScenario: fmt.Sprintf("Search %q for GIF then submit", searchString),
			},
			Tags: []useractions.ActionTag{
				useractions.ActionTagEssentialInputs,
			},
		})
}
