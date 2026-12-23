package kql

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// Authored before product edits from the immutable38 source fixtures and the
// root-approved phase1 additional freeze. No native snapshot is an expectation.
// This lane tests source roles and field ownership, never expansion values.
const mvExpandClosedInput = `datatable(A:dynamic,B:dynamic,Keep:string)[dynamic([1]),dynamic([2]),"k"]`
const mvExpandGroupedSource = `mv-expand X=A to typeof(long), B`
const mvExpandGroupedFilter = ` | where (X == 1 and B == 2) or Keep == "k"`

type mvExpandExpectedBinding struct {
	Field, Kind, Expression string
	DeclaredType            string `json:"declared_type"`
}
type mvExpandFrozenCase struct {
	ID, Query string
	Source    string `json:"stage_source"`
	Expected  struct {
		Represented bool
		Bindings    []mvExpandExpectedBinding `json:"new_bindings"`
		Inventory   []string                  `json:"named_output_inventory"`
		Retained    []string                  `json:"retained_input_bindings"`
	} `json:"expected"`
}

func mvExpandFrozenCases(t *testing.T) []mvExpandFrozenCase {
	t.Helper()
	raw, err := os.ReadFile("testdata/mv_expand_lineage_source_expectations.json")
	if err != nil {
		t.Fatal(err)
	}
	var frozen struct {
		Cases []mvExpandFrozenCase `json:"cases"`
	}
	if err = json.Unmarshal(raw, &frozen); err != nil {
		t.Fatal(err)
	}
	if len(frozen.Cases) != 38 {
		t.Fatalf("immutable case loss: %d", len(frozen.Cases))
	}
	return frozen.Cases
}

// Reuse the established public/context/declaration entry points, typed JSON
// round trip and semantic-to-legacy observation, without duplicating them.
func mvExpandEach(t *testing.T, query string, check func(*testing.T, *ParseResult, any)) {
	t.Helper()
	for i, original := range allQueryAPIs(query) {
		for _, roundTrip := range []bool{false, true} {
			t.Run(fmt.Sprintf("api-%d/json-%v", i, roundTrip), func(t *testing.T) {
				value := original
				if roundTrip {
					switch r := original.(type) {
					case *ParseResult:
						value = extremaTypedJSON(t, r)
					case *SemanticQuery:
						value = extremaTypedJSON(t, r)
					}
				}
				check(t, legacyParseResult(t, value), value)
			})
		}
	}
}

func mvExpandStage(r *ParseResult) *DataflowStage {
	if r == nil || r.Dataflow == nil {
		return nil
	}
	for i := range r.Dataflow.Stages {
		s := &r.Dataflow.Stages[i]
		if s.Command == "mv-expand" || s.Command == "mvexpand" {
			return s
		}
	}
	return nil
}
func mvExpandScope(t *testing.T, f *QueryDataflow, id string) *FieldScope {
	t.Helper()
	for i := range f.Scopes {
		if f.Scopes[i].ID == id {
			return &f.Scopes[i]
		}
	}
	t.Fatalf("missing actual scope %s", id)
	return nil
}
func mvExpandBinding(t *testing.T, f *QueryDataflow, id string) *FieldBinding {
	t.Helper()
	for i := range f.Bindings {
		if f.Bindings[i].ID == id {
			return &f.Bindings[i]
		}
	}
	t.Fatalf("missing actual binding %s", id)
	return nil
}

// Independent local-scope observation: collect visible names by lexical
// shadowing, retaining actual binding IDs. Foreign/formal lookup is checked
// separately through real returned Condition.FieldBinding query paths.
func mvExpandLocalInventory(t *testing.T, f *QueryDataflow, id string) (map[string]string, bool) {
	t.Helper()
	out := map[string]string{}
	removed := map[string]bool{}
	for steps := 0; id != ""; steps++ {
		if steps > len(f.Scopes) {
			t.Fatal("scope cycle")
		}
		s := mvExpandScope(t, f, id)
		for _, bid := range s.BindingIDs {
			b := mvExpandBinding(t, f, bid)
			if _, seen := out[b.Field]; !seen && !removed[b.Field] {
				out[b.Field] = bid
			}
		}
		for _, name := range s.RemovedFields {
			removed[name] = true
		}
		switch s.Mode {
		case "closed":
			return out, true
		case "inherit":
			id = s.ParentID
		default:
			return out, false
		}
	}
	return out, false
}

