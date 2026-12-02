package kql

import (
	"context"
	"strings"
	"testing"
)

func TestParseBatchReturnsIndependentOrderedResults(t *testing.T) {
	query := `let x = 1;
T | where A == 1;
let x = 2;
U | where B == 2;`
	got := ParseBatch(query)
	if len(got.Errors) != 0 || len(got.Results) != 2 {
		t.Fatalf("ParseBatch() = %+v", got)
	}
	for i, want := range []string{"A", "B"} {
		result := got.Results[i].Result
		if result == nil || len(result.Conditions) != 1 || result.Conditions[0].Field != want {
			t.Errorf("result %d conditions = %+v", i, result)
		}
		if result.Dataflow == nil {
			t.Errorf("result %d has no independent dataflow", i)
		}
	}
	if got.Results[0].Result.Dataflow.Stages[0].ID != got.Results[1].Result.Dataflow.Stages[0].ID {
		t.Fatalf("result stage IDs should be independently numbered: %q, %q", got.Results[0].Result.Dataflow.Stages[0].ID, got.Results[1].Result.Dataflow.Stages[0].ID)
	}
	if len(got.Results[0].Result.LetStatements) != 1 || got.Results[0].Result.LetStatements[0].Expression != "1" || len(got.Results[1].Result.LetStatements) != 2 || got.Results[1].Result.LetStatements[1].Expression != "2" {
		t.Fatalf("let shadowing order was not retained: %+v / %+v", got.Results[0].Result.LetStatements, got.Results[1].Result.LetStatements)
	}
	if got.Results[0].SourceSpan.StartByte != strings.Index(query, "T | where") || got.Results[1].SourceSpan.StartByte != strings.Index(query, "U | where") {
		t.Fatalf("spans do not point to expressions: %+v", got.Results)
	}
}

func TestKQLBatchSegmentsProtectSemicolonsAndUnicodeByteSpans(t *testing.T) {
	query := "print X='é;'; // ; ignored\nT | where A == '雪;'; " +
		"let f = (x:string) { let y = ';'; print y }; " +
		"print dynamic({'v': ';'}); (T | where B == 2);"
	got := ParseBatch(query)
	if len(got.Errors) != 0 || len(got.Results) != 4 {
		t.Fatalf("got %d results and errors %v", len(got.Results), got.Errors)
	}
	wants := []string{"print X", "T | where A", "print dynamic", "(T | where B"}
	for i, want := range wants {
		span := got.Results[i].SourceSpan
		if span.StartByte < 0 || span.EndByte > len(query) || span.StartByte >= span.EndByte || !strings.HasPrefix(query[span.StartByte:span.EndByte], want) {
			t.Errorf("result %d span %+v does not identify %q: %q", i, span, want, query[span.StartByte:span.EndByte])
		}
	}
}

func TestValidateBatchRequiresEveryResultToBeValid(t *testing.T) {
	if errs := ValidateBatch(`T | where A == 1; U | where B == 2;`); len(errs) != 0 {
		t.Fatalf("valid batch diagnostics: %v", errs)
	}
	if errs := ValidateBatch(`T | where A == 1;`); len(errs) != 0 {
		t.Fatalf("valid single-result batch diagnostics: %v", errs)
	}
	if errs := ValidateBatch(`T | where A == 1; U | where B == ;`); len(errs) == 0 {
		t.Fatal("invalid second result was accepted")
	}
	if errs := ValidateBatch(`let x = 1;`); len(errs) != 0 {
		t.Fatalf("valid declaration-only batch diagnostics: %v", errs)
	}
}

func TestValidateBatchRejectsMalformedDeclarations(t *testing.T) {
	for _, query := range []string{
		`let =; T | where X == 1;`,
		`let x = ; T | where X == 1;`,
		`declare query_parameters(x:string=); T | where X == 1;`,
		`T | where X == 1; let = 2;`,
	} {
		if diagnostics := ValidateBatch(query); len(diagnostics) == 0 {
			t.Errorf("malformed declaration accepted: %q", query)
		}
	}
}

