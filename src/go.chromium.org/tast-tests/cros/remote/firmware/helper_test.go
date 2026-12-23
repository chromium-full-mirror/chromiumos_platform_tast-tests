// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package firmware

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	gotesting "testing"
	"time"

	"github.com/google/go-cmp/cmp"
	gossh "golang.org/x/crypto/ssh"

	"go.chromium.org/tast-tests/cros/common/servo"
	"go.chromium.org/tast/core/dut"
	"go.chromium.org/tast/core/errors"
	"go.chromium.org/tast/core/ssh"
)

type fakeServod struct {
	srv      *httptest.Server
	mu       sync.Mutex
	controls map[string]string
	faultOn  map[string]bool
	setLog   []string
	onSet    func(ctrl, val string, controls map[string]string) error
}

func newFakeServod(initial map[string]string) *fakeServod {
	fs := &fakeServod{
		controls: make(map[string]string),
		faultOn:  make(map[string]bool),
	}
	for k, v := range initial {
		fs.controls[k] = v
	}
	type xmlCall struct {
		MethodName string   `xml:"methodName"`
		Params     []string `xml:"params>param>value>string"`
	}
	writeFault := func(w http.ResponseWriter, msg string) {
		fmt.Fprintf(w, "<methodResponse><fault><value><struct><member><name>faultCode</name><value><int>1</int></value></member><member><name>faultString</name><value><string>%s</string></value></member></struct></value></fault></methodResponse>", msg)
	}
	fs.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var call xmlCall
		_ = xml.Unmarshal(body, &call)
		w.Header().Set("Content-Type", "text/xml")

		fs.mu.Lock()
		defer fs.mu.Unlock()
		switch call.MethodName {
		case "echo":
			fmt.Fprintf(w, "<methodResponse><params><param><value><string>ECH0ING: %s</string></value></param></params></methodResponse>", call.Params[0])
		case "get_version":
			v := fs.controls["version"]
			if v == "" {
				v = "servo_v4p1_with_ccd_cr50"
			}
			fmt.Fprintf(w, "<methodResponse><params><param><value><string>%s</string></value></param></params></methodResponse>", v)
		case "doc":
			ctrl := call.Params[0]
			if _, ok := fs.controls[ctrl]; !ok {
				writeFault(w, "unknown control "+ctrl)
				return
			}
			fmt.Fprint(w, "<methodResponse><params><param><value><string>doc</string></value></param></params></methodResponse>")
		case "get":
			ctrl := call.Params[0]
			val, ok := fs.controls[ctrl]
			if !ok {
				writeFault(w, "unknown control "+ctrl)
				return
			}
			fmt.Fprintf(w, "<methodResponse><params><param><value><string>%s</string></value></param></params></methodResponse>", val)
		case "set":
			ctrl, val := call.Params[0], call.Params[1]
			fs.setLog = append(fs.setLog, ctrl+":"+val)
			if fs.faultOn[ctrl+":"+val] {
				writeFault(w, "fault on "+ctrl+":"+val)
				return
			}
			if fs.onSet != nil {
				if err := fs.onSet(ctrl, val, fs.controls); err != nil {
					writeFault(w, err.Error())
					return
				}
			} else {
				fs.controls[ctrl] = val
			}
			fmt.Fprint(w, "<methodResponse><params><param><value><boolean>1</boolean></value></param></params></methodResponse>")
		}
	}))
	return fs
}

func (fs *fakeServod) spec() string {
	_, port, _ := net.SplitHostPort(fs.srv.Listener.Addr().String())
	return ":" + port
}

func (fs *fakeServod) close() {
	fs.srv.Close()
}

func TestResetServoEthernetDongleExpiredContext_b584002432(t *gotesting.T) {
	fs := newFakeServod(map[string]string{
		string(servo.DutEthPwrEn): string(servo.On),
	})
	defer fs.close()

	h := NewHelperWithoutDUT("", fs.spec(), "", "")
	if err := h.RequireServo(t.Context()); err != nil {
		t.Fatalf("RequireServo failed: %v", err)
	}
	defer h.CloseServo(context.Background())

	// Reproduce RunBypasserUntilDUTConnected's 3s connectTimeout expiring right as
	// ResetServoEthernetDongle enters ToggleOffOn.
	shortCtx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if err := h.ResetServoEthernetDongle(shortCtx); err != nil {
		t.Fatalf("ResetServoEthernetDongle failed under short caller context: %v", err)
	}

	fs.mu.Lock()
	gotState := fs.controls[string(servo.DutEthPwrEn)]
	gotLog := append([]string(nil), fs.setLog...)
	fs.mu.Unlock()

	if gotState != string(servo.On) {
		t.Fatalf("dut_eth_pwr_en = %q; want %q", gotState, servo.On)
	}
	wantLog := []string{"dut_eth_pwr_en:off", "dut_eth_pwr_en:on"}
	if !cmp.Equal(wantLog, gotLog) {
		t.Fatalf("unexpected set sequence (-want +got):\n%s", cmp.Diff(wantLog, gotLog))
	}
}

