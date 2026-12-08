// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package a11y

import (
	"context"
	"slices"
	"time"

	dlcp "go.chromium.org/chromiumos/system_api/dlcservice_proto"
	"go.chromium.org/tast-tests/cros/common/fixture"
	"go.chromium.org/tast-tests/cros/local/a11y"
	"go.chromium.org/tast-tests/cros/local/a11y/chromevox"
	"go.chromium.org/tast-tests/cros/local/audio/crastests"
	"go.chromium.org/tast-tests/cros/local/chrome"
	"go.chromium.org/tast-tests/cros/local/dlc"
	"go.chromium.org/tast/core/ctxutil"
	"go.chromium.org/tast/core/errors"
	"go.chromium.org/tast/core/testing"
)

const brailleTablePref = "settings.a11y.chromevox.braille_table"

func init() {
	testing.AddTest(&testing.Test{
		Func: ChromevoxJapaneseBraille,
		Desc: "Verifies ChromeVox 6-dot Japanese Braille (Tenji) DLC translation, back-translation, and Mozc conversion",
		Contacts: []string{
			"chromeos-a11y-eng@google.com",
			"poromov@chromium.org",
		},
		BugComponent: "b:1272895",
		Attr:         []string{"group:mainline", "informational"},
		SoftwareDeps: []string{"chrome", "dlc"},
		Fixture:      fixture.ChromeLoggedIn,
		Timeout:      3 * time.Minute,
	})
}

