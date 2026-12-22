// Copyright 2018 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package input

import (
	"context"
	"fmt"
	"math/big"
	"os"
	"path"
	"strings"
	"time"

	"go.chromium.org/tast-tests/cros/common/action"
	"go.chromium.org/tast-tests/cros/local/actionlogger"
	"go.chromium.org/tast/core/errors"
	"go.chromium.org/tast/core/testing"
)

const defaultDelay = 50 * time.Millisecond

const (
	// Vendor ID / Product ID that is unlikely to match the internal keyboard.
	vendorID  = 0x1234
	productID = 0x5678
	versionID = 0x1

	// virtKbdNamePrefix is the device name prefix assigned by virtualKeyboard.
	virtKbdNamePrefix = "Tast virtual keyboard "
)

// KeyboardEventWriter supports injecting events into a keyboard device.
type KeyboardEventWriter struct {
	rw                *RawEventWriter
	virt              *os.File            // if non-nil, used to hold a virtual device open
	Delay             time.Duration       // duration to sleep after key-typing action
	dev               string              // path to underlying device in /dev/input
	topRowLayoutType  TopRowLayoutType    // layout type of the top row of the keyboard
	topRowScanCodeMap map[EventCode]int32 // map to map between EventCodes and the scan code for top row keys. only initializd when topRowLayoutType is LayoutCustom.
	// AdditionDelay10msIncrementCounter is global such that test can directly access this variable to add delay after type.
	AdditionDelay10msIncrementCounter int // addition delay after type in the 10ms increment.
}

var nextVirtKbdNum = 1 // appended to virtual keyboard device name

// Keyboard returns an EventWriter to inject events into an arbitrary keyboard device.
//
// This is the normal use case for KeyboardImpl that skips looking for existing physical
// keyboard in tablet mode.
func Keyboard(ctx context.Context) (*KeyboardEventWriter, error) {
	return KeyboardImpl(ctx, false, defaultDelay)
}

// KeyboardWithCustomDelay is similar to Keyboard, but with custom duration for
// delay after key-typing action.
func KeyboardWithCustomDelay(ctx context.Context, customDelay time.Duration) (*KeyboardEventWriter, error) {
	return KeyboardImpl(ctx, false, customDelay)
}

// KeyboardTabletModeForceDisabled returns an EventWriter as the KeyboardImpl does but
// manually use the physical keyboard even if querySwitch value matches SW_TABLET_MODE.
func KeyboardTabletModeForceDisabled(ctx context.Context) (*KeyboardEventWriter, error) {
	return KeyboardImpl(ctx, true, defaultDelay)
}

// KeyboardImpl returns an EventWriter to inject events into an arbitrary keyboard device.
//
// If a physical keyboard is present, it is used.
// Otherwise, a one-off virtual device is created.
func KeyboardImpl(ctx context.Context, tabletModeForceDisabled bool, delay time.Duration) (*KeyboardEventWriter, error) {
	// Look for an existing physical keyboard first, but only if we're not in tablet mode,
	// as the EC may mask keyboard events in that case: https://crbug.com/930568
	if sw, err := querySwitch(ctx, SW_TABLET_MODE); err != nil {
		return nil, errors.Wrap(err, "failed to get tablet mode state")
	} else if !tabletModeForceDisabled && sw == switchOn {
		testing.ContextLog(ctx, "In tablet mode, so not looking for physical keyboard")
	} else {
		foundKB, infoPath, err := FindPhysicalKeyboard(ctx)
		if err != nil {
			return nil, err
		}
		if foundKB {
			rw, err := Device(ctx, infoPath)
			if err != nil {
				return nil, err
			}
			return &KeyboardEventWriter{rw: rw, Delay: delay, dev: infoPath}, nil
		}
	}

	// If we didn't find a real keyboard, create a virtual one.
	kw, err := VirtualKeyboard(ctx)
	if err != nil {
		return nil, err
	}
	kw.Delay = delay
	return kw, nil
}

// findPhysicalKeyboardDevInfo iterates over devices and returns devinfo for
// physical keyboard otherwise returns boolean stating a physical keyboard was
// not found.
func findPhysicalKeyboardDevInfo(ctx context.Context) (bool, *devInfo, error) {
	return findPhysicalKeyboardDevInfoFromRoot(ctx, "")
}

