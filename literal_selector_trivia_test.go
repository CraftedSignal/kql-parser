package kql

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestLiteralSelectorTriviaWhere(t *testing.T) {
	for _, gap := range []string{" ", "\t", "\f", " /* gap */ ", " // gap\n "} {
		query := `T | where Bag` + gap + `["key"] == "x"`
		r := ExtractConditions(query)
		if len(r.Errors) > 0 || len(r.Conditions) != 1 || r.Conditions[0].Field != "Bag.key" || r.Expression == nil || r.Expression.Operator != BooleanCondition {
			t.Fatalf("gap %q: %#v errors=%v", gap, r.Conditions, r.Errors)
		}
	}
}

func TestLiteralSelectorTriviaSourceAndChains(t *testing.T) {
	for _, predicate := range []string{`tolower(Bag ["key"]) == "x"`, `parse_json(Value) ["key"] == "x"`, `Bag ["special key"] == "x"`} {
		r := ExtractConditions(`T | where ` + predicate)
		if len(r.Errors) > 0 || len(r.Conditions) != 0 || r.Expression == nil || r.Expression.Scalar == nil || r.Expression.Scalar.Text != predicate {
			t.Fatalf("scalar %s: %#v expression=%#v errors=%v", predicate, r.Conditions, r.Expression, r.Errors)
		}
	}
	for _, predicate := range []string{`Bag ["key"] ["other"] == "x"`, `Bag ["key"]["other"] == "x"`, `Bag["key"] ["other"] == "x"`} {
		r := ExtractConditions(`T | where ` + predicate)
		if len(r.Errors) > 0 || len(r.Conditions) != 1 || r.Conditions[0].Field != "Bag.key.other" {
			t.Fatalf("chain %s: %#v expression=%#v errors=%v", predicate, r.Conditions, r.Expression, r.Errors)
		}
	}
}

func TestLiteralSelectorTriviaAPIsAndSource(t *testing.T) {
	for _, selector := range []string{`["key"]`, `['key']`, `["\u006bey"]`} {
		authored := `Bag /* gap */ ` + selector
		query := `T | filter (User == ` + authored + ` or Other == "y")`
		r := ExtractConditions(query)
		if len(r.Errors) > 0 || len(r.Conditions) != 2 || r.Conditions[0].RHS == nil || r.Conditions[0].RHS.Value != "Bag.key" || r.Conditions[0].RHS.Source != authored || r.Expression == nil || r.Expression.Operator != BooleanOr {
			t.Fatalf("source %s: %#v errors=%v", selector, r.Conditions, r.Errors)
		}
		s := AnalyzeQuery(query)
		if len(s.Errors) > 0 || len(s.Conditions) != 2 || s.Conditions[0].RHS == nil || s.Conditions[0].RHS.Value != "Bag.key" || s.Conditions[0].RHS.Source != authored {
			t.Fatalf("semantic source: %#v errors=%v", s.Conditions, s.Errors)
		}
		for _, model := range []any{r, s} {
			encoded, err := json.Marshal(model)
			if err != nil {
				t.Fatal(err)
			}
			var decoded map[string]any
			if err = json.Unmarshal(encoded, &decoded); err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(encoded, []byte(`Bag.key`)) || bytes.Contains(encoded, []byte(`__kql_typed_origin`)) {
				t.Fatalf("JSON identity/provenance lost: %s", encoded)
			}
		}
	}
	for _, predicate := range []string{`Bag ["é"] == "x"`, `Bag ["key"] in ("x", "y")`, `isnotempty(Bag ["key"])`} {
		r := ExtractConditions(`T | where ` + predicate)
		if len(r.Errors) > 0 || r.Expression == nil {
			t.Fatalf("predicate %s: %#v", predicate, r)
		}
		if strings.Contains(predicate, `"é"`) && (len(r.Conditions) != 0 || r.Expression.Scalar == nil || r.Expression.Scalar.Text != predicate) {
			t.Fatalf("unicode key fabricated: %#v", r)
		}
	}
}

func TestLiteralSelectorTriviaSyntaxControls(t *testing.T) {
	for _, query := range []string{
		`T | where ['column'] == "x"`, `T | where User == ['Name']`, `T | where not(['column'] == "x")`, `T | where Message matches regex ['Pattern']`, "T | where Message matches\fregex ['Pattern']", `T | project-rename ['New']=['Old'] | where ['New'] == "x"`, `T | project-away ['Old'] | where User == "x"`, `T | project-reorder ['Old'] desc | where User == "x"`, `T | where Text == "Bag [\"key\"]"`, `T | where User == "x" /* Bag ["key"] */`, `T | where User == "x" // Bag ["key"]`,
	} {
		r := ExtractConditions(query)
		if len(r.Errors) > 0 || len(r.Conditions) != 1 {
			t.Fatalf("control %s: %#v errors=%v", query, r.Conditions, r.Errors)
		}
	}
	for _, query := range []string{`T ["key"] | where User == "x"`, `T | where toscalar(Other ["key"] | count) > 1`} {
		r := ExtractConditions(query)
		if len(r.Errors) == 0 {
			t.Fatalf("uncertain context accepted: %s: %#v", query, r)
		}
	}
	projected := ExtractConditions(`T | project Bag ["key"]`)
	if len(projected.Errors) != 0 || len(projected.ProjectedFields) != 1 || projected.ProjectedFields[0] != "Bag.key" {
		t.Fatalf("static selector in project expression: %#v errors=%v", projected.ProjectedFields, projected.Errors)
	}
}

