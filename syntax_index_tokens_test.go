package kql

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

// These expectations describe only the public syntax tree, source spans and
// failure behavior of WalkSyntaxContext. They make no binding or runtime claim.
type syntaxIndexRecorder struct {
	BaseKQLParserListener
	snapshots []syntaxIndexSnapshot
	all       int
}

type syntaxIndexSnapshot struct {
	text, expression, sourceText string
	children                     []string
	start, stop                  int
	line, column                 int
	inputSize                    int
	sameInput, sameSourcePair    bool
	samePublisher                bool
	followingText                string
	followingStart               int
	followingLine, followingCol  int
	followingType                int
}

func (r *syntaxIndexRecorder) EnterEveryRule(ctx antlr.ParserRuleContext) {
	r.all++
}
func (r *syntaxIndexRecorder) EnterPostfixOperator(ctx *PostfixOperatorContext) {
	if ctx.LBRACKET() != nil && ctx.Expression() != nil && ctx.RBRACKET() != nil {
		start, stop := ctx.GetStart(), ctx.GetStop()
		input := start.GetInputStream()
		inputText := ""
		inputSize := 0
		if input != nil {
			inputSize = input.Size()
			inputText = input.GetText(0, inputSize-1)
		}
		r.snapshots = append(r.snapshots, syntaxIndexSnapshot{
			text: ctx.GetText(), expression: ctx.Expression().GetText(),
			start: start.GetStart(), stop: stop.GetStop(), line: start.GetLine(), column: start.GetColumn(),
			sourceText: inputText, inputSize: inputSize,
			sameInput:      input != nil && input == stop.GetInputStream(),
			sameSourcePair: start.GetSource() != nil && start.GetSource() == stop.GetSource(),
			samePublisher:  start.GetTokenSource() != nil && start.GetTokenSource() == stop.GetTokenSource(),
			children:       syntaxIndexChildObservations(ctx.Expression()),
		})
	}
}

func (r *syntaxIndexRecorder) ExitPostfixOperator(ctx *PostfixOperatorContext) {
	if ctx.LBRACKET() == nil || ctx.Expression() == nil || ctx.RBRACKET() == nil || len(r.snapshots) == 0 {
		return
	}
	stopToken := ctx.GetStop()
	if stopToken == nil {
		return
	}
	next := ctx.GetParser().GetTokenStream().Get(stopToken.GetTokenIndex() + 1)
	if next == nil || next.GetTokenType() == antlr.TokenEOF {
		return
	}
	snapshot := &r.snapshots[len(r.snapshots)-1]
	snapshot.followingText = next.GetText()
	snapshot.followingType = next.GetTokenType()
	snapshot.followingStart = next.GetStart()
	snapshot.followingLine = next.GetLine()
	snapshot.followingCol = next.GetColumn()
}

func syntaxIndexChildObservations(tree antlr.Tree) []string {
	var observations []string
	var visit func(antlr.Tree)
	visit = func(node antlr.Tree) {
		switch typed := node.(type) {
		case antlr.ParserRuleContext:
			observations = append(observations, fmt.Sprintf("rule:%d", typed.GetRuleIndex()))
		case antlr.TerminalNode:
			token := typed.GetSymbol()
			observations = append(observations, fmt.Sprintf("token:%d:%q@%d:%d:%d", token.GetTokenType(), token.GetText(), token.GetStart(), token.GetLine(), token.GetColumn()))
		}
		for i := 0; i < node.GetChildCount(); i++ {
			visit(node.GetChild(i))
		}
	}
	visit(tree)
	return observations
}

