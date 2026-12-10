// Copyright 2023 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

// Package tts provides functions to assist with interacting with text-to-speech
// engines.
package tts

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"go.chromium.org/tast-tests/cros/local/chrome"
	"go.chromium.org/tast-tests/cros/local/input"
	"go.chromium.org/tast/core/errors"
	"go.chromium.org/tast/core/testing"
)

// List of extension IDs and service worker paths.
const (
	ESpeakExtensionID      = "dakbfdmgjiabojdgbiljlhgjbokobjpg"
	espeakServiceWorker    = "espeak_tts_engine.js"
	GoogleTTSExtensionID   = "gjjabgpgjpampikjhjpfhneeoapjbjaf"
	googleTTSServiceWorker = "googletts_engine_js_bin-bundle.js"
)

// SetRate sets the speaking rate of the tts, relative to the default rate (1.0).
func SetRate(ctx context.Context, tconn *chrome.TestConn, rate float64) error {
	return tconn.Call(ctx, nil, "tast.promisify(chrome.settingsPrivate.setPref)", "settings.tts.speech_rate", rate)
}

// VoiceData stores information necessary to identify TTS voices.
type VoiceData struct {
	ExtID  string `json:"extensionId"`
	Locale string `json:"lang"`
	Name   string `json:"voiceName"`
}

// GoogleTTSEnUsVoice is a convenience method that returns VoiceData that
// represents the en-US voice for the Google text to speech engine.
func GoogleTTSEnUsVoice() VoiceData {
	return VoiceData{
		ExtID:  GoogleTTSExtensionID,
		Locale: "en-US",
	}
}

// GoogleTTSEsEsVoice is a convenience method that returns VoiceData that
// represents the es-ES voice for the Google text to speech engine.
func GoogleTTSEsEsVoice() VoiceData {
	return VoiceData{
		ExtID:  GoogleTTSExtensionID,
		Locale: "es-ES",
	}
}

// GoogleTTSFrFrVoice is a convenience method that returns VoiceData that
// represents the fr-FR voice for the Google text to speech engine.
func GoogleTTSFrFrVoice() VoiceData {
	return VoiceData{
		ExtID:  GoogleTTSExtensionID,
		Locale: "fr-FR",
	}
}

// GoogleTTSHiInVoice is a convenience method that returns VoiceData that
// represents the hi-IN voice for the Google text to speech engine.
func GoogleTTSHiInVoice() VoiceData {
	return VoiceData{
		ExtID:  GoogleTTSExtensionID,
		Locale: "hi-IN",
	}
}

// GoogleTTSJaJpVoice is a convenience method that returns VoiceData that
// represents the ja-JP voice for the Google text to speech engine.
func GoogleTTSJaJpVoice() VoiceData {
	return VoiceData{
		ExtID:  GoogleTTSExtensionID,
		Locale: "ja-JP",
	}
}

// GoogleTTSNlNlVoice is a convenience method that returns VoiceData that
// represents the nl-NL voice for the Google text to speech engine.
func GoogleTTSNlNlVoice() VoiceData {
	return VoiceData{
		ExtID:  GoogleTTSExtensionID,
		Locale: "nl-NL",
	}
}

// EspeakElVoice is a convenience method that returns VoiceData that represents
// the el (Greek) voice for the eSpeak text to speech engine. Note: eSpeak does
// not come with an English voice built-in. We use Greek in many tests because
// it's built-in and capable of speaking English words.
func EspeakElVoice() VoiceData {
	return VoiceData{
		ExtID:  ESpeakExtensionID,
		Locale: "el",
	}
}

// Voices returns the current TTS voices which are available.
func Voices(ctx context.Context, conn interface {
	Eval(ctx context.Context, expr string, out interface{}) error
}) ([]VoiceData, error) {
	return voicesImpl(ctx, conn)
}

