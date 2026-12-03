package kql

import (
	"context"
	"reflect"
	"testing"
)

func TestLetCompoundStringOperands(t *testing.T) {
	for _, tt := range []struct{ literal, value string }{
		{`"xy"`, "xy"}, {`h"xy"`, "xy"}, {`H@"xy"`, "xy"},
		{`"x" "y"`, "xy"}, {`"x"h"y"`, "xy"},
		{"\"x\" // join\n @\"y\"", "xy"},
		{`"\1" "2"`, "\x012"}, {`"\u0041" h@"\n"`, "A\\n"},
		{`@"a""b" "c"`, "a\"bc"}, {`h"" ""`, ""},
	} {
		t.Run(tt.literal, func(t *testing.T) {
			query := "let v=" + tt.literal + "; T | where Message == v"
			parsed, semantic := ExtractConditions(query), AnalyzeQuery(query)
			if len(parsed.LetStatements) != 1 || parsed.LetStatements[0].Expression != tt.literal {
				t.Fatalf("authored binding lost: %+v", parsed.LetStatements)
			}
			contextual, analysisContext := ExtractConditionsContext(context.Background(), query), AnalyzeQueryContext(context.Background(), query)
			if !reflect.DeepEqual(parsed, contextual) || !reflect.DeepEqual(semantic, analysisContext) {
				t.Fatal("context APIs differ")
			}
			for _, result := range []struct {
				conditions []Condition
				errors     []string
			}{{parsed.Conditions, parsed.Errors}, {semantic.Conditions, semantic.Errors}} {
				if len(result.errors) != 0 || len(result.conditions) != 1 {
					t.Fatalf("conditions=%+v errors=%v", result.conditions, result.errors)
				}
				want := &Operand{Kind: OperandString, Source: tt.literal, Value: tt.value, Binding: "v"}
				if !reflect.DeepEqual(result.conditions[0].RHS, want) {
					t.Errorf("RHS=%+v want=%+v", result.conditions[0].RHS, want)
				}
			}
		})
	}
}

func TestLetCompoundStringsKeepConservativeBindings(t *testing.T) {
	for _, query := range []string{
		`let v="x" "y"; T | extend v="other" | where Message == v`,
		`let v=h"x"; let v="y"; T | where Message == v`,
		`let v="x" "y"; let w=v; T | where Message == w`,
		`let early=T | where Message == v; let v=h"x"; early`,
	} {
		for _, c := range ExtractConditions(query).Conditions {
			if c.RHS != nil && c.RHS.Binding == "v" {
				t.Fatalf("unsafe substitution %s: %+v", query, c)
			}
		}
	}
}

func TestLetCompoundStringInvalidControls(t *testing.T) {
	for _, literal := range []string{`h"\q"`, `"x" "\q"`, `"x" + "y"`, `h` + "```x```", `"""x""" "y"`, `"x" /* block */ "y"`} {
		if _, ok := parseLetConstant(literal); ok {
			t.Errorf("accepted %s", literal)
		}
	}
}

func TestLetCompoundStringsRetainHiddenNormalization(t *testing.T) {
	for _, literal := range []string{`h"x"`, `"x" h"y"`, `h@"x" "y"`} {
		query := "let v=" + literal + "; T | where Message == v"
		inlined := inlineLetConstants(query, extractLetStatements(query), nil)
		suffix := inlined[len(query)-len("v"):]
		// The replacement itself must still carry the hidden marker, including
		// mixed runs whose first authored token was public.
		if token, ok := compoundStringAt(suffix, 0, nil); !ok || !token.hidden {
			t.Fatalf("hidden marker lost: %s", inlined)
		}
	}
}

func TestLetCompoundStringsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	query := `let v="x" h"y"; T | where Message == v`
	parsed, semantic := ExtractConditionsContext(ctx, query), AnalyzeQueryContext(ctx, query)
	if len(parsed.Errors) == 0 || len(semantic.Errors) == 0 || len(parsed.Conditions) != 0 || len(semantic.Conditions) != 0 {
		t.Fatalf("canceled extraction returned results: %+v %+v", parsed, semantic)
	}
}

func TestLetCompoundStringScanningUsesSharedBudget(t *testing.T) {
	limits := defaultParseLimits()
	limits.maxWork = 0
	budget, cancel := newParseBudget(context.Background(), limits)
	defer cancel()
	defer requireBudgetAbort(t, "work budget")
	parseLetConstant(`"x" h"y"`, budget)
}
