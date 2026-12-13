package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestDistinctSelectedFieldLineage(t *testing.T) {
	for _, q := range []string{`T | project A=src,B=other | distinct A | where A==1`, `T | distinct * | where A==1`} {
		r := ExtractConditions(q)
		if len(r.Errors) != 0 || r.Dataflow == nil || !r.Dataflow.Complete || len(r.Conditions) != 1 || r.Conditions[0].FieldBinding == nil || r.Conditions[0].FieldBinding.Kind == "unknown" {
			t.Errorf("%q: errors=%v flow=%+v conditions=%+v", q, r.Errors, r.Dataflow, r.Conditions)
		}
	}
}
func TestProjectScalarIsNotRowPassthrough(t *testing.T) {
	r := ExtractConditions(`let A=1; print B=2 | project A`)
	if len(r.Errors) != 0 || r.Dataflow == nil || !r.Dataflow.Complete || len(r.Dataflow.Bindings) != 2 || r.Dataflow.Bindings[1].Kind != "assignment" {
		t.Fatalf("scalar should be an assignment: errors=%v flow=%+v", r.Errors, r.Dataflow)
	}
}

func TestDistinctFiniteNamedOrder(t *testing.T) {
	selections := [][]string{{"A"}, {"B"}, {"C"}, {"A", "B"}, {"A", "C"}, {"B", "A"}, {"B", "C"}, {"C", "A"}, {"C", "B"}, {"A", "B", "C"}, {"A", "C", "B"}, {"B", "A", "C"}, {"B", "C", "A"}, {"C", "A", "B"}, {"C", "B", "A"}}
	for _, source := range []string{`datatable(A:long,B:long,C:long)[1,2,3]`, `T | project A=a,B=b,C=c`, `T`} {
		for _, want := range selections {
			q := source + ` | distinct ` + strings.Join(want, ",")
			r := ExtractConditions(q)
			if len(r.Errors) != 0 || r.Dataflow == nil || !r.Dataflow.Complete {
				t.Errorf("%s: errors=%v flow=%+v", q, r.Errors, r.Dataflow)
				continue
			}
			stage := r.Dataflow.Stages[len(r.Dataflow.Stages)-1]
			var got []string
			for _, id := range stage.BindingIDs {
				for _, b := range r.Dataflow.Bindings {
					if b.ID == id {
						got = append(got, b.Field)
					}
				}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s: got %v want %v", q, got, want)
			}
		}
	}
}
func TestDistinctAtomicBoundaries(t *testing.T) {
	for _, q := range []string{`T | project A=a | distinct A,Missing`, `T | distinct A,A`, `T | distinct *,A`, `T | distinct strcat(A,B)`, `let A=1; T | distinct A`} {
		r := ExtractConditions(q)
		if r.Dataflow == nil {
			t.Errorf("%s: missing flow", q)
			continue
		}
		s := r.Dataflow.Stages[len(r.Dataflow.Stages)-1]
		if s.Effect != "opaque" || len(s.BindingIDs) != 0 || r.Dataflow.Complete {
			t.Errorf("%s: %+v", q, r.Dataflow)
		}
	}
}

func TestDistinctRoleOwnership(t *testing.T) {
	for _, tc := range []struct {
		q, kind, field, expr string
		scalar               bool
	}{
		{`let A=1; print B=2 | distinct A | where A==1`, "assignment", "A", "A", true},
		{`let A=1; print B=2 | distinct X=A | where X==1`, "assignment", "X", "A", true},
		{`let A=1; print A='column' | distinct A | where A=='column'`, "passthrough", "A", "A", false},
		{`T | project A=src | distinct (A) | where A==1`, "passthrough", "A", "(A)", false},
		{`T | project ['*']=src | distinct ['*'] | where ['*']==1`, "passthrough", "*", "['*']", false},
	} {
		r := ExtractConditions(tc.q)
		if len(r.Errors) > 0 || r.Dataflow == nil || !r.Dataflow.Complete {
			t.Errorf("%s: errors=%v flow=%+v", tc.q, r.Errors, r.Dataflow)
			continue
		}
		var found *FieldBinding
		for i := range r.Dataflow.Bindings {
			x := &r.Dataflow.Bindings[i]
			if x.Field == tc.field && x.Expression == tc.expr {
				found = x
			}
		}
		if found == nil || found.Kind != tc.kind {
			t.Errorf("%s: bindings=%+v", tc.q, r.Dataflow.Bindings)
		}
		if tc.scalar && len(r.Conditions) > 0 && r.Conditions[0].SourceField != "" {
			t.Errorf("%s: scalar source=%q", tc.q, r.Conditions[0].SourceField)
		}
	}
}