// voicesImpl implements the Voices for both TestConn and the Conn for Chrome Vox.
// Specifically, the extension connected from conn must have tast library and
// permission to use TTS.
func voicesImpl(
	ctx context.Context,
	conn interface {
		Eval(ctx context.Context, expr string, out interface{}) error
	}) ([]VoiceData, error) {
	var voices []VoiceData
	if err := conn.Eval(ctx, "tast.promisify(chrome.tts.getVoices)()", &voices); err != nil {
		return nil, err
	}
	return voices, nil
}

// EngineData represents data for a TTS extension service worker. ExtID
// specifies the ID of the extension. If |UseOnSpeakWithAudioStream| is true,
// we listen to onSpeakWithAudioStream when accumulating utterances. Otherwise,
// we listen to onSpeak.
type EngineData struct {
	ExtID                     string
	UseOnSpeakWithAudioStream bool
}

// GoogleTTSEngine is a convenience method that returns EngineData that
// represents the Google text to speech engine.
func GoogleTTSEngine() EngineData {
	return EngineData{
		ExtID:                     GoogleTTSExtensionID,
		UseOnSpeakWithAudioStream: false,
	}
}

// EspeakEngine is a convenience method that returns EngineData that
// represents the eSpeak text to speech engine.
func EspeakEngine() EngineData {
	return EngineData{
		ExtID:                     ESpeakExtensionID,
		UseOnSpeakWithAudioStream: true,
	}
}

// SpeechMonitor represents a connection to a TTS extension service worker and
// is used to verify spoken utterances.
type SpeechMonitor struct {
	conn *chrome.Conn
}

// targetURL returns the DevTools target URL for the TTS extension's MV3
// service worker.
func targetURL(extID string) (string, error) {
	switch extID {
	case GoogleTTSExtensionID:
		return chrome.ExtensionServiceWorkerURL(extID, googleTTSServiceWorker), nil
	case ESpeakExtensionID:
		return chrome.ExtensionServiceWorkerURL(extID, espeakServiceWorker), nil
	default:
		return "", errors.Errorf("unsupported TTS extension ID %q", extID)
	}
}

// waitForTargetReady waits until the connected TTS service worker is
// initialized and ready for test instrumentation.
func waitForTargetReady(ctx context.Context, conn *chrome.Conn, extID string) error {
	readyCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	if extID == ESpeakExtensionID {
		if err := conn.WaitForExpr(readyCtx, `typeof chrome !== 'undefined' && Boolean(chrome.ttsEngine && chrome.ttsEngine.onSpeakWithAudioStream)`); err != nil {
			return errors.Wrap(err, "timed out waiting for the eSpeak TTS service worker to initialize")
		}
		return nil
	}

	if err := conn.WaitForExpr(readyCtx, `typeof chrome !== 'undefined' && Boolean(chrome.runtime && chrome.extension)`); err != nil {
		return errors.Wrap(err, "timed out waiting for Google TTS extension APIs to initialize")
	}

	// In split-incognito contexts (OOBE and Guest), Google TTS loads two
	// service workers and skips initializing globalThis.engine in the
	// non-incognito worker (googletts_engine_chromiumos_loader.js). Reject
	// that inactive worker immediately instead of waiting for a timeout.
	var skipNonIncognito bool
	if err := conn.Eval(readyCtx, `chrome.runtime.getManifest().incognito === 'split' && !chrome.extension.inIncognitoContext`, &skipNonIncognito); err != nil {
		testing.ContextLog(ctx, "Failed to check Google TTS split-incognito context: ", err)
	} else if skipNonIncognito {
		return errors.New("Google TTS non-incognito split-mode worker does not initialize engine")
	}

	// Wait for the Google TTS engine instance to finish initializing.
	if err := conn.WaitForExpr(readyCtx, "Boolean(globalThis.engine)"); err != nil {
		return errors.Wrap(err, "timed out waiting for the Google TTS service worker to initialize")
	}
	return nil
}

