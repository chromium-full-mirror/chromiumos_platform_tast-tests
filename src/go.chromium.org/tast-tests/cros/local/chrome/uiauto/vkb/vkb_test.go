// Copyright 2026 The ChromiumOS Authors
// Use of this source code is governed by a BSD-style license that can be
// found in the LICENSE file.

package vkb

import (
	"strings"
	"testing"
)

func TestSuggestionFinderJSRegex(t *testing.T) {
	tests := []struct {
		name          string
		candidateText string
		ignoringCase  bool
		wantRegex     string
	}{
		{
			name:          "case insensitive simple word",
			candidateText: "hello",
			ignoringCase:  true,
			wantRegex:     `/^(word suggestion )?hello$/i`,
		},
		{
			name:          "case sensitive simple word",
			candidateText: "你好",
			ignoringCase:  false,
			wantRegex:     `/^(word suggestion )?你好$/`,
		},
		{
			name:          "escapes regex metacharacters",
			candidateText: "c++?",
			ignoringCase:  true,
			wantRegex:     `/^(word suggestion )?c\+\+\?$/i`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			finder := suggestionFinder(tc.candidateText, tc.ignoringCase)
			query, err := finder.GenerateQuery()
			if err != nil {
				t.Fatalf("GenerateQuery() failed: %v", err)
			}
			if strings.Contains(query, "(?i)") {
				t.Errorf("GenerateQuery() produced invalid JS inline (?i) group: %s", query)
			}
			if !strings.Contains(query, tc.wantRegex) {
				t.Errorf("GenerateQuery() = %s; want substring %s", query, tc.wantRegex)
			}
		})
	}
}
