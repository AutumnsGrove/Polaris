# Aligning with the house project sheet (issue #230)

**Status: Makefile, `.golangci.yml`, CI consolidation done (PR #231). `compose/` → `deploy/` rename is its own
PR and needs a manual cutover on the potato (below). Module path: decided, no change.**

The house sheet (`homelab/docs/project-start.md`) describes the shape every project on the box shares.
Polaris predates it; this records what was brought into line and the calls the issue left open.

## What changed

- **`Makefile`**: `make check` is the one entry point (gofmt check, frontend build, svelte-check, vitest,
  `go vet`, `golangci-lint`, `go test ./...`). `ci.yml` runs exactly that. The web build comes *before* the
  Go steps because `web/embed.go` `go:embed`s `web/build/`, which is not committed.
- **`.golangci.yml`**: golangci-lint v2's `standard` set (errcheck, govet, ineffassign, staticcheck,
  unused), clean at 0 issues. The first run found 59; most were `defer tx.Rollback()` (now
  `defer func() { _ = tx.Rollback() }()`, since a rollback after commit is a deliberate no-op), ignored
  response-writer errors, and three unused declarations that were deleted. `errcheck` is off for
  `_test.go` only. golangci-lint prints at most three of the same message by default, which hid most of
  these on the first run; `max-same-issues: 0` shows every one.
- **Workflows**: `go-ci.yml` + `frontend-ci.yml` + `fuzz.yml` → `ci.yml` + `nightly.yml`;
  `docker-publish-sandbox.yml` folded into `docker-publish.yml` as a `sandbox` job. Actions are pinned by
  commit SHA and Dependabot's `github-actions` ecosystem keeps the pins current.

## Calls made

- **Linter set stays at `standard`, not the sheet's longer list** (gosec, revive, exhaustive, contextcheck,
  errorlint, noctx, bodyclose). Each would be its own cleanup across a codebase this size. Widen
  `.golangci.yml` one linter per change once it is clean.
- **`go test` without `-race` in `check`.** The sheet wants `-race -shuffle=on`; that needs cgo and was not
  being run before. `make race` exists; promoting it into `check` is a follow-up once it is known to be
  clean here.
- **gofmt, not gofumpt.** Same reason: a separate reformat of the tree that belongs in its own commit.
- **No path filters on `ci.yml`.** The Go build needs the frontend build, so a filter could only ever skip
  half of `make check`. This also means a `prompts.yaml`-only PR now gets CI, which it did not before.
- **Nightly fuzz is daily at 06:17 UTC, 60s per target** (`fuzz.yml` was weekly at 30s). "Nightly" is the
  name the sheet uses.
- **`docker-publish.yml` keeps its filename.** `gateway/docker_ci_status.go` polls that workflow's latest
  run by name so `polaris update` waits out an in-progress build. A run stays in_progress until both jobs
  finish, and the sandbox build (~8 min) outlasts the 6 minute `ciMaxWait`, so the check now narrows to the
  `image` job via the run's jobs API (falling back to the whole run if that lookup fails). The cost: an
  update landing mid-sandbox-build gets the previous `polaris-sandbox:latest`. Found in PR #231's review. A path filter cannot be set per job, so the sandbox job
  compares `docker/sandbox` between `github.event.before` and the pushed commit and skips when unchanged.
  Without that, every commit would republish a new `polaris-sandbox:latest` digest.
- **Go module path stays `polaris`.** The issue says the module is `github.com/AutumnsGrove/Polaris`; it is
  not, `go.mod` says `module polaris`. There is no casing to align. Renaming it to a GitHub path would
  rewrite every import in the repo for no behavioural gain, so it was left alone.
- **The in-container updater is untouched**, as the issue asked.

## The `compose/` → `deploy/` rename: a cutover, not a merge

Renaming is trivial in git and unsafe on an installed host, because the install references `compose/`
from places `update.sh` cannot rewrite itself:

1. `/etc/systemd/system/polaris-update.service` and `polaris-codeexec.service` have
   `ExecStart=<install>/compose/watcher/*.sh`. After the `git pull` inside an update, that path is gone.
2. `/etc/polaris/watcher-sync-verify.sh` is a root-owned copy outside the checkout with
   `$INSTALL_DIR/compose/watcher/sync-units.sh` hardcoded, and `/etc/polaris/watcher-sync.sha256` pins that
   script's hash. Both are deliberately only movable by a human running `install.sh` (SECURITY.md).
3. `compose/polaris/config.yaml` is gitignored, so `git` does not move it. `docker-compose.yml` would
   bind-mount an empty `./deploy/polaris`, and the container would fail to start.

So **do not click "Update" or run `polaris update` between merging the rename and doing this by hand** on
each installed host (`ssh potato-remote`, `cd ~/Polaris`):

```bash
git pull --ff-only origin main
mkdir -p deploy/polaris
mv compose/polaris/config.yaml deploy/polaris/config.yaml   # the untracked file git left behind
rm -rf compose                                              # only leftovers (ignored files) remain
./install.sh                                                # re-pins the sync hash, re-writes the sudoers
                                                            # rule and the /etc/polaris copy, re-syncs units
docker compose up -d --force-recreate polaris
```

**Not yet run on the potato.** The git half was rehearsed in a throwaway clone with an untracked
`compose/polaris/config.yaml`: the `--ff-only` pull succeeds, strands the config as predicted, and after the
`mv` + `rm -rf compose` the tree is clean, the scripts keep their executable bits and `docker compose config`
resolves `./deploy/polaris`. The `install.sh` half (sudoers, `/etc/polaris` copy, hash pin, unit re-sync) needs
root and systemd and was only read, not run; walk it once with eyes on the host before trusting it. `install.sh` is
meant to be idempotent and to leave an existing `deploy/polaris/config.yaml` alone. Check afterwards with
`systemctl cat polaris-update.service | grep ExecStart`, `docker compose ps` and
`curl http://127.0.0.1:8899/api/version`.
