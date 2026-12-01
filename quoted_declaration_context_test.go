package kql

import (
	"strings"
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

func TestQuotedPrintAndSeriesDeclarations(t *testing.T) {
	for _, q := range []string{
		`print ['project']=1 | where ['project']==1`,
		`T | make-series ['project']=count() on X step 1 | where X==1`,
	} {
		if errors := Validate(q); len(errors) != 0 {
			t.Fatalf("validate %q: %v", q, errors)
		}
		parsed, analyzed := ExtractConditions(q), AnalyzeQuery(q)
		if len(parsed.Errors) != 0 || len(analyzed.Errors) != 0 || parsed.Dataflow == nil || analyzed.Dataflow == nil || parsed.Dataflow.Complete || analyzed.Dataflow.Complete || len(parsed.Conditions) != 1 || len(analyzed.Conditions) != 1 {
			t.Fatalf("query %q: extract=%+v analyze=%+v", q, parsed, analyzed)
		}
	}
	for _, q := range []string{`print ['bad\q']=1`, `T | make-series ['bad\q']=count() on X step 1`} {
		errors := [][]string{Validate(q), ExtractConditions(q).Errors, AnalyzeQuery(q).Errors}
		for _, e := range errors {
			if !strings.Contains(strings.Join(e, " "), "invalid quoted column name") {
				t.Fatalf("query %q: %v", q, e)
			}
		}
	}
}

// Generated APIs retain the existing accessors and expose quoted names.
var _ func(*PrintArgContext) IIdentifierContext = (*PrintArgContext).Identifier
var _ func(*PrintArgContext) antlr.TerminalNode = (*PrintArgContext).QUOTED_IDENTIFIER
var _ func(*MakeSeriesItemContext) IIdentifierContext = (*MakeSeriesItemContext).Identifier
var _ func(*MakeSeriesItemContext) antlr.TerminalNode = (*MakeSeriesItemContext).QUOTED_IDENTIFIER
