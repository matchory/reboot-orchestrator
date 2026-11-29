// Package dbus is the sysd.Systemd that talks to systemd, logind and timedated
// over the system bus.
package dbus

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	sd "github.com/coreos/go-systemd/v22/dbus"
	godbus "github.com/godbus/dbus/v5"

	"github.com/matchory/reboot-orchestrator/internal/logging"
	"github.com/matchory/reboot-orchestrator/internal/sysd"
)

type systemd struct {
	bus  *godbus.Conn
	conn *sd.Conn
	log  *slog.Logger
}

// New connects to the system bus, logging to log (nil discards).
//
// It deliberately shares one godbus connection, not
// NewSystemConnectionContext: that would close the bus when ctx (the signal
// context) ends, while cleanup after a cancelled run still needs it; and Unref
// must come from the connection that took the AddRef.
func New(_ context.Context, log *slog.Logger) (sysd.Systemd, error) {
	bus, err := godbus.ConnectSystemBus()
	if err != nil {
		return nil, fmt.Errorf("connecting to the system bus: %w", err)
	}
	conn, err := sd.NewConnection(func() (*godbus.Conn, error) { return bus, nil })
	if err != nil {
		bus.Close()
		return nil, fmt.Errorf("connecting to systemd: %w", err)
	}
	return &systemd{bus: bus, conn: conn, log: logging.OrDiscard(log)}, nil
}

type execStartEx struct {
	Path  string
	Args  []string
	Flags []string
}

type execStart struct {
	Path             string
	Args             []string
	UncleanIsFailure bool
}

type environmentFile struct {
	Path          string
	IgnoreMissing bool
}

func prop(name string, v any) sd.Property {
	return sd.Property{Name: name, Value: godbus.MakeVariant(v)}
}

func (s *systemd) RunTransient(ctx context.Context, spec sysd.ExecSpec) (sysd.ExecResult, error) {
	if len(spec.Argv) == 0 {
		return sysd.ExecResult{}, fmt.Errorf("%s: empty command", spec.Unit)
	}
	props := []sd.Property{
		sd.PropType("oneshot"),
		prop("TimeoutStartUSec", uint64(spec.Timeout.Microseconds())),
		prop("CollectMode", "inactive-or-failed"),
		// Keeps the unit loaded after it exits until Unref, so its result can
		// still be read.
		prop("AddRef", true),
	}
	if len(spec.Env) > 0 {
		props = append(props, prop("Environment", spec.Env))
	}
	if spec.EnvironmentFile != "" {
		path, ignore := strings.CutPrefix(spec.EnvironmentFile, "-")
		props = append(props, prop("EnvironmentFiles", []environmentFile{{path, ignore}}))
	}
	if spec.User != "" {
		props = append(props, prop("User", spec.User))
	}
	if spec.Group != "" {
		props = append(props, prop("Group", spec.Group))
	}
	if spec.StateDirectory != "" {
		props = append(props, prop("StateDirectory", []string{spec.StateDirectory}))
	}

	ch := make(chan string, 1)
	exec := prop("ExecStartEx", []execStartEx{{spec.Argv[0], spec.Argv, []string{"no-env-expand"}}})
	_, err := s.conn.StartTransientUnitContext(ctx, spec.Unit, "fail", append(props, exec), ch)
	if err != nil && strings.Contains(err.Error(), "ExecStartEx") {
		// systemd < 247 has no ExecStartEx; $$ keeps ExecStart from expanding.
		args := make([]string, len(spec.Argv))
		for i, a := range spec.Argv {
			args[i] = strings.ReplaceAll(a, "$", "$$")
		}
		exec = prop("ExecStart", []execStart{{spec.Argv[0], args, true}})
		_, err = s.conn.StartTransientUnitContext(ctx, spec.Unit, "fail", append(props, exec), ch)
	}
	if err != nil {
		if ctx.Err() != nil {
			s.stopAndWait(spec.Unit)
			s.unref(spec.Unit)
		}
		return sysd.ExecResult{}, fmt.Errorf("starting %s: %w", spec.Unit, err)
	}
	defer s.unref(spec.Unit)

	// "failed" means the command ran and failed; anything else (canceled,
	// dependency, …) means it may never have run.
	if err := job(ctx, ch, "done", "failed"); err != nil {
		if ctx.Err() != nil {
			s.stopAndWait(spec.Unit)
		}
		return sysd.ExecResult{}, fmt.Errorf("%s: %w", spec.Unit, err)
	}
	var svc map[string]any
	for {
		unit, err := s.conn.GetUnitPropertiesContext(ctx, spec.Unit)
		if err == nil && !slices.Contains([]string{"activating", "deactivating"}, str(unit["ActiveState"])) {
			svc, err = s.conn.GetUnitTypePropertiesContext(ctx, spec.Unit, "Service")
		}
		if err != nil {
			if ctx.Err() != nil {
				s.stopAndWait(spec.Unit)
			}
			return sysd.ExecResult{}, err
		}
		if svc != nil {
			break
		}
		select {
		case <-time.After(100 * time.Millisecond):
		case <-ctx.Done():
			s.stopAndWait(spec.Unit)
			return sysd.ExecResult{}, ctx.Err()
		}
	}
	result := str(svc["Result"])
	res := sysd.ExecResult{ExitCode: int(i32(svc["ExecMainStatus"])), TimedOut: result == "timeout"}
	if result != "success" && res.ExitCode == 0 && !res.TimedOut {
		// It failed without an exit status (say Result=resources): not a pass.
		return sysd.ExecResult{}, fmt.Errorf("%s: result %s", spec.Unit, result)
	}
	return res, nil
}

