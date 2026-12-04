// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package servo

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"go.chromium.org/tast/core/errors"
)

type fakePDServod struct {
	mu                  sync.Mutex
	servoType           string
	deviceTypes         []string
	dutConnType         string // "type-c", "type-a", or "" (no servo_pd_role control)
	activeDUTController string
	adcHistory          []string
	pdRole              PDRoleValue
	servoNotReady       bool
	ccOff               bool
	ccOffCount          int
	ccOnCount           int
	failCcOff           bool
	failCcOn            bool
	pdVersion           TCPMVersion
	pdVersionWrong      bool
	portCount           int
	servoPort           int // -1 means no port drops when Servo CC is off
	activePorts         map[int]bool
	portOutputFn        func(port int, ccOff bool) string
	onECStateRead       func(port int, ccOff bool)

	ecCmdCount  int
	ecRegexp    string
	ecCmd       string
	servoRegexp string
	servoCmd    string
}

func (f *fakePDServod) devicesString() string {
	var items []string
	for _, dt := range f.deviceTypes {
		items = append(items, fmt.Sprintf(`{"type": %q}`, dt))
	}
	return "[" + strings.Join(items, ", ") + "]"
}

func (f *fakePDServod) defaultPortRole() string {
	if f.pdRole == PDRoleSnk {
		return "SRC"
	}
	return "SNK"
}

func (f *fakePDServod) ecOutput(cmd string) string {
	f.ecCmdCount++
	if cmd == "pd version" {
		if f.pdVersionWrong {
			return "\nWrong\n"
		}
		return fmt.Sprintf("\n%d\n", f.pdVersion)
	}
	var port int
	if _, err := fmt.Sscanf(cmd, "pd %d state", &port); err == nil {
		if port >= f.portCount {
			return "Parameter 1 invalid\n"
		}
		if f.onECStateRead != nil {
			f.onECStateRead(port, f.ccOff)
		}
		if f.portOutputFn != nil {
			return f.portOutputFn(port, f.ccOff)
		}
		role := f.defaultPortRole()
		active := f.activePorts[port] && !(f.ccOff && port == f.servoPort)
		if f.pdVersion == TCPMv1 {
			if active {
				return fmt.Sprintf("Port C%d CC1, Ena - Role: %s-DFP State: %s_READY, Flags: 0x4946\n", port, role, role)
			}
			return fmt.Sprintf("Port C%d CC0, Ena - Role: %s-DFP State: %s_DISCONNECTED, Flags: 0x0\n", port, role, role)
		}
		if active {
			return fmt.Sprintf("Port C%d CC1, Enable - Role: %s-DFP TC State: Attached.%s, Flags: 0x9012 PE State: PE_%s_Ready, Flags: 0x0201 SPR\n", port, role, role, role)
		}
		return fmt.Sprintf("Port C%d CC0, Enable - Role: %s-UFP TC State: Unattached.%s, Flags: 0x0000 PE State: , Flags: 0x0000\n", port, role, role)
	}
	if _, err := fmt.Sscanf(cmd, "pdc status %d", &port); err == nil {
		if port >= f.portCount {
			return "Invalid port\n"
		}
		if f.onECStateRead != nil {
			f.onECStateRead(port, f.ccOff)
		}
		if f.portOutputFn != nil {
			return f.portOutputFn(port, f.ccOff)
		}
		role := f.defaultPortRole()
		if f.activePorts[port] && !(f.ccOff && port == f.servoPort) {
			return fmt.Sprintf("C%d CC1, Enable - Role: %s-DFP PDC State: Attached.%s\n", port, role, role)
		}
		return fmt.Sprintf("C%d CC0, Enable - Role: %s-DFP PDC State: Unattached\n", port, role)
	}
	return ""
}

func (f *fakePDServod) servoOutput(cmd string) (string, error) {
	switch cmd {
	case "cc off":
		f.ccOff = true
		f.ccOffCount++
		if f.failCcOff {
			return "", errors.New("simulated cc off match timeout")
		}
		return "cc: off\n", nil
	case "cc on":
		f.ccOnCount++
		if f.failCcOn {
			return "", errors.New("simulated cc on failure")
		}
		f.ccOff = false
		return "cc: on\n", nil
	case "pd 1 state":
		if f.ccOff || f.servoNotReady {
			return "Port C1 CC0, Dis - Role: SNK-UFP State: SNK_DISCONNECTED, Flags: 0x0\n", nil
		}
		if f.pdRole == PDRoleSnk {
			return "Port C1 CC1, Ena - Role: SNK-UFP State: SNK_READY, Flags: 0x4946\n", nil
		}
		return "Port C1 CC1, Ena - Role: SRC-UFP State: SRC_READY, Flags: 0x4946\n", nil
	}
	return "", nil
}

