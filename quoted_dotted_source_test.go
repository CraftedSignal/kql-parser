package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestQuotedDottedSourcesAreConservativelyRepresented(t *testing.T) {
	for _, path := range []string{
		`['Db'].Table`, `DB. ['Table Name']`, `['Db'].['Table Name']`,
		`DB.['mid'].['Table Name']`, `['Db'].Schema.Table`,
		"DB . //note\n ['Table Name']", `DB. ['wh' 'ere']`, `DB.['where']`, `['where'].['where']`,
	} {
		t.Run(path, func(t *testing.T) {
			q := path + ` | where X==1`
			if errs := Validate(q); len(errs) != 0 {
				t.Fatalf("validate: %v", errs)
			}
			for _, result := range []*ParseResult{ExtractConditions(q), ExtractConditionsContext(t.Context(), q)} {
				if len(result.Errors) != 0 || len(result.DataSources) != 0 || result.Dataflow == nil || result.Dataflow.Complete || len(result.Dataflow.Scopes) == 0 || result.Dataflow.Scopes[0].Mode != "opaque" || result.Dataflow.Scopes[0].Source != path || len(result.Conditions) != 1 {
					data, _ := json.Marshal(result)
					t.Fatalf("unsafe source representation: %s", data)
				}
			}
			for _, result := range []*SemanticQuery{AnalyzeQuery(q), AnalyzeQueryContext(t.Context(), q)} {
				if len(result.Errors) != 0 || len(result.DataSources) != 0 || result.Dataflow == nil || result.Dataflow.Complete || len(result.Dataflow.Scopes) == 0 || result.Dataflow.Scopes[0].Mode != "opaque" || result.Dataflow.Scopes[0].Source != path {
					data, _ := json.Marshal(result)
					t.Fatalf("unsafe semantic source: %s", data)
				}
			}
			for _, query := range []string{`T | union ` + path, `T | join (` + path + ` | where X==1) on X`} {
				parsed, analyzed := ExtractConditions(query), AnalyzeQuery(query)
				if len(parsed.Errors) != 0 || len(analyzed.Errors) != 0 || parsed.Dataflow == nil || parsed.Dataflow.Complete || analyzed.Dataflow == nil || analyzed.Dataflow.Complete {
					t.Fatalf("unsafe nested flow %q: %+v %+v", query, parsed, analyzed)
				}
				for _, sources := range [][]string{parsed.DataSources, analyzed.DataSources} {
					if len(sources) != 1 || sources[0] != "T" || strings.Contains(strings.Join(sources, " "), "__kql_") {
						t.Fatalf("unsafe inventory %q: %v", query, sources)
					}
				}
			}
		})
	}
}

func TestDottedSourcePreflightAvoidsLiteralDecoys(t *testing.T) {
	for _, query := range []string{`['DB'].Table | where X==1`, `DB. ['T'] | where X==1`, "DB . // comment\n ['T'] | where X==1", `T | join (DB.['T'] | where X==1) on X`} {
		budget, done := newParseBudget(context.Background(), defaultParseLimits())
		inventory := &kqlSelectorPreflight{}
		preflight(query, budget, false, nil, inventory)
		if !inventory.dottedSourcePossible {
			done()
			t.Fatalf("missing dotted source candidate: %q", query)
		}
		done()
	}
	for _, query := range []string{`T | where Text=="DB.['Name']"`, `T /* DB.['Name'] */ | where X==1`} {
		budget, done := newParseBudget(context.Background(), defaultParseLimits())
		inventory := &kqlSelectorPreflight{}
		preflight(query, budget, false, nil, inventory)
		if inventory.dottedSourcePossible {
			done()
			t.Fatalf("literal or comment was treated as a candidate: %q", query)
		}
		protection := newTypedProtection(query, budget)
		budget.limits.maxWork = budget.work + 1
		if got := protection.shieldDottedSources(query, budget, nil, inventory); got != query {
			done()
			t.Fatalf("decoy was rewritten: %q", got)
		}
		done()
	}
}

func TestQuotedDottedSourcesRejectMalformedNamesAndHonorCancellation(t *testing.T) {
	for _, query := range []string{`['bad\q'].T | where X==1`, `DB.['bad\q'] | where X==1`} {
		parsed, analyzed := ExtractConditions(query), AnalyzeQuery(query)
		if len(Validate(query)) == 0 || len(parsed.Errors) == 0 || len(analyzed.Errors) == 0 || len(parsed.DataSources) != 0 || len(analyzed.DataSources) != 0 || parsed.Dataflow != nil || analyzed.Dataflow != nil {
			t.Fatalf("malformed name admitted: %+v %+v", parsed, analyzed)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	q := `['DB'].['Table'] | where X==1`
	parsed, analyzed := ExtractConditionsContext(ctx, q), AnalyzeQueryContext(ctx, q)
	if len(ValidateContext(ctx, q)) == 0 || len(parsed.Errors) == 0 || len(analyzed.Errors) == 0 || parsed.Dataflow != nil || analyzed.Dataflow != nil || len(parsed.DataSources) != 0 || len(analyzed.DataSources) != 0 {
		t.Fatalf("cancellation returned partial state: %+v %+v", parsed, analyzed)
	}
}
