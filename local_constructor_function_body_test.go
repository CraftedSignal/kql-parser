package kql

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

type localConstructorCase struct {
	name, query, field, source string
	chain                      []string
	outer                      bool
}

func localConstructorCases() []localConstructorCase {
	return []localConstructorCase{
		{"mvexpand", "let mvexpand=datatable(A:long)[1]; let F=(){ let mvexpand=datatable(A:long)[2]; mvexpand }; F() | where A == 2", "A", "datatable(A:long)[2]", []string{"F", "mvexpand"}, true},
		{"mvapply", "let mvapply=datatable(A:long)[1]; let F=(){ let mvapply=datatable(A:long)[2]; mvapply }; F() | where A == 2", "A", "datatable(A:long)[2]", []string{"F", "mvapply"}, true},
		{"filter", "let filter=datatable(A:long)[1]; let F=(){ let filter=datatable(A:long)[2]; filter }; F() | where A == 2", "A", "datatable(A:long)[2]", []string{"F", "filter"}, true},
		{"mvexpandSuffix", "let mvexpandSuffix=datatable(A:long)[1]; let F=(){ let mvexpandSuffix=datatable(A:long)[2]; mvexpandSuffix }; F() | where A == 2", "A", "datatable(A:long)[2]", []string{"F", "mvexpandSuffix"}, true},
		{"prefixmvapply", "let prefixmvapply=datatable(A:long)[1]; let F=(){ let prefixmvapply=datatable(A:long)[2]; prefixmvapply }; F() | where A == 2", "A", "datatable(A:long)[2]", []string{"F", "prefixmvapply"}, true},
		{"MVEXPAND", "let MVEXPAND=datatable(A:long)[1]; let F=(){ let MVEXPAND=datatable(A:long)[2]; MVEXPAND }; F() | where A == 2", "A", "datatable(A:long)[2]", []string{"F", "MVEXPAND"}, true},
		{"Q", "let Q=datatable(A:long)[1]; let F=(){ let Q=datatable(A:long)[2]; Q }; F() | where A == 2", "A", "datatable(A:long)[2]", []string{"F", "Q"}, true},
		{"local-only", "let F=(){ let Q=datatable(A:long)[2]; Q }; F() | where A == 2", "A", "datatable(A:long)[2]", []string{"F", "Q"}, false},
		{"grouped", "let Q=datatable(A:long)[1]; let F=(){ let Q=datatable(A:long)[2]; Q }; F() | where (A == 2 and A == 3) or A == 4", "A", "datatable(A:long)[2]", []string{"F", "Q"}, true},
		{"quoted", "let ['Q space']=datatable(['A space']:long)[1]; let F=(){ let ['Q space']=datatable(['A space']:long)[2]; ['Q space'] }; F() | where ['A space'] == 2", "A space", "datatable(['A space']:long)[2]", []string{"F", "Q space"}, true},
		{"direct", "let F=(){ datatable(A:long)[2] }; F() | where A == 2", "A", "datatable(A:long)[2]", []string{"F"}, false},
		{"nested", "let F=(){ let G=(){ datatable(A:long)[2] }; G() }; F() | where A == 2", "A", "datatable(A:long)[2]", []string{"F", "G"}, false},
		{"bracket-string", "let F=(){ let Q=datatable(A:long,B:string)[2,\"x]y\"]; Q }; F() | where A == 2", "A", "datatable(A:long,B:string)[2,\"x]y\"]", []string{"F", "Q"}, false},
		{"empty-direct", "let F=(){ datatable(A:long)[] }; F() | where A == 2", "A", "datatable(A:long)[]", []string{"F"}, false},
		{"empty-local", "let F=(){ let Q=datatable(A:long)[]; Q }; F() | where A == 2", "A", "datatable(A:long)[]", []string{"F", "Q"}, false},
		{"empty-direct-spaced", "let F=(){ datatable(A:long)[ ] }; F() | where A == 2", "A", "datatable(A:long)[ ]", []string{"F"}, false},
		{"empty-local-spaced", "let F=(){ let Q=datatable(A:long)[ ]; Q }; F() | where A == 2", "A", "datatable(A:long)[ ]", []string{"F", "Q"}, false},
	}
}

