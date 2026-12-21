package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

// Kusto allows bracket-quoted names for generated columns and identifiers:
// https://learn.microsoft.com/en-us/kusto/query/mv-expand-operator
// https://learn.microsoft.com/en-us/kusto/query/schema-entities/entity-names
func TestMvExpandQuotedNames(t *testing.T) {
	// Exact old queries are retained. Their source-derived output promotion was
	// frozen by root AFTER the first native integration run; it is not labeled
	// pre-native. Existing > filters gain no new execution/truth guarantee.
	for _, tc := range []struct {
		stage, field, predicate string
		outputs                 []mvExpandExpectedBinding
		ordinal                 int
	}{
		{`mv-expand with_itemindex=['my index'] Items`, `['my index']`, `> 0`, mvExpandOutputs("Items", "Items", "my index", ""), 1},
		{`mv-expand with_itemindex=idx Items`, `idx`, `> 0`, mvExpandOutputs("Items", "Items", "idx", ""), 1},
		{`mv-expand Normal=Items`, `Normal`, `== "x"`, mvExpandOutputs("Normal", "Items"), 0},
		{`mv-expand with_itemindex=['π index'] ['値']=Items`, `['値']`, `== "x"`, mvExpandOutputs("値", "Items", "π index", ""), 0},
		{`mv-expand ['new name']=Items`, `['new name']`, `== "x"`, mvExpandOutputs("new name", "Items"), 0},
		{`mv-expand kind=array with_itemindex=['my index'] ['new name']=Items, Other limit 2`, `['my index']`, `> 0`, mvExpandOutputs("new name", "Items", "Other", "Other", "my index", ""), 2},
	} {
		t.Run(tc.stage, func(t *testing.T) {
			q := `T | ` + tc.stage + ` | where ` + tc.field + ` ` + tc.predicate
			if e := Validate(q); len(e) > 0 {
				t.Fatalf("validation: %v", e)
			}
			a, b := ExtractConditionsContext(context.Background(), q), AnalyzeQueryContext(context.Background(), q)
			check := func(api string, errors []string, incomplete bool, flow *QueryDataflow, conditions []Condition) {
				t.Helper()
				if len(errors) > 0 || incomplete || flow == nil || !flow.Complete || len(flow.Stages) != 2 || len(conditions) != 1 {
					t.Fatalf("%s errors=%v incomplete=%v flow=%+v conditions=%+v", api, errors, incomplete, flow, conditions)
				}
				stage := mvExpandCheckRepresented(t, &ParseResult{Errors: errors, Dataflow: flow, Conditions: conditions}, tc.stage, tc.outputs)
				where, condition := flow.Stages[1], conditions[0]
				if where.Command != "where" || len(where.Inputs) != 1 || where.Inputs[0].ScopeID != stage.OutputScopeID || condition.StageID != where.ID || condition.InputScopeID != where.Inputs[0].ScopeID || condition.PipeStage != where.PipeStage || condition.Pipeline != where.Pipeline || condition.Field != tc.outputs[tc.ordinal].Field || condition.FieldBinding == nil || condition.FieldBinding.Kind != "binding" || condition.FieldBinding.BindingID != stage.BindingIDs[tc.ordinal] || condition.FieldBinding.BindingQueryPath != "" || !condition.IsComputed || condition.SourceField != "" {
					t.Fatalf("%s actual stage/binding ownership %+v %+v", api, flow.Stages, conditions)
				}
			}
			check("extract", a.Errors, a.ExpressionIncomplete, a.Dataflow, a.Conditions)
			check("analyze", b.Errors, b.ExpressionIncomplete, b.Dataflow, b.Conditions)
			bytes, e := json.Marshal(a)
			if e != nil {
				t.Fatal(e)
			}
			var aj ParseResult
			if e = json.Unmarshal(bytes, &aj); e != nil {
				t.Fatal(e)
			}
			check("extract JSON", aj.Errors, aj.ExpressionIncomplete, aj.Dataflow, aj.Conditions)
			bytes, e = json.Marshal(b)
			if e != nil {
				t.Fatal(e)
			}
			var bj SemanticQuery
			if e = json.Unmarshal(bytes, &bj); e != nil {
				t.Fatal(e)
			}
			check("analyze JSON", bj.Errors, bj.ExpressionIncomplete, bj.Dataflow, bj.Conditions)
		})
	}
}

