package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestComplexWhereExpressionAndStageSemantics(t *testing.T) {
	for _, tc := range []struct {
		q    string
		want bool
	}{
		{`SecurityEvent | where strlen(User)>2`, true},
		{`SecurityEvent | filter strlen(User)>2`, true},
		{`T | filter A == 1 or strlen(User)>2`, true},
		{`T | filter not(strlen(User)>2)`, true},
		{`T | filter A == 1 or B == 2`, false},
		{`T | filter A == 1 | search "needle"`, false},
		{`T | search "needle" | filter A == 1`, false},
		{`T | union (U | filter strlen(User)>2) | where A == 1`, true},
		{`T | join (U | filter strlen(User)>2) on Id | filter A == 1`, false},

		{`T | where A == 1 or strlen(User)>2`, true},
		{`T | where not(strlen(User)>2)`, true},
		{`T | where not(A == 1 and strlen(User)>2)`, true},
		{`T | where A == 1 or B == 2`, false},
		{`T | where not(A == 1)`, true},
		{`T | where User matches regex "^a"`, true},
		{`T | where User matches   regex "^a"`, true},
		{"T | where User matches\tregex \"^a\"", true},
		{`T | where ipv4_is_in_range(IP,"10.0.0.0/8")`, true},
		{`T | where User has_any ("a","b")`, false},
		{`T | where User has_all ("a","b")`, false},
		{`T | extend n=strlen(User)`, false},
		{`T | extend n=strlen(User) | where A == 1`, false},
		{`T | search "needle"`, false},
		{`T | where A == 1 | search "needle"`, false},
		{`T | search "needle" | where A == 1`, false},
		{`T | union (U | where strlen(User)>2) | where A == 1`, true},
		{`T | extend n=toscalar(U | where strlen(User)>2 | count) | where A == 1`, true},
		{`T | join (U | where strlen(User)>2) on Id | where A == 1`, false},
		{`let f=(x:string) { strlen(x)>2 }; T | where f(User)`, true},
		{`let f=(x:string) { strlen(x)>2 }; T | where A == 1`, false},
	} {
		t.Run(tc.q, func(t *testing.T) {
			for name, p := range map[string]*ParseResult{"extract": ExtractConditions(tc.q), "context": ExtractConditionsContext(context.Background(), tc.q)} {
				if len(p.Errors) > 0 {
					t.Fatalf("%s: %v", name, p.Errors)
				}
				if got := HasComplexWhereConditions(p); got != tc.want {
					t.Errorf("%s got %v want %v", name, got, tc.want)
				}
				b, err := json.Marshal(p)
				if err != nil {
					t.Fatal(err)
				}
				var decoded ParseResult
				if err = json.Unmarshal(b, &decoded); err != nil {
					t.Fatal(err)
				}
				if got := HasComplexWhereConditions(&decoded); got != tc.want {
					t.Errorf("JSON got %v want %v", got, tc.want)
				}
			}
		})
	}
	parent := ExtractConditions(`T | join (U | where strlen(User)>2) on Id | where A == 1`)
	if len(parent.Joins) != 1 || parent.Joins[0].Subsearch == nil || !HasComplexWhereConditions(parent.Joins[0].Subsearch) {
		t.Fatal("child where not independently classified")
	}
}

func TestComplexWhereReconstructionIsConservative(t *testing.T) {
	for _, raw := range []string{
		`{"expression":{"operator":"scalar","scalar":{"text":"strlen(User)>2"}}}`,
		`{"commands":["where"],"conditions":[{"field":"User","operator":"==","negated":true}]}`,
		`{"commands":["where"],"errors":["bad predicate"]}`,
		`{"commands":["where"],"expression":{"operator":"scalar"}}`,
		`{"commands":["where"],"expression":{"operator":"search"}}`,
		`{"commands":["where"],"expression":{"operator":"search","search":{"text":"needle"}}}`,
		`{"commands":["where"],"expression":{"operator":"future"}}`,
		`{"commands":["where"],"expression":{"operator":"and","children":[null]}}`,
		`{"commands":["where"],"expression":{"operator":"condition","condition_index":9}}`,
	} {
		var p ParseResult
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			t.Fatal(err)
		}
		if !HasComplexWhereConditions(&p) {
			t.Errorf("unsafe false: %s", raw)
		}
	}
	scalar := &ScalarPredicate{Text: "strlen(User)>2", StageID: "other", PipeStage: 1, Pipeline: 1}
	p := &ParseResult{Commands: []string{"where"}, Expression: &ConditionExpression{Operator: BooleanScalar, Scalar: scalar}, Dataflow: &QueryDataflow{Stages: []DataflowStage{{ID: "other", Command: "extend", PipeStage: 1, Pipeline: 1}}}}
	if HasComplexWhereConditions(p) {
		t.Fatal("known non-where scalar borrowed where context")
	}
	scalar.Pipeline = 0
	if !HasComplexWhereConditions(p) {
		t.Fatal("conflicting pipeline attribution should be conservative")
	}
	scalar.Pipeline = 1
	scalar.StageID = ""
	if !HasComplexWhereConditions(p) {
		t.Fatal("missing stage should be conservative")
	}
	search := &ParseResult{Expression: &ConditionExpression{Operator: BooleanSearch, Search: &SearchPredicate{Text: "needle"}}}
	if HasComplexWhereConditions(search) {
		t.Fatal("search alone is not evidence of where")
	}
	cycle := &ConditionExpression{Operator: BooleanAnd}
	cycle.Children = []*ConditionExpression{cycle}
	if !HasComplexWhereConditions(&ParseResult{Commands: []string{"where"}, Expression: cycle}) {
		t.Fatal("where cycle should be conservative")
	}
	if HasComplexWhereConditions(&ParseResult{Expression: cycle}) {
		t.Fatal("cycle alone does not establish where")
	}
	// Equality-only deep trees must return conservative true on work exhaustion,
	// rather than reaching a scalar that would return true even without a cap.
	deep := &ConditionExpression{Operator: BooleanCondition}
	for i := 0; i < 70000; i++ {
		deep = &ConditionExpression{Operator: BooleanAnd, Children: []*ConditionExpression{deep}}
	}
	if !HasComplexWhereConditions(&ParseResult{Commands: []string{"where"}, Conditions: []Condition{{Field: "A", Operator: "==", Value: "1"}}, Expression: deep}) {
		t.Fatal("work exhaustion must not claim simple where")
	}
	leaf := &ConditionExpression{Operator: BooleanCondition}
	shared := &ParseResult{Commands: []string{"where"}, Conditions: []Condition{{Field: "A", Operator: "==", Value: "1"}}, Expression: &ConditionExpression{Operator: BooleanOr, Children: []*ConditionExpression{leaf, leaf}}}
	if HasComplexWhereConditions(shared) {
		t.Fatal("shared equality subtree is not a cycle")
	}
	oversized := &ParseResult{Commands: []string{"where"}, Conditions: []Condition{{Field: "A", Operator: "==", Value: "1"}}, Dataflow: &QueryDataflow{Stages: []DataflowStage{{ID: strings.Repeat("x", 1<<20), Command: "extend"}}}}
	if !HasComplexWhereConditions(oversized) {
		t.Fatal("oversized inspected metadata should be conservative")
	}
	if HasComplexWhereConditions(&ParseResult{Errors: []string{"bad query"}}) {
		t.Fatal("errors alone do not establish where")
	}
}

