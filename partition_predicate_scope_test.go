package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestPartitionPredicatesAreRetainedInTheirStageScope(t *testing.T) {
	query := "T | where Pre == 1 | partition hint.strategy=native by K (where X == 1 or not (Y == 2) | summarize count()) | where Post == 3"
	parsed := ExtractConditions(query)
	if len(parsed.Errors) != 0 || !parsed.ExpressionIncomplete || parsed.Expression != nil {
		t.Fatalf("root extraction errors=%v incomplete=%t expression=%+v", parsed.Errors, parsed.ExpressionIncomplete, parsed.Expression)
	}
	if got := conditionFields(parsed.Conditions); !reflect.DeepEqual(got, []string{"Pre", "Post"}) {
		t.Fatalf("root conditions=%q; partition-local predicates must not leak", got)
	}
	if parsed.Dataflow == nil || parsed.Dataflow.Complete {
		t.Fatalf("partition should keep dataflow opaque: %+v", parsed.Dataflow)
	}
	var stage *DataflowStage
	for i := range parsed.Dataflow.Stages {
		if parsed.Dataflow.Stages[i].Command == "partition" {
			stage = &parsed.Dataflow.Stages[i]
		}
	}
	if stage == nil || stage.Effect != "opaque" {
		t.Fatalf("partition stage = %+v", stage)
	}
	if len(parsed.PartitionPredicateScopes) != 1 {
		t.Fatalf("partition predicate scopes = %+v", parsed.PartitionPredicateScopes)
	}
	scope := parsed.PartitionPredicateScopes[0]
	if scope.StageID != stage.ID || !reflect.DeepEqual(conditionFields(scope.Conditions), []string{"X", "Y"}) || scope.Expression == nil || scope.ExpressionIncomplete {
		t.Fatalf("partition scope = %+v", scope)
	}
	if !scope.Conditions[1].Negated || scope.Expression.Operator != BooleanOr {
		t.Fatalf("partition scope lost Boolean structure: conditions=%+v expression=%+v", scope.Conditions, scope.Expression)
	}
	if scope.SourceSpan.EndByte <= scope.SourceSpan.StartByte || scope.BodySpan.EndByte <= scope.BodySpan.StartByte || query[scope.SourceSpan.StartByte:scope.SourceSpan.EndByte] != stage.Source {
		t.Fatalf("partition authored spans do not match the parent stage: scope=%+v stage=%+v", scope, stage)
	}
	if !strings.Contains(query[scope.BodySpan.StartByte:scope.BodySpan.EndByte], "where X == 1") {
		t.Fatalf("body span does not identify the authored body: %q", query[scope.BodySpan.StartByte:scope.BodySpan.EndByte])
	}
	if len(scope.Pipelines) != 1 || scope.Pipelines[0].Source != "" {
		t.Fatalf("local pipeline must hide the synthetic parser source: %+v", scope.Pipelines)
	}
	for _, condition := range scope.Conditions {
		if condition.StageID != "" || condition.InputScopeID != "" || condition.FieldBinding != nil {
			t.Fatalf("child field provenance leaked into public scope: %+v", condition)
		}
	}

	semantic := AnalyzeQuery(query)
	if len(semantic.PartitionPredicateScopes) != 1 || semantic.PartitionPredicateScopes[0].StageID != scope.StageID || semantic.PartitionPredicateScopes[0].Expression == nil {
		t.Fatalf("semantic partition scopes = %+v", semantic.PartitionPredicateScopes)
	}
	parsedJSON, err := json.Marshal(parsed)
	if err != nil || !strings.Contains(string(parsedJSON), `"partition_predicate_scopes"`) || strings.Contains(string(parsedJSON), `__kql_partition_scope_source__`) {
		t.Fatalf("parse JSON leaked/missed scope: %s err=%v", parsedJSON, err)
	}
	semanticJSON, err := json.Marshal(semantic)
	if err != nil || !strings.Contains(string(semanticJSON), `"partition_predicate_scopes"`) || strings.Contains(string(semanticJSON), `__kql_partition_scope_source__`) {
		t.Fatalf("semantic JSON leaked/missed scope: %s err=%v", semanticJSON, err)
	}
}