func TestRestoreServoPower(t *gotesting.T) {
	fs := newFakeServod(map[string]string{
		string(servo.DUTConnectionType): string(servo.DUTConnTypeC),
		string(servo.DTSMode):           string(servo.On),
		string(servo.PDRole):            string(servo.PDRoleSrc),
		string(servo.UARTRegexp):        "None",
		string(servo.UARTCmd):           "[['cc: off\\r\\n', 'off']]",
	})
	fs.onSet = func(ctrl, val string, controls map[string]string) error {
		if ctrl == string(servo.UARTCmd) && val == "cc off" {
			controls[ctrl] = "[['cc: off\\r\\n', 'off']]"
			return nil
		}
		controls[ctrl] = val
		return nil
	}
	defer fs.close()

	h := NewHelperWithoutDUT("", fs.spec(), "", "")
	defer h.CloseServo(context.Background())

	// Fast path: already src + dts:on must not bounce CC or issue set commands.
	if err := h.RestoreServoPower(t.Context()); err != nil {
		t.Fatalf("RestoreServoPower failed on healthy servo: %v", err)
	}
	fs.mu.Lock()
	if len(fs.setLog) != 0 {
		t.Fatalf("expected zero set calls when already src+dts:on, got %v", fs.setLog)
	}
	fs.controls[string(servo.PDRole)] = string(servo.PDRoleSnk)
	fs.controls[string(servo.DTSMode)] = string(servo.Off)
	fs.mu.Unlock()

	// Stranded snk/dts:off path: must restore dts:on, pd_role:src, and best-effort DFP data role.
	if err := h.RestoreServoPower(t.Context()); err != nil {
		t.Fatalf("RestoreServoPower failed from snk: %v", err)
	}
	fs.mu.Lock()
	gotDTS := fs.controls[string(servo.DTSMode)]
	gotRole := fs.controls[string(servo.PDRole)]
	gotDFP := fs.controls[string(servo.DUTPDDataRole)]
	fs.mu.Unlock()
	if gotDTS != string(servo.On) || gotRole != string(servo.PDRoleSrc) {
		t.Fatalf("after RestoreServoPower: dts=%q role=%q; want on, src", gotDTS, gotRole)
	}
	if gotDFP != string(servo.DFP) {
		t.Fatalf("after RestoreServoPower: dut_pd_data_role=%q; want %q", gotDFP, servo.DFP)
	}

	// Best-effort DFP data role failure (e.g. DUT off) must not fail RestoreServoPower.
	fs.mu.Lock()
	fs.controls[string(servo.PDRole)] = string(servo.PDRoleSnk)
	fs.faultOn[string(servo.DUTPDDataRole)+":"+string(servo.DFP)] = true
	fs.mu.Unlock()
	if err := h.RestoreServoPower(t.Context()); err != nil {
		t.Fatalf("RestoreServoPower failed when SetDUTPDDataRole faulted: %v", err)
	}
	fs.mu.Lock()
	gotRoleAfterDFPFault := fs.controls[string(servo.PDRole)]
	delete(fs.faultOn, string(servo.DUTPDDataRole)+":"+string(servo.DFP))
	fs.mu.Unlock()
	if gotRoleAfterDFPFault != string(servo.PDRoleSrc) {
		t.Fatalf("after RestoreServoPower with DFP fault: role=%q; want src", gotRoleAfterDFPFault)
	}

	// Non-v4 servo (c2d2) reporting type-c returns PDRoleNA and must be left alone.
	c2d2 := newFakeServod(map[string]string{
		"version":                       "c2d2",
		string(servo.DUTConnectionType): string(servo.DUTConnTypeC),
		string(servo.DTSMode):           string(servo.Off),
		string(servo.PDRole):            string(servo.PDRoleSnk),
	})
	defer c2d2.close()
	hC2D2 := NewHelperWithoutDUT("", c2d2.spec(), "", "")
	defer hC2D2.CloseServo(context.Background())
	if err := hC2D2.RestoreServoPower(t.Context()); err != nil {
		t.Fatalf("RestoreServoPower failed on c2d2: %v", err)
	}
	c2d2.mu.Lock()
	if len(c2d2.setLog) != 0 {
		t.Fatalf("expected zero set calls on c2d2 (PDRoleNA), got %v", c2d2.setLog)
	}
	c2d2.mu.Unlock()

	// Type-A servo must be left alone without touching pd_role or dts_mode.
	typeA := newFakeServod(map[string]string{
		string(servo.DUTConnectionType): string(servo.DUTConnTypeA),
		string(servo.PDRole):            string(servo.PDRoleSnk),
	})
	defer typeA.close()
	hTypeA := NewHelperWithoutDUT("", typeA.spec(), "", "")
	defer hTypeA.CloseServo(context.Background())
	if err := hTypeA.RestoreServoPower(t.Context()); err != nil {
		t.Fatalf("RestoreServoPower failed on type-a servo: %v", err)
	}
	typeA.mu.Lock()
	if len(typeA.setLog) != 0 {
		t.Fatalf("expected zero set calls on type-a servo, got %v", typeA.setLog)
	}
	typeA.mu.Unlock()
}

func TestEnsureDUTBootedWakesFromResetErrorViaPowerKey(t *gotesting.T) {
	fs := newFakeServod(map[string]string{
		string(servo.DUTConnectionType):  string(servo.DUTConnTypeC),
		string(servo.DTSMode):            string(servo.Off),
		string(servo.PDRole):             string(servo.PDRoleSnk),
		string(servo.UARTRegexp):         "None",
		string(servo.UARTCmd):            "[['cc: off\\r\\n', 'off']]",
		string(servo.ECSystemPowerState): "G3",
		string(servo.GSCCCDLevel):        servo.Open,
	})
	fs.faultOn["power_state:reset"] = true
	fs.faultOn["power_state:on"] = true
	fs.onSet = func(ctrl, val string, controls map[string]string) error {
		if ctrl == string(servo.UARTCmd) && val == "cc off" {
			controls[ctrl] = "[['cc: off\\r\\n', 'off']]"
			return nil
		}
		controls[ctrl] = val
		if ctrl == string(servo.PowerKey) {
			controls[string(servo.ECSystemPowerState)] = "S0"
		}
		return nil
	}
	defer fs.close()

	h := NewHelperWithoutDUT("", fs.spec(), "", "")
	defer h.CloseServo(context.Background())
	// Short context cancels waitDutS0's 20s post-S0 sleep once S0 is reached.
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	_ = h.EnsureDUTBooted(ctx)

	fs.mu.Lock()
	gotDTS := fs.controls[string(servo.DTSMode)]
	gotRole := fs.controls[string(servo.PDRole)]
	gotPwr := fs.controls[string(servo.ECSystemPowerState)]
	fs.mu.Unlock()

	if gotDTS != string(servo.On) || gotRole != string(servo.PDRoleSrc) {
		t.Fatalf("servo power not restored: dts=%q role=%q", gotDTS, gotRole)
	}
	if gotPwr != "S0" {
		t.Fatalf("DUT remained in %q; expected EnsureDUTBooted to fall back to PowerStateOn/PowerKey", gotPwr)
	}
}

