package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

func TestKQLRedundantParenthesesInJoinInputsKeepAuthoredSources(t *testing.T) {
	tests := []struct {
		query          string
		wantSources    []string
		childFlowReady bool
	}{
		{`T | join ((B | where x == 1)) on Id`, []string{"T", "B"}, true},
		{`T | join (((B | where x == 1))) on Id`, []string{"T", "B"}, true},
		{`T | join ((union A,B)) on Id`, []string{"T", "A", "B"}, false},
		{`T | join ((B | where x == 1)) on Id | join ((C | where y == 2)) on Id`, []string{"T", "B", "C"}, true},
		{`T | join /* on fake */ ((B | where x == 1)) on Id`, []string{"T", "B"}, true},
		{`T | join ( /*pre*/ ((B | where x == 1)) /*post*/ ) on Id`, []string{"T", "B"}, true},
		{`T | join /* comment */ ((B | where x == 1)) on Id`, []string{"T", "B"}, true},
		{`T | join ( /*pre*/ ((B)) /*post*/ ) on Id`, []string{"T", "B"}, true},
		{`T | join /* option */ kind=inner /* operand */ ((B)) on Id`, []string{"T", "B"}, true},
	}
	for depth := 1; depth <= 5; depth++ {
		for _, input := range []struct {
			text           string
			wantSources    []string
			childFlowReady bool
		}{
			{`B | where x == 1`, []string{"T", "B"}, true},
			{`union A,B`, []string{"T", "A", "B"}, false},
		} {
			wrapped := strings.Repeat("(", depth) + input.text + strings.Repeat(")", depth)
			tests = append(tests, struct {
				query          string
				wantSources    []string
				childFlowReady bool
			}{`T | join ` + wrapped + ` on Id`, input.wantSources, input.childFlowReady})
		}
	}
	for _, test := range tests {
		query := test.query
		t.Run(query, func(t *testing.T) {
			for name, result := range map[string]*ParseResult{
				"extract": ExtractConditions(query),
				"context": ExtractConditionsContext(context.Background(), query),
			} {
				if len(result.Errors) != 0 {
					t.Fatalf("%s errors: %v", name, result.Errors)
				}
				if result.Dataflow == nil {
					t.Fatalf("%s missing dataflow", name)
				}
				for _, source := range test.wantSources {
					if !containsKQLTestString(result.DataSources, source) {
						var childSources []string
						if len(result.Joins) > 0 && result.Joins[0].Subsearch != nil {
							childSources = result.Joins[0].Subsearch.DataSources
						}
						t.Fatalf("%s missing data source %q: %v child=%v", name, source, result.DataSources, childSources)
					}
				}
				if len(result.Joins) == 0 {
					t.Fatalf("%s missing joins: %#v", name, result)
				}
				for i, join := range result.Joins {
					if join.Subsearch == nil {
						t.Fatalf("%s join %d has no subsearch", name, i)
					}
					if len(join.Subsearch.Errors) != 0 {
						t.Fatalf("%s child %d errors: %v", name, i, join.Subsearch.Errors)
					}
					if join.Subsearch.Dataflow == nil || test.childFlowReady && !join.Subsearch.Dataflow.Complete {
						t.Fatalf("%s child %d incomplete dataflow: %#v", name, i, join.Subsearch.Dataflow)
					}
				}
				raw, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				var restored ParseResult
				if err := json.Unmarshal(raw, &restored); err != nil || !reflect.DeepEqual(restored.DataSources, result.DataSources) {
					t.Fatalf("%s JSON restore: sources=%v err=%v", name, restored.DataSources, err)
				}
			}

			for name, result := range map[string]*SemanticQuery{
				"analyze": AnalyzeQuery(query),
				"context": AnalyzeQueryContext(context.Background(), query),
			} {
				if len(result.Errors) != 0 || result.Dataflow == nil {
					t.Fatalf("%s invalid semantic result: errors=%v dataflow=%#v", name, result.Errors, result.Dataflow)
				}
				for _, source := range test.wantSources {
					if !containsKQLTestString(result.DataSources, source) {
						t.Fatalf("%s missing semantic data source %q: %v", name, source, result.DataSources)
					}
				}
				if len(result.Joins) == 0 {
					t.Fatalf("%s missing joins", name)
				}
				for i, join := range result.Joins {
					if join.Subquery == nil || len(join.Subquery.Errors) != 0 {
						t.Fatalf("%s join %d subquery: %#v", name, i, join.Subquery)
					}
					if join.Subquery.Dataflow == nil || test.childFlowReady && !join.Subquery.Dataflow.Complete {
						t.Fatalf("%s join %d incomplete child flow: %#v", name, i, join.Subquery.Dataflow)
					}
				}
				raw, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				var restored SemanticQuery
				if err := json.Unmarshal(raw, &restored); err != nil || !reflect.DeepEqual(restored.DataSources, result.DataSources) {
					t.Fatalf("%s JSON restore: sources=%v err=%v", name, restored.DataSources, err)
				}
			}
		})
	}
}

