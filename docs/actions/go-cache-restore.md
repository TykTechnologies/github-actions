## Restore Go caches

`go-cache-restore` and `go-cache-save` restore the Go module and build caches in every run and save them only on pushes to the default branch. Pull requests can restore the default branch's caches, so entries saved by PRs, release branches or tags are rarely used again and push the default branch's caches out of the repository's cache limit. The rule lives here, so changing it changes every repository that uses the actions.

- Module cache: key `go-mod-<os>-<hash of go.sum>`, exact match only.
- Build cache: key `go-build-<name>-<os>-<go version>-<commit>`, restored from the newest entry with the same name and Go version. Before saving, if the build succeeded, entries over an hour old that the job didn't use are deleted, so the cache doesn't keep growing with every commit. This assumes a fresh runner for each job.

Run `actions/setup-go` with `cache: false` first. Use each action once per job:

```yaml
- uses: actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5  # v7.1.0
  with:
    go-version-file: go.mod
    cache: false

- id: go-cache
  uses: TykTechnologies/github-actions/.github/actions/go-cache-restore@production
  with:
    name: test              # one build cache per kind of job: lint, test, ...

# ... build and tests (step id: tests) ...

- uses: TykTechnologies/github-actions/.github/actions/go-cache-save@production
  if: ${{ !cancelled() && steps.tests.conclusion != 'skipped' }}
  with:
    build-succeeded: ${{ steps.tests.outcome == 'success' }}
    modules: true           # in one job per workflow, usually the tests
```

- Inputs: `name` (leave empty to restore only the module cache), `go-sum` (default `go.sum`). Matrix jobs that build different packages need a `name` per entry (for example `test-${{ matrix.db }}`): with the same name they save under the same key, and only the first one is kept.
- Outputs: `save` (`'true'` on a push to the default branch), `module-cache-hit`, `build-cache-restored`.
- golangci-lint keeps its own cache: set `skip-save-cache: ${{ steps.go-cache.outputs.save != 'true' }}` so it follows the same rule.

`go-cache-test.yml` runs both actions on `tests/go-cache` and checks the save decision on pull requests and on pushes to `main`.
