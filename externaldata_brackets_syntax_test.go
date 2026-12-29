package kql

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

// These public-path controls freeze the native syntax-tree boundary for
// externaldata URI lists. They make no claim about binding or data access.
type externalDataSyntaxRecorder struct {
	BaseKQLParserListener
	all       int
	external  []externalDataSyntaxSnapshot
	postfixes int
}

type externalDataSyntaxSnapshot struct {
	hasSchema, hasOpen, hasClose bool
	closeText, followingText     string
	closeStart, closeStop        int
	closeLine, closeColumn       int
	followingStart               int
	followingLine, followingCol  int
	listCommas                   int
	outerPipelineOperators       int
	outerListIsPostfix           bool
	uris                         []externalDataURISnapshot
}

type externalDataURISnapshot struct {
	text                      string
	start, stop, line, column int
	hasLiteral                bool
	tree                      string
	standardStrings           []string
	verbatimStrings           []string
	multilineStrings          []string
	compoundParts             [][]string
	identifiers               []string
	functionNames             []string
	positionalArguments       int
	expressionSource          string
	pipelineOperators         []string
	postfixExpressions        []string
	quotedReferenceTokens     []string
	parenthesized             bool
}

func (r *externalDataSyntaxRecorder) EnterEveryRule(antlr.ParserRuleContext) { r.all++ }
func (r *externalDataSyntaxRecorder) EnterExternalData(ctx *ExternalDataContext) {
	snapshot := externalDataSyntaxSnapshot{
		hasSchema: ctx.DatatableSchema() != nil,
		hasOpen:   ctx.LBRACKET() != nil,
		hasClose:  ctx.RBRACKET() != nil,
	}
	if _, ok := ctx.GetParent().(*PostfixOperatorContext); ok {
		snapshot.outerListIsPostfix = true
	}
	if open, close := ctx.LBRACKET(), ctx.RBRACKET(); open != nil && close != nil {
		for _, comma := range ctx.AllCOMMA() {
			index := comma.GetSymbol().GetTokenIndex()
			if index > open.GetSymbol().GetTokenIndex() && index < close.GetSymbol().GetTokenIndex() {
				snapshot.listCommas++
			}
		}
	}
	for _, uri := range ctx.AllExternalDataUri() {
		token := uri.GetStart()
		uriSnapshot := externalDataURISnapshot{
			text:          strings.Clone(uri.GetText()),
			start:         uri.GetStart().GetStart(),
			stop:          uri.GetStop().GetStop(),
			line:          token.GetLine(),
			column:        token.GetColumn(),
			hasLiteral:    uri.STRING_LITERAL() != nil || uri.VERBATIM_STRING() != nil,
			tree:          uri.ToStringTree(uri.GetParser().GetRuleNames(), uri.GetParser()),
			parenthesized: uri.GetStart().GetTokenType() == KQLParserLPAREN,
		}
		if uri.STRING_LITERAL() != nil {
			uriSnapshot.standardStrings = append(uriSnapshot.standardStrings, uri.STRING_LITERAL().GetText())
		}
		if uri.VERBATIM_STRING() != nil {
			uriSnapshot.verbatimStrings = append(uriSnapshot.verbatimStrings, uri.VERBATIM_STRING().GetText())
		}
		if uri.MULTILINE_STRING() != nil {
			uriSnapshot.multilineStrings = append(uriSnapshot.multilineStrings, uri.MULTILINE_STRING().GetText())
		}
		if expression := uri.Expression(); expression != nil {
			uriSnapshot.expressionSource = expression.GetText()
		}
		for _, operator := range uri.AllTabularOperator() {
			uriSnapshot.pipelineOperators = append(uriSnapshot.pipelineOperators, operator.GetStart().GetText())
		}
		collectExternalDataURIDetails(uri, &uriSnapshot)
		snapshot.uris = append(snapshot.uris, uriSnapshot)
	}
	if root := syntaxQueryRoot(ctx); root != nil {
		snapshot.outerPipelineOperators = countNativeTabularOperators(root) - countURIPipelineOperators(snapshot.uris)
	}
	if closeNode := ctx.RBRACKET(); closeNode != nil {
		close := closeNode.GetSymbol()
		snapshot.closeText = strings.Clone(close.GetText())
		snapshot.closeStart, snapshot.closeStop = close.GetStart(), close.GetStop()
		snapshot.closeLine, snapshot.closeColumn = close.GetLine(), close.GetColumn()
		if stream := ctx.GetParser().GetTokenStream(); stream != nil {
			if following := stream.Get(close.GetTokenIndex() + 1); following != nil {
				snapshot.followingText = strings.Clone(following.GetText())
				snapshot.followingStart = following.GetStart()
				snapshot.followingLine, snapshot.followingCol = following.GetLine(), following.GetColumn()
			}
		}
	}
	r.external = append(r.external, snapshot)
}

