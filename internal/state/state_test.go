package state

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/matchory/reboot-orchestrator/internal/sysd"
	"github.com/matchory/reboot-orchestrator/internal/testutil"
)

func TestStoreRoundTrip(t *testing.T) {
	s := &Store{Dir: filepath.Join(t.TempDir(), "state")}

	n, err := s.ConsecutiveUnsuccessful()
	testutil.Must(t, err)
	if n != 0 {
		t.Fatalf("absent = %d", n)
	}
	testutil.Must(t, s.SetConsecutiveUnsuccessful(3))
	if n, err = s.ConsecutiveUnsuccessful(); err != nil || n != 3 {
		t.Fatalf("got %d, %v", n, err)
	}

	type i64 struct {
		name  string
		get   func() (int64, error)
		set   func(int64) error
		clear func() error
	}
	for _, c := range []i64{
		{"LastReboot", s.LastReboot, s.SetLastReboot, s.ClearLastReboot},
		{"Announced", s.Announced, s.SetAnnounced, nil},
		{"LastHealthOK", s.LastHealthOK, s.SetLastHealthOK, nil},
		{"RequiredSince", s.RequiredSince, s.SetRequiredSince, s.ClearRequiredSince},
	} {
		if v, err := c.get(); err != nil || v != 0 {
			t.Fatalf("%s absent = %d, %v", c.name, v, err)
		}
		testutil.Must(t, c.set(1700000000))
		if v, err := c.get(); err != nil || v != 1700000000 {
			t.Fatalf("%s = %d, %v", c.name, v, err)
		}
		if c.clear != nil {
			testutil.Must(t, c.clear())
			testutil.Must(t, c.clear())
			if v, _ := c.get(); v != 0 {
				t.Fatalf("%s after clear = %d", c.name, v)
			}
		}
	}

	if id, err := s.BootID(); err != nil || id != "" {
		t.Fatalf("absent boot id = %q, %v", id, err)
	}
	testutil.Must(t, s.SetBootID("abc-123"))
	if id, err := s.BootID(); err != nil || id != "abc-123" {
		t.Fatalf("boot id = %q, %v", id, err)
	}
	testutil.Must(t, s.ClearBootID())
	testutil.Must(t, s.ClearBootID())
	if id, err := s.BootID(); err != nil || id != "" {
		t.Fatalf("boot id after clear = %q, %v", id, err)
	}

	if _, ok, err := s.LockHeld(); err != nil || ok {
		t.Fatalf("absent lock = %v, %v", ok, err)
	}
	testutil.Must(t, s.SetLockHeld(42))
	if since, ok, err := s.LockHeld(); err != nil || !ok || since != 42 {
		t.Fatalf("lock = %d, %v, %v", since, ok, err)
	}
	testutil.Must(t, s.ClearLockHeld())
	testutil.Must(t, s.ClearLockHeld())
	if _, ok, _ := s.LockHeld(); ok {
		t.Fatal("lock still held")
	}

	entries, _ := os.ReadDir(s.Dir)
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".tmp" {
			t.Fatalf("leftover %s", e.Name())
		}
	}
}

func TestCorruptFilesError(t *testing.T) {
	dir := t.TempDir()
	s := &Store{Dir: dir}
	for _, name := range []string{"consecutive_unsuccessful", "last_reboot", "announced", "last_health_ok", "required_since", "lock_held"} {
		testutil.Must(t, os.WriteFile(filepath.Join(dir, name), []byte("garbage\n"), 0o600))
	}
	testutil.Must(t, os.WriteFile(filepath.Join(dir, "paused"), []byte("{"), 0o600))
	if _, err := s.ConsecutiveUnsuccessful(); err == nil {
		t.Error("ConsecutiveUnsuccessful: no error")
	}
	if _, err := s.LastReboot(); err == nil {
		t.Error("LastReboot: no error")
	}
	if _, err := s.Announced(); err == nil {
		t.Error("Announced: no error")
	}
	if _, err := s.LastHealthOK(); err == nil {
		t.Error("LastHealthOK: no error")
	}
	if _, err := s.RequiredSince(); err == nil {
		t.Error("RequiredSince: no error")
	}
	if _, _, err := s.LockHeld(); err == nil {
		t.Error("LockHeld: no error")
	}
	if _, _, _, err := s.Paused(); err == nil {
		t.Error("Paused: no error")
	}
}

func TestConsecutiveUnsuccessfulOutOfRange(t *testing.T) {
	// A count no run could have written is corrupt, not a count.
	for _, v := range []string{"-1", "2147483648", "9223372036854775807"} {
		dir := t.TempDir()
		testutil.Must(t, os.WriteFile(filepath.Join(dir, "consecutive_unsuccessful"), []byte(v+"\n"), 0o600))
		if n, err := (&Store{Dir: dir}).ConsecutiveUnsuccessful(); err == nil {
			t.Errorf("%s: got %d, no error", v, n)
		}
	}
}

