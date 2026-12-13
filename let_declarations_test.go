package kql

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestLetDeclarationOwnership(t *testing.T) {
	q := `let A = T | where X == 1 and (Y == 2 or Z == 3); let A = U | where X == 1; union A, B`
	p := ExtractConditionsWithDeclarations(q)
	encoded, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &object); err != nil {
		t.Fatal(err)
	}
	if len(object["let_declarations"]) == 0 {
		t.Fatal("missing structural declaration ownership")
	}
}

func TestLetDeclarationLocalResultsAndUncertainty(t *testing.T) {
	q := `let A = T | where X == 1 and (Y == 2 or Z == 3); let A = U | where X == 1; let Alias = A; let n = 1; let C = V | where X == n; let xs = dynamic([1,2]); let D = W | where X in (xs); let F = (x:string) { T | where X == x }; let O = materialize(T | where X == 1); union A, Alias`
	p := ExtractConditionsWithDeclarations(q)
	if len(p.LetDeclarations) != 9 {
		t.Fatalf("declarations: %+v", p.LetDeclarations)
	}
	for i, d := range p.LetDeclarations {
		if d.Ordinal != i || d.Name != p.LetStatements[i].Name {
			t.Fatalf("identity %d: %+v", i, d)
		}
		if i < 2 {
			if d.Result == nil || d.Result.Expression == nil || d.Result.Dataflow == nil {
				t.Fatalf("missing local tree: %+v", d)
			}
			if d.Result.Conditions[0].Field != "X" {
				t.Fatalf("lost identical condition: %+v", d)
			}
		} else if i == 2 {
			if d.AliasOf == nil || *d.AliasOf != 1 || d.Result != nil || d.Diagnostic != "" {
				t.Fatalf("alias identity: %+v", d)
			}
		} else if d.Result != nil || d.Diagnostic == "" {
			t.Fatalf("unsupported declaration falsely analyzed: %+v", d)
		}
	}
	e := p.LetDeclarations[0].Result.Expression
	if e.Operator != BooleanAnd || len(e.Children) != 2 || e.Children[1].Operator != BooleanOr {
		t.Fatalf("lost grouping: %+v", e)
	}
	if !p.ExpressionIncomplete || p.Expression != nil || p.BindingGraph == nil || len(p.BindingGraph.Invocations) < 2 || len(p.Conditions) != 0 || !containsConditionField(invocationOwnedConditions(p), "X") {
		t.Fatalf("root or owned binding lost: %+v", p)
	}
	s := AnalyzeQueryWithDeclarations(q)
	if len(s.LetDeclarations) != 9 || s.LetDeclarations[0].Result.Expression.Children[1].Operator != BooleanOr {
		t.Fatalf("semantic ownership: %+v", s)
	}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var restored SemanticQuery
	if err = json.Unmarshal(b, &restored); err != nil {
		t.Fatal(err)
	}
	if len(restored.LetDeclarations) != 9 || restored.LetDeclarations[1].Result.Conditions[0].Field != "X" {
		t.Fatal("JSON lost local ownership")
	}
}

func TestLetDeclarationLexicalReferencesNeverBecomePhysicalSources(t *testing.T) {
	for _, rhs := range []string{
		`T | join (A | where X == 1) on K`,
		`T | extend X = f(A)`, `T | where X in (A)`, `T /* trivia */ | join ( /* x */ A) on K`,
	} {
		t.Run(rhs, func(t *testing.T) {
			p := ExtractConditionsWithDeclarations(`let A = U | where Y == 1; let B = ` + rhs + `; B`)
			if len(p.LetDeclarations) != 2 || p.LetDeclarations[1].Result != nil || p.LetDeclarations[1].Diagnostic == "" {
				t.Fatalf("dependency falsely independent: %+v", p.LetDeclarations)
			}
		})
	}
}

