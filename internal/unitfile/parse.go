// Package unitfile reads systemd-style unit files with search paths and drop-ins.
package unitfile

import (
	"bufio"
	"fmt"
	"io"
	"strings"
)

type Assignment struct {
	Section, Key, Value, File string
	Line                      int
}

type File struct {
	Name        string
	Sources     []string
	Assignments []Assignment
	Masked      bool
}

// Values returns the values of section/key in order; an empty assignment
// discards everything assigned before it.
func (f *File) Values(section, key string) []string {
	var out []string
	for _, a := range f.Assignments {
		if a.Section != section || a.Key != key {
			continue
		}
		if a.Value == "" {
			out = nil
			continue
		}
		out = append(out, a.Value)
	}
	return out
}

func (f *File) Last(section, key string) (string, bool) {
	v := f.Values(section, key)
	if len(v) == 0 {
		return "", false
	}
	return v[len(v)-1], true
}

func Parse(r io.Reader, file string) ([]Assignment, error) {
	var out []Assignment
	section := ""
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, 1<<20)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		start := lineNo
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		for cont := strings.HasSuffix(line, `\`); cont; {
			line = strings.TrimRight(strings.TrimSuffix(line, `\`), " \t")
			if !sc.Scan() {
				break
			}
			lineNo++
			next := strings.TrimSpace(sc.Text())
			if next != "" && (next[0] == '#' || next[0] == ';') {
				continue
			}
			line += " " + next
			cont = strings.HasSuffix(line, `\`)
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if line[0] == '[' {
			if !strings.HasSuffix(line, "]") || len(line) < 3 {
				return nil, fmt.Errorf("%s:%d: malformed section header %q", file, start, line)
			}
			section = line[1 : len(line)-1]
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" {
			return nil, fmt.Errorf("%s:%d: expected Key=Value, got %q", file, start, line)
		}
		if section == "" {
			return nil, fmt.Errorf("%s:%d: assignment outside a section", file, start)
		}
		out = append(out, Assignment{Section: section, Key: key, Value: strings.TrimSpace(value), File: file, Line: start})
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return out, nil
}