func TestWalkSyntaxContextIndexesNativeDynamicPostfixExpressions(t *testing.T) {
	query := "// λ\r\nlet F=(s:string){let parts=split(s, \",\"); tostring(parts[0])};\r\nlet G=(parts:dynamic,index:long){tostring(parts[index])};\r\nlet H=(parts:dynamic,n:long){tostring(parts[\r\n  n - 2\r\n])};\r\nlet I=(d:dynamic){tostring(d[\"key\"]) };\r\nlet J=(d:dynamic){tostring(d[0][\"key\"]) };\r\nEvents"
	r := &syntaxIndexRecorder{}
	if err := WalkSyntaxContext(context.Background(), query, r); err != nil {
		t.Fatalf("WalkSyntaxContext rejected documented scalar postfix syntax: %v", err)
	}
	want := []string{"[0]", "[index]", "[n-2]", `["key"]`, "[0]", `["key"]`}
	wantSpan := []string{"[0]", "[index]", "[\r\n  n - 2\r\n]", `["key"]`, "[0]", `["key"]`}
	wantExpression := []string{"0", "index", "n-2", `"key"`, "0", `"key"`}
	if len(r.snapshots) != len(want) {
		t.Fatalf("typed index count = %d, want %d", len(r.snapshots), len(want))
	}
	for i, snapshot := range r.snapshots {
		if got := snapshot.text; got != want[i] {
			t.Errorf("postfix[%d] = %q, want %q", i, got, want[i])
		}
		if snapshot.expression != wantExpression[i] {
			t.Errorf("postfix[%d] Expression = %q, want %q", i, snapshot.expression, wantExpression[i])
		}
		start, stop := snapshot.start, snapshot.stop
		if line, col := syntaxIndexLineColumn([]rune(query), start); snapshot.line != line || snapshot.column != col {
			t.Errorf("postfix[%d] start coordinate = %d:%d, want %d:%d", i, snapshot.line, snapshot.column, line, col)
		}
		if got := string([]rune(query)[start : stop+1]); got != wantSpan[i] {
			t.Errorf("postfix[%d] source span = %q, want exact authored %q", i, got, wantSpan[i])
		}
	}
}

func syntaxIndexLineColumn(source []rune, offset int) (int, int) {
	line, column := 1, 0
	for _, r := range source[:offset] {
		if r == '\n' {
			line, column = line+1, 0
		} else if r != '\r' {
			column++
		}
	}
	return line, column
}

func TestWalkSyntaxContextKeepsQuotedNamesAndConstructorRoles(t *testing.T) {
	for _, query := range []string{`['quoted table']`, `['quoted table'].['quoted member']`, `datatable(x:dynamic)[]`, `datatable(x:string)["payload"]`, `let ['G'] = entity_group [T]; Events`} {
		t.Run(query, func(t *testing.T) {
			r := &syntaxIndexRecorder{}
			if err := WalkSyntaxContext(context.Background(), query, r); err != nil {
				t.Fatalf("WalkSyntaxContext: %v", err)
			}
		})
	}
}

func TestWalkSyntaxContextPublisherInputStaysAtOriginalSource(t *testing.T) {
	query := "// λ before\r\nprint d[0] /* hidden after */\r\n"
	budget, stop := newParseBudget(context.Background(), defaultParseLimits())
	stream := preflightConfigured(query, budget, true, &errorListener{budget: budget}, false, true, &kqlSelectorPreflight{})
	defer stop()
	runes := []rune(query)
	for i, token := range stream.GetAllTokens() {
		publishedInput := token.GetInputStream()
		publisherInput := token.GetTokenSource().GetInputStream()
		if publishedInput == nil || publisherInput == nil || publishedInput != publisherInput {
			t.Errorf("token %d %q has inconsistent token/publisher input identities: token=%T publisher=%T", i, token.GetText(), publishedInput, publisherInput)
			continue
		}
		if got := publishedInput.GetText(0, publishedInput.Size()-1); got != query || publishedInput.Size() != len(runes) {
			t.Errorf("token %d %q input = size %d text %q, want full source size %d text %q", i, token.GetText(), publishedInput.Size(), got, len(runes), query)
		}
	}
}

