package kql

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

func TestInvocationIdentityAndProjectLineage(t *testing.T) {
	for _, tc := range []struct{ body, kind string }{{"X", "binding"}, {"X | project v", "absent"}} {
		r := ExtractConditions("let F=(X:(v:long)){ " + tc.body + " }; F(T | extend extra=1) | where extra == 1")
		if r.BindingGraph == nil || len(r.BindingGraph.Invocations) != 1 {
			t.Fatalf("missing invocation ownership: %+v", r)
		}
		if r.Dataflow == nil || len(r.Conditions) != 1 || r.Conditions[0].FieldBinding == nil || r.Conditions[0].FieldBinding.Kind != tc.kind {
			t.Fatalf("%s: expected extra %s: %+v", tc.body, tc.kind, r)
		}
	}
}

func TestInvocationArgumentMappingAndScopedFormals(t *testing.T) {
	r := ExtractConditions(`let F=(X:(v:long), n:long=2){X | where n < v and v > n}; T | extend extra=1 | invoke F(n=3) | where extra == 1`)
	if len(r.Errors) > 0 || r.BindingGraph == nil || len(r.BindingGraph.Invocations) != 1 {
		t.Fatalf("ownership: %+v", r)
	}
	inv := r.BindingGraph.Invocations[0]
	if !inv.Complete || len(inv.Arguments) != 2 || inv.Arguments[0].Origin != "implicit" || inv.Arguments[0].Input == nil || inv.Arguments[1].Name != "n" || inv.Arguments[1].Expression != "3" {
		t.Fatalf("mapping: %+v", inv)
	}
	if len(inv.Body.Conditions) != 0 || inv.Body.Expression == nil {
		t.Fatalf("formal conditions must stay scalar: %+v", inv.Body)
	}
	for _, scalar := range scalarLeaves(inv.Body.Expression) {
		if scalar.EnvironmentID != inv.EnvironmentID || scalar.Text == "" {
			t.Fatalf("scalar frame: %+v", scalar)
		}
	}
	if len(r.Conditions) != 1 || r.Conditions[0].FieldBinding.Kind != "binding" {
		t.Fatalf("carried column: %+v", r.Conditions)
	}
	if !r.ExpressionIncomplete {
		t.Fatal("body filters require scoped Boolean ownership")
	}
	d := ExtractConditions(`let F=(X:(v:long), n:long=2){X | where v > n}; F(T)`)
	if d.BindingGraph == nil || !d.BindingGraph.Invocations[0].Complete || d.BindingGraph.Invocations[0].Arguments[1].Origin != "default" || d.BindingGraph.Invocations[0].Arguments[1].Expression != "2" {
		t.Fatalf("default: %+v", d)
	}
}

func TestInvocationCallerActualAndCapturedViews(t *testing.T) {
	for _, tc := range []struct {
		query string
		count int
		kind  string
	}{
		{`let F=(X:(v:long)){X}; F(F(T | extend extra=1)) | where extra == 1`, 2, "binding"},
		{`let F=(X:(v:long)){let A=X; A | where extra == 1}; F(T | extend extra=1)`, 2, "absent"},
		{`let F=(X:(*)){X | where v == 1}; F(T)`, 1, "absent"},
		{`let F=(X:(v:long)){let G=(){X}; G() | where extra == 1}; F(T | extend extra=1)`, 2, "absent"},
	} {
		r := ExtractConditions(tc.query)
		if len(r.Errors) > 0 || r.BindingGraph == nil || len(r.BindingGraph.Invocations) != tc.count {
			t.Fatalf("%s: %+v", tc.query, r)
		}
		var conditions []Condition
		if len(r.Conditions) > 0 {
			conditions = r.Conditions
		} else {
			for _, inv := range r.BindingGraph.Invocations {
				if inv.Body != nil && len(inv.Body.Conditions) > 0 {
					conditions = inv.Body.Conditions
					break
				}
			}
		}
		if len(conditions) != 1 || conditions[0].FieldBinding == nil || conditions[0].FieldBinding.Kind != tc.kind {
			t.Fatalf("%s expected %s: %+v", tc.query, tc.kind, conditions)
		}
	}
}

