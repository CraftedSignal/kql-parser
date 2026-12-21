package kql

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// Source-authored before the grammar change. The retained preparation freeze
// owns these expectations; neither native output nor modern/legacy equality is
// an oracle. These tests make no row-value, type or default-limit claim.
const legacyFunctionInput = `datatable(A:dynamic)[dynamic([1])]`
const legacyFunctionPath = "/binding_graph/invocations/0/body"

func legacyFunctionQuery(body, predicate string) string {
	return "let F=(T:(A:dynamic)){ " + body + " }; " + legacyFunctionInput + " | invoke F() | where " + predicate
}

func legacyFunctionTree(node semanticExpressionFingerprint) string {
	if node.Scalar != nil || node.Search != nil {
		return "unexpected-scoped-leaf"
	}
	if node.Operator == BooleanCondition {
		c := node.Condition
		if c == nil || len(node.Children) != 0 {
			return "invalid-condition-leaf"
		}
		return c.Field + "=" + c.Value
	}
	if node.Condition != nil {
		return "unexpected-condition-on-group"
	}
	var children []string
	for _, child := range node.Children {
		children = append(children, legacyFunctionTree(child))
	}
	return string(node.Operator) + "(" + strings.Join(children, ",") + ")"
}

// The established legacy JSON view observes common ownership fields, but a
// semantic expression owns embedded Conditions rather than condition indexes.
// Read the actual public expression with the existing test fingerprint helpers.
func legacyFunctionPublicTree(value any) string {
	switch v := value.(type) {
	case *ParseResult:
		if v.Expression != nil {
			return legacyFunctionTree(fingerprintConditionExpression(v.Expression, v.Conditions))
		}
	case *SemanticQuery:
		if v.Expression != nil {
			return legacyFunctionTree(fingerprintSemanticExpression(v.Expression))
		}
	}
	return "missing"
}

