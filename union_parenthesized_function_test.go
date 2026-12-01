package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestUnionFunctionOperandsAfterParenthesizedPipeline(t *testing.T) {
	for _, source := range []string{`table("T")`, `f()`, `database("db").f()`} {
		for _, query := range []string{
			`union (T | where X==1), ` + source,
			`U | union (T | where X==1), ` + source + ` | where Y==2`,
			`U | join (union (T | where X==1), ` + source + `) on X`,
			`union ((T | where X==1)), ` + source,
			`union (T | where X==1 | extend Z=strcat("union Fake(), ", tostring(X))), ` + source,
			"union (T // | union Fake()\n | where X==1), // | where Fake==1\n " + source,
		} {
			t.Run(query, func(t *testing.T) {
				if errors := Validate(query); len(errors) != 0 {
					t.Fatalf("valid union rejected: %v", errors)
				}
				parsed, semantic := ExtractConditions(query), AnalyzeQuery(query)
				if len(parsed.Errors) != 0 || len(semantic.Errors) != 0 {
					t.Fatalf("parse=%v semantic=%v", parsed.Errors, semantic.Errors)
				}
				if parsed.Dataflow == nil {
					t.Fatal("missing dataflow")
				}
				target := parsed
				if len(parsed.Joins) > 0 {
					target = parsed.Joins[0].Subsearch
				}
				if target == nil || !containsConditionField(target.Conditions, "X") {
					t.Fatalf("lost branch predicate: %+v", target)
				}
				for _, c := range target.Conditions {
					if c.Field == "X" && (c.Pipeline < 1 || c.StageID == "" || c.InputScopeID == "" || c.FieldBinding == nil) {
						t.Fatalf("lost branch ownership: %+v", c)
					}
				}
				for _, c := range target.Conditions {
					found := false
					for _, stage := range target.Dataflow.Stages {
						if stage.ID == c.StageID && stage.Pipeline == c.Pipeline && len(stage.Inputs) > 0 && stage.Inputs[0].ScopeID == c.InputScopeID {
							found = true
						}
					}
					if !found {
						t.Fatalf("condition references a different graph occurrence: %+v", c)
					}
				}
				if target.Expression != nil || !target.ExpressionIncomplete {
					t.Fatal("union branch filter was promoted to a complete root expression")
				}

				for _, p := range target.Pipelines {
					if strings.Contains(p.Source, "Dummy") {
						t.Fatalf("placeholder source: %+v", p)
					}
				}
				encoded, err := json.Marshal(parsed)
				if err != nil {
					t.Fatal(err)
				}
				var decoded ParseResult
				if err = json.Unmarshal(encoded, &decoded); err != nil {
					t.Fatal(err)
				}
				if decoded.Dataflow == nil {
					t.Fatal("serialization lost dataflow")
				}
			})
		}
	}
}

func TestUnionFunctionNormalizationKeepsOperandScopes(t *testing.T) {
	for _, query := range []string{
		`union (T | where X==1), f((U | where Z==3)), table("T")`,
		`union (T | where X==1), f("|, )", strcat("a,b", "c")), table("T")`,
		`union (T | where X==1), ['quoted source'], T*, f()`,
		`union (U | union (T | where X==1), f()), table("T")`,
		`let A=T; U | union (A | where X==1), table("T"), f()`,
		`union (T | where X==1), (U | where Y==2), f(), table("T")`,
	} {
		t.Run(query, func(t *testing.T) {
			if errors := Validate(query); len(errors) != 0 {
				t.Fatalf("valid reference query rejected: %v", errors)
			}
			p, a := ExtractConditions(query), AnalyzeQuery(query)
			if len(p.Errors) != 0 || len(a.Errors) != 0 || p.Dataflow == nil {
				t.Fatalf("parse=%+v semantic=%+v", p, a)
			}
			if !reflect.DeepEqual(p.DataSources, a.DataSources) {
				t.Fatalf("source API disagreement: %v / %v", p.DataSources, a.DataSources)
			}
			for _, c := range p.Conditions {
				if c.Field == "X" && (c.Pipeline < 1 || c.StageID == "" || c.FieldBinding == nil) {
					t.Fatalf("lost branch ownership: %+v", c)
				}
			}
		})
	}
	for _, tc := range []struct{ query, want string }{
		{`union (T | where X==1 | extend Z=strcat("union Fake(), ", tostring(X))), f("|, )"), table("T")`, `union (T | where X==1 | extend Z=strcat("union Fake(), ", tostring(X))), f, table`},
		{`union (U | union (T | where X==1), f()), table("T")`, `union (U | union (T | where X==1), f), table`},
		{"union (T // | union Fake()\n | where X==1), f()", "union (T // | union Fake()\n | where X==1), f"},
		{`T | where Message == "union Fake()" | extend Z=f()`, `T | where Message == "union Fake()" | extend Z=f()`},
	} {
		if got := stripUnionFunctionParams(tc.query); got != tc.want {
			t.Fatalf("normalization %q: got %q want %q", tc.query, got, tc.want)
		}
	}
}