func TestInvocationKeywordAndQuotedFormalIdentity(t *testing.T) {
	for _, name := range []string{"count", "['count']"} {
		q := "let F=(X:([\"v\"]:long)," + name + ":long=1){X|where v==" + name + "}; F(T)"
		r := ExtractConditions(q)
		if len(r.Errors) > 0 || r.BindingGraph == nil || !r.BindingGraph.Invocations[0].Complete {
			t.Fatalf("%s: %+v", q, r)
		}
		inv := r.BindingGraph.Invocations[0]
		if len(inv.Arguments) != 2 || inv.Arguments[1].Name != "count" || inv.Arguments[1].Expression != "1" || len(inv.Body.Conditions) != 0 || len(scalarLeaves(inv.Body.Expression)) != 1 {
			t.Fatalf("formal identity: %+v", inv)
		}
	}
}

func TestInvocationForeignBindingIdentityAndSourceCollision(t *testing.T) {
	a := &FieldBindingRef{ScopeID: "s0", Kind: "binding", BindingID: "b0", BindingQueryPath: "/binding_graph/invocations/0/body"}
	b := *a
	b.BindingQueryPath = "/binding_graph/invocations/1/body"
	if fieldBindingIdentity(a) == fieldBindingIdentity(&b) || operandIdentity(&Operand{Kind: OperandField, FieldBinding: a}, nil) == operandIdentity(&Operand{Kind: OperandField, FieldBinding: &b}, nil) {
		t.Fatal("foreign binding owner missing from dedup identity")
	}
	r := ExtractConditions(`let F=(X:(v:long)){X}; F(T | extend actual=v) | extend unrelated=Other | where actual == 1`)
	if len(r.Errors) > 0 || len(r.Conditions) != 1 || r.Conditions[0].SourceField != "v" {
		t.Fatalf("foreign source collision: %+v", r)
	}
}

func TestInvocationUnsupportedControls(t *testing.T) {
	for _, q := range []string{
		`let F=(X:(v:long)){X}; F()`,
		`let F=(X:(v:long)){X}; F(1)`,
		`let F=(X:(v:long)){X}; F(X=T,X=U)`,
		`let F=(){F()}; F()`,
		`let F=(){Unknown()}; F()`,
	} {
		r := ExtractConditions(q)
		for _, message := range r.Errors {
			if strings.HasPrefix(message, "parser panic:") || strings.HasPrefix(message, "dataflow source unavailable:") {
				t.Fatalf("unsupported ownership became structural failure: %s: %+v", q, r)
			}
		}
		if r.Dataflow != nil && r.Dataflow.Complete {
			t.Fatalf("unsupported ownership reported complete: %s: %+v", q, r)
		}
		if r.BindingGraph != nil && r.BindingGraph.Complete {
			t.Fatalf("unsupported invocation graph complete: %s", q)
		}
		if len(r.Errors) == 0 && (r.Dataflow == nil || len(r.Dataflow.Diagnostics) == 0) && (r.BindingGraph == nil || len(r.BindingGraph.Invocations) == 0 || r.BindingGraph.Invocations[0].Complete) {
			t.Fatalf("missing diagnostic: %s: %+v", q, r)
		}
	}
}

func TestInvocationAndOwnedUnionAreSeparateFromOpaqueOutput(t *testing.T) {
	q := `let A=T; let G=(X:(v:long)){X}; T|invoke G()|union A`
	r := ExtractConditions(q)
	if len(r.Errors) != 0 || r.BindingGraph == nil || !r.BindingGraph.Complete || len(r.BindingGraph.Invocations) != 2 || r.Dataflow == nil || r.Dataflow.Complete {
		t.Fatalf("unexpected invocation or union certainty: %+v", r)
	}
	if !r.BindingGraph.Invocations[0].Complete || !r.BindingGraph.Invocations[1].Complete || r.BindingGraph.Invocations[0].Kind != "function" || r.BindingGraph.Invocations[1].Kind != "let" {
		t.Fatalf("wrong invocation owners: %+v", r.BindingGraph.Invocations)
	}
}