func TestLiteralSelectorTriviaCandidateAndStages(t *testing.T) {
	for _, selector := range []string{`[ "key" ]`, "[ // inside\n 'key']", `[@"key"]`, `[h'key']`} {
		query := `T | where Flag == "[hidden]" | project Bag, Flag | where tolower(Bag /* "[fake]" */ ` + selector + `) == "x"`
		r := ExtractConditions(query)
		if len(r.Errors) > 0 || len(r.Conditions) != 1 || r.Expression == nil {
			t.Fatalf("candidate %s: %#v errors=%v", selector, r.Conditions, r.Errors)
		}
		leaves := scalarLeaves(r.Expression)
		if len(leaves) != 1 || leaves[0].Text != `tolower(Bag /* "[fake]" */ `+selector+`) == "x"` {
			t.Fatalf("candidate source %s: %#v", selector, leaves)
		}
	}
	for _, gap := range []string{`/* no whitespace */`, "\u00a0", " /* a */\n /* b */ "} {
		r := ExtractConditions(`T | where (Bag` + gap + `["key"] == "x" and Flag == "y") | where Bag` + gap + `["other"] == "z"`)
		if len(r.Errors) > 0 || len(r.Conditions) != 3 || r.Conditions[0].Field != "Bag.key" || r.Conditions[2].Field != "Bag.other" {
			t.Fatalf("multiple stage %q: %#v errors=%v", gap, r.Conditions, r.Errors)
		}
	}
}

func TestLiteralSelectorTriviaResourceBoundaries(t *testing.T) {
	query := `T | where Bag /* gap */ ["key"] == "x" and Other == "y"`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := ExtractConditionsContext(ctx, query)
	if len(r.Errors) == 0 || len(r.Conditions) != 0 || r.Expression != nil || r.Dataflow != nil {
		t.Fatalf("canceled semantics: %#v", r)
	}
	semantic := AnalyzeQueryContext(ctx, query)
	if len(semantic.Errors) == 0 || len(semantic.Conditions) != 0 || semantic.Expression != nil || semantic.Dataflow != nil {
		t.Fatalf("canceled semantic: %#v", semantic)
	}
	for _, configure := range []func(*parseLimits){func(l *parseLimits) { l.maxTokens = 8 }, func(l *parseLimits) { l.maxWork = 50 }, func(l *parseLimits) { l.maxOutputItems = 1 }, func(l *parseLimits) { l.maxMetadataBytes = 8 }} {
		limits := defaultParseLimits()
		configure(&limits)
		r := extractConditionsContext(context.Background(), query, limits)
		if len(r.Errors) == 0 || len(r.Conditions) != 0 || r.Expression != nil || r.Dataflow != nil {
			t.Fatalf("budget returned semantics: %#v", r)
		}
	}
	// Shared guarded work must grow linearly with separated selectors, including
	// hidden comments containing fake nested syntax. This is a generous doubling
	// bound, independent of the exact lexer callback count.
	previousWork := 0
	for _, count := range []int{25, 50, 100} {
		repeated := `T | where ` + strings.Repeat(`Bag /* ["fake"] | where (( */ ["key"] == "x" and `, count) + `true`
		limits := defaultParseLimits()
		budget, done := newParseBudget(context.Background(), limits)
		normalized := normalizeFilterSelectorTrivia(repeated, nil, budget, nil)
		done()
		if strings.Contains(normalized, `*/ ["key"]`) || previousWork > 0 && budget.work > 3*previousWork {
			t.Fatalf("nonlinear/missed normalization at %d: work=%d previous=%d", count, budget.work, previousWork)
		}
		previousWork = budget.work
		r := ExtractConditions(repeated)
		if len(r.Errors) > 0 || len(r.Conditions) == 0 {
			t.Fatalf("bounded repeated selector %d: errors=%v", count, r.Errors)
		}
	}
}

