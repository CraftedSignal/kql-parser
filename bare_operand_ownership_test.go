package kql

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestCapturedListIgnoresFieldOnlyNameForWorkBudget(t *testing.T) {
	for _, field := range []string{"XYZ", "IOC"} {
		query := fmt.Sprintf("let IOC=dynamic([%s]); let H=T|extend %s=1|where X==1; union %s", strings.Repeat("1,", 1800)+"1", field, strings.TrimSuffix(strings.Repeat("H,", 80), ","))
		for _, value := range allQueryAPIs(query) {
			root := legacyParseResult(t, value)
			if len(root.Errors) != 0 || root.BindingGraph == nil || len(root.BindingGraph.Invocations) != 80 {
				t.Fatalf("field %s caused unrelated captured literal work: errors=%v graph=%v", field, root.Errors, root.BindingGraph != nil)
			}
		}
	}
}

func TestCapturedScalarComparisonStillNormalizes(t *testing.T) {
	for _, value := range allQueryAPIs(`let Term="needle"; let H=T|where X contains Term; union H`) {
		body := legacyOwnedBody(t, value, "H")
		if len(body.Conditions) != 1 || body.Conditions[0].Field != "X" || body.Conditions[0].Operator != "contains" || body.Conditions[0].Value != "needle" || body.Conditions[0].RHS == nil || body.Conditions[0].RHS.Binding != "Term" {
			t.Fatalf("captured comparison lost literal provenance: %+v", body)
		}
	}
}

func TestBareOperandOwnsLetFilter(t *testing.T) {
	for _, q := range []string{`let L=T | where A==1; U | join L on K`, `let L=T | where A==1; U | where B==2 | union L`} {
		for _, value := range allQueryAPIs(q) {
			r := legacyParseResult(t, value)
			if len(r.Errors) != 0 || r.BindingGraph == nil || len(r.BindingGraph.Invocations) != 1 {
				t.Errorf("%s: errors=%v graph=%+v", q, r.Errors, r.BindingGraph)
				continue
			}
			body := r.BindingGraph.Invocations[0].Body
			if body == nil || len(body.Conditions) != 1 || body.Conditions[0].Field != "A" || body.Conditions[0].StageID == "" {
				t.Errorf("%s: unowned body %+v", q, body)
			}
			for _, c := range r.Conditions {
				if c.Field == "A" {
					t.Errorf("%s: leaked root filter %+v", q, c)
				}
			}
			if !r.ExpressionIncomplete {
				t.Errorf("%s: scoped filters marked complete", q)
			}
		}
	}
}

