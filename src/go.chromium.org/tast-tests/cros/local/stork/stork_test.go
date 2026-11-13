// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package stork

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func parseStorkRequestData(t *testing.T, opts requestOptions, raw string) RequestData {
	t.Helper()
	if strings.Contains(raw, "\"") {
		t.Fatalf("generateStorkRequestDataWithOptions(%+v) = %q, want single-quoted JSON without double quotes", opts, raw)
	}
	var req RequestData
	if err := json.Unmarshal([]byte(strings.ReplaceAll(raw, "'", "\"")), &req); err != nil {
		t.Fatalf("generateStorkRequestDataWithOptions(%+v) returned unparseable JSON %q: %v", opts, raw, err)
	}
	if len(req.GtsTestProfileList) != 1 {
		t.Fatalf("generateStorkRequestDataWithOptions(%+v) produced %d profiles, want 1", opts, len(req.GtsTestProfileList))
	}
	return req
}

func TestGenerateStorkRequestDataWithOptions(t *testing.T) {
	// nil policyRules must serialize as [] (not null).
	nilRulesOpts := requestOptions{
		eid:                         "eid123",
		numProfiles:                 1,
		maxConfirmationCodeAttempts: 1,
		profileClass:                ProfileClassOperational,
	}
	got, err := generateStorkRequestDataWithOptions(nilRulesOpts)
	if err != nil {
		t.Fatalf("generateStorkRequestDataWithOptions(%+v) returned unexpected error: %v", nilRulesOpts, err)
	}
	req := parseStorkRequestData(t, nilRulesOpts, got)
	profile := req.GtsTestProfileList[0]
	if profile.ProfilePolicyRules == nil || len(profile.ProfilePolicyRules) != 0 {
		t.Errorf("generateStorkRequestDataWithOptions(%+v) ProfilePolicyRules = %#v, want non-nil empty slice", nilRulesOpts, profile.ProfilePolicyRules)
	}
	if profile.ProfileClass != ProfileClassOperational {
		t.Errorf("generateStorkRequestDataWithOptions(%+v) ProfileClass = %q, want %q", nilRulesOpts, profile.ProfileClass, ProfileClassOperational)
	}

	// Non-empty PPR rules and custom ProfileClass.
	wantRules := []string{PolicyRuleDoNotDisable, PolicyRuleDoNotDelete}
	pprOpts := requestOptions{
		numProfiles:                 1,
		confirmationCode:            "0909",
		maxConfirmationCodeAttempts: 2,
		profileClass:                ProfileClassTest,
		policyRules:                 wantRules,
	}
	got, err = generateStorkRequestDataWithOptions(pprOpts)
	if err != nil {
		t.Fatalf("generateStorkRequestDataWithOptions(%+v) returned unexpected error: %v", pprOpts, err)
	}
	req = parseStorkRequestData(t, pprOpts, got)
	profile = req.GtsTestProfileList[0]
	if profile.ProfileClass != ProfileClassTest {
		t.Errorf("generateStorkRequestDataWithOptions(%+v) ProfileClass = %q, want %q", pprOpts, profile.ProfileClass, ProfileClassTest)
	}
	if !reflect.DeepEqual(profile.ProfilePolicyRules, wantRules) {
		t.Errorf("generateStorkRequestDataWithOptions(%+v) ProfilePolicyRules = %v, want %v", pprOpts, profile.ProfilePolicyRules, wantRules)
	}

	// Empty profileClass and empty rule entries must be rejected.
	emptyClassOpts := requestOptions{
		numProfiles:                 1,
		maxConfirmationCodeAttempts: 1,
	}
	if got, err := generateStorkRequestDataWithOptions(emptyClassOpts); err == nil {
		t.Errorf("generateStorkRequestDataWithOptions(%+v) = (%q, nil), want non-nil error for empty profileClass", emptyClassOpts, got)
	}
	emptyRuleOpts := requestOptions{
		numProfiles:                 1,
		maxConfirmationCodeAttempts: 1,
		profileClass:                ProfileClassOperational,
		policyRules:                 []string{PolicyRuleDoNotDisable, ""},
	}
	if got, err := generateStorkRequestDataWithOptions(emptyRuleOpts); err == nil {
		t.Errorf("generateStorkRequestDataWithOptions(%+v) = (%q, nil), want non-nil error for empty policy rule entry", emptyRuleOpts, got)
	}
}
