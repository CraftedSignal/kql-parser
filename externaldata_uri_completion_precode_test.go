package kql

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

type externalDataURICompletionControl struct {
	Name                string                     `json:"name"`
	Query               string                     `json:"query"`
	ExpectedSyntaxValid bool                       `json:"expected_syntax_valid"`
	ExpectedError       string                     `json:"expected_error"`
	ExpectedNativeShape map[string]json.RawMessage `json:"expected_native_shape"`
}

// This pre-code control checks only public native syntax acceptance and error
// ownership. Detailed typed shapes are asserted by the completion recorder.
func TestWalkSyntaxContextExternalDataURICompletionPreCodeControls(t *testing.T) {
	data, err := os.ReadFile("testdata/externaldata_uri_grammar_controls.json")
	if err != nil {
		t.Fatal(err)
	}
	var controls struct {
		Cases []externalDataURICompletionControl `json:"cases"`
	}
	if err := json.Unmarshal(data, &controls); err != nil {
		t.Fatal(err)
	}
	for _, tc := range controls.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			r := &externalDataSyntaxRecorder{}
			err := WalkSyntaxContext(context.Background(), tc.Query, r)
			if tc.ExpectedSyntaxValid {
				if err != nil {
					t.Fatalf("WalkSyntaxContext: %v", err)
				}
				if len(r.external) != 1 {
					t.Fatalf("ExternalData contexts=%d, want one", len(r.external))
				}
				shape := tc.ExpectedNativeShape
				checkExternalDataURIShape(t, tc.Query, r.external[0], shape)
				return
			}
			if !errors.Is(err, ErrInvalidSyntax) {
				t.Fatalf("error=%v, want ErrInvalidSyntax", err)
			}
			if r.all != 0 {
				t.Fatalf("invalid input invoked %d listener callbacks", r.all)
			}
		})
	}
}

func checkExternalDataURIShape(t *testing.T, query string, got externalDataSyntaxSnapshot, expected map[string]json.RawMessage) {
	t.Helper()
	checkInt := func(key string, actual int) {
		t.Helper()
		raw, ok := expected[key]
		if !ok {
			return
		}
		var want int
		if err := json.Unmarshal(raw, &want); err != nil {
			t.Fatalf("decode %s expectation: %v", key, err)
		}
		if actual != want {
			t.Errorf("%s=%d, want %d", key, actual, want)
		}
	}
	checkStrings := func(key string, actual []string) {
		t.Helper()
		raw, ok := expected[key]
		if !ok {
			return
		}
		var want []string
		if err := json.Unmarshal(raw, &want); err != nil {
			t.Fatalf("decode %s expectation: %v", key, err)
		}
		if !reflect.DeepEqual(actual, want) {
			t.Errorf("%s=%q, want %q", key, actual, want)
		}
	}
	checkBool := func(key string, actual bool) {
		t.Helper()
		raw, ok := expected[key]
		if !ok {
			return
		}
		var want bool
		if err := json.Unmarshal(raw, &want); err != nil {
			t.Fatalf("decode %s expectation: %v", key, err)
		}
		if actual != want {
			t.Errorf("%s=%t, want %t", key, actual, want)
		}
	}

	checkInt("uris", len(got.uris))
	checkInt("list_commas", got.listCommas)
	checkInt("outer_pipeline_operators", got.outerPipelineOperators)
	checkBool("outer_list_is_postfix", got.outerListIsPostfix)
	var directStringCount int
	var directMultiline []string
	var compoundParts, identifiers, functionNames, pipelineOperators []string
	var positionalArguments int
	var postfixExpressions, quotedReferenceTokens []string
	var expressionSources []string
	var parenthesized bool
	for _, uri := range got.uris {
		directStringCount += len(uri.standardStrings) + len(uri.verbatimStrings)
		directMultiline = append(directMultiline, uri.multilineStrings...)
		for _, parts := range uri.compoundParts {
			compoundParts = append(compoundParts, parts...)
		}
		identifiers = append(identifiers, uri.identifiers...)
		functionNames = append(functionNames, uri.functionNames...)
		positionalArguments += uri.positionalArguments
		pipelineOperators = append(pipelineOperators, uri.pipelineOperators...)
		postfixExpressions = append(postfixExpressions, uri.postfixExpressions...)
		quotedReferenceTokens = append(quotedReferenceTokens, uri.quotedReferenceTokens...)
		if uri.expressionSource != "" {
			expressionSources = append(expressionSources, uri.expressionSource)
		}
		parenthesized = parenthesized || uri.parenthesized
		if uri.start < 0 || uri.stop < uri.start || uri.stop >= len([]rune(query)) {
			t.Errorf("URI source span=%d..%d is outside %d authored runes", uri.start, uri.stop, len([]rune(query)))
		}
	}
	checkInt("direct_string_tokens", directStringCount)
	checkInt("positional_arguments", positionalArguments)
	checkStrings("direct_multiline_tokens", directMultiline)
	checkStrings("compound_string_parts", compoundParts)
	checkStrings("expression_identifiers", identifiers)
	checkStrings("function_names", functionNames)
	checkStrings("uri_pipeline_operators", pipelineOperators)
	checkStrings("postfix_expressions", postfixExpressions)
	checkStrings("quoted_reference_tokens", quotedReferenceTokens)
	checkBool("parenthesized", parenthesized)
	runes := []rune(query)
	for index, uri := range got.uris {
		if uri.start < 0 || uri.stop < uri.start || uri.stop >= len(runes) {
			continue
		}
		authored := string(runes[uri.start : uri.stop+1])
		direct := append(append([]string{}, uri.standardStrings...), uri.verbatimStrings...)
		direct = append(direct, uri.multilineStrings...)
		if len(direct) == 1 && authored != direct[0] {
			t.Errorf("URI[%d] direct literal span=%q, want exact authored token %q", index, authored, direct[0])
		}
		partPosition := 0
		for _, part := range uri.compoundParts {
			for _, token := range part {
				offset := strings.Index(authored[partPosition:], token)
				if offset < 0 {
					t.Errorf("URI[%d] compound part %q is missing or out of order in authored span %q", index, token, authored)
					break
				}
				partPosition += offset + len(token)
			}
		}
	}
	if raw, ok := expected["uri_expression_source"]; ok {
		var want string
		if err := json.Unmarshal(raw, &want); err != nil {
			t.Fatalf("decode uri_expression_source expectation: %v", err)
		}
		if len(expressionSources) != 1 || expressionSources[0] != want {
			t.Errorf("uri_expression_source=%q, want %q", expressionSources, want)
		}
	}
}
