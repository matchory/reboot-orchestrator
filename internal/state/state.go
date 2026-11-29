// Package state persists the orchestrator's values, one file each, so they
// survive reboots.
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/matchory/reboot-orchestrator/internal/sysd"
)

// Store keeps its values under Dir, a real OS path. An absent file reads as
// the zero value; an unreadable or unparsable one is an error so callers fail
// closed.
type Store struct{ Dir string }

type DrainRecord struct {
	Hook    string
	Seq     int
	Restore sysd.ExecSpec
}

// Outcome is how the last run ended, kept for `status` whether or not
// metrics are written.
type Outcome struct {
	Outcome string `json:"outcome"`
	Reason  string `json:"reason"`
	At      int64  `json:"at"`
}

type pauseRecord struct {
	Reason string `json:"reason"`
	Since  int64  `json:"since"`
}

// The hook name becomes a file name, so only the validated form is allowed.
var hookName = regexp.MustCompile(`^[a-z0-9@._-]+\.hook$`)

func (s *Store) path(name string) string { return filepath.Join(s.Dir, name) }

func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
		return err
	}
	// The rename must be durable: this is written right before reboots.
	d, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	err = d.Sync()
	if cerr := d.Close(); err == nil {
		err = cerr
	}
	return err
}

// read returns ok=false for an absent file.
func (s *Store) read(name string) (data []byte, ok bool, err error) {
	data, err = os.ReadFile(s.path(name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

func (s *Store) remove(name string) error {
	if err := os.Remove(s.path(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (s *Store) readInt(name string) (int64, bool, error) {
	data, ok, err := s.read(name)
	if err != nil || !ok {
		return 0, false, err
	}
	v, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return 0, false, fmt.Errorf("state file %s: %w", name, err)
	}
	return v, true, nil
}

func (s *Store) getInt(name string) (int64, error) {
	v, _, err := s.readInt(name)
	return v, err
}

func (s *Store) setInt(name string, v int64) error {
	return writeAtomic(s.path(name), []byte(strconv.FormatInt(v, 10)+"\n"))
}

func (s *Store) ConsecutiveUnsuccessful() (int, error) {
	v, err := s.getInt("consecutive_unsuccessful")
	return int(v), err
}

func (s *Store) SetConsecutiveUnsuccessful(n int) error {
	return s.setInt("consecutive_unsuccessful", int64(n))
}

func (s *Store) LastReboot() (int64, error)  { return s.getInt("last_reboot") }
func (s *Store) SetLastReboot(v int64) error { return s.setInt("last_reboot", v) }
func (s *Store) ClearLastReboot() error      { return s.remove("last_reboot") }

func (s *Store) Announced() (int64, error)  { return s.getInt("announced") }
func (s *Store) SetAnnounced(v int64) error { return s.setInt("announced", v) }

func (s *Store) LastHealthOK() (int64, error)  { return s.getInt("last_health_ok") }
func (s *Store) SetLastHealthOK(v int64) error { return s.setInt("last_health_ok", v) }

func (s *Store) RequiredSince() (int64, error)  { return s.getInt("required_since") }
func (s *Store) SetRequiredSince(v int64) error { return s.setInt("required_since", v) }
func (s *Store) ClearRequiredSince() error      { return s.remove("required_since") }

// BootID is recorded before a reboot to tell afterwards that one happened.
func (s *Store) BootID() (string, error) {
	data, _, err := s.read("boot_id")
	return strings.TrimSpace(string(data)), err
}

func (s *Store) SetBootID(id string) error {
	return writeAtomic(s.path("boot_id"), []byte(id+"\n"))
}

func (s *Store) ClearBootID() error { return s.remove("boot_id") }

func (s *Store) LockHeld() (since int64, ok bool, err error) { return s.readInt("lock_held") }
func (s *Store) SetLockHeld(v int64) error                   { return s.setInt("lock_held", v) }
func (s *Store) ClearLockHeld() error                        { return s.remove("lock_held") }

func (s *Store) Paused() (reason string, since int64, ok bool, err error) {
	data, ok, err := s.read("paused")
	if err != nil || !ok {
		return "", 0, false, err
	}
	var r pauseRecord
	if err := json.Unmarshal(data, &r); err != nil {
		return "", 0, false, fmt.Errorf("state file paused: %w", err)
	}
	return r.Reason, r.Since, true, nil
}

func (s *Store) Pause(reason string, now int64) error {
	data, err := json.Marshal(pauseRecord{Reason: reason, Since: now})
	if err != nil {
		return err
	}
	return writeAtomic(s.path("paused"), data)
}

func (s *Store) Unpause() error { return s.remove("paused") }

func (s *Store) LastOutcome() (o Outcome, ok bool, err error) {
	data, ok, err := s.read("last_outcome")
	if err != nil || !ok {
		return Outcome{}, false, err
	}
	if err := json.Unmarshal(data, &o); err != nil {
		return Outcome{}, false, fmt.Errorf("state file last_outcome: %w", err)
	}
	return o, true, nil
}

func (s *Store) SetLastOutcome(o Outcome) error {
	data, err := json.Marshal(o)
	if err != nil {
		return err
	}
	return writeAtomic(s.path("last_outcome"), data)
}

func (s *Store) AddDrain(r DrainRecord) error {
	if !hookName.MatchString(r.Hook) {
		return fmt.Errorf("invalid hook name %q", r.Hook)
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return writeAtomic(s.path(filepath.Join("drained", r.Hook)), data)
}

func (s *Store) RemoveDrain(hook string) error {
	if !hookName.MatchString(hook) {
		return fmt.Errorf("invalid hook name %q", hook)
	}
	return s.remove(filepath.Join("drained", hook))
}

// Drains returns the records by Seq ascending.
func (s *Store) Drains() ([]DrainRecord, error) {
	dir := s.path("drained")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []DrainRecord
	for _, e := range entries {
		if !hookName.MatchString(e.Name()) {
			continue // in-flight temp files
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		var r DrainRecord
		if err := json.Unmarshal(data, &r); err != nil {
			return nil, fmt.Errorf("drain record %s: %w", e.Name(), err)
		}
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out, nil
}
