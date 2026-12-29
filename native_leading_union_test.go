package kql

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

type nativeUnionNode struct {
	Kind   string `json:"kind"`
	Parent string `json:"parent"`
	Start  int    `json:"rune_start"`
	Stop   int    `json:"rune_stop_inclusive"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
}

type nativeUnionArm struct {
	Raw        string          `json:"raw"`
	UnionTable nativeUnionNode `json:"union_table"`
	TableName  nativeUnionNode `json:"table_name"`
}

type nativeUnionControl struct {
	ID                         string          `json:"id"`
	Query                      string          `json:"query"`
	Valid                      bool            `json:"expected_syntax_valid"`
	ExpectedError              json.RawMessage `json:"expected_error"`
	ExpectedRootCompletions    int             `json:"expected_root_completions"`
	ExpectedErrorNodeCallbacks *int            `json:"expected_error_node_callbacks"`
	ExpectedCallbacks          *struct {
		EnterEveryRule int `json:"enter_every_rule"`
		ExitEveryRule  int `json:"exit_every_rule"`
		Terminal       int `json:"terminal"`
		ErrorNode      int `json:"error_node"`
	} `json:"expected_callbacks"`
	ExpectedSyntaxResource     *bool            `json:"expected_syntax_resource"`
	UnionCount                 int              `json:"union_count"`
	Union                      *nativeUnionNode `json:"union"`
	UnionTables                *nativeUnionNode `json:"union_tables"`
	OrderedArms                []nativeUnionArm `json:"ordered_arms"`
	OwnerChain                 []string         `json:"owner_chain"`
	SourceUnionCount           *int             `json:"source_union_count"`
	SourceUnion                json.RawMessage  `json:"source_union"`
	SourceTableName            json.RawMessage  `json:"source_table_name"`
	SourceFunctionCall         json.RawMessage  `json:"source_function_call"`
	ImplicitInputOperators     json.RawMessage  `json:"implicit_input_operators"`
	DirectTabularOperatorCount *int             `json:"direct_tabular_operator_count"`
	Declaration                *struct {
		Kind                   string          `json:"kind"`
		Span                   []int           `json:"span"`
		UnionDirect            bool            `json:"union_direct"`
		FunctionHeaderLParen   []int           `json:"function_header_lparen"`
		FunctionHeaderRParen   []int           `json:"function_header_rparen"`
		LBrace                 []int           `json:"lbrace"`
		RBrace                 []int           `json:"rbrace"`
		FunctionParameterCount *int            `json:"function_parameter_count"`
		StatementSemicolon     []int           `json:"statement_semicolon"`
		Expression             json.RawMessage `json:"expression"`
		TabularExpression      json.RawMessage `json:"tabular_expression"`
		FunctionBody           json.RawMessage `json:"function_body"`
	} `json:"declaration"`
	RootSource *struct {
		Kind           string `json:"kind"`
		Raw            string `json:"raw"`
		Span           []int  `json:"span"`
		Line           int    `json:"line"`
		Column         int    `json:"column"`
		DirectTerminal string `json:"direct_terminal"`
	} `json:"root_source"`
	Pipe []int `json:"pipe"`
}

type nativeUnionFixture struct {
	Cases []nativeUnionControl `json:"cases"`
}

type nativeUnionSnapshot struct {
	Callbacks                 [4]int
	RootCompletions           int
	Unions                    []nativeUnionNode
	UnionTables               []nativeUnionNode
	Arms                      []nativeUnionArm
	OwnerChain                []string
	RootSource                *nativeUnionControlSource
	Declaration               *nativeUnionControlDeclaration
	Pipe                      []int
	SourceUnionCount          int
	DirectOperatorCount       int
	HasTabularExpression      bool
	HasImplicitInputOperators bool
	HasSourceUnion            bool
	HasSourceTableName        bool
	HasSourceFunctionCall     bool
}

type nativeUnionControlSource struct {
	Kind           string `json:"kind"`
	Raw            string `json:"raw"`
	Span           []int  `json:"span"`
	Line           int    `json:"line"`
	Column         int    `json:"column"`
	DirectTerminal string `json:"direct_terminal"`
}
type nativeUnionControlDeclaration struct {
	Kind                   string `json:"kind"`
	Span                   []int  `json:"span"`
	UnionDirect            bool   `json:"union_direct"`
	FunctionHeaderLParen   []int  `json:"function_header_lparen"`
	FunctionHeaderRParen   []int  `json:"function_header_rparen"`
	LBrace                 []int  `json:"lbrace"`
	RBrace                 []int  `json:"rbrace"`
	FunctionParameterCount *int   `json:"function_parameter_count"`
	StatementSemicolon     []int  `json:"statement_semicolon"`
	HasExpression          bool
	HasTabularExpression   bool
	HasFunctionBody        bool
}

type nativeUnionRecorder struct {
	BaseKQLParserListener
	nativeUnionSnapshot
	authoredRunes []rune
	snapshotError string
}

func (r *nativeUnionRecorder) EnterEveryRule(c antlr.ParserRuleContext) {
	r.Callbacks[0]++
}
func (r *nativeUnionRecorder) ExitEveryRule(antlr.ParserRuleContext) { r.Callbacks[1]++ }
func (r *nativeUnionRecorder) VisitTerminal(antlr.TerminalNode)      { r.Callbacks[2]++ }
func (r *nativeUnionRecorder) VisitErrorNode(antlr.ErrorNode)        { r.Callbacks[3]++ }
func (r *nativeUnionRecorder) ExitQuery(c *QueryContext) {
	r.RootCompletions++
	if te := c.TabularExpression(); te != nil {
		r.HasTabularExpression = true
		r.HasImplicitInputOperators = te.ImplicitInputOperators() != nil
		r.Pipe = make([]int, 0, len(te.AllPIPE()))
		for _, p := range te.AllPIPE() {
			r.Pipe = append(r.Pipe, p.GetSymbol().GetStart(), p.GetSymbol().GetStop())
		}
		if src := te.TabularSource(); src != nil {
			if u := src.UnionOperator(); u != nil {
				r.HasSourceUnion = true
				r.SourceUnionCount++
			}
			if n := src.TableName(); n != nil {
				r.HasSourceTableName = true
				r.RootSource = nativeSource(r.authoredRunes, "TableName", n, &r.snapshotError)
				if len(r.Unions) == 0 {
					r.OwnerChain = nativeRuleChain(n)
				}
			}
			if f := src.FunctionCall(); f != nil {
				r.HasSourceFunctionCall = true
				r.RootSource = nativeSource(r.authoredRunes, "FunctionCall", f, &r.snapshotError)
				if len(r.Unions) == 0 {
					r.OwnerChain = nativeRuleChain(f)
				}
			}
		}
		r.DirectOperatorCount = len(te.AllTabularOperator())
		if len(te.AllTabularOperator()) > 0 {
			if p := te.PIPE(0); p != nil {
				r.Pipe = []int{p.GetSymbol().GetStart(), p.GetSymbol().GetStop()}
			}
		}
	}
	if len(c.AllStatement()) > 0 {
		if l := c.Statement(0).LetStatement(); l != nil {
			sem := []int(nil)
			if c.Statement(0).SEMICOLON() != nil {
				sem = []int{c.Statement(0).SEMICOLON().GetSymbol().GetStart(), c.Statement(0).SEMICOLON().GetSymbol().GetStop()}
			}
			r.Declaration = &nativeUnionControlDeclaration{Kind: "LetStatement", Span: nodeSpan(l), UnionDirect: l.UnionOperator() != nil,
				FunctionHeaderLParen: terminalSpan(l.LPAREN()), FunctionHeaderRParen: terminalSpan(l.RPAREN()), LBrace: terminalSpan(l.LBRACE()), RBrace: terminalSpan(l.RBRACE()), StatementSemicolon: sem,
				HasExpression: l.Expression() != nil, HasTabularExpression: l.TabularExpression() != nil, HasFunctionBody: l.FunctionBody() != nil}
			if l.LPAREN() != nil {
				n := 0
				if fp := l.FunctionParameters(); fp != nil {
					n = len(fp.AllFunctionParameter())
				}
				r.Declaration.FunctionParameterCount = &n
			}
		}
	}
}
func nativeSource(source []rune, kind string, c antlr.ParserRuleContext, snapshotError *string) *nativeUnionControlSource {
	start, stop := c.GetStart(), c.GetStop()
	direct := ""
	if n, ok := c.(ITableNameContext); ok && n.QUOTED_IDENTIFIER() != nil {
		direct = "QUOTED_IDENTIFIER"
	}
	span := []int{start.GetStart(), stop.GetStop()}
	raw, ok := nativeAuthoredSlice(source, span[0], span[1])
	if !ok {
		*snapshotError = "root source rune interval outside authored query"
	}
	return &nativeUnionControlSource{Kind: kind, Raw: raw, Span: span, Line: start.GetLine(), Column: start.GetColumn(), DirectTerminal: direct}
}
func nativeAuthoredSlice(source []rune, start, stop int) (string, bool) {
	if start < 0 || stop < start || stop >= len(source) {
		return "", false
	}
	return string(source[start : stop+1]), true
}
func nodeSpan(c antlr.ParserRuleContext) []int {
	return []int{c.GetStart().GetStart(), c.GetStop().GetStop()}
}
func terminalSpan(n antlr.TerminalNode) []int {
	if n == nil {
		return nil
	}
	return []int{n.GetSymbol().GetStart(), n.GetSymbol().GetStop()}
}
func nativeNode(c antlr.ParserRuleContext) nativeUnionNode {
	parent := ""
	if p, ok := c.GetParent().(antlr.ParserRuleContext); ok {
		parent = nativeRuleName(p.GetRuleIndex())
	}
	s := c.GetStart()
	return nativeUnionNode{Kind: nativeRuleName(c.GetRuleIndex()), Parent: parent, Start: s.GetStart(), Stop: c.GetStop().GetStop(), Line: s.GetLine(), Column: s.GetColumn()}
}
func nativeRuleName(index int) string {
	n := KQLParserParserStaticData.RuleNames[index]
	if n == "" {
		return n
	}
	return string([]byte{n[0] - 32}) + n[1:]
}
func nativeRuleChain(c antlr.ParserRuleContext) []string {
	chain := []string{}
	for varNode := antlr.Tree(c); varNode != nil; varNode = varNode.GetParent() {
		if x, ok := varNode.(antlr.ParserRuleContext); ok {
			chain = append([]string{nativeRuleName(x.GetRuleIndex())}, chain...)
		}
	}
	return chain
}
func (r *nativeUnionRecorder) EnterUnionOperator(c *UnionOperatorContext) {
	r.Unions = append(r.Unions, nativeNode(c))
	r.OwnerChain = nativeRuleChain(c)
	if u := c.UnionTables(); u != nil {
		r.UnionTables = append(r.UnionTables, nativeNode(u))
		for _, a := range u.AllUnionTable() {
			start, stop := a.GetStart().GetStart(), a.GetStop().GetStop()
			raw, ok := nativeAuthoredSlice(r.authoredRunes, start, stop)
			if !ok {
				r.snapshotError = "union arm rune interval outside authored query"
			}
			r.Arms = append(r.Arms, nativeUnionArm{Raw: raw, UnionTable: nativeNode(a), TableName: nativeNode(a.TableName())})
		}
	}
}

func TestWalkSyntaxContextNativeLeadingUnionControls(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "native_leading_union_controls.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture nativeUnionFixture
	if err = json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, tc := range fixture.Cases {
		t.Run(tc.ID, func(t *testing.T) {
			r := &nativeUnionRecorder{authoredRunes: []rune(tc.Query)}
			err := WalkSyntaxContext(context.Background(), tc.Query, r)
			if r.snapshotError != "" {
				t.Fatalf("owned source snapshot failed: %s", r.snapshotError)
			}
			if len(tc.ExpectedError) == 0 {
				t.Fatal("fixture omits expected_error")
			}
			wantError := ""
			if string(tc.ExpectedError) != "null" {
				if err := json.Unmarshal(tc.ExpectedError, &wantError); err != nil {
					t.Fatalf("decode expected_error: %v", err)
				}
			}
			gotError := nativeSyntaxErrorName(err)
			if gotError != wantError {
				t.Fatalf("error identity=%q, want %q (err=%v)", gotError, wantError, err)
			}
			if r.RootCompletions != tc.ExpectedRootCompletions {
				t.Fatalf("root completions=%d, want %d", r.RootCompletions, tc.ExpectedRootCompletions)
			}
			if !tc.Valid {
				if tc.ExpectedSyntaxResource == nil {
					t.Fatal("fixture omits expected_syntax_resource")
				}
				gotResource := errors.Is(err, ErrSyntaxResource)
				if gotResource != *tc.ExpectedSyntaxResource {
					t.Fatalf("syntax resource identity=%t, want %t", gotResource, *tc.ExpectedSyntaxResource)
				}
				if tc.ExpectedCallbacks == nil {
					t.Fatal("fixture omits expected_callbacks")
				}
				wantCallbacks := [4]int{tc.ExpectedCallbacks.EnterEveryRule, tc.ExpectedCallbacks.ExitEveryRule, tc.ExpectedCallbacks.Terminal, tc.ExpectedCallbacks.ErrorNode}
				if r.Callbacks != wantCallbacks {
					t.Fatalf("invalid input callbacks=%v, want %v", r.Callbacks, wantCallbacks)
				}
				return
			}
			if err != nil {
				t.Fatalf("WalkSyntaxContext: %v", err)
			}
			if r.Callbacks[0] != r.Callbacks[1] {
				t.Fatalf("callback balance/root/error callbacks = %v/%d", r.Callbacks, r.RootCompletions)
			}
			if tc.ExpectedErrorNodeCallbacks == nil || r.Callbacks[3] != *tc.ExpectedErrorNodeCallbacks {
				t.Fatalf("error node callbacks=%d, want %v", r.Callbacks[3], tc.ExpectedErrorNodeCallbacks)
			}
			if len(r.Unions) != tc.UnionCount {
				t.Fatalf("union count=%d want %d", len(r.Unions), tc.UnionCount)
			}
			if tc.Union != nil && !reflect.DeepEqual(r.Unions[0], *tc.Union) {
				t.Errorf("union=%+v want %+v", r.Unions[0], *tc.Union)
			}
			if tc.UnionTables != nil && (len(r.UnionTables) != 1 || !reflect.DeepEqual(r.UnionTables[0], *tc.UnionTables)) {
				t.Errorf("union tables=%+v want %+v", r.UnionTables, tc.UnionTables)
			}
			if tc.OrderedArms != nil && !reflect.DeepEqual(r.Arms, tc.OrderedArms) {
				t.Errorf("ordered arms=%+v want %+v", r.Arms, tc.OrderedArms)
			}
			if tc.OwnerChain != nil && !reflect.DeepEqual(r.OwnerChain, tc.OwnerChain) {
				t.Errorf("owner chain=%v want %v", r.OwnerChain, tc.OwnerChain)
			}
			if tc.SourceUnionCount != nil && r.SourceUnionCount != *tc.SourceUnionCount {
				t.Errorf("source union count=%d want %d", r.SourceUnionCount, *tc.SourceUnionCount)
			}
			assertExpectedNull(t, tc.SourceUnion, r.HasSourceUnion, "source_union")
			assertExpectedNull(t, tc.SourceTableName, r.HasSourceTableName, "source_table_name")
			assertExpectedNull(t, tc.SourceFunctionCall, r.HasSourceFunctionCall, "source_function_call")
			assertExpectedNull(t, tc.ImplicitInputOperators, r.HasImplicitInputOperators, "implicit_input_operators")
			if tc.DirectTabularOperatorCount != nil && r.DirectOperatorCount != *tc.DirectTabularOperatorCount {
				t.Errorf("direct operators=%d want %d", r.DirectOperatorCount, *tc.DirectTabularOperatorCount)
			}
			if tc.RootSource != nil && !reflect.DeepEqual(r.RootSource, (*nativeUnionControlSource)(tc.RootSource)) {
				t.Errorf("root source=%+v want %+v", r.RootSource, tc.RootSource)
			}
			if tc.Declaration != nil && r.Declaration != nil {
				if r.Declaration.Kind != tc.Declaration.Kind || !reflect.DeepEqual(r.Declaration.Span, tc.Declaration.Span) || r.Declaration.UnionDirect != tc.Declaration.UnionDirect ||
					!reflect.DeepEqual(r.Declaration.FunctionHeaderLParen, tc.Declaration.FunctionHeaderLParen) || !reflect.DeepEqual(r.Declaration.FunctionHeaderRParen, tc.Declaration.FunctionHeaderRParen) ||
					!reflect.DeepEqual(r.Declaration.LBrace, tc.Declaration.LBrace) || !reflect.DeepEqual(r.Declaration.RBrace, tc.Declaration.RBrace) ||
					!reflect.DeepEqual(r.Declaration.FunctionParameterCount, tc.Declaration.FunctionParameterCount) || !reflect.DeepEqual(r.Declaration.StatementSemicolon, tc.Declaration.StatementSemicolon) {
					t.Errorf("declaration=%+v want kind=%s span=%v union_direct=%t function_header=(%v,%v) braces=(%v,%v) params=%v semicolon=%v", r.Declaration, tc.Declaration.Kind, tc.Declaration.Span, tc.Declaration.UnionDirect, tc.Declaration.FunctionHeaderLParen, tc.Declaration.FunctionHeaderRParen, tc.Declaration.LBrace, tc.Declaration.RBrace, tc.Declaration.FunctionParameterCount, tc.Declaration.StatementSemicolon)
				}
				assertExpectedNull(t, tc.Declaration.Expression, r.Declaration.HasExpression, "declaration.expression")
				assertExpectedNull(t, tc.Declaration.TabularExpression, r.Declaration.HasTabularExpression, "declaration.tabular_expression")
				assertExpectedNull(t, tc.Declaration.FunctionBody, r.Declaration.HasFunctionBody, "declaration.function_body")
			} else if tc.Declaration != nil {
				t.Error("declaration absent, but fixture expects a declaration")
			}
			if tc.Pipe != nil && !reflect.DeepEqual(r.Pipe, tc.Pipe) {
				t.Errorf("pipes=%v want %v", r.Pipe, tc.Pipe)
			}
		})
	}
}

func nativeSyntaxErrorName(err error) string {
	switch {
	case errors.Is(err, ErrInvalidSyntax):
		return "ErrInvalidSyntax"
	case errors.Is(err, ErrSyntaxResource):
		return "ErrSyntaxResource"
	case err == nil:
		return ""
	default:
		return "other"
	}
}

func assertExpectedNull(t *testing.T, expected json.RawMessage, actualPresent bool, field string) {
	t.Helper()
	if len(expected) == 0 {
		return
	}
	if string(expected) == "null" {
		if actualPresent {
			t.Errorf("%s is present, fixture expects null", field)
		}
		return
	}
	if !actualPresent {
		t.Errorf("%s is absent, fixture expects %s", field, expected)
	}
}