// findPhysicalKeyboardDevInfosFromRoot reads input devices under root (or "/" when
// root is empty) and returns all non-virtual physical keyboard devices.
func findPhysicalKeyboardDevInfosFromRoot(root string) ([]*devInfo, error) {
	infos, err := readDevices(root)
	if err != nil {
		return nil, errors.Wrap(err, "failed to read devices")
	}
	var res []*devInfo
	for _, info := range infos {
		// Virtual keyboards created by createVirtual set phys equal to their device
		// name ("Tast virtual keyboard ..."), so exclude them when searching for a
		// physical keyboard lest a caller open an ephemeral uinput device node
		// without owning its backing /dev/uinput descriptor.
		if info.isKeyboard() && info.phys != "" && !strings.HasPrefix(info.name, virtKbdNamePrefix) {
			res = append(res, info)
		}
	}
	return res, nil
}

// findPhysicalKeyboardDevInfoFromRoot reads input devices under root (or "/" when
// root is empty) and returns the first non-virtual physical keyboard device.
func findPhysicalKeyboardDevInfoFromRoot(ctx context.Context, root string) (bool, *devInfo, error) {
	infos, err := findPhysicalKeyboardDevInfosFromRoot(root)
	if err != nil {
		return false, nil, err
	}
	if len(infos) == 0 {
		return false, nil, nil
	}
	testing.ContextLogf(ctx, "Using existing keyboard device %+v", infos[0])
	return true, infos[0], nil
}

// FindPhysicalKeyboard returns the path for the physical keyboard device's /dev/event entry, if present.
func FindPhysicalKeyboard(ctx context.Context) (bool, string, error) {
	success, info, err := findPhysicalKeyboardDevInfo(ctx)

	if info == nil {
		return success, "", err
	}
	return success, info.path, err
}

// FindPhysicalKeyboardName returns the name for the physical keyboard device, if present.
func FindPhysicalKeyboardName(ctx context.Context) (bool, string, error) {
	success, info, err := findPhysicalKeyboardDevInfo(ctx)

	if info == nil {
		return success, "", err
	}
	return success, info.name, err
}

// FindPhysicalKeyboardSysPath returns the full /sys/devices path for the physical keyboard device, if present.
func FindPhysicalKeyboardSysPath(ctx context.Context) (bool, string, error) {
	success, info, err := findPhysicalKeyboardDevInfo(ctx)
	if err != nil {
		return false, "", err
	}

	if info == nil {
		return success, "", nil
	}

	return success, path.Join(sysfsDir, info.sysfs), nil
}

// FindPhysicalKeyboardSysPaths returns the full /sys/devices paths for all physical keyboard devices.
func FindPhysicalKeyboardSysPaths(ctx context.Context) ([]string, error) {
	infos, err := findPhysicalKeyboardDevInfosFromRoot("")
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(infos))
	for _, info := range infos {
		testing.ContextLogf(ctx, "Found physical keyboard device %+v", info)
		paths = append(paths, path.Join(sysfsDir, info.sysfs))
	}
	return paths, nil
}

// FindPowerKeyDevice returns the path to the power key device if the device
// with name cros_ec_buttons, Power Button or gpio-keys is found and it appears
// to be a power key, otherwise returns the regular physical keyboard.
func FindPowerKeyDevice(ctx context.Context) (bool, string, error) {
	infos, err := readDevices("")
	if err != nil {
		return false, "", errors.Wrap(err, "failed to read devices")
	}
	for _, info := range infos {
		if (strings.Contains(info.name, "cros_ec_buttons") ||
			strings.Contains(info.name, "Power Button") ||
			strings.Contains(info.name, "gpio-keys")) && info.isPowerKey() {
			testing.ContextLogf(ctx, "Using %s device %+v", info.name, info)
			return true, info.path, nil
		}
	}
	return FindPhysicalKeyboard(ctx)
}

