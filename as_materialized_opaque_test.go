package kql

import (
	"context"
	"strings"
	"testing"
)

func TestAsMaterializedHintOpaquePayloads(t *testing.T) {
	for _, value := range []string{`bool(foo(bar)`, `bool(a | b)`, `bool(})`, `bool({)`, `bool(//x)`, `bool(/*x*/)`, `bool("a")`, `bool(a;b)`, `bool([)`, `bool(\)`, `bool(| as Shadow | where Hidden==0)`} {
		stage := "as hint.materialized=" + value + ` ['源 U']`
		query := "T | " + stage + ` | join (['源 U']) on X | where Visible == 1`
		t.Run(value, func(t *testing.T) {
			if errors := nativeAsErrors(query); len(errors) != 0 {
				t.Errorf("native: %v", errors)
			}
			assertShortSourceAPIs(t, query, []string{"T"})
			for api, r := range namedPredicateParseAPIs(query) {
				if len(r.Conditions) != 1 || r.Conditions[0].Field != "Visible" {
					t.Errorf("%s payload escaped hint: %+v", api, r.Conditions)
				}
				if r.Dataflow == nil || len(r.Dataflow.Stages) != 3 || r.Dataflow.Stages[0].Source != stage {
					t.Errorf("%s authored stages lost: %+v", api, r.Dataflow)
				}
			}
		})
	}
	for _, value := range []string{`bool(")")`, `bool(')')`, `bool(foo(bar))`, "bool(a\nb)", "bool(a\rb)"} {
		query := "T | as hint.materialized=" + value + " U | join (U) on X"
		if errors := nativeAsErrors(query); len(errors) == 0 {
			t.Errorf("native accepted %s", value)
		}
		for api, r := range namedPredicateParseAPIs(query) {
			if len(r.Errors) == 0 {
				t.Errorf("%s accepted %s", api, value)
			}
		}
		if bindings := sourceAliasBindings(query, searchTokens(query, nil), nil); len(bindings) != 0 {
			t.Errorf("invalid %s created alias: %+v", value, bindings)
		}
	}
}

func TestAsMaterializedHintResourceBounds(t *testing.T) {
	query := "T | as hint.materialized=bool(" + strings.Repeat("({[", 40) + ") U | join (U) on X"
	// Payload punctuation is lexical data, not parser nesting.
	limits := defaultParseLimits()
	limits.maxNestingDepth = 2
	result := extractConditionsContext(context.Background(), query, limits)
	if len(result.Errors) != 0 {
		t.Fatalf("opaque punctuation counted as nesting: %v", result.Errors)
	}
	limits = defaultParseLimits()
	limits.maxWork = 100
	result = extractConditionsContext(context.Background(), query, limits)
	if len(result.Errors) == 0 || len(result.DataSources) != 0 || result.Dataflow != nil {
		t.Fatalf("work limit leaked certainty: %+v", result)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result = ExtractConditionsContext(ctx, query)
	if len(result.Errors) == 0 || len(result.DataSources) != 0 {
		t.Fatalf("canceled parse leaked certainty: %+v", result)
	}
}