func formatPythonMatches(patternList, raw string) (string, error) {
	parsed, err := ParseStringList(patternList)
	if err != nil || len(parsed) == 0 {
		return "[]", err
	}
	pat, ok := parsed[0].(string)
	if !ok {
		return "[]", errors.Errorf("non-string pattern %T", parsed[0])
	}
	re, err := regexp.Compile(pat)
	if err != nil {
		return "[]", err
	}
	idx := re.FindStringSubmatchIndex(raw)
	if idx == nil {
		return "", errors.Errorf("pattern %q did not match %q", pat, raw)
	}
	// Mirror pty_driver.py: match.group(*range(lastindex + 1)) where lastindex
	// is the highest-numbered capturing group that participated in the match.
	lastIdx := 0
	for g := 1; g < len(idx)/2; g++ {
		if idx[2*g] >= 0 {
			lastIdx = g
		}
	}
	escapePy := func(s string) string {
		s = strings.ReplaceAll(s, `\`, `\\`)
		s = strings.ReplaceAll(s, `'`, `\'`)
		s = strings.ReplaceAll(s, "\n", `\n`)
		s = strings.ReplaceAll(s, "\r", `\r`)
		return "'" + s + "'"
	}
	if lastIdx == 0 {
		return "[" + escapePy(raw[idx[0]:idx[1]]) + "]", nil
	}
	var parts []string
	for g := 0; g <= lastIdx; g++ {
		start, end := idx[2*g], idx[2*g+1]
		if start < 0 {
			parts = append(parts, "None")
		} else {
			parts = append(parts, escapePy(raw[start:end]))
		}
	}
	return "[(" + strings.Join(parts, ", ") + ")]", nil
}

func writeXMLString(w http.ResponseWriter, val string) {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(val))
	fmt.Fprintf(w, "<methodResponse><params><param><value><string>%s</string></value></param></params></methodResponse>", buf.String())
}

func writeXMLFault(w http.ResponseWriter, msg string) {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(msg))
	fmt.Fprintf(w, "<methodResponse><fault><value><struct><member><name>faultCode</name><value><int>1</int></value></member><member><name>faultString</name><value><string>%s</string></value></member></struct></value></fault></methodResponse>", buf.String())
}