func mvExpandCheckRepresented(t *testing.T, r *ParseResult, source string, want []mvExpandExpectedBinding) *DataflowStage {
	t.Helper()
	s := mvExpandStage(r)
	if len(r.Errors) != 0 || r.Dataflow == nil || !r.Dataflow.Complete || s == nil {
		t.Fatalf("wanted represented expansion, errors=%v stage=%+v", r.Errors, s)
	}
	if s.Source != source || s.Effect != "assign" || len(s.Inputs) != 1 || s.Inputs[0].QueryPath != "" || len(s.BindingIDs) != len(want) {
		t.Fatalf("authored source/one-input assignment inventory: %+v", s)
	}
	command := strings.Fields(source)[0]
	if s.Command != command {
		t.Fatalf("authored spelling lost: got %q want %q", s.Command, command)
	}
	scope := mvExpandScope(t, r.Dataflow, s.OutputScopeID)
	if scope.Mode != "inherit" || scope.ParentID != s.Inputs[0].ScopeID || scope.Pipeline != s.Pipeline || scope.Source != "" || scope.Target != nil || scope.SchemaUnknown || len(scope.RemovedFields) != 0 || !reflect.DeepEqual(scope.BindingIDs, s.BindingIDs) {
		t.Fatalf("expansion must retain actual input by inheritance: %+v", scope)
	}
	owned := 0
	for _, b := range r.Dataflow.Bindings {
		if b.StageID == s.ID {
			owned++
		}
	}
	if owned != len(want) {
		t.Fatalf("orphan/extra expansion binding: %d != %d", owned, len(want))
	}
	for i, w := range want {
		b := mvExpandBinding(t, r.Dataflow, s.BindingIDs[i])
		if b.Field != w.Field || b.Kind != "assignment" || b.Expression != w.Expression || b.DeclaredType != w.DeclaredType || b.StageID != s.ID || b.Ordinal != i || b.InputScopeID != s.Inputs[0].ScopeID || b.InputScopeID == s.OutputScopeID {
			t.Fatalf("output%d expected source role %+v, got %+v", i, w, b)
		}
	}
	for _, d := range r.Dataflow.Diagnostics {
		if d.StageID == s.ID {
			t.Fatalf("represented expansion has diagnostic: %+v", d)
		}
	}
	return s
}

func mvExpandCheckOpaque(t *testing.T, r *ParseResult, source string) {
	t.Helper()
	s := mvExpandStage(r)
	// Invalid native syntax may prevent any stage. It must not fabricate a
	// represented expansion; ordinary syntax diagnostics are independent evidence.
	if s == nil {
		if len(r.Errors) == 0 {
			t.Fatal("unsupported expansion vanished without diagnostic")
		}
		return
	}
	if r.Dataflow.Complete || s.Effect != "opaque" || s.Source != source || len(s.BindingIDs) != 0 {
		t.Fatalf("excluded source must stay wholly opaque: %+v", s)
	}
	scope := mvExpandScope(t, r.Dataflow, s.OutputScopeID)
	if scope.Mode != "opaque" || len(scope.BindingIDs) != 0 {
		t.Fatalf("opaque expansion published outputs: %+v", scope)
	}
	for _, b := range r.Dataflow.Bindings {
		if b.StageID == s.ID {
			t.Fatalf("partial expansion binding: %+v", b)
		}
	}
	for _, d := range r.Dataflow.Diagnostics {
		if d.StageID == s.ID && d.Code == "unsupported_stage_dataflow" {
			return
		}
	}
	t.Fatal("opaque expansion lacks its owned diagnostic")
}

