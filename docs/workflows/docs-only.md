## Docs-only detection

Tells the caller whether a pull request changes only documentation, so slow
jobs (DB test matrices, release builds) can be skipped. Started in tyk-analytics
(TT-19888), where a comment-only PR ran ~38 min of CI.

A PR is docs-only when every changed file is either:

- a Markdown file (`*.md`), or
- a modified Go file whose token stream is unchanged, i.e. only comments or
  whitespace differ.

Not docs-only (everything runs):

- any other file type, or a Go file added, removed or renamed;
- a changed directive or annotation comment (`//go:`, `//line`, `//export`,
  `//nolint`, `#nosec`, `// +build`, `Code generated`, `swagger:`, `@...`),
  including one moved to another place;
- any change in a cgo file;
- the `full-ci` label on the PR (configurable);
- any event other than `pull_request`;
- a detection error.

The detector lives in `doconly/` of this repo and is always built from
`tools_ref` of this repo, never from the PR.

Inputs:

- `full_ci_label` (optional, default `full-ci`): label that forces a full run.
- `runs_on` (optional, default `ubuntu-latest`): runner for the detection job.
- `tools_ref` (optional, default `production`): ref of this repo to build
  `doconly` from.

Output: `docs_only` is `'true'` for a docs-only PR, `'false'` otherwise, and
empty if detection did not run or failed. Test for `== 'true'` (or
`!= 'true'`), never for truthiness, so that anything unexpected runs the full
pipeline.

Example usage:

```yaml
jobs:
  changes:
    uses: TykTechnologies/github-actions/.github/workflows/docs-only.yml@production

  test:
    needs: [changes]
    if: ${{ !cancelled() && needs.changes.outputs.docs_only != 'true' }}
    runs-on: ubuntu-latest
    steps:
      - run: echo "slow tests"
```

A skipped job counts as passing for a required check only if its check run
exists. Skip jobs inside a reusable workflow with their own `if`, not by
skipping the job that calls the workflow, and make aggregator jobs accept
`skipped` when `docs_only` is `'true'`.