// Expected source facts were frozen before product edits. IDs below are used
// only after their independently authored declaration/source roles are proved.
func localConstructorError(r *ParseResult, value any, tc localConstructorCase) error {
	bad := func(s string) error { return fmt.Errorf("local constructor: %s", s) }
	if r == nil || len(r.Errors) != 0 || r.ExpressionIncomplete || r.Dataflow == nil || !r.Dataflow.Complete || r.BindingGraph == nil || !r.BindingGraph.Complete {
		return bad("incomplete caller/body")
	}
	g := r.BindingGraph
	if len(g.Invocations) != len(tc.chain) || len(g.Declarations) != len(tc.chain)+map[bool]int{true: 1, false: 0}[tc.outer] || len(r.DataSources) != 0 || len(r.DataSourcePatterns) != 0 {
		return bad("inventory")
	}
	slice := func(s AuthoredSourceSpan) string {
		if s.StartByte < 0 || s.EndByte < s.StartByte || s.EndByte > len(tc.query) {
			return "invalid"
		}
		return tc.query[s.StartByte:s.EndByte]
	}
	decls := map[string]BindingDeclaration{}
	lastStart := -1
	searchFrom := 0
	for ordinal, d := range g.Declarations {
		index := ordinal
		if tc.outer {
			index--
		}
		name := tc.chain[len(tc.chain)-1]
		expectedExpression := strings.Replace(tc.source, "[2]", "[1]", 1)
		if index >= 0 {
			name = tc.chain[index]
			expectedExpression = tc.source
			if index == 0 {
				start := strings.Index(tc.query, "let F=") + len("let F=")
				expectedExpression = tc.query[start:strings.Index(tc.query, "; F()")]
			} else if tc.name == "nested" {
				expectedExpression = "(){ " + tc.source + " }"
			}
		}
		rawName := name
		if strings.Contains(name, " ") {
			rawName = "['" + name + "']"
		}
		header := strings.Index(tc.query[searchFrom:], "let "+rawName+"=")
		if header < 0 {
			return bad("unfrozen declaration header")
		}
		nameStart := searchFrom + header + len("let ")
		nameEnd := nameStart + len(rawName)
		searchFrom = nameEnd
		if d.Name != name || d.NameSpan != (AuthoredSourceSpan{StartByte: nameStart, EndByte: nameEnd}) || d.Expression != expectedExpression || d.ExpressionSpan != (AuthoredSourceSpan{StartByte: nameEnd + 1, EndByte: nameEnd + 1 + len(expectedExpression)}) {
			return bad("exact authored declaration spans")
		}
		if d.ID == "" || d.NameSpan.StartByte <= lastStart || slice(d.ExpressionSpan) != d.Expression || d.EnvironmentID == "" {
			return bad("declaration identity/span")
		}
		if _, ok := decls[d.ID]; ok {
			return bad("duplicate declaration id")
		}
		decls[d.ID] = d
		lastStart = d.NameSpan.StartByte
	}
	var outer *BindingDeclaration
	if tc.outer {
		d := g.Declarations[0]
		outer = &d
		if d.Name != tc.chain[len(tc.chain)-1] || d.Kind != "let" || !d.Tabular || !strings.Contains(d.Expression, "[1]") {
			return bad("outer owner")
		}
	}
	var previous *BindingInvocation
	var final *ParseResult
	for i, name := range tc.chain {
		inv := &g.Invocations[i]
		d, ok := decls[inv.DeclarationID]
		if !ok || d.Name != name || !d.Tabular || len(d.Formals) != 0 || !inv.Complete || inv.Body == nil || len(inv.Arguments) != 0 || len(inv.Diagnostics) != 0 || inv.BodySpan != d.BodySpan {
			return bad("selected declaration/invocation/body")
		}
		if outer != nil && d.ID == outer.ID {
			return bad("outer/local declaration swap")
		}
		if i == 0 {
			if d.Kind != "function" || inv.Kind != "function" || slice(d.NameSpan) != "F" || slice(inv.SourceSpan) != "F()" || inv.ParentID != "" {
				return bad("F identity")
			}
		} else if inv.ParentID != previous.ID {
			return bad("child invocation parent")
		}
		if i < len(tc.chain)-1 {
			target := tc.chain[i+1]
			raw := slice(d.BodySpan)
			if d.Kind != "function" || !strings.Contains(raw, target) || strings.Contains(raw, "let ") {
				return bad("evaluated return owner")
			}
		} else if d.Expression != tc.source && slice(d.BodySpan) != tc.source {
			return bad("final source declaration")
		}
		b := inv.Body
		if b == r || b.Dataflow == nil || !b.Dataflow.Complete || len(b.Errors) != 0 || len(b.Conditions) != 0 || b.Expression != nil || b.BindingGraph != nil {
			return bad("separate unfiltered body")
		}
		expectedPath := fmt.Sprintf("/binding_graph/invocations/%d/body", i)
		owner := r
		if previous != nil {
			owner = previous.Body
		}
		found := false
		for _, s := range owner.Dataflow.Scopes {
			if s.ID == owner.Dataflow.OutputScopeID && i > 0 || i == 0 && s.ID == r.Dataflow.Stages[0].Inputs[0].ScopeID {
				if s.Mode == "reference" && s.InvocationID == inv.ID && s.Target != nil && s.Target.QueryPath == expectedPath && s.Target.ScopeID == b.Dataflow.OutputScopeID {
					found = true
				}
			}
		}
		if !found {
			return bad("body/reference target")
		}
		previous = inv
		final = b
	}
	return localConstructorResultError(r, value, tc, final)
}

