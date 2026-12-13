package kql

import (
	"context"
	"strings"
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

func TestPropertyPostfixReduced(t *testing.T) {
	for _, q := range []string{`T | extend Access=tostring(parse_json(P).access) | where Access=="Allow"`, `T | extend V=parse_json(P)["a"][0]["b"] | where V=="x"`} {
		t.Run(q, func(t *testing.T) {
			r := ExtractConditions(q)
			if len(r.Errors) > 0 || r.Expression == nil || len(r.Conditions) != 1 || r.Dataflow == nil {
				t.Fatalf("%#v", r)
			}
		})
	}
}

func TestPropertyPostfixScalarAuthoredChain(t *testing.T) {
	q := `T | where parse_json(P)["a"][0]["b"] == 'true'`
	r := ExtractConditions(q)
	if len(r.Errors) != 0 || r.Expression == nil || r.Expression.Scalar == nil || r.Expression.Scalar.Text != `parse_json(P)["a"][0]["b"] == 'true'` {
		t.Fatalf("authored scalar: %#v", r.Expression)
	}
}

func TestPropertyPostfixKeywordMembers(t *testing.T) {
	for _, word := range []string{"limit", "getschema", "order", "facet", "fork", "partition", "scan", "serialize", "consume", "alias", "declare", "pattern", "restrict", "access", "nulls", "typeof", "pack", "view", "output", "nodes", "edges", "null"} {
		parser := NewKQLParser(antlr.NewCommonTokenStream(NewKQLLexer(antlr.NewInputStream("."+word)), antlr.TokenDefaultChannel))
		listener := &errorListener{}
		parser.RemoveErrorListeners()
		parser.AddErrorListener(listener)
		member := parser.PostfixOperator().PropertyMemberName()
		if len(listener.errors) > 0 || member == nil || member.GetText() != word {
			t.Fatalf("native member %q: %v", word, listener.errors)
		}
		for _, q := range []string{`T | where d.` + word + ` == 1`, `T | extend V=tostring(parse_json(P).` + word + `) | where V=="x"`} {
			t.Run(q, func(t *testing.T) {
				r := ExtractConditions(q)
				semantic := AnalyzeQuery(q)
				if len(semantic.Errors) > 0 || semantic.Expression == nil {
					t.Fatalf("semantic: %#v", semantic)
				}
				if strings.Contains(q, "where d.") && word != "pattern" && word != "nodes" && (len(r.Conditions) != 1 || r.Conditions[0].Field != "d."+word) {
					t.Fatalf("member identity: %#v", r)
				}
				if len(r.Errors) > 0 || r.Expression == nil || len(r.DataSources) != 1 || r.DataSources[0] != "T" {
					t.Fatalf("%#v", r)
				}
			})
		}
	}
}
func TestPropertyPostfixMalformedControls(t *testing.T) {
	for _, q := range []string{`T | where parse_json(P)["a"][] == 1`, `T | where parse_json(P)["a"][i +] == 1`, `T | where parse_json(P)["a"][i,j] == 1`, `T | where parse_json(P)["a"]["b" == 1`, `T | where d. == 1`, `T | where parse_json(P)["a"] + ]["b"] == 1`} {
		t.Run(q, func(t *testing.T) {
			r := ExtractConditions(q)
			if len(r.Errors) == 0 {
				t.Fatalf("malformed accepted: %#v", r)
			}
		})
	}
}

func TestPropertyPostfixChainShapesAndTrivia(t *testing.T) {
	for _, chain := range []string{`["a"]["b"]`, `["a"][0]["b"]`, `[0]["b"]`, `["a"]["b"]["c"]`, `["a"] ["b"]`, `["a"]\t["b"]`, `["a"]\r["b"]`, `["a"]\n["b"]`, `["a"]\f["b"]`, `["a"]// ] " /*\n["b"]`} {
		chain = strings.NewReplacer(`\t`, "\t", `\r`, "\r", `\n`, "\n", `\f`, "\f").Replace(chain)
		q := `T | extend V=parse_json(P)` + chain + ` | where V=="x"`
		t.Run(chain, func(t *testing.T) {
			r := ExtractConditions(q)
			if len(r.Errors) != 0 || r.Dataflow == nil || len(r.Conditions) != 1 {
				t.Fatalf("%#v", r)
			}
			found := false
			for _, b := range r.Dataflow.Bindings {
				if b.Field == "V" && b.Expression == `parse_json(P)`+chain {
					found = true
				}
			}
			if !found {
				t.Fatalf("binding source: %+v", r.Dataflow.Bindings)
			}
		})
	}
}

func TestPropertyPostfixAggregateMemberIdentity(t *testing.T) {
	for _, q := range []string{`T | summarize max(d.access)`, `T | summarize max(d.limit)`} {
		t.Run(q, func(t *testing.T) {
			r := ExtractConditions(q)
			if len(r.Errors) != 0 || len(r.Aggregations) != 1 || !strings.HasPrefix(r.Aggregations[0].Field, "d.") {
				t.Fatalf("%#v", r)
			}
		})
	}
}

func TestPropertyPostfixChainBounds(t *testing.T) {
	q := `T | where parse_json(P)["a"][0]["b"] == "x"`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	limits := defaultParseLimits()
	limits.maxWork = 1
	for _, r := range []*ParseResult{ExtractConditionsContext(ctx, q), extractConditionsContext(context.Background(), q, limits)} {
		if len(r.Errors) == 0 || len(r.Conditions) != 0 || r.Expression != nil || len(r.DataSources) != 0 || r.Dataflow != nil {
			t.Fatalf("partial bounded result: %#v", r)
		}
	}
}