// RelevantSpeechMonitor searches through all possible connections to TTS
// service workers and returns a SpeechMonitor for the one that matches
// engineData. If no matching TTS target can be found, then all test
// connections will be closed before returning. Otherwise the calling function
// will close the connection.
func RelevantSpeechMonitor(ctx context.Context, c *chrome.Chrome, tconn *chrome.TestConn, engineData EngineData) (*SpeechMonitor, error) {
	extID := engineData.ExtID
	url, err := targetURL(extID)
	if err != nil {
		return nil, err
	}

	if err := ensureTTSEngineLoaded(ctx, tconn, engineData); err != nil {
		return nil, errors.Wrap(err, "failed to wait for the TTS engine to load")
	}

	targets, err := c.FindTargets(ctx, chrome.MatchTargetURL(url))
	if err != nil {
		return nil, err
	}

	// Find and connect to the correct TTS extension service worker. For each
	// potential target:
	// 1. Connect to the target and wait for it to initialize.
	// 2. Create a SpeechMonitor for the target.
	// 3. Send a test utterance using chrome.tts.speak().
	// 4. Try to use the SpeechMonitor to consume the utterance. If it doesn't
	// consume, then we can assume that the current target is not the correct one.
	for _, t := range targets {
		var extConn *chrome.Conn
		// A helper function that will return an error if there was an error with
		// creating a SpeechMonitor. If this function returns an error, then we will
		// close extConn and continue to the next target.
		candidateMonitor, err := func() (*SpeechMonitor, error) {
			// Use a poll to connect to the candidate TTS target.
			if err := testing.Poll(ctx, func(ctx context.Context) error {
				var err error
				extConn, err = c.NewConnForTarget(ctx, chrome.MatchTargetID(t.TargetID))
				return err
			}, &testing.PollOptions{Timeout: 10 * time.Second}); err != nil {
				return nil, errors.Wrap(err, "failed to create a connection to candidate TTS target")
			}

			if err := waitForTargetReady(ctx, extConn, extID); err != nil {
				return nil, err
			}

			// Create SpeechMonitor.
			candidateMonitor, err := newSpeechMonitor(ctx, extConn, engineData)
			if err != nil {
				return nil, errors.Wrap(err, "could not create a speech monitor")
			}

			return candidateMonitor, nil
		}()

		if err != nil {
			testing.ContextLog(ctx, "skipping target with ID ", t.TargetID, " for reason: ", err)
			if extConn != nil {
				extConn.Close()
			}
			continue
		}

		// A helper function that will return an error if there was a problem with
		// candidateMonitor. If this function returns an error, then we will close
		// candidateMonitor and continue to the next target.
		if err := func() error {
			// Send a test utterance from tts.
			expr := fmt.Sprintf("chrome.tts.speak('Testing', {extensionId: '%s'});", engineData.ExtID)
			if err := tconn.Eval(ctx, expr, nil); err != nil {
				return errors.Wrap(err, "failed to send a test utterance")
			}

			// Attempt to consume the test utterance.
			if err := candidateMonitor.Consume(ctx, []SpeechExpectation{StringExpectation{"Testing"}}); err != nil {
				return errors.Wrap(err, "failed to consume the test utterance")
			}

			return nil
		}(); err != nil {
			testing.ContextLog(ctx, "skipping target with ID ", t.TargetID, " for reason: ", err)
			candidateMonitor.Close()
			continue
		}

		// If we get here, then we found the target we are looking for. Return the
		// SpeechMonitor for the target.
		return candidateMonitor, nil
	}

	return nil, errors.New("failed to connect to a TTS target and create a speech monitor")
}

// newSpeechMonitor connects to a TTS extension, specified by conn and engineData, and
// starts accumulating utterances. Call Consume to compare expected and actual
// utterances.
func newSpeechMonitor(ctx context.Context, conn *chrome.Conn, engineData EngineData) (*SpeechMonitor, error) {
	if err := startAccumulatingUtterances(ctx, conn, engineData); err != nil {
		return nil, errors.Wrap(err, "failed to inject JavaScript to accumulate utterances")
	}
	return &SpeechMonitor{conn}, nil
}