func TestInvocationAuthoredDeclarationRecoveryAfterDatatable(t *testing.T) {
	q := `let T=datatable(X:long)[1]; let F=(P:long){T|where X==P}; F(P=2)`
	r := ExtractConditions(q)
	if len(r.Errors) > 0 || r.BindingGraph == nil || len(r.BindingGraph.Invocations) != 2 {
		t.Fatalf("recovered declaration lost ownership: %+v", r)
	}
	inv := r.BindingGraph.Invocations[0]
	if len(inv.Arguments) != 1 || inv.Arguments[0].Name != "P" || inv.Arguments[0].Expression != "2" || len(scalarLeaves(inv.Body.Expression)) != 1 || scalarLeaves(inv.Body.Expression)[0].Text != "X==P" {
		t.Fatalf("authored named scalar mapping: %+v", inv)
	}
	for _, tc := range []struct {
		name, query, origin, expression string
	}{
		{"valid default after datatable", `let T=datatable(X:long)[1]; let F=(P:long=1){T|where X==P}; F()`, "default", "1"},
		{"explicit override after datatable", `let T=datatable(X:long)[1]; let F=(P:long=1){T|where X==P}; F(P=2)`, "explicit", "2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := ExtractConditions(tc.query)
			if len(result.Errors) != 0 || result.BindingGraph == nil || !result.BindingGraph.Complete || len(result.BindingGraph.Invocations) != 2 {
				t.Fatalf("valid recovered default lost authority: %+v", result)
			}
			invocation := result.BindingGraph.Invocations[0]
			if !invocation.Complete || len(invocation.Arguments) != 1 || invocation.Arguments[0].Name != "P" || invocation.Arguments[0].Origin != tc.origin || invocation.Arguments[0].Expression != tc.expression {
				t.Fatalf("formal default/override mapping: %+v", invocation)
			}
			leaves := scalarLeaves(invocation.Body.Expression)
			if len(leaves) != 1 || leaves[0].Text != "X==P" {
				t.Fatalf("function body ownership: %+v", invocation.Body)
			}
		})
	}
	for _, bad := range []string{`let T=datatable(X:long)[1]; let F=(P:long=){T|where X==P}; F(P=2)`, `let T=datatable(X:long)[1]; let F=(P:long){T|where X==P}junk; F(P=2)`} {
		result := ExtractConditions(bad)
		if result.BindingGraph != nil && result.BindingGraph.Complete {
			t.Fatalf("incomplete declaration recovery gained authority: %s: %+v", bad, result)
		}
	}
}

func TestInvocationSiblingResultOwnershipIsolation(t *testing.T) {
	r := ExtractConditions(`let F=(X:(v:long)){X|where v==1}; let G=(Y:(v:long)){Y}; F(T)|join (G(U)) on v`)
	if len(r.Errors) > 0 || r.BindingGraph == nil || len(r.BindingGraph.Invocations) != 2 {
		t.Fatalf("invocation ownership: %+v", r)
	}
	for _, inv := range r.BindingGraph.Invocations {
		actual := inv.Arguments[0].Query
		if actual == nil || len(actual.DataSources) != 1 || actual.DataSources[0] != inv.Arguments[0].Expression || len(actual.Conditions) != 0 || actual.Expression != nil || actual.ExpressionIncomplete {
			t.Fatalf("sibling result polluted an independent actual: %+v actual=%+v", inv, actual)
		}
	}
	if len(r.DataSources) != 2 || !containsKQLTestString(r.DataSources, "T") || !containsKQLTestString(r.DataSources, "U") {
		t.Fatalf("root composition omitted owned child source: %+v", r.DataSources)
	}
	if len(r.Joins) != 1 || r.Joins[0].Subsearch == nil || r.Joins[0].Subsearch.ExpressionIncomplete || len(r.Joins[0].Subsearch.DataSources) != 1 || r.Joins[0].Subsearch.DataSources[0] != "U" {
		t.Fatalf("root invocation leaked into join result: %+v", r.Joins)
	}
}