func TestIsBatteryLessUSBCTCPC(t *gotesting.T) {
	const boxyPSI = `Device: Line Power
  path:                    /sys/class/power_supply/CROS_USBPD_CHARGER0
  online:                  yes
  type:                    USB_PD
  enum type:               AC
`
	const mainsPSI = `Device: Line Power
  path:                    /sys/class/power_supply/AC
  online:                  yes
  type:                    Mains
  enum type:               AC
`
	for _, tc := range []struct {
		name       string
		sysfs      string
		psi        string
		pdChipInfo string
		wantPD     bool
		wantTCPC   bool
	}{
		{
			name:       "boxy_usbc_only_tcpc",
			sysfs:      "AC\nCROS_USBPD_CHARGER0\nCROS_USBPD_CHARGER1\n",
			psi:        boxyPSI,
			pdChipInfo: "vendor_id: 0x48d\nproduct_id: 0x8320\ndriver_name: UNSUPPORTED\n",
			wantPD:     true,
			wantTCPC:   true,
		},
		{
			name:       "hybrid_chromebox_with_dedicated_barrel_jack",
			sysfs:      "AC\nCROS_DEDICATED_CHARGER\nCROS_USBPD_CHARGER0\n",
			psi:        boxyPSI,
			pdChipInfo: "driver_name: UNSUPPORTED\n",
			wantPD:     false,
			wantTCPC:   false,
		},
		{
			name:       "pure_barrel_jack_no_usbpd",
			sysfs:      "AC\n",
			psi:        mainsPSI,
			pdChipInfo: "",
			wantPD:     false,
			wantTCPC:   false,
		},
		{
			name:       "acpi_barrel_jack_mains_type",
			sysfs:      "AC\nCROS_USBPD_CHARGER0\n",
			psi:        mainsPSI,
			pdChipInfo: "driver_name: UNSUPPORTED\n",
			wantPD:     false,
			wantTCPC:   false,
		},
		{
			name:       "usbc_only_with_rts54_pdc",
			sysfs:      "AC\nCROS_USBPD_CHARGER0\n",
			psi:        boxyPSI,
			pdChipInfo: "vendor_id: 0x10ec\ndriver_name: 'realtek,rts54-pdc'\n",
			wantPD:     true,
			wantTCPC:   false,
		},
		{
			name:       "usbc_only_with_tps6699_pdc",
			sysfs:      "AC\nCROS_USBPD_CHARGER0\n",
			psi:        boxyPSI,
			pdChipInfo: "vendor_id: 0x0451\ndriver_name: 'ti,tps6699-pdc'\n",
			wantPD:     true,
			wantTCPC:   false,
		},
		{
			name:       "empty_quoted_driver_name_is_tcpc",
			sysfs:      "AC\nCROS_USBPD_CHARGER0\n",
			psi:        boxyPSI,
			pdChipInfo: "driver_name: ''\n",
			wantPD:     true,
			wantTCPC:   true,
		},
	} {
		t.Run(tc.name, func(t *gotesting.T) {
			if got := isBatteryLessUSBCPD(tc.sysfs, tc.psi); got != tc.wantPD {
				t.Errorf("isBatteryLessUSBCPD() = %v, want %v", got, tc.wantPD)
			}
			if got := isBatteryLessUSBCTCPC(tc.sysfs, tc.psi, tc.pdChipInfo); got != tc.wantTCPC {
				t.Errorf("isBatteryLessUSBCTCPC() = %v, want %v", got, tc.wantTCPC)
			}
		})
	}
}

func TestECUARTPromptRegexp(t *gotesting.T) {
	re, err := regexp.Compile(ecUARTPromptRegexp)
	if err != nil {
		t.Fatalf("regexp.Compile(%q) failed: %v", ecUARTPromptRegexp, err)
	}
	cases := []struct {
		name  string
		input string
		want  bool
	}{
		{name: "legacy_prompt", input: "> ", want: true},
		{name: "legacy_prompt_after_crlf", input: "\r\n> ", want: true},
		{name: "legacy_prompt_interleaved_log", input: "[> 249.533169 HC 0x08]\r\n", want: true},
		{name: "zephyr_ec_prompt", input: "ec:~> ", want: true},
		{name: "zephyr_ec_tokenized_prompt", input: "ec:> ", want: true},
		{name: "older_zephyr_ec_prompt", input: "ec:~$ ", want: true},
		{name: "older_zephyr_ec_tokenized_prompt", input: "ec:$ ", want: true},
		{name: "zephyr_uart_prompt", input: "uart:~$ ", want: true},
		{name: "zephyr_uart_tokenized_prompt", input: "uart:$ ", want: true},
		{name: "zephyr_uart_gt_prompt", input: "uart:~> ", want: true},
		{name: "power_state_arrow", input: "[0.252902 power state 5 = G3->S5]\r\n", want: false},
		{name: "zephyr_dbg_log_and_arrow", input: "[00:10:01.100,000] <dbg> ap_pwrseq: Power state: S0 --> S0S0ix\r\n", want: false},
		{name: "zephyr_inf_log", input: "[00:00:01.234,000] <inf> kb: init\r\n", want: false},
		{name: "zephyr_wrn_log", input: "[00:00:02.000,000] <wrn> usb: retry\r\n", want: false},
		{name: "zephyr_err_log", input: "[00:00:03.000,000] <err> ec: timeout\r\n", want: false},
		{name: "fat_arrow", input: "a => b", want: false},
		{name: "gte_operator", input: "a >= b", want: false},
		{name: "shift_operator", input: "a >> b", want: false},
		{name: "gt_operator", input: "a > b", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *gotesting.T) {
			if got := re.MatchString(tc.input); got != tc.want {
				t.Errorf("regexp(%q).MatchString(%q) = %v, want %v", ecUARTPromptRegexp, tc.input, got, tc.want)
			}
		})
	}
}