func ChromevoxJapaneseBraille(ctx context.Context, s *testing.State) {
	cr := s.FixtValue().(chrome.HasChrome).Chrome()

	cleanupCtx := ctx
	ctx, cancel := ctxutil.Shorten(ctx, 20*time.Second)
	defer cancel()

	tconn, err := cr.TestAPIConn(ctx)
	if err != nil {
		s.Fatal("Failed to create Test API connection: ", err)
	}

	if err := crastests.Mute(ctx); err != nil {
		s.Fatal("Failed to mute device: ", err)
	}
	defer func() {
		if err := crastests.Unmute(cleanupCtx); err != nil {
			s.Error("Failed to unmute device: ", err)
		}
	}()

	origBrailleTable, err := getBrailleTablePref(ctx, tconn)
	if err != nil {
		s.Fatal("Failed to read original brailleTable pref: ", err)
	}
	defer func() {
		if err := setBrailleTablePref(cleanupCtx, tconn, origBrailleTable); err != nil {
			s.Errorf("Failed to restore brailleTable pref to %q: %v", origBrailleTable, err)
		}
	}()

	if err := dlc.Purge(ctx, "tenji-dlc"); err != nil {
		s.Fatal("Failed to purge tenji-dlc before test: ", err)
	}
	defer func() {
		if err := dlc.Purge(cleanupCtx, "tenji-dlc"); err != nil {
			s.Error("Failed to purge tenji-dlc after test: ", err)
		}
	}()

	if err := a11y.SetFeatureEnabled(ctx, tconn, a11y.SpokenFeedback, true); err != nil {
		s.Fatal("Failed to enable ChromeVox: ", err)
	}
	defer func() {
		if err := a11y.ClearFeature(cleanupCtx, tconn, a11y.SpokenFeedback); err != nil {
			s.Error("Failed to disable ChromeVox: ", err)
		}
	}()

	cvconn, err := chromevox.NewConn(ctx, cr)
	if err != nil {
		s.Fatal("Failed to connect to ChromeVox service worker: ", err)
	}
	defer cvconn.Close()

	// Wait for BrailleTranslatorManager and its initial LibLouis tables to load
	// so switching to ja-tenji cannot race with startup initialization.
	if err := cvconn.WaitForExpr(ctx, `Boolean(
		globalThis.TestImportManager &&
		globalThis.TestImportManager.getImports().BrailleTranslatorManager &&
		globalThis.TestImportManager.getImports().TenjiTranslator &&
		globalThis.TestImportManager.getImports().SettingsManager &&
		globalThis.TestImportManager.getImports().OffscreenBridge &&
		globalThis.TestImportManager.getImports().BrailleTranslatorManager.instance &&
		globalThis.TestImportManager.getImports().BrailleTranslatorManager.instance.getTablesForTest().length > 0 &&
		globalThis.TestImportManager.getImports().BrailleTranslatorManager.instance.getDefaultTranslator() !== null
	)`); err != nil {
		s.Fatal("Timed out waiting for ChromeVox BrailleTranslatorManager readiness: ", err)
	}

	s.Log("Switching ChromeVox brailleTable to ja-tenji and initializing tenji-dlc")
	var initResult struct {
		DefaultTableID    string   `json:"defaultTableId"`
		IsTenjiTranslator bool     `json:"isTenjiTranslator"`
		TranslatorName    string   `json:"translatorName"`
		Errors            []string `json:"errors"`
	}
	if err := cvconn.Call(ctx, &initResult, `async () => {
		const imports = TestImportManager.getImports();
		const {BrailleTranslatorManager, TenjiTranslator, SettingsManager} = imports;
		const mgr = BrailleTranslatorManager.instance;

		const errors = [];
		const origConsoleError = console.error;
		console.error = (...args) => {
			errors.push(args.map((a) => (a instanceof Error ? a.message : String(a))).join(' '));
			origConsoleError.apply(console, args);
		};

		let refreshPromise = null;
		const origRefresh = mgr.refresh.bind(mgr);
		mgr.refresh = (...args) => {
			refreshPromise = origRefresh(...args);
			return refreshPromise;
		};

		try {
			if (SettingsManager.getString('brailleTable') !== 'ja-tenji') {
				SettingsManager.set('brailleTable', 'ja-tenji');
			}
			if (refreshPromise) {
				await refreshPromise;
			} else {
				await origRefresh('ja-tenji');
			}
		} finally {
			mgr.refresh = origRefresh;
			console.error = origConsoleError;
		}

		const translator = mgr.getDefaultTranslator();
		return {
			defaultTableId: mgr.defaultTableId_ ?? '',
			isTenjiTranslator: translator instanceof TenjiTranslator,
			translatorName: translator ? translator.constructor.name : 'null',
			errors,
		};
	}`); err != nil {
		s.Fatal("Failed to switch ChromeVox brailleTable to ja-tenji: ", err)
	}

	dlcState, dlcErr := dlc.GetDlcState(ctx, "tenji-dlc")
	if !initResult.IsTenjiTranslator || initResult.DefaultTableID != "ja-tenji" {
		s.Fatalf("TenjiTranslator failed to initialize: defaultTableId=%q (want %q), translator=%q (isTenjiTranslator=%v), swErrors=%q, dlcState=%+v (err=%v)",
			initResult.DefaultTableID, "ja-tenji", initResult.TranslatorName, initResult.IsTenjiTranslator, initResult.Errors, dlcState, dlcErr)
	}
	if dlcErr != nil {
		s.Fatal("Failed to query tenji-dlc state after Tenji initialization: ", dlcErr)
	}
	if state := dlcp.DlcState_State(dlcState.State); state != dlcp.DlcState_INSTALLED {
		s.Fatalf("tenji-dlc state is %s; want %s (dlcState=%+v)", state, dlcp.DlcState_INSTALLED, dlcState)
	}

	s.Log("Verifying 6-dot Japanese Braille (Tenji) forward translation")
	translateCases := []struct {
		input string
		want  string
	}{
		{"こんにちは", "⠪⠴⠇⠗⠄"},
		{"東京", "⠞⠒⠈⠪⠒"},
		{"日本語の点字テスト", "⠇⠮⠴⠐⠪⠎⠀⠟⠴⠐⠳⠀⠟⠹⠞"},
	}
	for _, tc := range translateCases {
		var res struct {
			Braille          string `json:"braille"`
			Bytes            []int  `json:"bytes"`
			TextToBrailleLen int    `json:"textToBrailleLen"`
			BrailleToTextLen int    `json:"brailleToTextLen"`
		}
		if err := cvconn.Call(ctx, &res, `async (text) => {
			const {BrailleTranslatorManager} = TestImportManager.getImports();
			const translator = BrailleTranslatorManager.instance.getDefaultTranslator();
			return await new Promise((resolve) => {
				translator.translate(text, [], (cells, textToBraille, brailleToText) => {
					const bytes = Array.from(new Uint8Array(cells));
					const braille = bytes.map((b) => String.fromCharCode(0x2800 + b)).join('');
					resolve({
						braille,
						bytes,
						textToBrailleLen: textToBraille.length,
						brailleToTextLen: brailleToText.length,
					});
				});
			});
		}`, tc.input); err != nil {
			s.Fatalf("Failed to translate %q: %v", tc.input, err)
		}
		if res.Braille != tc.want {
			s.Errorf("Tenji translate(%q) = %q, want %q", tc.input, res.Braille, tc.want)
		}
		for i, b := range res.Bytes {
			if b < 0 || b > 0x3f {
				s.Errorf("Tenji translate(%q) cell[%d] = 0x%02x, want strictly 6-dot braille (<= 0x3f)", tc.input, i, b)
			}
		}
		if res.TextToBrailleLen == 0 || res.BrailleToTextLen != len(res.Bytes) {
			s.Errorf("Tenji translate(%q) returned invalid offset maps: textToBrailleLen=%d, brailleToTextLen=%d, cells=%d",
				tc.input, res.TextToBrailleLen, res.BrailleToTextLen, len(res.Bytes))
		}
	}

	s.Log("Verifying 6-dot Japanese Braille (Tenji) back-translation")
	backTranslateCases := []struct {
		braille string
		want    string
	}{
		{"⠪⠴⠇⠗⠄", "こんにちわ"},
		{"⠞⠒⠈⠪⠒", "とーきょー"},
	}
	for _, tc := range backTranslateCases {
		var got string
		if err := cvconn.Call(ctx, &got, `async (braille) => {
			const {BrailleTranslatorManager} = TestImportManager.getImports();
			const bytes = new Uint8Array(braille.length);
			for (let i = 0; i < braille.length; i++) {
				bytes[i] = braille.charCodeAt(i) - 0x2800;
			}
			const result = await BrailleTranslatorManager.backTranslate(bytes.buffer);
			return result ?? '';
		}`, tc.braille); err != nil {
			s.Fatalf("Failed to backTranslate %q: %v", tc.braille, err)
		}
		if got != tc.want {
			s.Errorf("Tenji backTranslate(%q) = %q, want %q", tc.braille, got, tc.want)
		}
	}

	s.Log("Verifying Mozc Hiragana-to-Kanji conversion via OffscreenBridge.tenjiConvert")
	convertCases := []struct {
		reading       string
		wantCandidate string
	}{
		{"にほんご", "日本語"},
		{"かんじ", "漢字"},
	}
	for _, tc := range convertCases {
		var candidates []string
		if err := cvconn.Call(ctx, &candidates, `async (reading, maxCandidates) => {
			const {OffscreenBridge} = TestImportManager.getImports();
			return await OffscreenBridge.tenjiConvert(reading, maxCandidates);
		}`, tc.reading, 5); err != nil {
			s.Fatalf("Failed to run OffscreenBridge.tenjiConvert(%q, 5): %v", tc.reading, err)
		}
		if !slices.Contains(candidates, tc.wantCandidate) {
			s.Errorf("OffscreenBridge.tenjiConvert(%q, 5) = %q, want candidates to contain %q", tc.reading, candidates, tc.wantCandidate)
		}
	}
}