func TestWalkSyntaxContextCapturesTypedIndexChildrenAndFollowingCoordinates(t *testing.T) {
	query := "// λ\r\nprint d[0], e[index], f[strlen(\"x\")], g[n-2], h[\r\n  0\r\n]\r\n"
	r := &syntaxIndexRecorder{}
	if err := WalkSyntaxContext(context.Background(), query, r); err != nil {
		t.Fatalf("WalkSyntaxContext: %v", err)
	}
	if len(r.snapshots) != 5 {
		t.Fatalf("index snapshots=%d, want five", len(r.snapshots))
	}
	checks := []struct {
		wantText, wantExpression string
		wantRules                []int
		wantTerminal             string
		terminalByteAt           int
	}{
		{"[0]", "0", []int{KQLParserRULE_literal}, fmt.Sprintf("token:%d:%q", KQLLexerINT_NUMBER, "0"), strings.Index(query, "[0]") + 1},
		{"[index]", "index", []int{KQLParserRULE_identifier}, fmt.Sprintf("token:%d:%q", KQLLexerIDENTIFIER, "index"), strings.Index(query, "[index]") + 1},
		{"[strlen(\"x\")]", `strlen("x")`, []int{KQLParserRULE_functionCall, KQLParserRULE_literal}, fmt.Sprintf("token:%d:%q", KQLLexerSTRING_LITERAL, `"x"`), strings.Index(query, `"x"`)},
		{"[n-2]", "n-2", []int{KQLParserRULE_additiveExpression, KQLParserRULE_identifier, KQLParserRULE_literal}, fmt.Sprintf("token:%d:%q", KQLLexerMINUS, "-"), strings.Index(query, "n-2") + 1},
		{"[0]", "0", []int{KQLParserRULE_literal}, fmt.Sprintf("token:%d:%q", KQLLexerINT_NUMBER, "0"), strings.LastIndex(query, "\r\n  0") + len("\r\n  ")},
	}
	for i, want := range checks {
		got := r.snapshots[i]
		if got.text != want.wantText || got.expression != want.wantExpression {
			t.Errorf("snapshot %d text/expression=%q/%q, want %q/%q", i, got.text, got.expression, want.wantText, want.wantExpression)
		}
		for _, rule := range want.wantRules {
			if !containsSyntaxIndexObservation(got.children, fmt.Sprintf("rule:%d", rule)) {
				t.Errorf("snapshot %d children %v missing typed rule %d", i, got.children, rule)
			}
		}
		terminalOffset := len([]rune(query[:want.terminalByteAt]))
		terminalLine, terminalColumn := syntaxIndexLineColumn([]rune(query), terminalOffset)
		expectedTerminal := fmt.Sprintf("%s@%d:%d:%d", want.wantTerminal, terminalOffset, terminalLine, terminalColumn)
		if !containsSyntaxIndexObservation(got.children, expectedTerminal) {
			t.Errorf("snapshot %d children %v missing typed terminal coordinate %q", i, got.children, expectedTerminal)
		}
	}
	followingQuery := "// λ\r\nlet F=(d:dynamic){tostring(d[\r\n  0\r\n] + 1)};\r\nEvents"
	following := &syntaxIndexRecorder{}
	if err := WalkSyntaxContext(context.Background(), followingQuery, following); err != nil {
		t.Fatalf("following-token query: %v", err)
	}
	if len(following.snapshots) != 1 || following.snapshots[0].followingType != KQLLexerPLUS || following.snapshots[0].followingText != "+" {
		t.Fatalf("following token snapshot=%+v, want PLUS after multiline index", following.snapshots)
	}
	next := following.snapshots[0]
	line, col := syntaxIndexLineColumn([]rune(followingQuery), next.followingStart)
	if next.followingLine != line || next.followingCol != col {
		t.Fatalf("following token coordinates=%d:%d, want %d:%d", next.followingLine, next.followingCol, line, col)
	}
}

func containsSyntaxIndexObservation(observations []string, expected string) bool {
	for _, observation := range observations {
		if observation == expected {
			return true
		}
	}
	return false
}

