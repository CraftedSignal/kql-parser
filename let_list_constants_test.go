package kql

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

func TestEmbeddedLetListConstants(t *testing.T) {
	for _, op := range []string{"in", "in~", "!in", "!in~", "has_any", "has_all"} {
		for _, tc := range []struct{ prefix, list, literal string }{
			{`let a="x";`, `a,"y"`, `"x","y"`},
			{`let a="x";`, `"y",a`, `"y","x"`},
			{`let a="x"; let b="y";`, `a,b`, `"x","y"`},
			{`let a=dynamic(["x","y"]);`, `"z",a`, `"z","x","y"`},
			{`let a="x" "y";`, `"z",a`, `"z","xy"`},
		} {
			q := tc.prefix + ` T | where field ` + op + ` (` + tc.list + `)`
			got, want := ExtractConditions(q), ExtractConditions(`T | where field `+op+` (`+tc.literal+`)`)
			if len(got.Errors) != 0 || len(got.Conditions) != len(want.Conditions) || len(got.Conditions) == 0 {
				t.Fatalf("%s: %+v errors=%v", q, got.Conditions, got.Errors)
			}
			for i, c := range got.Conditions {
				w := want.Conditions[i]
				if c.Value != w.Value || !reflect.DeepEqual(c.Alternatives, w.Alternatives) {
					t.Fatalf("%s: %+v want %+v", q, c, w)
				}
			}
		}
	}
}

func TestEmbeddedLetListConstantsProvenance(t *testing.T) {
	q := `let a=dynamic(["x","y"]); let b=h"s" "t"; T | where field in ("z",a,b)`
	p := ExtractConditions(q)
	if len(p.Errors) != 0 || len(p.Conditions) != 1 {
		t.Fatalf("%+v", p)
	}
	rhs := p.Conditions[0].RHS
	if rhs == nil || len(rhs.Items) != 4 {
		t.Fatalf("RHS=%+v", rhs)
	}
	for i, want := range []struct{ source, binding string }{{`"z"`, ""}, {`"x"`, "a"}, {`"y"`, "a"}, {`h"s" "t"`, "b"}} {
		got := rhs.Items[i]
		if got.Source != want.source || got.Binding != want.binding {
			t.Errorf("item %d=%+v", i, got)
		}
	}
}

func TestEmbeddedLetListConstantsStayConservative(t *testing.T) {
	for _, q := range []string{
		`let a="x"; T | where field in (a,unknown)`,
		`let a="x"; T | where field in (unknown,a)`,
		`let a="x"; let b=T; T | where field in (a,b)`,
		`let a="x"; T | where field in (a,f())`,
		`let a="x"; T | extend a="y" | where field in (a,"z")`,
		`let a="x"; let a="y"; T | where field in (a,"z")`,
		`let a=dynamic(["x",["y"]]); T | where field in ("z",a)`,
	} {
		p := ExtractConditions(q)
		if len(p.Conditions) != 0 {
			t.Errorf("%s: %+v", q, p.Conditions)
		}
	}
}

func TestEmbeddedLetListConstantsLimits(t *testing.T) {
	query := `let a=dynamic(["x","y"]); T | where field in (` + strings.Repeat(`a,`, 100) + `"z")`
	limits := defaultParseLimits()
	limits.maxWork = 1000
	p := extractConditionsContext(context.Background(), query, limits)
	if len(p.Errors) == 0 || len(p.Conditions) != 0 {
		t.Fatalf("work limit returned partial result: %+v", p)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p = ExtractConditionsContext(ctx, query)
	if len(p.Errors) == 0 || len(p.Conditions) != 0 {
		t.Fatalf("cancellation returned partial result: %+v", p)
	}
}

func TestEmbeddedLetListConstantsLinearWork(t *testing.T) {
	for _, n := range []int{500} {
		q := `let a="x"; T | where field in (` + strings.Repeat(`a,`, n-1) + `a)`
		p := ExtractConditions(q)
		if len(p.Errors) > 0 || len(p.Conditions) != 1 || len(p.Conditions[0].Alternatives) != n {
			t.Fatalf("%d references: conditions=%d errors=%v", n, len(p.Conditions), p.Errors)
		}
	}
}

func TestEmbeddedLetWithInlineDynamic(t *testing.T) {
	q := `let a="x"; T | where field in (a,dynamic(["y","z"]))`
	p := ExtractConditions(q)
	if len(p.Errors) > 0 || len(p.Conditions) != 1 || !reflect.DeepEqual(p.Conditions[0].Alternatives, []string{"x", "y", "z"}) {
		t.Fatalf("conditions=%+v errors=%v", p.Conditions, p.Errors)
	}
}

func TestEmbeddedLetListProofSharesWork(t *testing.T) {
	query := `field in (` + strings.Repeat(`a,`, 999) + `a)`
	constant, ok := parseLetConstant(`"x"`)
	if !ok {
		t.Fatal("invalid fixture")
	}
	limits := defaultParseLimits()
	limits.maxWork = 20000
	budget := &parseBudget{ctx: context.Background(), limits: limits}
	proof := &letListProof{query: query, constants: map[string]letConstant{"a": constant}, budget: budget}
	for i := len(`field in (`); i < len(query)-1; i += 2 {
		if !proof.safeItem(i, i+1) {
			t.Fatalf("item %d rejected", i)
		}
	}
	if budget.work > 10000 {
		t.Fatalf("proof work=%d for 1000 items", budget.work)
	}
}

// The output allowance is widened only for this complexity regression: each
// authored reference retains its existing provenance output charges.
func TestEmbeddedLetListConstantsMappingWork(t *testing.T) {
	query := `let a="x"; T | where field in (` + strings.Repeat(`a,`, 999) + `a)`
	limits := defaultParseLimits()
	limits.maxWork = 600000
	limits.maxOutputItems = 10000
	got := extractConditionsContext(context.Background(), query, limits)
	if len(got.Errors) > 0 || len(got.Conditions) != 1 || len(got.Conditions[0].Alternatives) != 1000 {
		t.Fatalf("indexed source mapping failed: conditions=%d errors=%v", len(got.Conditions), got.Errors)
	}
}

func TestEmbeddedLetListHiddenSourceInChild(t *testing.T) {
	query := `let a=h"α" "β"; T | join (U | where field in (a,"γ")) on K`
	got := ExtractConditions(query)
	if len(got.Errors) > 0 || len(got.Joins) != 1 || got.Joins[0].Subsearch == nil {
		t.Fatalf("child missing: %+v", got)
	}
	child := got.Joins[0].Subsearch
	if len(child.Conditions) != 1 || child.Conditions[0].RHS == nil || len(child.Conditions[0].RHS.Items) != 2 {
		t.Fatalf("child conditions=%+v", child.Conditions)
	}
	item := child.Conditions[0].RHS.Items[0]
	if item.Source != `h"α" "β"` || item.Binding != "a" || item.Value != "αβ" {
		t.Fatalf("child source lost: %+v", item)
	}
}
