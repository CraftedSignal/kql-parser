package kql

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

func TestUsedTabularUDFHasExplicitIncompleteDataflowDiagnostic(t *testing.T) {
	queries := map[string]string{
		"bare root":      `let F = () { T | where X == 1 }; F`,
		"empty call":     `let F = () { T | where X == 1 }; F()`,
		"union bare":     `let F = () { T | where X == 1 }; union F, Events`,
		"union call":     `let F = () { T | where X == 1 }; union (F()), Events`,
		"parameter call": `let F = (threshold:long) { T | where X >= threshold }; F(1)`,
	}
	for name, query := range queries {
		t.Run(name, func(t *testing.T) {
			parsed := ExtractConditions(query)
			parsedContext := ExtractConditionsContext(context.Background(), query)
			semantic := AnalyzeQuery(query)
			semanticContext := AnalyzeQueryContext(context.Background(), query)
			for api, got := range map[string]struct {
				errors  []string
				flow    *QueryDataflow
				sources []string
			}{
				"extract":         {parsed.Errors, parsed.Dataflow, parsed.DataSources},
				"extract context": {parsedContext.Errors, parsedContext.Dataflow, parsedContext.DataSources},
				"analyze":         {semantic.Errors, semantic.Dataflow, semantic.DataSources},
				"analyze context": {semanticContext.Errors, semanticContext.Dataflow, semanticContext.DataSources},
			} {
				if len(got.errors) == 0 || !strings.Contains(strings.Join(got.errors, " "), "tabular user-defined function") {
					t.Errorf("%s diagnostic = %q, want explicit tabular user-defined function diagnostic", api, got.errors)
				}
				if got.flow != nil {
					t.Errorf("%s returned dataflow for unsupported function source: %+v", api, got.flow)
				}
				if containsKQLTestString(got.sources, "F") {
					t.Errorf("%s treated the function name as a physical source: %q", api, got.sources)
				}
			}
		})
	}
}

func TestTabularUDFResolutionHonorsCaseAndShadowing(t *testing.T) {
	for name, query := range map[string]string{
		"case-sensitive different identifier":   `let F = () { HiddenTable | where Hidden == 1 }; f`,
		"later scalar binding shadows function": `let F = () { HiddenTable | where Hidden == 1 }; let F = (n:long) { n + 1 }; Events | where Count == F(1)`,
	} {
		t.Run(name, func(t *testing.T) {
			for api, errors := range map[string][]string{
				"extract": ExtractConditions(query).Errors,
				"analyze": AnalyzeQuery(query).Errors,
			} {
				if len(errors) != 0 {
					t.Errorf("%s errors = %q", api, errors)
				}
			}
		})
	}
}

func TestUnusedTabularUDFBodyDoesNotLeakIntoQueryResults(t *testing.T) {
	query := `let F = () { HiddenTable | where Hidden == 1 }; Events | where Visible == 2`
	parsed, semantic := ExtractConditions(query), AnalyzeQuery(query)
	if len(parsed.Errors) != 0 || parsed.Dataflow == nil || !parsed.Dataflow.Complete {
		t.Fatalf("extract result should describe only the selected query: %+v", parsed)
	}
	if len(semantic.Errors) != 0 || semantic.Dataflow == nil || !semantic.Dataflow.Complete {
		t.Fatalf("semantic result should describe only the selected query: %+v", semantic)
	}
	for api, got := range map[string]struct {
		conditions []Condition
		sources    []string
		pipelines  []Pipeline
	}{
		"extract": {parsed.Conditions, parsed.DataSources, parsed.Pipelines},
		"analyze": {semantic.Conditions, semantic.DataSources, semantic.Pipelines},
	} {
		for _, condition := range got.conditions {
			if condition.Field == "Hidden" {
				t.Errorf("%s leaked unused function predicate: %+v", api, condition)
			}
		}
		if !reflect.DeepEqual(got.sources, []string{"Events"}) {
			t.Errorf("%s data sources = %q, want only Events", api, got.sources)
		}
		if len(got.pipelines) != 1 || got.pipelines[0].Source != "Events" {
			t.Errorf("%s pipelines = %+v, want only Events", api, got.pipelines)
		}
	}
}

func TestScalarUDFCallsAreNotTabularSourceDiagnostics(t *testing.T) {
	query := `let Add = (n:long) { n + 1 }; Events | where Count == Add(1)`
	for api, errors := range map[string][]string{
		"extract": ExtractConditions(query).Errors,
		"analyze": AnalyzeQuery(query).Errors,
	} {
		if len(errors) != 0 {
			t.Errorf("%s errors = %q, scalar UDF call should remain supported", api, errors)
		}
	}
	if got := ExtractConditionsContext(context.Background(), query); len(got.Errors) != 0 {
		t.Errorf("context extraction errors = %q", got.Errors)
	}
	if got := AnalyzeQueryContext(context.Background(), query); len(got.Errors) != 0 {
		t.Errorf("context analysis errors = %q", got.Errors)
	}
}