func containsSyntaxIndexObservationPrefix(observations []string, prefix string) bool {
	for _, observation := range observations {
		if strings.HasPrefix(observation, prefix) {
			return true
		}
	}
	return false
}

func TestWalkSyntaxContextContinuationPreservesActualTokenRoles(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		wantType    int
		wantText    string
	}{
		{"scalar selector", `print d["key"]`, KQLLexerLBRACKET, `[`},
		{"constructor payload quoted token", `datatable(x:string)["payload"]`, KQLLexerQUOTED_IDENTIFIER, `["payload"]`},
		{"materialized hint source name", `T | as hint.materialized=true ["source name"]`, KQLLexerQUOTED_IDENTIFIER, `["source name"]`},
		{"entity group open", `let G = entity_group [T]; Events`, KQLLexerENTITY_GROUP_OPEN, `[`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			budget, stop := newParseBudget(context.Background(), defaultParseLimits())
			defer stop()
			stream := preflightConfigured(tc.query, budget, true, &errorListener{budget: budget}, false, true)
			found := false
			for _, token := range stream.GetAllTokens() {
				if token.GetText() == tc.wantText && token.GetTokenType() == tc.wantType {
					found = true
				}
			}
			if !found {
				t.Fatalf("token stream did not preserve role %q as kind %d", tc.wantText, tc.wantType)
			}
		})
	}
}

func TestWalkSyntaxContextNestedConstructorRoleClosesInOrder(t *testing.T) {
	query := `toscalar(datatable(x:long)[1])`
	budget, stop := newParseBudget(context.Background(), defaultParseLimits())
	defer stop()
	stream := preflightConfigured(query, budget, true, &errorListener{budget: budget}, false, false)
	roles := &selectorTokenRoles{}
	closed := 0
	var observed []string
	for _, token := range stream.GetAllTokens() {
		observed = append(observed, fmt.Sprintf("%d:%s", token.GetTokenType(), token.GetText()))
		roles.observePublished(token, budget)
		if token.GetTokenType() != KQLLexerRPAREN {
			continue
		}
		closed++
		if closed == 1 && !roles.lastClosedConstructor {
			t.Fatal("outer datatable closing parenthesis lost constructor role")
		}
		if closed == 2 && roles.lastClosedConstructor {
			t.Fatal("nested dynamic call inherited datatable constructor role")
		}
	}
	if closed != 2 {
		t.Fatalf("observed %d closing parentheses, want constructor and nested call; tokens=%v", closed, observed)
	}
}