func TestClearECSimulatedKeys(t *gotesting.T) {
	const (
		wantQueryRegexp   = `['kbpress', '([\\s\\S]*?)(?:(?:^|[\\r\\n\\[])>(?:[^>]|$)|(?:ec|uart):~?[>$])']`
		wantReleaseRegexp = `['kbpress 0 2 0', '(?:^|[\\r\\n\\[])>(?:[^>]|$)|(?:ec|uart):~?[>$]']`
		wantSecondRegexp  = `['kbpress 2 4 0', '(?:^|[\\r\\n\\[])>(?:[^>]|$)|(?:ec|uart):~?[>$]']`
	)

	t.Run("no_stuck_keys_with_expired_context", func(t *gotesting.T) {
		fs := newFakeServod(map[string]string{
			string(servo.SupportCrosECComm): "yes",
			string(servo.ECUARTRegexp):      "None",
			string(servo.ECUARTCmd):         "None",
		})
		fs.onSet = func(ctrl, val string, controls map[string]string) error {
			if ctrl == string(servo.ECUARTCmd) && val == "kbpress" {
				controls[ctrl] = `['kbpress', ('\r\nSimulated keys:\r\n>', '\r\nSimulated keys:\r')]`
				return nil
			}
			controls[ctrl] = val
			return nil
		}
		defer fs.close()

		h := NewHelperWithoutDUT("", fs.spec(), "", "")
		h.Config = &Config{
			ChromeEC:     true,
			ECCapability: []ECCapability{ECKeyboard},
		}
		if err := h.RequireServo(t.Context()); err != nil {
			t.Fatalf("RequireServo failed: %v", err)
		}
		defer h.CloseServo(t.Context())

		// Even with an already-expired caller context, cleanup must still query keys.
		expiredCtx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
		defer cancel()
		if err := h.ClearECSimulatedKeys(expiredCtx); err != nil {
			t.Fatalf("ClearECSimulatedKeys() failed: %v", err)
		}

		fs.mu.Lock()
		gotLog := append([]string(nil), fs.setLog...)
		fs.mu.Unlock()

		wantLog := []string{
			string(servo.ECUARTRegexp) + ":" + wantQueryRegexp,
			string(servo.ECUARTCmd) + ":kbpress",
			string(servo.ECUARTRegexp) + ":None",
		}
		if diff := cmp.Diff(wantLog, gotLog); diff != "" {
			t.Errorf("ClearECSimulatedKeys() servod set log mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("releases_each_stuck_key", func(t *gotesting.T) {
		fs := newFakeServod(map[string]string{
			string(servo.SupportCrosECComm): "yes",
			string(servo.ECUARTRegexp):      "None",
			string(servo.ECUARTCmd):         "None",
		})
		fs.onSet = func(ctrl, val string, controls map[string]string) error {
			if ctrl == string(servo.ECUARTCmd) {
				switch val {
				case "kbpress":
					// Include an interleaved EC log line to verify only "\t<col> <row>" lines are parsed.
					controls[ctrl] = `['kbpress', ('\r\n[12.345 KB extra IRQ]\r\nSimulated keys:\r\n\t0 2\r\n[12.437 KB extra IRQ]\r\n\t2 4\r\n>', '\r\n[12.345 KB extra IRQ]\r\nSimulated keys:\r\n\t0 2\r\n[12.437 KB extra IRQ]\r\n\t2 4\r')]`
				case "kbpress 0 2 0":
					controls[ctrl] = `['kbpress 0 2 0', '\n>']`
				case "kbpress 2 4 0":
					controls[ctrl] = `['kbpress 2 4 0', '\n>']`
				}
				return nil
			}
			controls[ctrl] = val
			return nil
		}
		defer fs.close()

		h := NewHelperWithoutDUT("", fs.spec(), "", "")
		h.Config = &Config{
			ChromeEC:     true,
			ECCapability: []ECCapability{ECKeyboard},
		}
		if err := h.RequireServo(t.Context()); err != nil {
			t.Fatalf("RequireServo failed: %v", err)
		}
		defer h.CloseServo(t.Context())

		if err := h.ClearECSimulatedKeys(t.Context()); err != nil {
			t.Fatalf("ClearECSimulatedKeys() failed: %v", err)
		}

		fs.mu.Lock()
		gotLog := append([]string(nil), fs.setLog...)
		fs.mu.Unlock()

		wantLog := []string{
			string(servo.ECUARTRegexp) + ":" + wantQueryRegexp,
			string(servo.ECUARTCmd) + ":kbpress",
			string(servo.ECUARTRegexp) + ":None",
			string(servo.ECUARTRegexp) + ":" + wantReleaseRegexp,
			string(servo.ECUARTCmd) + ":kbpress 0 2 0",
			string(servo.ECUARTRegexp) + ":None",
			string(servo.ECUARTRegexp) + ":" + wantSecondRegexp,
			string(servo.ECUARTCmd) + ":kbpress 2 4 0",
			string(servo.ECUARTRegexp) + ":None",
		}
		if diff := cmp.Diff(wantLog, gotLog); diff != "" {
			t.Errorf("ClearECSimulatedKeys() servod set log mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("pre_2025_zephyr_wrong_param_count_is_clean_noop", func(t *gotesting.T) {
		fs := newFakeServod(map[string]string{
			string(servo.SupportCrosECComm): "yes",
			string(servo.ECUARTRegexp):      "None",
			string(servo.ECUARTCmd):         "None",
		})
		fs.onSet = func(ctrl, val string, controls map[string]string) error {
			if ctrl == string(servo.ECUARTCmd) && val == "kbpress" {
				controls[ctrl] = `['kbpress', ('\r\nkbpress: wrong parameter count\r\nec:>', '\r\nkbpress: wrong parameter count\r\n')]`
				return nil
			}
			controls[ctrl] = val
			return nil
		}
		defer fs.close()

		h := NewHelperWithoutDUT("", fs.spec(), "", "")
		h.Config = &Config{
			ChromeEC:     true,
			ECCapability: []ECCapability{ECKeyboard},
		}
		if err := h.RequireServo(t.Context()); err != nil {
			t.Fatalf("RequireServo failed: %v", err)
		}
		defer h.CloseServo(t.Context())

		if err := h.ClearECSimulatedKeys(t.Context()); err != nil {
			t.Fatalf("ClearECSimulatedKeys() returned unexpected error on pre-2025 Zephyr EC: %v", err)
		}

		fs.mu.Lock()
		gotLog := append([]string(nil), fs.setLog...)
		fs.mu.Unlock()

		wantLog := []string{
			string(servo.ECUARTRegexp) + ":" + wantQueryRegexp,
			string(servo.ECUARTCmd) + ":kbpress",
			string(servo.ECUARTRegexp) + ":None",
		}
		if diff := cmp.Diff(wantLog, gotLog); diff != "" {
			t.Errorf("ClearECSimulatedKeys() servod set log mismatch (-want +got):\n%s", diff)
		}
	})
}

func TestClearECSimulatedKeysNoOp(t *gotesting.T) {
	cases := []struct {
		name          string
		cfg           *Config
		supportCrosEC string
		nilServo      bool
	}{
		{
			name:          "nil_servo",
			cfg:           &Config{ChromeEC: true, ECCapability: []ECCapability{ECKeyboard}},
			supportCrosEC: "yes",
			nilServo:      true,
		},
		{
			name:          "nil_config",
			supportCrosEC: "yes",
		},
		{
			name:          "no_chrome_ec",
			cfg:           &Config{ChromeEC: false, ECCapability: []ECCapability{ECKeyboard}},
			supportCrosEC: "yes",
		},
		{
			name:          "no_ec_keyboard_capability",
			cfg:           &Config{ChromeEC: true, ECCapability: []ECCapability{ECX86}},
			supportCrosEC: "yes",
		},
		{
			name:          "ec_comm_unsupported",
			cfg:           &Config{ChromeEC: true, ECCapability: []ECCapability{ECKeyboard}},
			supportCrosEC: "no",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *gotesting.T) {
			fs := newFakeServod(map[string]string{
				string(servo.SupportCrosECComm): tc.supportCrosEC,
			})
			defer fs.close()

			h := NewHelperWithoutDUT("", fs.spec(), "", "")
			h.Config = tc.cfg
			if !tc.nilServo {
				if err := h.RequireServo(t.Context()); err != nil {
					t.Fatalf("RequireServo failed: %v", err)
				}
				defer h.CloseServo(t.Context())
			}

			if err := h.ClearECSimulatedKeys(t.Context()); err != nil {
				t.Fatalf("ClearECSimulatedKeys() returned unexpected error: %v", err)
			}

			fs.mu.Lock()
			gotLog := append([]string(nil), fs.setLog...)
			fs.mu.Unlock()
			if len(gotLog) != 0 {
				t.Errorf("ClearECSimulatedKeys() servod set calls = %v, want empty", gotLog)
			}
		})
	}
}

func TestClearECSimulatedKeysError(t *gotesting.T) {
	t.Run("kbpress_query_fault", func(t *gotesting.T) {
		fs := newFakeServod(map[string]string{
			string(servo.SupportCrosECComm): "yes",
			string(servo.ECUARTRegexp):      "None",
			string(servo.ECUARTCmd):         "None",
		})
		fs.faultOn[string(servo.ECUARTCmd)+":kbpress"] = true
		defer fs.close()

		h := NewHelperWithoutDUT("", fs.spec(), "", "")
		h.Config = &Config{
			ChromeEC:     true,
			ECCapability: []ECCapability{ECKeyboard},
		}
		if err := h.RequireServo(t.Context()); err != nil {
			t.Fatalf("RequireServo failed: %v", err)
		}
		defer h.CloseServo(t.Context())

		if err := h.ClearECSimulatedKeys(t.Context()); err == nil {
			t.Error("ClearECSimulatedKeys() = nil, want error when kbpress faults")
		}

		fs.mu.Lock()
		gotRegexp := fs.controls[string(servo.ECUARTRegexp)]
		fs.mu.Unlock()
		if gotRegexp != "None" {
			t.Errorf("ClearECSimulatedKeys() left ec_uart_regexp = %q, want %q", gotRegexp, "None")
		}
	})

	t.Run("release_fault_still_attempts_remaining_keys", func(t *gotesting.T) {
		fs := newFakeServod(map[string]string{
			string(servo.SupportCrosECComm): "yes",
			string(servo.ECUARTRegexp):      "None",
			string(servo.ECUARTCmd):         "None",
		})
		fs.faultOn[string(servo.ECUARTCmd)+":kbpress 0 2 0"] = true
		fs.onSet = func(ctrl, val string, controls map[string]string) error {
			if ctrl == string(servo.ECUARTCmd) {
				switch val {
				case "kbpress":
					controls[ctrl] = `['kbpress', ('\r\nSimulated keys:\r\n\t0 2\r\n\t2 4\r\n>', '\r\nSimulated keys:\r\n\t0 2\r\n\t2 4\r')]`
				case "kbpress 2 4 0":
					controls[ctrl] = `['kbpress 2 4 0', '\n>']`
				}
				return nil
			}
			controls[ctrl] = val
			return nil
		}
		defer fs.close()

		h := NewHelperWithoutDUT("", fs.spec(), "", "")
		h.Config = &Config{
			ChromeEC:     true,
			ECCapability: []ECCapability{ECKeyboard},
		}
		if err := h.RequireServo(t.Context()); err != nil {
			t.Fatalf("RequireServo failed: %v", err)
		}
		defer h.CloseServo(t.Context())

		if err := h.ClearECSimulatedKeys(t.Context()); err == nil {
			t.Error("ClearECSimulatedKeys() = nil, want error when first release faults")
		}

		fs.mu.Lock()
		gotLog := append([]string(nil), fs.setLog...)
		gotRegexp := fs.controls[string(servo.ECUARTRegexp)]
		fs.mu.Unlock()
		if !slices.Contains(gotLog, string(servo.ECUARTCmd)+":kbpress 2 4 0") {
			t.Errorf("ClearECSimulatedKeys() servod set log = %v, want remaining key release", gotLog)
		}
		if gotRegexp != "None" {
			t.Errorf("ClearECSimulatedKeys() left ec_uart_regexp = %q, want %q", gotRegexp, "None")
		}
	})

	t.Run("support_cros_ec_comm_fault", func(t *gotesting.T) {
		fs := newFakeServod(map[string]string{})
		defer fs.close()

		h := NewHelperWithoutDUT("", fs.spec(), "", "")
		h.Config = &Config{
			ChromeEC:     true,
			ECCapability: []ECCapability{ECKeyboard},
		}
		if err := h.RequireServo(t.Context()); err != nil {
			t.Fatalf("RequireServo failed: %v", err)
		}
		defer h.CloseServo(t.Context())

		if err := h.ClearECSimulatedKeys(t.Context()); err == nil {
			t.Error("ClearECSimulatedKeys() = nil, want error when support_cros_ec_comm fails")
		}

		fs.mu.Lock()
		gotLog := append([]string(nil), fs.setLog...)
		fs.mu.Unlock()
		if len(gotLog) != 0 {
			t.Errorf("ClearECSimulatedKeys() servod set calls = %v, want empty", gotLog)
		}
	})
}

func TestRunBypasserUntilDUTConnectedClearsSimulatedKeys(t *gotesting.T) {
	bypasserErr := errors.New("bypasser failed")
	cases := []struct {
		name           string
		repeatBypasser bool
		faultClear     bool
	}{
		{name: "single_shot_clears_on_error", repeatBypasser: false},
		{name: "repeat_clears_on_poll_timeout", repeatBypasser: true},
		{name: "clear_failure_does_not_mask_bypasser_error", repeatBypasser: false, faultClear: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *gotesting.T) {
			fs := newFakeServod(map[string]string{
				string(servo.SupportCrosECComm): "yes",
				string(servo.ECUARTRegexp):      "None",
				string(servo.ECUARTCmd):         "None",
			})
			fs.onSet = func(ctrl, val string, controls map[string]string) error {
				if ctrl == string(servo.ECUARTCmd) {
					switch val {
					case "kbpress":
						controls[ctrl] = `['kbpress', ('\r\nSimulated keys:\r\n\t0 2\r\n>', '\r\nSimulated keys:\r\n\t0 2\r')]`
					case "kbpress 0 2 0":
						controls[ctrl] = `['kbpress 0 2 0', '\n>']`
					}
					return nil
				}
				controls[ctrl] = val
				return nil
			}
			if tc.faultClear {
				fs.faultOn[string(servo.ECUARTCmd)+":kbpress"] = true
			}
			defer fs.close()

			h := NewHelperWithoutDUT("", fs.spec(), "", "")
			h.Config = &Config{
				ChromeEC:     true,
				ECCapability: []ECCapability{ECKeyboard},
			}
			if err := h.RequireServo(t.Context()); err != nil {
				t.Fatalf("RequireServo failed: %v", err)
			}
			defer h.CloseServo(t.Context())

			ms := &ModeSwitcher{Helper: h}
			err := ms.RunBypasserUntilDUTConnected(t.Context(), RunBypasser{
				BypasserMethod: func(context.Context) error {
					return bypasserErr
				},
				RepeatBypasser:        tc.repeatBypasser,
				WaitUntilDUTConnected: 50 * time.Millisecond,
			})
			if !errors.Is(err, bypasserErr) {
				t.Errorf("RunBypasserUntilDUTConnected() error = %v, want %v", err, bypasserErr)
			}

			fs.mu.Lock()
			gotLog := append([]string(nil), fs.setLog...)
			fs.mu.Unlock()
			wantCmd := string(servo.ECUARTCmd) + ":kbpress"
			if !slices.Contains(gotLog, wantCmd) {
				t.Errorf("RunBypasserUntilDUTConnected() servod set log = %v, want entry %q", gotLog, wantCmd)
			}
			if !tc.faultClear {
				wantRelease := string(servo.ECUARTCmd) + ":kbpress 0 2 0"
				if !slices.Contains(gotLog, wantRelease) {
					t.Errorf("RunBypasserUntilDUTConnected() servod set log = %v, want entry %q", gotLog, wantRelease)
				}
			}
		})
	}
}

func TestECConsoleResetFlagsPattern(t *gotesting.T) {
	re := regexp.MustCompile(ecConsoleResetFlagsPattern)
	for _, tc := range []struct {
		name   string
		output string
		// want is the expected reset flags submatch, or "" if the output must
		// not match.
		want string
	}{
		{
			name:   "legacy_ec",
			output: "sysinfo\r\nReset flags: 0x00000540 (hibernate wake-pin sysjump)\r\nCopy:   RW\r\n> ",
			want:   "0x00000540",
		},
		{
			name:   "flag_names_suppressed",
			output: "sysinfo\r\nReset flags: 0x00000548 ()\r\nCopy:   RW\r\nJumped: yes\r\n",
			want:   "0x00000548",
		},
		{
			name:   "zephyr_ec",
			output: "Reset flags: 0x00100448 (power-on hibernate sysjump efs)\r\nFlags: unlocked\r\n",
			want:   "0x00100448",
		},
		{
			name:   "unpadded_value",
			output: "Reset flags: 0x548\r\nCopy:   RW\r\n",
			want:   "0x548",
		},
		{
			// servod matches the UART stream as it arrives, so a partially
			// received value must not match.
			name:   "partial_value",
			output: "sysinfo\r\nReset flags: 0x000005",
		},
	} {
		t.Run(tc.name, func(t *gotesting.T) {
			m := re.FindStringSubmatch(tc.output)
			if tc.want == "" {
				if m != nil {
					t.Errorf("%q unexpectedly matched %q: %q", ecConsoleResetFlagsPattern, tc.output, m)
				}
				return
			}
			if m == nil {
				t.Fatalf("%q did not match %q", ecConsoleResetFlagsPattern, tc.output)
			}
			if m[1] != tc.want {
				t.Errorf("got reset flags %q, want %q", m[1], tc.want)
			}
		})
	}
}

func TestWaitConnectPeriodicEthernetDongleReset(t *gotesting.T) {
	origInterval := ethDongleResetInterval
	origRetryDelay := waitConnectRetryDelay
	ethDongleResetInterval = 40 * time.Millisecond
	waitConnectRetryDelay = 10 * time.Millisecond
	t.Cleanup(func() {
		ethDongleResetInterval = origInterval
		waitConnectRetryDelay = origRetryDelay
	})

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	var resetTimes []time.Time
	onCount := 0
	fs := newFakeServod(map[string]string{
		string(servo.DutEthPwrEn): string(servo.On),
	})
	fs.onSet = func(ctrl, val string, controls map[string]string) error {
		controls[ctrl] = val
		if ctrl == string(servo.DutEthPwrEn) {
			if val == string(servo.Off) {
				resetTimes = append(resetTimes, time.Now())
			} else if val == string(servo.On) {
				onCount++
				if onCount >= 2 {
					cancel()
				}
			}
		}
		return nil
	}
	defer fs.close()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen failed: %v", err)
	}
	closedAddr := ln.Addr().String()
	ln.Close()

	d, err := dut.New(closedAddr, "", "", "", nil)
	if err != nil {
		t.Fatalf("dut.New failed: %v", err)
	}

	h := NewHelperWithoutDUT("", fs.spec(), "", "")
	h.DUT = d
	defer h.CloseServo(context.Background())

	if err := h.WaitConnect(ctx, ResetEthernetDongle); err == nil {
		t.Fatal("WaitConnect unexpectedly succeeded against closed port")
	}

	fs.mu.Lock()
	gotLog := append([]string(nil), fs.setLog...)
	gotTimes := append([]time.Time(nil), resetTimes...)
	fs.mu.Unlock()

	wantLog := []string{
		"dut_eth_pwr_en:off", "dut_eth_pwr_en:on",
		"dut_eth_pwr_en:off", "dut_eth_pwr_en:on",
	}
	if diff := cmp.Diff(wantLog, gotLog); diff != "" {
		t.Fatalf("WaitConnect servod set log mismatch (-want +got):\n%s", diff)
	}
	if len(gotTimes) != 2 {
		t.Fatalf("got %d dongle resets, want 2", len(gotTimes))
	}
	if elapsed := gotTimes[1].Sub(gotTimes[0]); elapsed < ethDongleResetInterval {
		t.Errorf("second dongle reset happened after %v, want >= %v", elapsed, ethDongleResetInterval)
	}
}

func newUnreachableDUTHelper(t *gotesting.T, controls map[string]string) *Helper {
	t.Helper()
	fs := newFakeServod(controls)
	t.Cleanup(fs.close)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen failed: %v", err)
	}
	closedAddr := ln.Addr().String()
	ln.Close()

	d, err := dut.New(closedAddr, "", "", "", nil)
	if err != nil {
		t.Fatalf("dut.New failed: %v", err)
	}
	h := NewHelperWithoutDUT("", fs.spec(), "", "")
	h.DUT = d
	t.Cleanup(func() { h.CloseServo(context.Background()) })
	return h
}

