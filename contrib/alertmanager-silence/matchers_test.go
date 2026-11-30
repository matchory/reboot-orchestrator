package main

import (
	"reflect"
	"testing"
)

func TestParseMatchers(t *testing.T) {
	for _, c := range []struct {
		in   string
		want []Matcher
		err  bool
	}{
		{`instance=~"%H.*"`, []Matcher{{Name: "instance", Value: `web-1.*`, IsRegex: true, IsEqual: true}}, false},
		{`instance="%H", job="node"`, []Matcher{{"instance", "web-1", false, true}, {"job", "node", false, true}}, false},
		{`env!="dev",team!~"a|b"`, []Matcher{{"env", "dev", false, false}, {"team", "a|b", true, false}}, false},
		{`msg="say \"hi\" \\ bye"`, []Matcher{{"msg", `say "hi" \ bye`, false, true}}, false},
		{``, nil, true},
		{`   `, nil, true},
		{`instance`, nil, true},
		{`instance=web`, nil, true},
		{`instance="a" job="b"`, nil, true},
		{`1x="a"`, nil, true},
		{`a="unterminated`, nil, true},
	} {
		got, err := parseMatchers(c.in, "web-1")
		if (err != nil) != c.err || (!c.err && !reflect.DeepEqual(got, c.want)) {
			t.Errorf("%q: got %+v, %v", c.in, got, err)
		}
	}
}
