package cmdline

import (
	"reflect"
	"testing"
)

func TestSplit(t *testing.T) {
	for in, want := range map[string][]string{
		`/bin/a b c`:                                   {"/bin/a", "b", "c"},
		`/bin/sh -c 'echo "$X" 100%'`:                  {"/bin/sh", "-c", `echo "$X" 100%`},
		`runuser -u postgres -- psql -Atqc 'select 1'`: {"runuser", "-u", "postgres", "--", "psql", "-Atqc", "select 1"},
		`"a\tb"`:      {"a\tb"},
		`"a\"b\\c\$"`: {`a"b\c$`},
		`a\ b`:        {"a b"},
		`  a   b `:    {"a", "b"},
	} {
		got, err := Split(in)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("Split(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{`'open`, `"open`, ``, `   `, `a\`} {
		if got, err := Split(in); err == nil {
			t.Errorf("Split(%q) = %q; want error", in, got)
		}
	}
}
