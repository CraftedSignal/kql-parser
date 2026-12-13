package kql

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

func TestJoinChildSummarizeByPreservesPredicates(t *testing.T) {
	query := `T | where root==1 | join (U | where child==2 | summarize by x) on x`
	for _, value := range allQueryAPIs(query) {
		r := legacyParseResult(t, value)
		if semantic, ok := value.(*SemanticQuery); ok && len(semantic.Joins) == 1 && semantic.Joins[0].Subquery != nil && len(r.Joins) == 1 {
			r.Joins[0].Subsearch = legacyParseResult(t, semantic.Joins[0].Subquery)
		}
		if len(r.Errors) != 0 || r.Dataflow == nil || len(r.Conditions) != 1 || len(r.Joins) != 1 || r.Joins[0].Subsearch == nil {
			t.Errorf("%T: errors=%v conditions=%+v joins=%+v", value, r.Errors, r.Conditions, r.Joins)
			continue
		}
		child := r.Joins[0].Subsearch
		if child.Dataflow == nil || len(child.Dataflow.Stages) != 2 || child.Dataflow.Stages[0].Source != "where child==2" || child.Dataflow.Stages[1].Source != "summarize by x" {
			t.Errorf("%T child stages: %+v", value, child.Dataflow)
		}
		if r.Dataflow != nil && child.Dataflow != nil {
			found := false
			for _, stage := range r.Dataflow.Stages {
				if stage.Command == "join" {
					for _, input := range stage.Inputs {
						if input.QueryPath == "joins/0" && input.ScopeID == child.Dataflow.OutputScopeID {
							found = true
						}
					}
				}
			}
			if !found {
				t.Errorf("%T missing join child output scope", value)
			}
		}
		if len(child.Conditions) != 1 || r.Conditions[0].Field != "root" || child.Conditions[0].Field != "child" || r.Conditions[0].RHS == nil || r.Conditions[0].RHS.Source != "1" || child.Conditions[0].RHS == nil || child.Conditions[0].RHS.Source != "2" {
			t.Errorf("%T: root=%+v child=%+v", value, r.Conditions, child.Conditions)
		}
	}
}