func TestMVExpandLineageFrozenPublicAndJSON(t *testing.T) {
	for _, tc := range mvExpandFrozenCases(t) {
		t.Run(tc.ID, func(t *testing.T) {
			mvExpandEach(t, tc.Query, func(t *testing.T, r *ParseResult, _ any) {
				owner := r
				if tc.ID == "invocation-body" {
					if r.BindingGraph == nil || len(r.BindingGraph.Invocations) != 1 || r.BindingGraph.Invocations[0].Body == nil {
						t.Fatal("lost invocation/body owner")
					}
					owner = r.BindingGraph.Invocations[0].Body
				}
				if !tc.Expected.Represented {
					mvExpandCheckOpaque(t, owner, tc.Source)
					return
				}
				s := mvExpandCheckRepresented(t, owner, tc.Source, tc.Expected.Bindings)
				before, beforeClosed := mvExpandLocalInventory(t, owner.Dataflow, s.Inputs[0].ScopeID)
				after, afterClosed := mvExpandLocalInventory(t, owner.Dataflow, s.OutputScopeID)
				if beforeClosed != afterClosed {
					t.Fatal("expansion changed inherited schema openness")
				}
				if beforeClosed {
					var names []string
					for name := range after {
						names = append(names, name)
					}
					sort.Strings(names)
					expected := append([]string(nil), tc.Expected.Inventory...)
					sort.Strings(expected)
					if !reflect.DeepEqual(names, expected) {
						t.Fatalf("source-authored named inventory: got %v want %v", names, expected)
					}
					for _, field := range tc.Expected.Retained {
						if before[field] == "" || before[field] != after[field] {
							t.Fatalf("retained %s changed binding identity: before=%v after=%v", field, before, after)
						}
					}
				}
				for _, c := range owner.Conditions {
					if c.StageID == s.ID || c.InputScopeID == s.Inputs[0].ScopeID && c.PipeStage > s.PipeStage {
						t.Fatalf("expansion invented/promoted predicate owner: %+v", c)
					}
				}
				if tc.ID == "open-input" {
					if len(r.Conditions) != 3 {
						t.Fatal("open input lost source-authored filter leaves")
					}
					for i, field := range []string{"X", "B", "Keep"} {
						c := r.Conditions[i]
						if c.Field != field || c.InputScopeID != s.OutputScopeID || c.SourceField != "" || c.FieldBinding == nil {
							t.Fatalf("open output field ownership: %+v", c)
						}
						if i < 2 {
							if c.FieldBinding.Kind != "binding" || c.FieldBinding.BindingID != s.BindingIDs[i] || !c.IsComputed {
								t.Fatalf("open expansion output identity: %+v", c)
							}
						} else if c.FieldBinding.Kind != "input" || c.FieldBinding.BindingID != "" {
							t.Fatalf("open unexpanded column was rebound: %+v", c)
						}
					}
				}
				if tc.ID == "invocation-body" && len(owner.Conditions) != 0 {
					t.Fatal("caller filter copied into expansion body")
				}
			})
		})
	}
}

func mvExpandOutputs(pairs ...string) []mvExpandExpectedBinding {
	var out []mvExpandExpectedBinding
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, mvExpandExpectedBinding{Field: pairs[i], Kind: "assignment", Expression: pairs[i+1]})
	}
	return out
}

func mvExpandTypedOutputs(items ...string) []mvExpandExpectedBinding {
	if len(items)%3 != 0 {
		panic("mvExpandTypedOutputs requires field/expression/type triples")
	}
	out := make([]mvExpandExpectedBinding, 0, len(items)/3)
	for i := 0; i < len(items); i += 3 {
		out = append(out, mvExpandExpectedBinding{Field: items[i], Kind: "assignment", Expression: items[i+1], DeclaredType: items[i+2]})
	}
	return out
}

func TestMVExpandDeclaredTypeMetadataPublicAndJSON(t *testing.T) {
	source := "mv-expand A, X=B to typeof(long), C=Keep to typeof(string)"
	want := mvExpandTypedOutputs("A", "A", "", "X", "B", "long", "C", "Keep", "string")
	mvExpandEach(t, mvExpandClosedInput+" | "+source, func(t *testing.T, r *ParseResult, value any) {
		mvExpandCheckRepresented(t, r, source, want)
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Count(string(raw), `"declared_type"`); got != 5 || !strings.Contains(string(raw), `"declared_type":"long"`) || strings.Count(string(raw), `"declared_type":"string"`) != 2 {
			t.Fatalf("JSON must retain only explicit output types and omit the untyped binding: %s", raw)
		}
	})
}

func TestMVExpandLineageFiniteTypeAndOptionBoundaries(t *testing.T) {
	for _, command := range []string{"mv-expand", "mvexpand"} {
		for _, typ := range []string{"bool", "datetime", "decimal", "double", "dynamic", "guid", "int", "long", "real", "string", "timespan"} {
			source := command + " X=A to typeof(" + typ + ")"
			t.Run(command+"/"+typ, func(t *testing.T) {
				mvExpandEach(t, mvExpandClosedInput+" | "+source, func(t *testing.T, r *ParseResult, _ any) {
					mvExpandCheckRepresented(t, r, source, mvExpandTypedOutputs("X", "A", typ))
				})
			})
		}
		for _, limit := range []string{"1", "128", "2147483647", "2147483648"} {
			source := command + " A limit " + limit
			t.Run(command+"/limit-"+limit, func(t *testing.T) {
				mvExpandEach(t, mvExpandClosedInput+" | "+source, func(t *testing.T, r *ParseResult, _ any) {
					mvExpandCheckRepresented(t, r, source, mvExpandOutputs("A", "A"))
				})
			})
		}
	}
	source := "mv-expand kind=bag with_itemindex=Idx X = /* row */ A to typeof(long), B limit 1"
	mvExpandEach(t, mvExpandClosedInput+" | "+source, func(t *testing.T, r *ParseResult, _ any) {
		mvExpandCheckRepresented(t, r, source, mvExpandTypedOutputs("X", "A", "long", "B", "B", "", "Idx", "", ""))
	})
	for i, source := range []string{"mv-expand A limit 0", "mv-expand A limit -1", "mv-expand A limit 1+1", "mv-expand A limit N", "mv-expand kind=bag bagexpansion=array A", "mv-expand bagexpansion=bag with_itemindex=Idx A", "mv-expand A,", "mv-expand X=", "mv-expand A to typeof()", "mv-expand with_itemindex=Idx X=A, Idx=B"} {
		t.Run(fmt.Sprintf("excluded-%d", i), func(t *testing.T) {
			mvExpandEach(t, mvExpandClosedInput+" | "+source, func(t *testing.T, r *ParseResult, _ any) { mvExpandCheckOpaque(t, r, source) })
		})
	}
}

