#!/usr/bin/env bash
# Checks the JIRA_ID line in .github/workflows/release-bot.yaml against the shared
# ticket detection cases (testdata/ticket-detection-cases.json).
# The line is read from the workflow itself, so the test cannot drift from it.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
WORKFLOW="${ROOT}/.github/workflows/release-bot.yaml"
CASES="${ROOT}/testdata/ticket-detection-cases.json"

LINE="$(grep -m 1 -E '^\s*JIRA_ID="\$\(' "${WORKFLOW}" | sed -E 's/^\s+//')"
if [ -z "${LINE}" ]; then
  echo "JIRA_ID line not found in ${WORKFLOW}" >&2
  exit 1
fi

jira_id() {
  local PR_TITLE="$1" JIRA_ID=""
  eval "${LINE}"
  printf '%s' "${JIRA_ID}"
}

fail=0
count=0
while IFS=$'\t' read -r input expected; do
  count=$((count + 1))
  got="$(jira_id "${input}")"
  if [ "${got}" != "${expected}" ]; then
    echo "FAIL: '${input}' -> '${got}', want '${expected}'" >&2
    fail=1
  fi
done < <(jq -r '.cases[] | [.input, (.expected // "")] | @tsv' "${CASES}")

if [ "${count}" -eq 0 ]; then
  echo "no cases in ${CASES}" >&2
  exit 1
fi
[ "${fail}" -eq 0 ] && echo "release-bot JIRA_ID: ${count} cases passed"
exit "${fail}"