func TestLetDeclarationIndependentJoinAndOpaqueStage(t *testing.T) {
	p := ExtractConditionsWithDeclarations(`let A = T | join (U | where X == 1 or Y == 2) on K; let B = V | invoke unknown(); A`)
	if len(p.LetDeclarations) != 2 {
		t.Fatalf("declarations: %+v", p)
	}
	local := p.LetDeclarations[0].Result
	if local == nil || len(local.Joins) != 1 || local.Joins[0].Subsearch == nil || local.Joins[0].Subsearch.Expression.Operator != BooleanOr {
		t.Fatalf("join ownership: %+v", local)
	}
	opaque := p.LetDeclarations[1]
	if opaque.Result != nil && opaque.Result.Dataflow.Complete {
		t.Fatalf("opaque declaration reported complete: %+v", opaque)
	}
}

func TestLetDeclarationForwardReferenceIsUncertain(t *testing.T) {
	p := ExtractConditionsWithDeclarations(`let A = B | where X == 1; let B = T | where Y == 2; A`)
	if len(p.LetDeclarations) != 2 || p.LetDeclarations[0].Result != nil || p.LetDeclarations[0].Diagnostic == "" {
		t.Fatalf("forward dependency published as physical source: %+v", p.LetDeclarations)
	}
}

func TestLetDeclarationBareValueIsUncertain(t *testing.T) {
	p := ExtractConditionsWithDeclarations(`let A = Unknown; T`)
	if len(p.LetDeclarations) != 1 || p.LetDeclarations[0].Result != nil || p.LetDeclarations[0].Diagnostic == "" {
		t.Fatalf("ambiguous bare value published as tabular: %+v", p.LetDeclarations)
	}
}

