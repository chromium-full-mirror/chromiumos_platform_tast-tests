// Copyright 2021 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package extension

import (
	"fmt"
	"os"
	"path/filepath"

	"go.chromium.org/tast-tests/cros/common/chrome/extension"
	"go.chromium.org/tast/core/errors"
)

const (
	// TestExtensionID is an extension ID of the autotest extension. It
	// corresponds to testExtensionKey.
	TestExtensionID = "behllobkkfkfnphdnhnkndlbkcpglgmj"

	// SigninProfileTestExtensionID is an id of the test extension which is
	// allowed for signin profile (see http://crrev.com/772709 for details).
	// It corresponds to Var("ui.signinProfileTestExtensionManifestKey").
	SigninProfileTestExtensionID = "mecfefiddjlmabpeilblgegnbioikfmp"

	// testExtensionKey is a manifest key of the autotest extension.
	testExtensionKey = "MIGfMA0GCSqGSIb3DQEBAQUAA4GNADCBiQKBgQDuUZGKCDbff6IRaxa4Pue7PPkxwPaNhGT3JEqppEsNWFjM80imEdqMbf3lrWqEfaHgaNku7nlpwPO1mu3/4Hr+XdNa5MhfnOnuPee4hyTLwOs3Vzz81wpbdzUxZSi2OmqMyI5oTaBYICfNHLwcuc65N5dbt6WKGeKgTpp4v7j7zwIDAQAB"

	// TastLibraryLoadedExpr is a JavaScript expression that checks if the 'tast' library is defined.
	TastLibraryLoadedExpr = `typeof tast != 'undefined'`
)

// testExtension describes information of a test extension.
type testExtension struct {
	dir string
	id  string
}

// prepareTestExtension prepares a test extension at dir. dir should not exist
// at the beginning. key is a private key for the extension. id is an expected
// ID of the extension.
// extraBgJs is the extra JavaScript that will be appended to the test extension's
// background.js file.
func prepareTestExtension(dir, key, id, extraBgJs, clientID string) (e *testExtension, retErr error) {
	// Ensure dir does not exist at the beginning.
	if _, err := os.Stat(dir); err == nil {
		return nil, errors.Errorf("%s must not exist at the beginning", dir)
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}
	defer func() {
		if retErr != nil {
			os.RemoveAll(dir)
		}
	}()

	actualID, err := writeTestExtension(dir, key, extraBgJs, clientID)
	if err != nil {
		return nil, err
	}
	if actualID != id {
		return nil, errors.Errorf("unexpected extension ID: got %q; want %q", actualID, id)
	}

	// Chrome hangs with a nonsensical "Extension error: Failed to load extension
	// from: . Manifest file is missing or unreadable." error if an extension directory
	// is owned by another user.
	if err := ChownContentsToChrome(dir); err != nil {
		return nil, err
	}
	return &testExtension{
		dir: dir,
		id:  id,
	}, nil
}

// ID returns the ID of the extension.
func (e *testExtension) ID() string {
	return e.id
}

// Dir returns a directory path where the extension is located.
func (e *testExtension) Dir() string {
	return e.dir
}

