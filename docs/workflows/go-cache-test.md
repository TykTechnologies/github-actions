## Go cache tests

Runs `go-cache-restore` and `go-cache-save` on the small module in `tests/go-cache` when either action changes. On pull requests it checks nothing is saved; on pushes to `main` it checks both caches are saved. A second job checks that leaving `name` empty restores only the module cache.