func TestJoinChildSummarizeOriginalCorpus(t *testing.T) {
	data, err := os.ReadFile("testdata/corpus.json")
	if err != nil {
		t.Fatal(err)
	}
	var corpus []struct{ Name, Query string }
	if err := json.Unmarshal(data, &corpus); err != nil {
		t.Fatal(err)
	}
	var query string
	for _, c := range corpus {
		if c.Name == "Patch installation failure for your machines" {
			query = c.Query
			break
		}
	}
	if fmt.Sprintf("%x", sha256.Sum256([]byte(query))) != "7ca3ca3e7952df5999727c4630e20c5dc09246ea225068c51fed00c2646f369e" {
		t.Fatal("original corpus fixture changed")
	}
	for _, value := range allQueryAPIs(query) {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var root map[string]any
		if err = json.Unmarshal(raw, &root); err != nil {
			t.Fatal(err)
		}
		if root["errors"] != nil {
			t.Fatalf("%T errors: %v", value, root["errors"])
		}
		joins := root["joins"].([]any)
		j := joins[0].(map[string]any)
		if j["type"] != "inner" || !reflect.DeepEqual(j["join_fields"], []any{"UpdateId"}) {
			t.Fatalf("join: %v", j)
		}
		childKey := "subsearch"
		if _, ok := value.(*SemanticQuery); ok {
			childKey = "subquery"
		}
		child, ok := j[childKey].(map[string]any)
		if !ok {
			t.Fatalf("%T missing child: %v", value, j)
		}
		childFlow := child["dataflow"].(map[string]any)
		if !reflect.DeepEqual(child["data_sources"], []any{"UpdateRunProgress"}) {
			t.Errorf("%T child source: %v", value, child["data_sources"])
		}
		diagnostics, _ := childFlow["diagnostics"].([]any)
		if len(diagnostics) != 1 || diagnostics[0].(map[string]any)["code"] != "unsupported_stage_dataflow" {
			t.Errorf("%T child diagnostics: %v", value, diagnostics)
		}
		rootFlow := root["dataflow"].(map[string]any)
		rootStages := rootFlow["stages"].([]any)
		joinInputs := rootStages[3].(map[string]any)["inputs"].([]any)
		ref := joinInputs[1].(map[string]any)
		if ref["query_path"] != "joins/0" || ref["scope_id"] != childFlow["output_scope_id"] {
			t.Errorf("%T child scope link: %v", value, ref)
		}
		for i, item := range []struct {
			node                map[string]any
			fields, ops, values []string
			stages              []string
		}{
			{root, []string{"InstallationStatus", "InstallationStatus1"}, []string{"==", "!="}, []string{"NotStarted", "Succeed"}, []string{"where", "where", "summarize", "join", "where", "summarize"}},
			{child, []string{"InstallationStatus"}, []string{"!="}, []string{"NotStarted"}, []string{"where", "where", "summarize"}},
		} {
			conditions := item.node["conditions"].([]any)
			if len(conditions) != len(item.fields) {
				t.Fatalf("%T scope %d conditions: %v", value, i, conditions)
			}
			for n, field := range item.fields {
				c := conditions[n].(map[string]any)
				rhs := c["rhs"].(map[string]any)
				if c["field"] != field || c["operator"] != item.ops[n] || c["value"] != item.values[n] || c["negated"] == true || rhs["kind"] != "string" || rhs["value"] != item.values[n] || rhs["source"] != strconv.Quote(item.values[n]) {
					t.Errorf("%T condition: %v", value, c)
				}
			}
			flow := item.node["dataflow"].(map[string]any)
			stages := flow["stages"].([]any)
			if len(stages) != len(item.stages) {
				t.Fatalf("%T stages: %v", value, stages)
			}
			for n, name := range item.stages {
				if stages[n].(map[string]any)["command"] != name {
					t.Errorf("%T stages: %v", value, stages)
				}
			}
			if item.node["errors"] != nil || flow["bindings"] != nil {
				t.Errorf("%T child errors or bindings: %v %v", value, item.node["errors"], flow["bindings"])
			}
			scopes := flow["scopes"].([]any)
			if scopes[0].(map[string]any)["source"] != "UpdateRunProgress" {
				t.Errorf("%T source: %v", value, scopes[0])
			}
			expectedSources := []string{"where TimeGenerated>ago(1d)", `where InstallationStatus == "NotStarted"`, "summarize by Title, InstallationStatus, SourceComputerId, UpdateId, Computer"}
			if i == 1 {
				expectedSources[1] = `where InstallationStatus != "NotStarted"`
			} else {
				start := strings.Index(query, "join kind= inner (")
				end := strings.Index(query[start:], ") on UpdateId") + start + len(") on UpdateId")
				expectedSources = append(expectedSources, query[start:end], `where InstallationStatus1 != "Succeed"`, "summarize by Title, InstallationStatus, Computer")
			}
			for n, source := range expectedSources {
				if stages[n].(map[string]any)["source"] != source {
					t.Errorf("%T stage source: %v want %q", value, stages[n], source)
				}
			}
			expression := item.node["expression"].(map[string]any)
			children := expression["children"].([]any)
			if expression["operator"] != "and" || len(children) != len(item.fields)+1 {
				t.Fatalf("%T expression: %v", value, expression)
			}
			for n := 1; n < len(children); n++ {
				leaf := children[n].(map[string]any)
				if leaf["operator"] != "condition" {
					t.Errorf("%T expression leaf: %v", value, leaf)
				}
				if c, ok := leaf["condition"].(map[string]any); ok {
					if c["field"] != item.fields[n-1] || c["operator"] != item.ops[n-1] {
						t.Errorf("semantic leaf %v", c)
					}
				} else if leaf["condition_index"] != float64(n-1) {
					t.Errorf("legacy leaf %v", leaf)
				}
			}
			scalar := children[0].(map[string]any)["scalar"].(map[string]any)
			if scalar["text"] != "TimeGenerated>ago(1d)" {
				t.Errorf("%T scalar: %v", value, scalar)
			}
			if item.node["aggregations"] != nil {
				t.Errorf("%T synthetic aggregation: %v", value, item.node["aggregations"])
			}
		}
	}
}