// Eval evaluates JavaScript in the context of the target represented by sm.conn.
func (sm *SpeechMonitor) Eval(ctx context.Context, expr string, out interface{}) error {
	return sm.conn.Eval(ctx, expr, out)
}

// Close closes the connection to the TTS extension's target.
func (sm *SpeechMonitor) Close() error {
	return sm.conn.Close()
}

// ensureTTSEngineLoaded is a helper function for RelevantSpeechMonitor. It
// ensures that the desired TTS engine is awake and loaded
// before trying to connect to it. Otherwise, we will get errors when trying to
// create a new SpeechMonitor for an engine that hasn't loaded.
func ensureTTSEngineLoaded(ctx context.Context, tconn *chrome.TestConn, engineData EngineData) error {
	// Call chrome.tts.getVoices() and check for a loaded voice with the specified
	// engine ID.
	if err := testing.Poll(ctx, func(ctx context.Context) error {
		var voices []VoiceData
		if err := tconn.Eval(ctx, "tast.promisify(chrome.tts.getVoices)()", &voices); err != nil {
			return err
		}

		for _, voice := range voices {
			if voice.ExtID == engineData.ExtID {
				return nil
			}
		}

		return errors.New("TTS engine hasn't loaded yet")
	}, &testing.PollOptions{Timeout: 10 * time.Second}); err != nil {
		return errors.Wrap(err, "failed to wait for the TTS engine to load")
	}

	expr := fmt.Sprintf(`new Promise((resolve, reject) => {
		chrome.tts.speak('wakeUp', {
			extensionId: %q,
			onEvent: function(event) {
				if (event.type === chrome.tts.EventType.START ||
						event.type === chrome.tts.EventType.INTERRUPTED) {
					// START suggests that TTS extension is fully ready.
					// If speech was interrupted, then the engine is already awake
					// and ready.
					// It's okay to return at this point.
					resolve();
				} else if (event.type === chrome.tts.EventType.ERROR) {
					reject(new Error(event.errorMessage));
				} else if (event.type === chrome.tts.EventType.CANCELLED) {
					reject(new Error("Unexpected event type: " + event.type));
				}
				// not interested in other event types.
			}},
			function()  {
				if (chrome.runtime.lastError) {
					reject(new Error(chrome.runtime.lastError.message));
				}
			});
	})`, engineData.ExtID)
	if err := tconn.Eval(ctx, expr, nil); err != nil {
		return errors.Wrap(err, "failed to wake up TTS engine")
	}

	return nil
}

// SpeakOptions represents a chrome.tts.SpeakOptions. See:
// https://developer.chrome.com/docs/extensions/reference/ttsEngine/#type-SpeakOptions
type SpeakOptions struct {
	Lang  string  `json:"lang"`
	Pitch float32 `json:"pitch"`
	Rate  float32 `json:"rate"`
	Name  string  `json:"voiceName"`
}

// UtteranceData defines the data included in a Text to Speech utterance.
type UtteranceData struct {
	Utterance string       `json:"utterance"`
	Options   SpeakOptions `json:"options"`
}

func (ud UtteranceData) String() string {
	return fmt.Sprintf("'%s' (lang: %s, rate: %.2f, pitch: %.2f, voiceName: %s)", ud.Utterance, ud.Options.Lang, ud.Options.Rate, ud.Options.Pitch, ud.Options.Name)
}

// SpeechExpectation defines an interface for a speech expectation.
type SpeechExpectation interface {
	matches(utteranceData UtteranceData) error
}

// RegexExpectation represents data for a speech expectation, where |expectation|
// is a regular expression.
type RegexExpectation struct {
	expectation string
}

// StringExpectation represents data for a speech expectation, where |expectation|
// is a string.
type StringExpectation struct {
	expectation string
}

