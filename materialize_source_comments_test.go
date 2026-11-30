package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

func TestMaterializeCommentTriviaSourceInventory(t *testing.T) {
	cases := []struct {
		name    string
		query   string
		sources []string
	}{
		{
			name:    "leading call with line comment",
			query:   "materialize // explain the cached input\n (SourceA)",
			sources: []string{"SourceA"},
		},
		{
			name:    "let call with line comment",
			query:   "let rows = materialize // explain the cached input\n (SourceA); rows | where X == 1",
			sources: []string{"SourceA"},
		},
		{
			name:    "let call with repeated line comments",
			query:   "let rows = materialize // first union Phantom\n // second | union Ghost\n (SourceA); rows | where X == 1",
			sources: []string{"SourceA"},
		},
		{
			name:    "let call with blank and comment-only lines",
			query:   "let rows = materialize // first\n\n // second\n\n (SourceA); rows | where X == 1",
			sources: []string{"SourceA"},
		},
		{
			name:    "let block comment trivia extension",
			query:   `let rows = materialize /* explanation */ (SourceA); rows | where X == 1`,
			sources: []string{"SourceA"},
		},
		{
			name:    "let call with repeated block comments and blank lines",
			query:   "let rows = materialize /* first | union Phantom */\n\n /* second TGhost */\n (SourceA); rows | where X == 1",
			sources: []string{"SourceA"},
		},
		{
			name:    "let call with mixed line and block comments",
			query:   "let rows = materialize /* first */\n // second union Phantom\n\n /* third | union Ghost */\n (SourceA); rows | where X == 1",
			sources: []string{"SourceA"},
		},
		{
			name:    "nested materialize calls with line comments",
			query:   "let rows = materialize // outer\n (materialize // inner\n (SourceA)); rows | where X == 1",
			sources: []string{"SourceA"},
		},
		{
			name:    "quoted let and source with line comment",
			query:   "let ['cached rows'] = materialize // quoted\n (['Source A']); ['cached rows'] | where X == 1",
			sources: []string{"Source A"},
		},
		{
			name:    "comment and string text are not sources",
			query:   `Logs /* materialize (Ghost) */ | where Message == "materialize // note (Phantom)"`,
			sources: []string{"Logs"},
		},
		{
			name:    "line comment and string text are not sources",
			query:   "Logs // materialize (Ghost)\n | where Message == \"materialize (Phantom)\"",
			sources: []string{"Logs"},
		},
		{
			name:    "case-sensitive non-keyword table identifier",
			query:   `Materialize | where X == 1`,
			sources: []string{"Materialize"},
		},
		{
			name:    "quoted keyword table identifier",
			query:   `['materialize'] | where X == 1`,
			sources: []string{"materialize"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for name, result := range map[string]any{
				"ExtractConditions":        ExtractConditions(tc.query),
				"ExtractConditionsContext": ExtractConditionsContext(context.Background(), tc.query),
				"AnalyzeQuery":             AnalyzeQuery(tc.query),
				"AnalyzeQueryContext":      AnalyzeQueryContext(context.Background(), tc.query),
			} {
				encoded, err := json.Marshal(result)
				if err != nil {
					t.Fatalf("%s marshal: %v", name, err)
				}
				var got struct {
					DataSources []string `json:"data_sources"`
					Errors      []string `json:"errors"`
				}
				if err := json.Unmarshal(encoded, &got); err != nil {
					t.Fatalf("%s unmarshal: %v", name, err)
				}
				if len(got.Errors) != 0 || !reflect.DeepEqual(got.DataSources, tc.sources) {
					t.Errorf("%s data sources=%q errors=%q, want %q", name, got.DataSources, got.Errors, tc.sources)
				}
			}
		})
	}
}

func TestMaterializeCommentTriviaInventoryHonorsBudgetAndCancellation(t *testing.T) {
	query := "let rows = materialize // explain the cached input\n (SourceA); rows | where X == 1"
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	extracted := ExtractConditionsContext(ctx, query)
	if len(extracted.Errors) == 0 || len(extracted.DataSources) != 0 {
		t.Fatalf("ExtractConditionsContext returned source certainty after cancellation: %+v", extracted)
	}
	canceledSemantic := AnalyzeQueryContext(ctx, query)
	if len(canceledSemantic.Errors) == 0 || len(canceledSemantic.DataSources) != 0 {
		t.Fatalf("AnalyzeQueryContext returned source certainty after cancellation: %+v", canceledSemantic)
	}
	limits := defaultParseLimits()
	limits.maxWork = 32
	limited := extractConditionsContext(context.Background(), query, limits)
	if !containsString(limited.Errors, "parser limit exceeded: work budget") || len(limited.DataSources) != 0 {
		t.Fatalf("work-limited extraction returned source certainty: %+v", limited)
	}
	semantic := analyzeQueryContext(context.Background(), query, limits)
	if !containsString(semantic.Errors, "parser limit exceeded: work budget") || len(semantic.DataSources) != 0 {
		t.Fatalf("work-limited analysis returned source certainty: %+v", semantic)
	}
}