// Return errors rather than testing failures so deliberate corruptions can
// establish that missing owners, wrong actuals and changed leaves are rejected.
func legacyFunctionOwnershipError(r *ParseResult, query, bodySource, source, tree string, value any) error {
	bad := func(what string) error { return fmt.Errorf("legacy function ownership: %s", what) }
	if r == nil || len(r.Errors) != 0 || r.ExpressionIncomplete || r.Dataflow == nil || !r.Dataflow.Complete || r.BindingGraph == nil || !r.BindingGraph.Complete {
		return bad("incomplete caller")
	}
	g := r.BindingGraph
	if len(g.Declarations) != 1 || len(g.Invocations) != 1 {
		return bad("declaration/invocation inventory")
	}
	d, inv := g.Declarations[0], g.Invocations[0]
	slice := func(span AuthoredSourceSpan) string {
		if span.StartByte < 0 || span.EndByte < span.StartByte || span.EndByte > len(query) {
			return "invalid-span"
		}
		return query[span.StartByte:span.EndByte]
	}
	if d.Name != "F" || d.Kind != "function" || !d.Tabular || slice(d.NameSpan) != "F" || slice(d.ExpressionSpan) != d.Expression || slice(d.BodySpan) != bodySource || len(d.Formals) != 1 {
		return bad("authored declaration/spans")
	}
	f := d.Formals[0]
	if f.Name != "T" || f.Kind != "tabular" || f.Ordinal != 0 || f.AnySchema || !reflect.DeepEqual(f.Columns, []BindingColumn{{Name: "A", Type: "dynamic"}}) {
		return bad("declared formal schema")
	}
	if !inv.Complete || inv.DeclarationID != d.ID || inv.Body == nil || slice(inv.SourceSpan) != "F()" || inv.BodySpan != d.BodySpan || len(inv.Arguments) != 1 || len(inv.Diagnostics) != 0 {
		return bad("selected invocation/body")
	}
	body := inv.Body
	if body == r || body.Dataflow == nil || body.Dataflow == r.Dataflow || !body.Dataflow.Complete || len(body.Errors) != 0 || len(body.Conditions) != 0 || body.BindingGraph != nil || len(body.Dataflow.Bindings) != 1 || len(body.Dataflow.Stages) != 1 {
		return bad("separate body graph")
	}
	if len(r.Dataflow.Stages) != 3 || len(r.Dataflow.Bindings) != 1 {
		return bad("caller stage/binding inventory")
	}
	constructor, invoke, where := r.Dataflow.Stages[0], r.Dataflow.Stages[1], r.Dataflow.Stages[2]
	a := r.Dataflow.Bindings[0]
	if constructor.Source != legacyFunctionInput || constructor.Command != "datatable" || a.StageID != constructor.ID || a.Field != "A" || a.Kind != "generated" || a.DeclaredType != "dynamic" || a.Expression != "" {
		return bad("caller constructor owner")
	}
	arg := inv.Arguments[0]
	if arg.Name != "T" || arg.Ordinal != 0 || arg.Kind != "tabular" || arg.Origin != "implicit" || arg.Input == nil || arg.Input.QueryPath != "/" || arg.Input.ScopeID != constructor.OutputScopeID || arg.Query != nil || arg.SourceSpan != nil {
		return bad("implicit actual owner")
	}
	stage := mvExpandStage(body)
	if stage == nil || stage.Source != source || stage.Command != "mvexpand" || stage.Effect != "assign" || len(stage.Inputs) != 1 || len(stage.BindingIDs) != 1 {
		return bad("authored expansion stage")
	}
	var output *FieldBinding
	for i := range body.Dataflow.Bindings {
		b := &body.Dataflow.Bindings[i]
		if b.ID == stage.BindingIDs[0] {
			output = b
		}
	}
	if output == nil || output.Field != "X" || output.Kind != "assignment" || output.Expression != "A" || output.DeclaredType != "" || output.StageID != stage.ID || output.Ordinal != 0 || output.InputScopeID != stage.Inputs[0].ScopeID {
		return bad("expansion output binding")
	}
	formalOwned, outputOwned, callerOwned := false, false, false
	for _, scope := range body.Dataflow.Scopes {
		if scope.ID == stage.Inputs[0].ScopeID && scope.Mode == "parameter" && scope.InvocationID == inv.ID && scope.FormalOrdinal != nil && *scope.FormalOrdinal == 0 && reflect.DeepEqual(scope.ParameterFields, f.Columns) && scope.Target != nil && scope.Target.ScopeID == constructor.OutputScopeID && scope.Target.QueryPath == "/" {
			formalOwned = true
		}
		if scope.ID == stage.OutputScopeID && scope.Mode == "inherit" && scope.ParentID == stage.Inputs[0].ScopeID && reflect.DeepEqual(scope.BindingIDs, stage.BindingIDs) {
			outputOwned = true
		}
	}
	for _, scope := range r.Dataflow.Scopes {
		if scope.ID == invoke.OutputScopeID && scope.Target != nil && scope.Target.QueryPath == legacyFunctionPath && scope.Target.ScopeID == body.Dataflow.OutputScopeID {
			callerOwned = true
		}
	}
	if !formalOwned || !outputOwned || !callerOwned || invoke.InvocationID != inv.ID || len(where.Inputs) != 1 || where.Inputs[0].ScopeID != invoke.OutputScopeID {
		return bad("formal/body/caller scope references")
	}
	// These are independently authored leaf facts for the three frozen source
	// predicates. IDs come only from the already-proved returned graph owners;
	// no field is inferred from agreement between flat and embedded views.
	leaves := []struct{ field, number, logical string }{{"X", "1", "AND"}}
	switch tree {
	case "X=1":
	case "or(and(X=1,A=2),X=3)", "and(X=1,or(A=2,X=3))":
		leaves = append(leaves, struct{ field, number, logical string }{"A", "2", "AND"}, struct{ field, number, logical string }{"X", "3", "OR"})
	default:
		return bad("unfrozen source predicate")
	}
	want := make([]Condition, len(leaves))
	for i, leaf := range leaves {
		bindingID, path := output.ID, legacyFunctionPath
		if leaf.field == "A" {
			bindingID, path = a.ID, ""
		}
		want[i] = Condition{
			Field: leaf.field, Operator: "==", Value: leaf.number,
			RHS:          &Operand{Kind: OperandNumber, Source: leaf.number, Value: leaf.number},
			StageID:      where.ID,
			InputScopeID: where.Inputs[0].ScopeID,
			FieldBinding: &FieldBindingRef{ScopeID: where.Inputs[0].ScopeID, Kind: "binding", BindingID: bindingID, BindingQueryPath: path},
			PipeStage:    where.PipeStage, Pipeline: where.Pipeline,
			LogicalOp: leaf.logical, IsComputed: true,
		}
	}
	var flat []Condition
	var embedded []*Condition
	switch actual := value.(type) {
	case *ParseResult:
		flat = actual.Conditions
	case *SemanticQuery:
		flat = actual.Conditions
		embedded = legacyFunctionSemanticLeaves(actual.Expression)
		if len(embedded) != len(want) {
			return bad("embedded semantic leaf inventory")
		}
	default:
		return bad("unknown public result type")
	}
	if len(flat) != len(want) || len(r.Conditions) != len(want) {
		return bad("flat condition inventory")
	}
	for i, expected := range want {
		if err := legacyFunctionLeafError(&r.Conditions[i], expected); err != nil {
			return bad("common flat observation: " + err.Error())
		}
		if err := legacyFunctionLeafError(&flat[i], expected); err != nil {
			return bad("actual flat condition: " + err.Error())
		}
		if embedded != nil {
			if err := legacyFunctionLeafError(embedded[i], expected); err != nil {
				return bad("actual embedded condition: " + err.Error())
			}
		}
	}
	if legacyFunctionPublicTree(value) != tree {
		return bad("authored Boolean shape")
	}
	return nil
}