// OptionsExpectation represents data for a speech expectation, where |expectation|
// is a string and expectedOptions is a SpeakOptions object with pitch, rate, lang, and voice name.
type OptionsExpectation struct {
	expectation     string
	expectedOptions SpeakOptions
}

func (re RegexExpectation) matches(utteranceData UtteranceData) error {
	matched, err := regexp.MatchString(re.expectation, utteranceData.Utterance)
	if !matched || err != nil {
		return errors.Errorf("expected pattern: %s does not match utterance: %s", re.expectation, utteranceData.Utterance)
	}

	return nil
}

func (se StringExpectation) matches(utteranceData UtteranceData) error {
	if se.expectation != utteranceData.Utterance {
		return errors.Errorf("expected utterance: %s does not match utterance: %s", se.expectation, utteranceData.Utterance)
	}

	return nil
}

func (oe OptionsExpectation) matches(utteranceData UtteranceData) error {
	var errs []string
	if oe.expectation != utteranceData.Utterance {
		errs = append(errs, fmt.Sprintf("expected utterance: %v does not match utterance: %v", oe.expectation, utteranceData.Utterance))
	}

	if oe.expectedOptions.Lang != "" && oe.expectedOptions.Lang != utteranceData.Options.Lang {
		errs = append(errs, fmt.Sprintf("expected lang: %v does not match lang: %v", oe.expectedOptions.Lang, utteranceData.Options.Lang))
	}

	if oe.expectedOptions.Pitch != 0 && oe.expectedOptions.Pitch != utteranceData.Options.Pitch {
		errs = append(errs, fmt.Sprintf("expected pitch: %.2f does not match pitch: %.2f", oe.expectedOptions.Pitch, utteranceData.Options.Pitch))
	}

	if oe.expectedOptions.Rate != 0 && oe.expectedOptions.Rate != utteranceData.Options.Rate {
		errs = append(errs, fmt.Sprintf("expected rate: %.2f does not match rate: %.2f", oe.expectedOptions.Rate, utteranceData.Options.Rate))
	}

	if oe.expectedOptions.Name != "" && oe.expectedOptions.Name != utteranceData.Options.Name {
		errs = append(errs, fmt.Sprintf("expected voice name: %v does not match voice name: %v", oe.expectedOptions.Name, utteranceData.Options.Name))
	}

	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}

	return nil
}

func (oe OptionsExpectation) String() string {
	return fmt.Sprintf("'%s' (lang: %s, rate: %.2f, pitch: %.2f, voiceName: %s)", oe.expectation, oe.expectedOptions.Lang, oe.expectedOptions.Pitch, oe.expectedOptions.Rate, oe.expectedOptions.Name)
}

// NewRegexExpectation is a convenience method for creating a RegexExpectation
// object.
func NewRegexExpectation(expectation string) RegexExpectation {
	return RegexExpectation{expectation}
}

// NewStringExpectation is a convenience method for creating a StringExpectation
// object.
func NewStringExpectation(expectation string) StringExpectation {
	return StringExpectation{expectation}
}

// NewOptionsExpectation is a convenience method for creating an OptionsExpectation
// object.
func NewOptionsExpectation(utterance, lang string, pitch, rate float32) OptionsExpectation {
	return OptionsExpectation{utterance, SpeakOptions{Lang: lang, Pitch: pitch, Rate: rate}}
}

// NewOptionsVoiceExpectation is a convenience method for creating an
// OptionsExpectation object with voice-related parameters.
func NewOptionsVoiceExpectation(utterance, lang, voiceName string) OptionsExpectation {
	return OptionsExpectation{utterance, SpeakOptions{Lang: lang, Name: voiceName}}
}