func TestUnreadableIsNotZero(t *testing.T) {
	dir := t.TempDir()
	// A directory where a value file belongs is unreadable, not absent.
	testutil.Must(t, os.Mkdir(filepath.Join(dir, "announced"), 0o700))
	if _, err := (&Store{Dir: dir}).Announced(); err == nil {
		t.Fatal("no error")
	}
}

func TestDrainRecordsOrdered(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	if d, err := s.Drains(); err != nil || len(d) != 0 {
		t.Fatalf("absent = %v, %v", d, err)
	}
	r2 := DrainRecord{Hook: "20-b.hook", Seq: 2, Restore: sysd.ExecSpec{Unit: "u2", Argv: []string{"/bin/true", "x y"}, Env: []string{"A=1"}}}
	r1 := DrainRecord{Hook: "10-a.hook", Seq: 1}
	r3 := DrainRecord{Hook: "30-c@x.hook", Seq: 10}
	for _, r := range []DrainRecord{r3, r2, r1} {
		testutil.Must(t, s.AddDrain(r))
	}
	got, err := s.Drains()
	testutil.Must(t, err)
	if !reflect.DeepEqual(got, []DrainRecord{r1, r2, r3}) {
		t.Fatalf("got %+v", got)
	}
	testutil.Must(t, s.RemoveDrain("20-b.hook"))
	testutil.Must(t, s.RemoveDrain("20-b.hook"))
	if got, _ = s.Drains(); len(got) != 2 {
		t.Fatalf("after remove: %+v", got)
	}
}

func TestDrainRejectsBadHookName(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	for _, h := range []string{"", "../x.hook", "a/b.hook", "A.hook", "x", ".hook/../y.hook", "a b.hook"} {
		if err := s.AddDrain(DrainRecord{Hook: h}); err == nil {
			t.Errorf("AddDrain(%q) accepted", h)
		}
		if err := s.RemoveDrain(h); err == nil {
			t.Errorf("RemoveDrain(%q) accepted", h)
		}
	}
}

func TestDrainsCorruptRecordErrors(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	testutil.Must(t, s.AddDrain(DrainRecord{Hook: "a.hook", Seq: 1}))
	testutil.Must(t, os.WriteFile(filepath.Join(s.Dir, "drained", "b.hook"), []byte("{"), 0o600))
	if _, err := s.Drains(); err == nil {
		t.Fatal("no error")
	}
}

func TestPauseUnpause(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	if _, _, ok, err := s.Paused(); err != nil || ok {
		t.Fatalf("absent = %v, %v", ok, err)
	}
	reason := "db \"migration\"\nline two"
	testutil.Must(t, s.Pause(reason, 500))
	r, since, ok, err := s.Paused()
	if err != nil || !ok || r != reason || since != 500 {
		t.Fatalf("got %q %d %v %v", r, since, ok, err)
	}
	testutil.Must(t, s.Unpause())
	testutil.Must(t, s.Unpause())
	if _, _, ok, _ := s.Paused(); ok {
		t.Fatal("still paused")
	}
}

func TestDrainsEqualSeqOrderedByName(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	for _, h := range []string{"c.hook", "a.hook", "b.hook"} {
		testutil.Must(t, s.AddDrain(DrainRecord{Hook: h, Seq: 1}))
	}
	got, err := s.Drains()
	testutil.Must(t, err)
	if len(got) != 3 || got[0].Hook != "a.hook" || got[1].Hook != "b.hook" || got[2].Hook != "c.hook" {
		t.Fatalf("got %+v", got)
	}
}

func TestLastOutcome(t *testing.T) {
	s := &Store{Dir: filepath.Join(t.TempDir(), "state")}
	if _, ok, err := s.LastOutcome(); ok || err != nil {
		t.Fatalf("absent: %v %v", ok, err)
	}
	want := Outcome{Outcome: "blocked", Reason: "a \"quoted\"\nreason", At: 1767315000}
	testutil.Must(t, s.SetLastOutcome(want))
	got, ok, err := s.LastOutcome()
	if err != nil || !ok || got != want {
		t.Fatalf("got %+v %v %v", got, ok, err)
	}
	testutil.Must(t, os.WriteFile(filepath.Join(s.Dir, "last_outcome"), []byte("{"), 0o644))
	if _, _, err := s.LastOutcome(); err == nil {
		t.Fatal("corrupt: no error")
	}
}

func TestPendingRestoresAndUnchangedInt(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	testutil.Must(t, s.AddDrain(DrainRecord{Hook: "b.hook", Seq: 1}))
	testutil.Must(t, s.AddDrain(DrainRecord{Hook: "a.hook", Seq: 2}))
	if got, err := s.PendingRestores(); err != nil || !slices.Equal(got, []string{"b.hook", "a.hook"}) {
		t.Fatalf("got %v %v", got, err)
	}
	testutil.Must(t, s.SetAnnounced(5))
	fi, err := os.Stat(filepath.Join(s.Dir, "announced"))
	testutil.Must(t, err)
	testutil.Must(t, s.SetAnnounced(5))
	if fi2, err := os.Stat(filepath.Join(s.Dir, "announced")); err != nil || !os.SameFile(fi, fi2) {
		t.Fatal("unchanged value rewritten")
	}
}
