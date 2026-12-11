package main

import (
	"encoding/json"
	"errors"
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

// A PR whose only key is a CVE board key passes in soft mode: validateBranchAndTitle returns
// errOnlyNonDeliveryKey, and run() then skips Jira, so the ticket is never read or linked.
func TestValidateBranchAndTitleNonDeliveryOnly(t *testing.T) {
	tests := []struct {
		name, branch, title string
		want                string
		wantSoft, wantErr   bool
	}{
		{"CVE board key only", "fix/cve-123-bump-lib", "CVE-123: Bump lib", "", true, true},
		{"release-bot backport of a CVE-only PR", "merge/release-5.16/9f3c2ab", "Merging to release-5.16: CVE-123 bump lib", "", true, true},
		{"delivery ticket plus CVE board key", "fix/cve-123-bump-lib", "TT-12345: Bump lib", "TT-12345", false, false},
		{"CVE identifier only still fails", "feature-branch", "Bump lib (CVE-2026-12345)", "", false, true},
		{"no key still fails", "feature-branch", "Add new feature", "", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := validateBranchAndTitle(&Config{PR: PRConfig{Title: tt.title}}, tt.branch)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if errors.Is(err, errOnlyNonDeliveryKey) != tt.wantSoft {
				t.Errorf("soft mode = %v, want %v (err %v)", errors.Is(err, errOnlyNonDeliveryKey), tt.wantSoft, err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
