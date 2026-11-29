# reboot-orchestrator core Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An installable `.deb` whose binary, units and generator implement the spec's local lifecycle (config, hooks, targets, run, restore, health check, FleetLock, metrics, CLI), proven by unit tests, the ported conformance cases and integration tests against real systemd.

**Architecture:** One Go binary with subcommands; the generator is the same binary reached through a symlink and dispatched on `argv[0]`. Pure logic (unit-file parsing, config, windows, hooks, ordering, run sequence) talks to the system only through a `sysd.Systemd` interface, a `Clock` and a `paths.Paths` root, so every behaviour is unit-tested against fakes; the D-Bus implementation is tested in systemd containers.

**Tech Stack:** Go 1.26 (`go 1.26.0` in `go.mod`), `github.com/coreos/go-systemd/v22` v22.7.0 (`dbus`, `unit`), `github.com/godbus/dbus/v5` v5.2.4, stdlib `flag` for the CLI, nfpm via goreleaser for packages, GitHub Actions.

**Spec:** `docs/specs/2026-11-29-reboot-orchestrator-design.md`. Section numbers below (§7.4 etc.) refer to it.

**Scope:** This is plan 1 of 2. Plan 2 covers contrib (Puppet, Docker, Prometheus-alert, logged-in-user preconditions, apt collector, example drains, alert rules), the signed apt repository and release workflow, the end-to-end reboot VM test, and user docs.

## Global Constraints

- systemd ≥ 252; v1 targets Debian 12/13, Ubuntu 24.04/26.04, amd64 and arm64.
- One static binary (`CGO_ENABLED=0`). Direct dependencies: go-systemd and godbus only.
- Runs as root. No network access except the FleetLock client.
- Module path `github.com/matchory/reboot-orchestrator`; binary `reboot-orchestrator`; units, targets, paths, env vars and metric names exactly as in §7 (prefixes `reboot-orchestrator`, `REBOOT_ORCHESTRATOR_`, `reboot_orchestrator_`).
- Every gate fails closed: missing, unreadable or invalid input never leads to a reboot.
- No Matchory names, labels or hostnames in code, tests or packaging.
- GitHub Actions pinned by full commit SHA.
- Terminology as in §3 (precondition, drain, restore, stop, health check, paused, maintenance window, blocked).
- License header: none per file; `LICENSE` at the root is enough.

## Review Focus

1. **Hook arguments containing `$`, `%`, quotes or backslashes reach the hook verbatim** (no environment or specifier expansion). Test: Task 12 `TestTransientArgvVerbatim`.
2. **Hook names with `@`, `.` or `-` yield valid, collision-free transient unit names** (a raw `@` would make a template instance). Test: Task 4 `TestTransientUnitName`.
3. **A drain hook removed or masked between drain and reboot is still restored after boot**, from the restore command recorded at drain time. Test: Task 9 `TestRestoreUsesRecordedSpecWhenHookGone`.
4. **Two runs at once (timer plus a manual `run`)**: the second ends `blocked` with reason `another run in progress` and changes nothing. Test: Task 7 `TestConcurrentRunBlocked`.
5. **A hook running as `User=` can write its reason file.** Test: Task 12 `TestReasonFileWritableByHookUser`.

---

## File Structure

```
go.mod, go.sum
cmd/reboot-orchestrator/main.go        argv[0] dispatch, subcommand wiring
internal/paths/paths.go                Root-prefixed locations of every file/dir
internal/clock/clock.go                Clock interface, real + fake
internal/unitfile/                     unit-file syntax, search path, drop-ins, masking
internal/config/                       Config struct, defaults, parsing, validation, durations
internal/window/                       MaintenanceWindow parsing, occurrence lookup, OnCalendar
internal/hook/                         .hook parsing, discovery, conditions, cmdline, ordering, unit names
internal/sysd/systemd.go               Systemd interface + types
internal/sysd/fake/fake.go             Scriptable fake for tests
internal/sysd/dbus/                    Real implementation (go-systemd/godbus)
internal/state/                        State-dir files: counters, timestamps, pause, drain records, lock record
internal/metrics/                      Prometheus textfile writer
internal/sentinel/                     Reboot-required evaluation
internal/fleetlock/                    FleetLock client, app-specific node id
internal/runner/                       `run`: gates, preconditions, drains, stop, reboot, retry, outcomes
internal/postboot/                     `restore` and `health-check`
internal/generator/                    Timer drop-in from config
packaging/units/*.{service,timer,target}
packaging/reboot-orchestrator.conf
.goreleaser.yaml
test/integration/                      Container harness + tests (build tag `integration`)
.github/workflows/ci.yml
```

---

### Task 1: Module, CI and the unit-file loader

**Files:**
- Create: `go.mod`, `.github/workflows/ci.yml`, `internal/unitfile/parse.go`, `internal/unitfile/load.go`, `internal/unitfile/parse_test.go`, `internal/unitfile/load_test.go`

**Interfaces:**
- Produces:
  - `type Assignment struct { Section, Key, Value, File string; Line int }`
  - `type File struct { Name string; Sources []string; Assignments []Assignment; Masked bool }` with `func (f *File) Values(section, key string) []string` (applies empty-assignment reset: an empty value clears earlier values) and `func (f *File) Last(section, key string) (string, bool)`
  - `func Parse(r io.Reader, file string) ([]Assignment, error)` — sections `[X]`, `Key=Value`, `#`/`;` comments, trailing-backslash line continuation; errors carry `file:line`.
  - `func Load(name string, dirs []string, fsys fs.FS) (*File, error)` — `dirs` highest priority first; the first dir holding `name` wins (a symlink to `/dev/null` or an empty file ⇒ `Masked=true`, no assignments); drop-ins `name.d/*.conf` collected from every dir, a same-named drop-in in a higher dir hides lower ones, applied in file-name order after the main file. Returns `fs.ErrNotExist` if neither the main file nor any drop-in exists.
  - `func List(dirs []string, suffix string, fsys fs.FS) ([]string, error)` — distinct names ending in `suffix` across dirs, sorted bytewise.
  - `func LoadDropins(baseFile string, dropinDirs []string, fsys fs.FS) (*File, error)` — for config: `baseFile` (may be absent) then `*.conf` from `dropinDirs` merged across dirs by name (earlier dir hides later), sorted by file name.

CI runs on push and PR: `go vet ./...`, `go test ./...`, `CGO_ENABLED=0 go build ./cmd/...` on `ubuntu-latest`; the integration job is added in Task 12.

- [ ] **Step 1: Write the failing tests**