func containsKQLTestString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestKQLRedundantJoinParenthesesPreserveOwnersAndBounds(t *testing.T) {
	query := `T | join ((B | where x == 1)) on Id | join (((C | where y == 2))) on Id`
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	source := newKQLMappedSource(query, budget)
	var whereSpans []string
	for _, occurrence := range source.Occurrences {
		if occurrence.Kind == "stage" && occurrence.Command == "where" {
			checkedKQLSpan(occurrence.Span, query)
			whereSpans = append(whereSpans, query[occurrence.Span.Start:occurrence.Span.End])
		}
	}
	if !reflect.DeepEqual(whereSpans, []string{"where x == 1", "where y == 2"}) {
		t.Fatalf("authored sibling stages: %q", whereSpans)
	}

	malformed := `T | join (((B | where x == 1)) on Id`
	if result := ExtractConditions(malformed); len(result.Errors) == 0 || len(result.DataSources) != 0 {
		t.Fatalf("malformed join recovered as source: %+v", result)
	}

	ctx, stop := context.WithCancel(context.Background())
	stop()
	if result := ExtractConditionsContext(ctx, query); len(result.Errors) == 0 || len(result.DataSources) != 0 {
		t.Fatalf("canceled extraction returned partial source: %+v", result)
	}

	limits := defaultParseLimits()
	limits.maxWork = 100
	if result := extractConditionsContext(context.Background(), query, limits); len(result.Errors) == 0 || len(result.DataSources) != 0 {
		t.Fatalf("bounded extraction returned partial source: %+v", result)
	}
}

func TestKQLCommentedJoinOperandsKeepAuthoredStageSpans(t *testing.T) {
	for _, query := range []string{
		`T | join /* on fake */ ((B | where x == 1)) on Id`,
		`T | join ( /*pre*/ ((B | where x == 1)) /*post*/ ) on Id`,
	} {
		budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
		source := newKQLMappedSource(query, budget)
		cancel()
		var joins, wheres []string
		for _, occurrence := range source.Occurrences {
			if occurrence.Kind != "stage" {
				continue
			}
			checkedKQLSpan(occurrence.Span, query)
			switch occurrence.Command {
			case "join":
				joins = append(joins, query[occurrence.Span.Start:occurrence.Span.End])
			case "where":
				wheres = append(wheres, query[occurrence.Span.Start:occurrence.Span.End])
			}
		}
		wantJoin := strings.SplitN(query, "|", 2)[1]
		wantJoin = strings.TrimSpace(wantJoin)
		if !reflect.DeepEqual(joins, []string{wantJoin}) || !reflect.DeepEqual(wheres, []string{"where x == 1"}) {
			t.Fatalf("%q join spans=%q where spans=%q", query, joins, wheres)
		}
	}
}

