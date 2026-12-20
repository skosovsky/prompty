# Releasing prompty

Before upgrading from v0.17.3, read the [v0.18.0 migration notice](../releases/v0.18.0/NOTICE.md) for breaking changes, data recovery and rollback limits.

Use Bash, Python 3.9 or newer, Git, Make, Go and the tools in the verification guide.
Run the source matrix and release from a separate clean checkout of main at
the exact source SHA. Keep the index clean. Leave local work in the original
checkout. Make discovers untracked and ignored modules and tests on disk,
so the source checkout must contain only committed inputs. The isolated
candidate starts from committed files only. Save logs outside the checkout. Reserve test credentials and budget
for two live runs if manifests change. Never use production credentials.

Run these commands sequentially with no module or test overrides. Stop on any
failure, unknown result or missing mandatory suite. Review skips individually.

```sh
set -e
export GIT_ALLOW_PROTOCOL=https:file
for key in commit.gpgSign tag.gpgSign push.gpgSign; do
  n=${GIT_CONFIG_COUNT:-0}
  export "GIT_CONFIG_KEY_$n=$key" "GIT_CONFIG_VALUE_$n=false"
  export GIT_CONFIG_COUNT=$((n+1))
done
source_sha=$(git -c commit.gpgSign=false -c tag.gpgSign=false -c push.gpgSign=false rev-parse --verify HEAD)
make modules
make lint
make test
make test-integration
make test-e2e
make test-live
make vuln
make cover
make fuzz
make bench
test "$source_sha" = "$(git -c commit.gpgSign=false -c tag.gpgSign=false -c push.gpgSign=false rev-parse --verify HEAD)"
make release RELEASE_SOURCE="$source_sha"
```

Review the [temporary client decision](../verification.md#temporary-ollama-client-decision)
in the source and candidate logs. After interactive confirmation, including
on resume, the script checks `make vuln` again for all candidate modules
using the isolated module graph. A failed recheck keeps the candidate
without sending refs. Inspect before retrying. An expired or changed decision
requires reassessment. Never update the receipt by hand.

For a patch use `make release-patch` instead of the last command. The highest
remote root version determines the next patch or pre-v1 minor. Break requires
a tracked regular docs/releases/VERSION/NOTICE.md in the selected commit.
The first line must be `# prompty PREVIOUS → VERSION`, `# prompty VERSION`
or `# VERSION`, with exact v-prefixed numbers. A major import migration requires separate work. An explicit source must be
a full SHA on main. Remote main must fast-forward to it.

Use a single origin for github.com/skosovsky/prompty. A canonical SSH origin
is mapped to HTTPS in memory. Reject rewrites, other destinations and multiple
URLs, including a named remote shadowing the destination URL. Only disposable tests use local bare repositories. Every Git process
inherits the protocol and signing restrictions. Commits and lightweight tags
are unsigned. Only author name and email are copied.

## Candidate and confirmation

Check the source inventory against tracked module directories, module paths,
local and remote tag collisions before activating a transaction. In isolation
pin internal dependencies, remove development replacements and prepare sums.
Only inventoried go.mod and go.sum files may change.
The isolated checkout uses Go's Git archive settings for line endings.
Before verification, the export and checkout must match byte for byte. Download every archive from a temporary Go proxy with
GOWORK=off and a separate cache. Build the public libraries and command
packages from an external module. Check the selected versions. Public
dependencies retain checksum verification. Run the full sequence on the exact
changed candidate. Store the successful SHA and module inventory outside the
checkout. A missing receipt requires verification. A mismatch blocks delivery.

Before typing y compare the approved source SHA, candidate SHA, destination,
NOTICE version and every ref. Declining retains the candidate. Recheck identity,
version and fast-forward after confirmation. A single atomic unsigned push sends
source to refs/heads/main and candidate to refs/tags/VERSION and each
refs/tags/DIRECTORY/VERSION. No force or fallback. Never retry a bump after failure.

## Recovery

Git common directory library-releases/active holds plain records for branch,
remote, remote-main, source, kind, version, modules, module-paths, files, refs,
phase, candidate, verification and status. A lock serializes commands. Verify
process termination before removing a stale lock. Preserve older transactions.

* Use `make release-inspect` after interruption. Unknown, collision or partial
  delivery blocks publication. Main advancing alone after an attempted push counts as partial delivery. Reconcile every tag and main before continuing.
* Use `make release-resume` for the same transaction. With no delivery, recheck
  the version and destination. Reuse the verified candidate without repeating
  live work. A lost reply can resolve to complete by observation alone.
* Use `make release-finish` only after verifying complete. It archives the
  transaction in history after checking all tags and source ancestry on main.
* Use `make release-abandon` only for a preparation that never attempted push.
  Rebuild the module list from the saved source SHA in a fresh checkout.
  Require the original remote main and absence of every intended tag. Archive
  the record before starting again from a corrected commit. Uncertain outcomes
  require inspection and cannot be discarded.
