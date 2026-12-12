package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// filter is a documented where alias; parse-where also removes rows. Neither
// scoped operation can be omitted from an allegedly complete root predicate.
// https://learn.microsoft.com/en-us/kusto/query/where-operator
// https://learn.microsoft.com/en-us/kusto/query/parse-where-operator
func TestPartitionAdditionalRowFiltersWithholdRootExpression(t *testing.T) {
	for _, query := range []string{
		`T | where A == 1 | partition by K (filter X == 1)`,
		`T | where A == 1 | partition hint.strategy=native by K (parse-where S with "id=" X:int)`,
		"T | where A == 1 | partition by K (/* before */ filter /* predicate */ X == 1)",
		`T | where A == 1 | partition by K ((filter X == 1))`,
		`T | where A == 1 | partition by K (partition by Q (filter X == 1))`,
		`T | where A == 1 | partition by K (project S | parse-where S with "id=" X:int)`,
		`T | where A == 1 | partition hint.strategy=native by K (mv-apply V to typeof(long) on (filter V > 1))`,
		`T | where A == 1 | partition hint.strategy=native by K (mv-apply V to typeof(long) on (parse-where V with "id=" X:int))`,
		`let P = T | partition by K (filter X == 1); P | where A == 1`,
		`let P = T | partition by K (parse-where S with "id=" X:int); P | where A == 1`,
	} {
		t.Run(query, func(t *testing.T) {
			for api, result := range map[string]any{"extract": ExtractConditions(query), "analyze": AnalyzeQuery(query)} {
				data, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				var got struct {
					Expression json.RawMessage `json:"expression"`
					Incomplete bool            `json:"expression_incomplete"`
					Conditions []Condition     `json:"conditions"`
					Errors     []string        `json:"errors"`
					Warnings   []string        `json:"warnings"`
					Dataflow   *QueryDataflow  `json:"dataflow"`
				}
				if err := json.Unmarshal(data, &got); err != nil {
					t.Fatal(err)
				}
				if len(got.Errors) != 0 || !got.Incomplete || (len(got.Expression) > 0 && string(got.Expression) != "null") {
					t.Fatalf("%s unsafe expression: %s", api, data)
				}
				fields := conditionFields(got.Conditions)
				if !containsString(fields, "A") || containsString(fields, "X") || containsString(fields, "V") {
					t.Errorf("%s scoped filters leaked/lost root: %v", api, fields)
				}
				warnings := got.Warnings
				if strings.HasPrefix(query, "let P =") {
					warnings = legacyScopedWarnings(t, result, "P")
					body := legacyOwnedBody(t, result, "P")
					if body.Dataflow == nil || body.Dataflow.Complete || len(body.Dataflow.Stages) != 1 || body.Dataflow.Stages[0].Command != "partition" || body.Dataflow.Stages[0].Effect != "opaque" {
						t.Fatalf("partition body ownership lost: %+v", body)
					}
				}
				if !containsString(warnings, partitionExpressionNote) {
					t.Errorf("%s missing scope warning: %v", api, got.Warnings)
				}
				if !strings.HasPrefix(query, "let ") {
					if got.Dataflow == nil || got.Dataflow.Complete {
						t.Fatalf("%s missing opaque dataflow: %s", api, data)
					}
					found := false
					for _, stage := range got.Dataflow.Stages {
						if stage.Command == "partition" {
							found = true
							if stage.Effect != "opaque" || stage.Source == "" || !strings.Contains(query, stage.Source) {
								t.Errorf("%s lost authored partition: %+v", api, stage)
							}
						}
					}
					if !found {
						t.Errorf("%s missing partition stage: %s", api, data)
					}
				}
			}
		})
	}
}

func TestPartitionRowFilterNamesAreContextual(t *testing.T) {
	for _, body := range []string{
		`parse S with "id=" X:int`, `project filter`, `project ['filter']`, `project ['parse-where']`,
		`extend filter=1`, `extend N=iff(true, filter, 0)`,
		`extend N="filter X == 1 | parse-where S with id"`,
		"project K /* | filter X == 1 | parse-where S with id */", "project K // filter X == 1\n",
	} {
		query := `T | where A == 1 | partition by K (` + body + `)`
		parsed, semantic := ExtractConditions(query), AnalyzeQuery(query)
		if len(parsed.Errors) != 0 || len(semantic.Errors) != 0 || parsed.ExpressionIncomplete || semantic.ExpressionIncomplete || parsed.Expression == nil || semantic.Expression == nil {
			t.Errorf("nonfilter body %q: parsed=%+v semantic=%+v", body, parsed, semantic)
		}
	}
	unused := `let P = T | partition by K (filter X == 1); U | where A == 1`
	if r := ExtractConditions(unused); r.ExpressionIncomplete || r.Expression == nil {
		t.Errorf("unused let leaked: %+v", r)
	}
	if r := AnalyzeQuery(unused); r.ExpressionIncomplete || r.Expression == nil {
		t.Errorf("semantic unused let leaked: %+v", r)
	}
}

func TestPartitionAdditionalFiltersHonorLimits(t *testing.T) {
	for _, body := range []string{`filter X == 1`, `parse-where S with "id=" X:int`} {
		query := `T | where A == 1 | partition by K (` + body + `)`
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if r := ExtractConditionsContext(ctx, query); len(r.Errors) == 0 || r.ExpressionIncomplete {
			t.Errorf("canceled extraction: %+v", r)
		}
		if r := AnalyzeQueryContext(ctx, query); len(r.Errors) == 0 || r.ExpressionIncomplete {
			t.Errorf("canceled analysis: %+v", r)
		}
		limits := defaultParseLimits()
		limits.maxWork = 1
		if r := extractConditionsContext(context.Background(), query, limits); !strings.Contains(strings.Join(r.Errors, " "), "work budget") || r.ExpressionIncomplete {
			t.Errorf("work limit: %+v", r)
		}
		if r := analyzeQueryContext(context.Background(), query, limits); !strings.Contains(strings.Join(r.Errors, " "), "work budget") || r.ExpressionIncomplete {
			t.Errorf("semantic work limit: %+v", r)
		}
	}
}

func TestPartitionExistingScopedFiltersRemainLocal(t *testing.T) {
	for _, body := range []string{`where X == 1 | filter Y == 2`, `where X == 1 | parse-where S with "id=" Y:int`} {
		query := `T | where A == 1 | partition by K (` + body + `)`
		r := ExtractConditions(query)
		if len(r.Errors) != 0 || !r.ExpressionIncomplete || r.Expression != nil || len(r.PartitionPredicateScopes) != 1 {
			t.Fatalf("existing scope lost: %+v", r)
		}
		scope := r.PartitionPredicateScopes[0]
		if strings.Contains(body, "| filter") && (scope.ExpressionIncomplete || !containsString(conditionFields(scope.Conditions), "X") || !containsString(conditionFields(scope.Conditions), "Y")) {
			t.Errorf("filter scope changed: %+v", scope)
		}
		if strings.Contains(body, "| parse-where") && !scope.ExpressionIncomplete {
			t.Errorf("parse-where scope falsely complete: %+v", scope)
		}
	}
}
