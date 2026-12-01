package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

// Microsoft documents empty with () and bracket-quoted key names:
// https://learn.microsoft.com/en-us/kusto/query/parse-kv-operator?view=microsoft-fabric
func TestParseKvDocumentedForms(t *testing.T) {
	for _, tc := range []struct{ name, stage, field string }{
		{"default delimiters", `parse-kv Text as (A:string) with ()`, `A`},
		{"quoted key", `parse-kv Text as (['event time']:datetime, src:string) with (pair_delimiter=' ', kv_delimiter='=')`, `src`},
		{"combined", `parse-kv Text as (['event time']:string) with ()`, `['event time']`},
		{"nonempty options", `parse-kv Text as (A:string) with (quote='"', quote='()', escape='\\')`, `A`},
		{"regex", `parse-kv Text as (A:string) with (regex=@"(\w+)=(\w+)")`, `A`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query := `T | ` + tc.stage + ` | where ` + tc.field + ` == "x"`
			if errors := Validate(query); len(errors) != 0 {
				t.Fatalf("validate: %v", errors)
			}
			p, s := ExtractConditionsContext(context.Background(), query), AnalyzeQueryContext(context.Background(), query)
			check := func(api string, errors []string, incomplete bool, flow *QueryDataflow, conditions []Condition) {
				t.Helper()
				if len(errors) != 0 || incomplete || flow == nil || flow.Complete || len(flow.Stages) != 2 || len(conditions) != 1 {
					t.Fatalf("%s: errors=%v incomplete=%v flow=%+v conditions=%+v", api, errors, incomplete, flow, conditions)
				}
				st := flow.Stages[0]
				if st.Command != "parse-kv" || st.Source != tc.stage || st.Effect != "opaque" || flow.Stages[1].Command != "where" || conditions[0].StageID != flow.Stages[1].ID || conditions[0].FieldBinding == nil || conditions[0].FieldBinding.Kind != "unknown" {
					t.Fatalf("%s: bad authored stage or predicate: %+v / %+v", api, flow.Stages, conditions)
				}
			}
			check("extract", p.Errors, p.ExpressionIncomplete, p.Dataflow, p.Conditions)
			check("analyze", s.Errors, s.ExpressionIncomplete, s.Dataflow, s.Conditions)
			pb, e := json.Marshal(p)
			if e != nil {
				t.Fatal(e)
			}
			var pp ParseResult
			if e = json.Unmarshal(pb, &pp); e != nil {
				t.Fatal(e)
			}
			check("extract JSON", pp.Errors, pp.ExpressionIncomplete, pp.Dataflow, pp.Conditions)
			sb, e := json.Marshal(s)
			if e != nil {
				t.Fatal(e)
			}
			var ss SemanticQuery
			if e = json.Unmarshal(sb, &ss); e != nil {
				t.Fatal(e)
			}
			check("analyze JSON", ss.Errors, ss.ExpressionIncomplete, ss.Dataflow, ss.Conditions)
		})
	}
}

func TestParseKvNestedOwnershipAndMalformedControls(t *testing.T) {
	for _, query := range []string{`T | union (U | parse-kv Text as (['event time']:string) with () | where ['event time']=="x") | where X==1`, `T | join (U | parse-kv Text as (['event time']:string) with () | where ['event time']=="x") on Key | where X==1`} {
		p, s := ExtractConditions(query), AnalyzeQuery(query)
		if len(p.Errors)+len(s.Errors) != 0 || p.Dataflow == nil || s.Dataflow == nil || p.Dataflow.Complete || s.Dataflow.Complete {
			t.Fatalf("nested %s: %+v / %+v", query, p, s)
		}
		b, _ := json.Marshal(p)
		if !strings.Contains(string(b), `parse-kv Text as`) || !strings.Contains(string(b), `with ()`) {
			t.Fatalf("nested source lost: %s", b)
		}
		if strings.Contains(query, "| union") {
			if !p.ExpressionIncomplete || !s.ExpressionIncomplete || len(p.ExpressionFragments) == 0 || len(s.ExpressionFragments) == 0 {
				t.Fatalf("union branch filters flattened: %+v / %+v", p, s)
			}
		} else {
			if len(p.Joins) != 1 || p.Joins[0].Subsearch == nil || len(s.Joins) != 1 || s.Joins[0].Subquery == nil {
				t.Fatalf("join child missing: %+v / %+v", p, s)
			}
			child := p.Joins[0].Subsearch
			if child.Dataflow == nil || child.Dataflow.Complete || len(child.Dataflow.Stages) != 2 || child.Dataflow.Stages[0].Command != "parse-kv" || child.Dataflow.Stages[0].Effect != "opaque" || len(child.Conditions) != 1 || child.Conditions[0].StageID != child.Dataflow.Stages[1].ID {
				t.Fatalf("join child stage ownership lost: %+v", child)
			}
		}
	}
	for _, query := range []string{`T | parse-kv Text as () with () | where A=="x"`, `T | parse-kv Text as (A:string) with (quote='"',) | where A=="x"`} {
		p, s := ExtractConditions(query), AnalyzeQuery(query)
		if len(p.Errors) == 0 || len(s.Errors) == 0 {
			t.Fatalf("malformed accepted: %s %+v / %+v", query, p, s)
		}
	}
}

func TestParseKvCancellationAndLimits(t *testing.T) {
	query := `T | parse-kv Text as (['event time']:string) with () | where ['event time']=="x"`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p, s := ExtractConditionsContext(ctx, query), AnalyzeQueryContext(ctx, query)
	if len(p.Errors) == 0 || len(s.Errors) == 0 || len(p.Conditions) != 0 || len(s.Conditions) != 0 || p.Dataflow != nil || s.Dataflow != nil {
		t.Fatalf("cancellation returned partial results: %+v / %+v", p, s)
	}
	for _, configure := range []func(*parseLimits){func(l *parseLimits) { l.maxTokens = 2 }, func(l *parseLimits) { l.maxWork = 1 }, func(l *parseLimits) { l.maxOutputItems = 0 }} {
		limits := defaultParseLimits()
		configure(&limits)
		p, s := extractConditionsContext(context.Background(), query, limits), analyzeQueryContext(context.Background(), query, limits)
		if len(p.Errors) == 0 || len(s.Errors) == 0 || len(p.Conditions) != 0 || len(s.Conditions) != 0 || p.Dataflow != nil || s.Dataflow != nil {
			t.Fatalf("limit returned partial results: %+v / %+v", p, s)
		}
	}
}

// The generated context remains source-compatible with the previous accessor.
var _ = (*KvPairContext).Identifier

func TestParseKvGeneratedKeyAccessors(t *testing.T) {
	for _, tc := range []struct {
		input  string
		quoted bool
	}{{`Name:string`, false}, {`['event time']:string`, true}} {
		lexer := NewKQLLexer(antlr.NewInputStream(tc.input))
		parser := NewKQLParser(antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel))
		pair := parser.KvPair()
		if (pair.Identifier() == nil) != tc.quoted || (pair.QUOTED_IDENTIFIER() != nil) != tc.quoted || pair.GetText() != tc.input {
			t.Fatalf("%q: unexpected generated accessors: %+v", tc.input, pair)
		}
	}
}