func TestBatchDeclarationVisibilityIsForwardOnly(t *testing.T) {
	query := `T | where A == 1; let x = 2; U | where B == 2;`
	got := ParseBatch(query)
	if len(got.Results) != 2 {
		t.Fatalf("got results %+v", got)
	}
	if len(got.Results[0].Result.LetStatements) != 0 {
		t.Fatal("a future let declaration leaked into the earlier result")
	}
	if len(got.Results[1].Result.Errors) != 0 || len(got.Results[1].Result.LetStatements) != 1 {
		t.Fatalf("later result did not see its preceding let: %+v", got.Results[1].Result)
	}
}

func TestBatchNestedScopeSpansPointIntoOriginalQuery(t *testing.T) {
	for _, tc := range []struct {
		name, expression, body string
	}{
		{"partition", `U | partition by K (where B == 2)`, `where B == 2`},
		{"mv-apply", `U | mv-apply x=Arr to typeof(long) on (where x > 1)`, `where x > 1`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query := `let n = 1; T | where A == 1; ` + tc.expression
			got := ParseBatch(query)
			if len(got.Results) != 2 {
				t.Fatalf("got results %+v", got)
			}
			result := got.Results[1].Result
			var source, body AuthoredSourceSpan
			if tc.name == "partition" {
				if len(result.PartitionPredicateScopes) == 0 {
					t.Fatalf("partition scopes missing: %+v", result)
				}
				source, body = result.PartitionPredicateScopes[0].SourceSpan, result.PartitionPredicateScopes[0].BodySpan
			} else {
				if len(result.MvApplyPredicateScopes) == 0 {
					t.Fatalf("mv-apply scopes missing: %+v", result)
				}
				source, body = result.MvApplyPredicateScopes[0].SourceSpan, result.MvApplyPredicateScopes[0].BodySpan
			}
			if source.StartByte < 0 || source.EndByte > len(query) || query[source.StartByte:source.EndByte] == "" {
				t.Fatalf("scope span is not in original query: %+v", source)
			}
			if body.StartByte < 0 || body.EndByte > len(query) || !strings.Contains(query[body.StartByte:body.EndByte], tc.body) {
				t.Fatalf("body span is not in original query: %+v", body)
			}
		})
	}
}

