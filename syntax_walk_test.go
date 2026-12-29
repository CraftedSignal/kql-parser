package kql

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/antlr4-go/antlr/v4"
)

const nestedLocalFunctionQuery = `let IsPositive = (n:long) { let threshold = 0; n > threshold };
Events
| where IsPositive(Score)`

type syntaxWalkRecorder struct {
	BaseKQLParserListener
	events     []string
	starts     []int
	source     string
	cancel     context.CancelFunc
	panicValue any
}

func (r *syntaxWalkRecorder) EnterEveryRule(ctx antlr.ParserRuleContext) {
	r.events = append(r.events, "rule:"+ctx.GetText())
}

func (r *syntaxWalkRecorder) EnterLetStatement(ctx *LetStatementContext) {
	r.events = append(r.events, "let:"+ctx.GetText())
	if ctx.LPAREN() != nil && ctx.Expression() != nil {
		r.events = append(r.events, "direct-scalar:"+ctx.Expression().GetText())
		r.recordSource("direct-source:", ctx.Expression())
	}
}

func (r *syntaxWalkRecorder) EnterFunctionBody(ctx *FunctionBodyContext) {
	r.events = append(r.events, "body:"+ctx.GetText())
	if expression := ctx.Expression(); expression != nil {
		r.events = append(r.events, "scalar-body:"+expression.GetText())
		r.recordSource("scalar-source:", expression)
	}
	if r.cancel != nil {
		r.cancel()
	}
	if r.panicValue != nil {
		panic(r.panicValue)
	}
}

func (r *syntaxWalkRecorder) recordSource(prefix string, expression IExpressionContext) {
	if expression == nil || r.source == "" {
		return
	}
	start, stop := expression.GetStart().GetStart(), expression.GetStop().GetStop()
	if start >= 0 && stop >= start {
		r.events = append(r.events, prefix+string([]rune(r.source)[start:stop+1]))
	}
}

func TestWalkSyntaxContextAdmitsDirectScalarFunctionBodies(t *testing.T) {
	cases := []struct {
		name, query, body, call string
	}{
		{"F compact", `let F=(x:long){x+1}; print result=F(2)`, "x+1", "F(2)"},
		{"F spaced", `let F=(x:long){x + 1}; print result=F(2)`, "x + 1", "F(2)"},
		{"abs compact", `let abs=(x:long){x+1}; print result=abs(2)`, "x+1", "abs(2)"},
		{"abs spaced", `let abs=(x:long){x + 1}; print result=abs(2)`, "x + 1", "abs(2)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := &syntaxWalkRecorder{source: tc.query}
			if err := WalkSyntaxContext(context.Background(), tc.query, recorder); err != nil {
				t.Fatalf("WalkSyntaxContext: %v", err)
			}
			for _, want := range []string{"parameter:x:long", "direct-scalar:" + strings.ReplaceAll(tc.body, " ", ""), "direct-source:" + tc.body, "call:" + tc.call, "exit-query"} {
				if !containsEvent(recorder.events, want) {
					t.Errorf("missing native event %q in %v", want, recorder.events)
				}
			}
		})
	}
}

func TestWalkSyntaxContextRejectsIncompleteScalarFunctionBodies(t *testing.T) {
	for _, query := range []string{
		`let F=(x:long){x+}; print result=F(2)`,
		`let F=(x:long){x+1}; print result=F(`,
	} {
		recorder := &syntaxWalkRecorder{}
		err := WalkSyntaxContext(context.Background(), query, recorder)
		if !errors.Is(err, ErrInvalidSyntax) {
			t.Errorf("WalkSyntaxContext(%q) error = %v, want ErrInvalidSyntax", query, err)
		}
		if len(recorder.events) != 0 {
			t.Errorf("malformed query exposed callbacks before rejection: %v", recorder.events)
		}
	}
}

