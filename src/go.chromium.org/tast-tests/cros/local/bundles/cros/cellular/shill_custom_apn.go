// Copyright 2022 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package cellular

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.chromium.org/tast-tests/cros/common/mmconst"
	"go.chromium.org/tast-tests/cros/common/shillconst"
	"go.chromium.org/tast-tests/cros/common/testexec"
	"go.chromium.org/tast-tests/cros/local/cellular"
	"go.chromium.org/tast-tests/cros/local/modemmanager"
	"go.chromium.org/tast/core/ctxutil"
	"go.chromium.org/tast/core/errors"
	"go.chromium.org/tast/core/testing"
)

func init() {
	testing.AddTest(&testing.Test{
		Func:           ShillCustomApn,
		LifeCycleStage: testing.LifeCycleOwnerMonitored,
		Desc:           "Verifies that the device can connect to cellular when using custom APNs",
		Contacts:       []string{"chromeos-cellular-team@google.com", "andrewlassalle@google.com"},
		BugComponent:   "b:167157", // ChromeOS > Platform > Connectivity > Cellular
		Attr:           []string{"group:cellular", "cellular_unstable", "cellular_sim_active"},
		Data:           []string{"test_no_apns.pbf"},
		Fixture:        "cellularNoUIResetShillProfileOnPostTest.ehide",
		Timeout:        6 * time.Minute,
	})
}

