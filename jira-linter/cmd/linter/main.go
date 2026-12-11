package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/andygrunwald/go-jira"
	"github.com/google/go-github/v74/github"
	"github.com/kelseyhightower/envconfig"
	"golang.org/x/oauth2"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

// defaultAcceptedStatuses defines the default JIRA statuses that are valid for active development
var defaultAcceptedStatuses = map[string]bool{
	"in dev":           true,
	"in code review":   true,
	"ready for dev":    true,
	"dod check":        true,
	"merge":            true,
	"in design review": true,
}

// loadConfig loads and validates all environment configuration
func loadConfig() (*Config, error) {
	var config Config
	if err := envconfig.Process("JL", &config); err != nil {
		return nil, fmt.Errorf("failed to load environment configuration: %w", err)
	}

	if strings.TrimSpace(config.Jira.BaseURL) == "" {
		return nil, fmt.Errorf("failed to validate Jira base URL, cannot be empty or whitespace")
	}

	if strings.TrimSpace(config.Jira.ReadAuth) == "" {
		return nil, fmt.Errorf("Jira read auth token is required for API authentication (JL_JIRA_READAUTH)")
	}

	if config.PR.Number <= 0 {
		return nil, fmt.Errorf("PR number must be a positive integer")
	}

	return &config, nil
}

func main() {
	if err := run(); err != nil {
		logError(err.Error())
		os.Exit(1)
	}
}

func run() error {
	log("Starting Jira to PR validation...")

	branchName := flag.String("branch", "", "The branch name")
	customStatuses := flag.String("statuses", "", "Comma-separated list of accepted JIRA statuses (empty to skip validation)")

	flag.Parse()

	if *branchName == "" {
		return fmt.Errorf("branch name is required")
	}

	config, err := loadConfig()
	if err != nil {
		return fmt.Errorf("configuration error: %w", err)
	}

	issueID, err := validateBranchAndTitle(config, *branchName)
	if errors.Is(err, errOnlyNonDeliveryKey) {
		// Soft mode: the warning was already logged. The key is not read from Jira and
		// nothing is added to the PR, so the tooling never links or shows that ticket.
		log("No delivery ticket found; skipping the Jira checks.")
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to validate branch and PR title rules: %w", err)
	}

	issue, err := getJiraIssue(config, issueID)
	if err != nil {
		return fmt.Errorf("failed to get Jira issue: %w", err)
	}

	err = updatePRDescription(config, issue)
	if err != nil {
		return fmt.Errorf("failed to update PR: %w", err)
	}

	// An unexpected ticket status is only reported as a warning and does not fail the check
	if err = validateJiraIssue(issue, *customStatuses, issueID); err != nil {
		logWarn("%s", err.Error())
	}

	log("Validation completed successfully")
	return nil
}

// isBranchWithoutTicketID checks if a branch name is a known pattern that doesn't contain a Jira ticket ID
func isBranchWithoutTicketID(branchName string) bool {
	// Gromit creates branches like: releng/master, releng/release-X.Y, etc.
	// Skip ticket extraction for these patterns
	ignoredPatterns := []string{
		"releng/",           // Releng branches (release management)
		"dependabot/",       // Dependabot-created branches
		"renovate/",         // Renovate-created branches
		"snyk-",             // Snyk-created branches
	}

	for _, pattern := range ignoredPatterns {
		if strings.HasPrefix(strings.ToLower(branchName), pattern) {
			return true
		}
	}
	return false
}

// errOnlyNonDeliveryKey is returned when the title or branch has no delivery ticket, only a
// key that never names one (a CVE board key). The check passes with a warning in that case.
var errOnlyNonDeliveryKey = errors.New("only a non-delivery Jira key found")