func TestNativeFunctionBodyDirectTabularAccessorControls(t *testing.T) {
	for _, tc := range []struct{ query, body string }{
		{`let f=(t:(a:string), v:long=1){t | take v}; T`, `t | take v`},
		{`let N=(s:string){tolower(s)}; T`, `tolower(s)`},
	} {
		query := tc.query
		parser := NewKQLParser(antlr.NewCommonTokenStream(NewKQLLexer(antlr.NewInputStream(query)), antlr.TokenDefaultChannel))
		listener := &errorListener{}
		parser.RemoveErrorListeners()
		parser.AddErrorListener(listener)
		tree := parser.Query()
		if len(listener.errors) != 0 {
			t.Fatalf("native syntax for %q: %v", query, listener.errors)
		}
		if len(tree.AllStatement()) != 1 {
			t.Fatalf("query %q statements = %d, want 1", query, len(tree.AllStatement()))
		}
		let := tree.Statement(0).LetStatement()
		if let.TabularExpression() == nil || let.FunctionBody() != nil {
			t.Errorf("query %q lost direct tabular accessor (tabular=%v body=%v)", query, let.TabularExpression() != nil, let.FunctionBody() != nil)
			continue
		}
		tabular := let.TabularExpression()
		start, stop := tabular.GetStart().GetStart(), tabular.GetStop().GetStop()
		if start < 0 || stop < start || string([]rune(query)[start:stop+1]) != tc.body {
			t.Errorf("query %q direct tabular span differs from authored body %q", query, tc.body)
		}
	}
}

func (r *syntaxWalkRecorder) EnterFunctionBodyLet(ctx *FunctionBodyLetContext) {
	r.events = append(r.events, "local:"+ctx.Identifier().GetText()+":"+ctx.GetText())
}

func (r *syntaxWalkRecorder) EnterFunctionParameter(ctx *FunctionParameterContext) {
	r.events = append(r.events, "parameter:"+ctx.Identifier().GetText()+":"+ctx.TypeSpecifier().GetText())
}

func (r *syntaxWalkRecorder) EnterComparisonExpression(ctx *ComparisonExpressionContext) {
	r.events = append(r.events, "comparison:"+ctx.GetText())
}

func (r *syntaxWalkRecorder) EnterFunctionCall(ctx *FunctionCallContext) {
	r.events = append(r.events, "call:"+ctx.Identifier().GetText()+"("+ctx.ArgumentList().GetText()+")")
	r.starts = append(r.starts, ctx.GetStart().GetStart())
}

func (r *syntaxWalkRecorder) ExitQuery(*QueryContext) {
	r.events = append(r.events, "exit-query")
}

func TestWalkSyntaxContextPreservesNativeFunctionStructureAndRuneOffsets(t *testing.T) {
	prefix := "// λ\r\n"
	query := prefix + nestedLocalFunctionQuery
	recorder := &syntaxWalkRecorder{}
	if err := WalkSyntaxContext(context.Background(), query, recorder); err != nil {
		t.Fatalf("WalkSyntaxContext: %v", err)
	}
	want := []string{
		"let:letIsPositive=(n:long){letthreshold=0;n>threshold}",
		"parameter:n:long",
		"body:{letthreshold=0;n>threshold}",
		"local:threshold:letthreshold=0;",
		"comparison:n>threshold",
		"call:IsPositive(Score)",
		"exit-query",
	}
	for _, event := range want {
		if !containsEvent(recorder.events, event) {
			t.Fatalf("missing native event %q in %v", event, recorder.events)
		}
	}
	if got, want := len(recorder.starts), 1; got != want {
		t.Fatalf("function call count = %d, want %d", got, want)
	}
	wantStart := len([]rune(prefix + nestedLocalFunctionQuery[:strings.Index(nestedLocalFunctionQuery, "IsPositive(Score)")]))
	if recorder.starts[0] != wantStart {
		t.Fatalf("call rune offset = %d, want authored offset %d", recorder.starts[0], wantStart)
	}
	if !strings.Contains(strings.Join(recorder.events, "\n"), "rule:") {
		t.Fatal("embedded generic listener callback was not preserved")
	}
}

func containsEvent(events []string, want string) bool {
	for _, event := range events {
		if event == want {
			return true
		}
	}
	return false
}