func TestDistinctPublicAPIsAndJSON(t *testing.T) {
	q := `T | project A=src,B=other | distinct B,A | where A==1 and B==2`
	check := func(v any) {
		r := legacyParseResult(t, v)
		if len(r.Errors) != 0 || r.Dataflow == nil || !r.Dataflow.Complete || r.ExpressionIncomplete || len(r.Conditions) != 2 {
			t.Fatalf("%s: %+v", q, r)
		}
		s := r.Dataflow.Stages[1]
		if s.Effect != "project" || len(s.BindingIDs) != 2 {
			t.Fatalf("stage=%+v", s)
		}
		for i, name := range []string{"B", "A"} {
			id := s.BindingIDs[i]
			for _, b := range r.Dataflow.Bindings {
				if b.ID == id && (b.Field != name || b.Kind != "passthrough") {
					t.Fatalf("binding=%+v", b)
				}
			}
		}
		for _, c := range r.Conditions {
			if c.FieldBinding == nil || c.FieldBinding.Kind != "binding" {
				t.Fatalf("condition=%+v", c)
			}
		}
	}
	for _, v := range allQueryAPIs(q) {
		check(v)
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		switch v.(type) {
		case *ParseResult:
			var d ParseResult
			if err = json.Unmarshal(raw, &d); err != nil {
				t.Fatal(err)
			}
			check(&d)
		case *SemanticQuery:
			var d SemanticQuery
			if err = json.Unmarshal(raw, &d); err != nil {
				t.Fatal(err)
			}
			check(&d)
		}
	}
}
func TestDistinctFormalStarCarriesActual(t *testing.T) {
	q := `let F=(T:(A:long)){T | distinct *}; F(datatable(A:long,B:long)[1,2]) | where B==2`
	for _, v := range allQueryAPIs(q) {
		r := legacyParseResult(t, v)
		if len(r.Errors) > 0 || r.BindingGraph == nil || len(r.BindingGraph.Invocations) != 1 || len(r.Conditions) != 1 {
			t.Fatalf("%+v", r)
		}
		ref := r.Conditions[0].FieldBinding
		if ref == nil || ref.Kind != "binding" || ref.BindingQueryPath != invocationActualPath {
			t.Fatalf("foreign B=%+v", ref)
		}
		body := r.BindingGraph.Invocations[0].Body
		if body == nil || !body.Dataflow.Complete || body.Dataflow.Stages[0].Effect != "retain" {
			t.Fatalf("body=%+v", body)
		}
	}
}

func TestDistinctRecoveryDoesNotClaimOutput(t *testing.T) {
	for _, q := range []string{`T | distinct A*`, `T | distinct`, `T | distinct A as Alias`} {
		r := ExtractConditions(q)
		if len(r.Errors) == 0 && r.Dataflow != nil && r.Dataflow.Complete {
			t.Errorf("recovered output certified: %s: %+v", q, r.Dataflow)
		}
	}
}

func TestDistinctScalarRoleWithLargeUnusedLet(t *testing.T) {
	q := `let Unused='` + strings.Repeat("x", 40000) + `'; let A=1; print B=2 | distinct X=A | where X==1`
	r := ExtractConditions(q)
	if len(r.Errors) != 0 || r.Dataflow == nil || !r.Dataflow.Complete || len(r.Conditions) != 1 || r.Conditions[0].SourceField != "" {
		t.Fatalf("scalar role or budget: errors=%v flow=%+v conditions=%+v", r.Errors, r.Dataflow, r.Conditions)
	}
}

func TestDistinctUncertainScalarCallStaysOpaque(t *testing.T) {
	for _, q := range []string{`let A=Unknown(); print B=2 | distinct A`, `let A=Unknown(); T | distinct A`} {
		r := ExtractConditions(q)
		if len(r.Errors) == 0 && r.Dataflow != nil && r.Dataflow.Complete {
			t.Errorf("unknown callable certified: %s: %+v", q, r.Dataflow)
		}
	}
}

func TestDistinctQueryParameterCollisionOpaque(t *testing.T) {
	q := `declare query_parameters(A:long=1); T | distinct A`
	r := ExtractConditions(q)
	if len(r.Errors) == 0 && r.Dataflow != nil && r.Dataflow.Complete {
		t.Fatalf("query parameter collision falsely complete: %+v", r.Dataflow)
	}
}

func TestDistinctRoleInventoryIdentity(t *testing.T) {
	for _, q := range []string{`let A=1; T`, `let ['A B']='s'; T`, `let A=1; let B=A; T`, `let A=long(1); T`, `let A=datatable(x:long)[1]; T`, `let A=T; T`, `let A=Unknown(); T`, `let A=1; let A=2; T`, `let A=A; T`} {
		budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
		stream := preflight(q, budget, false, nil)
		tokens := significantKQLTokens(stream.GetAllTokens(), budget)
		light := analyzeKQLDeclarationInventory(nil, nil, nil, tokens, budget)
		stream.Seek(0)
		full := analyzeKQLAuthoredDeclarations(q, stream, tokens, budget)
		for i, node := range light.declarations {
			if node == nil {
				continue
			}
			l := node.binding
			ok := i < len(full.declarations) && full.declarations[i] != nil
			var f scalarSubqueryBinding
			if ok {
				f = full.declarations[i].binding
			}
			if !ok || l.declarationToken != f.declarationToken || l.function != f.function || l.tabular != f.tabular {
				t.Errorf("%s: light=%+v full=%+v found=%v", q, l, f, ok)
			}
		}
		cancel()
	}
}
