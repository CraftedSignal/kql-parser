package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestEventTypeCompleteBooleanProof(t *testing.T) {
	for _, tc := range []struct{ query, want string }{
		{`T | where EventID == 4688 or User == "admin"`, ""},
		{`T | where (EventID == 4688 and User == "admin") or User == "root"`, ""},
		{`T | where EventID in (4688,4624)`, ""},
		{`T | where EventID == 4688 or EventID == 4624`, ""},
		{`T | where EventID == 4688 and (User == "admin" or User == "root")`, "windows_4688"},
		{`T | where (EventID == 4688 and User == "admin") or (EventID == 4688 and User == "root")`, "windows_4688"},
		{`T | where EventID == 4688 or length(User) > 1`, ""},
		{`T | where EventID == 4688 and length(User) > 1`, "windows_4688"},
		{`T | where EventID == 4688 | where User == "admin" or User == "root"`, "windows_4688"},
		{`T | where EventID == 4688 or User == "admin" | where EventID == 4624`, "windows_4624"},
		{`T | where not(not(EventID == 4688))`, "windows_4688"},
		{`T | where not(EventID == 4688)`, ""},
		{`T | where EventID in (4688,4688)`, "windows_4688"},
		{`T | where EventID == 4688 or EventID == 4688`, "windows_4688"},
		{`T | where EventID in~ ("4688","4624")`, ""},
		{`T | where eventid == 4688`, ""},
		{`T | where EventCode == 4688`, ""},
		{`T | where ['EventID'] == 4688`, "windows_4688"},
		{`T | extend EventID=4688 | where EventID == 4688`, ""},
		{`T | where EventID == 4688 | extend EventID=4624`, ""},
		{`T | project EventID=Other | where EventID == 4688`, ""},
		{`T | extend E=EventID | where E == 4688`, ""},
		{`T | where EventID == 4688 | take 1`, ""},
		{`T | where EventID == 4688 | summarize count()`, ""},
	} {
		t.Run(tc.query, func(t *testing.T) {
			for _, r := range []*ParseResult{ExtractConditions(tc.query), ExtractConditionsContext(context.Background(), tc.query)} {
				if len(r.Errors) > 0 {
					t.Fatalf("unexpected errors: %v", r.Errors)
				}
				if got := GetEventTypeFromConditions(r); got != tc.want {
					t.Errorf("got %q want %q", got, tc.want)
				}
				data, _ := json.Marshal(r)
				var copy ParseResult
				if err := json.Unmarshal(data, &copy); err != nil {
					t.Fatal(err)
				}
				if got := GetEventTypeFromConditions(&copy); got != tc.want {
					t.Errorf("JSON got %q want %q", got, tc.want)
				}
			}
		})
	}
}