func TestBareOperandCapturedListKeepsDefinitionOwner(t *testing.T) {
	query := `let IOC=dynamic(["one","two"]); let H=T|where MD5 in (IOC) or SHA1 in (IOC); let IOC=dynamic(["later"]); union H`
	for _, value := range allQueryAPIs(query) {
		root := legacyParseResult(t, value)
		body := legacyOwnedBody(t, value, "H")
		if len(root.Conditions) != 0 || len(body.Conditions) != 2 || body.Expression == nil || body.Expression.Operator != BooleanOr {
			t.Fatalf("owned Boolean predicate changed: root=%+v body=%+v", root, body)
		}
		for i, condition := range body.Conditions {
			if condition.Field != []string{"MD5", "SHA1"}[i] || condition.ValueReference != "IOC" || !reflect.DeepEqual(condition.Alternatives, []string{"one", "two"}) || condition.RHS == nil || condition.RHS.Binding != "IOC" || condition.RHS.Source != `dynamic(["one","two"])` || len(condition.RHS.Items) != 2 || condition.StageID == "" || condition.FieldBinding == nil {
				t.Fatalf("captured list lost authored owner: %+v", condition)
			}
			for j, item := range condition.RHS.Items {
				if item.Binding != "IOC" || item.Source != []string{`"one"`, `"two"`}[j] {
					t.Fatalf("item provenance lost: %+v", item)
				}
			}
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var restored ParseResult
		if err = json.Unmarshal(encoded, &restored); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(root.BindingGraph, restored.BindingGraph) {
			t.Fatal("JSON lost owned collection provenance")
		}
	}
}

func TestCapturedListDoesNotOverrideAmbiguousNames(t *testing.T) {
	for _, query := range []string{
		`let IOC=dynamic(["outer"]); let H=(IOC:string){T|where X in (IOC)}; H("inner")`,
		`let IOC=dynamic(["outer"]); let H=T|extend IOC=dynamic(["row"])|where X in (IOC); union H`,
		`let IOC=dynamic(["outer"]); let H=T|where X in (IOC, Unknown); union H`,
	} {
		for _, value := range allQueryAPIs(query) {
			body := legacyOwnedBody(t, value, "H")
			for _, condition := range body.Conditions {
				if condition.ValueReference == "IOC" || reflect.DeepEqual(condition.Alternatives, []string{"outer"}) {
					t.Fatalf("%s: ambiguous owner became captured constant: %+v", query, condition)
				}
			}
			if body.Expression == nil && len(body.ExpressionFragments) == 0 {
				t.Fatalf("%s: filter lost", query)
			}
		}
	}
}

func TestBareOperandAuthoredNameGuards(t *testing.T) {
	for _, query := range []string{
		`let L=T|where A==1; union L*`,
		`let L=T|where A==1; union L.foo`,
		`let L=T|where A==1; union L as Alias`,
	} {
		for _, value := range allQueryAPIs(query) {
			root := legacyParseResult(t, value)
			if root.BindingGraph != nil && len(root.BindingGraph.Invocations) != 0 {
				t.Fatalf("%s: ineligible source acquired let: %+v", query, root.BindingGraph)
			}
		}
	}
	for _, value := range allQueryAPIs(`let ['21H2']=T|where A==1; union ['21H2']`) {
		body := legacyOwnedBody(t, value, "21H2")
		if len(body.Conditions) != 1 || body.Conditions[0].Field != "A" || body.Conditions[0].Value != "1" {
			t.Fatalf("quoted name lost owner: %+v", body)
		}
	}
}

func TestBareOperandOccurrencesAndUnreferencedLet(t *testing.T) {
	for _, query := range []string{
		`let L=T | where A==1; let Unused=V | where Hidden==9; U | join L on K | join L on K`,
		`let L=T | where A==1; let Unused=V | where Hidden==9; union L, L`,
	} {
		for _, value := range allQueryAPIs(query) {
			r := legacyParseResult(t, value)
			if r.BindingGraph == nil || len(r.BindingGraph.Invocations) != 2 {
				t.Fatalf("%s: expected two occurrences: %+v", query, r.BindingGraph)
			}
			first, second := r.BindingGraph.Invocations[0], r.BindingGraph.Invocations[1]
			if first.ID == second.ID || first.DeclarationID != second.DeclarationID || first.Body == nil || second.Body == nil {
				t.Fatalf("%s: occurrence identity lost: %+v %+v", query, first, second)
			}
			for _, call := range r.BindingGraph.Invocations {
				if len(call.Body.Conditions) != 1 || call.Body.Conditions[0].Field != "A" || call.Body.Conditions[0].Value != "1" || call.Body.Conditions[0].StageID == "" {
					t.Fatalf("%s: incorrect owned predicate: %+v", query, call.Body.Conditions)
				}
			}
			for _, condition := range r.Conditions {
				if condition.Field == "A" || condition.Field == "Hidden" {
					t.Fatalf("%s: leaked root predicate: %+v", query, condition)
				}
			}
		}
	}
}

func TestBareJoinKeepsLeftScope(t *testing.T) {
	for _, value := range allQueryAPIs(`let L=T|where A==1; U|where B==2|join L on K`) {
		root := legacyParseResult(t, value)
		if root.Dataflow == nil || len(root.Dataflow.Stages) < 2 {
			t.Fatalf("missing stages: %+v", root)
		}
		var left, join *DataflowStage
		for i := range root.Dataflow.Stages {
			stage := &root.Dataflow.Stages[i]
			if stage.Command == "where" {
				left = stage
			}
			if stage.Command == "join" {
				join = stage
			}
		}
		if left == nil || join == nil || len(join.Inputs) != 2 || join.Inputs[0].ScopeID != left.OutputScopeID || join.Inputs[0].ScopeID == join.Inputs[1].ScopeID {
			t.Fatalf("join replaced left scope: left=%+v join=%+v", left, join)
		}
	}
}