// writeTestExtension writes an empty extension with access to different
// Chrome APIs, needed for performing various tasks without interacting with the
// UI (e.g. enabling the ARC Play Store). Passed key is used for the manifest
// key. The extension's ID is returned.
// extraBgJs is the extra JavaScript that will be appended to the test extension's
// background.js file.
// clientID is an OAuth Client ID to use in some chrome.identity APIs.
func writeTestExtension(dir, key, extraBgJs, clientID string) (id string, err error) {
	if err = os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}

	var oauthConfig string
	if clientID != "" {
		oauthConfig = fmt.Sprintf(`
  "oauth2": {
    "client_id": "%s",
    "scopes": []
  },
`, clientID)
	}
	// Based on Autotest's client/common_lib/cros/autotest_private_ext/manifest.json and
	// client/cros/multimedia/multimedia_test_extension/manifest.json. Key must be
	// present in the manifest to generate stable extension id.
	var manifest = fmt.Sprintf(`{
  "key": %q,
  "description": "Permits access to various APIs by tests",
  "name": "Test API extension",
  "background": { "service_worker": "background.js" },
  "incognito": "split",
  "manifest_version": 3,
  "version": "0.1",%s
  "permissions": [
    "accessibilityFeatures.modify",
    "accessibilityFeatures.read",
    "audio",
    "autotestPrivate",
    "bluetoothPrivate",
    "browsingData",
    "clipboardRead",
    "clipboardWrite",
    "contentSettings",
    "desktopCapture",
    "feedbackPrivate",
    "fontSettings",
    "i18n",
    "identity",
    "inputMethodPrivate",
    "languageSettingsPrivate",
    "management",
    "metricsPrivate",
    "notifications",
    "offscreen",
    "passwordsPrivate",
    "printing",
    "processes",
    "proxy",
    "settingsPrivate",
    "system.display",
    "tabs",
    "tts",
    "usersPrivate",
    "power",
    "virtualKeyboard",
    "wallpaper"
  ],
  "automation": {
    "interact": true,
    "desktop": true
  }
}`, key, oauthConfig)

	for _, f := range []struct{ name, data string }{
		{"manifest.json", manifest},
		// Use tast library by default in Test extension. Append any extra JavaScript.
		{"background.js", TastLibraryJS + extraBgJs},
		{"offscreen.html", offscreenHTML},
		{"offscreen.js", offscreenJS},
	} {
		if err = os.WriteFile(filepath.Join(dir, f.name), []byte(f.data), 0644); err != nil {
			return "", err
		}
	}
	id, err = extension.ComputeExtensionID(dir)
	if err != nil {
		return "", err
	}
	return id, nil
}