func (s *systemd) unref(name string) {
	path := godbus.ObjectPath("/org/freedesktop/systemd1/unit/" + sd.PathBusEscape(name))
	err := s.bus.Object("org.freedesktop.systemd1", path).Call("org.freedesktop.systemd1.Unit.Unref", 0).Err
	if err != nil {
		s.log.Error("releasing transient unit", "unit", name, "err", err)
	}
}

// stopAndWait stops the unit regardless of the caller's context. The wait is
// bounded by the unit's TimeoutStopSec= (DefaultTimeoutStopSec= for our
// transient units), after which systemd kills it and the stop job ends.
func (s *systemd) stopAndWait(name string) {
	ch := make(chan string, 1)
	if _, err := s.conn.StopUnitContext(context.Background(), name, "replace", ch); err != nil {
		s.log.Error("stopping unit", "unit", name, "err", err)
		return
	}
	<-ch
}

// job waits for a job's result and errors unless it is one of accept. ch must
// be buffered: go-systemd blocks on delivering a result nobody reads.
func job(ctx context.Context, ch <-chan string, accept ...string) error {
	select {
	case r := <-ch:
		if !slices.Contains(accept, r) {
			return fmt.Errorf("job %s", r)
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func str(v any) string    { s, _ := v.(string); return s }
func strs(v any) []string { s, _ := v.([]string); return s }
func i32(v any) int32     { n, _ := v.(int32); return n }
func boolean(v any) bool  { b, _ := v.(bool); return b }

func (s *systemd) TargetWants(ctx context.Context, target string) ([]string, error) {
	p, err := s.conn.GetUnitPropertyContext(ctx, target, "Wants")
	if err != nil {
		return nil, err
	}
	return strs(p.Value.Value()), nil
}

func (s *systemd) Unit(ctx context.Context, name string) (sysd.UnitInfo, error) {
	p, err := s.conn.GetUnitPropertiesContext(ctx, name)
	if err != nil {
		return sysd.UnitInfo{}, err
	}
	if ls := str(p["LoadState"]); ls != "loaded" {
		return sysd.UnitInfo{}, fmt.Errorf("%s: load state %s", name, ls)
	}
	u := sysd.UnitInfo{Name: name, Description: str(p["Description"]), ActiveState: str(p["ActiveState"]), After: strs(p["After"]), Before: strs(p["Before"])}
	if !strings.HasSuffix(name, ".service") {
		return u, nil
	}
	svc, err := s.conn.GetUnitTypePropertiesContext(ctx, name, "Service")
	if err != nil {
		return sysd.UnitInfo{}, err
	}
	u.Type = str(svc["Type"])
	u.Result = str(svc["Result"])
	u.ExecMainStatus = int(i32(svc["ExecMainStatus"]))
	u.RemainAfterExit = boolean(svc["RemainAfterExit"])
	if u.User = str(svc["User"]); u.User == "root" || u.User == "0" {
		u.User = ""
	}
	return u, nil
}

func (s *systemd) StartUnitWait(ctx context.Context, name string) (sysd.UnitInfo, error) {
	ch := make(chan string, 1)
	if _, err := s.conn.StartUnitContext(ctx, name, "replace", ch); err != nil {
		return sysd.UnitInfo{}, fmt.Errorf("starting %s: %w", name, err)
	}
	if err := job(ctx, ch, "done", "failed"); err != nil {
		return sysd.UnitInfo{}, fmt.Errorf("starting %s: %w", name, err)
	}
	return s.Unit(ctx, name)
}

func (s *systemd) StopUnit(ctx context.Context, name string) error {
	ch := make(chan string, 1)
	if _, err := s.conn.StopUnitContext(ctx, name, "replace", ch); err != nil {
		return fmt.Errorf("stopping %s: %w", name, err)
	}
	if err := job(ctx, ch, "done"); err != nil {
		return fmt.Errorf("stopping %s: %w", name, err)
	}
	return nil
}

func (s *systemd) ResetFailed(ctx context.Context, name string) error {
	return s.conn.ResetFailedUnitContext(ctx, name)
}

// activeStates reads every unit's ActiveState= in one call; systemd lists a
// unit that does not exist as inactive.
func (s *systemd) activeStates(ctx context.Context, units []string) (map[string]string, error) {
	us, err := s.conn.ListUnitsByNamesContext(ctx, units)
	if err != nil {
		return nil, err
	}
	states := make(map[string]string, len(us))
	for _, u := range us {
		states[u.Name] = u.ActiveState
	}
	for _, u := range units {
		if _, ok := states[u]; !ok {
			return nil, fmt.Errorf("%s: not listed by systemd", u)
		}
	}
	return states, nil
}

// StopBatch starts a transient unit that conflicts with and is ordered after
// every unit, so their stop jobs form one transaction ordered by the units'
// own dependencies, and its start job ends once they have all stopped. On an
// error every unit that was active is reported, since its stop may be under
// way; restarting one that is still active is harmless.
func (s *systemd) StopBatch(ctx context.Context, units []string) ([]string, error) {
	states, err := s.activeStates(ctx, units)
	if err != nil {
		return nil, err
	}
	var active []string
	for _, u := range units {
		if st := states[u]; (sysd.IsUp(st) || st == "activating") && !slices.Contains(active, u) {
			active = append(active, u)
		}
	}
	if len(active) == 0 {
		return nil, nil
	}
	props := []sd.Property{
		sd.PropDescription("reboot-orchestrator stop batch"),
		sd.PropType("oneshot"),
		sd.PropExecStart([]string{"/bin/true"}, true),
		sd.PropConflicts(units...),
		sd.PropAfter(units...),
		prop("CollectMode", "inactive-or-failed"),
	}
	ch := make(chan string, 1)
	if _, err := s.conn.StartTransientUnitContext(ctx, sysd.StopBatchUnit, "replace", props, ch); err != nil {
		return active, fmt.Errorf("stop batch: %w", err)
	}
	if err := job(ctx, ch, "done"); err != nil {
		return active, fmt.Errorf("stop batch: %w", err)
	}
	states, err = s.activeStates(ctx, active)
	if err != nil {
		return active, err
	}
	var running []string
	for _, u := range active {
		if st := states[u]; !sysd.IsStopped(st) {
			running = append(running, u+" "+st)
		}
	}
	if len(running) > 0 {
		return active, fmt.Errorf("stop batch: still running: %s", strings.Join(running, ", "))
	}
	return active, nil
}

// StartUnits queues every start job before waiting, so systemd orders them by
// the units' own dependencies.
func (s *systemd) StartUnits(ctx context.Context, units []string) error {
	var errs []error
	chs := map[string]chan string{}
	for _, u := range units {
		ch := make(chan string, 1)
		if _, err := s.conn.StartUnitContext(ctx, u, "replace", ch); err != nil {
			errs = append(errs, fmt.Errorf("starting %s: %w", u, err))
			continue
		}
		chs[u] = ch
	}
	waitErrs := map[string]error{}
	var done []string
	for _, u := range units {
		if ch, ok := chs[u]; ok {
			if waitErrs[u] = job(ctx, ch, "done"); waitErrs[u] == nil {
				done = append(done, u)
			}
		}
	}
	var states map[string]string
	var statesErr error
	if len(done) > 0 {
		states, statesErr = s.activeStates(ctx, done)
	}
	for _, u := range units {
		if _, ok := chs[u]; !ok {
			continue
		}
		switch st := states[u]; {
		case waitErrs[u] != nil:
			errs = append(errs, fmt.Errorf("starting %s: %w", u, waitErrs[u]))
		case statesErr != nil:
			errs = append(errs, fmt.Errorf("starting %s: %w", u, statesErr))
		case !sysd.IsUp(st):
			errs = append(errs, fmt.Errorf("starting %s: %s", u, st))
		}
	}
	return errors.Join(errs...)
}

func names(us []sd.UnitStatus) []string {
	var out []string
	for _, u := range us {
		out = append(out, u.Name)
	}
	return out
}

func (s *systemd) FailedServices(ctx context.Context) ([]string, error) {
	us, err := s.conn.ListUnitsByPatternsContext(ctx, []string{"failed"}, []string{"*.service"})
	return names(us), err
}

func (s *systemd) TimerEnabledActive(ctx context.Context, name string) (bool, error) {
	p, err := s.conn.GetUnitPropertiesContext(ctx, name)
	if err != nil {
		return false, err
	}
	return strings.HasPrefix(str(p["UnitFileState"]), "enabled") && str(p["ActiveState"]) == "active", nil
}

func (s *systemd) logind() godbus.BusObject {
	return s.bus.Object("org.freedesktop.login1", "/org/freedesktop/login1")
}

func (s *systemd) Inhibitors(ctx context.Context) ([]sysd.Inhibitor, error) {
	var list []struct {
		What, Who, Why, Mode string
		UID, PID             uint32
	}
	if err := s.logind().CallWithContext(ctx, "org.freedesktop.login1.Manager.ListInhibitors", 0).Store(&list); err != nil {
		return nil, fmt.Errorf("listing inhibitors: %w", err)
	}
	var out []sysd.Inhibitor
	for _, i := range list {
		out = append(out, sysd.Inhibitor{What: i.What, Who: i.Who, Why: i.Why, Mode: i.Mode})
	}
	return out, nil
}

// sdLogindRootCheckInhibitors makes logind refuse root too while a block
// inhibitor is held.
const sdLogindRootCheckInhibitors = uint64(1) << 0

func (s *systemd) Reboot(ctx context.Context) error {
	// systemd < 257 lets root past root-held inhibitors anyway; there the
	// runner's Inhibitors() re-check guards.
	err := s.logind().CallWithContext(ctx, "org.freedesktop.login1.Manager.RebootWithFlags", 0, sdLogindRootCheckInhibitors).Err
	var derr godbus.Error
	if errors.As(err, &derr) && derr.Name == "org.freedesktop.DBus.Error.UnknownMethod" {
		return s.logind().CallWithContext(ctx, "org.freedesktop.login1.Manager.Reboot", 0, false).Err
	}
	return err
}

// ShuttingDown reports true if either source says so, even when the other
// cannot be read: logind and the bus may already be going away.
func (s *systemd) ShuttingDown(ctx context.Context) (bool, error) {
	var preparing bool
	v, lerr := s.property(ctx, "org.freedesktop.login1", "/org/freedesktop/login1", "org.freedesktop.login1.Manager", "PreparingForShutdown")
	if lerr == nil {
		var ok bool
		if preparing, ok = v.Value().(bool); !ok {
			lerr = errors.New("PreparingForShutdown: not a boolean")
		}
	}
	var stopping bool
	v, serr := s.property(ctx, "org.freedesktop.systemd1", "/org/freedesktop/systemd1", "org.freedesktop.systemd1.Manager", "SystemState")
	if serr == nil {
		st, ok := v.Value().(string)
		if !ok {
			serr = errors.New("SystemState: not a string")
		}
		stopping = st == "stopping"
	}
	if preparing || stopping {
		return true, nil
	}
	if err := errors.Join(lerr, serr); err != nil {
		return false, fmt.Errorf("reading the shutdown state: %w", err)
	}
	return false, nil
}

func (s *systemd) property(ctx context.Context, dest string, path godbus.ObjectPath, iface, name string) (godbus.Variant, error) {
	var v godbus.Variant
	err := s.bus.Object(dest, path).CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, iface, name).Store(&v)
	return v, err
}

func (s *systemd) NTPSynchronized(ctx context.Context) (bool, error) {
	var v godbus.Variant
	err := s.bus.Object("org.freedesktop.timedate1", "/org/freedesktop/timedate1").
		CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, "org.freedesktop.timedate1", "NTPSynchronized").Store(&v)
	if err != nil {
		return false, fmt.Errorf("reading NTP sync state: %w", err)
	}
	synced, ok := v.Value().(bool)
	if !ok {
		return false, errors.New("reading NTP sync state: not a boolean")
	}
	return synced, nil
}

func (s *systemd) ActiveUnits(ctx context.Context, patterns []string) ([]string, error) {
	if len(patterns) == 0 {
		return nil, nil // no patterns would list every unit
	}
	us, err := s.conn.ListUnitsByPatternsContext(ctx, []string{"active", "activating"}, patterns)
	return names(us), err
}
