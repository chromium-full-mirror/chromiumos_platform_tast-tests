// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package ti50

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"go.chromium.org/tast-tests/cros/common/firmware/serial"
	common "go.chromium.org/tast-tests/cros/common/firmware/ti50"
)

type chunkedFakePort struct {
	chunkSize int
	resp      []byte
	offset    int
	pending   []byte
}

func (p *chunkedFakePort) Read(ctx context.Context, buf []byte) (int, error) {
	if p.offset >= len(p.pending) {
		return 0, context.DeadlineExceeded
	}
	end := p.offset + p.chunkSize
	if end > len(p.pending) {
		end = len(p.pending)
	}
	n := copy(buf, p.pending[p.offset:end])
	p.offset += n
	return n, nil
}

func (p *chunkedFakePort) Write(ctx context.Context, buf []byte) (int, error) {
	// Echo command and stream the prepared response once the command is written.
	p.pending = append(p.pending, p.resp...)
	return len(buf), nil
}

func (p *chunkedFakePort) Flush(ctx context.Context) error {
	p.pending = nil
	p.offset = 0
	return nil
}

func (p *chunkedFakePort) Close(ctx context.Context) error {
	return nil
}

type fakePortOpener struct {
	port serial.Port
}

func (o *fakePortOpener) OpenPort(ctx context.Context) (serial.Port, error) {
	return o.port, nil
}

func buildLargeFlogResponse(entries int) (resp, firstLine, lastLine string) {
	var b strings.Builder
	b.WriteString("flog\r\n")
	for i := 0; i < entries; i++ {
		line := fmt.Sprintf("%010d:ApRoVerification:\r\n|--SystemResetAllowedApp\r\n", i*100)
		if i == 0 {
			firstLine = fmt.Sprintf("%010d:ApRoVerification:", i*100)
		}
		if i == entries-1 {
			lastLine = fmt.Sprintf("%010d:ApRoVerification:", i*100)
		}
		b.WriteString(line)
	}
	b.WriteString("> ")
	return b.String(), firstLine, lastLine
}

func TestConsoleQueueSizeHandlesLargeFlogOutput(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name         string
		entries      int
		initialNoise int
	}{
		{
			// 700 entries (~39 KB) models a worst-case 4-page Ti50 flash event log.
			name:         "clean_buffer",
			entries:      700,
			initialNoise: 0,
		},
		{
			// Fill the buffer nearly to capacity before flog so ReadSerialSubmatch
			// must discard the older half mid-command; a ~28 KB flog (500 entries,
			// nearly 2x the ~15 KB observed in b/599661926) must still fit in the
			// remaining half-buffer window and match.
			name:         "after_prior_console_noise",
			entries:      500,
			initialNoise: consoleQueueSize - 100,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			flogResp, firstLine, lastLine := buildLargeFlogResponse(tc.entries)
			port := &chunkedFakePort{
				chunkSize: consoleDataLen,
				resp:      []byte(flogResp),
			}
			if tc.initialNoise > 0 {
				port.pending = []byte(strings.Repeat("x", tc.initialNoise))
			}

			console := common.NewBufferedConsole(consoleQueueSize, &fakePortOpener{port: port})
			img, err := common.OpenCrOSImage(ctx, console, common.GscNTShieldV2)
			if err != nil {
				t.Fatalf("OpenCrOSImage failed: %v", err)
			}
			defer img.Close(ctx)

			out, err := img.Command(ctx, "flog")
			if err != nil {
				t.Fatalf("Command(flog) failed for %d-byte response (consoleQueueSize=%d): %v", len(flogResp), consoleQueueSize, err)
			}
			if !strings.Contains(out, firstLine) {
				t.Errorf("Command(flog) output missing first entry %q", firstLine)
			}
			if !strings.Contains(out, lastLine) {
				t.Errorf("Command(flog) output missing last entry %q", lastLine)
			}
		})
	}
}