func TestComplexWhereLegacyOperatorsAndMalformedInput(t *testing.T) {
	for _, op := range []string{"matches", "matches_regex", "matches regex", "ipv4_is_in_range", "ipv6_is_in_range", "has_any", "has_all"} {
		if !HasComplexWhereConditions(&ParseResult{Commands: []string{"where"}, Conditions: []Condition{{Field: "A", Operator: op}}}) {
			t.Errorf("legacy operator %s missed", op)
		}
	}
	p := ExtractConditions(`T | where A == 1 )`)
	if len(p.Errors) == 0 {
		t.Fatal("expected malformed query diagnostic")
	}
	if !HasComplexWhereConditions(p) {
		t.Fatal("source-preserved malformed scalar must be conservative")
	}
}

func TestFilterAliasComplexWhereLegacyAndChild(t *testing.T) {
	for _, p := range []*ParseResult{
		{Commands: []string{"filter"}, Conditions: []Condition{{Field: "A", Operator: "matches"}}},
		{Commands: []string{"filter"}, Conditions: []Condition{{Field: "A", Operator: "==", Negated: true}}},
		{Commands: []string{"filter"}, Errors: []string{"bad predicate"}},
	} {
		if !HasComplexWhereConditions(p) {
			t.Error("legacy filter alias missed")
		}
	}
	p := ExtractConditions(`T | join (U | filter strlen(User)>2) on Id | filter A == 1`)
	if len(p.Joins) != 1 || p.Joins[0].Subsearch == nil || !HasComplexWhereConditions(p.Joins[0].Subsearch) {
		t.Fatal("filter child not independently classified")
	}
}

// filter is the documented WHERE alias. Both spellings must retain the same
// strict event proof, including all-OR-arm and unmodified-chain requirements.
func TestFilterAliasEventTypeProof(t *testing.T) {
	for _, command := range []string{"where", "filter"} {
		for _, tc := range []struct{ suffix, want string }{
			{` EventID == 4688`, "windows_4688"},
			{` (EventID == 4688 and User == "a") or (EventID == 4688 and User == "b")`, "windows_4688"},
			{` EventID == 4688 or User == "a"`, ""},
			{` EventID in (4688,4624)`, ""},
			{` not(EventID == 4688)`, ""},
			{` EventID == Other`, ""},
			{` EventID == 4688 | where User == "a" | filter Status == 0`, "windows_4688"},
			{` EventID == 4688 | project User`, ""},
			{` EventID == 4688 | take 1`, ""},
		} {
			q := "SecurityEvent | " + command + tc.suffix
			for name, p := range map[string]*ParseResult{"extract": ExtractConditions(q), "context": ExtractConditionsContext(context.Background(), q)} {
				if len(p.Errors) > 0 {
					t.Fatalf("%s %s: %v", name, q, p.Errors)
				}
				if got := GetEventTypeFromConditions(p); got != tc.want {
					t.Errorf("%s %s: got %q want %q", name, q, got, tc.want)
				}
				b, err := json.Marshal(p)
				if err != nil {
					t.Fatal(err)
				}
				var decoded ParseResult
				if err = json.Unmarshal(b, &decoded); err != nil {
					t.Fatal(err)
				}
				if got := GetEventTypeFromConditions(&decoded); got != tc.want {
					t.Errorf("JSON %s: got %q want %q", q, got, tc.want)
				}
			}
		}
	}
}