func mvExpandCheckGrouped(t *testing.T, r *ParseResult, value any, foreign bool) {
	t.Helper()
	owner := r
	path := ""
	if foreign {
		if r.BindingGraph == nil || len(r.BindingGraph.Invocations) != 1 {
			t.Fatal("missing invocation graph")
		}
		owner = r.BindingGraph.Invocations[0].Body
		path = "/binding_graph/invocations/0/body"
	}
	s := mvExpandCheckRepresented(t, owner, mvExpandGroupedSource, mvExpandTypedOutputs("X", "A", "long", "B", "B", ""))
	if len(r.Conditions) != 3 {
		t.Fatalf("option/type/source text became filter leaves: %+v", r.Conditions)
	}
	var where *DataflowStage
	for i := range r.Dataflow.Stages {
		if r.Dataflow.Stages[i].Command == "where" {
			where = &r.Dataflow.Stages[i]
		}
	}
	if where == nil || len(where.Inputs) != 1 {
		t.Fatal("missing actual downstream where owner")
	}
	for i, w := range []struct {
		field, value, source string
		kind                 OperandKind
	}{{"X", "1", "1", OperandNumber}, {"B", "2", "2", OperandNumber}, {"Keep", "k", `"k"`, OperandString}} {
		c := r.Conditions[i]
		if c.Field != w.field || c.Operator != "==" || c.Negated || c.Value != w.value || c.RHS == nil || c.RHS.Kind != w.kind || c.RHS.Value != w.value || c.RHS.Source != w.source || c.RHS.Type != "" || len(c.RHS.Items) != 0 || c.RHS.FieldBinding != nil || c.StageID != where.ID || c.InputScopeID != where.Inputs[0].ScopeID || c.PipeStage != where.PipeStage || c.Pipeline != where.Pipeline || c.SourceField != "" || c.FieldBinding == nil || c.FieldBinding.Kind != "binding" {
			t.Fatalf("typed equality/actual filter owner%d: %+v", i, c)
		}
		if i < 2 {
			if !c.IsComputed || c.FieldBinding.BindingID != s.BindingIDs[i] || c.FieldBinding.BindingQueryPath != path {
				t.Fatalf("derived expansion identity/hint%d: %+v", i, c)
			}
		} else {
			// Keep is a carried constructor field, never an expansion-owned binding.
			if c.FieldBinding.BindingQueryPath != "" {
				t.Fatalf("retained constructor rebound into body: %+v", c)
			}
			b := mvExpandBinding(t, r.Dataflow, c.FieldBinding.BindingID)
			if b.Field != "Keep" || b.Kind != "generated" {
				t.Fatalf("retained constructor identity: %+v", b)
			}
		}
	}
	want := &ConditionExpression{Operator: BooleanOr, Children: []*ConditionExpression{{Operator: BooleanAnd, Children: []*ConditionExpression{{Operator: BooleanCondition, ConditionIndex: 0}, {Operator: BooleanCondition, ConditionIndex: 1}}}, {Operator: BooleanCondition, ConditionIndex: 2}}}
	expected := fingerprintConditionExpression(want, r.Conditions)
	switch v := value.(type) {
	case *ParseResult:
		if v.ExpressionIncomplete || v.Expression == nil || !reflect.DeepEqual(fingerprintConditionExpression(v.Expression, v.Conditions), expected) {
			t.Fatalf("authored Boolean group changed: %+v", v.Expression)
		}
	case *SemanticQuery:
		if v.ExpressionIncomplete || v.Expression == nil || !reflect.DeepEqual(fingerprintSemanticExpression(v.Expression), expected) {
			t.Fatalf("semantic Boolean group changed: %+v", v.Expression)
		}
	}
}

