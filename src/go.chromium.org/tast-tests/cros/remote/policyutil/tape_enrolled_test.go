// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package policyutil

import (
	"context"
	"testing"

	"go.chromium.org/tast-tests/cros/common/fixture"
	"go.chromium.org/tast-tests/cros/common/tape"
	"go.chromium.org/tast/core/errors"
	"go.chromium.org/tast/core/rpc"
)

type fakeTapeDeprovisioner struct {
	verifyErr      error
	helperErr      error
	verifyCalls    int
	helperCalls    int
	lastOrgUnit    string
	lastRPCClient  *rpc.Client
	verifyCalledOk bool
}

func (f *fakeTapeDeprovisioner) DeprovisionAndVerify(ctx context.Context, opt tape.DeprovisionOption) error {
	f.verifyCalls++
	f.verifyCalledOk = opt != nil
	return f.verifyErr
}

func (f *fakeTapeDeprovisioner) DeprovisionHelper(ctx context.Context, rpcClient *rpc.Client, orgUnitPath string) error {
	f.helperCalls++
	f.lastRPCClient = rpcClient
	f.lastOrgUnit = orgUnitPath
	return f.helperErr
}

func TestDeprovisionUsesCachedIDsWithoutDUT(t *testing.T) {
	fake := &fakeTapeDeprovisioner{}
	fixt := &tapeEnrolledFixt{
		account:    &fixture.TAPEAccountData{OrgUnitPath: "/test-ou"},
		deviceID:   "dev-123",
		customerID: "C0test",
	}

	if err := fixt.deprovision(context.Background(), nil, nil, fake, nil); err != nil {
		t.Fatalf("deprovision() returned unexpected error: %v", err)
	}
	if fake.verifyCalls != 1 || !fake.verifyCalledOk {
		t.Errorf("DeprovisionAndVerify calls = %d (opt non-nil: %v); want 1 (true)", fake.verifyCalls, fake.verifyCalledOk)
	}
	if fake.helperCalls != 0 {
		t.Errorf("DeprovisionHelper calls = %d; want 0", fake.helperCalls)
	}
	if fixt.deviceID != "" || fixt.customerID != "" {
		t.Errorf("cached IDs not cleared: deviceID=%q customerID=%q", fixt.deviceID, fixt.customerID)
	}
}

func TestDeprovisionDoesNotFallbackWhenCachedIDFails(t *testing.T) {
	wantErr := errors.New("TAPE 500 error")
	fake := &fakeTapeDeprovisioner{verifyErr: wantErr}
	fixt := &tapeEnrolledFixt{
		account:    &fixture.TAPEAccountData{OrgUnitPath: "/test-ou"},
		deviceID:   "dev-123",
		customerID: "C0test",
	}

	// Pass a canceled context as well to verify we still report the TAPE error
	// directly and never attempt DUT RPC fallback.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := fixt.deprovision(ctx, nil, nil, fake, &rpc.Client{})
	if !errors.Is(err, wantErr) {
		t.Fatalf("deprovision() error = %v; want %v", err, wantErr)
	}
	if fake.verifyCalls != 1 {
		t.Errorf("DeprovisionAndVerify calls = %d; want 1", fake.verifyCalls)
	}
	if fake.helperCalls != 0 {
		t.Errorf("DeprovisionHelper calls = %d; want 0 (must not fall back when cached IDs exist)", fake.helperCalls)
	}
}

func TestDeprovisionFallsBackToExistingRPCWhenUncached(t *testing.T) {
	fake := &fakeTapeDeprovisioner{}
	fixt := &tapeEnrolledFixt{
		account: &fixture.TAPEAccountData{OrgUnitPath: "/test-ou"},
	}
	cl := &rpc.Client{}

	if err := fixt.deprovision(context.Background(), nil, nil, fake, cl); err != nil {
		t.Fatalf("deprovision() returned unexpected error: %v", err)
	}
	if fake.verifyCalls != 0 {
		t.Errorf("DeprovisionAndVerify calls = %d; want 0", fake.verifyCalls)
	}
	if fake.helperCalls != 1 || fake.lastRPCClient != cl || fake.lastOrgUnit != "/test-ou" {
		t.Errorf("DeprovisionHelper called %d times (client=%p, ou=%q); want 1 (%p, %q)",
			fake.helperCalls, fake.lastRPCClient, fake.lastOrgUnit, cl, "/test-ou")
	}
}

func TestDeprovisionSkipsDUTDialOnExpiredContext(t *testing.T) {
	fake := &fakeTapeDeprovisioner{}
	fixt := &tapeEnrolledFixt{
		account: &fixture.TAPEAccountData{OrgUnitPath: "/test-ou"},
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := fixt.deprovision(ctx, nil, nil, fake, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("deprovision() error = %v; want wrapped context.Canceled", err)
	}
	if fake.verifyCalls != 0 || fake.helperCalls != 0 {
		t.Errorf("unexpected TAPE calls on expired ctx: verify=%d helper=%d", fake.verifyCalls, fake.helperCalls)
	}
}
