package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

func TestLetPipelineSourceDependency(t *testing.T) {
	q := `let A=T|where Y==1; let B=A|where X==1|project X; B`
	p := ExtractConditionsWithDeclarations(q)
	if len(p.LetDeclarations) != 2 || p.LetDeclarations[1].Result == nil {
		t.Fatalf("missing dependent local graph: %+v", p.LetDeclarations)
	}
	d := p.LetDeclarations[1]
	if d.SourceDependency == nil || d.SourceDependency.DeclarationOrdinal != 0 || d.SourceDependency.GraphOrdinal != 0 || d.SourceDependency.InputScopeID == "" || d.SourceDependency.OutputScopeID == "" {
		t.Fatalf("dependency: %+v", d.SourceDependency)
	}
	if len(d.Result.Conditions) != 1 || d.Result.Conditions[0].Field != "X" || len(d.Result.Dataflow.Stages) != 2 {
		t.Fatalf("local ownership: %+v", d.Result)
	}
	s := AnalyzeQueryWithDeclarations(q)
	if s.LetDeclarations[1].SourceDependency == nil {
		t.Fatal("semantic dependency missing")
	}
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var restored ParseResult
	if err = json.Unmarshal(raw, &restored); err != nil || restored.LetDeclarations[1].SourceDependency == nil {
		t.Fatalf("round trip: %s %v", raw, err)
	}
}

func TestLetPipelineDependencyIdentityAndBoundaries(t *testing.T) {
	for _, tc := range []struct {
		q                      string
		ordinal, target, graph int
	}{
		{`let A=T|where Y==1; let Alias=A; let B=Alias|where X==1; B`, 2, 1, 0},
		{`let A=T|where Y==1; let A=U|where Z==1; let B=A|where X==1; B`, 2, 1, 1},
		{`let A=T|where Y==1; let A=A|where X==1; A`, 1, 0, 0},
		{`let A=T|where Y==1; let B=A|where X==1; let C=B|where Z==1; C`, 2, 1, 1},
		{`let ['A']=T|where Y==1; let B=['A']|where X==1; B`, 1, 0, 0},
		{`let A=T|where Y==1; let a=U|where Z==1; let B=a|where X==1; B`, 2, 1, 1},
	} {
		p := ExtractConditionsWithDeclarations(tc.q)
		if len(p.LetDeclarations) <= tc.ordinal {
			t.Fatalf("missing declarations: %s %v", tc.q, p.Errors)
		}
		d := p.LetDeclarations[tc.ordinal]
		if d.Result == nil || d.SourceDependency == nil || d.SourceDependency.DeclarationOrdinal != tc.target || d.SourceDependency.GraphOrdinal != tc.graph {
			t.Fatalf("%s: %+v", tc.q, d)
		}
		if len(d.Result.DataSources) != 0 || d.Result.Dataflow.Scopes[0].SourceKind != "let" || d.Result.Conditions[0].FieldBinding.Kind != "input" {
			t.Fatalf("external input: %+v", d.Result)
		}
		expr := p.LetStatements[tc.ordinal].Expression
		if got := expr[d.SourceDependency.SourceStart:d.SourceDependency.SourceEnd]; got != d.Result.Pipelines[0].Source {
			t.Fatalf("span=%q source=%q", got, d.Result.Pipelines[0].Source)
		}
	}
	for _, rhs := range []string{
		`A|where A==1`, `A|extend X=A`, `A|project A`, `A|where ['A']==1`,
		`A|join (U|where X==1) on X`, `A|union U`, `A|evaluate f()`,
		`database('x').A|where X==1`, `A()|where X==1`, `(A)|where X==1`,
		`A|where X==`,
	} {
		p := ExtractConditionsWithDeclarations(`let A=T|where Y==1;let B=` + rhs + `; B`)
		if len(p.LetDeclarations) != 2 || p.LetDeclarations[1].Result != nil || p.LetDeclarations[1].SourceDependency != nil {
			t.Fatalf("unsupported dependency: %s %+v", rhs, p.LetDeclarations)
		}
	}
	for _, q := range []string{`let B=A|where X==1;let A=T|where Y==1;B`, `let A=A|where X==1;A`, `let A=1;let B=A|where X==1;B`, `let A=(x:string){T|where Y==1};let B=A|where X==1;B`} {
		p := ExtractConditionsWithDeclarations(q)
		for _, d := range p.LetDeclarations {
			if d.SourceDependency != nil {
				t.Fatalf("unproven: %s %+v", q, d)
			}
		}
	}
}

func TestLetPipelineDependencySemanticCopies(t *testing.T) {
	p := ExtractConditionsWithDeclarations(`let A=T|where Y==1;let B=A|extend Z=X|where Z==1|project Z; B`)
	b, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	s := semanticFromExtraction(p, b)
	d := p.LetDeclarations[1]
	sd := s.LetDeclarations[1]
	if d.Result == nil || sd.Result == nil || !reflect.DeepEqual(d.SourceDependency, sd.SourceDependency) {
		t.Fatalf("semantic: %+v %+v", d, sd)
	}
	if len(d.Result.Dataflow.Bindings) < 1 || d.Result.Dataflow.Bindings[0].Field != "Z" || d.Result.Conditions[0].FieldBinding.Kind != "binding" {
		t.Fatalf("local schema: %+v", d.Result)
	}
	sd.SourceDependency.DeclarationOrdinal = 99
	sd.Result.Dataflow.Scopes[0].SourceKind = "changed"
	sd.Result.Conditions[0].Field = "changed"
	if d.SourceDependency.DeclarationOrdinal != 0 || d.Result.Dataflow.Scopes[0].SourceKind != "let" || d.Result.Conditions[0].Field != "Z" {
		t.Fatal("semantic aliases extraction")
	}
}

func TestLetPipelineDependencySharedLimits(t *testing.T) {
	q := `let A=T|where Y==1;let Alias=A;let B=Alias|where X==1;B`
	b, cancel := newParseBudget(context.Background(), defaultParseLimits())
	_ = extractConditionsSource(kqlExtractionSource{Authored: q, OmitLetDeclarations: true}, b)
	cancel()
	for _, kind := range []string{"work", "tokens", "metadata", "metadata bytes"} {
		limits := defaultParseLimits()
		switch kind {
		case "work":
			limits.maxWork = b.work
		case "tokens":
			limits.maxTokens = b.tokens
		case "metadata":
			limits.maxMetadataItems = b.metadataItems
		case "metadata bytes":
			limits.maxMetadataBytes = b.metadataBytes
		}
		p := extractConditionsContextOptions(context.Background(), q, limits, true)
		if len(p.Errors) == 0 || len(p.LetDeclarations) != 0 || len(p.Conditions) != 0 {
			t.Fatalf("%s escaped budget: %+v", kind, p)
		}
		s := analyzeQueryContextOptions(context.Background(), q, limits, true)
		if len(s.Errors) == 0 || len(s.LetDeclarations) != 0 {
			t.Fatalf("semantic %s escaped budget: %+v", kind, s)
		}
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if p := ExtractConditionsWithDeclarationsContext(ctx, q); len(p.Errors) == 0 || len(p.LetDeclarations) != 0 {
		t.Fatalf("cancel: %+v", p)
	}
	if s := AnalyzeQueryWithDeclarationsContext(ctx, q); len(s.Errors) == 0 || len(s.LetDeclarations) != 0 {
		t.Fatalf("semantic cancel: %+v", s)
	}
}