func validateBranchAndTitle(config *Config, branchName string) (string, error) {
	// Check if branch name is a known pattern that shouldn't be searched for ticket IDs
	branchHasNoTicket := isBranchWithoutTicketID(branchName)

	var issueIDInBranch string
	var branchErr error
	if !branchHasNoTicket {
		issueIDInBranch, branchErr = findIssueID(branchName)
	} else {
		branchErr = fmt.Errorf("branch name is a known pattern without ticket ID")
	}

	issueIDInTitle, titleErr := findIssueID(config.PR.Title)

	hasNonDeliveryKey := warnOnNonDeliveryKeys(config.PR.Title, branchName)

	switch {
	case branchErr == nil && titleErr == nil:
		// Found in both; use branch, warn if they differ
		if issueIDInTitle != issueIDInBranch {
			logWarn("PR title contains '%s' but branch has '%s' - using branch value", issueIDInTitle, issueIDInBranch)
		}
		return issueIDInBranch, nil

	case branchErr == nil:
		// Found only in branch
		return issueIDInBranch, nil

	case titleErr == nil:
		// Found only in PR title
		return issueIDInTitle, nil

	case hasNonDeliveryKey:
		// No delivery ticket, only a CVE board key: soft mode, see errOnlyNonDeliveryKey
		return "", errOnlyNonDeliveryKey

	default:
		// Found in neither
		return "", fmt.Errorf("neither branch name '%s' nor PR title '%s' contains a valid Jira ticket ID (e.g., ABC-123)", branchName, config.PR.Title)
	}
}

func getJiraClient(config *Config) (*jira.Client, error) {
	httpClient := &http.Client{
		Transport: &basicAuthTransport{
			ReadAuth: config.Jira.ReadAuth,
		},
	}

	client, err := jira.NewClient(httpClient, config.Jira.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("failed to create Jira client: %w", err)
	}

	return client, nil
}

type basicAuthTransport struct {
	ReadAuth string
}

func (t *basicAuthTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req.Header.Set("Authorization", "Basic "+t.ReadAuth)
	return http.DefaultTransport.RoundTrip(req)
}

// issueKeyRegex matches anything shaped like a Jira key (PROJECT-123), in any case.
var issueKeyRegex = regexp.MustCompile(`(?i)([A-Z]{1,10})-([0-9]{1,10})`)

// nonDeliveryProjects are prefixes that look like Jira keys but never name the delivery ticket:
//   - CVE: CVE board keys (CVE-123) and the first part of CVE identifiers (CVE-2026-12345).
//     PRs must reference the delivery ticket (e.g. TT-123), which is linked to the CVE ticket in Jira.
//   - RELEASE: release branch names such as release-5.13 in backport branches.
//
// Shared cases: testdata/ticket-detection-cases.json (also used by branch-suggestion and release-bot).
var nonDeliveryProjects = map[string]bool{
	"CVE":     true,
	"RELEASE": true,
}

// findIssueID returns the first Jira key in input that can be a delivery ticket.
func findIssueID(input string) (string, error) {
	for _, match := range issueKeyRegex.FindAllStringSubmatch(input, -1) {
		project := strings.ToUpper(match[1])
		if nonDeliveryProjects[project] {
			continue
		}
		return project + "-" + match[2], nil
	}

	return "", fmt.Errorf("no valid Jira ticket ID found")
}