func getBrailleTablePref(ctx context.Context, tconn *chrome.TestConn) (string, error) {
	var pref struct {
		Value string `json:"value"`
	}
	if err := tconn.Call(ctx, &pref, "tast.promisify(chrome.settingsPrivate.getPref)", brailleTablePref); err != nil {
		return "", errors.Wrapf(err, "failed to get pref %q", brailleTablePref)
	}
	return pref.Value, nil
}

func setBrailleTablePref(ctx context.Context, tconn *chrome.TestConn, value string) error {
	if err := tconn.Call(ctx, nil, "tast.promisify(chrome.settingsPrivate.setPref)", brailleTablePref, value); err != nil {
		return errors.Wrapf(err, "failed to set pref %q to %q", brailleTablePref, value)
	}
	if err := testing.Poll(ctx, func(ctx context.Context) error {
		got, err := getBrailleTablePref(ctx, tconn)
		if err != nil {
			return testing.PollBreak(err)
		}
		if got != value {
			return errors.Errorf("pref %q value is %q; want %q", brailleTablePref, got, value)
		}
		return nil
	}, &testing.PollOptions{Timeout: 5 * time.Second}); err != nil {
		return errors.Wrapf(err, "pref %q did not reach %q", brailleTablePref, value)
	}
	return nil
}