func TestJoinChildSummarizeOwnedInsertion(t *testing.T) {
	query := `T | join (U | where child==2 | summarize by x) on x`
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	src := newKQLMappedSource(query, budget)
	recorder := &kqlSourceRecorder{Source: src, Budget: budget}
	normalized := normalizeSummarizeBy(query, recorder)
	lexer := NewKQLLexer(antlr.NewInputStream(normalized))
	parser := NewKQLParser(antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel))
	owners := associateKQLSource(parser.Query(), src, budget)
	var childContext antlr.ParserRuleContext
	for ctx, id := range owners.Queries {
		if id != src.SelectedOwnerID {
			childContext = ctx
			break
		}
	}
	if childContext == nil {
		t.Fatal("child owner missing")
	}
	child, ok := owners.childSource(childContext, budget)
	if !ok {
		t.Fatal("child source missing")
	}
	found := false
	for _, piece := range child.Mapped.Pieces {
		if piece.Origin.Start < 0 || piece.Origin.End > len(child.Authored) || piece.OccurrenceID < 0 || piece.OccurrenceID >= len(child.Mapped.Occurrences) {
			t.Fatalf("invalid child piece: %+v", piece)
		}
		if piece.Exact && piece.Text != child.Authored[piece.Origin.Start:piece.Origin.End] {
			t.Fatalf("copied piece changed: %+v", piece)
		}
		if piece.Text == "count() " {
			found = true
			if piece.Exact || piece.Origin.Start == piece.Origin.End {
				t.Fatalf("synthetic provenance: %+v", piece)
			}
			owner := child.Mapped.Occurrences[piece.OccurrenceID]
			if piece.Origin != owner.Span {
				t.Fatalf("insertion owner mismatch: %+v %+v", piece, owner)
			}
		}
	}
	if !found {
		t.Fatal("synthetic insertion missing")
	}
}

func TestJoinChildSummarizeFiniteControls(t *testing.T) {
	for _, sep := range []string{" ", "\n", "\r\n", " /* comment */ ", " // comment\n "} {
		for _, suffix := range []string{"summarize by x", "summarize count() by x", "summarize by x | summarize by x", "project x"} {
			query := "T | where root==1 | join (" + sep + "U | where child==2 | " + suffix + sep + ") on x"
			for _, value := range allQueryAPIs(query) {
				root := joinNode(t, value)
				checkJoinScope(t, root, []joinExpectedPredicate{{"root", "==", "1", "number", "1"}}, nil, false)
				child := joinChild(t, root, 0)
				checkJoinScope(t, child, []joinExpectedPredicate{{"child", "==", "2", "number", "2"}}, nil, suffix == "summarize count() by x")
				flow := child["dataflow"].(map[string]any)
				stages := flow["stages"].([]any)
				if stages[0].(map[string]any)["source"] != "where child==2" {
					t.Errorf("%q stage %v", query, stages[0])
				}
			}
		}
	}
	for _, query := range []string{`T | summarize by x`, `T | join (U | where ['café']=="é" | summarize by x) on x`, `let R=U; T | join (R | where child==2 | summarize by x) on x`, `T | join (U | where a==1 | summarize by x) on x | join (V | where b==2 | summarize by x) on x`, `T | join (U | join (V | where child==2 | summarize by x) on x | summarize by x) on x`} {
		r := ExtractConditions(query)
		if len(r.Errors) != 0 || r.Dataflow == nil {
			t.Errorf("%q: %v", query, r.Errors)
		}
	}
}