func TestKQLSourceEditsKeepRepeatedOwnersAndUnicode(t *testing.T) {
	query := `T | extend x="é" | extend x="é"`
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	src := newKQLMappedSource(query, budget)
	if len(src.Occurrences) != 5 { // query, two stages, two RHS
		t.Fatalf("occurrences: %#v", src.Occurrences)
	}
	first := src.Occurrences[1]
	second := src.Occurrences[3]
	if first.Span == second.Span || query[first.Span.Start:first.Span.End] != `extend x="é"` || query[second.Span.Start:second.Span.End] != `extend x="é"` {
		t.Fatalf("repeated stage owners: %#v", src.Occurrences)
	}
	// A replacement of only the first non-ASCII expression must not shift or
	// relabel the later identical stage.
	rhs := src.Occurrences[2]
	src = applyKQLSourceEdits(src, []kqlSourceEdit{{Start: rhs.Span.Start, End: rhs.Span.End, Parts: []kqlSourcePart{{Text: `"e"`, Origin: rhs.Span, OccurrenceID: rhs.ID}}}}, budget)
	if src.Text != `T | extend x="e" | extend x="é"` {
		t.Fatalf("mapped text: %q", src.Text)
	}
	if src.Occurrences[3].Span != second.Span {
		t.Fatalf("second stage origin changed: %#v", src.Occurrences[3])
	}
}

func TestKQLSourceAssociationUsesTokenOrigin(t *testing.T) {
	query := `T | extend x="é" | extend x="é"`
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	src := newKQLMappedSource(query, budget)
	lexer := NewKQLLexer(antlr.NewInputStream(query))
	parser := NewKQLParser(antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel))
	owners := associateKQLSource(parser.Query(), src, budget)
	if len(owners.Stages) != 2 {
		t.Fatalf("associated stages: %d", len(owners.Stages))
	}
	seen := map[int]bool{}
	for ctx := range owners.Stages {
		id, source, ok := owners.stageSource(ctx)
		if !ok || source != `extend x="é"` || seen[id] {
			t.Fatalf("owner %d, source %q, ok %v", id, source, ok)
		}
		seen[id] = true
	}
}

func TestKQLParenthesizedRootInventoryKeepsExactStageSpan(t *testing.T) {
	query := `/* lead */ ((A | where x == "literal ) |") /* tail */)`
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	src := newKQLMappedSource(query, budget)
	var stages []string
	for _, occurrence := range src.Occurrences {
		if occurrence.Kind == "stage" && occurrence.Command == "where" {
			checkedKQLSpan(occurrence.Span, query)
			stages = append(stages, query[occurrence.Span.Start:occurrence.Span.End])
		}
	}
	if !reflect.DeepEqual(stages, []string{`where x == "literal ) |"`}) {
		t.Fatalf("parenthesized stage spans: %q", stages)
	}
}

func TestKQLNestedSourceOwnerStaysInsideJoin(t *testing.T) {
	query := `T | extend x=1 | join (U | extend x=1 | where x==1) on Key | where x==1`
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	src := newKQLMappedSource(query, budget)
	var parent, child kqlSourceOccurrence
	for _, occurrence := range src.Occurrences {
		if occurrence.Kind != "stage" || occurrence.Command != "extend" {
			continue
		}
		if parent.ID == 0 {
			parent = occurrence
		} else {
			child = occurrence
		}
	}
	if parent.ID == 0 || child.ID == 0 || parent.OwnerID == child.OwnerID || query[parent.Span.Start:parent.Span.End] != `extend x=1` || query[child.Span.Start:child.Span.End] != `extend x=1` {
		t.Fatalf("parent/child occurrence leakage: %#v", src.Occurrences)
	}
}

func TestKQLChildSourceRebasesAuthoredJoin(t *testing.T) {
	query := `T | join (U | extend x=1 | where x==1) on Key`
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	src := newKQLMappedSource(query, budget)
	lexer := NewKQLLexer(antlr.NewInputStream(query))
	parser := NewKQLParser(antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel))
	tree := parser.Query()
	owners := associateKQLSource(tree, src, budget)
	var joined *JoinOperatorContext
	var visit func(antlr.Tree)
	visit = func(node antlr.Tree) {
		if ctx, ok := node.(*JoinOperatorContext); ok {
			joined = ctx
			return
		}
		for i := 0; i < node.GetChildCount(); i++ {
			visit(node.GetChild(i))
		}
	}
	visit(tree)
	if joined == nil {
		t.Fatal("join context missing")
	}
	child, ok := owners.childSource(joined.TabularExpression(), budget)
	if !ok || child.Authored != `U | extend x=1 | where x==1` || child.Mapped.Text != child.Authored {
		t.Fatalf("child source: %#v, ok=%v", child, ok)
	}
	if len(child.Mapped.Occurrences) != 4 || child.Mapped.Occurrences[1].OwnerID != 0 {
		t.Fatalf("child occurrences: %#v", child.Mapped.Occurrences)
	}
}