func TestWaitDUTConnectDuringBootFromUSBPreservesDeadlineExceeded_b573687699(t *gotesting.T) {
	origDeadline := context.DeadlineExceeded
	t.Cleanup(func() {
		context.DeadlineExceeded = origDeadline
	})

	origRetryDelay := waitConnectRetryDelay
	waitConnectRetryDelay = 10 * time.Millisecond
	t.Cleanup(func() {
		waitConnectRetryDelay = origRetryDelay
	})

	newTestHelper := func(t *gotesting.T, usbBootTimeout time.Duration) *Helper {
		t.Helper()
		h := newUnreachableDUTHelper(t, map[string]string{
			string(servo.DutEthPwrEn): string(servo.On),
		})
		h.Config = &Config{USBImageBootTimeout: usbBootTimeout}
		if err := h.RequireServo(t.Context()); err != nil {
			t.Fatalf("RequireServo failed: %v", err)
		}
		return h
	}

	t.Run("expBoot_true_non_deadline_error_does_not_mutate_sentinel", func(t *gotesting.T) {
		t.Cleanup(func() { context.DeadlineExceeded = origDeadline })
		h := newTestHelper(t, 100*time.Millisecond)

		err := h.WaitDUTConnectDuringBootFromUSB(t.Context(), true)
		if err == nil {
			t.Fatal("WaitDUTConnectDuringBootFromUSB(true) = nil, want error")
		}
		if errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("WaitDUTConnectDuringBootFromUSB(true) err = %v unexpectedly matches DeadlineExceeded", err)
		}
		if strings.Contains(err.Error(), "ccdstate") {
			t.Errorf("WaitDUTConnectDuringBootFromUSB(true) unexpectedly ran GetAPState on non-deadline error: %v", err)
		}
		if context.DeadlineExceeded != origDeadline || context.DeadlineExceeded.Error() != "context deadline exceeded" {
			t.Fatalf("global context.DeadlineExceeded mutated to %q", context.DeadlineExceeded)
		}
	})

	t.Run("expBoot_true_timeout_collects_ap_state_and_preserves_sentinel", func(t *gotesting.T) {
		t.Cleanup(func() { context.DeadlineExceeded = origDeadline })
		h := newTestHelper(t, 2050*time.Millisecond)

		err := h.WaitDUTConnectDuringBootFromUSB(t.Context(), true)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("WaitDUTConnectDuringBootFromUSB(true) err = %v; errors.Is(DeadlineExceeded) = false, want true", err)
		}
		if !strings.Contains(err.Error(), "ccdstate") {
			t.Errorf("WaitDUTConnectDuringBootFromUSB(true) timeout err = %v; want GetAPState diagnostic appended", err)
		}
		if context.DeadlineExceeded != origDeadline {
			t.Fatalf("global context.DeadlineExceeded mutated to %q", context.DeadlineExceeded)
		}
	})

	t.Run("expBoot_false_non_deadline_error_fails_and_preserves_sentinel", func(t *gotesting.T) {
		t.Cleanup(func() { context.DeadlineExceeded = origDeadline })
		h := newTestHelper(t, 100*time.Millisecond)

		err := h.WaitDUTConnectDuringBootFromUSB(t.Context(), false)
		if err == nil {
			t.Fatal("WaitDUTConnectDuringBootFromUSB(false) = nil on non-deadline error, want error")
		}
		if errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("WaitDUTConnectDuringBootFromUSB(false) err = %v unexpectedly matches DeadlineExceeded", err)
		}
		if context.DeadlineExceeded != origDeadline || context.DeadlineExceeded.Error() != "context deadline exceeded" {
			t.Fatalf("global context.DeadlineExceeded mutated to %q", context.DeadlineExceeded)
		}
	})

	t.Run("expBoot_false_timeout_succeeds_and_preserves_sentinel", func(t *gotesting.T) {
		t.Cleanup(func() { context.DeadlineExceeded = origDeadline })
		h := newTestHelper(t, 2050*time.Millisecond)

		if err := h.WaitDUTConnectDuringBootFromUSB(t.Context(), false); err != nil {
			t.Fatalf("WaitDUTConnectDuringBootFromUSB(false) = %v, want nil on expected timeout", err)
		}
		if context.DeadlineExceeded != origDeadline {
			t.Fatalf("global context.DeadlineExceeded mutated to %q", context.DeadlineExceeded)
		}
	})

	t.Run("expBoot_false_parent_canceled_fails", func(t *gotesting.T) {
		t.Cleanup(func() { context.DeadlineExceeded = origDeadline })
		h := newTestHelper(t, 5*time.Second)

		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(30*time.Millisecond, cancel)
		err := h.WaitDUTConnectDuringBootFromUSB(ctx, false)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("WaitDUTConnectDuringBootFromUSB(false) err = %v; errors.Is(Canceled) = false, want true", err)
		}
		if context.DeadlineExceeded != origDeadline {
			t.Fatalf("global context.DeadlineExceeded mutated to %q", context.DeadlineExceeded)
		}
	})
}