// cveKeyRegex matches "CVE-<digits>" at a word start, in any case.
var cveKeyRegex = regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9])(CVE-[0-9]+)`)

// hasCVEBoardKey reports whether text references a CVE board key (CVE-123). A CVE identifier
// (CVE-2026-12345) is not a board key. Jira links a PR to every key in its title, branch and
// commits, so a board key attaches the PR to the CVE ticket instead of the delivery ticket.
func hasCVEBoardKey(text string) bool {
	for _, loc := range cveKeyRegex.FindAllStringSubmatchIndex(text, -1) {
		end := loc[3] // end of "CVE-<digits>"
		// CVE identifier: "CVE-<year>-<digits>"
		if end+1 < len(text) && text[end] == '-' && text[end+1] >= '0' && text[end+1] <= '9' {
			continue
		}
		return true
	}
	return false
}

// nonDeliveryKeyWarning is deliberately neutral: some repositories are public, so it must not
// say what kind of ticket was found.
const nonDeliveryKeyWarning = "The PR title or branch references a Jira key that is not a delivery ticket. " +
	"Use the delivery ticket (e.g. TT-123) in the PR title and branch, and link other tickets in Jira."

// warnOnNonDeliveryKeys logs a warning (it does not fail the check) when the title or branch
// references a CVE board key.
func warnOnNonDeliveryKeys(title, branchName string) bool {
	if hasCVEBoardKey(title) || hasCVEBoardKey(branchName) {
		logWarn("%s", nonDeliveryKeyWarning)
		return true
	}
	return false
}

func createGitHubClient(ctx context.Context, token string) (*github.Client, error) {
	tc := oauth2.NewClient(ctx, oauth2.StaticTokenSource(
		&oauth2.Token{AccessToken: token},
	))

	return github.NewClient(tc), nil
}

type prCtx struct {
	Owner  string
	Repo   string
	Number int
}

func getPrCtx(config *Config) (*prCtx, error) {
	parts := strings.Split(config.GitHubRepository, "/")
	if len(parts) != 2 {
		return nil, fmt.Errorf("invalid GITHUB_REPOSITORY format: %s", config.GitHubRepository)
	}

	return &prCtx{
		Owner:  parts[0],
		Repo:   parts[1],
		Number: config.PR.Number,
	}, nil
}

const (
	jiraSiteURL            = "https://tyktech.atlassian.net"
	jiraSectionMarkerStart = "<!---TykTechnologies/jira-linter starts here-->"
	jiraSectionMarkerEnd   = "<!---TykTechnologies/jira-linter ends here-->"
)

func updatePRDescriptionBody(ctx context.Context, client *github.Client, prCtx *prCtx, jiraInfo string) error {
	pr, _, err := client.PullRequests.Get(ctx, prCtx.Owner, prCtx.Repo, prCtx.Number)
	if err != nil {
		return fmt.Errorf("failed to fetch PR #%d: %w", prCtx.Number, err)
	}

	body := pr.GetBody()
	newSection := fmt.Sprintf("\n%s\n%s\n%s\n", jiraSectionMarkerStart, jiraInfo, jiraSectionMarkerEnd)

	startIdx := strings.Index(body, jiraSectionMarkerStart)
	endIdx := strings.Index(body, jiraSectionMarkerEnd)

	var newBody string
	if startIdx != -1 && endIdx != -1 {
		newBody = body[:startIdx] + newSection + body[endIdx+len(jiraSectionMarkerEnd):]
	} else {
		newBody = body + newSection
	}

	updateRequest := &github.PullRequest{
		Body: &newBody,
	}

	_, _, err = client.PullRequests.Edit(ctx, prCtx.Owner, prCtx.Repo, prCtx.Number, updateRequest)
	if err != nil {
		return fmt.Errorf("failed to update PR description: %w", err)
	}

	log("Successfully updated PR with Jira info")
	return nil
}

// getAcceptedStatuses returns the status map to use for validation
// Returns nil if status validation should be skipped
func getAcceptedStatuses(customStatuses string) map[string]bool {
	if customStatuses != "" {
		return parseCustomStatuses(customStatuses)
	}

	return defaultAcceptedStatuses
}

// parseCustomStatuses parses comma-separated status string into a map
func parseCustomStatuses(statusString string) map[string]bool {
	if strings.TrimSpace(statusString) == "" {
		return nil
	}

	statusMap := make(map[string]bool)
	statuses := strings.Split(statusString, ",")

	for _, status := range statuses {
		trimmed := strings.TrimSpace(status)
		if trimmed != "" {
			statusMap[strings.ToLower(trimmed)] = true
		}
	}

	return statusMap
}

// isValidStatus checks if the given status is in the accepted list (case-insensitive)
func isValidStatus(status string, acceptedStatuses map[string]bool) bool {
	return acceptedStatuses[strings.TrimSpace(strings.ToLower(status))]
}

// getAcceptedStatusList returns a formatted string of accepted statuses for error messages
func getAcceptedStatusList(acceptedStatuses map[string]bool) string {
	var statuses []string

	titleCase := cases.Title(language.English)
	for status := range acceptedStatuses {
		statuses = append(statuses, titleCase.String(status))
	}

	return strings.Join(statuses, ", ")
}

func getJiraIssue(config *Config, issueID string) (*jira.Issue, error) {
	jiraClient, err := getJiraClient(config)
	if err != nil {
		return nil, fmt.Errorf("failed to create Jira client: %w", err)
	}

	issue, resp, err := jiraClient.Issue.Get(issueID, nil)
	if err != nil {
		if resp != nil && resp.StatusCode == 404 {
			return nil, fmt.Errorf("Jira issue %s not found (HTTP 404). The issue may exist but the API token may lack permission to access it. Verify that the token owner has access to the project and that JL_JIRA_BASEURL (%s) is correct", issueID, config.Jira.BaseURL)
		}
		return nil, fmt.Errorf("failed to fetch Jira issue %s: %w", issueID, err)
	}

	return issue, nil
}

// ticketDetails renders the section added to the PR description. The Jira
// summary is included only for a private repository: ticket titles are
// internal, and in a public repository anyone can read the pull request.
func ticketDetails(issue *jira.Issue, repoPrivate bool, now time.Time) string {
	issueLink := fmt.Sprintf("%s/browse/%s", jiraSiteURL, issue.Key)

	summaryRow := ""
	if repoPrivate {
		summaryRow = fmt.Sprintf("| Summary | %s |\n", issue.Fields.Summary)
	}

	return fmt.Sprintf(`