func TestPartitionPredicateScopesKeepLocalOrderAndDistinctStages(t *testing.T) {
	queries := []struct {
		name  string
		query string
		want  []string
	}{
		{name: "filters around summarize", query: "T | partition by K (where A == 1 | summarize count() | where count_ > 2)", want: []string{"A", "count_"}},
		{name: "search body", query: "T | partition by K (search \"needle\")", want: []string{}},
		{name: "unicode and comments", query: "T | partition by K (// before\n where X == \"é\" /* after */)", want: []string{"X"}},
	}
	for _, tt := range queries {
		t.Run(tt.name, func(t *testing.T) {
			parsed := ExtractConditions(tt.query)
			if len(parsed.Errors) != 0 || len(parsed.PartitionPredicateScopes) != 1 {
				t.Fatalf("scopes=%+v errors=%v", parsed.PartitionPredicateScopes, parsed.Errors)
			}
			scope := parsed.PartitionPredicateScopes[0]
			if got := conditionFields(scope.Conditions); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("local fields=%q want=%q scope=%+v", got, tt.want, scope)
			}
			if tt.name == "search body" && (!scope.ExpressionIncomplete || len(scope.Warnings) == 0) {
				t.Fatalf("partially represented search must be explicitly incomplete: %+v", scope)
			}
			if tt.name == "filters around summarize" && (scope.Conditions[0].PipeStage >= scope.Conditions[1].PipeStage || len(scope.Pipelines) != 1) {
				t.Fatalf("local filter ordering was lost: %+v", scope)
			}
			if tt.name == "unicode and comments" && tt.query[scope.BodySpan.StartByte:scope.BodySpan.EndByte] != "// before\n where X == \"é\" /* after */" {
				t.Fatalf("unicode body span = %q", tt.query[scope.BodySpan.StartByte:scope.BodySpan.EndByte])
			}
		})
	}

	query := "T | partition by K (where X == 1) | partition by Q (where X == 1)"
	parsed := ExtractConditions(query)
	if len(parsed.PartitionPredicateScopes) != 2 {
		t.Fatalf("same predicates in separate scopes were merged: %+v", parsed.PartitionPredicateScopes)
	}
	left, right := parsed.PartitionPredicateScopes[0], parsed.PartitionPredicateScopes[1]
	if left.StageID == right.StageID || conditionFields(left.Conditions)[0] != conditionFields(right.Conditions)[0] || left.SourceSpan == right.SourceSpan {
		t.Fatalf("partition scopes do not retain distinct ownership: %+v", parsed.PartitionPredicateScopes)
	}
}

func TestPartitionPredicateScopeSkipsUnsupportedAndUnusedBodies(t *testing.T) {
	for _, query := range []string{
		"T | partition by K (summarize count())",
		"T | partition by K (where X == 1",
		"T | partition by K (union (T | where X == 1), U)",
		"T | partition by K ((T | where X == 1))",
		"let A = T | partition by K (where X == 1); Events",
		"let A = T | partition by K (where X == 1); A",
	} {
		parsed := ExtractConditions(query)
		semantic := AnalyzeQuery(query)
		if len(parsed.PartitionPredicateScopes) != 0 || len(semantic.PartitionPredicateScopes) != 0 {
			t.Errorf("unsupported or unused body produced candidates for %q: parsed=%+v semantic=%+v", query, parsed.PartitionPredicateScopes, semantic.PartitionPredicateScopes)
		}
	}
}

func TestPartitionPredicateScopeHonorsSharedBudgetAndCancellation(t *testing.T) {
	query := "T | partition by K (where X == 1)"
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := ExtractConditionsContext(ctx, query); len(got.Errors) == 0 || len(got.PartitionPredicateScopes) != 0 {
		t.Fatalf("canceled extraction = %+v", got)
	}
	if got := AnalyzeQueryContext(ctx, query); len(got.Errors) == 0 || len(got.PartitionPredicateScopes) != 0 {
		t.Fatalf("canceled analysis = %+v", got)
	}
	limits := defaultParseLimits()
	limits.maxWork = 800
	if got := extractConditionsContext(context.Background(), query, limits); !containsString(got.Errors, "parser limit exceeded: work budget") || len(got.PartitionPredicateScopes) != 0 {
		t.Fatalf("budgeted extraction = %+v", got)
	}
	if got := analyzeQueryContext(context.Background(), query, limits); !containsString(got.Errors, "parser limit exceeded: work budget") || len(got.PartitionPredicateScopes) != 0 {
		t.Fatalf("budgeted analysis = %+v", got)
	}
	limits = defaultParseLimits()
	limits.maxOutputItems = 1
	if got := extractConditionsContext(context.Background(), query, limits); len(got.Errors) == 0 || len(got.PartitionPredicateScopes) != 0 {
		t.Fatalf("output-capped extraction = %+v", got)
	}
	if got := analyzeQueryContext(context.Background(), query, limits); len(got.Errors) == 0 || len(got.PartitionPredicateScopes) != 0 {
		t.Fatalf("output-capped analysis = %+v", got)
	}
}