func startFakePDServod(t *testing.T, fake *fakePDServod) *Servo {
	t.Helper()
	type xmlCall struct {
		MethodName string   `xml:"methodName"`
		Params     []string `xml:"params>param>value>string"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var call xmlCall
		_ = xml.Unmarshal(body, &call)
		w.Header().Set("Content-Type", "text/xml")
		fake.mu.Lock()
		defer fake.mu.Unlock()
		switch call.MethodName {
		case "echo":
			writeXMLString(w, "ECH0ING: "+call.Params[0])
		case "get_version":
			writeXMLString(w, fake.servoType)
		case "doc":
			if call.Params[0] == string(PDRole) && fake.dutConnType != "" {
				writeXMLString(w, "Power role for servo_v4")
				return
			}
			writeXMLFault(w, "No control named "+call.Params[0])
		case "get":
			switch call.Params[0] {
			case string(Type):
				writeXMLString(w, fake.servoType)
			case string(Devices):
				writeXMLString(w, fake.devicesString())
			case string(DUTConnectionType):
				writeXMLString(w, fake.dutConnType)
			case string(ActiveDUTController):
				writeXMLString(w, fake.activeDUTController)
			case string(ECUARTCmd):
				out, err := formatPythonMatches(fake.ecRegexp, fake.ecOutput(fake.ecCmd))
				if err != nil {
					writeXMLFault(w, err.Error())
					return
				}
				writeXMLString(w, out)
			case string(UARTCmd):
				raw, err := fake.servoOutput(fake.servoCmd)
				if err != nil {
					writeXMLFault(w, err.Error())
					return
				}
				out, err := formatPythonMatches(fake.servoRegexp, raw)
				if err != nil {
					writeXMLFault(w, err.Error())
					return
				}
				writeXMLString(w, out)
			default:
				writeXMLString(w, "")
			}
		case "set":
			switch call.Params[0] {
			case string(ECUARTRegexp):
				fake.ecRegexp = call.Params[1]
			case string(ECUARTCmd):
				if strings.HasPrefix(call.Params[1], "chan ") && fake.ecRegexp != "" && fake.ecRegexp != "None" {
					writeXMLFault(w, fmt.Sprintf("EC command %q sent while ec_uart_regexp=%q", call.Params[1], fake.ecRegexp))
					return
				}
				fake.ecCmd = call.Params[1]
			case string(UARTRegexp):
				fake.servoRegexp = call.Params[1]
			case string(UARTCmd):
				fake.servoCmd = call.Params[1]
			case string(ActiveDUTController):
				if call.Params[1] == "neither" {
					writeXMLFault(w, "Invalid active_dut_controller: neither")
					return
				}
				fake.activeDUTController = call.Params[1]
				fake.adcHistory = append(fake.adcHistory, call.Params[1])
			}
			fmt.Fprint(w, "<methodResponse><params><param><value><boolean>1</boolean></value></param></params></methodResponse>")
		}
	}))
	t.Cleanup(srv.Close)

	host, portStr, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}
	svo, err := New(t.Context(), host, port)
	if err != nil {
		t.Fatalf("servo.New failed: %v", err)
	}
	t.Cleanup(func() { svo.Close(context.Background()) })
	return svo
}

func TestRequireDUTPDInfo_SingleActivePortSkipsCCOffAndCaches(t *testing.T) {
	fake := &fakePDServod{
		servoType:   "servo_v4p1_with_c2d2",
		deviceTypes: []string{"servo_v4p1", "c2d2"},
		dutConnType: string(DUTConnTypeC),
		pdRole:      PDRoleSrc,
		pdVersion:   TCPMv2,
		portCount:   2,
		servoPort:   0,
		activePorts: map[int]bool{0: true},
	}
	svo := startFakePDServod(t, fake)

	if err := svo.RequireDUTPDInfo(t.Context()); err != nil {
		t.Fatalf("RequireDUTPDInfo failed: %v", err)
	}
	if got := svo.DUTPDPort(); got != 0 {
		t.Fatalf("DUTPDPort() = %d, want 0", got)
	}
	if got := svo.DUTPDPortCount(); got != 2 {
		t.Fatalf("DUTPDPortCount() = %d, want 2", got)
	}
	if fake.ccOffCount != 0 {
		t.Fatalf("ccOffCount = %d, want 0 for single active port", fake.ccOffCount)
	}

	callsAfterFirst := fake.ecCmdCount
	if err := svo.RequireDUTPDInfo(t.Context()); err != nil {
		t.Fatalf("second RequireDUTPDInfo failed: %v", err)
	}
	if fake.ecCmdCount != callsAfterFirst {
		t.Fatalf("second RequireDUTPDInfo issued %d extra EC commands; expected cache hit", fake.ecCmdCount-callsAfterFirst)
	}
}

func TestRequireDUTPDInfo_ComplementaryPowerRoleSkipsCCOff(t *testing.T) {
	for _, tc := range []struct {
		name         string
		pdVersion    TCPMVersion
		portCount    int
		servoPort    int
		portOutputFn func(port int, ccOff bool) string
	}{
		{
			name:      "pd_sink_peripheral_on_second_port_ccd_only",
			pdVersion: TCPMv2,
			portCount: 2,
			servoPort: 0,
			portOutputFn: func(port int, _ bool) string {
				if port == 0 {
					return "Port C0 CC1, Enable - Role: SNK-DFP TC State: Attached.SNK, Flags: 0x9012 PE State: PE_SNK_Ready, Flags: 0x0201 SPR\n"
				}
				return "Port C1 CC1, Enable - Role: SRC-DFP TC State: Attached.SRC, Flags: 0x9012 PE State: PE_SRC_Ready, Flags: 0x0201 SPR\n"
			},
		},
		{
			name:      "non_pd_usb_sink_on_second_port_pdc_ccd_only",
			pdVersion: PDC,
			portCount: 2,
			servoPort: 0,
			portOutputFn: func(port int, _ bool) string {
				if port == 0 {
					return "C0 CC1, Enable - Role: SNK-DFP PDC State: Attached.SNK\n"
				}
				return "C1 CC1, Enable - Role: SRC-DFP PDC State: TypeCSrcAttached\n"
			},
		},
		{
			name:      "four_port_banshee_with_c_to_a_and_c_to_hdmi_ccd_only",
			pdVersion: TCPMv2,
			portCount: 4,
			servoPort: 3,
			portOutputFn: func(port int, _ bool) string {
				switch port {
				case 0:
					return "Port C0 CC1, Disable - Role: SNK-UFP TC State: LowPowerMode, Flags: 0x0010 PE State: , Flags: 0x8400000\r\n"
				case 1:
					return "Port C1 CC2, Enable - Role: SRC-DFP-VC TC State: Attached.SRC, Flags: 0x0001 PE State: PE_SRC_Disabled, Flags: 0x1000000\r\n"
				case 2:
					return "Port C2 CC2, Enable - Role: SRC-DFP-VC TC State: Attached.SRC, Flags: 0x9001 PE State: PE_SRC_Ready, Flags: 0x8211\r\n"
				default:
					return "Port C3 CC3, Enable - Role: SNK-DFP TC State: Attached.SNK, Flags: 0x9002 PE State: PE_SNK_Ready, Flags: 0x0201\r\n"
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakePDServod{
				servoType:    "servo_v4p1_with_ccd_cr50",
				deviceTypes:  []string{"servo_v4p1", "ccd_cr50"},
				dutConnType:  string(DUTConnTypeC),
				pdRole:       PDRoleSrc,
				pdVersion:    tc.pdVersion,
				portCount:    tc.portCount,
				servoPort:    tc.servoPort,
				portOutputFn: tc.portOutputFn,
			}
			svo := startFakePDServod(t, fake)

			if err := svo.RequireDUTPDInfo(t.Context()); err != nil {
				t.Fatalf("RequireDUTPDInfo failed: %v", err)
			}
			if got := svo.DUTPDPort(); got != tc.servoPort {
				t.Fatalf("DUTPDPort() = %d, want %d", got, tc.servoPort)
			}
			if got := svo.DUTPDPortCount(); got != tc.portCount {
				t.Fatalf("DUTPDPortCount() = %d, want %d", got, tc.portCount)
			}
			if fake.ccOffCount != 0 {
				t.Fatalf("ccOffCount = %d, want 0 when complementary power role uniquely identifies Servo port", fake.ccOffCount)
			}
		})
	}
}

func TestRequireDUTPDInfo_TransitionalServoPortNotMisidentifiedAsCharger(t *testing.T) {
	t.Run("servo_not_ready_returns_retryable_error", func(t *testing.T) {
		fake := &fakePDServod{
			servoType:     "servo_v4p1_with_c2d2",
			deviceTypes:   []string{"servo_v4p1", "c2d2"},
			dutConnType:   string(DUTConnTypeC),
			pdRole:        PDRoleSrc,
			servoNotReady: true,
			pdVersion:     TCPMv2,
			portCount:     2,
			servoPort:     0,
			portOutputFn: func(port int, _ bool) string {
				if port == 0 {
					// Servo port still attaching with stale SRC role.
					return "Port C0 CC1, Enable - Role: SRC-UFP TC State: AttachWait.SNK, Flags: 0x0000 PE State: , Flags: 0x0000\n"
				}
				// Steady 45W PD wall charger on port 1.
				return "Port C1 CC1, Enable - Role: SNK-DFP TC State: Attached.SNK, Flags: 0x9012 PE State: PE_SNK_Ready, Flags: 0x0201 SPR\n"
			},
		}
		svo := startFakePDServod(t, fake)

		if err := svo.RequireDUTPDInfo(t.Context()); err == nil {
			t.Fatal("RequireDUTPDInfo unexpectedly succeeded while Servo port was transitioning")
		}
		if svo.dutPDInfo != nil {
			t.Fatalf("dutPDInfo cached wrong port %d during transition", svo.dutPDInfo.activePort)
		}
		if fake.ccOffCount != 0 {
			t.Fatalf("ccOffCount = %d, want 0 when servo is not ready", fake.ccOffCount)
		}
	})

	t.Run("servo_ready_disambiguates_transitional_port_via_cc_off", func(t *testing.T) {
		var reattached bool
		fake := &fakePDServod{
			servoType:   "servo_v4p1_with_c2d2",
			deviceTypes: []string{"servo_v4p1", "c2d2"},
			dutConnType: string(DUTConnTypeC),
			pdRole:      PDRoleSrc,
			pdVersion:   TCPMv2,
			portCount:   2,
			servoPort:   0,
			portOutputFn: func(port int, ccOff bool) string {
				if port == 0 {
					if ccOff {
						reattached = true
						return "Port C0 CC0, Enable - Role: SNK-UFP TC State: Unattached.SNK, Flags: 0x0000 PE State: , Flags: 0x0000\n"
					}
					if reattached {
						return "Port C0 CC1, Enable - Role: SNK-DFP TC State: Attached.SNK, Flags: 0x9012 PE State: PE_SNK_Ready, Flags: 0x0201 SPR\n"
					}
					// Initially still in AttachWait.SNK with stale SRC role.
					return "Port C0 CC1, Enable - Role: SRC-UFP TC State: AttachWait.SNK, Flags: 0x0000 PE State: , Flags: 0x0000\n"
				}
				return "Port C1 CC1, Enable - Role: SNK-DFP TC State: Attached.SNK, Flags: 0x9012 PE State: PE_SNK_Ready, Flags: 0x0201 SPR\n"
			},
		}
		svo := startFakePDServod(t, fake)

		if err := svo.RequireDUTPDInfo(t.Context()); err != nil {
			t.Fatalf("RequireDUTPDInfo failed: %v", err)
		}
		if got := svo.DUTPDPort(); got != 0 {
			t.Fatalf("DUTPDPort() = %d, want 0 (Servo), not 1 (charger)", got)
		}
		if fake.ccOffCount != 1 || fake.ccOnCount != 1 {
			t.Fatalf("ccOffCount=%d ccOnCount=%d, want 1/1", fake.ccOffCount, fake.ccOnCount)
		}
	})
}

func TestRequireDUTPDInfo_MultiPortDisambiguatesServoPort(t *testing.T) {
	for _, tc := range []struct {
		name           string
		servoType      string
		deviceTypes    []string
		initialADC     string
		wantADCHistory []string
		pdVersion      TCPMVersion
		pdVersionWrong bool
		pdRole         PDRoleValue
		portCount      int
		servoPort      int
		portOutputFn   func(port int, ccOff bool) string
	}{
		{
			name:        "tcpmv2_servo_on_c0_charger_on_c1_ignores_non_unattached_vdm",
			servoType:   "servo_v4p1_with_c2d2",
			deviceTypes: []string{"servo_v4p1", "c2d2"},
			pdVersion:   TCPMv2,
			pdRole:      PDRoleSrc,
			servoPort:   0,
			portOutputFn: func(port int, ccOff bool) string {
				if port == 0 && ccOff {
					return "Port C0 CC0, Enable - Role: SNK-UFP TC State: Unattached.SNK, Flags: 0x0000 PE State: , Flags: 0x0000\n"
				}
				if port == 1 && ccOff {
					// Charger port briefly busy in a VDM state, still attached.
					return "Port C1 CC1, Enable - Role: SNK-DFP TC State: Attached.SNK, Flags: 0x9012 PE State: PE_VDM_Identity_Request, Flags: 0x0201 SPR\n"
				}
				return fmt.Sprintf("Port C%d CC1, Enable - Role: SNK-DFP TC State: Attached.SNK, Flags: 0x9012 PE State: PE_SNK_Ready, Flags: 0x0201 SPR\n", port)
			},
		},
		{
			name:        "pdc_servo_on_c1_charger_on_c0",
			servoType:   "servo_v4p1_with_c2d2",
			deviceTypes: []string{"servo_v4p1", "c2d2"},
			pdVersion:   PDC,
			pdRole:      PDRoleSnk,
			servoPort:   1,
		},
		{
			name:           "tcpmv1_legacy_pd_version_wrong",
			servoType:      "servo_v4p1_with_c2d2",
			deviceTypes:    []string{"servo_v4p1", "c2d2"},
			pdVersion:      TCPMv1,
			pdVersionWrong: true,
			pdRole:         PDRoleSrc,
			servoPort:      1,
		},
		{
			name:           "dual_v4_switches_to_debug_header_and_restores_ccd",
			servoType:      "servo_v4p1_with_c2d2_and_ccd_cr50",
			deviceTypes:    []string{"servo_v4p1", "c2d2", "ccd_cr50"},
			initialADC:     "ccd_cr50",
			wantADCHistory: []string{"c2d2", "ccd_cr50"},
			pdVersion:      TCPMv2,
			pdRole:         PDRoleSrc,
			servoPort:      0,
		},
		{
			name:           "dual_v4_neither_active_dut_controller_not_restored",
			servoType:      "servo_v4p1_with_c2d2_and_ccd_cr50",
			deviceTypes:    []string{"servo_v4p1", "c2d2", "ccd_cr50"},
			initialADC:     "neither",
			wantADCHistory: []string{"c2d2"},
			pdVersion:      TCPMv2,
			pdRole:         PDRoleSrc,
			servoPort:      0,
		},
		{
			name:        "four_port_banshee_servo_snk_with_c_to_a_and_c_to_hdmi",
			servoType:   "servo_v4p1_with_c2d2",
			deviceTypes: []string{"servo_v4p1", "c2d2"},
			pdVersion:   TCPMv2,
			pdRole:      PDRoleSnk,
			portCount:   4,
			servoPort:   3,
			portOutputFn: func(port int, ccOff bool) string {
				switch port {
				case 0:
					return "Port C0 CC1, Disable - Role: SNK-UFP TC State: LowPowerMode, Flags: 0x0010 PE State: , Flags: 0x8400000\r\n"
				case 1:
					return "Port C1 CC2, Enable - Role: SRC-DFP-VC TC State: Attached.SRC, Flags: 0x0001 PE State: PE_SRC_Disabled, Flags: 0x1000000\r\n"
				case 2:
					return "Port C2 CC2, Enable - Role: SRC-DFP-VC TC State: Attached.SRC, Flags: 0x9001 PE State: PE_SRC_Ready, Flags: 0x8211\r\n"
				default:
					if ccOff {
						return "Port C3 CC1, Disable - Role: SNK-UFP TC State: LowPowerMode, Flags: 0x0010 PE State: , Flags: 0x8400000\r\n"
					}
					return "Port C3 CC3, Enable - Role: SRC-DFP TC State: Attached.SRC, Flags: 0x9002 PE State: PE_SRC_Ready, Flags: 0x0201\r\n"
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			portCount := tc.portCount
			if portCount == 0 {
				portCount = 2
			}
			fake := &fakePDServod{
				servoType:           tc.servoType,
				deviceTypes:         tc.deviceTypes,
				dutConnType:         string(DUTConnTypeC),
				activeDUTController: tc.initialADC,
				pdRole:              tc.pdRole,
				pdVersion:           tc.pdVersion,
				pdVersionWrong:      tc.pdVersionWrong,
				portCount:           portCount,
				servoPort:           tc.servoPort,
				activePorts:         map[int]bool{0: true, 1: true},
				portOutputFn:        tc.portOutputFn,
			}
			svo := startFakePDServod(t, fake)

			if err := svo.RequireDUTPDInfo(t.Context()); err != nil {
				t.Fatalf("RequireDUTPDInfo failed: %v", err)
			}
			if got := svo.DUTPDPort(); got != tc.servoPort {
				t.Fatalf("DUTPDPort() = %d, want %d", got, tc.servoPort)
			}
			if got := svo.DUTPDPortCount(); got != portCount {
				t.Fatalf("DUTPDPortCount() = %d, want %d", got, portCount)
			}
			if fake.ccOffCount != 1 || fake.ccOnCount != 1 {
				t.Fatalf("ccOffCount=%d ccOnCount=%d, want 1/1", fake.ccOffCount, fake.ccOnCount)
			}
			if fake.ccOff {
				t.Fatal("servo CC left off after RequireDUTPDInfo")
			}
			if len(tc.wantADCHistory) > 0 {
				if strings.Join(fake.adcHistory, ",") != strings.Join(tc.wantADCHistory, ",") {
					t.Fatalf("active_dut_controller transitions = %v, want %v", fake.adcHistory, tc.wantADCHistory)
				}
				wantFinalADC := tc.wantADCHistory[len(tc.wantADCHistory)-1]
				if fake.activeDUTController != wantFinalADC {
					t.Fatalf("final active_dut_controller = %q, want %q", fake.activeDUTController, wantFinalADC)
				}
			}
		})
	}
}

func TestRequireDUTPDInfo_MultiPortRejectsCCDOnlyWithoutCCOff(t *testing.T) {
	fake := &fakePDServod{
		servoType:   "servo_v4p1_with_ccd_cr50",
		deviceTypes: []string{"servo_v4p1", "ccd_cr50"},
		dutConnType: string(DUTConnTypeC),
		pdRole:      PDRoleSrc,
		pdVersion:   TCPMv2,
		portCount:   2,
		servoPort:   0,
		activePorts: map[int]bool{0: true, 1: true},
	}
	svo := startFakePDServod(t, fake)

	err := svo.RequireDUTPDInfo(t.Context())
	if err == nil {
		t.Fatal("RequireDUTPDInfo unexpectedly succeeded on CCD-only servo with 2 same-role ports")
	}
	if !strings.Contains(err.Error(), "not a PD tester") {
		t.Fatalf("unexpected error %q, want substring %q", err, "not a PD tester")
	}
	if fake.ccOffCount != 0 {
		t.Fatalf("ccOffCount = %d, want 0 on CCD-only servo", fake.ccOffCount)
	}
	if svo.dutPDInfo != nil {
		t.Fatal("dutPDInfo cached after failure")
	}
}

func TestRequireDUTPDInfo_MultiPortRejectsTypeAWithoutCCOff(t *testing.T) {
	fake := &fakePDServod{
		servoType:   "servo_v4_with_servo_micro",
		deviceTypes: []string{"servo_v4", "servo_micro"},
		dutConnType: string(DUTConnTypeA),
		pdRole:      PDRoleSrc,
		pdVersion:   TCPMv2,
		portCount:   2,
		servoPort:   0,
		activePorts: map[int]bool{0: true, 1: true},
	}
	svo := startFakePDServod(t, fake)

	err := svo.RequireDUTPDInfo(t.Context())
	if err == nil {
		t.Fatal("RequireDUTPDInfo unexpectedly succeeded on Type-A servo with 2 active ports")
	}
	if !strings.Contains(err.Error(), "not connected via USB-C") {
		t.Fatalf("unexpected error %q, want substring %q", err, "not connected via USB-C")
	}
	if fake.ccOffCount != 0 {
		t.Fatalf("ccOffCount = %d, want 0 on Type-A servo", fake.ccOffCount)
	}
	if svo.dutPDInfo != nil {
		t.Fatal("dutPDInfo cached after failure")
	}
}

func TestRequireDUTPDInfo_MultiPortTransientMultipleDropsRetries(t *testing.T) {
	ccOffPolls := 0
	fake := &fakePDServod{
		servoType:   "servo_v4p1_with_c2d2",
		deviceTypes: []string{"servo_v4p1", "c2d2"},
		dutConnType: string(DUTConnTypeC),
		pdRole:      PDRoleSrc,
		pdVersion:   TCPMv2,
		portCount:   2,
		servoPort:   0,
		portOutputFn: func(port int, ccOff bool) string {
			if ccOff {
				if port == 0 {
					ccOffPolls++
					return "Port C0 CC0, Enable - Role: SNK-UFP TC State: Unattached.SNK, Flags: 0x0000 PE State: , Flags: 0x0000\n"
				}
				// Port 1 transiently unattached on the first poll, then back to ready.
				if ccOffPolls == 1 {
					return "Port C1 CC0, Enable - Role: SNK-UFP TC State: Unattached.SNK, Flags: 0x0000 PE State: , Flags: 0x0000\n"
				}
			}
			return fmt.Sprintf("Port C%d CC1, Enable - Role: SNK-DFP TC State: Attached.SNK, Flags: 0x9012 PE State: PE_SNK_Ready, Flags: 0x0201 SPR\n", port)
		},
	}
	svo := startFakePDServod(t, fake)

	if err := svo.RequireDUTPDInfo(t.Context()); err != nil {
		t.Fatalf("RequireDUTPDInfo failed after transient double drop: %v", err)
	}
	if got := svo.DUTPDPort(); got != 0 {
		t.Fatalf("DUTPDPort() = %d, want 0", got)
	}
	if ccOffPolls < 2 {
		t.Fatalf("expected retry after multiple ports dropped; got %d poll(s)", ccOffPolls)
	}
}

func TestRequireDUTPDInfo_MultiPortRestoresCCOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	fake := &fakePDServod{
		servoType:   "servo_v4p1_with_c2d2",
		deviceTypes: []string{"servo_v4p1", "c2d2"},
		dutConnType: string(DUTConnTypeC),
		pdRole:      PDRoleSrc,
		pdVersion:   TCPMv2,
		portCount:   2,
		servoPort:   -1, // Neither port disconnects on cc off.
		activePorts: map[int]bool{0: true, 1: true},
		onECStateRead: func(port int, ccOff bool) {
			if ccOff {
				cancel()
			}
		},
	}
	svo := startFakePDServod(t, fake)

	err := svo.RequireDUTPDInfo(ctx)
	if err == nil {
		t.Fatal("RequireDUTPDInfo unexpectedly succeeded after context cancellation")
	}
	if fake.ccOffCount != 1 || fake.ccOnCount != 1 {
		t.Fatalf("ccOffCount=%d ccOnCount=%d, want 1/1", fake.ccOffCount, fake.ccOnCount)
	}
	if fake.ccOff {
		t.Fatal("servo CC left off after cancellation")
	}
	if svo.dutPDInfo != nil {
		t.Fatal("dutPDInfo cached after failure")
	}
}

func TestRequireDUTPDInfo_MultiPortRestoreFailurePreventsCaching(t *testing.T) {
	fake := &fakePDServod{
		servoType:   "servo_v4p1_with_c2d2",
		deviceTypes: []string{"servo_v4p1", "c2d2"},
		dutConnType: string(DUTConnTypeC),
		pdRole:      PDRoleSrc,
		failCcOn:    true,
		pdVersion:   TCPMv2,
		portCount:   2,
		servoPort:   0,
		activePorts: map[int]bool{0: true, 1: true},
	}
	svo := startFakePDServod(t, fake)

	err := svo.RequireDUTPDInfo(t.Context())
	if err == nil {
		t.Fatal("RequireDUTPDInfo unexpectedly succeeded when ServoCcOn restore failed")
	}
	if !strings.Contains(err.Error(), "turning on servo CC") {
		t.Fatalf("unexpected error %q, want substring %q", err, "turning on servo CC")
	}
	if fake.ccOffCount != 1 || fake.ccOnCount != 1 {
		t.Fatalf("ccOffCount=%d ccOnCount=%d, want 1/1", fake.ccOffCount, fake.ccOnCount)
	}
	if svo.dutPDInfo != nil {
		t.Fatal("dutPDInfo cached despite restore failure")
	}
}

func TestRequireDUTPDInfo_MultiPortRestoresCCOnCcOffError(t *testing.T) {
	fake := &fakePDServod{
		servoType:   "servo_v4p1_with_c2d2",
		deviceTypes: []string{"servo_v4p1", "c2d2"},
		dutConnType: string(DUTConnTypeC),
		pdRole:      PDRoleSrc,
		failCcOff:   true,
		pdVersion:   TCPMv2,
		portCount:   2,
		servoPort:   0,
		activePorts: map[int]bool{0: true, 1: true},
	}
	svo := startFakePDServod(t, fake)

	err := svo.RequireDUTPDInfo(t.Context())
	if err == nil {
		t.Fatal("RequireDUTPDInfo unexpectedly succeeded when ServoCcOff failed")
	}
	if !strings.Contains(err.Error(), "turning off servo CC") {
		t.Fatalf("unexpected error %q, want substring %q", err, "turning off servo CC")
	}
	if fake.ccOffCount != 1 || fake.ccOnCount != 1 {
		t.Fatalf("ccOffCount=%d ccOnCount=%d, want 1/1", fake.ccOffCount, fake.ccOnCount)
	}
	if fake.ccOff {
		t.Fatal("servo CC left off after ServoCcOff error")
	}
	if svo.dutPDInfo != nil {
		t.Fatal("dutPDInfo cached after ServoCcOff error")
	}
}