func TestWalkSyntaxContextContinuationResourceControls(t *testing.T) {
	query := `print d[0]`
	limits := defaultParseLimits()
	budget, stop := newParseBudget(context.Background(), limits)
	source := newNativeSyntaxSource(query, budget)
	lexer := NewKQLLexer(source.fullInput)
	owner := &budgetLexer{Lexer: lexer, budget: budget, charge: true, source: query, syntaxIndex: true}
	owner.syntaxCursor = newSyntaxTokenCursor(source, lexer, &errorListener{budget: budget})
	for !owner.syntaxCursor.continuation {
		owner.NextToken()
	}
	budget.limits.maxWork = budget.work
	workPanic := captureSyntaxIndexPanic(func() { owner.NextToken() })
	stop()
	if abort, ok := workPanic.(budgetAbort); !ok || !strings.Contains(abort.err.Error(), "work budget") || !owner.syntaxCursor.continuation {
		t.Fatalf("continuation work abort=%v entered=%v, want work-budget rejection after continuation entry", workPanic, owner.syntaxCursor.continuation)
	}

	depthLimits := defaultParseLimits()
	depthLimits.maxNestingDepth = 1
	depthBudget, depthStop := newParseBudget(context.Background(), depthLimits)
	depthQuery := `print d[x[1]]`
	depthSource := newNativeSyntaxSource(depthQuery, depthBudget)
	depthLexer := NewKQLLexer(depthSource.fullInput)
	depthOwner := &budgetLexer{Lexer: depthLexer, budget: depthBudget, charge: true, source: depthQuery, syntaxIndex: true}
	depthOwner.syntaxCursor = newSyntaxTokenCursor(depthSource, depthLexer, &errorListener{budget: depthBudget})
	for !depthOwner.syntaxCursor.continuation {
		depthOwner.NextToken()
	}
	depthPanic := captureSyntaxIndexPanic(func() {
		for {
			if depthOwner.NextToken().GetTokenType() == antlr.TokenEOF {
				return
			}
		}
	})
	depthStop()
	if abort, ok := depthPanic.(budgetAbort); !ok || !strings.Contains(abort.err.Error(), "nesting depth") || !depthOwner.syntaxCursor.continuation || len(depthOwner.delimiters) != 1 {
		t.Fatalf("nested continuation depth abort=%v entered=%v depth=%d, want depth rejection inside continuation", depthPanic, depthOwner.syntaxCursor.continuation, len(depthOwner.delimiters))
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancelBudget, cancelStop := newParseBudget(ctx, defaultParseLimits())
	cancelSource := newNativeSyntaxSource(query, cancelBudget)
	cancelLexer := NewKQLLexer(cancelSource.fullInput)
	cancelOwner := &budgetLexer{Lexer: cancelLexer, budget: cancelBudget, charge: true, source: query, syntaxIndex: true}
	cancelOwner.syntaxCursor = newSyntaxTokenCursor(cancelSource, cancelLexer, &errorListener{budget: cancelBudget})
	for !cancelOwner.syntaxCursor.continuation {
		cancelOwner.NextToken()
	}
	cancel()
	cancelPanic := captureSyntaxIndexPanic(func() { cancelOwner.NextToken() })
	cancelStop()
	if abort, ok := cancelPanic.(budgetAbort); !ok || !errors.Is(abort.err, context.Canceled) || !cancelOwner.syntaxCursor.continuation {
		t.Fatalf("continuation cancellation abort=%v entered=%v, want context cancellation after entry", cancelPanic, cancelOwner.syntaxCursor.continuation)
	}
}

func captureSyntaxIndexPanic(run func()) (value any) {
	defer func() { value = recover() }()
	run()
	return nil
}

func TestWalkSyntaxContextRejectsMalformedNativeDynamicPostfix(t *testing.T) {
	for _, index := range []string{"[]", "[", "[1+]", "[1", "[[1]", `["key"+]`} {
		t.Run(index, func(t *testing.T) {
			query := "let F=(d:dynamic){tostring(d" + index + ")}; Events"
			r := &syntaxIndexRecorder{}
			err := WalkSyntaxContext(context.Background(), query, r)
			if !errors.Is(err, ErrInvalidSyntax) {
				t.Fatalf("error = %v, want ErrInvalidSyntax", err)
			}
			if r.all != 0 {
				t.Fatalf("published callbacks from invalid query: %d", r.all)
			}
		})
	}
	query := `let F=(d:dynamic){tostring(d[0]) + }; Events`
	err := WalkSyntaxContext(context.Background(), query, &syntaxIndexRecorder{})
	if !errors.Is(err, ErrInvalidSyntax) || strings.Contains(err.Error(), "resource") {
		t.Fatalf("malformed tail error = %v, want syntax failure", err)
	}
	for _, malformed := range []string{`print d[0 /* unterminated]`, `print d[strlen("unterminated)]`} {
		if err := WalkSyntaxContext(context.Background(), malformed, &syntaxIndexRecorder{}); !errors.Is(err, ErrInvalidSyntax) {
			t.Errorf("malformed lexical-boundary query %q error=%v, want ErrInvalidSyntax", malformed, err)
		}
	}
}

func TestWalkSyntaxContextIndexResourceControls(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := WalkSyntaxContext(ctx, `let F=(d:dynamic){tostring(d[0])}; Events`, &syntaxIndexRecorder{}); !errors.Is(err, context.Canceled) || !errors.Is(err, ErrSyntaxResource) {
		t.Fatalf("canceled index parse = %v, want resource failure wrapping context.Canceled", err)
	}
	query := `let F=(d:dynamic){tostring(d[0])}; Events`
	for _, limits := range []parseLimits{
		func() parseLimits { l := defaultParseLimits(); l.maxTokens = 2; return l }(),
		func() parseLimits { l := defaultParseLimits(); l.maxNestingDepth = 1; return l }(),
		func() parseLimits { l := defaultParseLimits(); l.maxWork = 10; return l }(),
	} {
		budget, stop := newParseBudget(context.Background(), limits)
		var root IQueryContext
		err := runSyntaxParse(query, budget, &root)
		stop()
		if err == nil || !errors.Is(err, ErrSyntaxResource) || root != nil {
			t.Fatalf("limits %+v: root=%T err=%v, want resource rejection with no tree", limits, root, err)
		}
	}
	frameLimits := defaultParseLimits()
	frameLimits.maxNestingDepth = 0
	frameBudget, stop := newParseBudget(context.Background(), frameLimits)
	var frameRoot IQueryContext
	err := runSyntaxParse(`T | where X[0] == 1`, frameBudget, &frameRoot)
	stop()
	if err == nil || !errors.Is(err, ErrSyntaxResource) || frameRoot != nil {
		t.Fatalf("nested fragment frames: root=%T err=%v, want bounded resource rejection", frameRoot, err)
	}
}

func TestWalkSyntaxContextContinuationKeepsLineCommentState(t *testing.T) {
	for _, tc := range []struct {
		name      string
		query     string
		wantErr   bool
		wantIndex string
	}{
		{name: "comment closes only at newline", query: "let F=(d:dynamic){tostring(d[0 // ] + 1\n])}; Events", wantIndex: "0"},
		{name: "comment consumes apparent close", query: "let F=(d:dynamic){tostring(d[0 // ] + 1])}; Events", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &syntaxIndexRecorder{}
			err := WalkSyntaxContext(context.Background(), tc.query, r)
			if tc.wantErr {
				if !errors.Is(err, ErrInvalidSyntax) || r.all != 0 {
					t.Fatalf("err=%v callbacks=%d, want invalid syntax with zero callbacks", err, r.all)
				}
				return
			}
			if err != nil {
				t.Fatalf("WalkSyntaxContext: %v", err)
			}
			if len(r.snapshots) != 1 || r.snapshots[0].expression != tc.wantIndex {
				t.Fatalf("postfix expressions = %v, want one index %q", syntaxIndexExpressions(r.snapshots), tc.wantIndex)
			}
		})
	}
}

