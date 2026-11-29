// Package metrics writes Prometheus textfile-collector files.
package metrics

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

type Sample struct {
	Name   string
	Labels [][2]string
	Value  float64
}

// Family is always a gauge.
type Family struct {
	Name, Help string
	Samples    []Sample
}

var (
	metricName   = regexp.MustCompile(`^[a-zA-Z_:][a-zA-Z0-9_:]*$`)
	labelName    = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
	labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)
	helpEscaper  = strings.NewReplacer(`\`, `\\`, "\n", `\n`)
)

// WriteTextfile is a no-op when dir is empty or missing. The file appears
// atomically so a scrape never reads a partial one, and durably: the
// "rebooting" metrics are written right before the reboot.
func WriteTextfile(dir, file string, fams []Family) error {
	if file == "" || file == "." || file == ".." || filepath.Base(file) != file {
		return fmt.Errorf("invalid textfile name %q", file)
	}
	for _, f := range fams {
		if !metricName.MatchString(f.Name) {
			return fmt.Errorf("invalid metric name %q", f.Name)
		}
		for _, s := range f.Samples {
			if !metricName.MatchString(s.Name) {
				return fmt.Errorf("invalid metric name %q", s.Name)
			}
			for _, l := range s.Labels {
				if !labelName.MatchString(l[0]) {
					return fmt.Errorf("invalid label name %q", l[0])
				}
			}
		}
	}
	if dir == "" {
		return nil
	}
	if fi, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	} else if !fi.IsDir() {
		return &fs.PathError{Op: "write", Path: dir, Err: errors.New("not a directory")}
	}

	var b strings.Builder
	for _, f := range fams {
		b.WriteString("# HELP " + f.Name + " " + helpEscaper.Replace(f.Help) + "\n")
		b.WriteString("# TYPE " + f.Name + " gauge\n")
		for _, s := range f.Samples {
			b.WriteString(s.Name)
			if len(s.Labels) > 0 {
				b.WriteByte('{')
				for i, l := range s.Labels {
					if i > 0 {
						b.WriteByte(',')
					}
					b.WriteString(l[0] + `="` + labelEscaper.Replace(l[1]) + `"`)
				}
				b.WriteByte('}')
			}
			b.WriteString(" " + strconv.FormatFloat(s.Value, 'g', -1, 64) + "\n")
		}
	}

	tmp, err := os.CreateTemp(dir, "."+file+".*.tmp")
	if err != nil {
		return err
	}
	_, err = tmp.WriteString(b.String())
	if err == nil {
		err = tmp.Chmod(0o644)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), filepath.Join(dir, file))
	}
	if err != nil {
		os.Remove(tmp.Name())
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = d.Sync()
	if cerr := d.Close(); err == nil {
		err = cerr
	}
	return err
}