func TestWaitConnectPreservesContextError_b573687699(t *gotesting.T) {
	origRetryDelay := waitConnectRetryDelay
	waitConnectRetryDelay = 5 * time.Second
	t.Cleanup(func() {
		waitConnectRetryDelay = origRetryDelay
	})

	t.Run("deadline_exceeded_in_select", func(t *gotesting.T) {
		h := newUnreachableDUTHelper(t, map[string]string{})

		ctx, cancel := context.WithTimeout(t.Context(), 2050*time.Millisecond)
		defer cancel()
		err := h.WaitConnect(ctx)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("WaitConnect() err = %v; errors.Is(DeadlineExceeded) = false, want true", err)
		}
	})

	t.Run("context_canceled_in_select", func(t *gotesting.T) {
		h := newUnreachableDUTHelper(t, map[string]string{})

		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(30*time.Millisecond, cancel)
		err := h.WaitConnect(ctx)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("WaitConnect() err = %v; errors.Is(Canceled) = false, want true", err)
		}
		if errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("WaitConnect() err = %v unexpectedly matches DeadlineExceeded", err)
		}
	})
}

func TestWaitForPowerStatesPreservesContextError_b573687699(t *gotesting.T) {
	t.Run("poll_timeout_on_state_mismatch", func(t *gotesting.T) {
		fs := newFakeServod(map[string]string{
			string(servo.ECSystemPowerState): "S0",
		})
		defer fs.close()

		h := NewHelperWithoutDUT("", fs.spec(), "", "")
		defer h.CloseServo(context.Background())
		if err := h.RequireServo(t.Context()); err != nil {
			t.Fatalf("RequireServo failed: %v", err)
		}

		err := h.WaitForPowerStates(t.Context(), 10*time.Millisecond, 50*time.Millisecond, "G3")
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("WaitForPowerStates() err = %v; errors.Is(DeadlineExceeded) = false, want true", err)
		}
	})

	t.Run("servo_rpc_fault_not_tagged_as_deadline_exceeded", func(t *gotesting.T) {
		// Omit ec_system_powerstate so fakeServod returns an XML-RPC fault on get.
		fs := newFakeServod(map[string]string{})
		defer fs.close()

		h := NewHelperWithoutDUT("", fs.spec(), "", "")
		defer h.CloseServo(context.Background())
		if err := h.RequireServo(t.Context()); err != nil {
			t.Fatalf("RequireServo failed: %v", err)
		}

		err := h.WaitForPowerStates(t.Context(), 10*time.Millisecond, 50*time.Millisecond, "G3")
		if err == nil {
			t.Fatal("WaitForPowerStates() = nil on servo fault, want error")
		}
		if errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("WaitForPowerStates() err = %v unexpectedly matches DeadlineExceeded on servo RPC fault", err)
		}
	})

	t.Run("canceled_context", func(t *gotesting.T) {
		fs := newFakeServod(map[string]string{
			string(servo.ECSystemPowerState): "S0",
		})
		defer fs.close()

		h := NewHelperWithoutDUT("", fs.spec(), "", "")
		defer h.CloseServo(context.Background())
		if err := h.RequireServo(t.Context()); err != nil {
			t.Fatalf("RequireServo failed: %v", err)
		}

		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		err := h.WaitForPowerStates(ctx, 10*time.Millisecond, time.Second, "G3")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("WaitForPowerStates() err = %v; errors.Is(Canceled) = false, want true", err)
		}
		if errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("WaitForPowerStates() err = %v unexpectedly matches DeadlineExceeded", err)
		}
	})
}

