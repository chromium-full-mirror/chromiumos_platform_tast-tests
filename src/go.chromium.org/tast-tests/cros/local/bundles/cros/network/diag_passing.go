// Copyright 2021 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package network

import (
	"context"

	diagcommon "go.chromium.org/tast-tests/cros/common/network/diag"
	"go.chromium.org/tast-tests/cros/local/bundles/cros/network/diag"
	"go.chromium.org/tast/core/testing"
)

type netDiagParams struct {
	Routine string
}

func newNetDiagParams(routine string) netDiagParams {
	return netDiagParams{
		Routine: routine,
	}
}

func init() {
	testing.AddTest(&testing.Test{
		Func: DiagPassing,
		Desc: "Tests that the network diagnostic routines can pass in a normal environment",
		Contacts: []string{
			"cros-network-health-team@google.com", // network-health team
			"khegde@chromium.org",                 // test maintainer
			"stevenjb@chromium.org",               // network-health tech lead
		},
		SoftwareDeps: []string{"chrome", "no_qemu"},
		BugComponent: "b:1166446",
		Attr:         []string{"group:mainline", "informational", "group:network", "network_platform"},
		Fixture:      "networkDiagnostics",
		// TODO(b/397688448): Some test cases are disabled as they are
		// consistently failing. Reenable them after the issue is fixed.
		Params: []testing.Param{{
			Name: "lan_connectivity",
			Val:  newNetDiagParams(diagcommon.RoutineLanConnectivity),
		}, {
			Name: "dns_resolver_present",
			Val:  newNetDiagParams(diagcommon.RoutineDNSResolverPresent),
		}, {
			Name: "dns_resolution",
			Val:  newNetDiagParams(diagcommon.RoutineDNSResolution),
		}, {
			Name: "dns_latency",
			Val:  newNetDiagParams(diagcommon.RoutineDNSLatency),
		}, {
			Name: "http_firewall",
			Val:  newNetDiagParams(diagcommon.RoutineHTTPFirewall),
		}, {
			Name: "https_firewall",
			Val:  newNetDiagParams(diagcommon.RoutineHTTPSFirewall),
		}, {
			Name: "https_latency",
			Val:  newNetDiagParams(diagcommon.RoutineHTTPSLatency),
		}, {
			Name: "captive_portal",
			Val:  newNetDiagParams(diagcommon.RoutineCaptivePortal),
			// }, {
			// 	Name:      "video_conferencing",
			// 	Val:       newNetDiagParams(diagcommon.RoutineVideoConferencing),
			// 	Timeout:   10 * time.Minute,
			// 	ExtraAttr: []string{"informational"},
		}},
	})
}

// DiagPassing is a parameterized test that ensures that network diagnostic
// routines will pass with a normal network connection.
func DiagPassing(ctx context.Context, s *testing.State) {
	mojo := s.FixtValue().(*diag.MojoAPI)
	params := s.Param().(netDiagParams)
	routine := params.Routine

	expectedResult := &diagcommon.RoutineResult{
		Verdict:  diagcommon.VerdictNoProblem,
		Problems: []uint32{},
	}
	err := mojo.PollRoutine(ctx, routine, expectedResult)
	if err != nil {
		s.Fatal("Failed to poll routine: ", err)
	}
}