func localConstructorResultError(r *ParseResult, value any, tc localConstructorCase, final *ParseResult) error {
	columns := []BindingColumn{{Name: tc.field, Type: "long"}}
	if tc.name == "bracket-string" {
		columns = append(columns, BindingColumn{Name: "B", Type: "string"})
	}
	return localConstructorResultColumnsError(r, value, tc, final, columns)
}
func localConstructorResultColumnsError(r *ParseResult, value any, tc localConstructorCase, final *ParseResult, columns []BindingColumn) error {
	bad := func(s string) error { return fmt.Errorf("local constructor: %s", s) }
	if final == nil || len(final.Dataflow.Stages) != 1 {
		return bad("constructor stage inventory")
	}
	stage := final.Dataflow.Stages[0]
	if stage.Command != "datatable" || stage.Source != tc.source || stage.Effect != "generate" || len(stage.Inputs) != 0 || stage.PipeStage != -1 || stage.OutputScopeID != final.Dataflow.OutputScopeID {
		return bad("constructor source owner")
	}
	if len(final.Dataflow.Bindings) != len(stage.BindingIDs) || len(stage.BindingIDs) != len(columns) {
		return bad("constructor binding inventory")
	}

	var binding *FieldBinding
	for i, want := range columns {
		b := &final.Dataflow.Bindings[i]
		if b.Field != want.Name || b.Kind != "generated" || b.DeclaredType != want.Type || b.Expression != "" || b.StageID != stage.ID || b.Ordinal != i || b.InputScopeID != "" || b.ID != stage.BindingIDs[i] {
			return bad("ordered generated columns")
		}
		if b.Field == tc.field {
			binding = b
		}
	}
	if binding == nil {
		return bad("generated predicate column")
	}

	closed := false
	for _, s := range final.Dataflow.Scopes {
		if s.ID == stage.OutputScopeID && s.Mode == "closed" && reflect.DeepEqual(s.BindingIDs, stage.BindingIDs) {
			closed = true
		}
	}
	if !closed || len(r.Dataflow.Stages) != 1 || len(r.Dataflow.Bindings) != 0 {
		return bad("closed constructor/root stages")
	}
	where := r.Dataflow.Stages[0]
	if where.Command != "where" || where.Effect != "filter" || len(where.Inputs) != 1 || where.Source != "where "+strings.SplitN(tc.query, " | where ", 2)[1] {
		return bad("where stage")
	}
	values := []string{"2"}
	logicals := []string{"AND"}
	tree := tc.field + "=2"
	if tc.name == "grouped" {
		values = []string{"2", "3", "4"}
		logicals = []string{"AND", "AND", "OR"}
		tree = "or(and(A=2,A=3),A=4)"
	}
	var flat []Condition
	var embedded []*Condition
	switch actual := value.(type) {
	case *ParseResult:
		flat = actual.Conditions
	case *SemanticQuery:
		flat = actual.Conditions
		embedded = legacyFunctionSemanticLeaves(actual.Expression)
		if len(embedded) != len(values) {
			return bad("embedded leaves")
		}
	default:
		return bad("public type")
	}
	if len(flat) != len(values) || len(r.Conditions) != len(values) {
		return bad("flat leaves")
	}
	for i, n := range values {
		want := Condition{Field: tc.field, Operator: "==", Value: n, RHS: &Operand{Kind: OperandNumber, Source: n, Value: n}, StageID: where.ID, InputScopeID: where.Inputs[0].ScopeID, FieldBinding: &FieldBindingRef{ScopeID: where.Inputs[0].ScopeID, Kind: "binding", BindingID: binding.ID, BindingQueryPath: fmt.Sprintf("/binding_graph/invocations/%d/body", len(tc.chain)-1)}, PipeStage: where.PipeStage, Pipeline: where.Pipeline, LogicalOp: logicals[i], IsComputed: true}
		if legacyFunctionLeafError(&r.Conditions[i], want) != nil || legacyFunctionLeafError(&flat[i], want) != nil {
			return bad("flat typed/owned leaf")
		}
		if embedded != nil && legacyFunctionLeafError(embedded[i], want) != nil {
			return bad("embedded typed/owned leaf")
		}
	}
	if legacyFunctionPublicTree(value) != tree {
		return bad("Boolean grouping")
	}
	return nil
}

