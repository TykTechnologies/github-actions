## Secret scan

Scans for secrets before an image is published, and fails the job on a finding.

- **Build folder** (`path`): gitleaks with its default rules, including inside archives, plus a check for credentials in any copied `.git/config` (gitleaks skips `.git`).
- **Image** (`image`): for every platform of a multi-platform image,
  - trufflehog on every layer, the image config and the build history. This catches secrets deleted in a later layer, passed as build args, set in `ENV` or `LABEL`, or compiled into a binary;
  - gitleaks on the archives in the final filesystem (`.tar.gz`, `.tgz`, `.zip`, `.jar`, `.whl`, ...), which trufflehog does not fully unpack. Only regular archive files are copied out of the image (never links, absolute or `..` paths), so image contents cannot write outside the scan folder. An archive larger than `max-archive-mb` (default 1024) fails the scan rather than being skipped. Needs docker and python3; turn off with `scan-archives: false`.
- **Provenance attestation** of a registry image. With BuildKit's `provenance: mode=max`, every build arg value is recorded in the attestation and published with the image, including build args used only in a builder stage, which leave no trace in the final image's layers or history. On GitHub Actions it also holds the triggering event payload (commit messages included). The action fails on a non-empty build arg whose name says it is a secret (`token`, `secret`, `password`, `key`, `auth`, ...; not names ending in `_id`, `_url`, `_path`, `_file` and the like, nor `public_key`), whatever its value, and on anything gitleaks finds in the attestation. An image with no attestation passes with a warning. Turn off with `scan-attestations: false`. Pass secrets to builds with BuildKit secret mounts, never as build args.

`path` and `image` must not start with `-`. Scanner errors always fail the job, even with `enforce: false`: trufflehog exits 0 when it cannot read an image, so the action checks its log and fails if nothing was scanned. Secret values are never printed; findings show the tool, rule, file, platform and layer.

Example usage, in a release job after the image is pushed to a private registry and before it is pushed anywhere public:

```yaml
- name: Scan for secrets
  uses: TykTechnologies/github-actions/.github/actions/secret-scan@production
  with:
    path: dist
    image: ${{ steps.ecr.outputs.registry }}/my-image:${{ github.sha }}
    gitleaks-config: .gitleaks.toml                # optional
    allowlist: .github/secret-scan-allowlist.json  # optional
```

`image` takes a registry reference (pulled with the job's docker login and resolved to a digest; every platform of a multi-platform tag is scanned, and an image the job already has locally is left in place), `docker://<name>` for an image in the local daemon, or `file://<path>` for a saved tarball.

False positives:

- Build folder: pass `gitleaks-config`, a `.gitleaks.toml` that starts with `[extend]` and `useDefault = true`, then adds `[[allowlists]]` paths. Nothing inside the scanned folder or the working directory changes the rules: the action always passes its own config, ignores `gitleaks:allow` comments and does not read `.gitleaksignore` from the working directory. gitleaks always applies a `.gitleaksignore` at the root of the scanned folder, so the action reports that file as a finding (`unreviewed-gitleaksignore`).
- Archives in the image: by default all gitleaks rules except `generic-api-key`, which matches identifiers in minified JavaScript bundles. A `gitleaks-config` replaces this.
- Image layers: a JSON list of `{"detector": "...", "path": "<regex>", "reason": "..."}`. Every entry needs a non-empty `reason` saying why the match is harmless; a malformed list, a bad regex or a missing reason fails the scan. A default entry for dpkg checksum files in base images is built in.
- Provenance attestation: the same `allowlist`. A secret-named build arg has detector `secret-named-build-arg` and path `build-arg:<NAME>`, for example `{"detector": "secret-named-build-arg", "path": "^build-arg:GPG_KEY_ID$", "reason": "key ID, not a key"}`; a gitleaks finding has its gitleaks rule as detector and path `provenance attestation`. The gitleaks rules are the defaults, or `gitleaks-config` when given.

The `gitleaks-config` and `allowlist` files are ignore lists for false positives (test tokens in libraries, random strings in binaries, public key IDs). Developers maintain them through normal PR review; the `reason` field and the PR history keep each entry auditable.

On a finding:

1. **Real secret:** rotate or revoke it first, then remove it from the build and rerun. Rotating comes first because the secret may already be in a pushed private image or a log. Tell the security team.
2. **False positive:** open a PR adding the narrowest entry that clears it (exact detector, anchored path) with a `reason`, then rerun the release.

Never allowlist a finding to unblock a release without checking which of the two it is.

Reports are written to `$RUNNER_TEMP/secret-scan-results`. trufflehog's raw output there contains the secret values: never upload that folder as an artifact. The findings alone (tool, rule, file, platform, layer; no values) are in its `report/findings.jsonl`, whose path is the `report` output. The file is on the runner, so read it in a later step of the same job, with `if: always()` when `enforce` is on.

In a public repository, where anyone can read the job log, set `report-details: false`: the log and summary then give only the number of findings, scanner error logs are left out too, and the job sends the `report` file somewhere private, such as a Slack alert to the security team.

`tests/secret-scan` builds 16 images that leak fake credentials in common ways and 2 correctly built controls, plus images pushed to a local registry with and without provenance attestations; `secret-scan-test.yml` runs them, the fail-closed cases and a real multi-platform release image on every change.

Source: [/.github/actions/secret-scan/action.yml](/.github/actions/secret-scan/action.yml)