func TestLetDeclarationSharesBudgetAndCancellation(t *testing.T) {
	q := `let A = T | where X == 1 or Y == 2; let B = U | where X == 1; union A, B`
	limits := defaultParseLimits()
	b, cancel := newParseBudget(context.Background(), limits)
	baseline := extractConditionsSource(kqlExtractionSource{Authored: q, OmitLetDeclarations: true}, b)
	cancel()
	if baseline.BindingGraph == nil || len(baseline.BindingGraph.Invocations) != 2 || len(invocationOwnedConditions(baseline)) != 3 {
		t.Fatalf("invalid owned baseline: %+v", baseline)
	}
	limits.maxWork = b.work
	p := extractConditionsContextOptions(context.Background(), q, limits, true)
	if !containsString(p.Errors, "parser limit exceeded: work budget") || len(p.Conditions) != 0 || len(p.LetDeclarations) != 0 {
		t.Fatalf("local parsing escaped shared budget or returned partial output: %+v", p)
	}
	s := analyzeQueryContextOptions(context.Background(), q, limits, true)
	if len(s.Errors) == 0 || len(s.LetDeclarations) != 0 {
		t.Fatalf("semantic partial output: %+v", s)
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if p := ExtractConditionsWithDeclarationsContext(ctx, q); len(p.Errors) == 0 || len(p.LetDeclarations) != 0 {
		t.Fatalf("cancellation: %+v", p)
	}
	if s := AnalyzeQueryWithDeclarationsContext(ctx, q); len(s.Errors) == 0 || len(s.LetDeclarations) != 0 {
		t.Fatalf("semantic cancellation: %+v", s)
	}
}

func TestLetDeclarationInheritedConstantsRemainExplicitlyUnsupported(t *testing.T) {
	q := `let n = 7; let xs = dynamic([1,2]); let A = T | where X == n and Y in (xs); T | where X == n and Y in (xs)`
	p := ExtractConditionsWithDeclarations(q)
	if len(p.LetDeclarations) != 3 || p.LetDeclarations[2].Result != nil || p.LetDeclarations[2].Diagnostic == "" {
		t.Fatalf("inherited bindings misrepresented: %+v", p.LetDeclarations)
	}
	if len(p.Conditions) != 2 || p.Conditions[0].Value != "7" {
		t.Fatalf("legacy constant resolution changed: %+v", p.Conditions)
	}
	if p.LetStatements[0].Expression != "7" || p.LetStatements[1].Expression != `dynamic([1,2])` {
		t.Fatal("authored bindings changed")
	}
}

func TestLetDeclarationScannerDoesNotDecodeArrayAsIdentifier(t *testing.T) {
	q := `let A=T|where X in (["bad","x"]); T`
	b, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	baseline := extractConditionsSource(kqlExtractionSource{Authored: q, OmitLetDeclarations: true}, b)
	p := ExtractConditionsWithDeclarations(q)
	if len(baseline.Errors) == 0 && len(p.Errors) != 0 {
		t.Fatalf("optional ownership introduced failure: %v", p.Errors)
	}
}

func TestLetDeclarationNormalizationCannotBypassLexicalDependencies(t *testing.T) {
	for _, rhs := range []string{
		`U | join (\u0041) on K`,
		`U | where X == \u0041`,
		`U | join (["\u0041"]) on K`,
		`U | where X == "\u0041"`,
		`U | where X == 1 §`,
	} {
		t.Run(rhs, func(t *testing.T) {
			p := ExtractConditionsWithDeclarations(`let A=T|where Y==2; let B=` + rhs + `; B`)
			if len(p.LetDeclarations) != 2 || p.LetDeclarations[1].Result != nil || p.LetDeclarations[1].Diagnostic == "" {
				t.Fatalf("normalization-sensitive RHS published local ownership: %+v errors=%v", p.LetDeclarations, p.Errors)
			}
			semantic := AnalyzeQueryWithDeclarations(`let A=T|where Y==2; let B=` + rhs + `; B`)
			if len(semantic.LetDeclarations) != 2 || semantic.LetDeclarations[1].Result != nil || semantic.LetDeclarations[1].Diagnostic == "" {
				t.Fatalf("semantic escaped ownership: %+v", semantic.LetDeclarations)
			}
		})
	}
}

func TestLetDeclarationSourceTriviaIsSupported(t *testing.T) {
	for _, rhs := range []string{`T /* trivia */ | where X == 1`, "T // trivia\n | where X == 1"} {
		p := ExtractConditionsWithDeclarations(`let A=` + rhs + `; U`)
		if len(p.LetDeclarations) != 1 || p.LetDeclarations[0].Result == nil {
			t.Fatalf("source trivia rejected: %+v", p.LetDeclarations)
		}
	}
}

func TestLegacyAPIsDoNotSpendDeclarationOwnershipBudget(t *testing.T) {
	var query strings.Builder
	for i := 0; i < 400; i++ {
		fmt.Fprintf(&query, "let A%d=T|where X==1;", i)
	}
	query.WriteString("U|where Y==2")
	p := ExtractConditions(query.String())
	if len(p.Errors) != 0 || len(p.Conditions) != 1 || p.Conditions[0].Field != "Y" || len(p.LetDeclarations) != 0 {
		t.Fatalf("legacy extraction changed: conditions=%v errors=%v declarations=%d", p.Conditions, p.Errors, len(p.LetDeclarations))
	}
	s := AnalyzeQuery(query.String())
	if len(s.Errors) != 0 || len(s.Conditions) != 1 || s.Conditions[0].Field != "Y" || len(s.LetDeclarations) != 0 {
		t.Fatalf("legacy analysis changed: conditions=%v errors=%v declarations=%d", s.Conditions, s.Errors, len(s.LetDeclarations))
	}
}

func TestLetDeclarationKeywordNamesRemainLexicalDependencies(t *testing.T) {
	for _, q := range []string{
		`let count=T|where Y==2; let B=U|join (count) on K; B`,
		`let ['count']=1; let B=U|where X==count; T`,
	} {
		p := ExtractConditionsWithDeclarations(q)
		if len(p.LetDeclarations) != 2 || p.LetDeclarations[1].Result != nil || p.LetDeclarations[1].Diagnostic == "" {
			t.Fatalf("keyword declaration resolved as independent: %+v", p.LetDeclarations)
		}
	}
}

func TestLetDeclarationNumericNamesCannotBypassLexicalDependencies(t *testing.T) {
	for _, name := range []string{"123", "123abc"} {
		q := `let ['` + name + `']=T|where Y==2; let B=U|join (` + name + `) on K; B`
		p := ExtractConditionsWithDeclarations(q)
		if len(p.LetDeclarations) != 2 || p.LetDeclarations[1].Result != nil || p.LetDeclarations[1].Diagnostic == "" {
			t.Fatalf("numeric declaration became independent source: %+v", p.LetDeclarations)
		}
		s := AnalyzeQueryWithDeclarations(q)
		if len(s.LetDeclarations) != 2 || s.LetDeclarations[1].Result != nil || s.LetDeclarations[1].Diagnostic == "" {
			t.Fatalf("semantic numeric ownership: %+v", s.LetDeclarations)
		}
	}
}

func TestLetDeclarationCompositeNamesCannotBypassLexicalDependencies(t *testing.T) {
	for _, rhs := range []string{`U | join (a.b) on K`, `U | lookup (a.b) on K`, `U | union a.b`} {
		q := `let ['a.b']=T|where Y==2; let B=` + rhs + `; B`
		p := ExtractConditionsWithDeclarations(q)
		if len(p.LetDeclarations) != 2 || p.LetDeclarations[1].Result != nil || p.LetDeclarations[1].Diagnostic == "" {
			t.Fatalf("composite name published independent graph: %+v", p.LetDeclarations)
		}
		s := AnalyzeQueryWithDeclarations(q)
		if len(s.LetDeclarations) != 2 || s.LetDeclarations[1].Result != nil || s.LetDeclarations[1].Diagnostic == "" {
			t.Fatalf("semantic composite ownership: %+v", s.LetDeclarations)
		}
	}
}

func TestLetDeclarationQuotedSimpleAndKeywordNamesRetainIndependentResults(t *testing.T) {
	p := ExtractConditionsWithDeclarations(`let ['count']=T|where Y==2; let ['A']=U|where X==1; V`)
	if len(p.LetDeclarations) != 2 {
		t.Fatalf("declarations: %+v", p.LetDeclarations)
	}
	for _, d := range p.LetDeclarations {
		if d.Result == nil {
			t.Fatalf("single-token quoted name rejected: %+v", d)
		}
	}
}

func TestLetDeclarationNumericRewriteCannotInventPhysicalSource(t *testing.T) {
	q := `let _1abc=T|where Y==2; let B=U|join (1abc) on K; B`
	p := ExtractConditionsWithDeclarations(q)
	if len(p.LetDeclarations) != 2 || p.LetDeclarations[1].Result != nil || p.LetDeclarations[1].Diagnostic == "" {
		t.Fatalf("numeric rewrite invented physical source: %+v", p.LetDeclarations)
	}
}

func TestLetDeclarationNormalizationIntroducedIdentifiersRemainUncertain(t *testing.T) {
	for _, name := range []string{"_pattern_", "_nodes_"} {
		raw := strings.Trim(name, "_")
		q := `let ` + name + `=T|where Y==2; let B=U|join (` + raw + `) on K; B`
		p := ExtractConditionsWithDeclarations(q)
		if len(p.LetDeclarations) != 2 || p.LetDeclarations[1].Result != nil || p.LetDeclarations[1].Diagnostic == "" {
			t.Fatalf("normalization introduced independent source: %+v", p.LetDeclarations)
		}
	}
}

func TestLetDeclarationSyntheticNamesAreCheckedAfterNormalization(t *testing.T) {
	tests := []struct{ name, rhs string }{
		{"DummyTable", `U | join (union V, W) on K`},
		{"DummyParam", `U | join ({P}) on K`},
		{"ASIMResult", `U | join (_Im_NetworkSession()) on K`},
		{"DatatableResult", `U | join (datatable(K:string)["a"]) on K`},
		{"ArgResult", `U | join (arg("x")) on K`},
		{"ExtDataResult", `U | join (externaldata(K:string)["https://example.invalid/x"]) on K`},
		{"AllTables", `U | union *`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := `let ` + tt.name + `=T|where Y==2; let B=` + tt.rhs + `; V`
			p := ExtractConditionsWithDeclarations(q)
			if len(p.LetDeclarations) != 2 || p.LetDeclarations[1].Result != nil || p.LetDeclarations[1].Diagnostic == "" {
				t.Fatalf("synthetic name published graph: %+v errors=%v", p.LetDeclarations, p.Errors)
			}
		})
	}
}
