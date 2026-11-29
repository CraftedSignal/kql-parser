package kql

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestLeadingBlockCommentsBeforeRootUnionKeepAuthoredSource(t *testing.T) {
	tests := []struct {
		name  string
		query string
	}{
		{"bare union", "union T"},
		{"documented line comment", "// c\nunion T"},
		{"one block comment", "/* c */\nunion T"},
		{"multiple block comments", "/* first */ /* second */\nunion T"},
		{"block comments before root union operators", "/* c */\nunion T | where X == 1"},
		{"block comments before let", "/* first */\nlet note = \"/* literal */\";\n/* second */\nunion T"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			parsed := ExtractConditions(tc.query)
			if len(parsed.Errors) != 0 || parsed.Dataflow == nil {
				t.Fatalf("ExtractConditions errors=%v dataflow=%#v", parsed.Errors, parsed.Dataflow)
			}
			if !reflect.DeepEqual(parsed.DataSources, []string{"T"}) {
				t.Fatalf("ExtractConditions sources=%q", parsed.DataSources)
			}
			if got := ExtractConditionsContext(context.Background(), tc.query); len(got.Errors) != 0 || !reflect.DeepEqual(got.DataSources, []string{"T"}) {
				t.Fatalf("ExtractConditionsContext errors=%v sources=%q", got.Errors, got.DataSources)
			}

			semantic := AnalyzeQuery(tc.query)
			if len(semantic.Errors) != 0 || semantic.Dataflow == nil {
				t.Fatalf("AnalyzeQuery errors=%v dataflow=%#v", semantic.Errors, semantic.Dataflow)
			}
			if !reflect.DeepEqual(semantic.DataSources, []string{"T"}) {
				t.Fatalf("AnalyzeQuery sources=%q", semantic.DataSources)
			}
			if got := AnalyzeQueryContext(context.Background(), tc.query); len(got.Errors) != 0 || !reflect.DeepEqual(got.DataSources, []string{"T"}) {
				t.Fatalf("AnalyzeQueryContext errors=%v sources=%q", got.Errors, got.DataSources)
			}
			if errors := Validate(tc.query); len(errors) != 0 {
				t.Fatalf("Validate errors=%v", errors)
			}

			for name, model := range map[string]any{"parse": parsed, "semantic": semantic} {
				raw, err := json.Marshal(model)
				if err != nil {
					t.Fatalf("marshal %s: %v", name, err)
				}
				if name == "parse" {
					var restored ParseResult
					if err := json.Unmarshal(raw, &restored); err != nil || !reflect.DeepEqual(restored.DataSources, []string{"T"}) {
						t.Fatalf("parse JSON restore sources=%q err=%v", restored.DataSources, err)
					}
				} else {
					var restored SemanticQuery
					if err := json.Unmarshal(raw, &restored); err != nil || !reflect.DeepEqual(restored.DataSources, []string{"T"}) {
						t.Fatalf("semantic JSON restore sources=%q err=%v", restored.DataSources, err)
					}
				}
			}
		})
	}
}

func TestLeadingUnterminatedBlockCommentBeforeRootUnionRemainsMalformed(t *testing.T) {
	query := "/* c\nunion T"
	if got := AnalyzeQuery(query); len(got.Errors) == 0 {
		t.Fatalf("AnalyzeQuery accepted malformed comment: %#v", got)
	}
}

func TestBlockCommentsDoNotContributeRootUnionSources(t *testing.T) {
	for _, query := range []string{
		"/* GhostTable | union Phantom */ union T | where X == 1",
		"/* GhostTable | union Phantom */ let n = 1; union T | where X == 1",
		"union /* GhostTable | union Phantom */ T | where X == 1",
		"// GhostTable | union Phantom\nunion T | where X == 1",
		`union T | extend note = "GhostTable | union Phantom" | where X == 1`,
	} {
		t.Run(query, func(t *testing.T) {
			for name, sources := range map[string][]string{
				"extract": ExtractConditions(query).DataSources,
				"analyze": AnalyzeQuery(query).DataSources,
			} {
				if !reflect.DeepEqual(sources, []string{"T"}) {
					t.Errorf("%s sources=%q, want only authored table T", name, sources)
				}
			}
		})
	}
}

func TestRootUnionLongBlockCommentsStayWithinWorkBudget(t *testing.T) {
	for _, size := range []int{35_000, 40_000} {
		comment := "/*" + strings.Repeat("c", size) + "*/"
		for i, query := range []string{
			"union T " + comment + " | where X == 1",
			"union T | where X == 1 " + comment,
		} {
			t.Run(fmt.Sprintf("size_%d/case_%d", size, i), func(t *testing.T) {
				for name, result := range map[string]*ParseResult{
					"extract": ExtractConditions(query),
					"context": ExtractConditionsContext(context.Background(), query),
				} {
					if len(result.Errors) != 0 || !reflect.DeepEqual(result.DataSources, []string{"T"}) {
						t.Errorf("%s errors=%v sources=%q", name, result.Errors, result.DataSources)
					}
				}
				for name, result := range map[string]*SemanticQuery{
					"analyze": AnalyzeQuery(query),
					"context": AnalyzeQueryContext(context.Background(), query),
				} {
					if len(result.Errors) != 0 || !reflect.DeepEqual(result.DataSources, []string{"T"}) {
						t.Errorf("%s errors=%v sources=%q", name, result.Errors, result.DataSources)
					}
				}
			})
		}
	}

	query := "union T /*" + strings.Repeat("c", 40_000) + "*/ | where X == 1"
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if got := AnalyzeQueryContext(canceled, query); len(got.Errors) == 0 || got.Dataflow != nil {
		t.Fatalf("canceled analysis returned partial source data: %#v", got)
	}

	limits := defaultParseLimits()
	limits.maxWork = 100
	if got := extractConditionsContext(context.Background(), query, limits); len(got.Errors) == 0 || !strings.Contains(got.Errors[0], "work budget") || got.Dataflow != nil {
		t.Fatalf("small work budget returned source data: %#v", got)
	}
}