func TestMvExpandQuotedNamesNestedAndMalformed(t *testing.T) {
	for _, q := range []string{`T | union (U | mv-expand with_itemindex=['my index'] Items | where ['my index'] > 0) | where X==1`, `T | join (U | mv-expand ['new name']=Items | where ['new name']=="x") on Key | where X==1`} {
		a, b := ExtractConditions(q), AnalyzeQuery(q)
		if len(a.Errors)+len(b.Errors) != 0 || a.Dataflow == nil || b.Dataflow == nil || a.Dataflow.Complete || b.Dataflow.Complete {
			t.Fatalf("nested %s: %+v / %+v", q, a, b)
		}
		raw, _ := json.Marshal(a)
		if !strings.Contains(string(raw), "mv-expand") || !strings.Contains(string(raw), "Items") {
			t.Fatalf("lost nested source: %s", raw)
		}
		if strings.Contains(q, "| union") {
			if !a.ExpressionIncomplete || !b.ExpressionIncomplete || len(a.ExpressionFragments) == 0 || len(b.ExpressionFragments) == 0 {
				t.Fatalf("union flattened %+v %+v", a, b)
			}
		} else {
			if len(a.Joins) != 1 || a.Joins[0].Subsearch == nil || len(b.Joins) != 1 || b.Joins[0].Subquery == nil {
				t.Fatalf("child missing %+v %+v", a, b)
			}
			c, d := a.Joins[0].Subsearch, b.Joins[0].Subquery
			if c.Dataflow == nil || d.Dataflow == nil || !c.Dataflow.Complete || !d.Dataflow.Complete || len(c.Dataflow.Stages) != 2 || len(d.Dataflow.Stages) != 2 || len(c.Conditions) != 1 || len(d.Conditions) != 1 {
				t.Fatalf("child stage mismatch %+v %+v", c, d)
			}
			for _, child := range []*ParseResult{c, legacyParseResult(t, d)} {
				stage := mvExpandCheckRepresented(t, child, "mv-expand ['new name']=Items", mvExpandOutputs("new name", "Items"))
				where, condition := child.Dataflow.Stages[1], child.Conditions[0]
				if where.Command != "where" || len(where.Inputs) != 1 || where.Inputs[0].ScopeID != stage.OutputScopeID || condition.Field != "new name" || condition.StageID != where.ID || condition.InputScopeID != where.Inputs[0].ScopeID || condition.FieldBinding == nil || condition.FieldBinding.Kind != "binding" || condition.FieldBinding.BindingID != stage.BindingIDs[0] || condition.FieldBinding.BindingQueryPath != "" || !condition.IsComputed || condition.SourceField != "" {
					t.Fatalf("child expansion/filter ownership %+v %+v", stage, condition)
				}
			}
		}
	}
	for _, q := range []string{`T | mv-expand with_itemindex= Items | where X==1`, `T | mv-expand ['new name']= | where X==1`, `T | mv-expand with_itemindex=['my index'] | where X==1`} {
		a, b := ExtractConditions(q), AnalyzeQuery(q)
		if len(a.Errors) == 0 || len(b.Errors) == 0 {
			t.Fatalf("malformed accepted %s %+v %+v", q, a, b)
		}
	}
}

func TestMvExpandQuotedNamesLimits(t *testing.T) {
	q := `T | mv-expand with_itemindex=['my index'] ['new name']=Items | where ['my index'] > 0`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a, b := ExtractConditionsContext(ctx, q), AnalyzeQueryContext(ctx, q)
	if len(a.Errors) == 0 || len(b.Errors) == 0 || len(a.Conditions) > 0 || len(b.Conditions) > 0 || a.Dataflow != nil || b.Dataflow != nil {
		t.Fatalf("partial cancellation %+v %+v", a, b)
	}
	for _, configure := range []func(*parseLimits){func(l *parseLimits) { l.maxTokens = 2 }, func(l *parseLimits) { l.maxWork = 1 }, func(l *parseLimits) { l.maxOutputItems = 0 }} {
		l := defaultParseLimits()
		configure(&l)
		a, b := extractConditionsContext(context.Background(), q, l), analyzeQueryContext(context.Background(), q, l)
		if len(a.Errors) == 0 || len(b.Errors) == 0 || len(a.Conditions) > 0 || len(b.Conditions) > 0 || a.Dataflow != nil || b.Dataflow != nil {
			t.Fatalf("partial budget failure %+v %+v", a, b)
		}
	}
}

// Existing generated Identifier getters are retained.
var _ func(*MvExpandParamsContext) IIdentifierContext = (*MvExpandParamsContext).Identifier
var _ func(*MvExpandItemContext) IIdentifierContext = (*MvExpandItemContext).Identifier

func TestMvExpandQuotedNamesAccessors(t *testing.T) {
	for _, tc := range []struct {
		input  string
		quoted bool
	}{{`with_itemindex=idx`, false}, {`with_itemindex=['my index']`, true}} {
		lexer := NewKQLLexer(antlr.NewInputStream(tc.input))
		parser := NewKQLParser(antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel))
		v := parser.MvExpandParams()
		if (v.Identifier() == nil) != tc.quoted || (v.QUOTED_IDENTIFIER() != nil) != tc.quoted || v.GetText() != tc.input {
			t.Fatalf("parameter accessors %q %+v", tc.input, v)
		}
	}
	for _, tc := range []struct {
		input  string
		quoted bool
	}{{`Name=Items`, false}, {`['my name']=Items`, true}} {
		lexer := NewKQLLexer(antlr.NewInputStream(tc.input))
		parser := NewKQLParser(antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel))
		v := parser.MvExpandItem()
		if (v.Identifier() == nil) != tc.quoted || (v.QUOTED_IDENTIFIER() != nil) != tc.quoted || v.GetText() != tc.input {
			t.Fatalf("item accessors %q %+v", tc.input, v)
		}
	}
}
