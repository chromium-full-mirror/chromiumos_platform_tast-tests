// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package nearbyshare

import (
	"context"
	"fmt"
	gotesting "testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"go.chromium.org/tast/core/errors"
	"go.chromium.org/tast/core/testing"
)

type tcpipResult struct {
	stderr string
	err    error
}

type propResult struct {
	val string
	err error
}

type fakeADBTCPClient struct {
	calls         []string
	tcpipQueue    []tcpipResult
	waitQueue     []error
	propQueue     []propResult
	cancelOnTCPIP context.CancelFunc
	cancelOnWait  context.CancelFunc
}

func (f *fakeADBTCPClient) tcpip(ctx context.Context, port int) (string, error) {
	f.calls = append(f.calls, fmt.Sprintf("tcpip:%d", port))
	if f.cancelOnTCPIP != nil {
		f.cancelOnTCPIP()
	}
	if len(f.tcpipQueue) > 0 {
		res := f.tcpipQueue[0]
		f.tcpipQueue = f.tcpipQueue[1:]
		return res.stderr, res.err
	}
	return "", errors.Errorf("unexpected tcpip(%d) call", port)
}

func (f *fakeADBTCPClient) waitForDevice(ctx context.Context) error {
	f.calls = append(f.calls, "wait-for-device")
	if f.cancelOnWait != nil {
		f.cancelOnWait()
	}
	if len(f.waitQueue) > 0 {
		err := f.waitQueue[0]
		f.waitQueue = f.waitQueue[1:]
		return err
	}
	return errors.New("unexpected waitForDevice call")
}

func (f *fakeADBTCPClient) prop(ctx context.Context, name string) (string, error) {
	f.calls = append(f.calls, fmt.Sprintf("prop:%s", name))
	if len(f.propQueue) > 0 {
		res := f.propQueue[0]
		f.propQueue = f.propQueue[1:]
		return res.val, res.err
	}
	return "", errors.Errorf("unexpected prop(%q) call", name)
}

func TestEnableADBOverTCP(t *gotesting.T) {
	const port = 5555
	pollOpts := &testing.PollOptions{
		Timeout:  5 * time.Second,
		Interval: time.Millisecond,
	}

	tests := []struct {
		name       string
		tcpipQueue []tcpipResult
		waitQueue  []error
		propQueue  []propResult
		wantCalls  []string
	}{
		{
			name:       "immediate_success",
			tcpipQueue: []tcpipResult{{}},
			wantCalls:  []string{"tcpip:5555"},
		},
		{
			name:       "error_closed_verified_port",
			tcpipQueue: []tcpipResult{{stderr: "error: closed", err: errors.New("exit status 1")}},
			waitQueue:  []error{nil},
			propQueue:  []propResult{{val: "5555"}},
			wantCalls:  []string{"tcpip:5555", "wait-for-device", "prop:service.adb.tcp.port"},
		},
		{
			name: "error_closed_port_empty_retries",
			tcpipQueue: []tcpipResult{
				{stderr: "error: closed", err: errors.New("exit status 1")},
				{},
			},
			waitQueue: []error{nil},
			propQueue: []propResult{{}},
			wantCalls: []string{"tcpip:5555", "wait-for-device", "prop:service.adb.tcp.port", "tcpip:5555"},
		},
		{
			name: "error_closed_different_port_retries",
			tcpipQueue: []tcpipResult{
				{stderr: "error: closed", err: errors.New("exit status 1")},
				{},
			},
			waitQueue: []error{nil},
			propQueue: []propResult{{val: "5556"}},
			wantCalls: []string{"tcpip:5555", "wait-for-device", "prop:service.adb.tcp.port", "tcpip:5555"},
		},
		{
			name: "error_closed_prop_error_retries",
			tcpipQueue: []tcpipResult{
				{stderr: "error: closed", err: errors.New("exit status 1")},
				{},
			},
			waitQueue: []error{nil},
			propQueue: []propResult{{err: errors.New("device offline")}},
			wantCalls: []string{"tcpip:5555", "wait-for-device", "prop:service.adb.tcp.port", "tcpip:5555"},
		},
		{
			name: "non_closed_error_retries_without_prop_check",
			tcpipQueue: []tcpipResult{
				{stderr: "error: device offline", err: errors.New("exit status 1")},
				{},
			},
			waitQueue: []error{nil},
			wantCalls: []string{"tcpip:5555", "wait-for-device", "tcpip:5555"},
		},
		{
			name: "wait_for_device_transient_error_then_succeeds",
			tcpipQueue: []tcpipResult{
				{stderr: "error: closed", err: errors.New("exit status 1")},
				{},
			},
			waitQueue: []error{errors.New("usb timeout")},
			wantCalls: []string{"tcpip:5555", "wait-for-device", "tcpip:5555"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *gotesting.T) {
			client := &fakeADBTCPClient{
				tcpipQueue: tc.tcpipQueue,
				waitQueue:  tc.waitQueue,
				propQueue:  tc.propQueue,
			}
			if err := enableADBOverTCP(t.Context(), port, client, pollOpts); err != nil {
				t.Fatalf("enableADBOverTCP(%d) = %v, want nil", port, err)
			}
			if diff := cmp.Diff(tc.wantCalls, client.calls); diff != "" {
				t.Errorf("enableADBOverTCP(%d) adb calls diff (-want +got):\n%s", port, diff)
			}
		})
	}
}