func TestBatchScopeSpansMapAcrossDeclarationsAndUnicode(t *testing.T) {
	query := `T | where A == 1; let label = "é雪"; U | partition by K (where B == 2) | mv-apply x=Arr to typeof(long) on (where x > 1); let later = "λ"; V | mv-apply y=Arr to typeof(long) on (where y > 3)`
	got := ParseBatch(query)
	if len(got.Errors) != 0 || len(got.Results) != 3 {
		t.Fatalf("ParseBatch() = %+v", got)
	}
	for i, result := range got.Results {
		if result.Result == nil || len(result.Result.Errors) != 0 {
			t.Fatalf("result %d is missing or has extraction diagnostics: %+v", i, result.Result)
		}
		if result.SourceSpan.StartByte < 0 || result.SourceSpan.EndByte > len(query) || query[result.SourceSpan.StartByte:result.SourceSpan.EndByte] == "" {
			t.Fatalf("result %d span is not in the original UTF-8 source: %+v", i, result.SourceSpan)
		}
	}
	partition := got.Results[1].Result.PartitionPredicateScopes
	mv := got.Results[1].Result.MvApplyPredicateScopes
	if len(partition) != 1 || len(mv) != 1 {
		t.Fatalf("expected both root scopes after declaration prefix: partition=%+v mv=%+v", partition, mv)
	}
	for _, span := range []AuthoredSourceSpan{partition[0].SourceSpan, partition[0].BodySpan, mv[0].SourceSpan, mv[0].BodySpan} {
		if span.StartByte < 0 || span.EndByte > len(query) || span.StartByte >= span.EndByte {
			t.Fatalf("invalid original-batch span: %+v", span)
		}
	}
	if gotText := query[partition[0].SourceSpan.StartByte:partition[0].SourceSpan.EndByte]; gotText != `partition by K (where B == 2)` {
		t.Errorf("partition source span = %q", gotText)
	}
	if gotText := query[partition[0].BodySpan.StartByte:partition[0].BodySpan.EndByte]; gotText != `where B == 2` {
		t.Errorf("partition body span = %q", gotText)
	}
	if gotText := query[mv[0].SourceSpan.StartByte:mv[0].SourceSpan.EndByte]; gotText != `mv-apply x=Arr to typeof(long) on (where x > 1)` {
		t.Errorf("mv-apply source span = %q", gotText)
	}
	if gotText := query[mv[0].BodySpan.StartByte:mv[0].BodySpan.EndByte]; gotText != `where x > 1` {
		t.Errorf("mv-apply body span = %q", gotText)
	}
	later := got.Results[2].Result.MvApplyPredicateScopes
	if len(later) != 1 {
		t.Fatalf("later mv-apply scopes = %+v", later)
	}
	if gotText := query[later[0].SourceSpan.StartByte:later[0].SourceSpan.EndByte]; gotText != `mv-apply y=Arr to typeof(long) on (where y > 3)` {
		t.Errorf("scope after second declaration span = %q", gotText)
	}
	if gotText := query[later[0].BodySpan.StartByte:later[0].BodySpan.EndByte]; gotText != `where y > 3` {
		t.Errorf("scope after second declaration body span = %q", gotText)
	}
}

func TestBatchSpanMappingCancellationAndLegacyCoordinates(t *testing.T) {
	query := `T | partition by K (where A == 1)`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := ParseBatchContext(ctx, query); len(got.Errors) == 0 {
		t.Fatalf("canceled batch parse returned no diagnostic: %+v", got)
	}
	legacy := ExtractConditions(query)
	if len(legacy.Errors) != 0 || len(legacy.PartitionPredicateScopes) != 1 {
		t.Fatalf("legacy extraction changed: %+v", legacy)
	}
	scope := legacy.PartitionPredicateScopes[0]
	if query[scope.SourceSpan.StartByte:scope.SourceSpan.EndByte] != `partition by K (where A == 1)` || query[scope.BodySpan.StartByte:scope.BodySpan.EndByte] != `where A == 1` {
		t.Fatalf("legacy source coordinates changed: %+v", scope)
	}
}

func TestBatchNestedMvApplySpansKeepDocumentedLocalCoordinates(t *testing.T) {
	body := `mv-apply y=Arr to typeof(long) on (where y > 1) | where x > 2`
	expression := `T | mv-apply x=Arr to typeof(long) on (` + body + `)`
	query := `let n = 1; ` + expression
	got := ParseBatch(query)
	if len(got.Errors) != 0 || len(got.Results) != 1 {
		t.Fatalf("ParseBatch() = %+v", got)
	}
	scopes := got.Results[0].Result.MvApplyPredicateScopes
	if len(scopes) != 1 || len(scopes[0].Scopes) != 1 {
		t.Fatalf("nested scopes missing: %+v", scopes)
	}
	outer, inner := scopes[0], scopes[0].Scopes[0]
	if query[outer.SourceSpan.StartByte:outer.SourceSpan.EndByte] != `mv-apply x=Arr to typeof(long) on (`+body+`)` {
		t.Fatalf("outer span missed original batch text: %+v", outer.SourceSpan)
	}
	if body[inner.SourceSpan.StartByte:inner.SourceSpan.EndByte] != `mv-apply y=Arr to typeof(long) on (where y > 1)` || body[inner.BodySpan.StartByte:inner.BodySpan.EndByte] != `where y > 1` {
		t.Fatalf("nested spans missed parent-body text: %+v", inner)
	}
}
