package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sharedCasesPath is the file shared with branch-suggestion and release-bot.yaml.
var sharedCasesPath = filepath.Join("..", "..", "..", "testdata", "ticket-detection-cases.json")

type ticketDetectionCase struct {
	Input          string  `json:"input"`
	Expected       *string `json:"expected"`
	NonDeliveryKey bool    `json:"nonDeliveryKey"`
	Note           string  `json:"note"`
}

func loadTicketDetectionCases(t *testing.T) []ticketDetectionCase {
	t.Helper()
	data, err := os.ReadFile(sharedCasesPath)
	if err != nil {
		t.Fatalf("read %s: %v", sharedCasesPath, err)
	}
	var file struct {
		Cases []ticketDetectionCase `json:"cases"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("parse %s: %v", sharedCasesPath, err)
	}
	if len(file.Cases) == 0 {
		t.Fatalf("%s has no cases", sharedCasesPath)
	}
	return file.Cases
}

func TestFindIssueIDSharedCases(t *testing.T) {
	for _, tc := range loadTicketDetectionCases(t) {
		t.Run(tc.Input, func(t *testing.T) {
			got, err := findIssueID(tc.Input)
			if tc.Expected == nil {
				if err == nil {
					t.Errorf("findIssueID(%q) = %q, want no ticket (%s)", tc.Input, got, tc.Note)
				}
				return
			}
			if err != nil || got != *tc.Expected {
				t.Errorf("findIssueID(%q) = %q, %v; want %q (%s)", tc.Input, got, err, *tc.Expected, tc.Note)
			}
		})
	}
}

func TestHasCVEBoardKeySharedCases(t *testing.T) {
	for _, tc := range loadTicketDetectionCases(t) {
		t.Run(tc.Input, func(t *testing.T) {
			if got := hasCVEBoardKey(tc.Input); got != tc.NonDeliveryKey {
				t.Errorf("hasCVEBoardKey(%q) = %v, want %v (%s)", tc.Input, got, tc.NonDeliveryKey, tc.Note)
			}
		})
	}
}

func TestFindIssueIDCaseInsensitive(t *testing.T) {
	tests := []struct{ input, want string }{
		{"merge/release-5.13/9f3c2ab/tt-12345", "TT-12345"},
		{"cve-123/tt-12345-bump", "TT-12345"},
		{"Release-5.8/TT-1", "TT-1"},
	}
	for _, tt := range tests {
		got, err := findIssueID(tt.input)
		if err != nil || got != tt.want {
			t.Errorf("findIssueID(%q) = %q, %v; want %q", tt.input, got, err, tt.want)
		}
	}
	if hasCVEBoardKey("feature/cve-123-fix") != true {
		t.Errorf("hasCVEBoardKey should match lowercase CVE board keys")
	}
}

func TestNonDeliveryKeyWarningIsNeutral(t *testing.T) {
	for _, word := range []string{"CVE", "security", "Security", "vulnerab"} {
		if containsFold(nonDeliveryKeyWarning, word) {
			t.Errorf("warning must not mention %q: public repositories show it", word)
		}
	}
}

func containsFold(s, sub string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}