func TestWalkSyntaxContextPreservesSimpleAndChainedFunctionStructure(t *testing.T) {
	cases := []struct {
		name  string
		query string
		want  []string
	}{
		{
			name:  "simple function",
			query: `let IsPositive = (n:long) { n > 0 }; T | where IsPositive(X)`,
			want:  []string{"parameter:n:long", "direct-scalar:n>0", "comparison:n>0", "call:IsPositive(X)"},
		},
		{
			name:  "chained local lets",
			query: `let F = (n:long) { let firstLocal = n; let secondLocal = firstLocal; secondLocal > 0 }; T | where F(X)`,
			want:  []string{"body:{letfirstLocal=n;letsecondLocal=firstLocal;secondLocal>0}", "local:firstLocal:letfirstLocal=n;", "local:secondLocal:letsecondLocal=firstLocal;", "scalar-source:secondLocal > 0", "comparison:secondLocal>0", "call:F(X)"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := &syntaxWalkRecorder{source: tc.query}
			if err := WalkSyntaxContext(context.Background(), tc.query, recorder); err != nil {
				t.Fatalf("WalkSyntaxContext: %v", err)
			}
			for _, event := range tc.want {
				if !containsEvent(recorder.events, event) {
					t.Errorf("missing native event %q in %v", event, recorder.events)
				}
			}
		})
	}
}

func TestNativeOrdinaryParenthesizedScalarLetIsNotFunctionHeader(t *testing.T) {
	const query = `let A=(1+2); Root | where X==3`
	parser := NewKQLParser(antlr.NewCommonTokenStream(NewKQLLexer(antlr.NewInputStream(query)), antlr.TokenDefaultChannel))
	listener := &errorListener{}
	parser.RemoveErrorListeners()
	parser.AddErrorListener(listener)
	tree := parser.Query()
	if len(listener.errors) != 0 || len(tree.AllStatement()) != 1 {
		t.Fatalf("ordinary scalar let parse errors=%v statements=%d", listener.errors, len(tree.AllStatement()))
	}
	let := tree.Statement(0).LetStatement()
	if let.LPAREN() != nil || let.Expression() == nil {
		t.Fatalf("ordinary scalar let has function-header shape: LPAREN=%v expression=%v", let.LPAREN() != nil, let.Expression() != nil)
	}
}

func TestWalkSyntaxContextRejectsInvalidInputBeforeCallbacks(t *testing.T) {
	tooManyBytes := strings.Repeat(" ", defaultParseLimits().maxInputBytes+1)
	tooManyTokens := strings.Repeat("T|where X==1;", defaultParseLimits().maxTokens/8+1)
	tooDeep := "T|where X==" + strings.Repeat("(", defaultParseLimits().maxNestingDepth+1) + "1" + strings.Repeat(")", defaultParseLimits().maxNestingDepth+1)
	cases := []struct {
		name         string
		query        string
		wantSyntax   bool
		wantResource bool
	}{
		{name: "malformed function", query: "let F=(n:long){ n > }; T", wantSyntax: true},
		{name: "incomplete tail", query: "T | where X ==", wantSyntax: true},
		{name: "invalid UTF-8", query: string([]byte{'T', 0xff}), wantSyntax: true},
		{name: "input bytes", query: tooManyBytes, wantResource: true},
		{name: "tokens", query: tooManyTokens, wantResource: true},
		{name: "nesting", query: tooDeep, wantResource: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := &syntaxWalkRecorder{}
			err := WalkSyntaxContext(context.Background(), tc.query, recorder)
			if err == nil {
				t.Fatal("WalkSyntaxContext unexpectedly succeeded")
			}
			if got := errors.Is(err, ErrInvalidSyntax); got != tc.wantSyntax {
				t.Fatalf("errors.Is(error, ErrInvalidSyntax) = %t, want %t (error %v)", got, tc.wantSyntax, err)
			}
			if got := errors.Is(err, ErrSyntaxResource); got != tc.wantResource {
				t.Fatalf("errors.Is(error, ErrSyntaxResource) = %t, want %t (error %v)", got, tc.wantResource, err)
			}
			if len(recorder.events) != 0 {
				t.Fatalf("callbacks ran before rejection: %v", recorder.events)
			}
		})
	}
}