func TestInvocationScalarActualOperandBudget(t *testing.T) {
	parse := func(actual string) (*ParseResult, *parseBudget) {
		budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
		defer cancel()
		result := extractConditionsInternal(`let F=(n:long){T}; F(`+actual+`)`, budget)
		if result.BindingGraph == nil || len(result.Errors) > 0 {
			t.Fatalf("scalar actual: %+v", result)
		}
		return result, budget
	}
	literal, charged := parse("1")
	opaque, unmaterialized := parse("x")
	if literal.BindingGraph.Invocations[0].Arguments[0].Value == nil || opaque.BindingGraph.Invocations[0].Arguments[0].Value != nil || charged.output != unmaterialized.output+1 || charged.metadataBytes <= unmaterialized.metadataBytes {
		t.Fatalf("literal actual operand accounting: output=%d/%d metadata=%d/%d", charged.output, unmaterialized.output, charged.metadataBytes, unmaterialized.metadataBytes)
	}
}

func TestInvocationMissingInvokeActualIsOrdinaryUnsupported(t *testing.T) {
	r := ExtractConditions(`let F=(X:(v:long),n:long){X}; T|invoke F()`)
	if r.BindingGraph == nil || r.BindingGraph.Complete || r.Dataflow == nil || r.Dataflow.Complete || len(r.BindingGraph.Invocations) != 1 || r.BindingGraph.Invocations[0].Complete || len(r.BindingGraph.Invocations[0].Diagnostics) == 0 || len(r.Errors) > 0 {
		t.Fatalf("failed invoke became structural extraction failure: %+v", r)
	}
	if len(r.Dataflow.Stages) != 1 || r.Dataflow.Stages[0].InvocationID != r.BindingGraph.Invocations[0].ID {
		t.Fatalf("unsupported invoke lost occurrence identity: %+v", r.Dataflow)
	}
}

func TestInvocationScalarOnlyLexicalEnvironmentPublication(t *testing.T) {
	for _, q := range []string{`let n=now(); T|where v>n`, `let n=now(); T|join (U|where v>n) on v`} {
		r := ExtractConditions(q)
		if len(r.Errors) > 0 || r.BindingGraph != nil {
			t.Fatalf("scalar-only query gained an unused invocation graph: %+v", r)
		}
		leaves := scalarLeaves(r.Expression)
		for _, join := range r.Joins {
			leaves = append(leaves, scalarLeaves(join.Subsearch.Expression)...)
		}
		if len(leaves) != 1 || leaves[0].EnvironmentID != "" {
			t.Fatalf("scalar-only environment has no owner: %+v", leaves)
		}

	}
	q := `declare query_parameters(p:long); let F=(X:(v:long)){X}; T|invoke F()|where v>p`
	r := ExtractConditions(q)
	if len(r.Errors) == 0 || r.Dataflow != nil || r.BindingGraph != nil || !r.ExpressionIncomplete {
		t.Fatalf("unresolved external parameter retained dangling call graph: %+v", r)
	}
}

func TestInvocationOwnedAndOpaqueOccurrencesKeepUncertainty(t *testing.T) {
	r := ExtractConditions(`let A=T|where X==1; A|join ((A)[abc]) on K`)
	if r.BindingGraph == nil || len(r.BindingGraph.Invocations) == 0 || r.Expression != nil || !r.ExpressionIncomplete || r.Dataflow != nil && r.Dataflow.Complete || r.BindingGraph.Complete {
		t.Fatalf("opaque occurrence lost independent uncertainty: %+v", r)
	}
	if len(r.Errors) == 0 && len(r.Warnings) == 0 {
		t.Fatal("opaque occurrence lost diagnostic")
	}
	owned := false
	for _, inv := range r.BindingGraph.Invocations {
		if inv.Body != nil && containsConditionField(inv.Body.Conditions, "X") {
			owned = true
		}
	}
	if !owned {
		t.Fatal("owned declaration body was lost beside opaque occurrence")
	}
}