func TestKQLFinalizationRejectsDanglingAndCyclicScope(t *testing.T) {
	for _, test := range []struct {
		name string
		flow QueryDataflow
	}{
		{"dangling", QueryDataflow{OutputScopeID: "s0", Scopes: []FieldScope{{ID: "s0", Mode: "inherit", ParentID: "missing"}}}},
		{"cycle", QueryDataflow{OutputScopeID: "s0", Scopes: []FieldScope{{ID: "s0", Mode: "inherit", ParentID: "s1"}, {ID: "s1", Mode: "inherit", ParentID: "s0"}}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			defer func() {
				if recover() == nil {
					t.Fatal("invalid graph was published")
				}
			}()
			finalizeDataflow(&ParseResult{Dataflow: &test.flow}, budget)
		})
	}
}

func TestKQLInventoryRetainsUnnamedAndRenameRHS(t *testing.T) {
	query := `T | project 3plogTime | project-rename Fresh=Original | summarize n=count() by ['Fresh Name']`
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	source := newKQLMappedSource(query, budget)
	var got []string
	for _, occurrence := range source.Occurrences {
		if occurrence.Kind == "rhs" {
			got = append(got, query[occurrence.Span.Start:occurrence.Span.End])
		}
	}
	want := []string{"3plogTime", "Original", "count()", "['Fresh Name']"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("RHS inventory got %q, want %q", got, want)
	}
}

func TestKQLProjectAsAliasInventoryOwnsOnlyExpression(t *testing.T) {
	query := `T | project x as y | where y=="a"`
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	source := newKQLMappedSource(query, budget)
	var rhs []string
	for _, occurrence := range source.Occurrences {
		if occurrence.Kind == "rhs" {
			rhs = append(rhs, query[occurrence.Span.Start:occurrence.Span.End])
		}
	}
	if !reflect.DeepEqual(rhs, []string{"x"}) {
		t.Fatalf("project alias RHS inventory includes alias: %q", rhs)
	}
}

func TestKQLDottedAsSegmentInventoryOwnsWholeExpression(t *testing.T) {
	query := `T | project obj.as.value | where obj.as.value=="a"`
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	source := newKQLMappedSource(query, budget)
	var rhs []string
	for _, occurrence := range source.Occurrences {
		if occurrence.Kind == "rhs" {
			rhs = append(rhs, query[occurrence.Span.Start:occurrence.Span.End])
		}
	}
	if !reflect.DeepEqual(rhs, []string{"obj.as.value"}) {
		t.Fatalf("dotted project RHS inventory lost member access: %q", rhs)
	}
}

func TestKQLNumericDotProjectAliasInventoryOwnsOnlyExpression(t *testing.T) {
	query := `T | project 1. as y | where y==1`
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	source := newKQLMappedSource(query, budget)
	var rhs []string
	for _, occurrence := range source.Occurrences {
		if occurrence.Kind == "rhs" {
			rhs = append(rhs, query[occurrence.Span.Start:occurrence.Span.End])
		}
	}
	if !reflect.DeepEqual(rhs, []string{"1."}) {
		t.Fatalf("numeric project alias RHS includes alias: %q", rhs)
	}
}

func TestKQLProjectAsAliasCommentsInventoryOwnsOnlyExpression(t *testing.T) {
	for _, tc := range []struct {
		name, query, expression string
	}{
		{"after alias", `T | project x as/*c*/y | where y=="a"`, "x"},
		{"before alias", `T | project x/*c*/as y | where y=="a"`, "x/*c*/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			source := newKQLMappedSource(tc.query, budget)
			var rhs []string
			for _, occurrence := range source.Occurrences {
				if occurrence.Kind == "rhs" {
					rhs = append(rhs, tc.query[occurrence.Span.Start:occurrence.Span.End])
				}
			}
			if !reflect.DeepEqual(rhs, []string{tc.expression}) {
				t.Fatalf("project alias RHS inventory includes alias: %q, want %q", rhs, tc.expression)
			}
		})
	}
}

