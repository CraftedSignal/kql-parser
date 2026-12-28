package kql

import (
	"embed"
	"encoding/json"
	"reflect"
	"testing"
)

//go:embed testdata/native_relative_time_expectations.json
var nativeRelativeTimeExpectations embed.FS

type relativeTimeCase struct {
	ID        string          `json:"id"`
	Query     string          `json:"query"`
	Fact      json.RawMessage `json:"fact"`
	Ownership string          `json:"ownership"`
}

func TestNativeRelativeTimeIndependentExamples(t *testing.T) {
	data, err := nativeRelativeTimeExpectations.ReadFile("testdata/native_relative_time_expectations.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Cases []relativeTimeCase `json:"cases"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	for _, tc := range file.Cases {
		t.Run(tc.ID, func(t *testing.T) {
			result := ExtractConditions(tc.Query)
			encoded, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			var actual any
			if err := json.Unmarshal(encoded, &actual); err != nil {
				t.Fatal(err)
			}
			facts := relativeTimeFacts(actual)
			var want map[string]any
			if string(tc.Fact) != "null" {
				if err := json.Unmarshal(tc.Fact, &want); err != nil {
					t.Fatal(err)
				}
			}
			if want == nil {
				if len(facts) != 0 {
					t.Fatalf("unexpected relative-time fact: %#v", facts)
				}
				return
			}
			if len(facts) != 1 {
				t.Fatalf("got %d relative-time facts, want one; result=%s", len(facts), encoded)
			}
			got := facts[0]
			for key, value := range want {
				actual := got[key]
				if len(key) > len("duration") && key[:len("duration")] == "duration" {
					if duration, ok := got["duration"].(map[string]any); ok {
						actual = duration[lowerFirst(key[len("duration"):])]
					} else {
						actual = nil
					}
				}
				if actual != value {
					t.Errorf("fact %s = %#v, want %#v", key, actual, value)
				}
			}
			owner := ""
			switch tc.ID {
			case "or-owner":
				owner = "or"
			case "and-owner":
				owner = "and"
			}
			if owner != "" {
				root := topExpression(actual)
				if root == nil || root["operator"] != owner {
					t.Errorf("root expression owner = %#v, want %s", root, owner)
				}
			}
		})
	}
}

func lowerFirst(value string) string {
	if value == "" {
		return value
	}
	return string(value[0]+('a'-'A')) + value[1:]
}

func relativeTimeFacts(value any) []map[string]any {
	var facts []map[string]any
	var visit func(any)
	visit = func(value any) {
		switch node := value.(type) {
		case map[string]any:
			if fact, ok := node["relative_time"].(map[string]any); ok {
				facts = append(facts, fact)
			}
			for _, child := range node {
				visit(child)
			}
		case []any:
			for _, child := range node {
				visit(child)
			}
		}
	}
	visit(value)
	return facts
}

func topExpression(value any) map[string]any {
	root, _ := value.(map[string]any)
	if expression, ok := root["expression"].(map[string]any); ok {
		return expression
	}
	if fragments, ok := root["expression_fragments"].([]any); ok && len(fragments) > 0 {
		expression, _ := fragments[0].(map[string]any)
		return expression
	}
	return nil
}

func TestNativeRelativeTimeCloneOwnsDuration(t *testing.T) {
	result := ExtractConditions(`T | where TimeGenerated > ago(1d)`)
	scalar := firstScalarPredicate(result)
	if scalar == nil {
		t.Fatal("missing scalar predicate")
	}
	field := reflect.ValueOf(scalar).Elem().FieldByName("RelativeTime")
	if !field.IsValid() || field.IsNil() {
		t.Fatal("missing RelativeTime fact")
	}
	clone := cloneScalarPredicate(scalar)
	if !equalScalarPredicate(scalar, clone, nil) {
		t.Fatal("semantic clone is not equal to source scalar")
	}
	cloneField := reflect.ValueOf(clone).Elem().FieldByName("RelativeTime")
	if !cloneField.IsValid() || cloneField.IsNil() {
		t.Fatal("clone lost RelativeTime fact")
	}
	duration := cloneField.Elem().FieldByName("Duration")
	duration.FieldByName("Source").SetString("2d")
	if got := field.Elem().FieldByName("Duration").FieldByName("Source").String(); got != "1d" {
		t.Fatalf("mutating clone changed result duration to %q", got)
	}
	if equalScalarPredicate(scalar, clone, nil) {
		t.Fatal("scalar equality ignored changed relative-time duration")
	}
}

func firstScalarPredicate(result *ParseResult) *ScalarPredicate {
	var visit func(*ConditionExpression) *ScalarPredicate
	visit = func(node *ConditionExpression) *ScalarPredicate {
		if node == nil {
			return nil
		}
		if node.Scalar != nil {
			return node.Scalar
		}
		for _, child := range node.Children {
			if scalar := visit(child); scalar != nil {
				return scalar
			}
		}
		return nil
	}
	if scalar := visit(result.Expression); scalar != nil {
		return scalar
	}
	for _, fragment := range result.ExpressionFragments {
		if scalar := visit(fragment); scalar != nil {
			return scalar
		}
	}
	return nil
}
