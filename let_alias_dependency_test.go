package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestLetAliasDeclarationIdentity(t *testing.T) {
	q := `let A=T|where X==1; let B=A; let C=((['B'])); let A=U|where Y==2; let D=A; union C,D`
	p := ExtractConditionsWithDeclarations(q)
	for i, target := range map[int]int{1: 0, 2: 1, 4: 3} {
		d := p.LetDeclarations[i]
		if d.AliasOf == nil || *d.AliasOf != target || d.Result != nil || d.Diagnostic != "" {
			t.Fatalf("alias %d: %+v", i, d)
		}
	}
	s := AnalyzeQueryWithDeclarations(q)
	for i, target := range map[int]int{1: 0, 2: 1, 4: 3} {
		d := s.LetDeclarations[i]
		if d.AliasOf == nil || *d.AliasOf != target || d.Result != nil {
			t.Fatalf("semantic alias %d: %+v", i, d)
		}
	}
	for _, value := range []any{p, s} {
		b, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var restored struct {
			Declarations []struct {
				AliasOf *int `json:"alias_of"`
			} `json:"let_declarations"`
		}
		if err = json.Unmarshal(b, &restored); err != nil {
			t.Fatal(err)
		}
		if restored.Declarations[1].AliasOf == nil || *restored.Declarations[1].AliasOf != 0 {
			t.Fatalf("zero ordinal lost: %s", b)
		}
	}
}

func TestLetAliasUnprovenTargetsRemainExplicit(t *testing.T) {
	for _, q := range []string{
		`let B=A; let A=T|where X==1; B`,
		`let A=A; A`,
		`let A=1; let B=A; T`,
		`let A=dynamic([1]); let B=A; T`,
		`let A=(x:string){T|where X==x}; let B=A; T`,
		`let A=T|where X==1; let A=1; let B=A; T`,
		`let A=T|where X==1; let B=a; T`,
		`let A=T|where X==1; let B=A.X; T`,
		`let A=T|invoke unknown(); let B=A; T`,
		`let A=T|where X==1; let B=\u0041; T`,
	} {
		t.Run(q, func(t *testing.T) {
			p := ExtractConditionsWithDeclarations(q)
			d := p.LetDeclarations[len(p.LetDeclarations)-1]
			if p.LetDeclarations[0].Name == "B" {
				d = p.LetDeclarations[0]
			}
			if d.AliasOf != nil || d.Result != nil || d.Diagnostic == "" {
				t.Fatalf("unproven alias: %+v", d)
			}
		})
	}
}

func TestLetAliasSemanticIdentityIsIndependent(t *testing.T) {
	p := ExtractConditionsWithDeclarations(`let A=T|where X==1; let B=A; T`)
	b, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	s := semanticFromExtraction(p, b)
	if s.LetDeclarations[1].AliasOf == nil {
		t.Fatal("missing semantic edge")
	}
	*s.LetDeclarations[1].AliasOf = 99
	if *p.LetDeclarations[1].AliasOf != 0 {
		t.Fatal("semantic mutation changed extraction identity")
	}
}

func TestLetAliasShadowingQuotedCaseAndBudget(t *testing.T) {
	q := `let ['count']=T|where X==1; let A=['count']; let A=(A); let a=U|where Y==2; let B=a; T`
	p := ExtractConditionsWithDeclarations(q)
	for i, target := range map[int]int{1: 0, 2: 1, 4: 3} {
		if p.LetDeclarations[i].AliasOf == nil || *p.LetDeclarations[i].AliasOf != target {
			t.Fatalf("identity %d: %+v", i, p.LetDeclarations[i])
		}
	}
	limits := defaultParseLimits()
	b, cancel := newParseBudget(context.Background(), limits)
	extractConditionsSource(kqlExtractionSource{Authored: q, OmitLetDeclarations: true}, b)
	cancel()
	limits.maxWork = b.work
	limited := extractConditionsContextOptions(context.Background(), q, limits, true)
	if !containsString(limited.Errors, "parser limit exceeded: work budget") || len(limited.LetDeclarations) != 0 {
		t.Fatalf("alias budget returned partial output: %+v", limited)
	}
}

func TestLetAliasPreflightKeepsLargeScalarListsWithinBudget(t *testing.T) {
	for _, rhs := range []string{`"` + strings.Repeat("x", 30000) + `"`, `dynamic([` + iocTestHashes(450) + `])`} {
		q := `let values=` + rhs + `; T|where X==1`
		p := ExtractConditionsWithDeclarations(q)
		if len(p.Errors) != 0 || len(p.Conditions) != 1 || len(p.LetDeclarations) != 1 || p.LetDeclarations[0].AliasOf != nil || p.LetDeclarations[0].Diagnostic == "" {
			t.Fatalf("large scalar/list opt-in regression (%d bytes): errors=%v declarations=%+v", len(q), p.Errors, p.LetDeclarations)
		}
	}
}

func TestLetAliasNativeParseChargesSharedTokens(t *testing.T) {
	b, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	name, ok := plainLetAlias("A", b)
	if !ok || name != "A" || b.tokens != 1 {
		t.Fatalf("native alias tokens escaped shared budget: name=%q ok=%v tokens=%d", name, ok, b.tokens)
	}
}

func TestLetAliasScalarLiteralSpellingsAreNotReferences(t *testing.T) {
	for _, name := range []string{"true", "True", "TRUE", "false", "False", "FALSE", "null"} {
		for _, rhs := range []string{name, "((" + name + "))"} {
			q := `let ['` + name + `']=T|where X==1; let B=` + rhs + `; T`
			p := ExtractConditionsWithDeclarations(q)
			d := p.LetDeclarations[1]
			if d.AliasOf != nil || d.Result != nil || d.Diagnostic == "" {
				t.Fatalf("literal %q became reference: %+v", rhs, d)
			}
			s := AnalyzeQueryWithDeclarations(q)
			if s.LetDeclarations[1].AliasOf != nil || s.LetDeclarations[1].Diagnostic == "" {
				t.Fatalf("semantic literal %q became reference: %+v", rhs, s.LetDeclarations[1])
			}
		}
		p := ExtractConditionsWithDeclarations(`let ['` + name + `']=T|where X==1; let B=((['` + name + `'])); T`)
		if p.LetDeclarations[1].AliasOf == nil || *p.LetDeclarations[1].AliasOf != 0 {
			t.Fatalf("quoted literal name %q rejected: %+v", name, p.LetDeclarations[1])
		}
	}
}