func TestKQLFinalizationRejectsSelfReadAndUnownedPayload(t *testing.T) {
	base := QueryDataflow{OutputScopeID: "s1", Scopes: []FieldScope{{ID: "s0", Mode: "input"}, {ID: "s1", Mode: "inherit", ParentID: "s0", BindingIDs: []string{"b0"}}}, Stages: []DataflowStage{{ID: "t0", Command: "extend", Effect: "assign", Inputs: []ScopeReference{{ScopeID: "s0"}}, OutputScopeID: "s1", BindingIDs: []string{"b0"}}}, Bindings: []FieldBinding{{ID: "b0", StageID: "t0", Field: "x", Kind: "assignment", Expression: "y", InputScopeID: "s1"}}}
	for _, tc := range []struct {
		name   string
		result ParseResult
	}{
		{"self read", ParseResult{Dataflow: &base}},
		{"unowned scalar", ParseResult{Dataflow: &QueryDataflow{OutputScopeID: "s0", Scopes: []FieldScope{{ID: "s0", Mode: "input"}}}, Expression: &ConditionExpression{Operator: BooleanScalar, Scalar: &ScalarPredicate{Text: "x > 0", StageID: "missing", InputScopeID: "s0"}}}},
		{"unowned search", ParseResult{Dataflow: &QueryDataflow{OutputScopeID: "s0", Scopes: []FieldScope{{ID: "s0", Mode: "input"}}}, Expression: &ConditionExpression{Operator: BooleanSearch, Search: &SearchPredicate{Text: "search x", StageID: "missing", InputScopeID: "s0"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			defer func() {
				if recover() == nil {
					t.Fatal("invalid dataflow was accepted")
				}
			}()
			finalizeDataflow(&tc.result, budget)
		})
	}
}

func TestKQLTinyBudgetStopsInventoryAndRecursiveGraphClone(t *testing.T) {
	for _, tc := range []struct {
		name string
		cap  int
		run  func(*parseBudget)
	}{
		{"occurrence growth", 1, func(b *parseBudget) { newKQLMappedSource(`T | where x==1`, b) }},
		{"graph allocation", 0, func(b *parseBudget) { buildKQLDataflow(nil, nil, nil, b) }},
		{"graph clone", 1, func(b *parseBudget) {
			cloneQueryDataflow(&QueryDataflow{OutputScopeID: "s0", Scopes: []FieldScope{{ID: "s0", Mode: "input", Source: "T"}}, Stages: []DataflowStage{{ID: "t0", Command: "where", Effect: "filter", Inputs: []ScopeReference{{ScopeID: "s0"}}, OutputScopeID: "s0"}}}, b)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			limits := defaultParseLimits()
			limits.maxMetadataItems = tc.cap
			budget, cancel := newParseBudget(context.Background(), limits)
			defer cancel()
			defer func() {
				if got, ok := recover().(budgetAbort); !ok || got.err == nil {
					t.Fatalf("expected budget failure before growth, got %v", got)
				}
			}()
			tc.run(budget)
		})
	}
}

func TestKQLFixedBudgetReachesRecursiveSemanticGraphClone(t *testing.T) {
	child := &ParseResult{Dataflow: &QueryDataflow{Complete: true, OutputScopeID: "s1", Scopes: []FieldScope{{ID: "s0", Mode: "input", Source: "U"}, {ID: "s1", Mode: "inherit", ParentID: "s0"}}, Stages: []DataflowStage{{ID: "t0", Command: "where", Effect: "filter", Source: "where x==1", Inputs: []ScopeReference{{ScopeID: "s0"}}, OutputScopeID: "s1"}}}}
	root := &ParseResult{Dataflow: &QueryDataflow{Complete: true, OutputScopeID: "s1", Scopes: []FieldScope{{ID: "s0", Mode: "input", Source: "T"}, {ID: "s1", Mode: "inherit", ParentID: "s0"}}, Stages: []DataflowStage{{ID: "t0", Command: "join", Effect: "retain", Source: "join (U)", Inputs: []ScopeReference{{ScopeID: "s0"}, {QueryPath: "joins/0", ScopeID: "s1"}}, OutputScopeID: "s1"}}}, Joins: []JoinInfo{{Subsearch: child}}}
	limits := defaultParseLimits()
	limits.maxMetadataBytes = 80
	rootOnly := *root
	rootOnly.Joins = nil
	first, cancelFirst := newParseBudget(context.Background(), limits)
	defer cancelFirst()
	if semantic := semanticFromExtraction(&rootOnly, first); semantic == nil || semantic.Dataflow == nil || semantic.Dataflow.OutputScopeID != "s1" {
		t.Fatalf("root graph should fit fixed budget: %+v", semantic)
	}
	second, cancelSecond := newParseBudget(context.Background(), limits)
	defer cancelSecond()
	defer func() {
		got, ok := recover().(budgetAbort)
		t.Logf("fixed cap=%d root-only=%d recursive-at-failure=%d", limits.maxMetadataBytes, first.metadataBytes, second.metadataBytes)
		// The root fits; recursive owned graph text consumes the remainder.
		if !ok || got.err == nil || !strings.Contains(got.err.Error(), "metadata bytes") || second.metadataBytes <= first.metadataBytes {
			t.Fatalf("budget did not fail inside recursive child graph clone: error=%v root=%d recursive=%d", got, first.metadataBytes, second.metadataBytes)
		}
	}()
	semanticFromExtraction(root, second)
}

func TestKQLSourceEditsRejectInvalidSpans(t *testing.T) {
	for _, tc := range []struct {
		name  string
		edits []kqlSourceEdit
	}{
		{"overlap", []kqlSourceEdit{{Start: 0, End: 3}, {Start: 2, End: 4}}},
		{"out of range", []kqlSourceEdit{{Start: 0, End: 100}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			source := newKQLMappedSource(`T | where x==1`, budget)
			defer func() {
				if recover() == nil {
					t.Fatal("invalid edit was accepted")
				}
			}()
			applyKQLSourceEdits(source, tc.edits, budget)
		})
	}
}

func TestKQLChildSourceUsesCanceledSharedBudget(t *testing.T) {
	query := `T | join (U | where x==1) on Key`
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	source := newKQLMappedSource(query, budget)
	lexer := NewKQLLexer(antlr.NewInputStream(query))
	parser := NewKQLParser(antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel))
	owners := associateKQLSource(parser.Query(), source, budget)
	var child antlr.ParserRuleContext
	for ctx, id := range owners.Queries {
		if id != source.SelectedOwnerID {
			child = ctx
			break
		}
	}
	if child == nil {
		t.Fatal("join child owner missing")
	}
	cancel()
	defer func() {
		if got, ok := recover().(budgetAbort); !ok || got.err == nil {
			t.Fatalf("child ignored canceled budget: %v", got)
		}
	}()
	owners.childSource(child, budget)
}

func TestJoinCommentTriviaPreservesRootAndChildSourceInventory(t *testing.T) {
	tests := []struct {
		query        string
		rootSources  []string
		childSources []string
	}{
		{`T | join/*sep*/ ((B)) on Id`, []string{"T", "B"}, []string{"B"}},
		{`T | join ( /* outer */ ((union A,B)) /* inner */ ) on Id`, []string{"T", "A", "B"}, []string{"A", "B"}},
	}
	for _, test := range tests {
		t.Run(test.query, func(t *testing.T) {
			for name, result := range map[string]*ParseResult{
				"extract": ExtractConditions(test.query),
				"context": ExtractConditionsContext(context.Background(), test.query),
			} {
				if len(result.Errors) != 0 {
					t.Fatalf("%s errors: %v", name, result.Errors)
				}
				if !reflect.DeepEqual(result.DataSources, test.rootSources) {
					t.Errorf("%s root sources=%q; want %q", name, result.DataSources, test.rootSources)
				}
				if len(result.Joins) != 1 || result.Joins[0].Subsearch == nil {
					t.Fatalf("%s missing join child: %+v", name, result.Joins)
				}
				if !reflect.DeepEqual(result.Joins[0].Subsearch.DataSources, test.childSources) {
					t.Errorf("%s child sources=%q; want %q", name, result.Joins[0].Subsearch.DataSources, test.childSources)
				}
				child := result.Joins[0].Subsearch
				var childPipelineSources []string
				for _, pipeline := range child.Pipelines {
					if pipeline.Source != "" {
						childPipelineSources = append(childPipelineSources, pipeline.Source)
					}
				}
				if !reflect.DeepEqual(childPipelineSources, test.childSources) {
					t.Errorf("%s child pipeline sources=%q; want authored spans %q", name, childPipelineSources, test.childSources)
				}
				for _, scope := range child.Dataflow.Scopes {
					if scope.Mode == "input" && scope.Pipeline >= 0 && scope.Pipeline < len(child.Pipelines) && scope.Source != child.Pipelines[scope.Pipeline].Source {
						t.Errorf("%s child scope source %q differs from authored pipeline source %q", name, scope.Source, child.Pipelines[scope.Pipeline].Source)
					}
				}
				raw, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				var restored ParseResult
				if err := json.Unmarshal(raw, &restored); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(restored.DataSources, test.rootSources) || len(restored.Joins) != 1 || restored.Joins[0].Subsearch == nil || !reflect.DeepEqual(restored.Joins[0].Subsearch.DataSources, test.childSources) {
					t.Errorf("%s JSON sources root=%q child=%+v", name, restored.DataSources, restored.Joins)
				}
			}
		})
	}
}

func TestJoinMissingOperandDoesNotInventoryOnAsSource(t *testing.T) {
	queries := []string{
		`T | join/*no-operand*/ on Id`,
		`T | join /*comment*/ on Id`,
		`T | join/*comment*/ kind=inner on Id`,
	}
	for _, query := range queries {
		t.Run(query, func(t *testing.T) {
			for name, result := range map[string]*ParseResult{
				"extract": ExtractConditions(query),
				"context": ExtractConditionsContext(context.Background(), query),
			} {
				if !reflect.DeepEqual(result.DataSources, []string{"T"}) {
					t.Errorf("%s sources=%q; want only left source T", name, result.DataSources)
				}
				if len(result.Errors) == 0 {
					t.Errorf("%s expected a parser error for missing join operand", name)
				}
				raw, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				var restored ParseResult
				if err := json.Unmarshal(raw, &restored); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(restored.DataSources, []string{"T"}) || !reflect.DeepEqual(restored.Errors, result.Errors) {
					t.Errorf("%s JSON sources=%q errors=%v; want only T and original errors %v", name, restored.DataSources, restored.Errors, result.Errors)
				}
			}
		})
	}

	for query, sources := range map[string][]string{
		`T | join ['on'] on Id`:   {"T", "on"},
		`T | join on on Id`:       {"T", "on"},
		`T | join on_table on Id`: {"T", "on_table"},
		`T | join ON on Id`:       {"T", "ON"},
		`T | join On on Id`:       {"T", "On"},
		`T | join oN on Id`:       {"T", "oN"},
	} {
		t.Run("valid_"+query, func(t *testing.T) {
			result := ExtractConditions(query)
			if len(result.Errors) != 0 {
				t.Fatalf("unexpected errors: %v", result.Errors)
			}
			if !reflect.DeepEqual(result.DataSources, sources) {
				t.Errorf("sources=%q; want %q", result.DataSources, sources)
			}
		})
	}

	for _, source := range []string{"ON", "On", "oN"} {
		query := "T | join " + source + " Id"
		t.Run("case_sensitive_"+source, func(t *testing.T) {
			for name, result := range map[string]*ParseResult{
				"extract": ExtractConditions(query),
				"context": ExtractConditionsContext(context.Background(), query),
			} {
				if !reflect.DeepEqual(result.DataSources, []string{"T", source}) {
					t.Errorf("%s sources=%q; want authored source %q preserved", name, result.DataSources, source)
				}
				if len(result.Errors) == 0 {
					t.Errorf("%s expected malformed-join diagnostic, got no errors", name)
				}
				raw, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				var restored ParseResult
				if err := json.Unmarshal(raw, &restored); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(restored.DataSources, []string{"T", source}) {
					t.Errorf("%s JSON sources=%q; want T and authored source %q", name, restored.DataSources, source)
				}
			}
		})
	}
}
