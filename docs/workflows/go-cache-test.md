## Go cache tests

Runs `go-cache-restore` and `go-cache-save` on the small module in `tests/go-cache` when either action changes. On pull requests it checks nothing is saved or trimmed. On pushes to `main` it checks that the trim deletes a build cache entry the job didn't use and keeps the ones it did, and that both caches are in the repository's cache list. A second job saves with `build-succeeded: 'false'` and checks that nothing was trimmed. A third job checks that leaving `name` empty restores only the module cache.