// Consume ensures that the expectations were spoken by the TTS engine. It also
// consumes all utterances accumulated in the TTS extension's target.
// For each expectation we:
// 1. Shift the next spoken utterance off of testUtterances. This ensures that
// we never compare against stale utterances; a spoken utterance is either
// matched or discarded.
// 2. Check if the utterance matches the expectation.
// TODO(b:291094454): Add another method that takes the timeout as a parameter.
func (sm *SpeechMonitor) Consume(ctx context.Context, expectations []SpeechExpectation) error {
	var actual []UtteranceData
	for _, exp := range expectations {
		// Use a poll to allow time for each utterance to be spoken.
		if err := testing.Poll(ctx, func(ctx context.Context) error {
			var utteranceData UtteranceData
			if err := sm.conn.Eval(ctx, "testUtterances.shift()", &utteranceData); err != nil {
				return errors.Wrap(err, "couldn't assign utterance to value of testUtterances.shift() (testUtterances is likely empty)")
			}

			actual = append(actual, utteranceData)
			if err := exp.matches(utteranceData); err != nil {
				return errors.Wrap(err, "expected utterance/pattern hasn't been matched yet")
			}

			return nil
		}, &testing.PollOptions{Timeout: 30 * time.Second}); err != nil {
			return errors.Errorf("expected: %q, but got: %q", expectations, actual)
		}
	}

	return nil
}

// PressKeysAndConsumeExpectations presses keys and ensures that the expectations
// were spoken by the TTS engine.
func PressKeysAndConsumeExpectations(ctx context.Context, sm *SpeechMonitor, keySequence []string, expectations []SpeechExpectation) error {
	// Open a connection to the keyboard.
	ew, err := input.Keyboard(ctx)
	if err != nil {
		return errors.Wrap(err, "error with creating EventWriter from keyboard")
	}
	defer ew.Close(ctx)

	for _, keys := range keySequence {
		if err := ew.Accel(ctx, keys); err != nil {
			return errors.Wrapf(err, "error when pressing the keys: %s", keys)
		}
	}

	if err := sm.Consume(ctx, expectations); err != nil {
		return errors.Wrapf(err, "error when consuming expectations after pressing keys: %q", keySequence)
	}

	return nil
}

// startAccumulatingUtterances injects JavaScript into conn's target to
// accumulate spoken utterances. This function only supports the Google
// TTS and eSpeak TTS engines. If engineData.UseOnSpeakWithAudioStream is true,
// then we will listen to onSpeakWithAudioStream when accumulating utterances.
// Otherwise, we will listen to onSpeak.
func startAccumulatingUtterances(ctx context.Context, conn *chrome.Conn, engineData EngineData) error {
	if engineData.UseOnSpeakWithAudioStream {
		return conn.Eval(ctx, `
			if (!self.testUtterances) {
		    self.testUtterances = [];
		    chrome.ttsEngine.onSpeakWithAudioStream.addListener((utterance, options) => self.testUtterances.push({utterance: utterance, options: options}));
		  }
	`, nil)
	}

	// Google TTS has a built-in member that can be modified to signal that this
	// is a Tast test. Once testUtterances is defined and isTastTest_ is set to
	// true, Google TTS populates window.testUtterances inside synthesize().
	// Because window is undefined in MV3 service workers, alias globalThis.window
	// to globalThis before setting isTastTest_ so synthesize() records utterances
	// without modifying the shipped Google TTS extension bundle.
	return conn.Eval(ctx, `
	if (typeof globalThis.window === 'undefined') {
		globalThis.window = globalThis;
	}
	if (!globalThis.testUtterances) {
		globalThis.testUtterances = [];
	}
	if (!globalThis.engine.isTastTest_) {
		globalThis.engine.isTastTest_ = true;
	}
`, nil)
}

// SendSpeechRequest is a function that can be used to directly invoke speech
// from a TTS engine. This is useful for testing and verifying speech output
// without having to setup an accessibility feature e.g. ChromeVox or
// Select-to-Speak.
func (sm *SpeechMonitor) SendSpeechRequest(ctx context.Context, text string) error {
	return sm.Eval(ctx, fmt.Sprintf("chrome.tts.speak('%s')", text), nil)
}