// The primary source establishes adding an item-index output but does not
// specify collisions with existing unexpanded columns. Root froze this narrower
// closed-input rejection separately; open-schema validity remains a precondition.
func TestMVExpandLineageIndexExistingClosedColumnStaysOpaque(t *testing.T) {
	const source = "mv-expand with_itemindex=Idx A"
	for i, input := range []string{
		"datatable(A:dynamic,Idx:long)[dynamic([1]),0]",
		"datatable(A:dynamic,Idx:long)[dynamic([1]),0] | where Idx == 0",
		"Events | extend Idx=1",
	} {
		t.Run(fmt.Sprintf("known-input-%d", i), func(t *testing.T) {
			mvExpandEach(t, input+" | "+source, func(t *testing.T, r *ParseResult, _ any) { mvExpandCheckOpaque(t, r, source) })
		})
	}
}

func TestMVExpandLineageGroupedActualOwnersAndJSON(t *testing.T) {
	for _, foreign := range []bool{false, true} {
		query := mvExpandClosedInput + " | " + mvExpandGroupedSource + mvExpandGroupedFilter
		if foreign {
			query = "let F=(T:(A:dynamic,B:dynamic,Keep:string)){ T | " + mvExpandGroupedSource + " }; " + mvExpandClosedInput + " | invoke F()" + mvExpandGroupedFilter
		}
		t.Run(fmt.Sprintf("foreign-%v", foreign), func(t *testing.T) {
			mvExpandEach(t, query, func(t *testing.T, r *ParseResult, value any) { mvExpandCheckGrouped(t, r, value, foreign) })
		})
	}
}

func TestMVExpandLineageFiltersRemainAtTheirStages(t *testing.T) {
	query := mvExpandClosedInput + ` | where Keep == "k" | mv-expand A | where A == 1`
	mvExpandEach(t, query, func(t *testing.T, r *ParseResult, _ any) {
		s := mvExpandCheckRepresented(t, r, "mv-expand A", mvExpandOutputs("A", "A"))
		if len(r.Conditions) != 2 {
			t.Fatal("filters lost or expansion added a predicate")
		}
		for i, c := range r.Conditions {
			var owner *DataflowStage
			for j := range r.Dataflow.Stages {
				if r.Dataflow.Stages[j].ID == c.StageID {
					owner = &r.Dataflow.Stages[j]
				}
			}
			if owner == nil || owner.Command != "where" || len(owner.Inputs) != 1 || c.InputScopeID != owner.Inputs[0].ScopeID || c.SourceField != "" {
				t.Fatalf("filter lost actual owner: %+v", c)
			}
			if i == 0 && (c.Field != "Keep" || owner.PipeStage >= s.PipeStage) || i == 1 && (c.Field != "A" || owner.PipeStage <= s.PipeStage || c.FieldBinding == nil || c.FieldBinding.BindingID != s.BindingIDs[0]) {
				t.Fatalf("filter moved across expansion: %+v", c)
			}
		}
	})
}

