package kql

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

type splitDeclaration struct{ Name, Kind, Expression, Body string }
type splitCase struct {
	Name, Query, Source, Field string
	Declarations               []splitDeclaration
	Chain                      []int
	Columns                    []BindingColumn
	Grouped                    bool
}

func splitCases() []splitCase {
	var c []splitCase
	if err := json.Unmarshal([]byte(splitCasesJSON), &c); err != nil {
		panic(err)
	}
	return c
}
func splitCaseError(r *ParseResult, v any, c splitCase) error {
	ds := []localConstructorR1Declaration{}
	for _, d := range c.Declarations {
		ds = append(ds, localConstructorR1Declaration{d.Name, d.Kind, d.Expression, d.Body})
	}
	return localConstructorR1ColumnsError(r, v, localConstructorR1Case{name: c.Name, query: c.Query, source: c.Source, declarations: ds, chain: c.Chain}, c.Columns, c.Field, c.Grouped)
}
func TestLocalConstructorSplitTokenPublic(t *testing.T) {
	for _, c := range splitCases() {
		t.Run(c.Name, func(t *testing.T) {
			mvExpandEach(t, c.Query, func(t *testing.T, r *ParseResult, v any) {
				if err := splitCaseError(r, v, c); err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

// Baseline RED used default preflight; authored wiring changes no oracle.
var splitTokenPreflight = preflightAuthoredSource

type splitTail struct {
	Text         string
	RuneStart    int `json:"rune_start"`
	RuneStop     int `json:"rune_stop"`
	Line, Column int
}
type splitTokenFixture struct {
	Query, Data               string
	Start, Stop, Line, Column int
	Tail                      []splitTail
}

func splitTokenExpected() splitTokenFixture {
	var x splitTokenFixture
	if err := json.Unmarshal([]byte(splitTokenJSON), &x); err != nil {
		panic(err)
	}
	return x
}
func splitTokenError(tokens []antlr.Token, x splitTokenFixture) error {
	for i, tok := range tokens {
		if tok.GetTokenIndex() != i {
			return fmt.Errorf("sequential token index")
		}
	}
	at := -1
	for i, tok := range tokens {
		if tok.GetStart() == x.Start {
			at = i
			break
		}
	}
	if at < 0 {
		return fmt.Errorf("data start")
	}
	tok := tokens[at]
	if tok.GetTokenType() != KQLLexerQUOTED_IDENTIFIER || tok.GetText() != x.Data || tok.GetStop() != x.Stop || tok.GetLine() != x.Line || tok.GetColumn() != x.Column || tok.GetInputStream() == nil || tok.GetTokenSource() == nil || tok.GetInputStream().GetText(0, tok.GetInputStream().Size()-1) != x.Query {
		return fmt.Errorf("original data token")
	}
	if len(tokens) != at+len(x.Tail)+2 {
		return fmt.Errorf("tail inventory")
	}
	for i, w := range x.Tail {
		a := tokens[at+1+i]
		if a.GetText() != w.Text || a.GetStart() != w.RuneStart || a.GetStop() != w.RuneStop || a.GetLine() != w.Line || a.GetColumn() != w.Column || a.GetInputStream() != tok.GetInputStream() {
			return fmt.Errorf("original tail %d", i)
		}
	}
	if tokens[len(tokens)-1].GetTokenType() != antlr.TokenEOF {
		return fmt.Errorf("EOF")
	}
	return nil
}
func splitStream(t *testing.T, q string, auth bool) []antlr.Token {
	t.Helper()
	b, c := newParseBudget(context.Background(), defaultParseLimits())
	t.Cleanup(c)
	listener := &errorListener{budget: b}
	f := preflight
	if auth {
		f = splitTokenPreflight
	}
	s := f(q, b, true, listener)
	if len(listener.errors) > 0 && auth {
		t.Fatalf("authored lexer errors %v", listener.errors)
	}
	return s.GetAllTokens()
}
func TestLocalConstructorSplitTokenSourcePositions(t *testing.T) {
	x := splitTokenExpected()
	if err := splitTokenError(splitStream(t, x.Query, true), x); err != nil {
		t.Fatal(err)
	}
}
func TestLocalConstructorSplitTokenDefaultAndRoles(t *testing.T) {
	x := splitTokenExpected()
	raw := splitStream(t, x.Query, false)
	if splitTokenError(raw, x) == nil {
		t.Fatal("default source unexpectedly coalesced")
	}
	found := false
	for _, tok := range raw {
		if tok.GetStart() == x.Start {
			found = tok.GetText() == "[2,\"é]"
		}
	}
	if !found {
		t.Fatal("default original partial token changed")
	}
	for _, q := range splitFalseQueries {
		a := splitStream(t, q, false)
		b := splitStream(t, q, true)
		if len(a) != len(b) {
			t.Fatalf("false trigger %q", q)
		}
		for i := range a {
			aa, bb := a[i], b[i]
			if aa.GetTokenType() != bb.GetTokenType() || aa.GetText() != bb.GetText() || aa.GetStart() != bb.GetStart() || aa.GetStop() != bb.GetStop() || aa.GetLine() != bb.GetLine() || aa.GetColumn() != bb.GetColumn() || aa.GetTokenIndex() != bb.GetTokenIndex() {
				t.Fatalf("false trigger token %q", q)
			}
		}
	}
}
func TestLocalConstructorSplitTokenMalformed(t *testing.T) {
	for _, q := range splitMalformedQueries {
		mvExpandEach(t, q, func(t *testing.T, r *ParseResult, _ any) {
			if len(r.Errors) == 0 && r.Dataflow != nil && r.Dataflow.Complete {
				t.Fatalf("malformed declaration owns complete root %q", q)
			}
		})
	}
}
func TestLocalConstructorSplitTokenFiniteOwnership(t *testing.T) {
	c := splitCases()[0]
	mvExpandEach(t, c.Query, func(t *testing.T, r *ParseResult, v any) {
		if err := splitCaseError(r, v, c); err != nil {
			t.Fatal(err)
		}
		for _, what := range []string{"A-type", "B-type", "column-order", "B-field", "B-owner", "data-end"} {
			var z any
			var p *ParseResult
			switch a := v.(type) {
			case *ParseResult:
				z = extremaTypedJSON(t, a)
				p = z.(*ParseResult)
			case *SemanticQuery:
				z = extremaTypedJSON(t, a)
				p = legacyParseResult(t, z.(*SemanticQuery))
			}
			body := p.BindingGraph.Invocations[1].Body
			switch what {
			case "A-type":
				body.Dataflow.Bindings[0].DeclaredType = "string"
			case "B-type":
				body.Dataflow.Bindings[1].DeclaredType = "long"
			case "column-order":
				body.Dataflow.Bindings[0], body.Dataflow.Bindings[1] = body.Dataflow.Bindings[1], body.Dataflow.Bindings[0]
			case "B-field":
				body.Dataflow.Bindings[1].Field = "wrong"
			case "B-owner":
				body.Dataflow.Bindings[1].StageID = "wrong"
			case "data-end":
				body.Dataflow.Stages[0].Source = strings.TrimSuffix(c.Source, "]")
			}
			if splitCaseError(p, z, c) == nil {
				t.Fatalf("accepted %s", what)
			}
		}
	})
}

type splitCorruptToken struct {
	antlr.Token
	start, stop, line, column, index int
}

func (t splitCorruptToken) GetStart() int      { return t.start }
func (t splitCorruptToken) GetStop() int       { return t.stop }
func (t splitCorruptToken) GetLine() int       { return t.line }
func (t splitCorruptToken) GetColumn() int     { return t.column }
func (t splitCorruptToken) GetTokenIndex() int { return t.index }
func TestLocalConstructorSplitTokenFinitePositions(t *testing.T) {
	x := splitTokenExpected()
	ts := splitStream(t, x.Query, true)
	if err := splitTokenError(ts, x); err != nil {
		t.Fatal(err)
	}
	at := 0
	for i, tok := range ts {
		if tok.GetStart() == x.Start {
			at = i
		}
	}
	for _, what := range []string{"data-end", "tail-offset", "tail-line", "token-index"} {
		v := append([]antlr.Token(nil), ts...)
		i := at
		if what != "data-end" {
			i++
		}
		a := v[i]
		z := splitCorruptToken{a, a.GetStart(), a.GetStop(), a.GetLine(), a.GetColumn(), a.GetTokenIndex()}
		switch what {
		case "data-end":
			z.stop--
		case "tail-offset":
			z.start++
		case "tail-line":
			z.line++
		case "token-index":
			z.index++
		}
		v[i] = z
		if splitTokenError(v, x) == nil {
			t.Fatalf("accepted %s", what)
		}
	}
}
func TestLocalConstructorSplitTokenResources(t *testing.T) {
	q := splitCases()[0].Query
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, r := range []*ParseResult{ExtractConditionsContext(ctx, q), ExtractConditionsWithDeclarationsContext(ctx, q), legacyParseResult(t, AnalyzeQueryContext(ctx, q)), legacyParseResult(t, AnalyzeQueryWithDeclarationsContext(ctx, q))} {
		if len(r.Errors) == 0 || r.BindingGraph != nil || r.Dataflow != nil || len(r.Conditions) > 0 {
			t.Fatal("canceled authority")
		}
	}
	for _, kind := range []string{"work", "tokens", "nesting"} {
		limits := defaultParseLimits()
		s := q
		switch kind {
		case "work":
			limits.maxWork = 1
		case "tokens":
			limits.maxTokens = 5
		case "nesting":
			s = "let F=(){ let Q=datatable(A:long,B:string)[dynamic(" + strings.Repeat("(", 20) + "[1]" + strings.Repeat(")", 20) + "),\"x\"]; Q }; F() | where A == 2"
		}
		r := extractConditionsContext(context.Background(), s, limits)
		if len(r.Errors) == 0 || r.BindingGraph != nil || r.Dataflow != nil || len(r.Conditions) > 0 {
			t.Fatalf("resource %s authority", kind)
		}
	}
	whole := "let F=(){ let Q=datatable(A:long)[foo(" + strings.Repeat("(", 20) + "1" + strings.Repeat(")", 20) + ")]; Q }; F() | where A == 2"
	r := ExtractConditions(whole)
	if len(r.Errors) > 0 || r.Dataflow == nil || !r.Dataflow.Complete {
		t.Fatal("already-whole opaque compatibility")
	}
}

const splitCasesJSON = "[{\"name\": \"local\", \"query\": \"let F=(){ let Q=datatable(A:long,B:string)[2,\\\"x]y\\\"]; Q }; F() | where A == 2\", \"source\": \"datatable(A:long,B:string)[2,\\\"x]y\\\"]\", \"declarations\": [{\"name\": \"F\", \"kind\": \"function\", \"expression\": \"(){ let Q=datatable(A:long,B:string)[2,\\\"x]y\\\"]; Q }\", \"body\": \"Q\"}, {\"name\": \"Q\", \"kind\": \"let\", \"expression\": \"datatable(A:long,B:string)[2,\\\"x]y\\\"]\", \"body\": \"datatable(A:long,B:string)[2,\\\"x]y\\\"]\"}], \"chain\": [0, 1], \"columns\": [{\"Name\": \"A\", \"Type\": \"long\"}, {\"Name\": \"B\", \"Type\": \"string\"}], \"field\": \"A\", \"grouped\": false}, {\"name\": \"direct\", \"query\": \"let F=(){ datatable(A:long,B:string)[2,\\\"x]y\\\"] }; F() | where A == 2\", \"source\": \"datatable(A:long,B:string)[2,\\\"x]y\\\"]\", \"declarations\": [{\"name\": \"F\", \"kind\": \"function\", \"expression\": \"(){ datatable(A:long,B:string)[2,\\\"x]y\\\"] }\", \"body\": \"datatable(A:long,B:string)[2,\\\"x]y\\\"]\"}], \"chain\": [0], \"columns\": [{\"Name\": \"A\", \"Type\": \"long\"}, {\"Name\": \"B\", \"Type\": \"string\"}], \"field\": \"A\", \"grouped\": false}, {\"name\": \"outer\", \"query\": \"let Q=datatable(A:long,B:string)[1,\\\"outside\\\"]; let F=(){ let Q=datatable(A:long,B:string)[2,\\\"x]y\\\"]; Q }; F() | where A == 2\", \"source\": \"datatable(A:long,B:string)[2,\\\"x]y\\\"]\", \"declarations\": [{\"name\": \"Q\", \"kind\": \"let\", \"expression\": \"datatable(A:long,B:string)[1,\\\"outside\\\"]\", \"body\": \"datatable(A:long,B:string)[1,\\\"outside\\\"]\"}, {\"name\": \"F\", \"kind\": \"function\", \"expression\": \"(){ let Q=datatable(A:long,B:string)[2,\\\"x]y\\\"]; Q }\", \"body\": \"Q\"}, {\"name\": \"Q\", \"kind\": \"let\", \"expression\": \"datatable(A:long,B:string)[2,\\\"x]y\\\"]\", \"body\": \"datatable(A:long,B:string)[2,\\\"x]y\\\"]\"}], \"chain\": [1, 2], \"columns\": [{\"Name\": \"A\", \"Type\": \"long\"}, {\"Name\": \"B\", \"Type\": \"string\"}], \"field\": \"A\", \"grouped\": false}, {\"name\": \"capture\", \"query\": \"let Q=datatable(A:long,B:string)[2,\\\"x]y\\\"]; let F=(){ Q }; F() | where A == 2\", \"source\": \"datatable(A:long,B:string)[2,\\\"x]y\\\"]\", \"declarations\": [{\"name\": \"Q\", \"kind\": \"let\", \"expression\": \"datatable(A:long,B:string)[2,\\\"x]y\\\"]\", \"body\": \"datatable(A:long,B:string)[2,\\\"x]y\\\"]\"}, {\"name\": \"F\", \"kind\": \"function\", \"expression\": \"(){ Q }\", \"body\": \"Q\"}], \"chain\": [1, 0], \"columns\": [{\"Name\": \"A\", \"Type\": \"long\"}, {\"Name\": \"B\", \"Type\": \"string\"}], \"field\": \"A\", \"grouped\": false}, {\"name\": \"nested\", \"query\": \"let F=(){ let Q=datatable(A:long,B:string)[2,\\\"x]y\\\"]; let G=(){ Q }; G() }; F() | where A == 2\", \"source\": \"datatable(A:long,B:string)[2,\\\"x]y\\\"]\", \"declarations\": [{\"name\": \"F\", \"kind\": \"function\", \"expression\": \"(){ let Q=datatable(A:long,B:string)[2,\\\"x]y\\\"]; let G=(){ Q }; G() }\", \"body\": \"G()\"}, {\"name\": \"Q\", \"kind\": \"let\", \"expression\": \"datatable(A:long,B:string)[2,\\\"x]y\\\"]\", \"body\": \"datatable(A:long,B:string)[2,\\\"x]y\\\"]\"}, {\"name\": \"G\", \"kind\": \"function\", \"expression\": \"(){ Q }\", \"body\": \"Q\"}], \"chain\": [0, 2, 1], \"columns\": [{\"Name\": \"A\", \"Type\": \"long\"}, {\"Name\": \"B\", \"Type\": \"string\"}], \"field\": \"A\", \"grouped\": false}, {\"name\": \"opaque\", \"query\": \"let O=(T)[idx]; let F=(){ let Q=datatable(A:long,B:string)[2,\\\"x]y\\\"]; Q }; F() | where A == 2\", \"source\": \"datatable(A:long,B:string)[2,\\\"x]y\\\"]\", \"declarations\": [{\"name\": \"O\", \"kind\": \"let\", \"expression\": \"(T)[idx]\", \"body\": \"(T)[idx]\"}, {\"name\": \"F\", \"kind\": \"function\", \"expression\": \"(){ let Q=datatable(A:long,B:string)[2,\\\"x]y\\\"]; Q }\", \"body\": \"Q\"}, {\"name\": \"Q\", \"kind\": \"let\", \"expression\": \"datatable(A:long,B:string)[2,\\\"x]y\\\"]\", \"body\": \"datatable(A:long,B:string)[2,\\\"x]y\\\"]\"}], \"chain\": [1, 2], \"columns\": [{\"Name\": \"A\", \"Type\": \"long\"}, {\"Name\": \"B\", \"Type\": \"string\"}], \"field\": \"A\", \"grouped\": false}, {\"name\": \"grouped\", \"query\": \"let F=(){ let Q=datatable(A:long,B:string)[2,\\\"x]y\\\"]; Q }; F() | where (A == 2 and A == 3) or A == 4\", \"source\": \"datatable(A:long,B:string)[2,\\\"x]y\\\"]\", \"declarations\": [{\"name\": \"F\", \"kind\": \"function\", \"expression\": \"(){ let Q=datatable(A:long,B:string)[2,\\\"x]y\\\"]; Q }\", \"body\": \"Q\"}, {\"name\": \"Q\", \"kind\": \"let\", \"expression\": \"datatable(A:long,B:string)[2,\\\"x]y\\\"]\", \"body\": \"datatable(A:long,B:string)[2,\\\"x]y\\\"]\"}], \"chain\": [0, 1], \"columns\": [{\"Name\": \"A\", \"Type\": \"long\"}, {\"Name\": \"B\", \"Type\": \"string\"}], \"field\": \"A\", \"grouped\": true}, {\"name\": \"single\", \"query\": \"let F=(){ let Q=datatable(A:long,B:string)[2,'x]y']; Q }; F() | where A == 2\", \"source\": \"datatable(A:long,B:string)[2,'x]y']\", \"declarations\": [{\"name\": \"F\", \"kind\": \"function\", \"expression\": \"(){ let Q=datatable(A:long,B:string)[2,'x]y']; Q }\", \"body\": \"Q\"}, {\"name\": \"Q\", \"kind\": \"let\", \"expression\": \"datatable(A:long,B:string)[2,'x]y']\", \"body\": \"datatable(A:long,B:string)[2,'x]y']\"}], \"chain\": [0, 1], \"columns\": [{\"Name\": \"A\", \"Type\": \"long\"}, {\"Name\": \"B\", \"Type\": \"string\"}], \"field\": \"A\", \"grouped\": false}, {\"name\": \"verbatim\", \"query\": \"let F=(){ let Q=datatable(A:long,B:string)[2,@\\\"x]y\\\"]; Q }; F() | where A == 2\", \"source\": \"datatable(A:long,B:string)[2,@\\\"x]y\\\"]\", \"declarations\": [{\"name\": \"F\", \"kind\": \"function\", \"expression\": \"(){ let Q=datatable(A:long,B:string)[2,@\\\"x]y\\\"]; Q }\", \"body\": \"Q\"}, {\"name\": \"Q\", \"kind\": \"let\", \"expression\": \"datatable(A:long,B:string)[2,@\\\"x]y\\\"]\", \"body\": \"datatable(A:long,B:string)[2,@\\\"x]y\\\"]\"}], \"chain\": [0, 1], \"columns\": [{\"Name\": \"A\", \"Type\": \"long\"}, {\"Name\": \"B\", \"Type\": \"string\"}], \"field\": \"A\", \"grouped\": false}, {\"name\": \"obfuscated\", \"query\": \"let F=(){ let Q=datatable(A:long,B:string)[2,h\\\"x]y\\\"]; Q }; F() | where A == 2\", \"source\": \"datatable(A:long,B:string)[2,h\\\"x]y\\\"]\", \"declarations\": [{\"name\": \"F\", \"kind\": \"function\", \"expression\": \"(){ let Q=datatable(A:long,B:string)[2,h\\\"x]y\\\"]; Q }\", \"body\": \"Q\"}, {\"name\": \"Q\", \"kind\": \"let\", \"expression\": \"datatable(A:long,B:string)[2,h\\\"x]y\\\"]\", \"body\": \"datatable(A:long,B:string)[2,h\\\"x]y\\\"]\"}], \"chain\": [0, 1], \"columns\": [{\"Name\": \"A\", \"Type\": \"long\"}, {\"Name\": \"B\", \"Type\": \"string\"}], \"field\": \"A\", \"grouped\": false}, {\"name\": \"obfuscated-verbatim\", \"query\": \"let F=(){ let Q=datatable(A:long,B:string)[2,H@'x]y']; Q }; F() | where A == 2\", \"source\": \"datatable(A:long,B:string)[2,H@'x]y']\", \"declarations\": [{\"name\": \"F\", \"kind\": \"function\", \"expression\": \"(){ let Q=datatable(A:long,B:string)[2,H@'x]y']; Q }\", \"body\": \"Q\"}, {\"name\": \"Q\", \"kind\": \"let\", \"expression\": \"datatable(A:long,B:string)[2,H@'x]y']\", \"body\": \"datatable(A:long,B:string)[2,H@'x]y']\"}], \"chain\": [0, 1], \"columns\": [{\"Name\": \"A\", \"Type\": \"long\"}, {\"Name\": \"B\", \"Type\": \"string\"}], \"field\": \"A\", \"grouped\": false}, {\"name\": \"backtick\", \"query\": \"let F=(){ let Q=datatable(A:long,B:string)[2,```x]y```]; Q }; F() | where A == 2\", \"source\": \"datatable(A:long,B:string)[2,```x]y```]\", \"declarations\": [{\"name\": \"F\", \"kind\": \"function\", \"expression\": \"(){ let Q=datatable(A:long,B:string)[2,```x]y```]; Q }\", \"body\": \"Q\"}, {\"name\": \"Q\", \"kind\": \"let\", \"expression\": \"datatable(A:long,B:string)[2,```x]y```]\", \"body\": \"datatable(A:long,B:string)[2,```x]y```]\"}], \"chain\": [0, 1], \"columns\": [{\"Name\": \"A\", \"Type\": \"long\"}, {\"Name\": \"B\", \"Type\": \"string\"}], \"field\": \"A\", \"grouped\": false}, {\"name\": \"triple-double\", \"query\": \"let F=(){ let Q=datatable(A:long,B:string)[2,\\\"\\\"\\\"x]y\\\"\\\"\\\"]; Q }; F() | where A == 2\", \"source\": \"datatable(A:long,B:string)[2,\\\"\\\"\\\"x]y\\\"\\\"\\\"]\", \"declarations\": [{\"name\": \"F\", \"kind\": \"function\", \"expression\": \"(){ let Q=datatable(A:long,B:string)[2,\\\"\\\"\\\"x]y\\\"\\\"\\\"]; Q }\", \"body\": \"Q\"}, {\"name\": \"Q\", \"kind\": \"let\", \"expression\": \"datatable(A:long,B:string)[2,\\\"\\\"\\\"x]y\\\"\\\"\\\"]\", \"body\": \"datatable(A:long,B:string)[2,\\\"\\\"\\\"x]y\\\"\\\"\\\"]\"}], \"chain\": [0, 1], \"columns\": [{\"Name\": \"A\", \"Type\": \"long\"}, {\"Name\": \"B\", \"Type\": \"string\"}], \"field\": \"A\", \"grouped\": false}, {\"name\": \"adjacent\", \"query\": \"let F=(){ let Q=datatable(A:long,B:string)[2,\\\"x]y\\\" // join\\n \\\"z\\\"]; Q }; F() | where A == 2\", \"source\": \"datatable(A:long,B:string)[2,\\\"x]y\\\" // join\\n \\\"z\\\"]\", \"declarations\": [{\"name\": \"F\", \"kind\": \"function\", \"expression\": \"(){ let Q=datatable(A:long,B:string)[2,\\\"x]y\\\" // join\\n \\\"z\\\"]; Q }\", \"body\": \"Q\"}, {\"name\": \"Q\", \"kind\": \"let\", \"expression\": \"datatable(A:long,B:string)[2,\\\"x]y\\\" // join\\n \\\"z\\\"]\", \"body\": \"datatable(A:long,B:string)[2,\\\"x]y\\\" // join\\n \\\"z\\\"]\"}], \"chain\": [0, 1], \"columns\": [{\"Name\": \"A\", \"Type\": \"long\"}, {\"Name\": \"B\", \"Type\": \"string\"}], \"field\": \"A\", \"grouped\": false}, {\"name\": \"escaped\", \"query\": \"let F=(){ let Q=datatable(A:long,B:string)[2,\\\"x]\\\\\\\"y\\\"]; Q }; F() | where A == 2\", \"source\": \"datatable(A:long,B:string)[2,\\\"x]\\\\\\\"y\\\"]\", \"declarations\": [{\"name\": \"F\", \"kind\": \"function\", \"expression\": \"(){ let Q=datatable(A:long,B:string)[2,\\\"x]\\\\\\\"y\\\"]; Q }\", \"body\": \"Q\"}, {\"name\": \"Q\", \"kind\": \"let\", \"expression\": \"datatable(A:long,B:string)[2,\\\"x]\\\\\\\"y\\\"]\", \"body\": \"datatable(A:long,B:string)[2,\\\"x]\\\\\\\"y\\\"]\"}], \"chain\": [0, 1], \"columns\": [{\"Name\": \"A\", \"Type\": \"long\"}, {\"Name\": \"B\", \"Type\": \"string\"}], \"field\": \"A\", \"grouped\": false}, {\"name\": \"first-string\", \"query\": \"let F=(){ let Q=datatable(B:string,A:long)[\\\"x]y\\\",2]; Q }; F() | where A == 2\", \"source\": \"datatable(B:string,A:long)[\\\"x]y\\\",2]\", \"declarations\": [{\"name\": \"F\", \"kind\": \"function\", \"expression\": \"(){ let Q=datatable(B:string,A:long)[\\\"x]y\\\",2]; Q }\", \"body\": \"Q\"}, {\"name\": \"Q\", \"kind\": \"let\", \"expression\": \"datatable(B:string,A:long)[\\\"x]y\\\",2]\", \"body\": \"datatable(B:string,A:long)[\\\"x]y\\\",2]\"}], \"chain\": [0, 1], \"columns\": [{\"Name\": \"B\", \"Type\": \"string\"}, {\"Name\": \"A\", \"Type\": \"long\"}], \"field\": \"A\", \"grouped\": false}, {\"name\": \"quoted\", \"query\": \"let F=(){ let ['Q space']=datatable(['A space']:long,['B space']:string)[2,\\\"x]y\\\"]; ['Q space'] }; F() | where ['A space'] == 2\", \"source\": \"datatable(['A space']:long,['B space']:string)[2,\\\"x]y\\\"]\", \"declarations\": [{\"name\": \"F\", \"kind\": \"function\", \"expression\": \"(){ let ['Q space']=datatable(['A space']:long,['B space']:string)[2,\\\"x]y\\\"]; ['Q space'] }\", \"body\": \"['Q space']\"}, {\"name\": \"['Q space']\", \"kind\": \"let\", \"expression\": \"datatable(['A space']:long,['B space']:string)[2,\\\"x]y\\\"]\", \"body\": \"datatable(['A space']:long,['B space']:string)[2,\\\"x]y\\\"]\"}], \"chain\": [0, 1], \"columns\": [{\"Name\": \"A space\", \"Type\": \"long\"}, {\"Name\": \"B space\", \"Type\": \"string\"}], \"field\": \"A space\", \"grouped\": false}, {\"name\": \"unicode-trivia\", \"query\": \"// \u00e9\u6e90 before\\nlet F=(){ let Q=datatable(A:long,B:string) // schema\\n [2,\\\"\u00e9]\u6e90\\\"]; Q }; F() | where A == 2\", \"source\": \"datatable(A:long,B:string) // schema\\n [2,\\\"\u00e9]\u6e90\\\"]\", \"declarations\": [{\"name\": \"F\", \"kind\": \"function\", \"expression\": \"(){ let Q=datatable(A:long,B:string) // schema\\n [2,\\\"\u00e9]\u6e90\\\"]; Q }\", \"body\": \"Q\"}, {\"name\": \"Q\", \"kind\": \"let\", \"expression\": \"datatable(A:long,B:string) // schema\\n [2,\\\"\u00e9]\u6e90\\\"]\", \"body\": \"datatable(A:long,B:string) // schema\\n [2,\\\"\u00e9]\u6e90\\\"]\"}], \"chain\": [0, 1], \"columns\": [{\"Name\": \"A\", \"Type\": \"long\"}, {\"Name\": \"B\", \"Type\": \"string\"}], \"field\": \"A\", \"grouped\": false}]"
const splitTokenJSON = "{\"query\": \"// \u00e9\u6e90 before\\nlet F=(){ let Q=datatable(A:long,B:string) // schema\\n [2,\\\"\u00e9]\u6e90\\\"]; Q }; F() | where A == 2\", \"data\": \"[2,\\\"\u00e9]\u6e90\\\"]\", \"start\": 67, \"stop\": 75, \"line\": 3, \"column\": 1, \"tail\": [{\"text\": \";\", \"rune_start\": 76, \"rune_stop\": 76, \"line\": 3, \"column\": 10}, {\"text\": \"Q\", \"rune_start\": 78, \"rune_stop\": 78, \"line\": 3, \"column\": 12}, {\"text\": \"}\", \"rune_start\": 80, \"rune_stop\": 80, \"line\": 3, \"column\": 14}, {\"text\": \";\", \"rune_start\": 81, \"rune_stop\": 81, \"line\": 3, \"column\": 15}, {\"text\": \"F\", \"rune_start\": 83, \"rune_stop\": 83, \"line\": 3, \"column\": 17}, {\"text\": \"(\", \"rune_start\": 84, \"rune_stop\": 84, \"line\": 3, \"column\": 18}, {\"text\": \")\", \"rune_start\": 85, \"rune_stop\": 85, \"line\": 3, \"column\": 19}, {\"text\": \"|\", \"rune_start\": 87, \"rune_stop\": 87, \"line\": 3, \"column\": 21}, {\"text\": \"where\", \"rune_start\": 89, \"rune_stop\": 93, \"line\": 3, \"column\": 23}, {\"text\": \"A\", \"rune_start\": 95, \"rune_stop\": 95, \"line\": 3, \"column\": 29}, {\"text\": \"==\", \"rune_start\": 97, \"rune_stop\": 98, \"line\": 3, \"column\": 31}, {\"text\": \"2\", \"rune_start\": 100, \"rune_stop\": 100, \"line\": 3, \"column\": 34}]}"

var splitFalseQueries = []string{"let Q=\"datatable(A:long)[x]y]\"; Q", "T | project [datatable(A:long)]", "T | extend X=bag[\"x]y\"]", "T | extend X=f(\"datatable(A:long)[2, x]\")", "let F=(Q:string){Q}; T", "externaldata(A:long)[\"x]y\"]", "datatable(A:long)[\n2\n]", "T | extend X=obj.datatable"}
var splitMalformedQueries = []string{"let F=(){ let Q=datatable(A:long,B:string)[2,\"x]y\"; Q }; F() | where A == 2", "let F=(){ let Q=datatable(A:,B:string)[2,\"x]y\"]; Q }; F() | where A == 2", "let F=(){ let Q=datatable(A:long,B:string)[2,\"x]y\"] Q }; F() | where A == 2", "let F=(){ let Q=datatable(A:long,B:string)[2,\"x]y\"]; Q }junk; F() | where A == 2"}

// These independent controls cover only the private structural reuse boundary.
func TestLocalConstructorSplitTokenExtentIdentity(t *testing.T) {
	q := `datatable(A:long,B:string)[2,"x]y"] | where A == 2`
	makeStream := func(auth bool) (*antlr.CommonTokenStream, *parseBudget) {
		b, c := newParseBudget(context.Background(), defaultParseLimits())
		t.Cleanup(c)
		listener := &errorListener{budget: b}
		f := preflight
		if auth {
			f = preflightAuthoredSource
		}
		return f(q, b, true, listener), b
	}
	stream, budget := makeStream(true)
	owner := authoredConstructorProofs(stream, budget)
	if owner == nil || len(owner.input.constructorExtents) != 1 {
		t.Fatal("missing original proof")
	}
	original := owner.input.constructorExtents[0]
	check := func(o *constructorExtentOwner, external bool) bool {
		if o == nil {
			return false
		}
		end, ok := o.end(0, 9, 25, 26, external)
		return ok && end == len(`datatable(A:long,B:string)[2,"x]y"]`)
	}
	if !check(owner, false) {
		t.Fatal("same-stream proof missed")
	}
	other, otherBudget := makeStream(true)
	defaultStream, defaultBudget := makeStream(false)
	if authoredConstructorProofs(defaultStream, defaultBudget) != nil {
		t.Fatal("default acquired proof")
	}
	for _, name := range []string{"wrong-input", "wrong-stream", "wrong-budget", "transplanted-keyword", "transplanted-data", "wrong-index", "wrong-keyword", "wrong-open", "wrong-close", "wrong-data-start", "wrong-data-end", "absent", "external"} {
		t.Run(name, func(t *testing.T) {
			copyOwner := *owner
			record := original
			owner.input.constructorExtents = []constructorExtentProof{record}
			defer func() { owner.input.constructorExtents = []constructorExtentProof{original} }()
			external := false
			switch name {
			case "wrong-input":
				copyOwner.input = other.GetTokenSource().GetInputStream().(*budgetCharStream)
			case "wrong-stream":
				copyOwner.stream = other
			case "wrong-budget":
				copyOwner.budget = otherBudget
			case "transplanted-keyword":
				owner.input.constructorExtents[0].keyword = other.Get(0)
			case "transplanted-data":
				owner.input.constructorExtents[0].data = other.Get(original.data.GetTokenIndex())
			case "wrong-index":
				old := original.data.GetTokenIndex()
				original.data.SetTokenIndex(0)
				defer original.data.SetTokenIndex(old)
			case "wrong-keyword":
				owner.input.constructorExtents[0].offset++
			case "wrong-open":
				owner.input.constructorExtents[0].openAt++
			case "wrong-close":
				owner.input.constructorExtents[0].closeAt++
			case "wrong-data-start":
				owner.input.constructorExtents[0].dataStart++
			case "wrong-data-end":
				owner.input.constructorExtents[0].dataEnd++
			case "absent":
				owner.input.constructorExtents = nil
			case "external":
				external = true
			}
			if check(&copyOwner, external) {
				t.Fatal("untrusted extent reused")
			}
		})
	}
	// Generic construction remains a scanner-only fallback, even with authored tokens.
	generic := authoredDataSourcePatterns(q, budget, stream.GetAllTokens())
	if generic.constructorProofs != nil {
		t.Fatal("generic acquired proof")
	}
	fallback := authoredDataSourcePatterns(`datatable(A:long)[2]`, budget)
	if fallback.constructorProofs != nil || len(fallback.spans) == 0 {
		t.Fatal("generic fallback changed")
	}
}
