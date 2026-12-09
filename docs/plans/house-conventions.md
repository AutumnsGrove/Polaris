# Aligning with the house project sheet (issue #230)

**Status: done and deployed. Makefile, `.golangci.yml`, CI consolidation (PR #231); `compose/` → `deploy/`
rename (PR #237, cut over on the potato by hand 2026-12-09); the stricter-checks follow-up (race, gofumpt,
the wider linter set) is below. Module path: decided, no change.**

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

- **Linter set (2026-12-09 follow-up, PR for the "leftovers").** The first cut left the sheet's longer list
  off; it is now on: errorlint, exhaustive, unparam, misspell, unconvert, bodyclose, noctx, revive, gosec,
  and govet with every analyzer but `fieldalignment` and `shadow`. Each carve-out is written beside its rule
  in `.golangci.yml`. The calls that were judgement and not mechanical:
  - **`noctx` is HTTP-only.** ~350 `database/sql` hits would mean a context through every `Store` method
    and every caller, an architecture change. `cmd/` and `dev/` are one-shot clients whose process
    lifetime is the request. The two real hits (`voice/` STT and TTS) now take a context, so a client
    that disconnects cancels the OpenRouter call.
  - **`revive` runs without `exported`.** It would add ~85 doc comments that restate the name, against
    `docs/STANDARDS.md` ("explain why, not what"). `indent-error-flow`, `errorf`, `context-as-argument` and
    `context-keys-type` are on.
  - **`contextcheck` is off.** All 16 hits are background workers the turn pipeline spawns on purpose;
    fixing them is a context-plumbing redesign of the pipeline, not a lint pass. Revisit as its own change.
  - **`gosec`: the file-mode rules (G301/G302/G306) are excluded, not audited.** The data directories are
    shared across uid boundaries on purpose (container uid 100, the host watcher, the sandbox container),
    and tightening them has broken real paths before. Tightening files private to the container (backups,
    logs) is a candidate follow-up that needs verifying on the potato. All 19 SQL-concatenation sites in
    `store/` were traced and splice only literals, placeholder lists, a fixed tier-to-column map and
    compile-time constants. The other production hits are false positives with a reasoned `nolint`.
  - **`gosec` found two real problems**, fixed in their own commits: the main `http.Server` had no
    `ReadHeaderTimeout` (Slowloris), and `GET /api/workspace/{thread}/{file}` served files with a sniffed
    content type, so an HTML file in a thread's workspace (whose bytes can come from `fetch_url` or
    model-written code) ran as `text/html` on the app's own origin: stored XSS against the whole `/api`
    surface. HTML/XML now serve as `text/plain` and every response carries `nosniff`.
- **`make check` runs `go test -race -shuffle=on`** (about 91s against about 30s). The suite was already
  clean under both. `make test-short` keeps the fast, cgo-free run for a tight loop.
- **gofumpt, via `golangci-lint fmt`.** One pinned tool for lint and formatting; `make fmt` / `fmt-check`.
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