func TestMVExpandNamedToDynamicExpressionPreservesGroupedPositiveEquality(t *testing.T) {
	const query = `datatable(Entities:dynamic,Source:string,RiskLevel:string)[dynamic(["x"]),"web","high"] | mv-expand ExpandedEntity = todynamic(Entities) | where (ExpandedEntity == "x" and Source == "web") or RiskLevel == "high"`
	const stageSource = `mv-expand ExpandedEntity = todynamic(Entities)`
	wantExpression := &ConditionExpression{Operator: BooleanOr, Children: []*ConditionExpression{
		{Operator: BooleanAnd, Children: []*ConditionExpression{
			{Operator: BooleanCondition, ConditionIndex: 0},
			{Operator: BooleanCondition, ConditionIndex: 1},
		}},
		{Operator: BooleanCondition, ConditionIndex: 2},
	}}
	wantExpressionShape := `or(and(ExpandedEntity=="x",Source=="web"),RiskLevel=="high")`
	wantConditions := []struct{ field, value string }{
		{"ExpandedEntity", "x"},
		{"Source", "web"},
		{"RiskLevel", "high"},
	}
	for i, value := range allQueryAPIs(query) {
		t.Run(fmt.Sprintf("api-%d", i), func(t *testing.T) {
			r := legacyParseResult(t, value)
			if len(r.Errors) != 0 || r.ExpressionIncomplete || r.Dataflow == nil || !r.Dataflow.Complete {
				t.Fatalf("complete named dynamic expansion required, errors=%v incomplete=%v dataflow=%+v", r.Errors, r.ExpressionIncomplete, r.Dataflow)
			}
			var gotExpressionShape string
			switch result := value.(type) {
			case *ParseResult:
				if result.Expression == nil || !reflect.DeepEqual(result.Expression, wantExpression) {
					t.Fatalf("positive equality AND/OR tree changed: got %+v want %+v", result.Expression, wantExpression)
				}
				gotExpressionShape = mvExpandConditionExpressionShape(result.Expression, result.Conditions)
			case *SemanticQuery:
				gotExpressionShape = mvExpandSemanticExpressionShape(result.Expression)
			default:
				t.Fatalf("unexpected public API result type %T", value)
			}
			if gotExpressionShape != wantExpressionShape {
				t.Fatalf("positive equality AND/OR leaves changed: got %q want %q", gotExpressionShape, wantExpressionShape)
			}
			if len(r.Conditions) != len(wantConditions) {
				t.Fatalf("condition inventory = %+v", r.Conditions)
			}
			for j, want := range wantConditions {
				got := r.Conditions[j]
				if got.Field != want.field || got.Operator != "==" || got.Value != want.value || got.Negated {
					t.Fatalf("condition%d = %+v, want positive equality %s == %q", j, got, want.field, want.value)
				}
			}
			s := mvExpandStage(r)
			if s == nil || s.Source != stageSource || s.Effect != "assign" || len(s.Inputs) != 1 || len(s.BindingIDs) != 1 {
				t.Fatalf("named dynamic expansion stage = %+v", s)
			}
			binding := mvExpandBinding(t, r.Dataflow, s.BindingIDs[0])
			if binding.Field != "ExpandedEntity" || binding.Expression != "todynamic(Entities)" || binding.Kind != "assignment" || binding.InputScopeID != s.Inputs[0].ScopeID {
				t.Fatalf("authored function expression was not retained as a named assignment: %+v", binding)
			}
			if r.Conditions[0].FieldBinding == nil || r.Conditions[0].FieldBinding.BindingID != binding.ID || r.Conditions[0].SourceField != "" {
				t.Fatalf("filter binding escaped expansion output ownership: %+v", r.Conditions[0])
			}
		})
	}
}

func TestMVExpandNamedToDynamicExpressionRequiresVisibleInputAndKeepsOtherCallsOpaque(t *testing.T) {
	for _, tc := range []struct{ name, source string }{
		{name: "missing input", source: `mv-expand ExpandedEntity = todynamic(Missing)`},
		{name: "different computed function", source: `mv-expand ExpandedEntity = array_concat(Entities, Entities)`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query := `datatable(Entities:dynamic,Source:string)[dynamic(["x"]),"web"] | ` + tc.source
			mvExpandEach(t, query, func(t *testing.T, r *ParseResult, _ any) {
				mvExpandCheckOpaque(t, r, tc.source)
			})
		})
	}
}

func mvExpandConditionExpressionShape(expression *ConditionExpression, conditions []Condition) string {
	if expression == nil {
		return ""
	}
	if expression.Operator == BooleanCondition {
		if expression.ConditionIndex < 0 || expression.ConditionIndex >= len(conditions) {
			return "invalid-condition-index"
		}
		condition := conditions[expression.ConditionIndex]
		return fmt.Sprintf("%s%s%q", condition.Field, condition.Operator, condition.Value)
	}
	children := make([]string, len(expression.Children))
	for i, child := range expression.Children {
		children[i] = mvExpandConditionExpressionShape(child, conditions)
	}
	return fmt.Sprintf("%s(%s)", expression.Operator, strings.Join(children, ","))
}

func mvExpandSemanticExpressionShape(expression *SemanticExpression) string {
	if expression == nil {
		return ""
	}
	if expression.Operator == BooleanCondition {
		if expression.Condition == nil {
			return "missing-condition"
		}
		condition := expression.Condition
		return fmt.Sprintf("%s%s%q", condition.Field, condition.Operator, condition.Value)
	}
	children := make([]string, len(expression.Children))
	for i, child := range expression.Children {
		children[i] = mvExpandSemanticExpressionShape(child)
	}
	return fmt.Sprintf("%s(%s)", expression.Operator, strings.Join(children, ","))
}

// Corrupt the actual public graph, not a stand-in fixture. Existing generic
// finalization authenticates graph structure; this lane must additionally prove
// source inventory and derived-value hints. Baseline admission is a prerequisite.
func mvExpandRequireFinalizerReject(t *testing.T, r *ParseResult) {
	t.Helper()
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	defer func() {
		v := recover()
		failure, ok := v.(budgetAbort)
		if !ok || !strings.Contains(failure.err.Error(), "dataflow source unavailable") {
			t.Fatalf("wanted controlled structural rejection, got %T %v", v, v)
		}
	}()
	finalizeDataflow(r, budget)
}

