package kql

import (
	"context"
	"reflect"
	"testing"
)

// A source inventory names physical tables, not ordered `as` bindings.
// Parentheses don't introduce binding scopes; function bodies do.
func TestSourceInventoryOrderedAsBindings(t *testing.T) {
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{`T | as U | where X in ((U | project X))`, []string{"T"}},
		{`T | as hint.materialized=true U | join (U) on X`, []string{"T"}},
		{`T | where X in ((U | project X)) | as U`, []string{"T", "U"}},
		{`U | as U | join (U) on X`, []string{"U"}},
		{`T | join (V | as U) on X | where X in ((U | project X))`, []string{"T", "V"}},
		{`union (T | as U), (U | project X)`, []string{"T"}},
		{`union (U | project X), (T | as U)`, []string{"U", "T"}},
		{`let F=(){V | as U}; T | join (U) on X`, []string{"T", "U"}},
		{`T | as U | join (u) on X`, []string{"T", "u"}},
		{`T | as U | join (database("D").U) on X`, []string{"T", "U"}},
		{`T | as U | join (table("U")) on X`, []string{"T", "U"}},
	} {
		t.Run(tc.query, func(t *testing.T) { assertShortSourceAPIs(t, tc.query, tc.want) })
	}
}

func TestSourceInventoryRequiresCompleteTabularOperand(t *testing.T) {
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{`T | where X has_any (database("D").B == "x")`, []string{"T"}},
		{`T | where X has_any (database("D").B + "suffix")`, []string{"T"}},
		{`T | where X has_any (table("B") == "x")`, []string{"T"}},
		{`T | where X has_any (database("D").B)`, []string{"T", "B"}},
		{`T | where X has_any (table("B")[0])`, []string{"T", "B"}},
		{`T | where X has_any ((database("D").B | project X))`, []string{"T", "B"}},
		{`T | where X in ((U | project X))`, []string{"T", "U"}},
		{`T | where X in (((U | where Y==1) | project X))`, []string{"T", "U"}},
		{`T | where X in ((datatable(X:string)["a"] | union B))`, []string{"T", "B"}},
		{`T | where X has_any (cluster("C").database("D").table("B"))`, []string{"T", "B"}},
	} {
		t.Run(tc.query, func(t *testing.T) { assertShortSourceAPIs(t, tc.query, tc.want) })
	}
}

func TestSourceInventoryAliasTokenRolesAndScopes(t *testing.T) {
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{`T | as U; U | where X==1`, []string{"T"}},
		{`T | as ['源 U'] | join (['源 U']) on X`, []string{"T"}},
		{`T | as /* trivia */ hint.materialized = false /* trivia */ U | join (U) on X`, []string{"T"}},
		{`T | where X==" | as U " | join (U) on X`, []string{"T", "U"}},
		{`T /* | as U */ | join (U) on X`, []string{"T", "U"}},
		{`let F=(){V | as U}; T | join (U) on X`, []string{"T", "U"}},
	} {
		// Some spellings retain existing grammar diagnostics; inventory still
		// follows authenticated authored source roles, independently of recovery.
		for _, got := range [][]string{ExtractConditions(tc.query).DataSources, AnalyzeQuery(tc.query).DataSources} {
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%s: sources=%v want=%v", tc.query, got, tc.want)
			}
		}
	}
}

func TestSourceInventoryAliasBudgetAndCancellation(t *testing.T) {
	query := `T | as U | where X in ((U | project X))`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	limits := defaultParseLimits()
	limits.maxWork = 1
	for _, got := range []*ParseResult{ExtractConditionsContext(ctx, query), extractConditionsContext(context.Background(), query, limits)} {
		if len(got.Errors) == 0 || len(got.DataSources) != 0 || len(got.DataSourcePatterns) != 0 {
			t.Fatalf("resource failure returned source certainty: %+v", got)
		}
	}
	limits = defaultParseLimits()
	limits.maxMetadataItems = 1
	budget, stop := newParseBudget(context.Background(), limits)
	defer stop()
	metadataQuery := `T | as U | as V | union U,V`
	tokens := searchTokens(metadataQuery, nil)
	func() { defer requireBudgetAbort(t, "metadata"); sourceAliasBindings(metadataQuery, tokens, budget) }()
}

func TestSourceInventoryMaterializedHintBooleanSpellings(t *testing.T) {
	for _, literal := range []string{"true", "false", "True", "False", "TRUE", "FALSE"} {
		for _, hint := range []string{"hint.materialized=" + literal + " U", "hint.materialized /* c */ =\n" + literal + " /* c */ U"} {
			query := "T | as " + hint + " | join (U) on X"
			t.Run(hint, func(t *testing.T) {
				for api, r := range namedPredicateParseAPIs(query) {
					if !reflect.DeepEqual(r.DataSources, []string{"T"}) {
						t.Errorf("%s sources=%v", api, r.DataSources)
					}
				}
				for api, r := range namedPredicateSemanticAPIs(query) {
					if !reflect.DeepEqual(r.DataSources, []string{"T"}) {
						t.Errorf("%s sources=%v", api, r.DataSources)
					}
				}
			})
		}
	}
}

// Run directly on the full lexer stream as well as the public API's bounded
// preflight stream; do not broaden boolean or hint spelling through recovery.
func TestSourceInventoryMaterializedHintFullLexer(t *testing.T) {
	for _, hint := range []string{
		"hint.materialized=true", "hint.materialized=False", "hint.materialized=TRUE",
		"hint./* c */materialized /* c */ = // c\n FALSE",
	} {
		query := "T | as " + hint + " ['源 U'] | join (['源 U']) on X"
		bindings := sourceAliasBindings(query, searchTokens(query, nil), nil)
		if len(bindings) != 1 || bindings[0].name != "源 U" {
			t.Errorf("%s: %+v", hint, bindings)
		}
	}
	for _, hint := range []string{
		"hint.materialized=tRuE", "hint.materialized=fAlSe", "hint.materialized=TRUEvalue",
		"hint.materialized=FALSE1", "hint.materialized=1", "hint.materialized='true'",
		"Hint.materialized=true", "hint.Materialized=true", "hint.materializedx=true",
		"hint.materialized==true", "hint.materialized=", "hint.materialized=true false",
	} {
		query := "T | as " + hint + " U | join (U) on X"
		if bindings := sourceAliasBindings(query, searchTokens(query, nil), nil); len(bindings) != 0 {
			t.Errorf("%s: %+v", hint, bindings)
		}
		for api, r := range namedPredicateParseAPIs(query) {
			if !reflect.DeepEqual(r.DataSources, []string{"T", "U"}) {
				t.Errorf("%s %s: sources=%v", api, hint, r.DataSources)
			}
		}
	}
}