### Ticket Details

<details>
<summary>
<a href="%s" title="%s" target="_blank">%s</a>
</summary>

|         |    |
|---------|----|
| Status  | %s |
%s
Generated at: %s

</details>
`,
		issueLink, issue.Key, issue.Key,
		issue.Fields.Status.Name,
		summaryRow,
		now.UTC().Format("2006-01-02 15:04:05"),
	)
}

func updatePRDescription(config *Config, issue *jira.Issue) error {
	jiraInfo := ticketDetails(issue, config.RepoPrivate == "true", time.Now())

	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Minute)
	defer cancel()

	githubClient, err := createGitHubClient(ctx, config.GitHubToken)
	if err != nil {
		return fmt.Errorf("failed to connect to GitHub: %w", err)
	}

	prCtx, err := getPrCtx(config)
	if err != nil {
		return fmt.Errorf("failed to get PR context: %w", err)
	}

	err = updatePRDescriptionBody(ctx, githubClient, prCtx, jiraInfo)
	if err != nil {
		return fmt.Errorf("failed to update PR description: %w", err)
	}

	return nil
}

func validateJiraIssue(issue *jira.Issue, customStatuses, issueID string) error {
	acceptedStatuses := getAcceptedStatuses(customStatuses)
	if acceptedStatuses != nil && !isValidStatus(issue.Fields.Status.Name, acceptedStatuses) {
		return fmt.Errorf(
			"jira ticket %s has status '%s' but must be one of: %s",
			issueID, issue.Fields.Status.Name, getAcceptedStatusList(acceptedStatuses),
		)
	}

	return nil
}

func log(msg string, args ...interface{}) {
	fmt.Fprintf(os.Stdout, "[INFO] "+msg+"\n", args...)
}

func logWarn(msg string, args ...interface{}) {
	fmt.Fprintf(os.Stdout, "[WARN] "+msg+"\n", args...)
}

func logError(msg string, args ...interface{}) {
	fmt.Fprintf(os.Stdout, "[ERROR] "+msg+"\n", args...)
	fmt.Fprintf(os.Stderr, msg+"\n", args...)
}