const (
	// TastLibraryJS defines the utility library for Tast tests in JavaScript.
	// tast.promisify:
	//   it takes Chrome style async API, which satisfies:
	//   - The last param is a completion callback.
	//   - The completion callback may take an argument, which will be
	//     the result value.
	//   - API error is reported via chrome.runtime.lastError.
	//   Returned value is an async function to call the API.
	// tast.bind:
	//   It takes two arguments: an object, and the name of its method,
	//   then returns a closure that is bound to the given object.
	//   Background: Some Chrome APIs are tied to a JavaScript object, but they
	//   may not be bound to the object. Thus, e.g.
	//
	//     tast.promisify(chrome.accessibilityFeatures.spokenFeedback.set)
	//
	//   returns a Promise instance, which do not call the function on the
	//   expected context. tast.bind can help the situation:
	//
	//     tast.promisify(tast.bind(chrome.accessibilityFeatures.spokenFeedback, "set"))
	TastLibraryJS = `
let keepAliveTimerId;
this.oninstall =  (e) => {
  // Activate this worker now.
  this.skipWaiting();

  // Keep the worker alive.
  keepAliveTimerId = setInterval(chrome.runtime.getPlatformInfo, 25 * 1000);
};

tast = {};
tast.promisify = function(f) {
  return (...args) => new Promise((resolve, reject) => {
    f(...args, (val) => {
      if (chrome.runtime.lastError) {
        reject(new Error(chrome.runtime.lastError.message));
        return;
      }
      resolve(val);
    });
  });
};
tast.bind = function(obj, name) {
  return obj[name].bind(obj);
};
tast.poll = async function(
    predicate, intervalMs, timeoutMs = 10000,
    timeoutMsg = 'tast.poll timed out') {
  const startTime = Date.now();
  while (!(await predicate())) {
    if (Date.now() - startTime >= timeoutMs)
      throw new Error(timeoutMsg);
    await new Promise(resolve => setTimeout(resolve, intervalMs));
  }
};
tast.automation = (() => {
  let desktop;
  let timerId;
  let autoRelease = false;

  let gettingDesktop;
  let pendingReleaseDesktop;
  let desktopRefCount = 0;
  let listeners = [];
  let protoHooked = false;

  const origGetDesktop = globalThis.chrome?.automation?.getDesktop ?
      tast.promisify(chrome.automation.getDesktop.bind(chrome.automation)) :
      undefined;

  function hookNodeProto(root) {
    if (protoHooked || !root)
      return;
    let nodeProto = Object.getPrototypeOf(root);
    while (nodeProto && !Object.hasOwn(nodeProto, 'addEventListener'))
      nodeProto = Object.getPrototypeOf(nodeProto);
    if (!nodeProto?.addEventListener || !nodeProto?.removeEventListener)
      return;
    const origAdd = nodeProto.addEventListener;
    const origRemove = nodeProto.removeEventListener;
    nodeProto.addEventListener = function(type, cb, ...args) {
      origAdd.call(this, type, cb, ...args);
      listeners = listeners.filter(
          x => !(x.node === this && x.type === type && x.cb === cb));
      listeners.push({node: this, type, cb});
    };
    nodeProto.removeEventListener = function(type, cb, ...args) {
      listeners = listeners.filter(
          x => !(x.node === this && x.type === type && x.cb === cb));
      origRemove.call(this, type, cb, ...args);
    };
    protoHooked = true;
  }

  function releaseDesktopNow() {
    if (timerId) {
      clearTimeout(timerId);
      timerId = undefined;
    }
    if (!desktop)
      return;

    // Remove all tracked listeners (including the desktop "focus" listener
    // added in getDesktop) so the total listener count across all trees drops
    // to 0 and triggers automation tree teardown.
    const toRemove = listeners;
    listeners = [];
    for (const {node, type, cb} of toRemove) {
      try {
        node.removeEventListener(type, cb);
      } catch {}
    }

    pendingReleaseDesktop = desktop;
    desktop = undefined;
    desktopRefCount = 0;
  }

  function scheduleRelease() {
    if (timerId)
      return;

    timerId = setTimeout(releaseDesktopNow, 10000);
  }

  async function waitPendingRelease() {
    if (pendingReleaseDesktop) {
      try {
        await tast.poll(() => {
          return !pendingReleaseDesktop ||
              pendingReleaseDesktop.role === undefined;
        }, 10, 10000, 'timed out waiting for automation tree release');
      } finally {
        pendingReleaseDesktop = undefined;
      }
    }
  }

  function clearStaleDesktop() {
    if (!desktop || desktop.role !== undefined) {
      return;
    }

    if (timerId) {
      clearTimeout(timerId);
      timerId = undefined;
    }
    const staleDesktop = desktop;
    desktop = undefined;
    desktopRefCount = 0;
    for (const {node, type, cb} of [...listeners]) {
      if (node === staleDesktop || node.role === undefined) {
        try {
          // Hooked removeEventListener also removes from listeners.
          node.removeEventListener(type, cb);
        } catch {}
      }
    }
  }

  let doNothing = () => {};
  let automation = {
    "getDesktop" : async () => {
      if (timerId) {
        clearTimeout(timerId);
        timerId = undefined;
      }

      while (!desktop || desktop.role === undefined) {
        if (!gettingDesktop) {
          gettingDesktop = (async () => {
            try {
              clearStaleDesktop();

              // Wait for previous automation tree to finish tearing down before
              // creating a new one.
              await waitPendingRelease();

              const d = await origGetDesktop();
              // enableDesktop resolves before the initial accessibility event
              // populates AutomationAXTreeWrapper in C++. Wait until the root
              // node is populated so addEventListener registers in C++.
              await tast.poll(
                  () => d.role !== undefined, 10, 10000,
                  'timed out waiting for desktop automation root');
              hookNodeProto(d);

              // Serves as an addRef to keep the automation tree. It is balanced
              // in releaseDesktopNow.
              d.addEventListener("focus", doNothing);
              desktop = d;
            } finally {
              gettingDesktop = undefined;
            }
          })();
        }
        await gettingDesktop;
      }

      if (timerId) {
        clearTimeout(timerId);
        timerId = undefined;
      }
      ++desktopRefCount;
      return desktop;
     },

     "releaseDesktop": (d) => {
       if (d !== undefined && d !== desktop) {
         return;
       }
       if (desktopRefCount <= 0) {
         return;
       }
       --desktopRefCount;
       if (desktopRefCount === 0) {
         if (autoRelease)
           scheduleRelease();
       }
     },

     "reset": async () => {
       while (gettingDesktop) {
         try {
           await gettingDesktop;
         } catch {}
       }
       releaseDesktopNow();
       await waitPendingRelease();
     },

     "setAutoRelease": (newAutoRelease, cancelPending = false) => {
       autoRelease = newAutoRelease;
       if (!autoRelease && cancelPending && timerId) {
         clearTimeout(timerId);
         timerId = undefined;
       }
       if (autoRelease && desktop && desktopRefCount === 0) {
         scheduleRelease();
       }
       // Unless cancelPending is set, leave any pending timerId running so an
       // already-scheduled teardown still completes unless getDesktop() cancels it.
     },
  };

  if (origGetDesktop) {
    chrome.automation.getDesktop = (cb) => {
      if (cb != null && typeof cb !== 'function') {
        throw new TypeError('Callback must be a function');
      }
      // In MV3, chrome.automation.getDesktop returns undefined when passed a
      // callback (reporting errors via chrome.runtime.lastError) and returns a
      // Promise that rejects on error when called without a callback.
      if (typeof cb === 'function') {
        automation.getDesktop().then((d) => {
          try {
            cb(d);
          } finally {
            automation.releaseDesktop(d);
          }
        }, (err) => {
          const hadLastError = Object.hasOwn(chrome.runtime, 'lastError');
          const prevLastError =
              hadLastError ? chrome.runtime.lastError : undefined;
          chrome.runtime.lastError = {
            message: err?.message || String(err),
          };
          try {
            cb();
          } finally {
            if (hadLastError) {
              chrome.runtime.lastError = prevLastError;
            } else {
              delete chrome.runtime.lastError;
            }
          }
        }).catch((err) => {
          setTimeout(() => { throw err; }, 0);
        });
        return undefined;
      }
      return automation.getDesktop().then((d) => {
        automation.releaseDesktop(d);
        return d;
      });
    };
  }

  return automation;
})();
`

	offscreenHTML = `<!DOCTYPE html>
<html>
<head><script src="offscreen.js"></script></head>
<body></body>
</html>
`

	offscreenJS = `(() => {
  let chunks = [];
  let recorder = null;
  let streamPromise = null;
  let videoTrack = null;

  chrome.runtime.onMessage.addListener((msg, sender, sendResponse) => {
    if (!msg || msg.target !== 'offscreen-screen-recorder') {
      return false;
    }
    (async () => {
      try {
        switch (msg.action) {
          case 'request': {
            if (videoTrack) {
              videoTrack.stop();
              videoTrack = null;
            }
            streamPromise = navigator.mediaDevices.getDisplayMedia({
              video: { displaySurface: 'monitor' },
              audio: false,
            });
            sendResponse({ ok: true });
            break;
          }
          case 'start': {
            chunks = [];
            const stream = await streamPromise;
            videoTrack = stream.getVideoTracks()[0];
            recorder = new MediaRecorder(stream, {
              mimeType: 'video/webm;codecs=vp9',
            });
            recorder.ondataavailable = (e) => {
              chunks.push(e.data);
            };
            recorder.start();
            sendResponse({ ok: true });
            break;
          }
          case 'stop': {
            const encodeChunks = () =>
              new Promise((resolve) => {
                const blob = new Blob(chunks, { type: 'video/webm' });
                const reader = new FileReader();
                reader.onload = () => resolve(reader.result);
                reader.readAsDataURL(blob);
              });
            const result = await new Promise((resolve) => {
              if (!recorder || recorder.state === 'inactive') {
                if (videoTrack) {
                  videoTrack.stop();
                  videoTrack = null;
                }
                encodeChunks().then(resolve);
                return;
              }
              recorder.onstop = () => {
                encodeChunks().then(resolve);
              };
              recorder.stop();
              if (videoTrack) {
                videoTrack.stop();
                videoTrack = null;
              }
            });
            sendResponse({ ok: true, result });
            break;
          }
          case 'frameStatus': {
            const status = await new Promise((resolve) => {
              const imageCapture = new ImageCapture(videoTrack);
              imageCapture
                .grabFrame()
                .then((imageBitmap) => {
                  if (imageBitmap.width) {
                    resolve('Success');
                  } else {
                    resolve('Fail');
                  }
                })
                .catch(() => {
                  resolve('Fail');
                });
            });
            sendResponse({ ok: true, result: status });
            break;
          }
          default:
            sendResponse({ ok: false, error: 'Unknown action: ' + msg.action });
        }
      } catch (e) {
        sendResponse({
          ok: false,
          error: e ? (e.stack || e.message || String(e)) : 'Unknown error',
        });
      }
    })();
    return true;
  });
})();
`
)