func syntaxQueryRoot(ctx antlr.Tree) antlr.Tree {
	for node := ctx; node != nil; node = node.GetParent() {
		if _, ok := node.(*QueryContext); ok {
			return node
		}
	}
	return nil
}

func countNativeTabularOperators(node antlr.Tree) int {
	count := 0
	var walk func(antlr.Tree)
	walk = func(current antlr.Tree) {
		if _, ok := current.(*TabularOperatorContext); ok {
			count++
		}
		for _, child := range current.GetChildren() {
			walk(child)
		}
	}
	walk(node)
	return count
}

func countURIPipelineOperators(uris []externalDataURISnapshot) int {
	count := 0
	for _, uri := range uris {
		count += len(uri.pipelineOperators)
	}
	return count
}

func collectExternalDataURIDetails(uri IExternalDataUriContext, snapshot *externalDataURISnapshot) {
	var walk func(antlr.Tree)
	walk = func(node antlr.Tree) {
		switch current := node.(type) {
		case *NativeCompoundStringLiteralContext:
			parts := make([]string, 0, current.GetChildCount())
			for _, child := range current.GetChildren() {
				if terminal, ok := child.(antlr.TerminalNode); ok {
					parts = append(parts, terminal.GetText())
				}
			}
			snapshot.compoundParts = append(snapshot.compoundParts, parts)
		case *IdentifierContext:
			snapshot.identifiers = append(snapshot.identifiers, current.GetText())
		case *PrimaryExpressionContext:
			if current.QUOTED_IDENTIFIER() != nil {
				snapshot.quotedReferenceTokens = append(snapshot.quotedReferenceTokens, current.QUOTED_IDENTIFIER().GetText())
			}
		case *FunctionCallContext:
			if current.Identifier() != nil {
				snapshot.functionNames = append(snapshot.functionNames, current.Identifier().GetText())
			}
		case *ArgumentContext:
			if current.ASSIGN() == nil {
				snapshot.positionalArguments++
			}
		case *PostfixOperatorContext:
			if current.LBRACKET() != nil && current.Expression() != nil {
				source := current.Expression().GetText()
				snapshot.postfixExpressions = append(snapshot.postfixExpressions, source)
			}
		}
		for _, child := range node.GetChildren() {
			walk(child)
		}
	}
	walk(uri)
}
func (r *externalDataSyntaxRecorder) EnterPostfixOperator(*PostfixOperatorContext) {
	r.postfixes++
}