func TestIsExpectedShutdownSSHErr_b573687699(t *gotesting.T) {
	origDeadline := context.DeadlineExceeded
	t.Cleanup(func() { context.DeadlineExceeded = origDeadline })

	cases := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "deadline_exceeded", err: context.DeadlineExceeded, want: true},
		{name: "wrapped_deadline", err: errors.Wrap(context.DeadlineExceeded, "ssh"), want: true},
		{name: "exit_missing", err: &ssh.ExitMissingError{}, want: true},
		{name: "wrapped_exit_missing", err: errors.Wrap(&ssh.ExitMissingError{}, "ssh"), want: true},
		{name: "canceled", err: context.Canceled, want: false},
		{name: "exit_error", err: &gossh.ExitError{}, want: false},
		{name: "other", err: errors.New("permission denied"), want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *gotesting.T) {
			if got := IsExpectedShutdownSSHErr(tc.err); got != tc.want {
				t.Errorf("IsExpectedShutdownSSHErr(%v) = %v, want %v", tc.err, got, tc.want)
			}
			if context.DeadlineExceeded != origDeadline {
				t.Fatalf("global context.DeadlineExceeded mutated to %q", context.DeadlineExceeded)
			}
		})
	}
}

func TestIsPowerOffTimeout_b573687699(t *gotesting.T) {
	cases := []struct {
		name      string
		parentErr error
		err       error
		want      bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "deadline_exceeded", err: errors.Wrap(context.DeadlineExceeded, "poll"), want: true},
		{name: "dut_still_reachable", err: errors.New("DUT still reachable after 3m0s"), want: true},
		{name: "parent_canceled", parentErr: context.Canceled, err: context.DeadlineExceeded, want: false},
		{name: "parent_deadline_exceeded", parentErr: context.DeadlineExceeded, err: context.DeadlineExceeded, want: false},
		{name: "unexpected_error", err: errors.New("servo rpc fault"), want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *gotesting.T) {
			ctx := t.Context()
			switch tc.parentErr {
			case context.Canceled:
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			case context.DeadlineExceeded:
				var cancel context.CancelFunc
				ctx, cancel = context.WithDeadline(ctx, time.Now().Add(-time.Second))
				defer cancel()
			}
			if got := isPowerOffTimeout(ctx, tc.err); got != tc.want {
				t.Errorf("isPowerOffTimeout(parentErr=%v, %v) = %v, want %v", tc.parentErr, tc.err, got, tc.want)
			}
		})
	}
}