func TestLiteralSelectorTriviaHiddenCandidatesStayWithinBudget(t *testing.T) {
	for _, query := range []string{`union T /* ` + strings.Repeat(`x`, 40_000) + ` ["fake"] */ | where X == 1`, `T | where Message == "` + strings.Repeat(`x`, 30_000) + ` [fake]"`} {
		r := ExtractConditions(query)
		if len(r.Errors) > 0 || len(r.Conditions) != 1 {
			t.Fatalf("hidden candidate exhausted budget: errors=%v", r.Errors)
		}
	}
}

func TestLiteralSelectorTriviaNestedTabularFilters(t *testing.T) {
	for _, query := range []string{`T | join (R | where Bag ["key"] == "x") on Id`, `T | where toscalar(R | where Bag ["key"] == "x" | count) > 1`, `union (R | where Bag ["key"] == "x"), S`} {
		r := ExtractConditions(query)
		if len(r.Errors) > 0 {
			t.Fatalf("nested filter %s: errors=%v", query, r.Errors)
		}
		s := AnalyzeQuery(query)
		if len(s.Errors) > 0 {
			t.Fatalf("nested semantic %s: errors=%v", query, s.Errors)
		}
		if strings.Contains(query, "join") {
			if len(r.Joins) != 1 || r.Joins[0].Subsearch == nil || len(r.Joins[0].Subsearch.Conditions) != 1 || r.Joins[0].Subsearch.Conditions[0].Field != "Bag.key" {
				t.Fatalf("join child filter lost: %#v", r.Joins)
			}
			if len(s.Joins) != 1 || s.Joins[0].Subquery == nil || len(s.Joins[0].Subquery.Conditions) != 1 || s.Joins[0].Subquery.Conditions[0].Field != "Bag.key" {
				t.Fatalf("semantic join child lost: %#v", s.Joins)
			}
		}

	}
}

// A long input with two lets, 34 filter stages and 51 conditions already pays
// for raw preflight. Its ordinary scalar syntax has no quoted selector tokens.
// Keep the remaining work allowance narrow enough to catch re-scanning it for
// an irrelevant selector candidate, without changing production budget policy.
func TestLiteralSelectorTriviaReusesRequiredPreflight(t *testing.T) {
	var query strings.Builder
	query.WriteString(`let note = "` + strings.Repeat("x", 7000) + `"; let n=1; T`)
	for i := 0; i < 34; i++ {
		fmt.Fprintf(&query, ` | where F%d == "x"`, i)
		if i < 17 {
			fmt.Fprintf(&query, ` and G%d == n`, i)
		}
	}
	limits := defaultParseLimits()
	limits.maxWork = 211500
	r := extractConditionsContext(context.Background(), query.String(), limits)
	if len(r.Errors) > 0 || len(r.Conditions) != 51 {
		t.Fatalf("irrelevant selector work exhausted allowance: conditions=%d errors=%v", len(r.Conditions), r.Errors)
	}
}

func TestLiteralSelectorTriviaPreflightInventoryConservative(t *testing.T) {
	for _, query := range []string{
		`T | where Bag /* gap */ ["key"] == "x"`, `T | where Bag [ // inside
'key'] == "x"`, `T | where Bag["key"] ["other"] == "x"`, `T | where tolower(Bag ["key"]) == "x"`, `T | join (R | where Bag ["key"] == "x") on Id`, `T | where pattern ["key"] == "x"`, `T | where {Bag} ["key"] == "x"`, `T | where \nBag ["key"] == "x"`,
	} {
		budget, done := newParseBudget(context.Background(), defaultParseLimits())
		inventory := &kqlSelectorPreflight{}
		preflight(query, budget, true, nil, inventory)
		if !inventory.possible {
			done()
			t.Fatalf("raw preflight false negative: %s", query)
		}
		charged := budget.tokens
		normalizeFilterSelectorTrivia(query, nil, budget, nil, inventory)
		if budget.tokens != charged {
			done()
			t.Fatalf("selector pass charged tokens twice: %d -> %d", charged, budget.tokens)
		}
		done()
	}
	for _, query := range []string{`T | where Text == "Bag [\"key\"]"`, `T /* Bag ["key"] */ | where X == 1`, `T | where Bag["key"] == "x"`, `T | where User == ['Name']`} {
		budget, done := newParseBudget(context.Background(), defaultParseLimits())
		inventory := &kqlSelectorPreflight{}
		preflight(query, budget, false, nil, inventory)
		if inventory.possible {
			done()
			t.Fatalf("irrelevant raw candidate: %s", query)
		}
		// Required preflight owns the scan; the negative selector path does only
		// its own cooperative check, rather than rescanning charged source bytes.
		budget.limits.maxWork = budget.work + 1
		if got := normalizeFilterSelectorTrivia(query, nil, budget, nil, inventory); got != query {
			done()
			t.Fatalf("negative candidate rewritten: %s", got)
		}
		done()
	}
}