func TestLocalConstructorFunctionBodyOwnership(t *testing.T) {
	for _, tc := range localConstructorCases() {
		t.Run(tc.name, func(t *testing.T) {
			mvExpandEach(t, tc.query, func(t *testing.T, r *ParseResult, value any) {
				if err := localConstructorError(r, value, tc); err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

// Explicit later split-token promotion; historical fixture/RED/adjudication stay.
func TestLocalConstructorFunctionBodyRetainedSplitNeighbor(t *testing.T) {
	tc := localConstructorCases()[12]
	mvExpandEach(t, tc.query, func(t *testing.T, r *ParseResult, value any) {
		if err := localConstructorError(r, value, tc); err != nil {
			t.Fatal(err)
		}
	})
}

func TestLocalConstructorFunctionBodyMalformed(t *testing.T) {
	for _, payload := range []string{"1,,2", ",1"} {
		for _, prefix := range []string{"", "let Outside=datatable(A:long)[1]; "} {
			q := prefix + "let F=(){ let Q=datatable(A:long)[" + payload + "]; Q }; F() | where A == 2"
			mvExpandEach(t, q, func(t *testing.T, r *ParseResult, _ any) {
				if len(r.Errors) == 0 && !r.ExpressionIncomplete && r.Dataflow != nil && r.Dataflow.Complete {
					t.Fatalf("invalid payload gained complete owner: %q", payload)
				}
			})
		}
	}
	for _, body := range []string{"let Q=datatable(A:long)[2; Q", "let Q=datatable()[2]; Q", "let Q=datatable(A:long)[2] Q", "let Q=datatable(A:long)[2]; Q } trailing"} {
		q := "let F=(){ " + body + " }; F() | where A == 2"
		mvExpandEach(t, q, func(t *testing.T, r *ParseResult, _ any) {
			if len(r.Errors) == 0 && !r.ExpressionIncomplete && r.Dataflow != nil && r.Dataflow.Complete {
				t.Fatalf("malformed declaration gained authority: %s", q)
			}
		})
	}
}

func TestLocalConstructorFunctionBodyResources(t *testing.T) {
	q := localConstructorCases()[0].query
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, r := range []*ParseResult{ExtractConditionsContext(ctx, q), ExtractConditionsWithDeclarationsContext(ctx, q), legacyParseResult(t, AnalyzeQueryContext(ctx, q)), legacyParseResult(t, AnalyzeQueryWithDeclarationsContext(ctx, q))} {
		if len(r.Errors) == 0 || len(r.Conditions) != 0 || r.BindingGraph != nil || r.Dataflow != nil {
			t.Fatal("canceled extraction published authority")
		}
	}
	limits := defaultParseLimits()
	limits.maxWork = 1
	r := extractConditionsContext(context.Background(), q, limits)
	if len(r.Errors) == 0 || len(r.Conditions) != 0 || r.BindingGraph != nil || r.Dataflow != nil {
		t.Fatal("bounded extraction published authority")
	}
}

func localConstructorCorruptCondition(t *testing.T, c *Condition, path string, change any) {
	t.Helper()
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var object map[string]any
	if err = json.Unmarshal(raw, &object); err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(path, ".")
	owner := object
	for _, part := range parts[:len(parts)-1] {
		next, ok := owner[part].(map[string]any)
		if !ok {
			t.Fatalf("missing frozen path %s", path)
		}
		owner = next
	}
	owner[parts[len(parts)-1]] = change
	raw, err = json.Marshal(object)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, c); err != nil {
		t.Fatal(err)
	}
}

func TestLocalConstructorFunctionBodySensitivity(t *testing.T) {
	tc := localConstructorCases()[8] // Independently frozen grouped source.
	changes := map[string]any{}
	if err := json.Unmarshal([]byte("{\"field\":\"wrong\",\"operator\":\"!=\",\"value\":\"99\",\"negated\":true,\"rhs\":null,\"rhs.kind\":\"string\",\"rhs.source\":\"99\",\"rhs.value\":\"99\",\"rhs.type\":\"long\",\"rhs.items\":[{\"kind\":\"number\",\"source\":\"1\",\"value\":\"1\"}],\"rhs.binding\":\"wrong\",\"rhs.field_binding\":{\"kind\":\"input\"},\"stage_id\":\"wrong\",\"input_scope_id\":\"wrong\",\"field_binding\":null,\"field_binding.scope_id\":\"wrong\",\"field_binding.kind\":\"unknown\",\"field_binding.binding_id\":\"wrong\",\"field_binding.binding_query_path\":\"/wrong\",\"source_field\":\"wrong\",\"pipe_stage\":99,\"pipeline\":99,\"is_computed\":false,\"value_reference\":\"wrong\",\"logical_op\":\"wrong\",\"alternatives\":[\"wrong\"]}"), &changes); err != nil {
		t.Fatal(err)
	}
	for api, public := range allQueryAPIs(tc.query) {
		native, ok := public.(*SemanticQuery)
		if !ok {
			continue
		}
		for _, jsonForm := range []bool{false, true} {
			actual := native
			if jsonForm {
				actual = extremaTypedJSON(t, native)
			}
			if err := localConstructorError(legacyParseResult(t, actual), actual, tc); err != nil {
				t.Fatal(err)
			}
			for _, view := range []string{"flat", "embedded"} {
				for leaf := 0; leaf < 3; leaf++ {
					for path, change := range changes {
						t.Run(fmt.Sprintf("api-%d/json-%v/%s/%d/%s", api, jsonForm, view, leaf, path), func(t *testing.T) {
							embedded := legacyFunctionSemanticLeaves(actual.Expression)
							target, other := &actual.Conditions[leaf], embedded[leaf]
							if view == "embedded" {
								target, other = other, target
							}
							saved, untouched := *target, extremaTypedJSON(t, *other)
							defer func() { *target = saved }()
							*target = extremaTypedJSON(t, saved)
							localConstructorCorruptCondition(t, target, path, change)
							if !reflect.DeepEqual(*other, untouched) {
								t.Fatal("corruption crossed independent views")
							}
							if localConstructorError(legacyParseResult(t, actual), actual, tc) == nil {
								t.Fatal("accepted corrupted independent typed/owned leaf")
							}
						})
					}
				}
			}
		}
	}
}

func TestLocalConstructorFunctionBodyOwnerSensitivity(t *testing.T) {
	tc := localConstructorCases()[8]
	mvExpandEach(t, tc.query, func(t *testing.T, r *ParseResult, value any) {
		if err := localConstructorError(r, value, tc); err != nil {
			t.Fatal(err)
		}
		for _, what := range []string{"body", "parent", "declaration", "source", "type", "inputs", "scope", "path", "binding", "group"} {
			t.Run(what, func(t *testing.T) {
				var changed any
				var v *ParseResult
				switch actual := value.(type) {
				case *ParseResult:
					cloned := extremaTypedJSON(t, actual)
					v = cloned
					changed = cloned
				case *SemanticQuery:
					cloned := extremaTypedJSON(t, actual)
					changed = cloned
					v = legacyParseResult(t, cloned)
					v.Dataflow = cloned.Dataflow
					v.Conditions = cloned.Conditions
				}
				switch what {
				case "body":
					v.BindingGraph.Invocations[0].Body = nil
				case "parent":
					v.BindingGraph.Invocations[1].ParentID = "wrong"
				case "declaration":
					v.BindingGraph.Invocations[1].DeclarationID = v.BindingGraph.Declarations[0].ID
				case "source":
					v.BindingGraph.Invocations[1].Body.Dataflow.Stages[0].Source = "datatable(A:long)[1]"
				case "type":
					v.BindingGraph.Invocations[1].Body.Dataflow.Bindings[0].DeclaredType = "string"
				case "inputs":
					v.BindingGraph.Invocations[1].Body.Dataflow.Stages[0].Inputs = []ScopeReference{{ScopeID: "wrong"}}
				case "scope":
					v.BindingGraph.Invocations[0].Body.Dataflow.Scopes[0].Target.ScopeID = "wrong"
				case "path":
					v.Conditions[0].FieldBinding.BindingQueryPath = "/wrong"
				case "binding":
					v.Conditions[0].FieldBinding.BindingID = "wrong"
				case "group":
					switch actual := changed.(type) {
					case *ParseResult:
						actual.Expression.Operator = BooleanAnd
					case *SemanticQuery:
						actual.Expression.Operator = BooleanAnd
					}
				}
				if localConstructorError(v, changed, tc) == nil {
					t.Fatal("accepted corrupted owner")
				}
			})
		}
	})
}

// R1 source ownership is independent of opaque row material. Earlier row-literal
// negative assumptions and their RED remain immutable under root fd7ec24d.
type localConstructorR1Declaration struct{ name, kind, expression, body string }
type localConstructorR1Case struct {
	name, query, source string
	declarations        []localConstructorR1Declaration
	chain               []int
}

func localConstructorR1Cases() []localConstructorR1Case {
	return []localConstructorR1Case{
		{"signed-top", "let Q=datatable(A:long)[-1]; Q | where A == 2", "datatable(A:long)[-1]", []localConstructorR1Declaration{{"Q", "let", "datatable(A:long)[-1]", "datatable(A:long)[-1]"}}, []int{0}},
		{"signed-local", "let F=(){ let Q=datatable(A:long)[-1]; Q }; F() | where A == 2", "datatable(A:long)[-1]", []localConstructorR1Declaration{{"F", "function", "(){ let Q=datatable(A:long)[-1]; Q }", "Q"}, {"Q", "let", "datatable(A:long)[-1]", "datatable(A:long)[-1]"}}, []int{0, 1}},
		{"signed-capture", "let Q=datatable(A:long)[-1]; let F=(){ Q }; F() | where A == 2", "datatable(A:long)[-1]", []localConstructorR1Declaration{{"Q", "let", "datatable(A:long)[-1]", "datatable(A:long)[-1]"}, {"F", "function", "(){ Q }", "Q"}}, []int{1, 0}},
		{"signed-nested-capture", "let F=(){ let Q=datatable(A:long)[-1]; let G=(){ Q }; G() }; F() | where A == 2", "datatable(A:long)[-1]", []localConstructorR1Declaration{{"F", "function", "(){ let Q=datatable(A:long)[-1]; let G=(){ Q }; G() }", "G()"}, {"Q", "let", "datatable(A:long)[-1]", "datatable(A:long)[-1]"}, {"G", "function", "(){ Q }", "Q"}}, []int{0, 2, 1}},
		{"opaque-0", "let F=(){ let Q=datatable(A:long)[name]; Q }; F() | where A == 2", "datatable(A:long)[name]", []localConstructorR1Declaration{{"F", "function", "(){ let Q=datatable(A:long)[name]; Q }", "Q"}, {"Q", "let", "datatable(A:long)[name]", "datatable(A:long)[name]"}}, []int{0, 1}},
		{"opaque-0-outer", "let Outside=datatable(A:long)[1]; let F=(){ let Q=datatable(A:long)[name]; Q }; F() | where A == 2", "datatable(A:long)[name]", []localConstructorR1Declaration{{"Outside", "let", "datatable(A:long)[1]", "datatable(A:long)[1]"}, {"F", "function", "(){ let Q=datatable(A:long)[name]; Q }", "Q"}, {"Q", "let", "datatable(A:long)[name]", "datatable(A:long)[name]"}}, []int{1, 2}},
		{"opaque-1", "let F=(){ let Q=datatable(A:long)[1+2]; Q }; F() | where A == 2", "datatable(A:long)[1+2]", []localConstructorR1Declaration{{"F", "function", "(){ let Q=datatable(A:long)[1+2]; Q }", "Q"}, {"Q", "let", "datatable(A:long)[1+2]", "datatable(A:long)[1+2]"}}, []int{0, 1}},
		{"opaque-1-outer", "let Outside=datatable(A:long)[1]; let F=(){ let Q=datatable(A:long)[1+2]; Q }; F() | where A == 2", "datatable(A:long)[1+2]", []localConstructorR1Declaration{{"Outside", "let", "datatable(A:long)[1]", "datatable(A:long)[1]"}, {"F", "function", "(){ let Q=datatable(A:long)[1+2]; Q }", "Q"}, {"Q", "let", "datatable(A:long)[1+2]", "datatable(A:long)[1+2]"}}, []int{1, 2}},
		{"opaque-2", "let F=(){ let Q=datatable(A:long)[foo()]; Q }; F() | where A == 2", "datatable(A:long)[foo()]", []localConstructorR1Declaration{{"F", "function", "(){ let Q=datatable(A:long)[foo()]; Q }", "Q"}, {"Q", "let", "datatable(A:long)[foo()]", "datatable(A:long)[foo()]"}}, []int{0, 1}},
		{"opaque-2-outer", "let Outside=datatable(A:long)[1]; let F=(){ let Q=datatable(A:long)[foo()]; Q }; F() | where A == 2", "datatable(A:long)[foo()]", []localConstructorR1Declaration{{"Outside", "let", "datatable(A:long)[1]", "datatable(A:long)[1]"}, {"F", "function", "(){ let Q=datatable(A:long)[foo()]; Q }", "Q"}, {"Q", "let", "datatable(A:long)[foo()]", "datatable(A:long)[foo()]"}}, []int{1, 2}},
		{"opaque-3", "let F=(){ let Q=datatable(A:long)[1,]; Q }; F() | where A == 2", "datatable(A:long)[1,]", []localConstructorR1Declaration{{"F", "function", "(){ let Q=datatable(A:long)[1,]; Q }", "Q"}, {"Q", "let", "datatable(A:long)[1,]", "datatable(A:long)[1,]"}}, []int{0, 1}},
		{"opaque-3-outer", "let Outside=datatable(A:long)[1]; let F=(){ let Q=datatable(A:long)[1,]; Q }; F() | where A == 2", "datatable(A:long)[1,]", []localConstructorR1Declaration{{"Outside", "let", "datatable(A:long)[1]", "datatable(A:long)[1]"}, {"F", "function", "(){ let Q=datatable(A:long)[1,]; Q }", "Q"}, {"Q", "let", "datatable(A:long)[1,]", "datatable(A:long)[1,]"}}, []int{1, 2}},
		{"opaque-4", "let F=(){ let Q=datatable(A:long)[1`]; Q }; F() | where A == 2", "datatable(A:long)[1`]", []localConstructorR1Declaration{{"F", "function", "(){ let Q=datatable(A:long)[1`]; Q }", "Q"}, {"Q", "let", "datatable(A:long)[1`]", "datatable(A:long)[1`]"}}, []int{0, 1}},
		{"opaque-4-outer", "let Outside=datatable(A:long)[1]; let F=(){ let Q=datatable(A:long)[1`]; Q }; F() | where A == 2", "datatable(A:long)[1`]", []localConstructorR1Declaration{{"Outside", "let", "datatable(A:long)[1]", "datatable(A:long)[1]"}, {"F", "function", "(){ let Q=datatable(A:long)[1`]; Q }", "Q"}, {"Q", "let", "datatable(A:long)[1`]", "datatable(A:long)[1`]"}}, []int{1, 2}},
		{"opaque-5", "let F=(){ let Q=datatable(A:long)[1;2]; Q }; F() | where A == 2", "datatable(A:long)[1;2]", []localConstructorR1Declaration{{"F", "function", "(){ let Q=datatable(A:long)[1;2]; Q }", "Q"}, {"Q", "let", "datatable(A:long)[1;2]", "datatable(A:long)[1;2]"}}, []int{0, 1}},
		{"opaque-5-outer", "let Outside=datatable(A:long)[1]; let F=(){ let Q=datatable(A:long)[1;2]; Q }; F() | where A == 2", "datatable(A:long)[1;2]", []localConstructorR1Declaration{{"Outside", "let", "datatable(A:long)[1]", "datatable(A:long)[1]"}, {"F", "function", "(){ let Q=datatable(A:long)[1;2]; Q }", "Q"}, {"Q", "let", "datatable(A:long)[1;2]", "datatable(A:long)[1;2]"}}, []int{1, 2}},
		{"opaque-6", "let F=(){ let Q=datatable(A:long)[1|where A==2]; Q }; F() | where A == 2", "datatable(A:long)[1|where A==2]", []localConstructorR1Declaration{{"F", "function", "(){ let Q=datatable(A:long)[1|where A==2]; Q }", "Q"}, {"Q", "let", "datatable(A:long)[1|where A==2]", "datatable(A:long)[1|where A==2]"}}, []int{0, 1}},
		{"opaque-6-outer", "let Outside=datatable(A:long)[1]; let F=(){ let Q=datatable(A:long)[1|where A==2]; Q }; F() | where A == 2", "datatable(A:long)[1|where A==2]", []localConstructorR1Declaration{{"Outside", "let", "datatable(A:long)[1]", "datatable(A:long)[1]"}, {"F", "function", "(){ let Q=datatable(A:long)[1|where A==2]; Q }", "Q"}, {"Q", "let", "datatable(A:long)[1|where A==2]", "datatable(A:long)[1|where A==2]"}}, []int{1, 2}},
		{"opaque-7", "let F=(){ let Q=datatable(A:long)[1 2]; Q }; F() | where A == 2", "datatable(A:long)[1 2]", []localConstructorR1Declaration{{"F", "function", "(){ let Q=datatable(A:long)[1 2]; Q }", "Q"}, {"Q", "let", "datatable(A:long)[1 2]", "datatable(A:long)[1 2]"}}, []int{0, 1}},
		{"opaque-7-outer", "let Outside=datatable(A:long)[1]; let F=(){ let Q=datatable(A:long)[1 2]; Q }; F() | where A == 2", "datatable(A:long)[1 2]", []localConstructorR1Declaration{{"Outside", "let", "datatable(A:long)[1]", "datatable(A:long)[1]"}, {"F", "function", "(){ let Q=datatable(A:long)[1 2]; Q }", "Q"}, {"Q", "let", "datatable(A:long)[1 2]", "datatable(A:long)[1 2]"}}, []int{1, 2}},
		{"opaque-statement-path", "let O=(T)[idx]; let F=(){ let Q=datatable(A:long)[-1]; Q }; F() | where A == 2", "datatable(A:long)[-1]", []localConstructorR1Declaration{{"O", "let", "(T)[idx]", "(T)[idx]"}, {"F", "function", "(){ let Q=datatable(A:long)[-1]; Q }", "Q"}, {"Q", "let", "datatable(A:long)[-1]", "datatable(A:long)[-1]"}}, []int{1, 2}},
	}
}
func localConstructorR1Error(r *ParseResult, value any, tc localConstructorR1Case) error {
	return localConstructorR1ColumnsError(r, value, tc, []BindingColumn{{Name: "A", Type: "long"}}, "A", false)
}
func localConstructorR1ColumnsError(r *ParseResult, value any, tc localConstructorR1Case, columns []BindingColumn, field string, grouped bool) error {
	bad := func(s string) error { return fmt.Errorf("R1 source owner: %s", s) }
	if r == nil || len(r.Errors) != 0 || r.ExpressionIncomplete || r.Dataflow == nil || !r.Dataflow.Complete || r.BindingGraph == nil || !r.BindingGraph.Complete {
		return bad("incomplete source")
	}
	g := r.BindingGraph
	if len(g.Declarations) != len(tc.declarations) || len(g.Invocations) != len(tc.chain) || len(r.DataSources) != 0 || len(r.DataSourcePatterns) != 0 || len(r.Dataflow.Stages) != 1 || len(r.Dataflow.Stages[0].Inputs) != 1 {
		return bad("inventory")
	}
	start := 0
	ids := map[string]bool{}
	for i, want := range tc.declarations {
		d := g.Declarations[i]
		at := strings.Index(tc.query[start:], "let "+want.name+"=")
		if at < 0 {
			return bad("fixture header")
		}
		lo := start + at + len("let ")
		hi := lo + len(want.name)
		start = hi
		body := hi + 1 + strings.LastIndex(want.expression, want.body)
		if d.ID == "" || ids[d.ID] || d.Name != strings.TrimSuffix(strings.TrimPrefix(want.name, "['"), "']") || d.Kind != want.kind || d.Expression != want.expression || len(d.Formals) != 0 || d.EnvironmentID == "" || d.NameSpan != (AuthoredSourceSpan{StartByte: lo, EndByte: hi}) || d.ExpressionSpan != (AuthoredSourceSpan{StartByte: hi + 1, EndByte: hi + 1 + len(want.expression)}) || d.BodySpan != (AuthoredSourceSpan{StartByte: body, EndByte: body + len(want.body)}) {
			return bad("declaration source/identity")
		}
		ids[d.ID] = true
	}
	var previous *BindingInvocation
	var final *ParseResult
	names := []string{}
	for i, ordinal := range tc.chain {
		inv := &g.Invocations[i]
		d := g.Declarations[ordinal]
		names = append(names, d.Name)
		if !d.Tabular || !inv.Complete || inv.DeclarationID != d.ID || inv.Kind != d.Kind || inv.Body == nil || inv.BodySpan != d.BodySpan || len(inv.Arguments) != 0 || len(inv.Diagnostics) != 0 {
			return bad("invocation owner")
		}
		if i == 0 && inv.ParentID != "" || i > 0 && inv.ParentID != previous.ID {
			return bad("parent owner")
		}
		source := tc.declarations[ordinal].name
		if d.Kind == "function" {
			source += "()"
		}
		span := inv.SourceSpan
		if span.StartByte < 0 || span.EndByte > len(tc.query) || span.EndByte < span.StartByte || tc.query[span.StartByte:span.EndByte] != source {
			return bad("invocation occurrence")
		}
		owner := r
		scopeID := r.Dataflow.Stages[0].Inputs[0].ScopeID
		if previous != nil {
			owner = previous.Body
			scopeID = owner.Dataflow.OutputScopeID
		}
		target := inv.Body
		if target == r || target.Dataflow == nil || !target.Dataflow.Complete || len(target.Conditions) != 0 || target.Expression != nil || len(target.Errors) != 0 || target.BindingGraph != nil {
			return bad("separate unfiltered body")
		}
		linked := false
		for _, sc := range owner.Dataflow.Scopes {
			if sc.ID == scopeID && sc.Mode == "reference" && sc.InvocationID == inv.ID && sc.Target != nil && sc.Target.ScopeID == target.Dataflow.OutputScopeID && sc.Target.QueryPath == fmt.Sprintf("/binding_graph/invocations/%d/body", i) {
				linked = true
			}
		}
		if !linked {
			return bad("actual reference chain")
		}
		previous = inv
		final = target
	}
	name := tc.name
	if grouped {
		name = "grouped"
	}
	return localConstructorResultColumnsError(r, value, localConstructorCase{name: name, query: tc.query, field: field, source: tc.source, chain: names}, final, columns)
}
func TestLocalConstructorR1SourceOwnership(t *testing.T) {
	for _, tc := range localConstructorR1Cases() {
		t.Run(tc.name, func(t *testing.T) {
			mvExpandEach(t, tc.query, func(t *testing.T, r *ParseResult, value any) {
				if err := localConstructorR1Error(r, value, tc); err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}
func TestLocalConstructorR1DefaultRawLiteralSyntax(t *testing.T) {
	for _, payload := range []string{"name", "1+2", "foo()", "1,", "1`", "1;2", "1|where A==2", "1 2", "1,,2", ",1", "-1", "2", "", " "} {
		t.Run(payload, func(t *testing.T) {
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			listener := &errorListener{budget: budget}
			stream := preflight("datatable(A:long)["+payload+"]", budget, true, listener)
			parser := NewKQLParser(&budgetTokenStream{CommonTokenStream: stream, budget: budget})
			parser.RemoveErrorListeners()
			parser.AddErrorListener(listener)
			parser.Query()
			valid := payload == "2" || payload == "" || payload == " "
			if valid != (len(listener.errors) == 0) {
				t.Fatalf("raw literal syntax changed: payload %q errors %v", payload, listener.errors)
			}
		})
	}
}
