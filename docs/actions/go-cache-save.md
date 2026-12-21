## Save Go caches

Saves the caches restored by `go-cache-restore` (see its section for usage), only on pushes to the default branch; anywhere else it does nothing.

- Keep `!cancelled()` in its `if:` so a failing test run still saves what it compiled, and add the job's own conditions there (for example one matrix entry).
- Input: `modules` (`'true'` to also save the module cache when it missed). Set it in one job per workflow, usually the tests, so jobs don't race to save the same key.
- Input: `build-succeeded` (required; `'true'` when the build or tests succeeded, usually `${{ steps.<tests>.outcome == 'success' }}`). With `'false'` the build cache is saved untrimmed and the module cache isn't saved, since either may be incomplete.
- Output: `save` (`'true'` when this run saves, the same as `go-cache-restore`'s `save`).