func TestWalkSyntaxContextContinuationKeepsBlockCommentAndStringState(t *testing.T) {
	for _, tc := range []struct {
		name, query, wantExpr string
	}{
		{name: "string bracket", query: `let F=(d:dynamic){tostring(d[strlen("]")])}; Events`, wantExpr: `strlen("]")`},
		{name: "block comment bracket", query: `let F=(d:dynamic){tostring(d[0 /* ] */ + 1])}; Events`, wantExpr: "0+1"},
		{name: "escaped quote and bracket", query: `print d[strlen(@"a""]b")]`, wantExpr: `strlen(@"a""]b")`},
		{name: "multiline string and bracket", query: "print d[strlen(\"\"\"a\n]b\"\"\")]", wantExpr: "strlen(\"\"\"a\n]b\"\"\")"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &syntaxIndexRecorder{}
			if err := WalkSyntaxContext(context.Background(), tc.query, r); err != nil {
				t.Fatalf("WalkSyntaxContext: %v", err)
			}
			if len(r.snapshots) != 1 || r.snapshots[0].expression != tc.wantExpr {
				t.Fatalf("postfix expressions = %v, want %q", syntaxIndexExpressions(r.snapshots), tc.wantExpr)
			}
		})
	}
}

func TestWalkSyntaxContextContinuationPreservesNestedSpansAndSource(t *testing.T) {
	query := "// λ\r\nlet F=(d:dynamic,p:dynamic,n:long){tostring(d[p[0]][(n-2)])};\r\nlet G=(d:dynamic){tostring(d[\r\n  0\r\n])};\r\nEvents"
	r := &syntaxIndexRecorder{}
	if err := WalkSyntaxContext(context.Background(), query, r); err != nil {
		t.Fatalf("WalkSyntaxContext: %v", err)
	}
	want := []string{"[p[0]]", "[0]", "[(n-2)]", "[\r\n  0\r\n]"}
	if len(r.snapshots) != len(want) {
		t.Fatalf("postfix count = %d, want %d: %v", len(r.snapshots), len(want), syntaxIndexExpressions(r.snapshots))
	}
	runes := []rune(query)
	for i, snap := range r.snapshots {
		if got := string(runes[snap.start : snap.stop+1]); got != want[i] {
			t.Errorf("postfix[%d] span=%q want %q", i, got, want[i])
		}
		line, col := syntaxIndexLineColumn(runes, snap.start)
		if snap.line != line || snap.column != col {
			t.Errorf("postfix[%d] coordinates=%d:%d want %d:%d", i, snap.line, snap.column, line, col)
		}
		if snap.inputSize != len(runes) || snap.sourceText != query || !snap.sameInput || !snap.sameSourcePair {
			t.Errorf("postfix[%d] token input is not the original full source", i)
		}
		if !snap.samePublisher {
			t.Errorf("postfix[%d] tokens do not share the stable publisher", i)
		}
	}
}

