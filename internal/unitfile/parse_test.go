package unitfile

import (
	"strings"
	"testing"
)

func TestParseBasic(t *testing.T) {
	in := "# comment\n; other\n[Hook]\nAfter=a\nExec = one \\\n  two\n\n[Other]\nKey=v=w\n"
	got, err := Parse(strings.NewReader(in), "x.hook")
	if err != nil {
		t.Fatal(err)
	}
	want := []Assignment{
		{Section: "Hook", Key: "After", Value: "a", File: "x.hook", Line: 4},
		{Section: "Hook", Key: "Exec", Value: "one two", File: "x.hook", Line: 5},
		{Section: "Other", Key: "Key", Value: "v=w", File: "x.hook", Line: 9},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: got %+v want %+v", i, got[i], want[i])
		}
	}
}

func TestParseErrorHasLine(t *testing.T) {
	_, err := Parse(strings.NewReader("[Hook]\nnoequals\n"), "x.hook")
	if err == nil || !strings.Contains(err.Error(), "x.hook:2") {
		t.Fatalf("err = %v", err)
	}
}

func TestParseAssignmentOutsideSection(t *testing.T) {
	_, err := Parse(strings.NewReader("A=b\n"), "x.hook")
	if err == nil || !strings.Contains(err.Error(), "x.hook:1") {
		t.Fatalf("err = %v", err)
	}
}

func TestParseBadSection(t *testing.T) {
	_, err := Parse(strings.NewReader("[Hook\n"), "x.hook")
	if err == nil || !strings.Contains(err.Error(), "x.hook:1") {
		t.Fatalf("err = %v", err)
	}
}

func TestParseEmptyLogicalLineNoPanic(t *testing.T) {
	for _, in := range []string{"[A]\n\\", "[A]\n\\\n", "[A]\n\\\n\nK=v\n"} {
		got, err := Parse(strings.NewReader(in), "x.hook")
		if err != nil {
			t.Errorf("%q: %v", in, err)
		}
		if strings.Contains(in, "K=v") && (len(got) != 1 || got[0].Value != "v") {
			t.Errorf("%q: got %+v", in, got)
		}
	}
}

func TestParseCommentInsideContinuation(t *testing.T) {
	got, err := Parse(strings.NewReader("[A]\nK=one \\\n# skipped\n; also\n  two\n"), "x.hook")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Value != "one two" {
		t.Errorf("got %+v", got)
	}
}
