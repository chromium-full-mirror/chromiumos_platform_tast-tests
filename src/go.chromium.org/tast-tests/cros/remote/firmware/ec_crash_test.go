// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package firmware

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type recordingErrorHandler struct {
	testName string
	outDir   string
	errors   []string
	fatals   []string
}

func (r *recordingErrorHandler) Error(args ...any) { r.errors = append(r.errors, fmt.Sprint(args...)) }
func (r *recordingErrorHandler) Fatal(args ...any) { r.fatals = append(r.fatals, fmt.Sprint(args...)) }
func (r *recordingErrorHandler) TestName() string  { return r.testName }
func (r *recordingErrorHandler) OutDir() string    { return r.outDir }

func TestNewHelperNilDUT(t *testing.T) {
	h := NewHelper(nil, nil, "cfg.json", "servo:9999", "dut-host", "", "", "")
	if h == nil {
		t.Fatal("NewHelper(nil, ...) = nil, want non-nil *Helper")
	}
	if h.DUT != nil {
		t.Errorf("NewHelper(nil, ...).DUT = %v, want nil", h.DUT)
	}
	if h.Reporter != nil {
		t.Errorf("NewHelper(nil, ...).Reporter = %v, want nil", h.Reporter)
	}
	if h.keyFile != "" || h.keyDir != "" {
		t.Errorf("NewHelper(nil, ...) keys = (%q, %q), want (\"\", \"\")", h.keyFile, h.keyDir)
	}
}

func TestSaveECCrashReturnsOnMkdirFailureWithNonAbortingHandler(t *testing.T) {
	blockingFile := filepath.Join(t.TempDir(), "not_a_directory")
	if err := os.WriteFile(blockingFile, []byte("x"), 0644); err != nil {
		t.Fatalf("os.WriteFile(%q) failed: %v", blockingFile, err)
	}

	h := NewHelper(nil, nil, "", "", "", "", "", "")
	handler := &recordingErrorHandler{
		testName: "example.NonFirmwareTest",
		outDir:   blockingFile,
	}

	h.SaveECCrash(
		t.Context(),
		"embedded_controller.1234",
		[]string{"/var/spool/crash/embedded_controller.1234.eccrash"},
		handler,
	)

	if len(handler.fatals) != 1 {
		t.Fatalf("SaveECCrash(%q) fatals = %d (%v), want 1", blockingFile, len(handler.fatals), handler.fatals)
	}
	if !strings.Contains(handler.fatals[0], "failed to create dir to save crash logs") {
		t.Errorf("SaveECCrash(%q) fatal = %q, want substring %q", blockingFile, handler.fatals[0], "failed to create dir to save crash logs")
	}
	if len(handler.errors) != 0 {
		t.Errorf("SaveECCrash(%q) errors = %v, want empty after Fatal", blockingFile, handler.errors)
	}
}