func TestInvocationSessionPreservesUnquotedBuiltinCase(t *testing.T) {
	for _, q := range []string{`let n=1; TABLE('T')|where X==1`, `let n=1; MATERIALIZE(T)|where X==1`} {
		r := ExtractConditions(q)
		baseline := ExtractConditions(q[len("let n=1; "):])
		if len(r.Errors) > 0 || r.Dataflow == nil || !r.Dataflow.Complete || len(r.Conditions) != 1 || r.Conditions[0].Field != "X" || !reflect.DeepEqual(r.DataSources, baseline.DataSources) {
			t.Fatalf("unquoted builtin case acquired fabricated binding ownership: %s: %+v", q, r)
		}
	}
	quoted := ExtractConditions(`let n=1; ['TABLE']('T')|where X==1`)
	if quoted.Dataflow == nil || quoted.Dataflow.Complete {
		t.Fatalf("quoted catalog call was treated as builtin: %+v", quoted)
	}
}

func TestInvocationSessionPreservesOrdinaryJoinFilterScope(t *testing.T) {
	for _, q := range []string{
		`T|join(U|where X==1)on K|where Y==2`,
		`let n=1; T|join(U|where X==1)on K|where Y==2`,
		`let F=(X:(v:long)){X}; F(T)|join(U|where X==1)on K|where Y==2`,
	} {
		r := ExtractConditions(q)
		if len(r.Errors) != 0 || r.ExpressionIncomplete || r.Expression == nil || len(r.Conditions) != 1 || r.Conditions[0].Field != "Y" {
			t.Fatalf("ordinary join changed root formula scope: %s: %+v", q, r)
		}
		if len(r.Joins) != 1 || r.Joins[0].Subsearch == nil {
			t.Fatalf("ordinary join lost child: %s: %+v", q, r.Joins)
		}
		child := r.Joins[0].Subsearch
		if child.ExpressionIncomplete || child.Expression == nil || len(child.Conditions) != 1 || child.Conditions[0].Field != "X" {
			t.Fatalf("ordinary join child filter lost ownership: %s: %+v", q, child)
		}
	}
}

func TestInvocationOpaqueDeclarationRetainsAuthoredFunctionContexts(t *testing.T) {
	opaque := strings.Repeat("(", 12) + "U" + strings.Repeat("|extend K=1", 50) + strings.Repeat(")", 12) + "[abc]"
	prefix := "declare query_parameters(p:long); let Rows=" + opaque + "; "
	q := prefix + "let F=(X:(v:long), count:long=1){let A=X; A|where count < v}; F(T)"
	result := ExtractConditions(q)
	if len(result.Errors) != 0 || result.BindingGraph == nil || len(result.BindingGraph.Invocations) != 2 || !result.ExpressionIncomplete || result.Expression != nil || len(result.Conditions) != 0 {
		t.Fatalf("mixed authentic declaration ownership: %+v", result)
	}
	var frame *BindingInvocation
	var declaration *BindingDeclaration
	for i := range result.BindingGraph.Declarations {
		d := &result.BindingGraph.Declarations[i]
		if d.Name == "F" {
			declaration = d
		}
	}
	for i := range result.BindingGraph.Invocations {
		inv := &result.BindingGraph.Invocations[i]
		if declaration != nil && inv.DeclarationID == declaration.ID {
			frame = inv
		}
	}
	if declaration == nil || len(declaration.Formals) != 2 || declaration.Formals[0].Name != "X" || declaration.Formals[1].Name != "count" || declaration.Formals[1].Default != "1" || frame == nil || !frame.Complete || frame.Body == nil || len(frame.Arguments) != 2 || frame.Arguments[1].Origin != "default" || frame.Arguments[1].Value == nil || frame.Arguments[1].Value.Value != "1" {
		t.Fatalf("authentic formal/default contexts lost: declaration=%+v frame=%+v", declaration, frame)
	}
	leaves := scalarLeaves(frame.Body.Expression)
	if len(leaves) != 1 || leaves[0].Text != "count < v" || leaves[0].EnvironmentID == "" {
		t.Fatalf("nested authored body/formal environment lost: %+v", leaves)
	}
	withheld := ExtractConditions(strings.Replace(q, "F(T)", "F(T)|where v>p", 1))
	if !containsString(withheld.Errors, "query parameter references are unresolved without input schema; affected semantic structures were withheld") || withheld.Dataflow != nil || withheld.BindingGraph != nil || !withheld.ExpressionIncomplete {
		t.Fatalf("authentic parameter declaration was dropped: %+v", withheld)
	}
}
