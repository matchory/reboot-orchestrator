# reboot-orchestrator plan 2 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The four contrib packages, example drains and alert rules; an apt repository and release workflow that are exercised on every push but publish nothing until a tag; arm64 and end-to-end VM coverage; and the user docs.

**Architecture:** Each contrib helper is a separate `main` under `contrib/<name>/` in the existing module. It shares a tiny `contrib/internal/hookexit` package and is structured as a pure `check(...) (code int, reason string)` behind injected dependencies (root path, clock, HTTP client, logind), so every exit path is unit-tested. goreleaser builds every binary and package. One script, `scripts/build-apt-repo.sh`, builds and signs the apt repository both in CI (throwaway key, inside each distro's test container, installed from with `apt`) and in the tag release (the real subkey, deployed to Pages).

**Tech Stack:** Go 1.26 (`go 1.26.0`), go-systemd v22.7.0 and godbus v5.2.4 (no new Go dependencies), goreleaser v2.20.3 (nfpm), `apt-ftparchive` (apt-utils), GnuPG, promtool, QEMU with KVM and cloud-init, GitHub Actions and Pages.

**Spec:** `docs/specs/2026-11-29-reboot-orchestrator-design.md`. Section numbers refer to it. This plan implements §6 (last two paragraphs), §7.9–§7.12 and the new items of §7.11. The core (§7.1–§7.8) is built.

## Global Constraints

- systemd ≥ 252; v1 targets Debian 12/13, Ubuntu 24.04/26.04, amd64 and arm64.
- `CGO_ENABLED=0` for every binary. Direct Go dependencies stay go-systemd and godbus only, contrib included.
- Every gate fails closed: missing, unreadable or invalid input never leads to exit 0, except the two documented skips (no `dockerd` binary; no Prometheus env file).
- Helpers follow the hook contract: exit 0 pass, 75 temporary failure, 1 failure; the reason's first line goes to `$REBOOT_ORCHESTRATOR_REASON_FILE`.
- Contrib settings only from environment variables, read from `/etc/reboot-orchestrator/contrib/<name>.env` through the hook's `EnvironmentFile=`; no `.env` file is shipped.
- Contrib packages depend on `reboot-orchestrator (= <same version>)`.
  Superseded: the dependency is unversioned, `reboot-orchestrator` (spec amended).
- No Matchory names, labels or hostnames in code, tests or packaging. The one exception: the example names the public `matchory/swarm-auto-drain` project.
- Nothing is published before a `v*` tag: no Release, no Pages deploy, no use of the `release` environment outside tag pushes.
- GitHub Actions are pinned by full commit SHA. Tool downloads (promtool, cloud images) are pinned by version and sha256 and bumped by hand.
- Terminology as in §3.
- Moritz's Mac has about 4 GB free: reuse the `reboot-orchestrator-it:*` images, use `docker run --rm`, delete no other images. Don't run the VM test locally.

## Review Focus

1. **Credentials in `PROMETHEUS_URL` never reach the reason, stderr or the journal**, including in transport errors. Test: Task 3 `TestReasonRedactsCredentials`.
2. **A Docker daemon that is installed but down** (dockerd present, socket missing or refusing connections) exits 1, not 0. Test: Task 2 `TestDaemonDownBlocks`.
3. **A Puppet summary from a failed catalog compile** (no `resources` or `events` section) exits 1. Test: Task 1 `TestSummaryWithoutSectionsBlocks`.
4. **Non-interactive logind sessions** (class `manager` or `background`, a `user` session without TTY or remote host, a closing session) don't hold the reboot. Test: Task 4 `TestNonInteractiveSessionsIgnored`.
5. **A Prometheus answer that isn't an instant vector of alerts** (`resultType` other than `vector`, `status: error` with HTTP 200, a series without `alertname`) exits 1, not 0. Test: Task 3 `TestUnexpectedAnswerBlocks`.

---

## File Structure

```
contrib/internal/hookexit/hookexit.go     exit codes, Finish (reason file + stderr), env parsing
contrib/puppet/{main.go,check.go,summary.go,puppet.hook}
contrib/docker/{main.go,check.go,docker.hook}
contrib/prometheus-alerts/{main.go,check.go,prometheus-alerts.hook}
contrib/logged-in-users/{main.go,check.go,logind.go,logged-in-users.hook}
contrib/examples/{swarm-auto-drain.hook,swarm-auto-drain.sh,elasticsearch.hook,elasticsearch.sh,examples_test.go}
contrib/prometheus/{reboot-orchestrator.rules.yml,reboot-orchestrator.rules.test.yml}
scripts/build-apt-repo.sh                 debs dir + key → signed apt repo tree
.goreleaser.yaml                          + contrib builds, nfpms, checksum signing
test/integration/{run.sh,Dockerfile.*,contrib_test.go}
test/e2e/{e2e_test.go,images.txt,run.sh}
.github/workflows/{ci.yml,release.yml}
README.md, docs/{configuration,hooks,contrib,operations,releasing}.md
```

---

### Task 1: `hookexit` and the Puppet precondition

**Files:**
- Create: `contrib/internal/hookexit/hookexit.go`, `contrib/internal/hookexit/hookexit_test.go`, `contrib/puppet/main.go`, `contrib/puppet/check.go`, `contrib/puppet/summary.go`, `contrib/puppet/check_test.go`, `contrib/puppet/summary_test.go`, `contrib/puppet/puppet.hook`

**Interfaces:**
- Consumes: `hookexec.WriteReason(path, msg string) error` (`internal/hookexec`), `duration.Parse(s string) (time.Duration, error)` (`internal/duration`).
- Produces:
  - `const Pass, TempFail, Fail = 0, 75, 1`
  - `func Finish(code int, reason string, getenv func(string) string, stderr io.Writer) int`: prints the reason to stderr (if non-empty), writes it to `$REBOOT_ORCHESTRATOR_REASON_FILE` (if set) with `hookexec.WriteReason`, and returns `code`. A failed reason-file write is reported on stderr and doesn't change the code.
  - `func EnvDuration(getenv func(string) string, name string, def time.Duration) (time.Duration, error)`: uses `def` when the variable is unset or empty, and rejects values ≤ 0.
  - The pattern every helper's `main.go` follows: `os.Exit(hookexit.Finish(check(...)))`, with `--help` printing the variables and defaults (stdlib `flag`).

- [ ] **Step 1: Write the failing tests**

`hookexit_test.go`: `TestFinishWritesReasonFile` (the file gets the reason's first line; the code is returned unchanged), `TestFinishWithoutReasonFile` (no env var: only stderr), `TestEnvDuration` (table: unset → default; `"90min"` → 90m; `"0"`, `"-1s"`, `"soon"` → error).

`summary_test.go`, `TestParseSummary`: a fixture of a real `last_run_summary.yaml` (version, resources, time, changes, events sections; `time:` holds `last_run: 1764460800`). It parses to `Summary{LastRun: 1764460800, Failed: 0, FailedToRestart: 0, Failure: 0}`. `TestParseSummaryRejectsGarbage`: tabs used as indentation, a non-integer count, or `last_run` missing return an error.

`check_test.go` uses a temp dir as `root` and `now = time.Unix(1764460800+600, 0)`, with `check(root string, now time.Time, maxAge time.Duration) (int, string)`:
- `TestFreshCleanRunPasses` → `0, ""`.
- `TestRunInProgressDefers`: `agent_catalog_run.lock` in `/opt/puppetlabs/puppet/cache/state/` or in `/var/cache/puppet/state/`, together with a failed summary → `75, "puppet run in progress"` (the lock is checked first).
- `TestNoSummaryBlocks` → `1, "no puppet last_run_summary.yaml"`.
- `TestFirstExistingSummaryWins`: a clean summary in `/opt/puppetlabs/puppet/public/` and a failed one in `/var/cache/puppet/state/` → 0.
- `TestStaleRunBlocks`: `last_run` 2h01m old, `maxAge` 2h → `1, "puppet last run was 2h1m0s ago (more than 2h0m0s)"`.
- `TestFailuresBlock`: table over `resources.failed: 1`, `resources.failed_to_restart: 2`, `events.failure: 1` → `1, "puppet last run had failures"`.
- `TestSummaryWithoutSectionsBlocks`: a summary with only `version:` and `time:` → 1, reason starts `puppet last_run_summary.yaml: `.

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./contrib/...`
Expected: build failure (undefined `Finish`, `check`, `parseSummary`).

- [ ] **Step 3: Implement**

`hookexit.go` as in Interfaces. `summary.go`: `func parseSummary(r io.Reader) (Summary, error)` for the subset Puppet writes: top-level `key:` lines, two-space-indented `key: value` scalars beneath them, a leading `---`. It requires the `resources` section (with `failed`, `failed_to_restart`), the `events` section (with `failure`) and `time.last_run`. `check.go` searches the four summary paths of §7.9 under `root`, in order. `main.go` reads `PUPPET_MAX_AGE` (default `2h`; a bad value gives `1, "PUPPET_MAX_AGE: <err>"`).

`puppet.hook`:
```ini
[Hook]
Description=Puppet's last run is fresh and clean
Phase=precondition
ExecStart=/usr/libexec/reboot-orchestrator/puppet
EnvironmentFile=-/etc/reboot-orchestrator/contrib/puppet.env
```

- [ ] **Step 4: Run the tests**

Run: `go test ./contrib/... && go vet ./...`
Expected: PASS.

- [ ] **Step 5: Commit**

`git add contrib/internal contrib/puppet && git commit -m "contrib: Puppet precondition"`

---

### Task 2: The Docker precondition

**Files:**
- Create: `contrib/docker/main.go`, `contrib/docker/check.go`, `contrib/docker/check_test.go`, `contrib/docker/docker.hook`

**Interfaces:**
- Consumes: `hookexit` (Task 1).
- Produces: `func check(ctx context.Context, root, label string, timeout time.Duration) (int, string)`. It talks to `root+/run/docker.sock` with an `http.Client` whose transport dials that Unix socket, and calls `GET http://docker/containers/json?filters={"label":["<label>"]}` (unversioned path, running containers only).

- [ ] **Step 1: Write the failing tests**

The tests serve a fake Engine API with `httptest` on a listener at `<tmp>/run/docker.sock`, and create `<tmp>/usr/bin/dockerd` as needed:
- `TestNoDockerdPasses`: neither `/usr/bin/dockerd` nor `/usr/sbin/dockerd` exists → `0, ""`, and no request is sent.
- `TestLabelledContainerBlocks`: the server checks that the `filters` query equals `{"label":["reboot-orchestrator.block=true"]}` and returns `[{"Names":["/db"]},{"Names":["/cache"]}]` → `1, "blocked by container cache, db"` (sorted, leading `/` dropped).
- `TestNoMatchPasses`: `[]` → 0.
- `TestDaemonDownBlocks`: dockerd exists, the socket is missing → 1, reason starts `docker: `. A socket file whose listener has been closed gives the same.
- `TestAPIErrorBlocks`: HTTP 500 → `1, "docker: HTTP 500"`.
- `TestHungDaemonBlocks`: the handler sleeps past a 100ms `timeout` → 1, reason starts `docker: `.
- `TestInvalidLabelBlocks` (in `main_test.go` via `parseLabel(string) (string, error)`): `""`, `"=x"` and `"a b"` give errors; `"k"` and `"k=v"` pass.

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./contrib/docker/`
Expected: build failure.

- [ ] **Step 3: Implement** as in Interfaces. `main.go` reads `DOCKER_BLOCK_LABEL` (default `reboot-orchestrator.block=true`) and uses a 60s timeout. `docker.hook`: `Description=No running container opts out of reboots`, `Phase=precondition`, `ExecStart=/usr/libexec/reboot-orchestrator/docker`, `EnvironmentFile=-/etc/reboot-orchestrator/contrib/docker.env`, and no `Condition`.

- [ ] **Step 4: Run the tests**

Run: `go test ./contrib/docker/`
Expected: PASS.

- [ ] **Step 5: Commit**

`git add contrib/docker && git commit -m "contrib: Docker precondition"`

---

### Task 3: The Prometheus-alert precondition

**Files:**
- Create: `contrib/prometheus-alerts/main.go`, `contrib/prometheus-alerts/check.go`, `contrib/prometheus-alerts/check_test.go`, `contrib/prometheus-alerts/prometheus-alerts.hook`

**Interfaces:**
- Consumes: `hookexit` (Task 1).
- Produces:
  - `type settings struct { URL *url.URL; Selector, Ignore string; Timeout time.Duration }`
  - `func loadSettings(getenv func(string) string, hostname string) (settings, error)`: `PROMETHEUS_URL` is required and must be `http` or `https`. `PROMETHEUS_ALERT_SELECTOR` is required, and `%H` in it is replaced by `hostname`. `PROMETHEUS_ALERT_IGNORE` defaults to `RebootOrchestrator.*`. The timeout is 30s.
  - `func query(s settings) string` returns `ALERTS{alertstate="firing",<Selector>,alertname!~"<Ignore>"}`.
  - `func check(ctx context.Context, c *http.Client, s settings) (int, string)` calls `GET <URL>/api/v1/query?query=<query(s)>`.

- [ ] **Step 1: Write the failing tests**

The tests run against an `httptest.Server`:
- `TestFiringAlertsDefer`: the server checks that `query` equals `ALERTS{alertstate="firing",instance=~"web-1.*",alertname!~"RebootOrchestrator.*"}`, with the selector `instance=~"%H.*"` and hostname `web-1`. It returns a vector with alertnames `DiskFull`, `BackupRunning`, `DiskFull` → `75, "firing alerts: BackupRunning, DiskFull"`.
- `TestNoAlertsPass`: an empty vector → 0.
- `TestCredentialsSentAsBasicAuth`: the URL `http://reader:s3cret@<host>` → the server sees basic auth `reader`/`s3cret`.
- `TestReasonRedactsCredentials`: the same URL, against both a server answering 500 and a closed server (connection refused). The returned reason doesn't contain `s3cret` and starts `prometheus: `.
- `TestUnexpectedAnswerBlocks`: table over HTTP 200 with `{"status":"error","error":"bad"}`, `resultType: "matrix"`, a series without `alertname`, and non-JSON → 1 each.
- `TestUnreachableBlocks`: a 100ms timeout against a hanging handler → 1.
- `TestLoadSettings`: table. A missing URL, `ftp://x`, a missing or blank selector → error naming the variable. A custom `PROMETHEUS_ALERT_IGNORE` is used verbatim.

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./contrib/prometheus-alerts/`
Expected: build failure.

- [ ] **Step 3: Implement** as in Interfaces. Every error that reaches the reason is built from `URL.Redacted()`, never from the raw URL or the raw `*url.Error`. `main.go` takes the hostname from `os.Hostname()`.

`prometheus-alerts.hook`:
```ini
[Hook]
Description=No matching Prometheus alert is firing
Phase=precondition
ExecStart=/usr/libexec/reboot-orchestrator/prometheus-alerts
ConditionPathExists=/etc/reboot-orchestrator/contrib/prometheus-alerts.env
EnvironmentFile=/etc/reboot-orchestrator/contrib/prometheus-alerts.env
```

- [ ] **Step 4: Run the tests**

Run: `go test ./contrib/prometheus-alerts/`
Expected: PASS.

- [ ] **Step 5: Commit**

`git add contrib/prometheus-alerts && git commit -m "contrib: Prometheus-alert precondition"`

---

### Task 4: The logged-in-users precondition

**Files:**
- Create: `contrib/logged-in-users/main.go`, `contrib/logged-in-users/check.go`, `contrib/logged-in-users/logind.go`, `contrib/logged-in-users/check_test.go`, `contrib/logged-in-users/logged-in-users.hook`, `test/integration/contrib_test.go`

**Interfaces:**
- Consumes: `hookexit` (Task 1); godbus.
- Produces:
  - `type session struct { User, TTY, RemoteHost, Class, State string; Remote bool }`
  - `type sessionLister interface { Sessions(ctx context.Context) ([]session, error) }`. The real implementation in `logind.go` calls `org.freedesktop.login1.Manager.ListSessions`, then reads each session's `Name`, `TTY`, `Remote`, `RemoteHost`, `Class` and `State` properties.
  - `func check(ctx context.Context, root string, l sessionLister, wall func(msg string) error) (int, string)`
  - `const wallMessage = "reboot-orchestrator: a reboot is pending and waits until you log out. To reboot anyway: touch /run/reboot-orchestrator/allow-logged-in-users"`

- [ ] **Step 1: Write the failing tests**

The tests use a fake lister and record `wall` calls:
- `TestInteractiveSessionsDefer`: sessions for `alice` (TTY `pts/0`) and `bob` (Remote, RemoteHost `10.0.0.5`), both class `user`, state `active` → `75, "logged in: alice, bob"`. `wall` is called once, with `wallMessage`.
- `TestNonInteractiveSessionsIgnored`: class `manager`, class `background`, class `user` without TTY and not remote, class `user` in state `closing` → 0, and no `wall`.
- `TestOverrideFilePasses`: `<root>/run/reboot-orchestrator/allow-logged-in-users` exists, plus an interactive session → 0. The lister isn't called.
- `TestLogindErrorBlocks`: the lister fails → 1, reason starts `logind: `.
- `TestWallFailureStillDefers`: `wall` returns an error → still 75.

`contrib_test.go` (build tag `integration`): `TestLoggedInUsersNoSessions` runs the real binary in the core integration container, where no one is logged in, and expects exit 0.

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./contrib/logged-in-users/`
Expected: build failure.

- [ ] **Step 3: Implement** as in Interfaces. `main.go` runs `wall` as `exec.Command("wall", msg)`. `logged-in-users.hook`: `Description=No one is logged in`, `Phase=precondition`, `ExecStart=/usr/libexec/reboot-orchestrator/logged-in-users`. Add the helper's build and its `docker cp` to `test/integration/run.sh`, so `contrib_test.go` finds it at `/usr/libexec/reboot-orchestrator/logged-in-users` in the integration container.

- [ ] **Step 4: Run the tests**

Run: `go test ./contrib/... && test/integration/run.sh debian13`
Expected: PASS, including `TestLoggedInUsersNoSessions`.

- [ ] **Step 5: Commit**

`git add contrib/logged-in-users test/integration && git commit -m "contrib: logged-in-users precondition"`

---

### Task 5: Contrib packages

Superseded: `dependencies` is the unversioned `[reboot-orchestrator]` (spec amended).

**Files:**
- Modify: `.goreleaser.yaml`, `test/integration/run.sh`, `test/integration/package_test.go`
- Test: `test/integration/contrib_test.go`

**Interfaces:**
- Consumes: the four helpers and hook files (Tasks 1–4).
- Produces:
  - goreleaser build ids `puppet`, `docker`, `prometheus-alerts` and `logged-in-users`, each with `main: ./contrib/<id>`, `binary: <id>`, linux amd64/arm64, `CGO_ENABLED=0`.
  - nfpm ids of the same names, packages `reboot-orchestrator-puppet`, `reboot-orchestrator-docker`, `reboot-orchestrator-prometheus` (from build `prometheus-alerts`) and `reboot-orchestrator-logged-in-users`. Each has `ids: [<build>]`, `bindir: /usr/libexec/reboot-orchestrator`, `dependencies: ["reboot-orchestrator (= {{ .Version }})"]`, and its hook file at `/usr/lib/reboot-orchestrator/hooks/<hook>`. Maintainer, vendor, license and homepage are as for the core.
  - The core nfpm gets `ids: [reboot-orchestrator]`, and its build gets `id: reboot-orchestrator`.
  - The archives keep only the core binary.

- [ ] **Step 1: Write the failing package tests** in `contrib_test.go`, run in the package container after all packages are installed:
  - `TestContribHooksInstalled`: `/usr/lib/reboot-orchestrator/hooks/{puppet,docker,prometheus-alerts,logged-in-users}.hook` exist, and the four helpers in `/usr/libexec/reboot-orchestrator/` are executable.
  - `TestContribDryRunListsHooks`: with `/run/reboot-required` present, the output of `reboot-orchestrator run --dry-run --ignore-maintenance-window` contains `  puppet.hook — Puppet's last run is fresh and clean`, `  docker.hook — `, `  logged-in-users.hook — ` and `  skipped: prometheus-alerts.hook (ConditionPathExists=/etc/reboot-orchestrator/contrib/prometheus-alerts.env)`, and ends with `would not reboot: blocked: ` (the container has no Puppet).
  - `TestVerifyWithContrib`: `reboot-orchestrator verify` prints `ok`.

  Add the three to `package_tests` in `run.sh`.

- [ ] **Step 2: Run them to see them fail**

Run: `test/integration/run.sh debian13`
Expected: FAIL in `TestContribHooksInstalled`.

- [ ] **Step 3: Implement** the goreleaser changes. `run.sh` copies every `dist/*_"$arch".deb` into the package container and installs them all with one `apt-get install`. `TestRemoveCleansUp` purges the contrib packages before the core.

- [ ] **Step 4: Run the tests**

Run: `test/integration/run.sh debian12 ubuntu2604`
Expected: PASS.

- [ ] **Step 5: Commit**

`git add .goreleaser.yaml test/integration && git commit -m "Contrib packages"`

---

### Task 6: The apt repository, built and installed from in CI

**Files:**
- Create: `scripts/build-apt-repo.sh`
- Modify: `test/integration/run.sh`, `test/integration/Dockerfile.{debian12,debian13,ubuntu2404,ubuntu2604}`

**Interfaces:**
- Produces: `scripts/build-apt-repo.sh <debs-dir> <out-dir> <gpg-key-id>` (POSIX sh, `set -eu`; needs `apt-ftparchive` and `gpg`). It builds this tree:
  - `<out>/pool/main/<deb files>`
  - `<out>/dists/stable/main/binary-{amd64,arm64}/Packages` and `Packages.gz`, from `apt-ftparchive --arch <a> packages pool/main`, run from `<out>` so the paths are relative
  - `<out>/dists/stable/Release`, from `apt-ftparchive release` with `-o APT::FTPArchive::Release::{Origin=reboot-orchestrator,Label=reboot-orchestrator,Suite=stable,Codename=stable,Components=main,Architectures=amd64 arm64}`
  - `InRelease` (`gpg --clearsign`) and `Release.gpg` (`gpg -abs`), signed with `--local-user <key-id>`
  - `<out>/reboot-orchestrator-archive-keyring.gpg` (`gpg --export <key-id>`, binary)

  A missing tool, an empty debs dir, or a key that can't sign is an error.

- [ ] **Step 1: Change the package step of `run.sh` so it fails.** Instead of `apt-get install /*.deb`, the package container:
  1. generates a key: `gpg --batch --passphrase '' --quick-gen-key 'reboot-orchestrator CI <ci@invalid>' ed25519 sign never`;
  2. runs `scripts/build-apt-repo.sh /debs /repo <fingerprint>`;
  3. writes `deb [signed-by=/repo/reboot-orchestrator-archive-keyring.gpg] file:/repo stable main` to `/etc/apt/sources.list.d/reboot-orchestrator.list`;
  4. runs `apt-get update` and `apt-get install -y reboot-orchestrator reboot-orchestrator-puppet reboot-orchestrator-docker reboot-orchestrator-prometheus reboot-orchestrator-logged-in-users`.

- [ ] **Step 2: Run it to see it fail**

Run: `test/integration/run.sh debian13`
Expected: FAIL: the script is missing, and so are `gpg`/`apt-ftparchive` in the image.

- [ ] **Step 3: Implement** the script. Add `apt-utils gnupg` to each Dockerfile's `apt-get install`.

- [ ] **Step 4: Run all distros**

Run: `test/integration/run.sh`
Expected: PASS on all four. apt verifies `InRelease`; an unsigned repo would make `apt-get update` fail.

- [ ] **Step 5: Commit**

`git add scripts test/integration && git commit -m "apt repository, built and installed from in CI"`

---

### Task 7: Release workflow

**Files:**
- Create: `.github/workflows/release.yml`
- Modify: `.github/workflows/ci.yml`, `.goreleaser.yaml`, `test/integration/run.sh`

**Interfaces:**
- Consumes: `scripts/build-apt-repo.sh` (Task 6).
- Produces:
  - `ci.yml` also triggers `on: workflow_call`.
  - goreleaser gets a `signs:` entry for `artifacts: checksum`, with `signature: "${artifact}.asc"` and args `["--batch","--local-user","{{ .Env.GPG_FINGERPRINT }}","--output","${signature}","--armor","--detach-sign","${artifact}"]`.
  - `release.yml`, `on: push: tags: ['v*']`, `permissions: contents: read`, has three jobs:
    1. `ci`, which calls `./.github/workflows/ci.yml`.
    2. `release`, which needs `ci`, uses `environment: release` and `permissions: contents: write`. It checks out with `fetch-depth: 0`, then:
       - imports `secrets.RELEASE_SIGNING_KEY` with `gpg --batch --import` and sets `GPG_FINGERPRINT` from `vars.RELEASE_KEY_FINGERPRINT`;
       - runs `GOTOOLCHAIN=auto go run github.com/goreleaser/goreleaser/v2@v2.20.3 release --clean`;
       - downloads the `.deb` assets of the newest 5 releases with `gh release list --limit 5` and `gh release download --pattern '*.deb'`;
       - runs `scripts/build-apt-repo.sh`;
       - uploads the tree with `actions/upload-pages-artifact`.
    3. `pages`, which needs `release`, uses `environment: github-pages` and `permissions: pages: write, id-token: write`, and runs `actions/deploy-pages`.
  - `run.sh`'s snapshot build becomes `release --snapshot --clean --skip=archive,sign`: CI signs nothing with goreleaser, and its apt repo key lives inside the containers (Task 6).

- [ ] **Step 1: Validate the release config** without publishing:

  Run: `GOTOOLCHAIN=auto go run github.com/goreleaser/goreleaser/v2@v2.20.3 check`
  Expected: `1 configuration file(s) validated`.

  Then, with a throwaway key in a temporary `GNUPGHOME`:

  Run: `GPG_FINGERPRINT=<fp> GOTOOLCHAIN=auto go run github.com/goreleaser/goreleaser/v2@v2.20.3 release --snapshot --clean`
  Expected: `dist/checksums.txt.asc` exists, and `gpg --verify dist/checksums.txt.asc dist/checksums.txt` passes.

- [ ] **Step 2: Lint the workflows**

  Run: `go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.7 .github/workflows/*.yml`
  Expected: no findings. Every `uses:` is pinned to a SHA with its version as a comment, like the existing ones.

- [ ] **Step 3: Commit**

`git add .github .goreleaser.yaml test/integration/run.sh && git commit -m "Release workflow: GitHub Release, signed apt repository on Pages"`

---

### Task 8: arm64 runners and the runner probe

**Files:**
- Modify: `.github/workflows/ci.yml`

**Interfaces:**
- Produces: the `integration` matrix becomes `distro × runner`, with `runner: [ubuntu-latest, ubuntu-24.04-arm]` and `runs-on: ${{ matrix.runner }}`. `run.sh` already picks the `.deb` for the Docker host's architecture.

- [ ] **Step 1: Add the matrix** and push the branch as a draft PR.

- [ ] **Step 2: Read the probe result**

  Run: `gh pr checks <pr> --watch`
  Expected: either the arm64 jobs pass, or they fail or stay queued with GitHub's message that the runner is unavailable to this repository.

- [ ] **Step 3: If unavailable,** put `if: ${{ !github.event.repository.private || matrix.runner == 'ubuntu-latest' }}` on the job, with the comment `# arm64 runners: public repositories only; switched on at publication`. Record the result in the PR description, for the publication checklist in `docs/releasing.md` (Task 12).

- [ ] **Step 4: Commit**

`git add .github/workflows/ci.yml && git commit -m "CI: arm64 container tests"`

---

### Task 9: Alert rules

**Files:**
- Create: `contrib/prometheus/reboot-orchestrator.rules.yml`, `contrib/prometheus/reboot-orchestrator.rules.test.yml`
- Modify: `.github/workflows/ci.yml` (job `rules`)

**Interfaces:**
- Produces: group `reboot-orchestrator`, with five alerts:

| Alert | `expr` | `for` | `severity` |
|---|---|---|---|
| `RebootOrchestratorRebootOverdue` | `reboot_orchestrator_reboot_required == 1 and time() - reboot_orchestrator_reboot_required_since_timestamp_seconds > 7 * 86400` | 0 | warning |
| `RebootOrchestratorUnsuccessfulRuns` | `reboot_orchestrator_consecutive_unsuccessful_runs >= 3` | 0 | warning |
| `RebootOrchestratorHostDidNotReturnHealthy` | `(time() - reboot_orchestrator_last_reboot_timestamp_seconds > 3600) and ((reboot_orchestrator_last_reboot_timestamp_seconds > reboot_orchestrator_last_health_check_success_timestamp_seconds) or (reboot_orchestrator_last_reboot_timestamp_seconds unless reboot_orchestrator_last_health_check_success_timestamp_seconds)) or reboot_orchestrator_health_check_success == 0` | 10m | critical |
| `RebootOrchestratorPaused` | `reboot_orchestrator_paused == 1` | 24h | warning |
| `RebootOrchestratorMetricsStale` | `time() - node_textfile_mtime_seconds{file=~".*reboot-orchestrator-status\\.prom"} > 7200` | 0 | warning |

  Each alert's `summary` annotation names `{{ $labels.instance }}` and what to do. For `Paused` that's `reboot-orchestrator status` for the reason; for `HostDidNotReturnHealthy` it's `journalctl -u reboot-orchestrator-health-check`.

- [ ] **Step 1: Write the rule tests**: for each alert one series set that fires and one that doesn't. That includes `HostDidNotReturnHealthy` for a host whose health-check file has never been written, and `UnsuccessfulRuns` at exactly 2 and 3.

- [ ] **Step 2: Run them to see them fail**

  Run: `promtool test rules contrib/prometheus/reboot-orchestrator.rules.test.yml`
  Expected: FAIL (the rule file is missing).

- [ ] **Step 3: Write the rules.** Add the CI job `rules`. It downloads the latest Prometheus release tarball for linux-amd64, pinned in the workflow by version and sha256 (from the release's `sha256sums.txt`) with a comment that it's bumped by hand, and runs `promtool check rules` and `promtool test rules`.

- [ ] **Step 4: Run the tests**

  Run: `promtool check rules contrib/prometheus/reboot-orchestrator.rules.yml && promtool test rules contrib/prometheus/reboot-orchestrator.rules.test.yml`
  Expected: `SUCCESS`.

- [ ] **Step 5: Commit**

`git add contrib/prometheus .github/workflows/ci.yml && git commit -m "contrib: alert rules"`

---

### Task 10: Example drain hooks

**Files:**
- Create: `contrib/examples/swarm-auto-drain.hook`, `contrib/examples/swarm-auto-drain.sh`, `contrib/examples/elasticsearch.hook`, `contrib/examples/elasticsearch.sh`, `contrib/examples/examples_test.go`
- Modify: `.github/workflows/ci.yml` (shellcheck the examples in the `test` job)

**Interfaces:**
- Consumes: `hook.Parse` and `unitfile.Load` (core), used to parse the examples.
- Produces:
  - Both scripts take `drain` or `restore` as `$1`, need `curl` (and `jq` for ES), and read settings from env files named in their hook (`/etc/reboot-orchestrator/contrib/<name>.env`).
  - Each hook has `Phase=drain` and runs `ExecStart=/usr/local/libexec/<name>.sh drain` and `ExecRestore=/usr/local/libexec/<name>.sh restore`. The ES hook adds `TimeoutSec=30min`.
  - `swarm-auto-drain.sh`: `drain` sends `POST $SWARM_AUTO_DRAIN_URL/acquire` with `--max-time 600`. 200 → 0; 409 → 75 "no free reboot slot"; 503 → 75 "manager quorum"; anything else → 1. `restore` sends `POST /release`: 200 → 0, else 1.
  - `elasticsearch.sh` behaves as in §7.9, with `ES_URL` (userinfo allowed), `REQUIRE_REPLICAS` (default 1) and `ES_NODE_NAME` (default `$(hostname)`). It keeps the "allocation was already restricted" marker at `$STATE_DIRECTORY/allocation-restricted`. Restore waits up to 5 min for the node to rejoin, then exits 1 so the restore retry takes over.

- [ ] **Step 1: Write the failing tests** in `examples_test.go`. They skip if `curl` or `jq` is missing; CI has both. They run the scripts against `httptest` servers, with `STATE_DIRECTORY` set to a temp dir:
  - `TestExampleHooksParse`: both hooks load and parse as drain hooks with `ExecRestore`.
  - `TestSwarmDrainStatusMapping`: table 200→0, 409→75, 503→75, 408→1, 500→1.
  - `TestSwarmRestore`: the `/release` call is made, and 200→0.
  - `TestESDrainGreen`: green, every index replicated, allocation unset → exit 0. The server sees `PUT _cluster/settings` with `"cluster.routing.allocation.enable":"primaries"`, then `POST _flush`.
  - `TestESDrainNotGreenDefers`: yellow → 75, and no `PUT` is sent.
  - `TestESDrainUnreplicatedDefers`: an index with `rep` `0` → 75. With `REQUIRE_REPLICAS=0` → 0.
  - `TestESRestoreResetsAllocation`: the node is listed → `PUT` with `null`, then `wait_for_status=yellow` → 0.
  - `TestESRestoreKeepsPriorRestriction`: allocation was `none` before the drain → restore doesn't reset it, and the marker is removed after a successful restore.

- [ ] **Step 2: Run them to see them fail**

  Run: `go test ./contrib/examples/`
  Expected: FAIL (the files are missing).

- [ ] **Step 3: Write the hooks and scripts.** Add `shellcheck contrib/examples/*.sh scripts/*.sh` to the CI `test` job.

- [ ] **Step 4: Run the tests**

  Run: `go test ./contrib/examples/ && shellcheck contrib/examples/*.sh scripts/*.sh`
  Expected: PASS, and no shellcheck findings.

- [ ] **Step 5: Commit**

`git add contrib/examples .github/workflows/ci.yml && git commit -m "contrib: example drains for swarm-auto-drain and Elasticsearch"`

---

### Task 11: End-to-end VM test

**Files:**
- Create: `test/e2e/e2e_test.go` (build tag `e2e`), `test/e2e/images.txt`, `test/e2e/run.sh`
- Modify: `.github/workflows/ci.yml` (job `e2e`)

**Interfaces:**
- Consumes: the snapshot core `.deb` from goreleaser.
- Produces:
  - `images.txt`: one line per distro, `<distro> <url> <sha256>`, for the amd64 cloud images of Debian 12/13 (`genericcloud`) and Ubuntu 24.04/26.04 (`server-cloudimg`), pinned to the current serial at implementation time.
  - `run.sh <distro>`:
    1. downloads and verifies the image into `test/e2e/cache/`;
    2. creates a qcow2 overlay and a cloud-init seed with `cloud-localds`, carrying a generated SSH key and `ssh_pwauth: false`;
    3. starts `qemu-system-x86_64 -enable-kvm -m 2048 -smp 2 -nic user,hostfwd=tcp:127.0.0.1:2222-:22`;
    4. runs `go test -tags e2e ./test/e2e -run TestRebootLifecycle -timeout 20m` with `E2E_SSH_PORT`, `E2E_SSH_KEY` and `E2E_DEB`.
  - `TestRebootLifecycle`:
    1. starts the fake FleetLock server on `0.0.0.0:<free port>`; the guest reaches it as `10.0.2.2`. It records the endpoint of each request and answers 200.
    2. waits for SSH and cloud-init, installs the `.deb` with `apt-get install ./…`.
    3. writes `/etc/reboot-orchestrator/hooks/marker.hook`, a drain hook whose `ExecStart`/`ExecRestore` append `drain` and `restore` to `/var/lib/e2e-markers`.
    4. writes a config drop-in with `[FleetLock] URL=http://10.0.2.2:<port>`, `[Metrics] TextfileDirectory=/var/lib/e2e-textfile` and `PreRebootDelaySec=1s`.
    5. enables the timer, creates `/run/reboot-required`, records `boot_id`, and runs `reboot-orchestrator run --ignore-maintenance-window`.

- [ ] **Step 1: Write `TestRebootLifecycle`'s assertions.** After SSH is back:
  - `/proc/sys/kernel/random/boot_id` has changed;
  - `/var/lib/e2e-markers` is exactly `drain\nrestore\n`;
  - polling for up to 10 min, `/var/lib/e2e-textfile/reboot-orchestrator-health-check.prom` contains `reboot_orchestrator_health_check_success 1`;
  - the fake server saw `/v1/pre-reboot` before the reboot and `/v1/steady-state` after it;
  - `reboot-orchestrator status` reports no pending restore and no fleet lock held.

- [ ] **Step 2: Add the CI job `e2e`.** It runs on `ubuntu-latest` with `matrix.distro` over the four distros, PRs and `main`, and `timeout-minutes: 30`. Steps:
  - the KVM udev rule (`KERNEL=="kvm", GROUP="kvm", MODE="0666", OPTIONS+="static_node=kvm"`, then `udevadm control --reload-rules && udevadm trigger --name-match=kvm`);
  - `test -w /dev/kvm || { echo "no KVM on this runner"; exit 1; }` as the probe;
  - `apt-get install qemu-system-x86 cloud-image-utils`;
  - `actions/cache` of `test/e2e/cache`, keyed on `hashFiles('test/e2e/images.txt')`;
  - the goreleaser snapshot build (`release --snapshot --clean --skip=archive,sign`);
  - `test/e2e/run.sh ${{ matrix.distro }}`.

- [ ] **Step 3: Push and read the probe.** If the KVM probe fails while the repo is private, put `if: ${{ !github.event.repository.private }}` on the job, with the comment `# needs KVM: public repositories only; switched on at publication`. Record the result in the PR description.

  Run: `gh pr checks <pr> --watch`
  Expected: `e2e (<distro>)` passes for all four, or is switched off with the condition above.

- [ ] **Step 4: Commit**

`git add test/e2e .github/workflows/ci.yml && git commit -m "End-to-end VM test: a real reboot"`

---

### Task 12: User docs

**Files:**
- Create: `README.md`, `docs/configuration.md`, `docs/hooks.md`, `docs/contrib.md`, `docs/operations.md`, `docs/releasing.md`
- Modify: `.gitignore` (add `test/e2e/cache/`, if Task 11 didn't)

**Interfaces:**
- Consumes: everything above. The docs point at code and config files instead of restating values that live there: defaults are named with the file that holds them, and versions aren't copied in.

- [ ] **Step 1: Write the docs** with the content listed in §7.12, each file a reader's page rather than a copy of the spec:
  - `README.md`: what it is (kured for systemd hosts) and the install from the apt repo, with the keyring and fingerprint placeholder `<FINGERPRINT>` that `releasing.md` says to fill in at publication. Then enabling the timer, pausing, and links to `docs/`.
  - `hooks.md`: it must say that precondition and health target members must be `Type=oneshot` without `RemainAfterExit=yes`.
  - `contrib.md`:
    - each package's variables with their defaults;
    - that the Prometheus env file can hold credentials, so it should be mode 0600;
    - kured's warning about filtering out the reboot's own alerts;
    - `pam_systemd inhibit=` (systemd ≥ 262);
    - how to load the rules;
    - `apt_upgrades_pending{origin=~".*-security.*"}` from `prometheus-node-exporter-collectors`;
    - the example drains and the tools they need.
  - `operations.md`:
    - an invalid config shows up only through `RebootOrchestratorMetricsStale`, not the unsuccessful-runs counter;
    - recovering a host that stayed up after a failed reboot call: reboot by hand, or `restore`, then start the stop units, then `release-lock`;
    - `release-lock --forget` and `forget-drain`, and when each is right.
  - `releasing.md`:
    - generating the key: an offline ed25519 primary key, certify-only, with a signing subkey that expires in 2 years;
    - storing the primary key in Bitwarden, and exporting only the subkey (`gpg --export-secret-subkeys`) into the `release` environment's `RELEASE_SIGNING_KEY` secret, with `RELEASE_KEY_FINGERPRINT` as an environment variable;
    - the environment's deployment rule for tags `v*`;
    - renewing and rotating the key;
    - the publication checklist: make the repo public, switch on Pages (source: GitHub Actions) and the jobs gated in Tasks 8 and 11, wait for them to pass once, fill in the fingerprint, push a signed tag `v0.1.0`.

- [ ] **Step 2: Check the commands and paths in the docs** against the code: every subcommand, flag, path, unit, metric and variable they mention exists.

  Run: `grep -oE 'reboot-orchestrator [a-z-]+( --[a-z-]+)?' README.md docs/*.md | sort -u`, then compare each with `reboot-orchestrator --help` and the contrib helpers' `--help`.
  Expected: no name in the docs that the code lacks.

- [ ] **Step 3: Commit**

`git add README.md docs .gitignore && git commit -m "User docs"`