func TestWalkSyntaxContextExternalDataURIListControls(t *testing.T) {
	positives := []struct {
		name, query string
		uris        []string
	}{
		{"prefix_none_double", `let T = externaldata (x:string) ["https://example.invalid/data.csv"]; T`, []string{`"https://example.invalid/data.csv"`}},
		{"prefix_none_single", `let T = externaldata (x:string) ['https://example.invalid/data.csv']; T`, []string{`'https://example.invalid/data.csv'`}},
		{"prefix_h_double", `let T = externaldata (x:string) [h"https://example.invalid/data.csv"]; T`, []string{`h"https://example.invalid/data.csv"`}},
		{"prefix_h_single", `let T = externaldata (x:string) [h'https://example.invalid/data.csv']; T`, []string{`h'https://example.invalid/data.csv'`}},
		{"prefix_H_double", `let T = externaldata (x:string) [H"https://example.invalid/data.csv"]; T`, []string{`H"https://example.invalid/data.csv"`}},
		{"prefix_H_single", `let T = externaldata (x:string) [H'https://example.invalid/data.csv']; T`, []string{`H'https://example.invalid/data.csv'`}},
		{"prefix_at_double", `let T = externaldata (x:string) [@"https://example.invalid/data.csv"]; T`, []string{`@"https://example.invalid/data.csv"`}},
		{"prefix_at_single", `let T = externaldata (x:string) [@'https://example.invalid/data.csv']; T`, []string{`@'https://example.invalid/data.csv'`}},
		{"prefix_h_at_double", `let T = externaldata (x:string) [h@"https://example.invalid/data.csv"]; T`, []string{`h@"https://example.invalid/data.csv"`}},
		{"prefix_h_at_single", `let T = externaldata (x:string) [h@'https://example.invalid/data.csv']; T`, []string{`h@'https://example.invalid/data.csv'`}},
		{"prefix_H_at_double", `let T = externaldata (x:string) [H@"https://example.invalid/data.csv"]; T`, []string{`H@"https://example.invalid/data.csv"`}},
		{"prefix_H_at_single", `let T = externaldata (x:string) [H@'https://example.invalid/data.csv']; T`, []string{`H@'https://example.invalid/data.csv'`}},
		{"two_uris_options", `let T = externaldata (x:string) ["https://example.invalid/a", h@'https://example.invalid/b'] with(format="csv", ignoreFirstRecord=true); T`, []string{`"https://example.invalid/a"`, `h@'https://example.invalid/b'`}},
		{"escaped_quote_brackets", `let T = externaldata (x:string) ["https://example.invalid/a\"[b]", @'https://example.invalid/a''b']; T`, []string{`"https://example.invalid/a\"[b]"`, `@'https://example.invalid/a''b'`}},
		{"line_comment_unicode_crlf", "let T = externaldata (x:string) [ // λ\r\n \"https://example.invalid/λ\" // end\r\n ]; T", []string{`"https://example.invalid/λ"`}},
	}
	for _, tc := range positives {
		t.Run(tc.name, func(t *testing.T) {
			r := &externalDataSyntaxRecorder{}
			if err := WalkSyntaxContext(context.Background(), tc.query, r); err != nil {
				t.Fatalf("WalkSyntaxContext: %v", err)
			}
			if len(r.external) != 1 {
				t.Fatalf("ExternalData contexts=%d, want one", len(r.external))
			}
			snapshot := r.external[0]
			if !snapshot.hasOpen || !snapshot.hasClose || !snapshot.hasSchema {
				t.Fatalf("externaldata tree lacks schema/list terminals: %+v", snapshot)
			}
			if got := len(snapshot.uris); got != len(tc.uris) {
				t.Fatalf("URI contexts=%d, want %d", got, len(tc.uris))
			}
			for i, uri := range snapshot.uris {
				if uri.text != tc.uris[i] || !uri.hasLiteral {
					t.Errorf("URI[%d] token=%q (literal=%t), want authored literal %q", i, uri.text, uri.hasLiteral, tc.uris[i])
				}
				start := strings.Index(tc.query, tc.uris[i])
				runeStart := -1
				if start >= 0 {
					runeStart = len([]rune(tc.query[:start]))
				}
				if runeStart < 0 || uri.start != runeStart || uri.stop != runeStart+len([]rune(tc.uris[i]))-1 {
					t.Errorf("URI[%d] rune span=%d..%d, want authored span beginning %d", i, uri.start, uri.stop, runeStart)
				}
				wantLine, wantColumn := syntaxIndexLineColumn([]rune(tc.query), runeStart)
				if uri.line != wantLine || uri.column != wantColumn {
					t.Errorf("URI[%d] source coordinate=%d:%d, want authored %d:%d", i, uri.line, uri.column, wantLine, wantColumn)
				}
			}
			closeByte := strings.LastIndex(tc.query, "]")
			closeRune := len([]rune(tc.query[:closeByte]))
			wantCloseLine, wantCloseColumn := syntaxIndexLineColumn([]rune(tc.query), closeRune)
			if snapshot.closeText != "]" || snapshot.closeStart != closeRune || snapshot.closeStop != closeRune || snapshot.closeLine != wantCloseLine || snapshot.closeColumn != wantCloseColumn {
				t.Errorf("closing bracket snapshot=%+v, want authored rune %d at %d:%d", snapshot, closeRune, wantCloseLine, wantCloseColumn)
			}
			if tc.name == "line_comment_unicode_crlf" {
				semiRelative := strings.Index(tc.query[closeByte+1:], ";")
				semiByte := closeByte + 1 + semiRelative
				semiRune := len([]rune(tc.query[:semiByte]))
				wantSemiLine, wantSemiColumn := syntaxIndexLineColumn([]rune(tc.query), semiRune)
				if snapshot.followingText != ";" || snapshot.followingStart != semiRune || snapshot.followingLine != wantSemiLine || snapshot.followingCol != wantSemiColumn {
					t.Errorf("following token=%q at %d:%d rune %d, want authored semicolon at %d:%d rune %d", snapshot.followingText, snapshot.followingLine, snapshot.followingCol, snapshot.followingStart, wantSemiLine, wantSemiColumn, semiRune)
				}
			}
			if r.postfixes != 0 {
				t.Errorf("externaldata list produced %d postfix operators", r.postfixes)
			}
		})
	}

	negatives := []struct{ name, query string }{
		{"unbracketed", `let T = externaldata (x:string) "https://example.invalid/data.csv"; T`},
		{"leading_comma", `let T = externaldata (x:string) [,"u"]; T`},
		{"double_comma", `let T = externaldata (x:string) ["u",,"v"]; T`},
		{"missing_close", `let T = externaldata (x:string) ["u"; T`},
		{"unterminated_string", `let T = externaldata (x:string) ["u]; T`},
		{"extra_close", `let T = externaldata (x:string) ["u"]]; T`},
		{"broken_option", `let T = externaldata (x:string) ["u"] with(format=); T`},
	}
	for _, tc := range negatives {
		t.Run(tc.name, func(t *testing.T) {
			r := &externalDataSyntaxRecorder{}
			if err := WalkSyntaxContext(context.Background(), tc.query, r); !errors.Is(err, ErrInvalidSyntax) {
				t.Fatalf("error=%v, want ErrInvalidSyntax", err)
			}
			if r.all != 0 {
				t.Fatalf("invalid input invoked %d listener callbacks", r.all)
			}
		})
	}
}