func TestEnableADBOverTCPWaitForDeviceTimeout(t *gotesting.T) {
	const port = 5555
	wantErr := errors.New("usb timeout")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	client := &fakeADBTCPClient{
		tcpipQueue:   []tcpipResult{{stderr: "error: closed", err: errors.New("exit status 1")}},
		waitQueue:    []error{wantErr},
		cancelOnWait: cancel,
	}
	pollOpts := &testing.PollOptions{
		Timeout:  5 * time.Second,
		Interval: 100 * time.Millisecond,
	}

	err := enableADBOverTCP(ctx, port, client, pollOpts)
	if !errors.Is(err, wantErr) {
		t.Fatalf("enableADBOverTCP(%d) error = %v, want error wrapping %v", port, err, wantErr)
	}
	wantCalls := []string{"tcpip:5555", "wait-for-device"}
	if diff := cmp.Diff(wantCalls, client.calls); diff != "" {
		t.Errorf("enableADBOverTCP(%d) adb calls diff (-want +got):\n%s", port, diff)
	}
}

func TestEnableADBOverTCPTCPIPTimeout(t *gotesting.T) {
	const port = 5555
	wantErr := errors.New("exit status 1")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	client := &fakeADBTCPClient{
		tcpipQueue:   []tcpipResult{{stderr: "error: device offline", err: wantErr}},
		waitQueue:    []error{nil},
		cancelOnWait: cancel,
	}
	pollOpts := &testing.PollOptions{
		Timeout:  5 * time.Second,
		Interval: 100 * time.Millisecond,
	}

	err := enableADBOverTCP(ctx, port, client, pollOpts)
	if !errors.Is(err, wantErr) {
		t.Fatalf("enableADBOverTCP(%d) error = %v, want error wrapping %v", port, err, wantErr)
	}
	wantCalls := []string{"tcpip:5555", "wait-for-device"}
	if diff := cmp.Diff(wantCalls, client.calls); diff != "" {
		t.Errorf("enableADBOverTCP(%d) adb calls diff (-want +got):\n%s", port, diff)
	}
}

func TestEnableADBOverTCPCanceledContextSkipsWait(t *gotesting.T) {
	const port = 5555
	wantErr := errors.New("exit status 1")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	client := &fakeADBTCPClient{
		tcpipQueue:    []tcpipResult{{stderr: "error: closed", err: wantErr}},
		cancelOnTCPIP: cancel,
	}
	pollOpts := &testing.PollOptions{
		Timeout:  5 * time.Second,
		Interval: 100 * time.Millisecond,
	}

	err := enableADBOverTCP(ctx, port, client, pollOpts)
	if !errors.Is(err, wantErr) {
		t.Fatalf("enableADBOverTCP(%d) error = %v, want error wrapping %v", port, err, wantErr)
	}
	wantCalls := []string{"tcpip:5555"}
	if diff := cmp.Diff(wantCalls, client.calls); diff != "" {
		t.Errorf("enableADBOverTCP(%d) adb calls diff (-want +got):\n%s", port, diff)
	}
}