`TestParseBasic` (sections, comments, continuation), `TestParseErrorHasLine` (`"[Hook]\nnoequals\n"` → error containing `x.hook:2`), `TestLoadPriority` (same name in `/etc` and `/usr/lib` → `/etc` wins, `Sources` lists only it plus drop-ins), `TestLoadDropinsAllDirs` (`a.hook.d/10.conf` in `/usr/lib`, `a.hook.d/20.conf` in `/etc` both applied, 10 before 20), `TestLoadDropinHiding` (`10.conf` in both → only `/etc`'s), `TestLoadMaskedDevNull`, `TestLoadMaskedEmpty`, `TestValuesEmptyResets` (`After=a`, `After=`, `After=b` → `[b]`), `TestListSorted`, `TestLoadDropinsConfigOrder` (config drop-ins `/etc/…/50.conf` and `/usr/lib/…/10.conf`: 10 then 50; same name in both: `/etc` wins). Use `fstest.MapFS`; model the `/dev/null` symlink with `fstest.MapFile{Mode: fs.ModeSymlink, Data: []byte("/dev/null")}` and resolve it in `Load` by reading the link target through an interface the real `os.DirFS` wrapper also satisfies (`ReadLink(name) (string, error)`).

- [ ] **Step 2: Run** `go test ./internal/unitfile/` — Expected: FAIL (undefined).
- [ ] **Step 3: Implement** `parse.go` and `load.go` as specified; `go.mod` with the two dependencies; `ci.yml` with actions pinned by SHA.
- [ ] **Step 4: Run** `go test ./internal/unitfile/` — Expected: PASS.
- [ ] **Step 5: Commit** `git add -A && git commit -m "unitfile: parser, search path, drop-ins, masking; CI"`

---

### Task 2: Paths, clock, config and durations

**Files:**
- Create: `internal/paths/paths.go`, `internal/clock/clock.go`, `internal/config/duration.go`, `internal/config/config.go`, `internal/config/duration_test.go`, `internal/config/config_test.go`

**Interfaces:**
- Consumes: `unitfile.LoadDropins`, `unitfile.File`.
- Produces:
  - `type Paths struct{ Root string }` with methods returning Root-prefixed paths: `ConfigFile()` (`/etc/reboot-orchestrator/reboot-orchestrator.conf`), `ConfigDropinDirs()` (`/etc/…/reboot-orchestrator.conf.d`, `/run/…`, `/usr/lib/…` in that order), `HookDirs()` (`/etc/reboot-orchestrator/hooks`, `/run/reboot-orchestrator/hooks`, `/usr/local/lib/reboot-orchestrator/hooks`, `/usr/lib/reboot-orchestrator/hooks`), `StateDir()` (`/var/lib/reboot-orchestrator`), `RunDir()` (`/run/reboot-orchestrator`), `BootIDFile()` (`/proc/sys/kernel/random/boot_id`), `Abs(p string) string`. `FS() fs.FS` returns an `os.DirFS(Root or "/")` wrapper implementing `ReadLink`.
  - `type Clock interface { Now() time.Time; Sleep(ctx context.Context, d time.Duration) error }`; `clock.Real{}`; `clock.Fake{T time.Time}` whose `Sleep` advances `T` and records calls.
  - `func ParseDuration(s string) (time.Duration, error)` — systemd.time(7) spans: bare number = seconds; units `us`,`ms`,`s`/`sec`,`m`/`min`,`h`/`hr`,`d`; concatenations like `1h30min`; spaces allowed.
  - `type Config struct` with fields mirroring §7.2: `Windows []window.Spec (parsed at load); TimeZone *time.Location; RandomizedDelay *time.Duration (nil = default); RetryInterval, Cutoff (*time.Duration, nil = default), PreRebootDelay time.Duration; RequireHooks []string; SentinelPaths []string; SentinelCommand []string; Timeouts Timeouts /* Precondition, Drain, Health, HealthCheck; Ceilings() per phase */; FailOnFailedUnits bool; FleetLock struct{ URL string; Group string; LockReleaseDelay time.Duration }; TextfileDirectory string`
  - `func Default() Config` — `MaintenanceWindow=01:00 3h`, `TimeZone=UTC`, `RetryIntervalSec=5min`, `PreRebootDelaySec=40s`, `Path=/run/reboot-required`, timeouts `5min/30min/1min/10min`, `FailOnFailedUnits=yes`, `Group=default`, `LockReleaseDelaySec=0`.
  - `func Load(p paths.Paths) (Config, error)` — `Default()` overlaid with every assignment; unknown section or key, bad bool/duration/zone, `RequireHooks` value outside `precondition|drain|stop|health`, `Group` not matching `^[a-zA-Z0-9.-]+$` ⇒ error naming `file:line`. Window syntax is validated here by calling `window.Parse` (Task 3; until then a stub returning nil).
  - `func (c Config) CutoffDuration() time.Duration` — `Cutoff` or `Timeouts.Drain + PreRebootDelay`.

- [ ] **Step 1: Write the failing tests** — `TestParseDuration` table: `"40s"`→40s, `"5min"`→5m, `"1h30min"`→90m, `"30"`→30s, `"2 h"`→2h, `"x"`→error. `TestDefaultConfig` (values above). `TestLoadOverrides` (drop-in sets `PreRebootDelaySec=10s`, `RequireHooks=drain stop`). `TestLoadEmptyResetsList` (`Path=` then `Path=/a` → `[/a]`). `TestLoadUnknownKey` (`[Reboot]\nEnabled=no` → error containing `Enabled` and `file:line`). `TestLoadBadGroup` (`Group=a/b` → error). `TestCutoffDefault` (default → `30m40s`).
- [ ] **Step 2: Run** `go test ./internal/config/` — Expected: FAIL.
- [ ] **Step 3: Implement** the files as specified.
- [ ] **Step 4: Run** `go test ./internal/config/` — Expected: PASS.
- [ ] **Step 5: Commit** `"config: paths, clock, durations, config loading"`

---

### Task 3: Maintenance windows

**Files:**
- Create: `internal/window/window.go`, `internal/window/window_test.go`
- Modify: `internal/config/config.go` (replace the stub with `window.Parse`)

**Interfaces:**
- Produces:
  - `type Spec struct { Weekdays []time.Weekday /* empty = every day */; Hour, Minute int; Length time.Duration; Raw string }`
  - `func Parse(s string) (Spec, error)` — `[weekdays] HH:MM <duration>`; weekdays as systemd.time(7): `Mon`,`Mon..Fri`,`Sat,Sun`, combinations `Mon..Wed,Fri`; full names accepted; `Length` > 0 and ≤ 24h.
  - `type Occurrence struct { Start, End time.Time; Spec Spec }`
  - `func Current(specs []Spec, loc *time.Location, now time.Time) (Occurrence, bool)` — the occurrence with `Start <= now < End`; candidates start today or yesterday (local date in `loc`), weekday checked against the start day; `Start` = `time.Date(y,m,d,Hour,Minute,0,0,loc)` (Go normalises a non-existent DST time forward), `End = Start.Add(Length)`. If several match, the one with the latest `End`.
  - `func OnCalendar(s Spec, loc *time.Location) string` — e.g. `Mon..Fri *-*-* 01:00:00 Europe/Berlin`; every day ⇒ `*-*-* 01:00:00 UTC`.
  - `func DefaultRandomizedDelay(specs []Spec, reserve time.Duration) time.Duration` — shortest `Length` minus `reserve`, at least 0.

- [ ] **Step 1: Write the failing tests** — `TestParse` table (`"01:00 3h"`, `"Mon..Fri 23:00 4h"`, `"Sat,Sun 02:30 90min"`, bad: `"25:00 1h"`, `"01:00 0"`, `"01:00 25h"`, `"Funday 01:00 1h"`). `TestCurrentInside` (01:00 3h, now 02:00 UTC → Start 01:00, End 04:00). `TestCurrentOutside` (now 05:00 → false). `TestCurrentCrossesMidnight` (`Fri 23:00 4h`, now Sat 01:30 → Start Fri 23:00; same spec, now Sat 23:30 → false). `TestCurrentWeekdayOfStart` (`Mon 23:00 2h`, now Tue 00:30 → true). `TestCurrentDST` (Europe/Berlin, 2026-03-29 `02:30 1h` → Start 03:30 CEST, End 04:30 CEST). `TestOnCalendar` (two cases above). `TestDefaultRandomizedDelay` (`[3h, 2h]`, cutoff 30m40s → 1h29m20s; `[20min]` → 0).
- [ ] **Step 2: Run** `go test ./internal/window/` — Expected: FAIL.
- [ ] **Step 3: Implement**, and wire `config.Load` to validate windows with `window.Parse`.
- [ ] **Step 4: Run** `go test ./internal/window/ ./internal/config/` — Expected: PASS.
- [ ] **Step 5: Commit** `"window: maintenance windows, occurrences, OnCalendar"`

---

### Task 4: Hooks: parsing, discovery, command lines, ordering, unit names

**Files:**
- Create: `internal/hook/hook.go`, `internal/hook/discover.go`, `internal/hook/cmdline.go`, `internal/hook/order.go`, `internal/hook/unitname.go`, and `_test.go` for each

**Interfaces:**
- Consumes: `unitfile.Load`, `unitfile.List`, `config.ParseDuration`, `paths.Paths`.
- Produces:
  - `type Phase string` with constants `Precondition="precondition"`, `Drain="drain"`, `Stop="stop"`, `Health="health"`.
  - `type Hook struct { Name string /* "x.hook" or a unit name for target members */; Phase Phase; Description string; ExecStart, ExecRestore []string; Unit string; Timeout time.Duration /* LoadHooks fills in the phase ceiling when unset */; After, Before []string; EnvironmentFile, User, Group string; FromTarget bool; Sources []string }`
  - `func SplitCommand(s string) ([]string, error)` — whitespace-separated words; `'…'` literal; `"…"` with escapes `\\ \" \' \n \t \$`; backslash escapes outside quotes; unterminated quote ⇒ error; empty ⇒ error. `$` and `%` stay literal.
  - `func Parse(f *unitfile.File, ceilings map[Phase]time.Duration) (Hook, error)` — validates §7.3's table: required keys per phase, keys not allowed in a phase, `TimeoutSec` above the ceiling, unknown keys/sections, only section `[Hook]`.
  - `type Discovery struct { Hooks []Hook; Skipped []string /* condition false */ }`
  - `func Discover(p paths.Paths, ceilings map[Phase]time.Duration) (Discovery, error)` — `List(HookDirs, ".hook")`, names must match `^[a-z0-9@._-]+\.hook$`, masked hooks omitted, `ConditionPathExists=` evaluated (all must hold, `!` negates) against `p`; any invalid file ⇒ error naming it.
  - `func Order(hooks []Hook, known map[string]bool) ([]Hook, error)` — one phase; Kahn's algorithm over `After`/`Before` edges between members of `hooks`; among ready nodes the bytewise-smallest name goes first; an edge to a name in `known` (hooks and units of other phases) is ignored; an edge to a name in neither ⇒ error `After= names unknown x`; a cycle ⇒ error listing its members.
  - `func TransientUnitName(phase Phase, action, hookName string) string` — `reboot-orchestrator-<phase>-<action>-<escaped>.service`, `<escaped>` = hook name without `.hook`, escaped with `unit.UnitNameEscape`-compatible rules so `@` becomes `\x40`.

- [ ] **Step 1: Write the failing tests** — `TestSplitCommand` table: `/bin/a b c`→3 words; `/bin/sh -c 'echo "$X" 100%'` → `["/bin/sh","-c","echo \"$X\" 100%"]`; `runuser -u postgres -- psql -Atqc 'select 1'` → 6 words with `select 1` intact; `"a\tb"` escape; `'open` → error. `TestParseDrainRequiresRestore`, `TestParseStopOnlyUnit` (stop with `ExecStart=` → error), `TestParseTimeoutAboveCeiling` (drain `TimeoutSec=31min` → error), `TestParseUnknownKey`, `TestDiscoverMaskedOmitted`, `TestDiscoverConditionSkips` (`ConditionPathExists=!/etc/x` with `/etc/x` present → in `Skipped`), `TestDiscoverBadName` (`Foo.hook` → error), `TestDiscoverInvalidFails` (one bad file among good → error, no partial result). `TestOrderAfterBefore` (`b After=a`, `c Before=a` → `c,a,b`), `TestOrderTieByName`, `TestOrderCycle`, `TestOrderUnknownEdge`, `TestOrderKnownEdgeIgnored` (edge to a hook of another phase in `known` → no error). `TestTransientUnitName`: (`drain`,`start`,`es@node-1.hook`) → `reboot-orchestrator-drain-start-es\x40node\x2d1.service` (exact escaping as `systemd-escape`), and distinct inputs give distinct outputs (`a-b.hook` vs `a_b.hook`).
- [ ] **Step 2: Run** `go test ./internal/hook/` — Expected: FAIL.
- [ ] **Step 3: Implement** as specified.
- [ ] **Step 4: Run** `go test ./internal/hook/` — Expected: PASS.
- [ ] **Step 5: Commit** `"hook: parsing, discovery, command lines, ordering, unit names"`

---

### Task 5: The systemd boundary and its fake

**Files:**
- Create: `internal/sysd/systemd.go`, `internal/sysd/fake/fake.go`, `internal/sysd/fake/fake_test.go`

**Interfaces:**
- Produces (`package sysd`):
  - `type ExecSpec struct { Unit string; Argv []string; Env []string; EnvironmentFile, User, Group string; Timeout time.Duration; StateDirectory string }`
  - `type ExecResult struct { ExitCode int; TimedOut bool }`
  - `type UnitInfo struct { Name, Type, ActiveState, Result string; After, Before []string; ExecMainStatus int }`
  - `type Inhibitor struct { What, Who, Why, Mode string }`
  - `type Systemd interface {`
    - `RunTransient(ctx context.Context, s ExecSpec) (ExecResult, error)` — oneshot, `TimeoutStartSec=Timeout`, `CollectMode=inactive-or-failed`, `ExecStartEx` with flag `no-env-expand`, waits for exit.
    - `TargetWants(ctx context.Context, target string) ([]string, error)`
    - `Unit(ctx context.Context, name string) (UnitInfo, error)`
    - `StartUnitWait(ctx context.Context, name string) (UnitInfo, error)` — starts, waits for the job, returns the unit's state after it.
    - `StopUnit(ctx context.Context, name string) error`
    - `ResetFailed(ctx context.Context, name string) error`
    - `StopBatch(ctx context.Context, units []string) (stopped []string, err error)` — one transaction; `stopped` = units that were active before and are now inactive or failed.
    - `StartUnits(ctx context.Context, units []string) error` — starts every unit, waits for the jobs; the error names each unit that did not come back active.
    - `FailedServices(ctx context.Context) ([]string, error)`
    - `TimerEnabledActive(ctx context.Context, name string) (bool, error)`
    - `Inhibitors(ctx context.Context) ([]Inhibitor, error)`
    - `Reboot(ctx context.Context) error` — logind `Reboot(false)`.
    - `NTPSynchronized(ctx context.Context) (bool, error)`
    - `ActiveUnits(ctx context.Context, patterns []string) ([]string, error)` — units matching the globs in state `active` or `activating`.
  - `}`
  - `func BlocksShutdown(i Inhibitor) bool` — `What` contains `shutdown` (colon-separated list) and `Mode` is `block` or `block-weak`.
- Produces (`package fake`): `type Systemd struct` implementing the interface with scriptable fields: `Results map[string][]ExecResult` (per unit name, consumed in order; default exit 0), `OnRun func(ExecSpec) (ExecResult, error)` override, `Calls []string` (`"run <unit> <argv0>"`, `"stopbatch a,b"`, `"start a"`, `"reboot"`…), `Wants map[string][]string`, `Units map[string]UnitInfo`, `StopBatchFails bool`, `InhibitorsList []Inhibitor`, `RebootErr error`, `Failed []string`, `Synced bool`, `TimerOn bool`, `Active []string`.

- [ ] **Step 1: Write the failing tests** — `TestBlocksShutdown` table (`shutdown:sleep`/`block` → true, `shutdown`/`block-weak` → true, `shutdown`/`delay` → false, `sleep`/`block` → false). `TestFakeRecordsCalls` (run, stopbatch, reboot appear in order in `Calls`).
- [ ] **Step 2: Run** `go test ./internal/sysd/...` — Expected: FAIL.
- [ ] **Step 3: Implement** the interface, `BlocksShutdown`, and the fake.
- [ ] **Step 4: Run** `go test ./internal/sysd/...` — Expected: PASS.
- [ ] **Step 5: Commit** `"sysd: systemd boundary and fake"`

---

### Task 6: State, metrics, sentinel

**Files:**
- Create: `internal/state/state.go`, `internal/metrics/textfile.go`, `internal/sentinel/sentinel.go`, `_test.go` for each

**Interfaces:**
- Consumes: `paths.Paths`, `clock.Clock`.
- Produces:
  - `package state`: `type Store struct{ Dir string }` (`StateDir()`), each value one file, written atomically (tmp + rename), absent file = zero value:
    - `ConsecutiveUnsuccessful() int` / `SetConsecutiveUnsuccessful(int)`
    - `LastReboot() int64` / `SetLastReboot(int64)` / `ClearLastReboot()`; `Announced() int64` / `SetAnnounced(int64)`
    - `BootID() string` / `SetBootID(string)` (recorded before reboot)
    - `LastHealthOK() int64` / `SetLastHealthOK(int64)`
    - `RequiredSince() int64` / `SetRequiredSince(int64)` / `ClearRequiredSince()`
    - `Paused() (reason string, since int64, ok bool)` / `Pause(reason string, now int64)` / `Unpause()` — file `paused`
    - `type DrainRecord struct { Hook string; Seq int; Restore sysd.ExecSpec }`; `AddDrain(DrainRecord)`, `Drains() ([]DrainRecord, error)` sorted by `Seq` ascending, `RemoveDrain(hook string)` — files under `drained/`, JSON
    - `LockHeld() (since int64, ok bool)` / `SetLockHeld(int64)` / `ClearLockHeld()`
  - `package metrics`: `type Sample struct { Name string; Labels [][2]string; Value float64 }`, `type Family struct { Name, Help string; Samples []Sample }` (type always gauge), `func WriteTextfile(dir, file string, fams []Family) error` — no-op returning nil if `dir` is empty or missing; tmp file in `dir`, mode 0644, rename; label values escaped (`\`→`\\`, `"`→`\"`, newline→`\n`).
  - `package sentinel`: `type Result int` (`NotRequired`, `Required`); `func Check(ctx context.Context, p paths.Paths, paths []string, command []string, run func(ctx context.Context, argv []string) (int, error)) (Result, error)` — any existing path ⇒ Required; else if `command` set: exit 0 ⇒ Required, 1 ⇒ NotRequired, other or error ⇒ error. `func UpdateSince(s *state.Store, res Result, now int64)` — Required and no since ⇒ set `now`; NotRequired ⇒ clear.

- [ ] **Step 1: Write the failing tests** — `TestStoreRoundTrip` (every getter/setter pair), `TestDrainRecordsOrdered`, `TestPauseUnpause`. `TestWriteTextfileFormat` (golden output for one family with an escaped label `a"b\nc` → `a\"b\nc`), `TestWriteTextfileMissingDir` (nil error, nothing written), `TestWriteTextfileAtomic` (no `.tmp` left). `TestSentinelPath`, `TestSentinelCommand` (0 → Required, 1 → NotRequired, 2 → error), `TestSentinelCommandRunError` (error), `TestUpdateSinceKeepsFirstSighting` (Required at t=100 then t=200 → 100; NotRequired → cleared).
- [ ] **Step 2: Run** `go test ./internal/state/ ./internal/metrics/ ./internal/sentinel/` — Expected: FAIL.
- [ ] **Step 3: Implement** as specified.
- [ ] **Step 4: Run** the same — Expected: PASS.
- [ ] **Step 5: Commit** `"state, metrics textfile, reboot sentinel"`

---

### Task 7: `run`, part 1: gates, preconditions, window, dry run, outcomes

**Files:**
- Create: `internal/runner/outcome.go`, `internal/runner/runner.go`, `internal/runner/targets.go`, `internal/runner/gates.go`, `internal/runner/precondition.go`, `internal/runner/runner_test.go`, `internal/runner/testenv_test.go`

**Interfaces:**
- Consumes: Tasks 2–6.
- Produces:
  - `type Outcome string` constants `Rebooting="rebooting"`, `NotRequired="not_required"`, `Paused="paused"`, `Blocked="blocked"`, `WindowClosed="window_closed"`, `Announced="announced"`, `Failed="failed"`.
  - `type Options struct { DryRun, IgnoreWindow bool; Out io.Writer /* dry-run report */ }`
  - `type Runner struct { Paths paths.Paths; Sys sysd.Systemd; Clock clock.Clock; Log *slog.Logger; FleetLock FleetLocker /* nil if unconfigured; Task 8 */ }`
  - `type Report struct { Outcome Outcome; Reason string }`
  - `func (r *Runner) Run(ctx context.Context, o Options) Report` — never panics; the caller maps `Failed` to exit 1, everything else to exit 0.
  - `type stepResult int` internal: `proceed`, `tempFail`, `stop` (stop carries Outcome+Reason).
  - Metrics written at the end of every run (and before reboot, Task 8) to `reboot-orchestrator-run.prom`: `last_run_timestamp_seconds`, `last_outcome{outcome,reason}`, `consecutive_unsuccessful_runs`, `announced_timestamp_seconds`, `last_reboot_timestamp_seconds` (all `reboot_orchestrator_`-prefixed; HELP texts from §7.7). The outcome, reason and time also go to the state (`last_outcome`), also when metrics are off or the config is invalid; `status` reads it first. Counter rules: `blocked`/`failed` with a reboot required ⇒ +1; `rebooting`, `not_required`, `paused` ⇒ 0; `window_closed`, `announced` ⇒ unchanged.
  - Concurrency: `flock` on `RunDir()/run.lock` (non-blocking); held ⇒ `Blocked`, reason `another run in progress`, no metrics write.
  - Sequence implemented here: §7.4 steps 1–7 (pause, config, sentinel + `UpdateSince`, hook validation incl. target members from `TargetHooks`, `RequireHooks`, inhibitors, preconditions, window + cutoff). Steps 8–11 are a call to `r.commit(ctx, …)` that Task 8 implements; until then it returns `Report{Rebooting, "rebooting now"}` without side effects.
  - `func TargetHooks(ctx context.Context, sys sysd.Systemd, phase hook.Phase) ([]hook.Hook, error)` in `internal/runner/targets.go` (Task 9 reuses it) — members of `reboot-orchestrator-<phase>.target` via `TargetWants`, as `Hook{Name: unit, FromTarget: true, After/Before from Unit()}`; precondition and health members must have `Type == "oneshot"` else error.
  - Preconditions: `.hook` entries run via `RunTransient` (`Unit` = `TransientUnitName(precondition,"start",name)`, env `REBOOT_ORCHESTRATOR_PHASE=precondition`, `REBOOT_ORCHESTRATOR_ACTION=start`, `REBOOT_ORCHESTRATOR_REASON_FILE=<RunDir>/reason/<unit>`, `StateDirectory=reboot-orchestrator/hooks/<name>`, timeout = min(hook, ceiling)); target members via `StartUnitWait`, overrun ⇒ `StopUnit` + timeout; read `ExecMainStatus`; non-zero ⇒ `ResetFailed`. Reason: first line of the reason file, else `<phase> <hook> exited <rc>` / `<phase> <hook> killed after <n>s`. The reason file is created empty before each run, owned by the hook's `User` when set (Review Focus 5).
  - Retry: a `tempFail` in steps 5–7 (or 8, Task 8) sleeps `RetryInterval` and restarts at step 1 while `now + RetryInterval <= windowEnd - Cutoff`; else `WindowClosed` with the last reason; a run outside every window ends `Blocked` `outside the maintenance window` at once. With `IgnoreWindow` a `tempFail` ends `Blocked` with reason `temporary failure: <reason>` at once. Dry run never retries or sleeps.
  - Dry run prints, per phase, the ordered hook names with `(target)` for unit members, then `would reboot` or `would not reboot: <outcome>: <reason>`; writes no metrics or state.

- [ ] **Step 1: Write the test environment** — `testenv_test.go`: `newEnv(t) *env` with a temp root, default config file containing `MaintenanceWindow=01:00 3h` and `TextfileDirectory=/var/lib/node_exporter/textfile`, `/run/reboot-required` present, a `fake.Systemd`, `clock.Fake{T: 2026-01-02T01:30:00Z}`, and helpers `e.hook(name, body string)`, `e.run(opts) Report`, `e.metric(name) string`, `e.counter() int`.
- [ ] **Step 2: Write the failing tests** (conformance cases marked ✓ port `safe_reboot_test.sh`):
  - ✓ `TestNotRequired` — no sentinel ⇒ `not_required`, counter reset to 0.
  - ✓ `TestPausedResetsCounter` — counter 2, paused ⇒ `paused`, counter 0.
  - `TestInvalidConfigFails` — unknown key ⇒ `failed`, reason names the key.
  - ✓ `TestInvalidHookBlocks` — non-parsable hook ⇒ `blocked`, no hook ran.
  - ✓ `TestRequireHooksEmptyBlocks` — `RequireHooks=drain`, no drain ⇒ `blocked`.
  - `TestInhibitorRetries` — `block` inhibitor present first, gone on the second attempt ⇒ one `Sleep(5m)` then proceed.
  - ✓ `TestPreconditionFailBlocks` — exit 3 ⇒ `blocked`, reason `precondition x.hook exited 3`, no drain ran.
  - ✓ `TestPrecondition75Retries` — 75 then 0 ⇒ proceeds after one retry.
  - ✓ `TestPrecondition75UntilCutoff` — always 75 ⇒ `window_closed`; fake clock at last attempt ≤ 04:00 − 30m40s.
  - ✓ `TestReasonFromReasonFile` — hook writes `cluster yellow` to the reason file and other text to stdout ⇒ reason `precondition x.hook: cluster yellow`.
  - ✓ `TestPreconditionTimeout` — `ExecResult{TimedOut:true}` ⇒ `blocked`, reason `… killed after 300s`.
  - `TestTargetPreconditionMember` — `Wants["reboot-orchestrator-precondition.target"]=["db-ok.service"]`, `ExecMainStatus` 1 ⇒ `blocked`, `ResetFailed` called.
  - `TestTargetMemberNotOneshot` ⇒ `blocked`.
  - ✓ `TestOutsideWindowBlocks` — clock 05:00 ⇒ `blocked`, reason `outside the maintenance window`.
  - `TestCutoffBlocks` — clock 03:40 (20 min left < 30m40s) ⇒ `blocked`, reason contains `cutoff`.
  - ✓ `TestIgnoreWindow` — clock 12:00, `IgnoreWindow` ⇒ reaches commit.
  - `TestIgnoreWindowTempFailNoRetry` — precondition 75 ⇒ `blocked` `temporary failure: …`, no `Sleep`.
  - `TestDryRunChangesNothing` — output lists hooks per phase and `would reboot`; no metrics file, no state files, no drain call.
  - `TestConcurrentRunBlocked` (Review Focus 4) — hold the lock from the test ⇒ second run `blocked`, reason `another run in progress`, metrics file untouched.
  - `TestMetricsWrittenOnBlocked` — `last_outcome{outcome="blocked",reason="…"} 1`, counter +1.
- [ ] **Step 3: Run** `go test ./internal/runner/` — Expected: FAIL.
- [ ] **Step 4: Implement** as specified.
- [ ] **Step 5: Run** `go test ./internal/runner/` — Expected: PASS.
- [ ] **Step 6: Commit** `"runner: gates, preconditions, window, dry run, outcomes"`

---

### Task 8: `run`, part 2: fleet lock, drains, announce, stop, reboot

**Files:**
- Create: `internal/runner/commit.go`, `internal/runner/commit_test.go`, `internal/fleetlock/client.go`, `internal/fleetlock/nodeid.go`, `internal/fleetlock/client_test.go`, `internal/fleetlock/nodeid_test.go`

**Interfaces:**
- Consumes: Task 7's `Runner`, `stepResult`, retry loop; `state.DrainRecord`.
- Produces:
  - `package fleetlock`: `type Client struct { URL, Group, ID string; HTTP *http.Client }`; `func (c *Client) PreReboot(ctx context.Context) error`; `func (c *Client) SteadyState(ctx context.Context) error`; `type Error struct { Status int; Kind, Value string }` (from the JSON error body, `Kind` empty if unparsable). Request: `POST <URL>/v1/pre-reboot` or `/v1/steady-state`, header `fleet-lock-protocol: true`, `Content-Type: application/json`, body `{"client_params":{"id":"<ID>","group":"<Group>"}}`; 200 ⇒ nil; anything else ⇒ `*Error`. Request timeout 60s.
  - `func NodeID(machineID []byte /* 16 bytes from /etc/machine-id hex */) string` — HMAC-SHA256 with key = machine id bytes and message = app id bytes `a3f1c27e5b8d4e09b6c1d2e3f4a5b6c7` (hex, 16 bytes; frozen), first 16 bytes, then set `b[6] = b[6]&0x0f | 0x40`, `b[8] = b[8]&0x3f | 0x80`, lowercase hex without dashes (32 chars) — systemd's `sd_id128_get_machine_app_specific` semantics.
  - `package runner`: `type FleetLocker interface { PreReboot(ctx) error; SteadyState(ctx) error }`; `func (r *Runner) commit(ctx context.Context, …) (stepResult, Report)`.
  - Commit sequence (§7.4 steps 8–11):
    1. Fleet lock: `PreReboot` error ⇒ `tempFail`, reason `fleet lock: <Kind or HTTP status>`; success ⇒ `SetLockHeld(now)`; its abort action is `SteadyState` + `ClearLockHeld`.
    2. Drains in order: before each, resolve `User=`/`Group=` (reason file) so a bad user leaves no record, then `AddDrain(DrainRecord{Hook, Seq, Restore: ExecSpec for ExecRestore with ACTION=restore})` and push its restore on the abort stack; run `ExecStart` (ACTION=start). 0 ⇒ next. 75 ⇒ run abort stack, `tempFail`. Other/timeout ⇒ run abort stack, `Failed`. Abort: restores most-recent first via `RunTransient`, each followed by `RemoveDrain` on exit 0; failures logged; then the fleet-lock abort if held, but only when every restore exited 0, no drain record remains and `StartUnits` (steps 4–5) returned nil; otherwise the lock and its record stay, and the log says why.
    3. `SetAnnounced(now)`, write metrics with outcome `announced`, reason `gates passed`, `Clock.Sleep(PreRebootDelay)`.
    4. Stop set = `.hook` stop `Unit`s ∪ `TargetWants("reboot-orchestrator-stop.target")`; `StopBatch`; error ⇒ `StartUnits(stopped)`, abort stack, `Failed` `stop failed: <err>`.
    5. Inhibitors again (any blocking ⇒ treat as reboot refusal below). `SetBootID(current)`, `SetLastReboot(now)`, counter 0, metrics `rebooting`/`rebooting now`, then `Reboot`. Error ⇒ restore previous `LastReboot` (or clear) and previous counter, `StartUnits(stopped)`, abort stack, `Failed` `reboot refused: <err>` (counter then +1 on top of the previous streak).
  - Drain records stay after a successful `Reboot` call (restore after boot, Task 9).

- [ ] **Step 1: Write the failing tests** — fleetlock: `TestPreRebootRequest` (httptest server asserts method, path, header, exact JSON body; 200 ⇒ nil), `TestNon200IsError` (500 with `{"kind":"failed_lock","value":"x"}` ⇒ `*Error{Status:500, Kind:"failed_lock"}`), `TestNodeIDVersionBits` (version nibble 4, variant bits 10, 32 lowercase hex chars), `TestNodeIDDeterministic` (same input twice ⇒ same output; different machine id ⇒ different output). The cross-check against systemd itself is `TestNodeIDMatchesSystemd` in Task 12.
  Runner (✓ = conformance):
  - ✓ `TestHappyPathReboots` — `Calls` order: drain start, stopbatch, reboot; outcome `rebooting`; `last_reboot` and boot id recorded; drain record kept.
  - ✓ `TestAnnounceBeforeStop` — announce metric and `Sleep(40s)` happen before `stopbatch`.
  - ✓ `TestDrainFailRestoresItself` — drain exit 3 ⇒ its own restore runs, `failed`, no stop or reboot.
  - ✓ `TestDrainTimeoutRestores` — `TimedOut` ⇒ restore runs.
  - `TestDrain75RestoresAndRetries` — 75 then 0 ⇒ restore ran once, second attempt reboots.
  - ✓ `TestTwoDrainsSecondFailsBothRestoredReverse` — restores in order b, a.
  - ✓ `TestStopFailStartsStoppedAndRestores` — `StopBatchFails` with `stopped=[a]` ⇒ `start a`, restores, `failed`, no reboot.
  - ✓ `TestRebootRefusedRestoresEverything` — `RebootErr` ⇒ `start` of stopped units, restores, `failed`, `last_reboot` back to its previous value, counter previous+1.
  - ✓ `TestRebootRefusedFirstEverClearsLastReboot`.
  - ✓ `TestMetricsWrittenBeforeReboot` — `rebooting` metrics on disk at the time `Reboot` is called (check inside `OnRun`/reboot hook of the fake).
  - `TestInhibitorAppearsBeforeReboot` — inhibitor added during stop ⇒ treated as refusal.
  - `TestFleetLockBusyRetries` — `PreReboot` returns `*Error{500,"failed_lock"}` then nil ⇒ one retry, reason on the retry metric `fleet lock: failed_lock`.
  - `TestFleetLockReleasedOnDrainFail` — drain fails ⇒ `SteadyState` called, lock record cleared.
  - `TestStopSetIncludesTargetMembers` — stop hook `pg.service` plus target member `app.service` ⇒ one `stopbatch app.service,pg.service`.
- [ ] **Step 2: Run** `go test ./internal/runner/ ./internal/fleetlock/` — Expected: FAIL.
- [ ] **Step 3: Implement** as specified.
- [ ] **Step 4: Run** the same — Expected: PASS.
- [ ] **Step 5: Commit** `"runner: fleet lock, drains, announce, stop batch, reboot"`

---

### Task 9: `restore` and `health-check`

**Files:**
- Create: `internal/postboot/restore.go`, `internal/postboot/healthcheck.go`, `internal/postboot/postboot_test.go`

**Interfaces:**
- Consumes: `state.Store`, `sysd.Systemd`, `hook.Discover`/`Order`, `runner.TargetHooks`, `metrics`, `runner.FleetLocker`.
- Produces:
  - `type PostBoot struct { Paths paths.Paths; Sys sysd.Systemd; Clock clock.Clock; Log *slog.Logger; FleetLock runner.FleetLocker }`
  - `func (p *PostBoot) Restore(ctx context.Context) error` — `Drains()` in reverse `Seq`; each `RunTransient(record.Restore)` with unit name `TransientUnitName(drain,"restore",hook)`; exit 0 ⇒ `RemoveDrain`; retry the remaining set every 15s until `Timeouts.HealthCheck` (wall clock); error if any remain. Uses only the recorded spec, never the current hook file (Review Focus 3).
  - `func (p *PostBoot) HealthCheck(ctx context.Context) error` — §7.4 health check: (1) recorded boot id equals current ⇒ fail `reboot did not happen` (only when a `LastReboot` newer than `LastHealthOK` exists); (2) `Drains()` non-empty ⇒ fail `restore pending: <hooks>`; (3) attempt = failed services (if `FailOnFailedUnits`, excluding names starting `reboot-orchestrator-`) + health `.hook`s in order + `reboot-orchestrator-health.target` members (oneshot, `Result=="success"`); first failure ends the attempt; retry every 15s until `Timeouts.HealthCheck` (wall clock, sleeps count); (4) up to 8 × 15s waiting for `NTPSynchronized`, then record anyway; (5) success ⇒ `SetLastHealthOK(now)`, metrics `health_check_success 1` + timestamp to `reboot-orchestrator-health-check.prom`, then if `LockHeld`: `Sleep(LockReleaseDelay)`, `SteadyState`, `ClearLockHeld` (release error ⇒ returned, health result still recorded). Failure ⇒ metrics `0` with the previous timestamp, lock kept.

- [ ] **Step 1: Write the failing tests** (✓ ports `safe_reboot_postcheck_test.sh`):
  - `TestRestoreReverseOrderAndClears`.
  - `TestRestoreRetriesUntilSuccess` — fails twice then 0 ⇒ record removed, two `Sleep(15s)`.
  - `TestRestoreGivesUp` — always fails ⇒ error after `HealthCheck` timeout, record kept.
  - `TestRestoreUsesRecordedSpecWhenHookGone` (Review Focus 3) — record present, hook file deleted ⇒ the recorded argv runs.
  - ✓ `TestHealthFirstAttempt` — success metric 1, timestamp = now.
  - ✓ `TestHealthAlwaysFailsKeepsOldTimestamp` — metric 0, timestamp unchanged.
  - ✓ `TestHealthFirstBootFailTimestampZero`.
  - ✓ `TestHealthFailedServiceFails` — `Failed=["docker.service"]` ⇒ fail; `Failed=["reboot-orchestrator-drain-start-x.service"]` ⇒ ignored.
  - ✓ `TestHealthClockNeverSyncs` — 8 sleeps of 15s, then recorded.
  - ✓ `TestHealthOrderFirstFailureStops` — hooks a, b, c; b fails ⇒ c not run that attempt.
  - ✓ `TestHealthDeadlineWallClock` — each sleep advances 15s; with a 60s timeout ⇒ at most 5 attempts.
  - ✓ `TestHealthHookTimeoutFails`.
  - `TestHealthSameBootFails` — boot id unchanged after a recorded reboot ⇒ `reboot did not happen`.
  - `TestHealthRestorePendingFails`.
  - `TestHealthTargetMember` — `Result:"failed"` ⇒ fail.
  - `TestHealthReleasesLockAfterDelay` — `LockReleaseDelaySec=2min` ⇒ `Sleep(2m)` then `SteadyState`, record cleared; on health failure ⇒ no `SteadyState`.
- [ ] **Step 2: Run** `go test ./internal/postboot/` — Expected: FAIL.
- [ ] **Step 3: Implement** as specified.
- [ ] **Step 4: Run** `go test ./internal/postboot/ ./internal/runner/` — Expected: PASS.
- [ ] **Step 5: Commit** `"postboot: restore and health check"`

---

### Task 10: The generator

**Files:**
- Create: `internal/generator/generator.go`, `internal/generator/generator_test.go`

**Interfaces:**
- Consumes: `config.Load`, `window`.
- Produces: `func Generate(p paths.Paths, normalDir string) error` — writes `<normalDir>/reboot-orchestrator.timer.d/50-maintenance-window.conf`:
  ```ini
  [Timer]
  OnCalendar=<window.OnCalendar per window>
  RandomizedDelaySec=<seconds>
  AccuracySec=1s
  ```
  `RandomizedDelaySec` = config value or `window.DefaultRandomizedDelay(specs, cfg.CutoffDuration()+cfg.Timeouts.Precondition)` (preconditions run before the window gate), in whole seconds. Invalid config ⇒ the same file with `OnCalendar=*-*-* 00:00:00 UTC` and `RandomizedDelaySec=0`, a message on stderr, return nil (a generator failure must not break boot). Never writes outside `normalDir`.

- [ ] **Step 1: Write the failing tests** — `TestGenerateDefault` (golden: `OnCalendar=*-*-* 01:00:00 UTC`, `RandomizedDelaySec=8660` for 3h − 30m40s − 5min), `TestGenerateTwoWindowsTZ` (`Mon..Fri 23:00 4h` + `Sat,Sun 02:00 6h`, `TimeZone=Europe/Berlin` ⇒ two `OnCalendar=` lines), `TestGenerateExplicitDelay`, `TestGenerateInvalidFallsBack` (unknown key ⇒ fallback content, nil error).
- [ ] **Step 2: Run** `go test ./internal/generator/` — Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** — Expected: PASS.
- [ ] **Step 5: Commit** `"generator: timer drop-in from maintenance windows"`

---

### Task 11: CLI

**Files:**
- Create: `cmd/reboot-orchestrator/main.go`, `cmd/reboot-orchestrator/commands.go`, `cmd/reboot-orchestrator/main_test.go`

**Interfaces:**
- Consumes: everything above; `sysd/dbus.New(ctx, log) (sysd.Systemd, error)` from Task 12 (until then the test injects the fake through `var newSystemd = …`).
- Produces: `func main()`; dispatch: `filepath.Base(os.Args[0]) == "reboot-orchestrator-generator"` ⇒ `generator.Generate(paths.Paths{}, os.Args[1])`; else subcommands of §7.8, each `func cmdX(ctx context.Context, env *cliEnv, args []string) int`:
  - `run [--dry-run] [--ignore-maintenance-window]` → exit 1 iff `Failed`.
  - `restore`, `health-check` → exit 1 on error.
  - `status` → lines `timer: enabled|disabled`, `paused: no|yes (<reason>, since <RFC3339>)`, `reboot required: yes|no (since …)`, `maintenance window: <current occurrence or next start>`, `pending restores: <hooks or none>`, `last outcome: <outcome> (<reason>) at <time>`, `fleet lock: held since … | not held`.
  - `pause --reason <text>` (reason required, exit 2 without), `unpause`.
  - `release-lock [--forget]` → `SteadyState`, `ClearLockHeld`; `--forget` clears the record only, without a server. Takes the run lock non-blocking (held ⇒ exit 1 "run in progress").
  - `forget-drain <hook> | --all` → removes drain records without running their restore, with a warning; run lock as `release-lock`.
  - `verify [path…]` → no args: config + all hooks + target membership; args: each file parsed alone as config (`.conf`) or hook (`.hook`); prints `ok` or one error per line, exit 1 on any error.
  - `cat <name>` → each source of the merged hook, preceded by `# <path>`, like `systemctl cat`.
  - `metrics` → `reboot-orchestrator-status.prom`: `enabled` (`TimerEnabledActive("reboot-orchestrator.timer")`), `paused`, `reboot_required`, `reboot_required_since_timestamp_seconds` (0 when not required); also runs `sentinel.UpdateSince`.
  - `defer-while-active <glob>…` → `Sys.ActiveUnits(globs)`; any ⇒ write `deferred: <first unit> active` to `$REBOOT_ORCHESTRATOR_REASON_FILE`, exit 75; listing error ⇒ exit 1; none ⇒ 0.
  - Logging: `slog` text handler to stderr (journald captures it); the per-run summary as one record with attributes `REBOOT_ORCHESTRATOR_OUTCOME` and `REBOOT_ORCHESTRATOR_REASON`, written through the journal's native protocol when `$JOURNAL_STREAM` is set (go-systemd `journal.Send`), else as text.
  - Unknown subcommand or bad flags ⇒ usage on stderr, exit 2.

- [ ] **Step 1: Write the failing tests** — `TestDispatchGenerator` (argv[0] `/usr/lib/systemd/system-generators/reboot-orchestrator-generator` writes the drop-in into a temp dir), `TestRunExitCodes` (fake producing `blocked` ⇒ 0, `failed` ⇒ 1), `TestPauseRequiresReason`, `TestStatusOutput` (golden), `TestVerifyReportsErrors`, `TestCatShowsSources`, `TestDeferWhileActive` (active unit ⇒ 75 + reason text; none ⇒ 0), `TestUnknownCommand` (exit 2).
- [ ] **Step 2: Run** `go test ./cmd/...` — Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./...` — Expected: PASS.
- [ ] **Step 5: Commit** `"cli: subcommands and generator dispatch"`

---

### Task 12: Real systemd implementation and integration tests

**Files:**
- Create: `internal/sysd/dbus/dbus.go`, `test/integration/Dockerfile.{debian12,debian13,ubuntu2404,ubuntu2604}`, `test/integration/run.sh`, `test/integration/integration_test.go` (build tag `integration`)
- Modify: `.github/workflows/ci.yml` (matrix job over the four images)

**Interfaces:**
- Consumes: `sysd.Systemd`.
- Produces: `func New(ctx context.Context, log *slog.Logger) (sysd.Systemd, error)` over one shared godbus system-bus connection: go-systemd `dbus.NewConnection` on it for systemd (deliberately not `NewSystemConnectionContext`, which closes the bus when ctx, the signal context, ends while cleanup after a cancelled run still needs it; and a transient unit's `Unref` must come from the connection that took its `AddRef`), godbus for logind (`org.freedesktop.login1.Manager.ListInhibitors`, `.RebootWithFlags`, falling back to `.Reboot(false)`) and timedate1 (`NTPSynchronized`).
  - `StartUnits`: queues every start job, then waits for each; an error names each unit whose job did not end `done` or that is not active afterwards.
  - `RunTransient`: `StartTransientUnitContext(name, "fail", props, ch)` with `Type=oneshot`, `ExecStartEx` = `[(argv[0], argv, ["no-env-expand"])]`, `TimeoutStartUSec`, `CollectMode=inactive-or-failed`, `Environment`, `EnvironmentFiles`, `User`, `Group`, `StateDirectory`; wait for job and unit to leave `activating`; exit code from `ExecMainStatus`; `Result=="timeout"` ⇒ `TimedOut`. Fall back to `ExecStart` plus `$$`-escaping of `$` if `ExecStartEx` is rejected (systemd < 247 only; not expected on targets, keep the fallback tiny).
  - `StopBatch`: one transient oneshot `reboot-orchestrator-stop-batch.service` (`ExecStart=/bin/true`, `Conflicts=` and `After=` on every unit) started in mode `replace`, whose start job pulls stop jobs for all conflicting units into one transaction and ends once they have all stopped; wait; `stopped` = units active before and `inactive`/`failed` after; any still `active`/`deactivating` ⇒ error.
  - Containers: systemd as PID 1 (`--privileged`, `--cgroupns=host`, tmpfs `/run`), the binary and units installed from the build.

- [ ] **Step 1: Write the failing integration tests** (run in each container, via `go test -tags integration ./test/integration/`):
  - `TestTransientArgvVerbatim` (Review Focus 1) — hook `ExecStart=/usr/bin/printf %s|%s|%s '$HOME' "100%" 'a\b'` writes to a file; contents exactly `$HOME|100%|a\b`.
  - `TestReasonFileWritableByHookUser` (Review Focus 5) — hook with `User=nobody` writes its reason; run reports it.
  - `TestTransientTimeoutKills` — `sleep 60` with `TimeoutSec=2s` ⇒ `TimedOut`, no process left (`pgrep`).
  - `TestNoFailedUnitsLeft` — after a hook exits 3, `systemctl --failed` lists no `reboot-orchestrator-*` unit.
  - `TestStopBatchOrdersByAfter` — units `a.service` and `b.service` (`After=a.service`), each logging its stop time ⇒ b stops before a.
  - `TestStopBatchFailureReported` — a unit whose `ExecStop` hangs past `TimeoutStopSec=1s` counts as stopped (killed); a unit whose `ExecStop` never ends (`TimeoutStopSec=infinity`), stopped under a ctx deadline ⇒ error, and it is reported as stopped.
  - `TestTargetWantsAndOneshot` — enable a oneshot `WantedBy=reboot-orchestrator-precondition.target` ⇒ `TargetWants` lists it, `Unit().Type=="oneshot"`.
  - `TestInhibitorDetected` — `systemd-inhibit --what=shutdown --mode=block sleep 30 &` ⇒ `Inhibitors` returns a blocking one.
  - `TestNodeIDMatchesSystemd` — `fleetlock.NodeID(/etc/machine-id)` equals `systemd-id128 machine-id --app-specific=a3f1c27e5b8d4e09b6c1d2e3f4a5b6c7` with dashes removed.
  - `TestDryRunEndToEnd` — installed binary, one precondition hook, `reboot-orchestrator run --dry-run --ignore-maintenance-window` prints the hook and `would reboot`.
- [ ] **Step 2: Run** `test/integration/run.sh debian12` — Expected: FAIL (no implementation).
- [ ] **Step 3: Implement** `dbus.go`, the Dockerfiles and `run.sh` (build static binary, build image, run container, exec `go test` binary compiled with `-tags integration` inside).
- [ ] **Step 4: Run** `test/integration/run.sh` for all four images — Expected: PASS. Push and confirm the CI matrix is green with `gh run watch`.
- [ ] **Step 5: Commit** `"sysd/dbus: real systemd implementation; integration tests in systemd containers"`

---

### Task 13: Units, default config and packages

**Files:**
- Create: `packaging/units/reboot-orchestrator.service`, `reboot-orchestrator.timer`, `reboot-orchestrator-restore.service`, `reboot-orchestrator-health-check.service`, `reboot-orchestrator-metrics.service`, `reboot-orchestrator-metrics.timer`, `reboot-orchestrator-precondition.target`, `reboot-orchestrator-stop.target`, `reboot-orchestrator-health.target`; `packaging/reboot-orchestrator.conf`; `packaging/postinst`, `packaging/prerm`, `packaging/postrm`; `.goreleaser.yaml`; `test/integration/package_test.go`

**Interfaces:**
- Unit contents (beyond `Description=`):
  - `reboot-orchestrator.service`: `[Unit] After=network-online.target`, `Wants=network-online.target`; `[Service] Type=oneshot`, `ExecStart=/usr/bin/reboot-orchestrator run`. No `[Install]`.
  - Every service: `StateDirectory=reboot-orchestrator`; run, restore and health check also `RuntimeDirectory=reboot-orchestrator`, `RuntimeDirectoryPreserve=yes` (the directory holds operator hooks and drop-ins too).
  - `reboot-orchestrator.timer`: `[Timer]` with no `OnCalendar` (the generator's drop-in supplies it); `[Install] WantedBy=timers.target`.
  - `reboot-orchestrator-restore.service`: `After=network-online.target`, `Wants=network-online.target`; `Type=exec` (a long restore must not hold up boot), `ExecStart=/usr/bin/reboot-orchestrator restore`, `Restart=on-failure`, `RestartSec=5min`; `[Install] WantedBy=multi-user.target`.
  - `reboot-orchestrator-health-check.service`: `After=multi-user.target reboot-orchestrator-restore.service time-sync.target`; `Type=exec`, `RemainAfterExit=yes`, `ExecStart=/usr/bin/reboot-orchestrator health-check`, `Restart=on-failure`, `RestartSec=5min`; `[Install] WantedBy=multi-user.target`. With `Type=exec` it may start while restores run; it retries while a drain record remains.
  - `reboot-orchestrator-metrics.service`/`.timer`: `OnCalendar=hourly`, `RandomizedDelaySec=5min`; `[Install] WantedBy=timers.target`.
  - Targets: `RefuseManualStart=yes`, `RefuseManualStop=yes`, no `[Install]`.
- `packaging/reboot-orchestrator.conf`: every key of §7.2 commented out with its default and the comment text from the spec.
- Package (nfpm via goreleaser, `deb` for amd64 and arm64): binary to `/usr/bin/reboot-orchestrator`; symlink `/usr/lib/systemd/system-generators/reboot-orchestrator-generator` → `/usr/bin/reboot-orchestrator`; units to `/usr/lib/systemd/system/`; config as conffile at `/etc/reboot-orchestrator/reboot-orchestrator.conf`; empty dirs `/usr/lib/reboot-orchestrator/hooks`, `/etc/reboot-orchestrator/hooks`. `postinst`: `systemctl daemon-reload`; `systemctl enable --now reboot-orchestrator-metrics.timer`; `systemctl enable reboot-orchestrator-restore.service reboot-orchestrator-health-check.service`. Never touches `reboot-orchestrator.timer`. `prerm` on remove: disable and stop all units. `postrm`: `daemon-reload`.

- [ ] **Step 1: Write the failing test** — `test/integration/package_test.go` (`integration` tag), run in each container after `apt install ./dist/*.deb`:
  - `TestInstallLeavesTimerDisabled` — `systemctl is-enabled reboot-orchestrator.timer` ⇒ `disabled`; metrics timer `enabled`, restore and health-check `enabled`.
  - `TestGeneratorDropinPresent` — `systemctl cat reboot-orchestrator.timer` contains `OnCalendar=*-*-* 01:00:00 UTC`.
  - `TestTimerEnableShowsNextElapse` — after `systemctl enable --now reboot-orchestrator.timer`, `systemctl list-timers reboot-orchestrator.timer` shows a next elapse inside 01:00–04:00 UTC.
  - `TestVerifyCleanInstall` — `reboot-orchestrator verify` prints `ok`.
  - `TestRemoveCleansUp` — `apt remove` leaves no enabled unit.
- [ ] **Step 2: Run** `test/integration/run.sh` — Expected: FAIL (no package).
- [ ] **Step 3: Implement** the files and `.goreleaser.yaml` (`builds` with `CGO_ENABLED=0`, `nfpms` as above); extend `run.sh` to build with `goreleaser release --snapshot --clean` and install the matching `.deb`.
- [ ] **Step 4: Run** `test/integration/run.sh` for all four images — Expected: PASS; CI green.
- [ ] **Step 5: Commit** `"packaging: units, default config, deb packages"`

---

## Conformance map

Each case in the in-house tests and where it lives now (cases moved to plan 2's contrib are marked):

| In-house case | Here |
|---|---|
| kill switch absent / disarming ends the streak | `TestPausedResetsCounter` (pause replaces the switch) |
| nothing pending | `TestNotRequired` |
| past the window / attended run | `TestOutsideWindowBlocks`, `TestIgnoreWindow` |
| failed reboot after a drain runs the undo | `TestRebootRefusedRestoresEverything` |
| reboot command never returns: metrics already out | `TestMetricsWrittenBeforeReboot` |
| container label opt-out, no docker binary, swarm label | plan 2 (contrib Docker precondition) |
| failing check declines, names the hook | `TestPreconditionFailBlocks` |
| failing stop / second stop fails, first restarted | `TestStopFailStartsStoppedAndRestores` |
| reboot command fails: restarts, undos, last-reboot restored, streak +1 | `TestRebootRefusedRestoresEverything`, `TestRebootRefusedFirstEverClearsLastReboot` |
| stop order, reboot only after all stops | `TestStopBatchOrdersByAfter` (integration), `TestHappyPathReboots` |
| empty drain is fine; required phase empty declines | `TestHappyPathReboots`, `TestRequireHooksEmptyBlocks` |
| Puppet freshness, Puppet run in progress | plan 2 (contrib Puppet precondition) |
| deferring check: 75 retried, then passes | `TestPrecondition75Retries`, `TestDeferWhileActive` |
| embedded single quotes run verbatim | `TestSplitCommand`, `TestTransientArgvVerbatim` |
| hook directories fail closed | `TestInvalidHookBlocks`, `TestDiscoverInvalidFails` |
| 75 retries, 76 declines at once | `TestPrecondition75Retries`, `TestPreconditionFailBlocks` |
| reason from the reason line | `TestReasonFromReasonFile` |
| declining or killed drain runs its own undo | `TestDrainFailRestoresItself`, `TestDrainTimeoutRestores` |
| announce before stop | `TestAnnounceBeforeStop` |
| postcheck: all ten cases | Task 9 tests marked ✓ |