func TestJoinChildSummarizeRejectsForeignProvenance(t *testing.T) {
	for _, foreign := range []string{"origin", "owner"} {
		t.Run(foreign, func(t *testing.T) {
			query := `T | join (U | summarize by x) on x`
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			src := newKQLMappedSource(query, budget)
			normalized := normalizeSummarizeBy(query, &kqlSourceRecorder{Source: src, Budget: budget})
			parser := NewKQLParser(antlr.NewCommonTokenStream(NewKQLLexer(antlr.NewInputStream(normalized)), antlr.TokenDefaultChannel))
			owners := associateKQLSource(parser.Query(), src, budget)
			var child antlr.ParserRuleContext
			for ctx, id := range owners.Queries {
				if id != src.SelectedOwnerID {
					child = ctx
					break
				}
			}
			if child == nil {
				t.Fatal("missing child")
			}
			found := false
			for i := range src.Pieces {
				if src.Pieces[i].Text == "count() " {
					found = true
					if foreign == "origin" {
						src.Pieces[i].Origin = kqlByteSpan{0, 1}
					} else {
						src.Pieces[i].OccurrenceID = src.SelectedOwnerID
					}
					break
				}
			}
			if !found {
				t.Fatal("missing insertion")
			}
			defer func() {
				if recover() == nil {
					t.Fatal("foreign provenance accepted")
				}
			}()
			owners.childSource(child, budget)
		})
	}
}

func TestSummarizeLeadingLetPreservesSelectedQuery(t *testing.T) {
	for _, query := range []string{`let R=U | summarize by x; T | join (R) on x`, `let R=U | summarize by x; T | where root==1`} {
		for _, value := range allQueryAPIs(query) {
			r := legacyParseResult(t, value)
			if len(r.Errors) != 0 || r.Dataflow == nil {
				t.Errorf("%T %q: errors=%v", value, query, r.Errors)
			}
		}
	}
}

type joinExpectedPredicate struct{ field, op, value, kind, source string }