// Full equality checks every promised typed literal and ownership field, plus
// the absence of synthetic alternatives, references and physical source hints.
// Both independent public condition views use this same source-owned assertion.
func legacyFunctionLeafError(actual *Condition, expected Condition) error {
	if actual == nil || !reflect.DeepEqual(*actual, expected) {
		return fmt.Errorf("typed/owned equality leaf: got %+v want %+v", actual, expected)
	}
	return nil
}

func TestLegacyFunctionBodySourceOwnership(t *testing.T) {
	for _, tc := range []struct{ predicate, tree string }{
		{"X == 1", "X=1"},
		{"(X == 1 and A == 2) or X == 3", "or(and(X=1,A=2),X=3)"},
		{"X == 1 and (A == 2 or X == 3)", "and(X=1,or(A=2,X=3))"},
	} {
		query := legacyFunctionQuery("T | mvexpand X=A", tc.predicate)
		mvExpandEach(t, query, func(t *testing.T, r *ParseResult, value any) {
			if err := legacyFunctionOwnershipError(r, query, "T | mvexpand X=A", "mvexpand X=A", tc.tree, value); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestLegacyFunctionBodyOwnershipCorruptions(t *testing.T) {
	query := legacyFunctionQuery("T | mvexpand X=A", "(X == 1 and A == 2) or X == 3")
	root := ExtractConditions(query)
	if err := legacyFunctionOwnershipError(root, query, "T | mvexpand X=A", "mvexpand X=A", "or(and(X=1,A=2),X=3)", root); err != nil {
		t.Fatal(err)
	}
	for _, corruption := range []string{"body", "actual", "typed leaf", "grouping"} {
		t.Run(corruption, func(t *testing.T) {
			r := extremaTypedJSON(t, root)
			switch corruption {
			case "body":
				r.BindingGraph.Invocations[0].Body = nil
			case "actual":
				r.BindingGraph.Invocations[0].Arguments[0].Input.ScopeID = "wrong-actual"
			case "typed leaf":
				r.Conditions[0].RHS.Kind = OperandString
			case "grouping":
				r.Expression.Operator = BooleanAnd
			}
			if legacyFunctionOwnershipError(r, query, "T | mvexpand X=A", "mvexpand X=A", "or(and(X=1,A=2),X=3)", r) == nil {
				t.Fatal("accepted corrupted returned output")
			}
		})
	}
}

func legacyFunctionSemanticLeaves(node *SemanticExpression) []*Condition {
	if node == nil {
		return nil
	}
	if node.Condition != nil {
		return []*Condition{node.Condition}
	}
	var leaves []*Condition
	for _, child := range node.Children {
		leaves = append(leaves, legacyFunctionSemanticLeaves(child)...)
	}
	return leaves
}

// Every promised typed/owner field is varied independently in both separately
// cloned semantic views, both public/typed-JSON forms and both owner roles. This
// finite sensitivity domain was frozen before repairing the rejected guard.
func TestLegacyFunctionBodySemanticConditionSensitivity(t *testing.T) {
	query := legacyFunctionQuery("T | mvexpand X=A", "(X == 1 and A == 2) or X == 3")
	mutations := []struct {
		name   string
		change func(*Condition)
	}{
		{"field", func(c *Condition) { c.Field = "wrong-field" }},
		{"operator", func(c *Condition) { c.Operator = "!=" }},
		{"value", func(c *Condition) { c.Value = "99" }},
		{"negated", func(c *Condition) { c.Negated = true }},
		{"rhs absent", func(c *Condition) { c.RHS = nil }},
		{"rhs kind", func(c *Condition) { c.RHS.Kind = OperandString }},
		{"rhs source", func(c *Condition) { c.RHS.Source = "99" }},
		{"rhs value", func(c *Condition) { c.RHS.Value = "99" }},
		{"rhs type", func(c *Condition) { c.RHS.Type = "long" }},
		{"rhs items", func(c *Condition) { c.RHS.Items = []Operand{{Kind: OperandNumber, Source: "1", Value: "1"}} }},
		{"rhs binding", func(c *Condition) { c.RHS.Binding = "wrong-binding" }},
		{"rhs field binding", func(c *Condition) { c.RHS.FieldBinding = &FieldBindingRef{Kind: "input"} }},
		{"stage", func(c *Condition) { c.StageID = "wrong-stage" }},
		{"input scope", func(c *Condition) { c.InputScopeID = "wrong-input" }},
		{"field binding absent", func(c *Condition) { c.FieldBinding = nil }},
		{"binding scope", func(c *Condition) { c.FieldBinding.ScopeID = "wrong-scope" }},
		{"binding kind", func(c *Condition) { c.FieldBinding.Kind = "unknown" }},
		{"binding id", func(c *Condition) { c.FieldBinding.BindingID = "wrong-binding" }},
		{"binding path", func(c *Condition) { c.FieldBinding.BindingQueryPath = "/wrong-path" }},
		{"source field", func(c *Condition) { c.SourceField = "invented-physical-column" }},
		{"pipe stage", func(c *Condition) { c.PipeStage = 99 }},
		{"pipeline", func(c *Condition) { c.Pipeline = 99 }},
		{"computed", func(c *Condition) { c.IsComputed = !c.IsComputed }},
		{"value reference", func(c *Condition) { c.ValueReference = "wrong-reference" }},
		{"logical op", func(c *Condition) { c.LogicalOp = "wrong-logical-op" }},
		{"alternatives", func(c *Condition) { c.Alternatives = []string{"extra"} }},
	}
	for api, public := range allQueryAPIs(query) {
		native, ok := public.(*SemanticQuery)
		if !ok {
			continue
		}
		for _, jsonForm := range []bool{false, true} {
			actual := native
			if jsonForm {
				actual = extremaTypedJSON(t, native)
			}
			if err := legacyFunctionOwnershipError(legacyParseResult(t, actual), query, "T | mvexpand X=A", "mvexpand X=A", "or(and(X=1,A=2),X=3)", actual); err != nil {
				t.Fatal(err)
			}
			for _, view := range []string{"flat", "embedded"} {
				for leaf := 0; leaf < 2; leaf++ {
					for _, mutation := range mutations {
						t.Run(fmt.Sprintf("api-%d/json-%v/%s/leaf-%d/%s", api, jsonForm, view, leaf, mutation.name), func(t *testing.T) {
							embedded := legacyFunctionSemanticLeaves(actual.Expression)
							if len(actual.Conditions) != 3 || len(embedded) != 3 {
								t.Fatal("missing independently expected semantic leaves")
							}
							target, other := &actual.Conditions[leaf], embedded[leaf]
							if view == "embedded" {
								target, other = other, target
							}
							saved, unchanged := *target, extremaTypedJSON(t, *other)
							defer func() { *target = saved }()
							*target = extremaTypedJSON(t, saved)
							mutation.change(target)
							if !reflect.DeepEqual(*other, unchanged) {
								t.Fatal("corruption crossed independent semantic views")
							}
							if legacyFunctionOwnershipError(legacyParseResult(t, actual), query, "T | mvexpand X=A", "mvexpand X=A", "or(and(X=1,A=2),X=3)", actual) == nil {
								t.Fatal("accepted independently corrupted semantic condition")
							}
						})
					}
				}
			}
		}
	}
}

func TestLegacyFunctionBodyAuthoredTrivia(t *testing.T) {
	for _, body := range []string{"T|mvexpand X=A", "T |\t mvexpand X=A", "T | /* comment */ mvexpand X=A", "T |\nmvexpand X=A"} {
		query := legacyFunctionQuery(body, "X == 1")
		mvExpandEach(t, query, func(t *testing.T, r *ParseResult, value any) {
			if len(r.Errors) != 0 || r.BindingGraph == nil || len(r.BindingGraph.Invocations) != 1 || r.BindingGraph.Invocations[0].Body == nil {
				t.Fatal("trivia lost authored function body")
			}
			source := strings.TrimSpace(strings.SplitN(body, "|", 2)[1])
			if err := legacyFunctionOwnershipError(r, query, body, source, "X=1", value); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestLegacyFunctionBodyContextualNames(t *testing.T) {
	for _, name := range []string{"mvexpand", "mvapply", "filter", "mvexpandSuffix", "prefixmvapply", "MVEXPAND"} {
		for role, query := range map[string]string{
			"source": name + " | where A == 1",
			"column": "T | extend X=" + name + ", Y=Bag." + name + " | where X == 1",
			"callee": "let " + name + "=(T:(A:long)){ T }; datatable(A:long)[1] | invoke " + name + "() | where A == 1",
			"formal": "let F=(" + name + ":(A:long)){ " + name + " }; datatable(A:long)[1] | invoke F() | where A == 1",
			"shadow": "let " + name + "=datatable(A:long)[1]; let F=(){ let " + name + "=datatable(A:long)[2]; " + name + " }; F() | where A == 2",
		} {
			t.Run(name+"/"+role, func(t *testing.T) {
				mvExpandEach(t, query, func(t *testing.T, r *ParseResult, value any) {
					// Root POST-RED adjudication retains the unimplemented local-
					// constructor shadow gap. This checks conservative withholding,
					// not correct shadow resolution or the original source promise.
					if role == "shadow" {
						if len(r.Errors) != 0 || !r.ExpressionIncomplete || r.Expression != nil || r.BindingGraph == nil || len(r.BindingGraph.Invocations) != 1 {
							t.Fatal("local-constructor shadow exclusion lost uncertainty")
						}
						inv := r.BindingGraph.Invocations[0]
						if inv.Complete || inv.Body != nil || len(inv.Diagnostics) != 1 || inv.Diagnostics[0].Code != "unsupported_binding_dataflow" || inv.Diagnostics[0].Message != "function declaration ownership is incomplete" {
							t.Fatal("local-constructor shadow gap fabricated body ownership")
						}
						return
					}
					if len(r.Errors) != 0 || r.ExpressionIncomplete || r.Dataflow == nil || !r.Dataflow.Complete || len(r.Conditions) != 1 || r.Conditions[0].RHS == nil {
						t.Fatalf("name role lost ownership: %+v", r)
					}
					if role == "source" && (len(r.Pipelines) != 1 || r.Pipelines[0].Source != name) {
						t.Fatal("source identifier promoted to operator")
					}
					if role == "column" && (r.ComputedExpressions["X"] != name || r.ComputedExpressions["Y"] != "Bag."+name) {
						t.Fatal("column/member source changed")
					}
					if role == "callee" || role == "formal" || role == "shadow" {
						if r.BindingGraph == nil || len(r.BindingGraph.Invocations) == 0 || r.BindingGraph.Invocations[0].Body == nil || r.Conditions[0].FieldBinding == nil || r.Conditions[0].FieldBinding.Kind != "binding" {
							t.Fatal("lexical name lost declaration/body binding")
						}
						if role == "callee" && r.BindingGraph.Declarations[0].Name != name || role == "formal" && r.BindingGraph.Declarations[0].Formals[0].Name != name || role == "shadow" && r.Conditions[0].RHS.Value != "2" {
							t.Fatal("exact name/shadow identity changed")
						}
					}
				})
			})
		}
	}
}

func TestLegacyFunctionBodyProtectedAndExcludedRoles(t *testing.T) {
	for _, literal := range []string{`"| mvexpand A"`, `'| mvapply A'`, `@"| filter A == 1"`, "```| mvexpand A```"} {
		query := "let F=(T:(A:long)){ T | extend X=" + literal + " }; datatable(A:long)[1] | invoke F() | where X == " + literal
		mvExpandEach(t, query, func(t *testing.T, r *ParseResult, value any) {
			if len(r.Errors) != 0 || r.BindingGraph == nil || len(r.BindingGraph.Invocations) != 1 || r.BindingGraph.Invocations[0].Body == nil || len(r.Conditions) != 1 || r.Conditions[0].RHS == nil || r.Conditions[0].RHS.Source != literal {
				t.Fatal("protected literal/source changed")
			}
			body := r.BindingGraph.Invocations[0].Body
			if body.ComputedExpressions["X"] != literal || len(body.Dataflow.Stages) != 1 {
				t.Fatal("literal fabricated operator/dependency")
			}
		})
	}
	for _, comment := range []string{"/* | mvexpand A */", "// | mvapply A\n"} {
		query := "let F=(T:(A:long)){ T " + comment + " | project A }; datatable(A:long)[1] | invoke F() | where A == 1"
		mvExpandEach(t, query, func(t *testing.T, r *ParseResult, value any) {
			if len(r.Errors) != 0 || r.ExpressionIncomplete || r.BindingGraph == nil || r.BindingGraph.Invocations[0].Body == nil || len(r.BindingGraph.Invocations[0].Body.Dataflow.Stages) != 1 {
				t.Fatal("comment fabricated operator/dependency")
			}
		})
	}
	for _, body := range []string{"T | mvexpand X=", "T | mvexpand X=A } trailing", "(T)[idx] | mvexpand X=A"} {
		query := legacyFunctionQuery(body, "X == 1")
		mvExpandEach(t, query, func(t *testing.T, r *ParseResult, value any) {
			if len(r.Errors) == 0 && !r.ExpressionIncomplete && r.Dataflow != nil && r.Dataflow.Complete {
				t.Fatal("malformed/indexed source gained complete ownership")
			}
		})
	}
}

func TestLegacyFunctionBodyOtherOperatorRoles(t *testing.T) {
	for _, command := range []string{"filter A == 1", "mvapply A on (project A)"} {
		query := "let F=(T:(A:dynamic)){ T | " + command + " }; " + legacyFunctionInput + " | invoke F()"
		mvExpandEach(t, query, func(t *testing.T, r *ParseResult, value any) {
			if len(r.Errors) != 0 || r.BindingGraph == nil || len(r.BindingGraph.Invocations) != 1 || len(r.BindingGraph.Declarations[0].Formals) != 1 || r.BindingGraph.Invocations[0].Body == nil {
				t.Fatal("compatibility spelling lost declaration/body owner")
			}
			body := r.BindingGraph.Invocations[0].Body
			if command == "filter A == 1" {
				if len(body.Dataflow.Stages) != 1 || body.Dataflow.Stages[0].Source != command || len(body.Conditions) != 1 || body.Conditions[0].RHS == nil || body.Conditions[0].RHS.Kind != OperandNumber || body.Conditions[0].RHS.Value != "1" || !r.ExpressionIncomplete || r.Expression != nil {
					t.Fatal("filter lost scoped positive equality ownership")
				}
			} else if body.Dataflow == nil || body.Dataflow.Complete || len(body.Dataflow.Bindings) != 0 || body.Dataflow.Stages[len(body.Dataflow.Stages)-1].Effect != "opaque" {
				t.Fatal("mvapply invented supported stage/output semantics")
			}
		})
	}
}