func TestWalkSyntaxContextContextAndListenerFailureOwnership(t *testing.T) {
	t.Run("pre-canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		recorder := &syntaxWalkRecorder{}
		err := WalkSyntaxContext(ctx, nestedLocalFunctionQuery, recorder)
		if !errors.Is(err, context.Canceled) || !errors.Is(err, ErrSyntaxResource) {
			t.Fatalf("error = %v, want both ErrSyntaxResource and context.Canceled", err)
		}
		if len(recorder.events) != 0 {
			t.Fatalf("callbacks ran before cancellation: %v", recorder.events)
		}
	})
	t.Run("deadline", func(t *testing.T) {
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		recorder := &syntaxWalkRecorder{}
		err := WalkSyntaxContext(ctx, nestedLocalFunctionQuery, recorder)
		if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, ErrSyntaxResource) {
			t.Fatalf("error = %v, want both ErrSyntaxResource and context.DeadlineExceeded", err)
		}
		if len(recorder.events) != 0 {
			t.Fatalf("callbacks ran before deadline rejection: %v", recorder.events)
		}
	})
	t.Run("mid-walk cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		recorder := &syntaxWalkRecorder{cancel: cancel}
		err := WalkSyntaxContext(ctx, nestedLocalFunctionQuery, recorder)
		if !errors.Is(err, context.Canceled) || !errors.Is(err, ErrSyntaxResource) {
			t.Fatalf("error = %v, want both ErrSyntaxResource and context.Canceled", err)
		}
		if containsEvent(recorder.events, "exit-query") {
			t.Fatalf("completed callback observed after cancellation: %v", recorder.events)
		}
	})
	t.Run("listener panic propagates", func(t *testing.T) {
		want := errors.New("caller listener panic")
		recorder := &syntaxWalkRecorder{panicValue: want}
		defer func() {
			if got := recover(); got != want {
				t.Fatalf("panic = %v, want original panic %v", got, want)
			}
		}()
		_ = WalkSyntaxContext(context.Background(), nestedLocalFunctionQuery, recorder)
	})
	t.Run("nil listener", func(t *testing.T) {
		if err := WalkSyntaxContext(context.Background(), nestedLocalFunctionQuery, nil); err == nil {
			t.Fatal("nil listener accepted")
		}
	})
}

func TestWalkSyntaxContextIndependentExpectationRejectsCorruptedSummary(t *testing.T) {
	recorder := &syntaxWalkRecorder{}
	if err := WalkSyntaxContext(context.Background(), nestedLocalFunctionQuery, recorder); err != nil {
		t.Fatalf("WalkSyntaxContext: %v", err)
	}
	corrupted := append([]string(nil), recorder.events...)
	for i, event := range corrupted {
		if event == "local:threshold:letthreshold=0;" {
			corrupted[i] = "local:threshold:letthreshold=1;"
		}
	}
	want := []string{"parameter:n:long", "body:{letthreshold=0;n>threshold}", "local:threshold:letthreshold=0;", "comparison:n>threshold", "call:IsPositive(Score)"}
	if !allEventsPresent(recorder.events, want) {
		t.Fatal("independent expectation rejected unmodified summary")
	}
	if allEventsPresent(corrupted, want) {
		t.Fatal("independent expectation accepted deliberately corrupted local value")
	}
}

func allEventsPresent(events, want []string) bool {
	for _, event := range want {
		if !containsEvent(events, event) {
			return false
		}
	}
	return true
}

func TestWalkSyntaxContextBudgetAbortIdentity(t *testing.T) {
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	root := parseKQLQuery(nestedLocalFunctionQuery, budget)
	if root == nil {
		t.Fatal("control query did not parse")
	}
	budget.limits.maxWork = budget.work
	listener := &syntaxWalkRecorder{}
	err := (&syntaxWalkListener{KQLParserListener: listener, budget: budget}).walk(root)
	if err == nil || !strings.Contains(err.Error(), "work budget") || !errors.Is(err, ErrSyntaxResource) {
		t.Fatalf("walk error = %v, want shared work budget abort classified as ErrSyntaxResource", err)
	}
}
