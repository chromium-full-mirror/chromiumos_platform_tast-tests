// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package cellular

import (
	"testing"
)

func TestInitializeCarrierAPNsOrder(t *testing.T) {
	carrierAPNs := initializeCarrierAPNs()
	for carrier, apns := range carrierAPNs {
		seenNonAttach := make(map[string]bool)
		for i, entry := range apns {
			name, ok := entry.APNInfo[apn].(string)
			if !ok || name == "" {
				t.Errorf("carrier %v entry %d has missing or empty APN name", carrier, i)
				continue
			}
			if entry.IsAttachAPN() {
				if seenNonAttach[name] {
					t.Errorf("carrier %v APN %q has an attach entry at index %d after a non-attach entry", carrier, name, i)
				}
			} else {
				seenNonAttach[name] = true
			}
		}
	}
}

func TestOrderAPNsAttachFirstPerName(t *testing.T) {
	input := []KnownAPN{
		{
			APNInfo:  map[string]interface{}{apn: "apn1", source: "ui"},
			APNTypes: []string{typeDefault},
		},
		{
			APNInfo:  map[string]interface{}{apn: "apn2", ipType: ipv4v6, source: "ui"},
			APNTypes: []string{typeDefault, typeIA},
		},
		{
			APNInfo:  map[string]interface{}{apn: "apn1", ipType: ipv4v6, source: "ui"},
			APNTypes: []string{typeDefault, typeIA},
		},
	}

	ordered := orderAPNsAttachFirstPerName(input)
	if len(ordered) != 3 {
		t.Fatalf("orderAPNsAttachFirstPerName returned %d entries; want 3", len(ordered))
	}
	if !ordered[0].IsAttachAPN() || ordered[0].APNInfo[apn] != "apn1" {
		t.Errorf("ordered[0] = (%v, attach=%v); want (apn1, attach=true)", ordered[0].APNInfo[apn], ordered[0].IsAttachAPN())
	}
	if !ordered[1].IsAttachAPN() || ordered[1].APNInfo[apn] != "apn2" {
		t.Errorf("ordered[1] = (%v, attach=%v); want (apn2, attach=true)", ordered[1].APNInfo[apn], ordered[1].IsAttachAPN())
	}
	if ordered[2].IsAttachAPN() || ordered[2].APNInfo[apn] != "apn1" {
		t.Errorf("ordered[2] = (%v, attach=%v); want (apn1, attach=false)", ordered[2].APNInfo[apn], ordered[2].IsAttachAPN())
	}
}
