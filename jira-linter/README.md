# Jira Linter

A GitHub Action tool that validates pull requests against Jira tickets. It extracts Jira issue IDs from branch names, 
fetches issue details, validates ticket status, and updates PR descriptions with ticket information.

## Features

- Extracts Jira issue IDs from branch names (e.g., `ABC-123`)
- Validates that PR title contains matching Jira ticket ID
- Fetches Jira issue details (title, status) via Jira API
- Updates PR description with ticket information: key, link and status, and the ticket title only in a private repository
- Warns when the issue status is not one of the accepted statuses (does not fail the check)
- Ignores keys that never name the delivery ticket: CVE board keys (`CVE-123`), CVE identifiers (`CVE-2026-12345`) and `release-X` in titles and branch names (for example backport branches `merge/release-5.13/<sha>/TT-123`)
- Warns when the PR title or branch references a CVE board key, because Jira would link the PR to that ticket instead of the delivery ticket (does not fail the check). If that is the only key, the check passes without reading that ticket from Jira or adding anything about it to the PR description. The warning is neutral on purpose: some repositories are public. Shared cases: [`testdata/ticket-detection-cases.json`](../testdata/ticket-detection-cases.json)
- Provides clear error messages for validation failures

## Usage

### As a GitHub Action

Add this action to your workflow file (e.g., `.github/workflows/pr-validation.yml`):

```yaml
name: Validate PR against Jira

on:
  pull_request:
    types: [opened, synchronize, reopened, edited]

jobs:
  validate:
    runs-on: ubuntu-latest
    steps:
      - name: Checkout code
        uses: actions/checkout@v4

      - name: Validate Jira ticket
        uses: TykTechnologies/github-actions/jira-linter@production
        with:
          jira-base-url: ${{ secrets.JIRA_BASE_URL }}
          jira-read-auth: ${{ secrets.JIRA_READ_AUTH }}
```

**Inputs:**

- `jira-base-url` (required): Jira API base URL (e.g., `https://api.atlassian.com/ex/jira/<cloudId>`)
- `jira-read-auth` (required): Base64-encoded Jira email and scoped API token (store in GitHub Secrets)

**Behavior:**

- Automatically extracts branch name from PR context
- Validates PR title and Jira ticket ID, and warns about an unexpected ticket status
- Updates PR description with ticket details. In a public repository the ticket title is left out, because ticket titles are internal
- Posts comment on failure with error details
- Auto-deletes failure comment when validation passes

### As a Command Line Tool

**Prerequisites:**

Set up environment variables:

```bash
export JL_JIRA_BASEURL="https://api.atlassian.com/ex/jira/<cloudId>"
export JL_JIRA_READAUTH="<base64-encoded-email:token>"
export JL_PR_NUMBER=123
export JL_PR_TITLE="ABC-123: Your PR title"
export GITHUB_TOKEN="your-github-token"
export GITHUB_REPOSITORY="owner/repo"
export JL_REPO_PRIVATE=true  # optional: add the ticket title to the PR description
```

**Command:**

```bash
linter -branch "feature/ABC-123-your-feature" [-statuses "In Dev,In Code Review"]
```

**Parameters:**

- `-branch` (required): Branch name containing Jira ticket ID
- `-statuses` (optional): Comma-separated list of accepted Jira statuses. A ticket in any other status only triggers a warning. Defaults to: "In Dev", "In Code Review", "Ready For Dev", "DoD Check", "Merge", "In Design Review"

**Examples:**

```bash
# Basic usage with default statuses
linter -branch "feature/ABC-123-implement-auth"

# Custom accepted statuses
linter -branch "hotfix/XYZ-456-fix-bug" -statuses "In Progress,Testing,Done"

# Skip status validation
linter -branch "chore/DEF-789-update-deps" -statuses ""
```

## Authentication

### Jira Read Auth

1. Generate a scoped API token from [Atlassian Account Settings](https://id.atlassian.com/manage-profile/security/api-tokens)
2. Base64-encode the string `your-email@example.com:your-scoped-token`
3. Set `JL_JIRA_READAUTH` to the resulting base64 string
4. Set `JL_JIRA_BASEURL` to the scoped API URL (e.g., `https://api.atlassian.com/ex/jira/<cloudId>`)
5. For GitHub Action, store as `JIRA_READ_AUTH` and `JIRA_BASE_URL` secrets

### GitHub Token

The `GITHUB_TOKEN` is automatically provided by GitHub Actions with necessary permissions.

## Validation Rules

1. **Branch name** must contain a valid Jira ticket ID (format: `LETTERS-NUMBERS`)
2. **PR title** must contain the same Jira ticket ID as the branch
3. **Jira issue** must exist and be accessible
4. **Issue status** should match one of the accepted statuses. A mismatch only produces a warning and does not fail the check

## Error Messages

- `branch name must contain a valid Jira ticket ID`: Branch doesn't follow naming convention
- `PR title must contain the Jira ticket ID`: PR title missing ticket ID
- `PR title contains 'X' but branch has 'Y'`: Mismatched ticket IDs
- `failed to fetch Jira issue`: Cannot access Jira (check credentials/network)

## Warnings

- `has status 'X' but must be one of: Y`: Issue status not acceptable. Logged as `[WARN]`, the check still passes

## Exit Codes

- `0`: Validation successful (including when only warnings were reported)
- `1`: Validation failed or error occurred