// virtualKeyboard creates a virtual keyboard device and returns an EventWriter that injects events into it.
func virtualKeyboard(ctx context.Context, deviceID devID) (*KeyboardEventWriter, error) {
	kw := &KeyboardEventWriter{Delay: defaultDelay}

	// Include our PID in the device name to be extra careful in case an old bundle process hasn't exited.
	name := fmt.Sprintf("%s%d.%d", virtKbdNamePrefix, os.Getpid(), nextVirtKbdNum)
	nextVirtKbdNum++
	testing.ContextLogf(ctx, "Creating virtual keyboard device %q", name)

	// These values are copied from the "AT Translated Set 2 keyboard" device on an amd64-generic VM.
	var err error
	if kw.dev, kw.virt, err = createVirtual(name, deviceID, 0, 0x120013,
		map[EventType]*big.Int{
			EV_KEY: makeBigInt([]uint64{0x402000000, 0x3803078f800d001, 0xfeffffdfffefffff, 0xfffffffffffffffe}),
			EV_MSC: big.NewInt(1 << MSC_SCAN),
			EV_LED: big.NewInt(1<<LED_NUML | 1<<LED_CAPSL | 1<<LED_SCROLLL),
		}, nil); err != nil {
		return nil, err
	}

	// GoBigSleepLint: Sleep briefly to give Chrome and other processes time to see the new device.
	// This delay is probably unnecessary if the device is created before calling chrome.New,
	// but that's not guaranteed to happen.
	// TODO(crbug.com/1015264): Remove the hard-coded sleep.
	if err := testing.Sleep(ctx, 5*time.Second); err != nil {
		return nil, err
	}

	testing.ContextLog(ctx, "Using virtual keyboard device ", kw.dev)

	if kw.rw, err = Device(ctx, kw.dev); err != nil {
		kw.Close(ctx)
		return nil, err
	}

	return kw, nil
}

// VirtualKeyboard creates a virtual keyboard device and returns an EventWriter that injects events into it.
func VirtualKeyboard(ctx context.Context) (*KeyboardEventWriter, error) {
	// Hardcode as BUS_USB (0x3), as BUS_I8042 (0x11) doesn't work on some hardware.
	// See https://crrev.com/c/1407138 for more discussion.
	return virtualKeyboard(ctx, devID{0x3, vendorID, productID, versionID}) // BUS_USB = 0x3 as an usb keyboard from input.h
}

// VirtualKeyboardWithBusType creates a virtual keyboard device with specific bus type and returns an EventWriter that injects events into it.
func VirtualKeyboardWithBusType(ctx context.Context, busType uint16) (*KeyboardEventWriter, error) {
	return virtualKeyboard(ctx, devID{busType, vendorID, productID, versionID})
}