func ShillCustomApn(ctx context.Context, s *testing.State) {
	modbOverrideProto := "test_no_apns.pbf"
	modem, err := modemmanager.NewModemWithSim(ctx)
	if err != nil {
		s.Fatal("Could not find MM dbus object with a valid sim (precondition): ", err)
	}
	operatorID, gid1, err := modem.GetOperatorAndGid1Identifiers(ctx)
	if err != nil {
		s.Fatal("Cannot get the Operator and GID1 Identifiers: ", err)
	}

	helper, err := cellular.NewHelper(ctx)
	if err != nil {
		s.Fatal("Failed to create cellular.Helper (precondition): ", err)
	}

	dutVariant, err := cellular.GetDeviceVariant(ctx)
	if err != nil {
		s.Fatalf("Failed to get device variant: %s", err)
	}
	// Shorten deadline to leave time for cleanup, so the "wrong_attach" attach
	// APN set below and the custom APN list are cleared even if the test times out.
	clearAttachCtx := ctx
	ctx, cancel := ctxutil.Shorten(ctx, 30*time.Second)
	defer func(ctx context.Context) {
		if err := modem.SetInitialEpsBearerSettings(ctx, map[string]interface{}{"apn": ""}); err != nil {
			testing.ContextLog(ctx, "Failed to clear the initial EPS bearer settings: ", err)
		}

		if err := helper.ClearCustomAPNList(ctx); err != nil {
			testing.ContextLog(ctx, "Failed to clear cellular.CustomAPNList: ", err)
		}
	}(clearAttachCtx)
	defer cancel()

	// Try to start the test with a bad attach APN to ensure that shill clears the attach APN if needed.
	// Some modems don't allow custom attach APNs, so a failure here should not fail the test.
	if err := modem.SetInitialEpsBearerSettings(ctx, map[string]interface{}{"apn": "wrong_attach", "ip-type": mmconst.BearerIPFamilyIPv4}); err != nil {
		testing.ContextLog(ctx, "Failed to set initial EPS bearer settings: ", err)
	}

	if _, err = helper.Disable(ctx); err != nil {
		s.Fatal("Failed to disable cellular: ", err)
	}

	cleanupCtx := ctx
	ctx, cancel = ctxutil.Shorten(ctx, 4*time.Second)
	defer cancel()
	defer func(ctx context.Context) {
		if err := cellular.CheckIfL850VerizonAndFixDefaultAPN(ctx); err != nil {
			s.Log("Failed to fix default APN when the device has a L850GL modem with a verizon SIM card: ", err)
		}
	}(cleanupCtx)

	deferCleanUp, err := cellular.SetServiceProvidersExclusiveOverride(ctx, s.DataPath(modbOverrideProto))
	if err != nil {
		s.Fatal("Failed to set service providers override: ", err)
	}
	defer deferCleanUp()

	if errs := helper.ResetShill(ctx); errs != nil {
		s.Fatal("Failed to reset shill: ", errs)
	}

	if _, err = helper.Enable(ctx); err != nil {
		s.Fatal("Failed to enable cellular: ", err)
	}

	// Check that shill recognizes the MCCMNC in |modbOverrideProto|.
	if _, _, err = helper.GetHomeProviderFromShill(ctx); err != nil {
		s.Fatal("Failed to get HomeProvider from shill: ", err)
	}
	carrier, err := cellular.GetCarrier(operatorID, gid1)
	if err != nil {
		s.Fatal("Failed to match operator ID to carrier: ", err)
	}
	knownAPNs, err := cellular.GetKnownAPNsForOperator(operatorID, gid1)
	if err != nil {
		s.Fatal("Cannot find known APNs: ", err)
	}
	optionalAPNExist := false
	optionalAPNSucceeded := false
	counter := 0
	for _, knownAPN := range knownAPNs {

		service, err := helper.FindServiceForDevice(ctx)
		if err != nil {
			s.Fatal("Unable to find Cellular Service for Device: ", err)
		}

		isConnected, err := service.IsConnected(ctx)
		if err != nil {
			s.Fatal("Error getting IsConnected for service: ", err)
		}
		// Ensure the service is disconnected to avoid a race condition that happens after setting a new APN.
		// If the new APN causes a de-attach, shill might report Connected while MM is performing the reattach.
		if isConnected {
			if _, err := helper.Disconnect(ctx); err != nil {
				s.Fatal("Failed to disconnect: ", err)
			}
		}

		apn := knownAPN.GetAPNForShill()
		counter++
		var apns = []map[string]string{}
		// Skip this on verizon otherwise the round robin breaks. b/289540816
		isL850MR8AndLower, _, _, err := cellular.ModemFwMatch(ctx, cellular.ModemFwFilterL850MR8AndLower)
		if err != nil {
			s.Fatal("Failed to check the modem FW version: ", err)
		}
		if !(carrier == cellular.CarrierVerizon && isL850MR8AndLower) {
			wrongApn := make(map[string]string)
			for k, v := range apn {
				wrongApn[k] = v
			}
			// Add a different wrong-apn every time to avoid throttling algorithms in the modem.
			wrongApn[shillconst.DevicePropertyCellularAPNInfoApnName] = fmt.Sprintf("wrong-apn%d", counter)
			// Start with a wrong APN to ensure the round robin works correctly.
			apns = append(apns, wrongApn)
		}
		apns = append(apns, apn)
		if err = helper.SetCustomAPNList(ctx, apns); err != nil {
			s.Fatal("Unable to set the custom APN: ", err)
		}

		if knownAPN.Optional {
			optionalAPNExist = true
		}
		testing.ContextLog(ctx, "Testing APN: ", knownAPN.APNInfo[shillconst.DevicePropertyCellularAPNInfoApnName])
		// 40 seconds is enough to skip the wrong-apn, and then register with the correct one
		if err := helper.WaitForModemRegisteredAfterReset(ctx, 40*time.Second); err != nil {
			if knownAPN.Optional {
				continue
			}
			s.Fatal("Modem is not registered")
		}
		_, err = helper.ConnectWithTimeout(ctx, 10*time.Second)
		if err != nil {
			if knownAPN.Optional {
				continue
			}
			s.Fatal("Unable to Connect to Service: ", err)
		}

		serviceLastAttachAPN, err := helper.GetCellularLastAttachAPN(ctx)
		if err != nil {
			s.Fatal("Error getting Service properties: ", err)
		}
		serviceLastGoodAPN, err := helper.GetCellularLastGoodAPN(ctx)
		if err != nil {
			s.Fatal("Error getting Service properties: ", err)
		}
		testing.ContextLog(ctx, "serviceLastAttachAPN: ", serviceLastAttachAPN)
		testing.ContextLog(ctx, "serviceAPN: ", serviceLastGoodAPN)

		apnName := serviceLastAttachAPN[shillconst.DevicePropertyCellularAPNInfoApnName]
		expectedAPN := knownAPN.APNInfo[shillconst.DevicePropertyCellularAPNInfoApnName]
		// Some US carriers allow any attach APN, so the test should not fail if the APN matches the wrong one inserted by the test.
		ignoreAttachMismatch := strings.HasPrefix(apnName, "wrong-apn")
		if knownAPN.IsAttachAPN() && apnName != expectedAPN && !ignoreAttachMismatch {
			if knownAPN.Optional {
				testing.ContextLog(ctx, "ignoreAttachMismatch. Continue")
				continue
			}
			var err error = nil
			if apnName == "" {
				err = cellular.TagKnownBugOnModem(ctx, err, "b/245968064", cellular.ModemFwFilterL850MR7AndLower)
				if dutVariant == "vell_fm350" {
					err = cellular.TagKnownBugOnModem(ctx, err, "b/269275283", cellular.ModemFwFilterFM350MR3AndLower)
				}
			}
			s.Fatalf("Last Attach APN doesn't match: got %q, want %q. %s", apnName, expectedAPN, cellular.ErrorToCleanString(err))
		}

		apnName = serviceLastGoodAPN[shillconst.DevicePropertyCellularAPNInfoApnName]
		// Tmobile and EE allow any Default APN, so the test should not fail if the APN matches the wrong one inserted by the test.
		ignoreDefaultMismatch := (carrier == cellular.CarrierTmobile || carrier == cellular.CarrierEEUK) && strings.HasPrefix(apnName, "wrong-apn")
		if apnName != expectedAPN && !ignoreDefaultMismatch {
			err = cellular.TagKnownBugOnModem(ctx, nil, "b/268529296", cellular.ModemFwFilterFM350MR3AndLower)
			s.Fatalf("Last good APN doesn't match: got %q, want %q. %s", apnName, expectedAPN, cellular.ErrorToCleanString(err))
		}

		ipv4, ipv6, err := helper.GetNetworkProvisionedCellularIPTypes(ctx)
		if err != nil {
			if knownAPN.Optional {
				testing.ContextLog(ctx, "Failed to get provisioned IP types. Continue")
				continue
			}
			s.Fatal("Failed to read network provisioned IP types: ", err)
		}
		s.Log("ipv4: ", ipv4, " ipv6: ", ipv6)

		verifyHostIPConnectivity := func(ctx context.Context) error {
			if err := cellular.VerifyIPConnectivityUsingCurl(ctx, testexec.CommandContext, ipv4, ipv6); err != nil {
				return errors.Wrap(err, "failed connectivity test")
			}
			return nil
		}

		if err := helper.RunTestOnCellularInterface(ctx, verifyHostIPConnectivity); err != nil {
			if knownAPN.Optional {
				testing.ContextLog(ctx, "Failed to verify connectivity on cellular. Continue")
				continue
			}
			s.Fatal("Failed to run test on cellular interface: ", err)
		}

		if knownAPN.Optional {
			optionalAPNSucceeded = true
		}
	}

	if optionalAPNExist && !optionalAPNSucceeded {
		s.Fatal("None of the optional APNs connected")
	}
}
