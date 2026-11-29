package sentinel

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/matchory/reboot-orchestrator/internal/paths"
	"github.com/matchory/reboot-orchestrator/internal/state"
)

func runExit(code int, err error) func(context.Context, []string) (int, error) {
	return func(context.Context, []string) (int, error) { return code, err }
}

func TestSentinelPath(t *testing.T) {
	root := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(root, "var/run"), 0o755))
	p := paths.Paths{Root: root}

	res, err := Check(context.Background(), p, []string{"/var/run/reboot-required"}, nil, nil)
	if err != nil || res != NotRequired {
		t.Fatalf("absent: %v, %v", res, err)
	}
	must(t, os.WriteFile(filepath.Join(root, "var/run/reboot-required"), nil, 0o644))
	res, err = Check(context.Background(), p, []string{"/nope", "/var/run/reboot-required"}, nil, nil)
	if err != nil || res != Required {
		t.Fatalf("present: %v, %v", res, err)
	}
}

func TestSentinelStatErrorFailsClosed(t *testing.T) {
	root := t.TempDir()
	must(t, os.WriteFile(filepath.Join(root, "file"), nil, 0o644))
	// "file" is not a directory: stat gives ENOTDIR, not ErrNotExist.
	_, err := Check(context.Background(), paths.Paths{Root: root}, []string{"/file/x"}, nil, nil)
	if err == nil {
		t.Fatal("no error")
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestSentinelCommand(t *testing.T) {
	p := paths.Paths{Root: t.TempDir()}
	cmd := []string{"/bin/check"}
	for _, tc := range []struct {
		code    int
		want    Result
		wantErr bool
	}{{0, Required, false}, {1, NotRequired, false}, {2, 0, true}} {
		res, err := Check(context.Background(), p, nil, cmd, runExit(tc.code, nil))
		if (err != nil) != tc.wantErr || (!tc.wantErr && res != tc.want) {
			t.Errorf("exit %d: %v, %v", tc.code, res, err)
		}
	}
}

func TestSentinelCommandRunError(t *testing.T) {
	p := paths.Paths{Root: t.TempDir()}
	_, err := Check(context.Background(), p, nil, []string{"/bin/check"}, runExit(0, errors.New("boom")))
	if err == nil {
		t.Fatal("no error")
	}
}

func TestSentinelNothingConfigured(t *testing.T) {
	res, err := Check(context.Background(), paths.Paths{Root: t.TempDir()}, nil, nil, nil)
	if err != nil || res != NotRequired {
		t.Fatalf("%v, %v", res, err)
	}
}

func TestUpdateSinceKeepsFirstSighting(t *testing.T) {
	s := &state.Store{Dir: t.TempDir()}
	must(t, UpdateSince(s, Required, 100))
	must(t, UpdateSince(s, Required, 200))
	if v, _ := s.RequiredSince(); v != 100 {
		t.Fatalf("since = %d", v)
	}
	must(t, UpdateSince(s, NotRequired, 300))
	if v, _ := s.RequiredSince(); v != 0 {
		t.Fatalf("since = %d", v)
	}
}

func TestSentinelNilRunWithCommandErrors(t *testing.T) {
	_, err := Check(context.Background(), paths.Paths{Root: t.TempDir()}, nil, []string{"/bin/check"}, nil)
	if err == nil {
		t.Fatal("no error")
	}
}
