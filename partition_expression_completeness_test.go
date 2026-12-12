package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

const partitionExpressionNote = "boolean-expression: partition body has scoped filters or could not be classified, so no complete expression can be published"

func TestPartitionScopedFiltersMakeBooleanExpressionIncomplete(t *testing.T) {
	queries := []string{
		"T | partition by K (where X == 1)",
		"T | partition hint.strategy=native by K (where X == 1 | summarize count())",
		"T | partition hint.strategy=shuffle by K ((T | where X == 1) | summarize count())",
		"T | where Pre == 1 | partition by K (summarize count() | where X == 1) | where Post == 1",
		"T | partition by K ((where X == 1)) | project K",
		"T | partition by K (partition by Q (where Nested == 1))",
		"T | partition by K (search \"needle\")",
		"T | partition by K (project K) | partition hint.strategy=native by Q (where Y == 2)",
		"T | partition by K (where ['where'] == 1)",
		"T | partition by K (where X == 1",
		"let Prefix = \"é\"; T | partition by K (where X == 1)",
		"let A = T | partition by K (where X == 1); A",
		"let A = T | partition by K (where X == 1); let B = A; B",
	}
	for _, query := range queries {
		t.Run(query, func(t *testing.T) {
			parsed := ExtractConditions(query)
			warnings := parsed.Warnings
			if strings.HasPrefix(query, "let A =") {
				warnings = legacyScopedWarnings(t, parsed, "A")
				body := legacyOwnedBody(t, parsed, "A")
				if body.Dataflow == nil || body.Dataflow.Complete || len(body.PartitionPredicateScopes) != 1 {
					t.Fatalf("partition body ownership lost: %+v", body)
				}
			}
			if !parsed.ExpressionIncomplete || parsed.Expression != nil || !containsString(warnings, partitionExpressionNote) {
				t.Fatalf("ExtractConditions expression=%+v incomplete=%t warnings=%v errors=%v", parsed.Expression, parsed.ExpressionIncomplete, parsed.Warnings, parsed.Errors)
			}
			if parsed.Dataflow != nil && parsed.Dataflow.Complete && !strings.HasPrefix(query, "let ") || len(parsed.Aggregations) != 0 {
				t.Fatalf("partition dataflow or aggregation was unexpectedly synthesized: dataflow=%+v aggregations=%+v", parsed.Dataflow, parsed.Aggregations)
			}
			var partitionStage bool
			if parsed.Dataflow != nil {
				for _, stage := range parsed.Dataflow.Stages {
					if stage.Command == "partition" {
						partitionStage = stage.Effect == "opaque"
					}
				}
			}
			if parsed.Dataflow != nil && !strings.HasPrefix(query, "let ") && !partitionStage {
				t.Fatalf("partition stage did not remain opaque: %+v", parsed.Dataflow.Stages)
			}
			semantic := AnalyzeQuery(query)
			warnings = semantic.Warnings
			if strings.HasPrefix(query, "let A =") {
				warnings = legacyScopedWarnings(t, semantic, "A")
			}
			if !semantic.ExpressionIncomplete || semantic.Expression != nil || !containsString(warnings, partitionExpressionNote) {
				t.Fatalf("AnalyzeQuery expression=%+v incomplete=%t warnings=%v errors=%v", semantic.Expression, semantic.ExpressionIncomplete, semantic.Warnings, semantic.Errors)
			}
			data, err := json.Marshal(semantic)
			if err != nil || !strings.Contains(string(data), "\"expression_incomplete\":true") {
				t.Fatalf("semantic JSON = %s, err=%v", data, err)
			}
			data, err = json.Marshal(parsed)
			if err != nil || !strings.Contains(string(data), "\"expression_incomplete\":true") {
				t.Fatalf("parse JSON = %s, err=%v", data, err)
			}
		})
	}
}

func TestPartitionExpressionCompletenessControls(t *testing.T) {
	for _, query := range []string{
		"T | partition by K (summarize count())",
		"T | partition by K (project K) | where \"where\" == \"search\"",
		"T | partition by K (extend Note = \"where X == 1\" /* | search foo */)",
		"T | partition by K (project ['where'])",
		"T | partition by K (summarize count() by K) | where X == 1",
		"let Unused = T | partition by K (where X == 1); Events | where Z == 3",
	} {
		parsed := ExtractConditions(query)
		semantic := AnalyzeQuery(query)
		if parsed.ExpressionIncomplete || semantic.ExpressionIncomplete || containsString(parsed.Warnings, partitionExpressionNote) || containsString(semantic.Warnings, partitionExpressionNote) {
			t.Errorf("query %q parsed incomplete=%t expression=%+v warnings=%v; semantic incomplete=%t expression=%+v warnings=%v", query, parsed.ExpressionIncomplete, parsed.Expression, parsed.Warnings, semantic.ExpressionIncomplete, semantic.Expression, semantic.Warnings)
		}
	}
	braced := "T | partition hint.strategy=legacy by K {U | where X == 1}"
	if got := ExtractConditions(braced); containsString(got.Warnings, partitionExpressionNote) {
		t.Fatalf("explicit-source braces were treated as a parenthesized partition body: %v", got.Warnings)
	}
}

func TestPartitionScopedFilterPreservesOnlyVisibleRootPredicates(t *testing.T) {
	query := "T | where Pre == 1 | partition by K (where Inner == 2) | where Post == 3"
	parsed := ExtractConditions(query)
	fields := conditionFields(parsed.Conditions)
	if !parsed.ExpressionIncomplete || parsed.Expression != nil || !containsString(fields, "Pre") || !containsString(fields, "Post") || containsString(fields, "Inner") {
		t.Fatalf("conditions=%q expression=%+v incomplete=%t warnings=%v", fields, parsed.Expression, parsed.ExpressionIncomplete, parsed.Warnings)
	}
	if len(parsed.ExpressionFragments) == 0 {
		t.Fatalf("visible root filters were not retained as fragments: %+v", parsed)
	}
}

func TestPartitionExpressionIncompleteHonorsBudgetAndCancellation(t *testing.T) {
	query := "T | partition hint.strategy=native by K (where X == 1)"
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	canceled := ExtractConditionsContext(ctx, query)
	if len(canceled.Errors) == 0 || canceled.ExpressionIncomplete {
		t.Fatalf("canceled extraction = %+v", canceled)
	}
	if got := AnalyzeQueryContext(ctx, query); len(got.Errors) == 0 || got.ExpressionIncomplete {
		t.Fatalf("canceled semantic analysis = %+v", got)
	}
	limits := defaultParseLimits()
	limits.maxWork = 1
	budgeted := extractConditionsContext(context.Background(), query, limits)
	if !containsString(budgeted.Errors, "parser limit exceeded: work budget") || budgeted.ExpressionIncomplete {
		t.Fatalf("budgeted extraction = %+v", budgeted)
	}
	if got := analyzeQueryContext(context.Background(), query, limits); !containsString(got.Errors, "parser limit exceeded: work budget") || got.ExpressionIncomplete {
		t.Fatalf("budgeted semantic analysis = %+v", got)
	}
}