func TestEventTypeRejectsMalformedOrUncertainMetadata(t *testing.T) {
	base := ExtractConditions(`T | where EventID == 4688`)
	data, _ := json.Marshal(base)
	for name, mutate := range map[string]func(*ParseResult){
		"error":         func(r *ParseResult) { r.Errors = []string{"recovery"} },
		"warning":       func(r *ParseResult) { r.Warnings = []string{"unsupported"} },
		"missing tree":  func(r *ParseResult) { r.Expression = nil },
		"bad index":     func(r *ParseResult) { r.Expression.ConditionIndex = 1 },
		"leaf children": func(r *ParseResult) { r.Expression.Children = []*ConditionExpression{{Operator: BooleanCondition}} },
		"cycle": func(r *ParseResult) {
			root := &ConditionExpression{Operator: BooleanAnd}
			root.Children = []*ConditionExpression{r.Expression, root}
			r.Expression = root
		},
		"shared": func(r *ParseResult) {
			r.Expression = &ConditionExpression{Operator: BooleanOr, Children: []*ConditionExpression{r.Expression, r.Expression}}
		},
		"repeated index": func(r *ParseResult) {
			r.Expression = &ConditionExpression{Operator: BooleanOr, Children: []*ConditionExpression{{Operator: BooleanCondition}, {Operator: BooleanCondition}}}
		},
		"nil child": func(r *ParseResult) {
			r.Expression = &ConditionExpression{Operator: BooleanAnd, Children: []*ConditionExpression{r.Expression, nil}}
		},
		"unknown node":       func(r *ParseResult) { r.Expression.Operator = "unknown" },
		"mixed payload":      func(r *ParseResult) { r.Expression.Scalar = &ScalarPredicate{Text: "true"} },
		"unreferenced":       func(r *ParseResult) { r.Conditions = append(r.Conditions, r.Conditions[0]) },
		"incomplete flow":    func(r *ParseResult) { r.Dataflow.Complete = false },
		"missing flow":       func(r *ParseResult) { r.Dataflow = nil },
		"wrong output":       func(r *ParseResult) { r.Dataflow.OutputScopeID = "absent" },
		"scope cycle":        func(r *ParseResult) { r.Dataflow.Scopes[1].ParentID = r.Dataflow.Scopes[1].ID },
		"shared scope":       func(r *ParseResult) { r.Dataflow.Scopes = append(r.Dataflow.Scopes, r.Dataflow.Scopes[0]) },
		"stage query path":   func(r *ParseResult) { r.Dataflow.Stages[0].Inputs[0].QueryPath = "joins/0" },
		"condition scope":    func(r *ParseResult) { r.Conditions[0].InputScopeID = "missing" },
		"condition stage":    func(r *ParseResult) { r.Conditions[0].StageID = "missing" },
		"condition pipeline": func(r *ParseResult) { r.Conditions[0].Pipeline = 1 },
		"condition pipe":     func(r *ParseResult) { r.Conditions[0].PipeStage++ },
		"binding":            func(r *ParseResult) { r.Conditions[0].FieldBinding.Kind = "binding" },
		"binding scope":      func(r *ParseResult) { r.Conditions[0].FieldBinding.ScopeID = "missing" },
		"typed field":        func(r *ParseResult) { r.Conditions[0].RHS = &Operand{Kind: OperandField, Value: "4688"} },
		"typed bool":         func(r *ParseResult) { r.Conditions[0].RHS = &Operand{Kind: OperandBool, Value: "4688"} },
		"typed constructor":  func(r *ParseResult) { r.Conditions[0].RHS = &Operand{Kind: OperandTyped, Type: "long", Value: "4688"} },
		"typed binding":      func(r *ParseResult) { r.Conditions[0].RHS.Binding = "v" },
		"typed equality list": func(r *ParseResult) {
			r.Conditions[0].RHS = &Operand{Kind: OperandList, Items: []Operand{{Kind: OperandNumber, Value: "4688"}}}
		},
		"compound index": func(r *ParseResult) {
			r.Expression = &ConditionExpression{Operator: BooleanAnd, ConditionIndex: 99, Children: []*ConditionExpression{r.Expression, {Operator: BooleanScalar, Scalar: &ScalarPredicate{Text: "true", StageID: r.Conditions[0].StageID, InputScopeID: r.Conditions[0].InputScopeID}}}}
		},
		"typed scalar set":       func(r *ParseResult) { r.Conditions[0].Operator = "in" },
		"ambiguous alternatives": func(r *ParseResult) { r.Conditions[0].Alternatives = []string{"4688", "4624"} },
		"large metadata":         func(r *ParseResult) { r.Conditions[0].Value = strings.Repeat("x", eventProofMaxBytes+1) },
		"large alternatives":     func(r *ParseResult) { r.Conditions[0].Alternatives = make([]string, eventProofMaxItems) },
		"operand cycle": func(r *ParseResult) {
			o := &Operand{Kind: OperandList, Items: make([]Operand, 1)}
			o.Items[0] = *o
			r.Conditions[0].RHS = o
		},
		"large tree": func(r *ParseResult) {
			r.Expression = &ConditionExpression{Operator: BooleanOr, Children: make([]*ConditionExpression, eventProofMaxItems+1)}
		},
		"deep tree": func(r *ParseResult) {
			tree := r.Expression
			for i := 0; i < eventProofMaxDepth+1; i++ {
				c := r.Conditions[0]
				c.Field = "Other"
				r.Conditions = append(r.Conditions, c)
				tree = &ConditionExpression{Operator: BooleanAnd, Children: []*ConditionExpression{tree, {Operator: BooleanCondition, ConditionIndex: len(r.Conditions) - 1}}}
			}
			r.Expression = tree
		},
	} {
		t.Run(name, func(t *testing.T) {
			var r ParseResult
			if err := json.Unmarshal(data, &r); err != nil {
				t.Fatal(err)
			}
			mutate(&r)
			if got := GetEventTypeFromConditions(&r); got != "" {
				t.Fatalf("uncertain model inferred %q", got)
			}
		})
	}
	legacy := &ParseResult{Conditions: []Condition{{Field: "EventID", Operator: "==", Value: "4688"}}}
	if GetEventTypeFromConditions(legacy) != "windows_4688" {
		t.Fatal("legacy singleton regressed")
	}
	legacy.Conditions = append(legacy.Conditions, Condition{Field: "User", Operator: "==", Value: "admin"})
	if GetEventTypeFromConditions(legacy) != "" {
		t.Fatal("legacy list guessed grouping")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if GetEventTypeFromConditions(ExtractConditionsContext(ctx, `T | where EventID == 4688`)) != "" {
		t.Fatal("cancellation inferred a type")
	}
}

// Microsoft defines OR as either arm and AND as both. The expected truth here
// comes from an authored tree, never the parser's flat list or normalized tree:
// https://learn.microsoft.com/en-us/kusto/query/logical-operators
// https://learn.microsoft.com/en-us/kusto/query/in-cs-operator
func TestEventTypeIndependentTruthOracle(t *testing.T) {
	type authored struct {
		kind        int
		left, right *authored
	}
	seed := uint32(42)
	next := func() uint32 { seed = 1664525*seed + 1013904223; return seed }
	var generate func(int) *authored
	generate = func(depth int) *authored {
		if depth == 0 || next()%3 == 0 {
			return &authored{kind: int(next() % 4)}
		}
		kind := 4 + int(next()%3)
		n := &authored{kind: kind, left: generate(depth - 1)}
		if kind != 6 {
			n.right = generate(depth - 1)
		}
		return n
	}
	var render func(*authored) string
	render = func(n *authored) string {
		switch n.kind {
		case 0:
			return "EventID == 4688"
		case 1:
			return "EventID == 4624"
		case 2:
			return "a == 1"
		case 3:
			return "b == 1"
		case 4:
			return "(" + render(n.left) + " and " + render(n.right) + ")"
		case 5:
			return "(" + render(n.left) + " or " + render(n.right) + ")"
		default:
			return "not(" + render(n.left) + ")"
		}
	}
	var truth func(*authored, int, bool, bool) bool
	truth = func(n *authored, id int, a, b bool) bool {
		switch n.kind {
		case 0:
			return id == 4688
		case 1:
			return id == 4624
		case 2:
			return a
		case 3:
			return b
		case 4:
			return truth(n.left, id, a, b) && truth(n.right, id, a, b)
		case 5:
			return truth(n.left, id, a, b) || truth(n.right, id, a, b)
		default:
			return !truth(n.left, id, a, b)
		}
	}
	for i := 0; i < 40; i++ {
		first, second := generate(3), generate(2)
		query := "T | where " + render(first) + " | where " + render(second)
		for _, r := range []*ParseResult{ExtractConditions(query), ExtractConditionsContext(context.Background(), query)} {
			if len(r.Errors) > 0 {
				t.Fatalf("%s: %v", query, r.Errors)
			}
			got := GetEventTypeFromConditions(r)
			if got == "" {
				continue
			}
			target := 4688
			if got == "windows_4624" {
				target = 4624
			} else if got != "windows_4688" {
				t.Fatalf("unexpected type %q", got)
			}
			for _, id := range []int{4688, 4624, 9999} {
				for bits := 0; bits < 4; bits++ {
					if truth(first, id, bits&1 != 0, bits&2 != 0) && truth(second, id, bits&1 != 0, bits&2 != 0) && id != target {
						t.Fatalf("unsound %q for %s at EventID=%d bits=%02b", got, query, id, bits)
					}
				}
			}
		}
	}
}

func TestEventTypeProofMetadataAndParseBudgets(t *testing.T) {
	r := ExtractConditions(`T | where EventID in (4688)`)
	r.Conditions[0].Alternatives = make([]string, 2050)
	r.Conditions[0].RHS.Items = make([]Operand, 2050)
	for i := range r.Conditions[0].Alternatives {
		r.Conditions[0].Alternatives[i] = "4688"
		r.Conditions[0].RHS.Items[i] = Operand{Kind: OperandNumber, Value: "4688"}
	}
	if got := GetEventTypeFromConditions(r); got != "" {
		t.Fatalf("shared metadata budget accepted %q", got)
	}
	for _, configure := range []func(*parseLimits){func(l *parseLimits) { l.maxInputBytes = 4 }, func(l *parseLimits) { l.maxWork = 1 }, func(l *parseLimits) { l.maxTokens = 2 }, func(l *parseLimits) { l.maxOutputItems = 1 }} {
		limits := defaultParseLimits()
		configure(&limits)
		r := extractConditionsContext(context.Background(), `T | where EventID == 4688 and User == "admin"`, limits)
		if len(r.Errors) == 0 || GetEventTypeFromConditions(r) != "" {
			t.Fatal("resource failure inferred type")
		}
	}
	r = ExtractConditions(`T | where EventID == 4688 and`)
	if len(r.Errors) == 0 || GetEventTypeFromConditions(r) != "" {
		t.Fatal("recovered parse inferred type")
	}
}