func TestMVExpandLineageValidatorRejectsCorruption(t *testing.T) {
	cases := []struct {
		name   string
		change func(*ParseResult, *DataflowStage, *FieldScope)
	}{
		{"name", func(r *ParseResult, s *DataflowStage, _ *FieldScope) {
			mvExpandBinding(t, r.Dataflow, s.BindingIDs[0]).Field = "Wrong"
		}},
		{"expression", func(r *ParseResult, s *DataflowStage, _ *FieldScope) {
			mvExpandBinding(t, r.Dataflow, s.BindingIDs[0]).Expression = "B"
		}},
		{"input scope", func(r *ParseResult, s *DataflowStage, _ *FieldScope) {
			mvExpandBinding(t, r.Dataflow, s.BindingIDs[0]).InputScopeID = s.OutputScopeID
		}},
		{"order", func(_ *ParseResult, s *DataflowStage, scope *FieldScope) {
			s.BindingIDs[0], s.BindingIDs[1] = s.BindingIDs[1], s.BindingIDs[0]
			scope.BindingIDs = append([]string(nil), s.BindingIDs...)
		}},
		{"ordinal", func(r *ParseResult, s *DataflowStage, _ *FieldScope) {
			mvExpandBinding(t, r.Dataflow, s.BindingIDs[0]).Ordinal = 1
		}},
		{"stage owner", func(r *ParseResult, s *DataflowStage, _ *FieldScope) {
			mvExpandBinding(t, r.Dataflow, s.BindingIDs[0]).StageID = r.Dataflow.Stages[0].ID
		}},
		{"scope mode", func(_ *ParseResult, _ *DataflowStage, scope *FieldScope) { scope.Mode = "closed" }},
		{"scope parent", func(_ *ParseResult, s *DataflowStage, scope *FieldScope) { scope.ParentID = s.OutputScopeID }},
		{"scope bindings", func(_ *ParseResult, _ *DataflowStage, scope *FieldScope) { scope.BindingIDs = nil }},
		{"missing binding", func(r *ParseResult, s *DataflowStage, scope *FieldScope) {
			id := s.BindingIDs[1]
			for i, b := range r.Dataflow.Bindings {
				if b.ID == id {
					r.Dataflow.Bindings = append(r.Dataflow.Bindings[:i], r.Dataflow.Bindings[i+1:]...)
					break
				}
			}
			s.BindingIDs = s.BindingIDs[:1]
			scope.BindingIDs = append([]string(nil), s.BindingIDs...)
		}},
		{"extra binding", func(r *ParseResult, s *DataflowStage, scope *FieldScope) {
			b := *mvExpandBinding(t, r.Dataflow, s.BindingIDs[0])
			b.ID = "extra"
			b.Field = "Extra"
			b.Ordinal = len(s.BindingIDs)
			r.Dataflow.Bindings = append(r.Dataflow.Bindings, b)
			s.BindingIDs = append(s.BindingIDs, b.ID)
			scope.BindingIDs = append([]string(nil), s.BindingIDs...)
		}},
		{"type hint", func(r *ParseResult, s *DataflowStage, _ *FieldScope) {
			mvExpandBinding(t, r.Dataflow, s.BindingIDs[0]).DeclaredType = "string"
		}},
		{"type on untyped sibling", func(r *ParseResult, s *DataflowStage, _ *FieldScope) {
			mvExpandBinding(t, r.Dataflow, s.BindingIDs[1]).DeclaredType = "long"
		}},
		{"physical hint", func(r *ParseResult, _ *DataflowStage, _ *FieldScope) { r.Conditions[0].SourceField = "A" }},
		{"source kind", func(_ *ParseResult, s *DataflowStage, _ *FieldScope) {
			s.Source = "mv-expand kind=invalid X=A to typeof(long), B"
		}},
		{"source limit", func(_ *ParseResult, s *DataflowStage, _ *FieldScope) { s.Source += " limit 0" }},
		{"source spelling", func(_ *ParseResult, s *DataflowStage, _ *FieldScope) { s.Source = "mvexpand X=A to typeof(long), B" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := ExtractConditions(mvExpandClosedInput + " | " + mvExpandGroupedSource + mvExpandGroupedFilter)
			s := mvExpandCheckRepresented(t, r, mvExpandGroupedSource, mvExpandTypedOutputs("X", "A", "long", "B", "B", ""))
			tc.change(r, s, mvExpandScope(t, r.Dataflow, s.OutputScopeID))
			mvExpandRequireFinalizerReject(t, r)
		})
	}
	for _, change := range []string{"expression", "order"} {
		t.Run("index "+change, func(t *testing.T) {
			source := "mv-expand with_itemindex=Idx A"
			r := ExtractConditions(mvExpandClosedInput + " | " + source)
			s := mvExpandCheckRepresented(t, r, source, mvExpandOutputs("A", "A", "Idx", ""))
			if change == "expression" {
				mvExpandBinding(t, r.Dataflow, s.BindingIDs[1]).Expression = "A"
			} else {
				mvExpandBinding(t, r.Dataflow, s.BindingIDs[0]).Field = "Idx"
				mvExpandBinding(t, r.Dataflow, s.BindingIDs[1]).Field = "A"
			}
			mvExpandRequireFinalizerReject(t, r)
		})
	}
}