// Close closes the keyboard device.
func (kw *KeyboardEventWriter) Close(ctx context.Context) error {
	var firstErr error
	if kw.rw != nil {
		if firstErr = kw.rw.Close(); firstErr != nil {
			testing.ContextLog(ctx, "Failed to close raw event writer while closing the keyboard event writer: ", firstErr)
		}
	}
	if kw.virt != nil {
		if err := kw.virt.Close(); err != nil {
			testing.ContextLog(ctx, "Failed to close virtual file while closing the keyboard event writer: ", err)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

// Device returns the path of the underlying device, e.g. "/dev/input/event3".
// This can be useful if the keyboard also needs to be monitored by another process, e.g. evtest.
func (kw *KeyboardEventWriter) Device() string { return kw.dev }

// sendKey writes a EV_KEY event containing the specified code and value, followed by a EV_SYN event.
// If kw represents a keyboard with a custom top row, we will also send a EV_MSC
// event mapped from topRowScanCodeMap.
//
// If firstErr points at a non-nil error, no events are written.
// If an error is encountered, it is saved to the address pointed to by firstErr.
func (kw *KeyboardEventWriter) sendKey(ec EventCode, val int32, firstErr *error) {
	if *firstErr == nil {
		// If top row is a custom layout, EV_MSC event must also be written for system keys
		// (eg. Brightness) to be processed correctly.
		if kw.topRowLayoutType == LayoutCustom {
			// Find correct scan code based on the event code
			sc, prs := kw.topRowScanCodeMap[ec]
			if prs {
				*firstErr = kw.rw.Event(EV_MSC, MSC_SCAN, sc)
			}
		}
	}
	if *firstErr == nil {
		*firstErr = kw.rw.Event(EV_KEY, ec, val)
	}
	if *firstErr == nil {
		*firstErr = kw.rw.Sync()
	}
}

// Type injects key events suitable for generating the string s.
// Only characters that can be typed using a QWERTY keyboard are supported,
// and the current keyboard layout must be QWERTY. The left Shift key is automatically
// pressed and released for uppercase letters or other characters that can be typed
// using Shift.
func (kw *KeyboardEventWriter) Type(ctx context.Context, s string) error {
	actionlogger.RecordKeyboardAction(ctx, nil, actionlogger.TextEntry, s)
	// Look up runes first so we can report an error before we start injecting events.
	type key struct {
		code    EventCode
		shifted bool
	}
	var keys []key
	for i, r := range []rune(s) {
		if code, ok := runeKeyCodes[r]; ok {
			keys = append(keys, key{code, false})
		} else if code, ok := shiftedRuneKeyCodes[r]; ok {
			keys = append(keys, key{code, true})
		} else {
			return errors.Errorf("unsupported rune %v at position %d", r, i)
		}
	}

	firstErr := ctx.Err()

	shifted := false
	for i, k := range keys {
		if k.shifted && !shifted {
			kw.sendKey(KEY_LEFTSHIFT, 1, &firstErr)
			shifted = true
			kw.sleepAfterType(ctx, &firstErr)
		}

		kw.sendKey(k.code, 1, &firstErr)
		kw.sleepAfterType(ctx, &firstErr)
		kw.sendKey(k.code, 0, &firstErr)

		if shifted && (i+1 == len(keys) || !keys[i+1].shifted) {
			kw.sleepAfterType(ctx, &firstErr)
			kw.sendKey(KEY_LEFTSHIFT, 0, &firstErr)
			shifted = false
		}

		kw.sleepAfterType(ctx, &firstErr)

		if kw.AdditionDelay10msIncrementCounter != 0 {
			delay := time.Duration(10 * kw.AdditionDelay10msIncrementCounter)
			// GoBigSleepLint: For low end devices, more delay may be need to avoid
			// overlapping of character.
			if err := testing.Sleep(ctx, delay*time.Millisecond); err != nil {
				return errors.Wrapf(err, "failed to sleep for %v", delay*time.Millisecond)
			}
		}
	}

	return firstErr
}

type keyboardEventType uint8

const (
	keyPress keyboardEventType = 1 << iota
	keyRelease
)

func (kw *KeyboardEventWriter) accel(ctx context.Context, s string, eventType keyboardEventType) error {
	keys, err := parseAccel(s)
	if err != nil {
		return errors.Wrapf(err, "failed to parse %q", s)
	}
	if len(keys) == 0 {
		return errors.Errorf("no keys found in %q", s)
	}

	// Press the keys in forward order and then release them in reverse order.
	firstErr := ctx.Err()
	if eventType&keyPress != 0 {
		for i := 0; i < len(keys); i++ {
			kw.sendKey(keys[i], 1, &firstErr)
			kw.sleepAfterType(ctx, &firstErr)
		}
	}
	if eventType&keyRelease != 0 {
		for i := len(keys) - 1; i >= 0; i-- {
			kw.sendKey(keys[i], 0, &firstErr)
			kw.sleepAfterType(ctx, &firstErr)
		}
	}
	return firstErr
}

// Accel injects a sequence of key events simulating the accelerator (a.k.a. hotkey) described by s being typed.
// Accelerators are described as a sequence of '+'-separated, case-insensitive key characters or names.
// In addition to non-whitespace characters that are present on a QWERTY keyboard, the following key names may be used:
//
//	Modifiers:     "Ctrl", "Alt", "Search", "Shift"
//	Whitespace:    "Enter", "Space", "Tab", "Backspace"
//	Function keys: "F1", "F2", ..., "F12"
//
// "Shift" must be included for keys that are typed using Shift; for example, use "Ctrl+Shift+/" rather than "Ctrl+?".
func (kw *KeyboardEventWriter) Accel(ctx context.Context, s string) error {
	actionlogger.RecordKeyboardAction(ctx, nil, actionlogger.KeyAccel, s)
	return kw.accel(ctx, s, keyPress|keyRelease)
}

// AccelPress injects a sequence of key events simulating pressing the accelerator (a.k.a. hotkey) described by s.
func (kw *KeyboardEventWriter) AccelPress(ctx context.Context, s string) error {
	actionlogger.RecordKeyboardAction(ctx, nil, actionlogger.KeyPress, s)
	return kw.accel(ctx, s, keyPress)
}

// AccelRelease injects a sequence of key events simulating release the accelerator (a.k.a. hotkey) described by s.
func (kw *KeyboardEventWriter) AccelRelease(ctx context.Context, s string) error {
	actionlogger.RecordKeyboardAction(ctx, nil, actionlogger.KeyRelease, s)
	return kw.accel(ctx, s, keyRelease)
}

// sleepAfterType sleeps for short time. It is supposed to be called after key strokes.
// Without sleeping between keystrokes, the omnibox seems to produce scrambled text.
// Presumably there's a bug in Chrome's input stack or the omnibox code.
func (kw *KeyboardEventWriter) sleepAfterType(ctx context.Context, firstErr *error) {
	if kw.Delay <= 0 {
		return
	}
	if *firstErr != nil {
		return
	}

	// GoBigSleepLint: Sleeps to simulate key strokes by a keyboard.
	if err := testing.Sleep(ctx, kw.Delay); err != nil {
		*firstErr = errors.Wrap(err, "timeout while typing")
	}
}

// TypeKey injects a pair of a keypress event and a keyrelease keyevent.
// It can be used to inject non-character key events.
func (kw *KeyboardEventWriter) TypeKey(ctx context.Context, ec EventCode) error {
	actionlogger.RecordKeyboardAction(ctx, nil, actionlogger.KeyCodeType, EventName(ec))
	firstErr := ctx.Err()
	kw.sendKey(ec, 1, &firstErr)
	kw.sleepAfterType(ctx, &firstErr)
	kw.sendKey(ec, 0, &firstErr)
	kw.sleepAfterType(ctx, &firstErr)
	return firstErr
}

// TypeSequence injects key events suitable given a string slice seq, where seq
// is a combination of rune keys and accelerators.
// For each string s, it uses Type() to inject a key event if the len(s) = 1,
// and uses Accel() to inject a key event if the len(s) > 1.
// E.g., when calling TypeSequence({"S","e","q","space"}), it calls
// Type("S"), Type("e"), Type("q") and Accel("space") respectively.
func (kw *KeyboardEventWriter) TypeSequence(ctx context.Context, seq []string) error {
	for _, s := range seq {
		switch len(s) {
		case 0:
			return errors.New("no key event for empty string")
		case 1:
			if err := kw.Type(ctx, s); err != nil {
				return errors.Errorf("failed to type %q", s)
			}
		default:
			if err := kw.Accel(ctx, s); err != nil {
				return errors.Errorf("failed to type %q", s)
			}
		}
	}
	return nil
}

// Below are the action versions of keyboard methods.
// They enable easy chaining of typing with the ui library.

// TypeAction returns a function that types the specified string.
func (kw *KeyboardEventWriter) TypeAction(s string) action.Action {
	return func(ctx context.Context) error {
		return kw.Type(ctx, s)
	}
}

// TypeKeyAction returns a function that types the specified key.
func (kw *KeyboardEventWriter) TypeKeyAction(ec EventCode) action.Action {
	return func(ctx context.Context) error {
		return kw.TypeKey(ctx, ec)
	}
}

// AccelAction returns a function injects a sequence of key events simulating the accelerator (a.k.a. hotkey) described by s being typed.
func (kw *KeyboardEventWriter) AccelAction(s string) action.Action {
	return func(ctx context.Context) error {
		return kw.Accel(ctx, s)
	}
}

// AccelPressAction returns a function injects a sequence of key events simulating pressing the accelerator (a.k.a. hotkey) described by s.
func (kw *KeyboardEventWriter) AccelPressAction(s string) action.Action {
	return func(ctx context.Context) error {
		return kw.AccelPress(ctx, s)
	}
}

// AccelReleaseAction returns a function injects a sequence of key events simulating release the accelerator (a.k.a. hotkey) described by s.
func (kw *KeyboardEventWriter) AccelReleaseAction(s string) action.Action {
	return func(ctx context.Context) error {
		return kw.AccelRelease(ctx, s)
	}
}

// TypeSequenceAction returns an action wrapper for TypeSequence().
func (kw *KeyboardEventWriter) TypeSequenceAction(seq []string) action.Action {
	return func(ctx context.Context) error {
		return kw.TypeSequence(ctx, seq)
	}
}