func checkJoinScope(t *testing.T, node map[string]any, want []joinExpectedPredicate, stages []string, realCount bool) {
	t.Helper()
	if node["errors"] != nil {
		t.Fatalf("scope errors: %v", node["errors"])
	}
	conditions, _ := node["conditions"].([]any)
	if len(conditions) != len(want) {
		t.Fatalf("conditions=%v want=%v", conditions, want)
	}
	for i, w := range want {
		c := conditions[i].(map[string]any)
		rhs, ok := c["rhs"].(map[string]any)
		if !ok || c["field"] != w.field || c["operator"] != w.op || c["value"] != w.value || c["negated"] == true || rhs["kind"] != w.kind || rhs["value"] != w.value || rhs["source"] != w.source {
			t.Errorf("predicate=%v want=%+v", c, w)
		}
	}
	flow, ok := node["dataflow"].(map[string]any)
	if !ok {
		t.Fatalf("missing dataflow: %v", node)
	}
	actual, _ := flow["stages"].([]any)
	if stages != nil {
		if len(actual) != len(stages) {
			t.Fatalf("stages=%v want=%v", actual, stages)
		}
		for i, src := range stages {
			if actual[i].(map[string]any)["source"] != src {
				t.Errorf("stage=%v want=%q", actual[i], src)
			}
		}
	}
	aggs, _ := node["aggregations"].([]any)
	if (realCount && len(aggs) != 1) || (!realCount && len(aggs) != 0) {
		t.Errorf("aggregations=%v, real count=%v", aggs, realCount)
	}
	if realCount {
		if len(aggs) == 1 && aggs[0].(map[string]any)["function"] != "count" {
			t.Errorf("authored count changed: %v", aggs)
		}
		found := false
		bindings, _ := flow["bindings"].([]any)
		for _, b := range bindings {
			if b.(map[string]any)["expression"] == "count()" && b.(map[string]any)["kind"] == "aggregate" {
				found = true
			}
		}
		if !found {
			t.Errorf("authored count binding missing: %v", bindings)
		}
	}
	if !realCount {
		bindings, _ := flow["bindings"].([]any)
		for _, b := range bindings {
			if strings.Contains(fmt.Sprint(b), "count()") {
				t.Errorf("synthetic binding %v", b)
			}
		}
	}
}
func joinNode(t *testing.T, value any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var node map[string]any
	if err = json.Unmarshal(raw, &node); err != nil {
		t.Fatal(err)
	}
	return node
}
func joinChild(t *testing.T, node map[string]any, index int) map[string]any {
	t.Helper()
	joins, ok := node["joins"].([]any)
	if !ok || index >= len(joins) {
		t.Fatalf("missing joins/%d in %v", index, node)
	}
	join := joins[index].(map[string]any)
	child, ok := join["subsearch"].(map[string]any)
	if !ok {
		child, ok = join["subquery"].(map[string]any)
	}
	if !ok {
		t.Fatalf("missing child in %v", join)
	}
	return child
}
func TestJoinSummarizeScopeFamilies(t *testing.T) {
	n := func(field, value string) joinExpectedPredicate {
		return joinExpectedPredicate{field, "==", value, "number", value}
	}
	cases := []struct {
		query   string
		scopes  [][]joinExpectedPredicate
		paths   [][]int
		sources [][]string
		real    bool
	}{
		{`T | where before==1 | join (U | where child==2 | summarize by x) on x | where after==3`, [][]joinExpectedPredicate{{n("before", "1"), n("after", "3")}, {n("child", "2")}}, [][]int{nil, {0}}, [][]string{nil, {"where child==2", "summarize by x"}}, false},
		{`T | where root==1 | join (U | where child==2 | summarize by x) on x`, [][]joinExpectedPredicate{{n("root", "1")}, {n("child", "2")}}, [][]int{nil, {0}}, [][]string{nil, {"where child==2", "summarize by x"}}, false},
		{`T | join (U | where a==1 | summarize by x) on x | join (V | where b==2 | summarize by x) on x`, [][]joinExpectedPredicate{nil, {n("a", "1")}, {n("b", "2")}}, [][]int{nil, {0}, {1}}, [][]string{nil, {"where a==1", "summarize by x"}, {"where b==2", "summarize by x"}}, false},
		{`T | join (U | join (V | where child==2 | summarize by x) on x | summarize by x) on x`, [][]joinExpectedPredicate{nil, nil, {n("child", "2")}}, [][]int{nil, {0}, {0, 0}}, [][]string{nil, nil, {"where child==2", "summarize by x"}}, false},
		{`T | join (U | where ['café']=="é" | summarize by x) on x`, [][]joinExpectedPredicate{nil, {{"café", "==", "é", "string", `"é"`}}}, [][]int{nil, {0}}, [][]string{nil, {`where ['café']=="é"`, "summarize by x"}}, false},
		{`let R=U; T | join (R | where child==2 | summarize by x) on x`, [][]joinExpectedPredicate{nil, {n("child", "2")}}, [][]int{nil, {0}}, [][]string{nil, {"where child==2", "summarize by x"}}, false},
		{`T | join (U | where child==2 | summarize count() by x) on x`, [][]joinExpectedPredicate{nil, {n("child", "2")}}, [][]int{nil, {0}}, [][]string{nil, {"where child==2", "summarize count() by x"}}, true},
	}
	for _, tc := range cases {
		t.Run(tc.query, func(t *testing.T) {
			for _, value := range allQueryAPIs(tc.query) {
				root := joinNode(t, value)
				for i, path := range tc.paths {
					node := root
					for _, index := range path {
						node = joinChild(t, node, index)
					}
					checkJoinScope(t, node, tc.scopes[i], tc.sources[i], tc.real && len(path) > 0)
				}
			}
		})
	}
}