func TestMVExpandLineageValidatorRejectsOpaqueCorruption(t *testing.T) {
	for _, change := range []string{"binding", "scope binding", "diagnostic"} {
		t.Run(change, func(t *testing.T) {
			source := "mv-expand A, X=Missing"
			r := ExtractConditions(mvExpandClosedInput + " | " + source)
			mvExpandCheckOpaque(t, r, source)
			s := mvExpandStage(r)
			scope := mvExpandScope(t, r.Dataflow, s.OutputScopeID)
			switch change {
			case "binding":
				b := FieldBinding{ID: "opaque-extra", StageID: s.ID, Field: "A", Kind: "assignment", Expression: "A", InputScopeID: s.Inputs[0].ScopeID}
				r.Dataflow.Bindings = append(r.Dataflow.Bindings, b)
				s.BindingIDs = []string{b.ID}
				scope.BindingIDs = []string{b.ID}
			case "scope binding":
				scope.BindingIDs = []string{r.Dataflow.Bindings[0].ID}
			case "diagnostic":
				var ds []DataflowDiagnostic
				for _, d := range r.Dataflow.Diagnostics {
					if d.StageID != s.ID || d.Code != "unsupported_stage_dataflow" {
						ds = append(ds, d)
					}
				}
				r.Dataflow.Diagnostics = ds
			}
			mvExpandRequireFinalizerReject(t, r)
		})
	}
}

// R1 source expectations were frozen before the repair's native RED/fix. A
// declared visible formal column remains known when its actual is open; this
// fact is separate from row attribution. The later independently frozen legacy
// function-body repair promotes the four retained legacy queries to body owners;
// the original R1 failed freeze and exclusion adjudication remain historical.
// Omitting/removing the name must not
// become a blanket formal ban. Neither spelling asserts collision execution.
func TestMVExpandLineageDeclaredFormalIndexCollision(t *testing.T) {
	for _, command := range []string{"mv-expand", "mvexpand"} {
		for _, tc := range []struct {
			name, schema, prefix string
			represented          bool
		}{
			{"declared-open", "A:dynamic,Idx:long", "", false},
			{"declared-through-extend", "A:dynamic,Idx:long", " | extend Carry=1", false},
			{"omitted-open", "A:dynamic", "", true},
			{"removed-before-expansion", "A:dynamic,Idx:long", " | project-away Idx", true},
		} {
			t.Run(tc.name+"/"+command, func(t *testing.T) {
				source := command + " with_itemindex=Idx A"
				query := "let F=(T:(" + tc.schema + ")){ T" + tc.prefix + " | " + source + " }; Events | invoke F()"
				mvExpandEach(t, query, func(t *testing.T, root *ParseResult, _ any) {
					if len(root.Errors) != 0 || root.BindingGraph == nil || len(root.BindingGraph.Invocations) != 1 {
						t.Fatalf("missing actual invocation graph: %+v", root)
					}
					invocation := root.BindingGraph.Invocations[0]

					if invocation.Body == nil {
						t.Fatal("modern invocation lost body owner")
					}
					body := invocation.Body
					if len(root.Conditions) != 0 || len(body.Conditions) != 0 {
						t.Fatal("index/formal declaration invented global or child predicates")
					}
					if !tc.represented {
						mvExpandCheckOpaque(t, body, source)
						if root.Dataflow == nil || root.Dataflow.Complete {
							t.Fatal("opaque expansion body incorrectly completed caller dataflow")
						}
						return
					}
					stage := mvExpandCheckRepresented(t, body, source, mvExpandOutputs("A", "A", "Idx", ""))
					if root.Dataflow == nil || !root.Dataflow.Complete || body.Dataflow == root.Dataflow || stage.InvocationID != "" {
						t.Fatal("represented body lost its independent actual input ownership")
					}
				})
			})
		}
	}
}