func TestWalkSyntaxContextContinuationTokenBoundaryIsExact(t *testing.T) {
	query := "print d[0]"
	probeBudget, probeStop := newParseBudget(context.Background(), defaultParseLimits())
	probeStream := preflightConfigured(query, probeBudget, true, &errorListener{budget: probeBudget}, false, true, &kqlSelectorPreflight{})
	wantKinds := []int{KQLLexerPRINT, KQLLexerIDENTIFIER, KQLLexerLBRACKET, KQLLexerINT_NUMBER, KQLLexerRBRACKET, antlr.TokenEOF}
	probeTokens := probeStream.GetAllTokens()
	if len(probeTokens) != len(wantKinds) {
		t.Fatalf("published token count = %d, want five non-EOF tokens and EOF", len(probeTokens)-1)
	}
	for i, token := range probeTokens {
		if token.GetTokenType() != wantKinds[i] || token.GetChannel() != antlr.TokenDefaultChannel {
			t.Errorf("published token[%d] = type %d channel %d text %q, want type %d on default channel", i, token.GetTokenType(), token.GetChannel(), token.GetText(), wantKinds[i])
		}
	}
	probeStop()
	for _, tc := range []struct {
		maxTokens int
		wantErr   bool
	}{{maxTokens: 5}, {maxTokens: 4, wantErr: true}} {
		limits := defaultParseLimits()
		limits.maxTokens = tc.maxTokens
		budget, stop := newParseBudget(context.Background(), limits)
		var root IQueryContext
		err := runSyntaxParse(query, budget, &root)
		stop()
		if tc.wantErr {
			if root != nil || !errors.Is(err, ErrSyntaxResource) {
				t.Errorf("maxTokens=%d root=%T err=%v, want atomic resource rejection", tc.maxTokens, root, err)
			}
			continue
		}
		if err != nil || root == nil || budget.tokens != 5 {
			t.Errorf("maxTokens=%d root=%T err=%v charged=%d, want success with 5 published tokens", tc.maxTokens, root, err, budget.tokens)
		}
	}
}

func syntaxIndexExpressions(snapshots []syntaxIndexSnapshot) []string {
	out := make([]string, 0, len(snapshots))
	for _, snapshot := range snapshots {
		out = append(out, snapshot.expression)
	}
	return out
}