func TestUnionFunctionNormalizationUsesSharedBudget(t *testing.T) {
	limits := defaultParseLimits()
	limits.maxWork = 8
	budget, cancel := newParseBudget(context.Background(), limits)
	defer cancel()
	defer requireBudgetAbort(t, "work budget")
	stripUnionFunctionParams(`union (T | where X==1), f("long argument")`, &kqlSourceRecorder{Budget: budget})
}

func TestUnionFunctionNormalizationHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	budget, finish := newParseBudget(ctx, defaultParseLimits())
	defer finish()
	defer requireBudgetAbort(t, "canceled")
	stripUnionFunctionParams(`union (T | where X==1), f()`, &kqlSourceRecorder{Budget: budget})
}

func TestUnionFunctionNormalizationPreservesRepeatedBranchOwners(t *testing.T) {
	query := `union (T | where X==1), (T | where X==1), f(), table("T")`
	parsed := ExtractConditions(query)
	if len(parsed.Errors) != 0 || len(parsed.Conditions) != 2 || parsed.Dataflow == nil {
		t.Fatalf("repeated branches lost: %+v", parsed)
	}
	first, second := parsed.Conditions[0], parsed.Conditions[1]
	if first.Pipeline == second.Pipeline || first.StageID == second.StageID || first.InputScopeID == second.InputScopeID {
		t.Fatalf("repeated branches share owners: %+v", parsed.Conditions)
	}
	if first.FieldBinding == nil || second.FieldBinding == nil || first.FieldBinding.ScopeID == second.FieldBinding.ScopeID {
		t.Fatalf("repeated branches share field provenance: %+v", parsed.Conditions)
	}
}

func TestUnionFunctionOperandsRetainAuthoredOpaqueSources(t *testing.T) {
	for _, query := range []string{
		`union (T | where X==1), f()`,
		`union (T | where X==1), f(), table("V")`,
		`U | join (union (T | where X==1), f(), table("V")) on X`,
	} {
		p := ExtractConditions(query)
		if len(p.Errors) != 0 {
			t.Fatal(p.Errors)
		}
		if containsString(p.DataSources, "f") || containsString(p.DataSources, "table") {
			t.Fatalf("invented physical source: %v", p.DataSources)
		}
		if strings.Contains(query, `table("V")`) && !containsString(p.DataSources, "V") {
			t.Fatalf("lost explicit dependency: %v", p.DataSources)
		}
		if len(p.Joins) > 0 {
			p = p.Joins[0].Subsearch
		}
		if p == nil || p.Dataflow == nil {
			t.Fatal("missing graph")
		}
		foundFunction, foundTable := false, false
		for _, scope := range p.Dataflow.Scopes {
			if scope.Source == "f()" {
				foundFunction = true
				if scope.Mode != "opaque" {
					t.Fatalf("function source is concrete: %+v", scope)
				}
			}
			if scope.Source == `table("V")` {
				foundTable = true
			}
		}
		if !foundFunction || strings.Contains(query, `table("V")`) && !foundTable {
			t.Fatalf("lost authored call scopes: %+v", p.Dataflow.Scopes)
		}
	}
}

func TestUnionFunctionSourceProtectionIsPerOccurrence(t *testing.T) {
	query := `union (T | where X==1), f("a"), f("b"), f, table("V")`
	parsed, semantic := ExtractConditions(query), AnalyzeQuery(query)
	if len(parsed.Errors) != 0 || len(semantic.Errors) != 0 || !reflect.DeepEqual(parsed.DataSources, []string{"T", "f", "V"}) || !reflect.DeepEqual(parsed.DataSources, semantic.DataSources) {
		t.Fatalf("authored table occurrence was suppressed with function calls: parse=%+v semantic=%+v", parsed, semantic)
	}
	for _, flow := range []*QueryDataflow{parsed.Dataflow, semantic.Dataflow} {
		if flow == nil {
			t.Fatal("missing dataflow")
		}
		ids := map[string]string{}
		for _, scope := range flow.Scopes {
			if scope.Source == `f("a")` || scope.Source == `f("b")` {
				ids[scope.Source] = scope.ID
				if scope.Mode != "opaque" {
					t.Fatalf("concrete function scope: %+v", scope)
				}
			}
		}
		if len(ids) != 2 || ids[`f("a")`] == ids[`f("b")`] {
			t.Fatalf("function occurrence sources merged: %+v", flow.Scopes)
		}
	}
	encoded, err := json.Marshal(parsed)
	if err != nil {
		t.Fatal(err)
	}
	var decoded ParseResult
	if err = json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(parsed.Dataflow, decoded.Dataflow) {
		t.Fatal("serialized graph changed authored call ownership")
	}
}
