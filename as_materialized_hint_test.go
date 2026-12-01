package kql

import (
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

func nativeAsErrors(query string) []string {
	lexer := NewKQLLexer(antlr.NewInputStream(query))
	listener := &errorListener{}
	lexer.RemoveErrorListeners()
	lexer.AddErrorListener(listener)
	stream := antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel)
	parser := NewKQLParser(stream)
	parser.RemoveErrorListeners()
	parser.AddErrorListener(listener)
	parser.Query()
	return listener.errors
}

func TestAsMaterializedHintNativeAndPublic(t *testing.T) {
	for _, value := range []string{"true", "False", "TRUE", "bool(true)", "bool(false)", "bool(TRUE)", "bool(null)", "bool(1)", "bool(-1)", `bool("true")`, "bool( true )", "bool(tRuE)", "bool(foo)", "bool()"} {
		for _, name := range []string{"U", `['源 U']`, `["U X"]`, `[@'U X']`, `['U' ' X']`} {
			query := "T | as hint.materialized=" + value + " " + name + " | join (" + name + ") on X"
			t.Run(value+"/"+name, func(t *testing.T) {
				if errors := nativeAsErrors(query); len(errors) != 0 {
					t.Errorf("native: %v", errors)
				}
				assertShortSourceAPIs(t, query, []string{"T"})
			})
		}
	}
}

func TestAsMaterializedHintRejectsInvalidForms(t *testing.T) {
	for _, hint := range []string{"hint.materialized=bool (true)", "hint.materialized=BOOL(true)", "hint.materialized=Bool(true)", "hint.materialized=boolean(true)", "hint.materialized=tRuE", "hint.Materialized=true", "Hint.materialized=true", "hint.materializedx=true", "hint.materialized=1", "hint.materialized=(true)", "hint.materialized=bool(true", "hint.materialized=true false"} {
		query := "T | as " + hint + " U | join (U) on X"
		t.Run(hint, func(t *testing.T) {
			if errs := nativeAsErrors(query); len(errs) == 0 {
				t.Error("native accepted invalid hint")
			}
			for api, r := range namedPredicateParseAPIs(query) {
				if len(r.Errors) == 0 {
					t.Errorf("%s accepted invalid hint", api)
				}
			}
			for api, r := range namedPredicateSemanticAPIs(query) {
				if len(r.Errors) == 0 {
					t.Errorf("%s accepted invalid hint", api)
				}
			}
			if bindings := sourceAliasBindings(query, searchTokens(query, nil), nil); len(bindings) != 0 {
				t.Errorf("invalid hint created bindings: %+v", bindings)
			}
		})
	}
	for _, query := range []string{`T | as [foo] | join ([foo]) on X`, `T | as hint.materialized=true [foo] | join ([foo]) on X`} {
		for api, r := range namedPredicateParseAPIs(query) {
			if len(r.Errors) == 0 {
				t.Errorf("%s accepted invalid quoted name: %s", api, query)
			}
		}
	}
}

func TestMaterializedBooleanHintNonAsContexts(t *testing.T) {
	for _, query := range []string{
		`T | partition hint.materialized=bool(true) by X (project X) | as U | join (U) on X`,
	} {
		assertShortSourceAPIs(t, query, []string{"T"})
	}
}
