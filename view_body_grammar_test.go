package kql

import (
	"context"
	"reflect"
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

// https://learn.microsoft.com/en-us/kusto/query/let-statement
// Kusto.Language's syntax parser accepts view bodies with local declarations.
func TestNativeViewBodyForms(t *testing.T) {
	for _, q := range []string{
		`let V=view(){let x=1; Hidden | where A==x}; V`,
		`let V=view(){Hidden}; V`,
		`let V=view(){}; V`,
		`let V=view(){1}; V`,
		`let V=view(){let t=union T,U; t}; V`,
		`let F=(){let t=union T,U; t}; F()`,
	} {
		t.Run(q, func(t *testing.T) {
			parser := NewKQLParser(antlr.NewCommonTokenStream(NewKQLLexer(antlr.NewInputStream(q)), antlr.TokenDefaultChannel))
			listener := &errorListener{}
			parser.RemoveErrorListeners()
			parser.AddErrorListener(listener)
			parser.Query()
			if len(listener.errors) > 0 {
				t.Fatalf("native syntax: %v", listener.errors)
			}
			for _, errs := range [][]string{Validate(q), ValidateContext(context.Background(), q)} {
				if len(errs) > 0 {
					t.Errorf("validation: %v", errs)
				}
			}
		})
	}
}

func TestNativeViewBodyRejectsMissingLocalTerminator(t *testing.T) {
	q := `let V=view(){let x=1 Hidden}; V`
	parser := NewKQLParser(antlr.NewCommonTokenStream(NewKQLLexer(antlr.NewInputStream(q)), antlr.TokenDefaultChannel))
	listener := &errorListener{}
	parser.RemoveErrorListeners()
	parser.AddErrorListener(listener)
	parser.Query()
	if len(listener.errors) == 0 {
		t.Fatal("accepted missing local statement terminator")
	}
}

func TestViewLocalBodyKeepsUnicodeAliasOwnership(t *testing.T) {
	root := `Events | as A | join (A) on K | where Visible==2`
	q := `let V=view(){let x="🙂"; let t=union Hidden,Other; t}; ` + root
	baseline := ExtractConditions(root)
	extracted, semantic := ExtractConditions(q), AnalyzeQuery(q)
	extractedContext, semanticContext := ExtractConditionsContext(context.Background(), q), AnalyzeQueryContext(context.Background(), q)
	for api, got := range map[string]struct {
		sources    []string
		errors     []string
		conditions []Condition
		flow       *QueryDataflow
	}{
		"extract":         {extracted.DataSources, extracted.Errors, extracted.Conditions, extracted.Dataflow},
		"extract context": {extractedContext.DataSources, extractedContext.Errors, extractedContext.Conditions, extractedContext.Dataflow},
		"analyze":         {semantic.DataSources, semantic.Errors, semantic.Conditions, semantic.Dataflow},
		"analyze context": {semanticContext.DataSources, semanticContext.Errors, semanticContext.Conditions, semanticContext.Dataflow},
	} {
		if len(got.errors) > 0 || !reflect.DeepEqual(got.flow, baseline.Dataflow) {
			t.Errorf("%s root dataflow differs: errors=%v flow=%+v", api, got.errors, got.flow)
		}
		if len(got.sources) != 1 || got.sources[0] != "Events" {
			t.Errorf("%s source ownership: %v", api, got.sources)
		}
		if len(got.conditions) != 1 || got.conditions[0].Field != "Visible" {
			t.Errorf("%s predicate ownership: %+v", api, got.conditions)
		}
	}
}