func TestWalkSyntaxContextExternalDataURIListResourceControls(t *testing.T) {
	query := `let T = externaldata (x:string) ["https://example.invalid/data.csv"]; T`
	cases := []struct {
		name   string
		ctx    context.Context
		limits parseLimits
		cause  error
	}{
		{"token", context.Background(), func() parseLimits { l := defaultParseLimits(); l.maxTokens = 2; return l }(), nil},
		{"work", context.Background(), func() parseLimits { l := defaultParseLimits(); l.maxWork = 10; return l }(), nil},
		{"nesting", context.Background(), func() parseLimits { l := defaultParseLimits(); l.maxNestingDepth = 0; return l }(), nil},
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	cases = append(cases, struct {
		name   string
		ctx    context.Context
		limits parseLimits
		cause  error
	}{"canceled", canceled, defaultParseLimits(), context.Canceled})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &externalDataSyntaxRecorder{}
			err := walkSyntaxContext(tc.ctx, query, r, tc.limits)
			if !errors.Is(err, ErrSyntaxResource) || (tc.cause != nil && !errors.Is(err, tc.cause)) {
				t.Fatalf("error=%v, want ErrSyntaxResource (cause %v)", err, tc.cause)
			}
			if errors.Is(err, ErrInvalidSyntax) || r.all != 0 {
				t.Fatalf("resource failure became syntax failure or invoked %d callbacks: %v", r.all, err)
			}
		})
	}
}
