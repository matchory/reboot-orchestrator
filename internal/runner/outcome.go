package runner

import (
	"bufio"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/matchory/reboot-orchestrator/internal/config"
	"github.com/matchory/reboot-orchestrator/internal/metrics"
	"github.com/matchory/reboot-orchestrator/internal/state"
)

type Outcome string

const (
	Rebooting    Outcome = "rebooting"
	NotRequired  Outcome = "not_required"
	Paused       Outcome = "paused"
	Blocked      Outcome = "blocked"
	WindowClosed Outcome = "window_closed"
	Announced    Outcome = "announced"
	Failed       Outcome = "failed"
)

type Report struct {
	Outcome Outcome
	Reason  string
}

type stepResult int

const (
	proceed stepResult = iota
	tempFail
	stop
)

// RunMetricsFile is the textfile `run` writes; ParseLastOutcome reads it back.
const RunMetricsFile = "reboot-orchestrator-run.prom"

// updateCounter applies the run's outcome to the unsuccessful-runs streak.
// A blocked or failed run counts unless the sentinel said "not required" in
// this run; one that ended before the sentinel answered counts, so a config or
// sentinel failure cannot go unnoticed.
func updateCounter(st *state.Store, rep Report, sentinelNotRequired bool) error {
	switch rep.Outcome {
	case Rebooting, NotRequired, Paused:
		return st.SetConsecutiveUnsuccessful(0)
	case Blocked, Failed:
		if sentinelNotRequired {
			return nil
		}
		n, err := st.ConsecutiveUnsuccessful()
		if err != nil {
			// A corrupt counter restarts the streak rather than hiding it.
			n = 0
		}
		return st.SetConsecutiveUnsuccessful(n + 1)
	}
	return nil
}

func (r *Runner) recordOutcome(st *state.Store, rep Report) {
	o := state.Outcome{Outcome: string(rep.Outcome), Reason: rep.Reason, At: r.Clock.Now().Unix()}
	if err := st.SetLastOutcome(o); err != nil {
		r.log().Error("recording the outcome", "err", err)
	}
}

// writeMetrics also records the outcome in the state, where `status` finds
// it when metrics are off.
func (r *Runner) writeMetrics(cfg config.Config, st *state.Store, rep Report) {
	r.recordOutcome(st, rep)
	gauge := func(name, help string, v float64) metrics.Family {
		return metrics.Family{Name: name, Help: help, Samples: []metrics.Sample{{Name: name, Value: v}}}
	}
	fams := []metrics.Family{
		gauge("reboot_orchestrator_last_run_timestamp_seconds", "Last run", float64(r.Clock.Now().Unix())),
		{
			Name: "reboot_orchestrator_last_outcome",
			Help: "Outcome of the last run: rebooting, not_required, paused, blocked, window_closed, announced, failed",
			Samples: []metrics.Sample{{
				Name:   "reboot_orchestrator_last_outcome",
				Labels: [][2]string{{"outcome", string(rep.Outcome)}, {"reason", rep.Reason}},
				Value:  1,
			}},
		},
	}
	if n, err := st.ConsecutiveUnsuccessful(); err != nil {
		r.log().Error("reading unsuccessful runs counter", "err", err)
	} else {
		fams = append(fams, gauge("reboot_orchestrator_consecutive_unsuccessful_runs", "Runs in a row that ended blocked or failed with a reboot required", float64(n)))
	}
	if v, err := st.Announced(); err != nil {
		r.log().Error("reading announce time", "err", err)
	} else {
		fams = append(fams, gauge("reboot_orchestrator_announced_timestamp_seconds", "Last announce", float64(v)))
	}
	if v, err := st.LastReboot(); err != nil {
		r.log().Error("reading last reboot time", "err", err)
	} else {
		fams = append(fams, gauge("reboot_orchestrator_last_reboot_timestamp_seconds", "Last reboot started", float64(v)))
	}
	dir := ""
	if cfg.TextfileDirectory != "" {
		dir = r.Paths.Abs(cfg.TextfileDirectory)
	}
	if err := metrics.WriteTextfile(dir, RunMetricsFile, fams); err != nil {
		r.log().Error("writing metrics", "err", err)
	}
}

var (
	lastOutcomeRE = regexp.MustCompile(`^reboot_orchestrator_last_outcome\{outcome="((?:[^"\\]|\\.)*)",reason="((?:[^"\\]|\\.)*)"\} `)
	lastRunRE     = regexp.MustCompile(`^reboot_orchestrator_last_run_timestamp_seconds (\S+)`)
	unescaper     = strings.NewReplacer(`\\`, `\`, `\"`, `"`, `\n`, "\n")
)

// ParseLastOutcome reads the last run's outcome, reason and time back from
// the RunMetricsFile that writeMetrics produced; ok is false when it holds none.
func ParseLastOutcome(r io.Reader) (outcome, reason string, ts int64, ok bool, err error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		l := sc.Text()
		if m := lastOutcomeRE.FindStringSubmatch(l); m != nil {
			outcome, reason, ok = unescaper.Replace(m[1]), unescaper.Replace(m[2]), true
		} else if m := lastRunRE.FindStringSubmatch(l); m != nil {
			if f, perr := strconv.ParseFloat(m[1], 64); perr == nil {
				ts = int64(f)
			}
		}
	}
	return outcome, reason, ts, ok, sc.Err()
}
