package hook

import (
	"slices"
	"strings"
	"testing"
)

func h(name string, after []string, before ...string) Hook {
	return Hook{Name: name, After: after, Before: before}
}

func names(hs []Hook) []string {
	var out []string
	for _, x := range hs {
		out = append(out, x.Name)
	}
	return out
}

func TestOrderAfterBefore(t *testing.T) {
	got, err := Order([]Hook{h("a.hook", nil), h("b.hook", []string{"a.hook"}), h("c.hook", nil, "a.hook")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"c.hook", "a.hook", "b.hook"}; !slices.Equal(names(got), want) {
		t.Errorf("got %v", names(got))
	}
}

func TestOrderTieByName(t *testing.T) {
	got, err := Order([]Hook{h("c.hook", nil), h("a.hook", nil), h("B.hook", nil), h("b.hook", nil)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"B.hook", "a.hook", "b.hook", "c.hook"}; !slices.Equal(names(got), want) {
		t.Errorf("got %v", names(got))
	}
}

func TestOrderDuplicateEdges(t *testing.T) {
	got, err := Order([]Hook{h("a.hook", nil, "b.hook"), h("b.hook", []string{"a.hook", "a.hook"})}, nil)
	if err != nil || !slices.Equal(names(got), []string{"a.hook", "b.hook"}) {
		t.Fatalf("%v %v", names(got), err)
	}
}

func TestOrderCycle(t *testing.T) {
	_, err := Order([]Hook{h("a.hook", []string{"b.hook"}), h("b.hook", []string{"a.hook"}), h("c.hook", nil)}, nil)
	if err == nil || !strings.Contains(err.Error(), "a.hook") || !strings.Contains(err.Error(), "b.hook") || strings.Contains(err.Error(), "c.hook") {
		t.Fatalf("err = %v", err)
	}
}

func TestOrderSelfEdgeIsCycle(t *testing.T) {
	if _, err := Order([]Hook{h("a.hook", []string{"a.hook"})}, nil); err == nil {
		t.Fatal("want error")
	}
}

func TestOrderUnknownEdge(t *testing.T) {
	_, err := Order([]Hook{h("a.hook", []string{"x.hook"})}, nil)
	if err == nil || !strings.Contains(err.Error(), "After= names unknown x.hook") {
		t.Fatalf("err = %v", err)
	}
	_, err = Order([]Hook{h("a.hook", nil, "y.hook")}, nil)
	if err == nil || !strings.Contains(err.Error(), "Before= names unknown y.hook") {
		t.Fatalf("err = %v", err)
	}
}

func TestOrderNonHookUnitEdgeIgnored(t *testing.T) {
	got, err := Order([]Hook{h("b.hook", []string{"postgresql.service", "a.hook"}, "network.target"), h("a.hook", nil)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a.hook", "b.hook"}; !slices.Equal(names(got), want) {
		t.Errorf("got %v", names(got))
	}
	if _, err := Order([]Hook{h("a.hook", []string{"postgresql.service", "typo.hook"})}, nil); err == nil || !strings.Contains(err.Error(), "After= names unknown typo.hook") {
		t.Fatalf("err = %v", err)
	}
}

func TestOrderKnownEdgeIgnored(t *testing.T) {
	got, err := Order([]Hook{h("a.hook", []string{"other.hook"}, "u.service")}, map[string]bool{"other.hook": true, "u.service": true})
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %v", got, err)
	}
}

func TestOrderCycleExcludesDownstreamAndUpstream(t *testing.T) {
	_, err := Order([]Hook{
		h("up.hook", nil),
		h("a.hook", []string{"up.hook", "b.hook"}),
		h("b.hook", []string{"a.hook"}),
		h("down.hook", []string{"a.hook"}),
	}, nil)
	if err == nil || !strings.HasSuffix(err.Error(), "a.hook, b.hook") || strings.Contains(err.Error(), "down.hook") || strings.Contains(err.Error(), "up.hook") {
		t.Fatalf("err = %v", err)
	}
}