func TestSummarizeLeadingLetOwnershipAndParity(t *testing.T) {
	for _, query := range []string{`let R=U | summarize by x; T | join (R) on x`, `let R=U | summarize by x; T | where root==1`, `let R=U | summarize by x; T | join (V | where child==2 | summarize by x) on x`} {
		budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
		metadata := newKQLNormalizationMetadata(query, budget)
		metadata.mapped = newKQLMappedSource(query, budget)
		tracked := normalizeBudgetedMetadata(metadata.mapped.Text, false, budget, metadata)
		cancel()
		plain := normalizeQuery(query)
		if metadata.mapped == nil || metadata.mapped.Text != tracked || tracked != plain {
			t.Errorf("canonical mapped=%v tracked=%q plain=%q", metadata.mapped, tracked, plain)
		}
		for _, value := range allQueryAPIs(query) {
			root := joinNode(t, value)
			if strings.Contains(query, "root==1") {
				checkJoinScope(t, root, []joinExpectedPredicate{{"root", "==", "1", "number", "1"}}, []string{"where root==1"}, false)
			} else {
				checkJoinScope(t, root, nil, nil, false)
				child := joinChild(t, root, 0)
				if strings.Contains(query, "child==2") {
					checkJoinScope(t, child, []joinExpectedPredicate{{"child", "==", "2", "number", "2"}}, []string{"where child==2", "summarize by x"}, false)
				} else {
					checkJoinScope(t, child, nil, nil, false)
				}
			}
		}
	}
	query := `let R=U | where child==2 | summarize by x; T | join (R) on x`
	for _, value := range []any{ExtractConditionsWithDeclarations(query), ExtractConditionsWithDeclarationsContext(context.Background(), query), AnalyzeQueryWithDeclarations(query), AnalyzeQueryWithDeclarationsContext(context.Background(), query)} {
		root := joinNode(t, value)
		checkJoinScope(t, root, nil, nil, false)
		checkJoinScope(t, joinChild(t, root, 0), nil, nil, false)
		body := legacyOwnedBody(t, value, "R")
		checkJoinScope(t, joinNode(t, body), []joinExpectedPredicate{{"child", "==", "2", "number", "2"}}, []string{"where child==2", "summarize by x"}, false)
	}
	direct := `U | where child==2 | summarize by x`
	for _, value := range allQueryAPIs(direct) {
		checkJoinScope(t, joinNode(t, value), []joinExpectedPredicate{{"child", "==", "2", "number", "2"}}, []string{"where child==2", "summarize by x"}, false)
	}
	explicit := `let R=U | where child==2 | summarize count() by x; T | join (R) on x`
	for _, value := range []any{ExtractConditionsWithDeclarations(explicit), ExtractConditionsWithDeclarationsContext(context.Background(), explicit), AnalyzeQueryWithDeclarations(explicit), AnalyzeQueryWithDeclarationsContext(context.Background(), explicit)} {
		body := legacyOwnedBody(t, value, "R")
		checkJoinScope(t, joinNode(t, body), []joinExpectedPredicate{{"child", "==", "2", "number", "2"}}, []string{"where child==2", "summarize count() by x"}, true)
	}
}

func TestSummarizeLeadingLetPrefixPiecesRemainExact(t *testing.T) {
	query := `let R=U | summarize by x; T | join (V | summarize by y) on y`
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	src := newKQLMappedSource(query, budget)
	got := normalizeSummarizeBy(query, &kqlSourceRecorder{Source: src, Budget: budget})
	prefix := `let R=U | summarize by x; `
	if !strings.HasPrefix(got, prefix) || !strings.Contains(got, `summarize count() by y`) {
		t.Fatalf("normalized %q", got)
	}
	for _, piece := range src.Pieces {
		if piece.Origin.End <= len(prefix) && (!piece.Exact || piece.OccurrenceID != -1 || piece.Text != query[piece.Origin.Start:piece.Origin.End]) {
			t.Errorf("changed prefix piece %+v", piece)
		}
	}
}

func TestSummarizeUnownedSelectedCandidateStillFails(t *testing.T) {
	query := `T | summarize by x`
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	src := newKQLMappedSource(query, budget)
	for i := range src.Pieces {
		src.Pieces[i].OccurrenceID = -1
	}
	defer func() {
		if recover() == nil {
			t.Fatal("unowned selected candidate accepted")
		}
	}()
	normalizeSummarizeBy(query, &kqlSourceRecorder{Source: src, Budget: budget})
}
