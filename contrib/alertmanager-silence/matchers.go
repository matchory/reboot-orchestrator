package main

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Matcher is one label matcher, as Alertmanager's v2 API takes it.
type Matcher struct {
	Name    string `json:"name"`
	Value   string `json:"value"`
	IsRegex bool   `json:"isRegex"`
	IsEqual bool   `json:"isEqual"`
}

// parseMatchers reads label matchers as PromQL writes them, separated by
// commas: instance=~"%H(:[0-9]+)?",job="node". %H in a value becomes host,
// quoted in a regular expression so its dots match only dots.
func parseMatchers(s, host string) ([]Matcher, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New("no matchers")
	}
	var ms []Matcher
	for {
		s = strings.TrimLeft(s, " \t")
		n := 0
		for n < len(s) && isNameChar(s[n], n == 0) {
			n++
		}
		if n == 0 {
			return nil, fmt.Errorf("want a label name at %q", s)
		}
		m := Matcher{Name: s[:n]}
		s = strings.TrimLeft(s[n:], " \t")
		switch {
		case strings.HasPrefix(s, "=~"):
			m.IsRegex, m.IsEqual, s = true, true, s[2:]
		case strings.HasPrefix(s, "!~"):
			m.IsRegex, s = true, s[2:]
		case strings.HasPrefix(s, "!="):
			s = s[2:]
		case strings.HasPrefix(s, "="):
			m.IsEqual, s = true, s[1:]
		default:
			return nil, fmt.Errorf("matcher %s: want =, !=, =~ or !~", m.Name)
		}
		s = strings.TrimLeft(s, " \t")
		end := closingQuote(s)
		if end < 0 {
			return nil, fmt.Errorf("matcher %s: want a double-quoted value", m.Name)
		}
		v, err := strconv.Unquote(s[:end+1])
		if err != nil {
			return nil, fmt.Errorf("matcher %s: %v", m.Name, err)
		}
		h := host
		if m.IsRegex {
			h = regexp.QuoteMeta(host)
		}
		m.Value = strings.ReplaceAll(v, "%H", h)
		ms = append(ms, m)
		s = strings.TrimLeft(s[end+1:], " \t")
		if s == "" {
			return ms, nil
		}
		if s[0] != ',' {
			return nil, fmt.Errorf("want a comma before %q", s)
		}
		s = s[1:]
	}
}

// closingQuote returns the index of the quote that closes the string s
// opens, or -1.
func closingQuote(s string) int {
	if s == "" || s[0] != '"' {
		return -1
	}
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			return i
		}
	}
	return -1
}

// isNameChar says whether c may stand in a label name: [a-zA-Z_][a-zA-Z0-9_]*.
func isNameChar(c byte, first bool) bool {
	return c == '_' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || !first && '0' <= c && c <= '9'
}
