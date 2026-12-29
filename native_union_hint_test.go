package kql

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

// TestWalkSyntaxContextNativeUnionHintControls snapshots owned values during
// callbacks and checks every frozen public control field. Borrowed parser nodes
// and token objects never escape a callback.
func TestWalkSyntaxContextNativeUnionHintControls(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "native_union_hint_controls.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		SchemaVersion int               `json:"schema_version"`
		Ignored       []string          `json:"explicitly_ignored_provenance_fields"`
		Cases         []json.RawMessage `json:"cases"`
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	if fixture.SchemaVersion != 1 || !reflect.DeepEqual(fixture.Ignored, []string{"expectation_authority", "predicted_current_native"}) {
		t.Fatalf("fixture version/explicit provenance allowlist changed: version=%d ignored=%v", fixture.SchemaVersion, fixture.Ignored)
	}
	if len(fixture.Cases) != 6 {
		t.Fatalf("frozen control count=%d, want 6", len(fixture.Cases))
	}
	for _, raw := range fixture.Cases {
		var expected map[string]json.RawMessage
		if err := json.Unmarshal(raw, &expected); err != nil {
			t.Fatal(err)
		}
		var id string
		if err := json.Unmarshal(expected["id"], &id); err != nil || id == "" {
			t.Fatalf("invalid control id: %v", err)
		}
		t.Run(id, func(t *testing.T) {
			assertNativeUnionHintControl(t, expected, fixture.Ignored)
		})
	}
}

type nativeUnionHintRecorder struct {
	BaseKQLParserListener
	queryRunes  []rune
	callbacks   map[string]int
	roles       map[string]bool
	rootDone    int
	unions      []map[string]any
	unionNode   any
	paramsNode  any
	tablesNode  any
	params      []map[string]any
	arms        []map[string]any
	ownerChain  []string
	rootSource  any
	operators   int
	pipe        any
	snapshotErr string
}

func newNativeUnionHintRecorder(query string) *nativeUnionHintRecorder {
	return &nativeUnionHintRecorder{
		queryRunes: []rune(query), callbacks: map[string]int{"enter_every_rule": 0, "exit_every_rule": 0, "terminal": 0, "error_node": 0}, roles: map[string]bool{},
		params: []map[string]any{}, arms: []map[string]any{}, unions: []map[string]any{},
	}
}

func (r *nativeUnionHintRecorder) EnterEveryRule(c antlr.ParserRuleContext) {
	r.callbacks["enter_every_rule"]++
	role := nativeRuleName(c.GetRuleIndex())
	r.roles[role] = true
}
func (r *nativeUnionHintRecorder) ExitEveryRule(c antlr.ParserRuleContext) {
	r.callbacks["exit_every_rule"]++
	if nativeRuleName(c.GetRuleIndex()) == "Query" {
		r.rootDone++
	}
}
func (r *nativeUnionHintRecorder) VisitTerminal(antlr.TerminalNode) {
	r.callbacks["terminal"]++
}
func (r *nativeUnionHintRecorder) VisitErrorNode(antlr.ErrorNode) {
	r.callbacks["error_node"]++
}

func (r *nativeUnionHintRecorder) EnterUnionOperator(c *UnionOperatorContext) {
	r.unions = append(r.unions, ownedUnionHintNodeMap(r, c))
	r.unionNode = ownedUnionHintNodeMap(r, c)
	r.ownerChain = nativeRuleChain(c)
	if p := c.UnionParameters(); p != nil {
		r.paramsNode = ownedUnionHintNodeMap(r, p)
		for _, parameter := range p.AllUnionParameter() {
			typed, ok := parameter.(*UnionParameterContext)
			if !ok {
				r.snapshotErr = fmt.Sprintf("unexpected union parameter context %T", parameter)
				continue
			}
			r.params = append(r.params, r.ownedParameter(typed))
		}
	}
	if tables := c.UnionTables(); tables != nil {
		r.tablesNode = ownedUnionHintNodeMap(r, tables)
		for _, arm := range tables.AllUnionTable() {
			armNode := ownedUnionHintNodeMap(r, arm)
			nameNode := ownedUnionHintNodeMap(r, arm.TableName())
			var direct any
			if name := arm.TableName(); name != nil && name.QUOTED_IDENTIFIER() != nil {
				direct = "QUOTED_IDENTIFIER"
			}
			r.arms = append(r.arms, map[string]any{
				"union_table": armNode, "table_name": nameNode, "direct_terminal": direct,
			})
		}
	}
}

func (r *nativeUnionHintRecorder) ExitQuery(c *QueryContext) {
	te := c.TabularExpression()
	if te == nil {
		return
	}
	r.operators = len(te.AllTabularOperator())
	if pipes := te.AllPIPE(); len(pipes) > 0 {
		r.pipe = r.ownedTerminalSnapshot("PIPE", "TabularExpression", pipes[0])
	}
	if source := te.TabularSource(); source != nil && source.TableName() != nil {
		r.rootSource = ownedUnionHintNodeMap(r, source.TableName())
	}
}

func (r *nativeUnionHintRecorder) ownedParameter(c *UnionParameterContext) map[string]any {
	result := ownedUnionHintNodeMap(r, c)
	if c.GetToken(KQLParserASSIGN, 0) != nil {
		result["assignment"] = r.ownedDirectTerminal(c, KQLParserASSIGN)
	}
	if c.GetToken(KQLParserHINT_DOT, 0) != nil {
		result["hint_dot"] = r.ownedDirectTerminal(c, KQLParserHINT_DOT)
		result["hint_name"] = r.ownedDirectTerminal(c, KQLParserIDENTIFIER)
		result["value"] = r.ownedDirectTerminal(c, KQLParserINT_NUMBER)
		var expression, tableName any
		for _, child := range c.GetChildren() {
			if context, ok := child.(IExpressionContext); ok {
				expression = ownedUnionHintNodeMap(r, context)
			}
			if context, ok := child.(ITableNameContext); ok {
				tableName = ownedUnionHintNodeMap(r, context)
			}
		}
		result["expression"] = expression
		result["table_name"] = tableName
	} else if c.GetToken(KQLParserKIND, 0) != nil {
		result["kind_token"] = r.ownedDirectTerminal(c, KQLParserKIND)
		if c.Identifier() != nil {
			result["value"] = ownedUnionHintNodeMap(r, c.Identifier())
		}
	} else if c.GetToken(KQLParserWITH_SOURCE, 0) != nil {
		result["with_source_token"] = r.ownedDirectTerminal(c, KQLParserWITH_SOURCE)
		if c.Identifier() != nil {
			result["value"] = ownedUnionHintNodeMap(r, c.Identifier())
		}
	} else if c.GetToken(KQLParserIS_FUZZY, 0) != nil {
		result["is_fuzzy_token"] = r.ownedDirectTerminal(c, KQLParserIS_FUZZY)
	}
	return result
}

type unionHintTokenOwner interface {
	antlr.ParserRuleContext
	GetToken(tokenType int, index int) antlr.TerminalNode
}

func (r *nativeUnionHintRecorder) ownedDirectTerminal(owner unionHintTokenOwner, tokenType int) any {
	terminal := owner.GetToken(tokenType, 0)
	if terminal == nil || terminal.GetSymbol() == nil {
		return nil
	}
	token := terminal.GetSymbol()
	start, stop := token.GetStart(), token.GetStop()
	raw, ok := r.authoredSlice(start, stop)
	if !ok {
		return nil
	}
	return map[string]any{
		"kind": nativeTokenName(tokenType), "parent": nativeRuleName(owner.GetRuleIndex()), "raw": raw,
		"rune_start": start, "rune_stop_inclusive": stop, "line": token.GetLine(), "column": token.GetColumn(),
	}
}

func ownedUnionHintNodeMap(r *nativeUnionHintRecorder, c antlr.ParserRuleContext) map[string]any {
	if c == nil {
		return nil
	}
	startToken, stopToken := c.GetStart(), c.GetStop()
	if startToken == nil || stopToken == nil {
		r.snapshotErr = "owned parser context lacks an interval"
		return nil
	}
	start, stop := startToken.GetStart(), stopToken.GetStop()
	raw, ok := r.authoredSlice(start, stop)
	if !ok {
		r.snapshotErr = fmt.Sprintf("%s interval [%d,%d] is outside authored rune input", nativeRuleName(c.GetRuleIndex()), start, stop)
	}
	parent := ""
	if p, ok := c.GetParent().(antlr.ParserRuleContext); ok {
		parent = nativeRuleName(p.GetRuleIndex())
	}
	return map[string]any{
		"kind": nativeRuleName(c.GetRuleIndex()), "parent": parent, "raw": raw,
		"rune_start": start, "rune_stop_inclusive": stop, "line": startToken.GetLine(), "column": startToken.GetColumn(),
	}
}

func (r *nativeUnionHintRecorder) authoredSlice(start, stop int) (string, bool) {
	if start < 0 || stop < start || stop >= len(r.queryRunes) {
		return "", false
	}
	return string(r.queryRunes[start : stop+1]), true
}

func (r *nativeUnionHintRecorder) ownedTerminalSnapshot(kind, parent string, terminal antlr.TerminalNode) any {
	if terminal == nil || terminal.GetSymbol() == nil {
		return nil
	}
	token := terminal.GetSymbol()
	start, stop := token.GetStart(), token.GetStop()
	raw, ok := r.authoredSlice(start, stop)
	if !ok {
		r.snapshotErr = fmt.Sprintf("%s terminal interval [%d,%d] is outside authored rune input", kind, start, stop)
	}
	return map[string]any{
		"kind": kind, "parent": parent, "raw": raw, "rune_start": start,
		"rune_stop_inclusive": stop, "line": token.GetLine(), "column": token.GetColumn(),
	}
}

func nativeTokenName(tokenType int) string {
	switch tokenType {
	case KQLParserASSIGN:
		return "ASSIGN"
	case KQLParserHINT_DOT:
		return "HINT_DOT"
	case KQLParserIDENTIFIER:
		return "IDENTIFIER"
	case KQLParserINT_NUMBER:
		return "INT_NUMBER"
	case KQLParserKIND:
		return "KIND"
	case KQLParserWITH_SOURCE:
		return "WITH_SOURCE"
	case KQLParserIS_FUZZY:
		return "IS_FUZZY"
	default:
		return fmt.Sprintf("token(%d)", tokenType)
	}
}

func assertNativeUnionHintControl(t *testing.T, expected map[string]json.RawMessage, ignored []string) {
	t.Helper()
	var id, query string
	if err := json.Unmarshal(expected["id"], &id); err != nil {
		t.Fatalf("decode id: %v", err)
	}
	if err := json.Unmarshal(expected["query"], &query); err != nil {
		t.Fatalf("decode query: %v", err)
	}
	recorder := newNativeUnionHintRecorder(query)
	err := WalkSyntaxContext(context.Background(), query, recorder)
	var expectedError string
	if raw, ok := expected["expected_error"]; ok && json.Unmarshal(raw, &expectedError) == nil && expectedError == "ErrInvalidSyntax" {
		if !errors.Is(err, ErrInvalidSyntax) {
			t.Errorf("malformed control error does not match ErrInvalidSyntax: %v", err)
		}
		if errors.Is(err, ErrSyntaxResource) {
			t.Errorf("malformed control error matches ErrSyntaxResource: %v", err)
		}
		if errors.Is(err, context.Canceled) {
			t.Errorf("malformed control error matches context.Canceled: %v", err)
		}
		if errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("malformed control error matches context.DeadlineExceeded: %v", err)
		}
	}
	if recorder.snapshotErr != "" {
		t.Fatalf("owned snapshot failed: %s", recorder.snapshotErr)
	}
	got := map[string]any{
		"id": id, "query": query, "expected_syntax_valid": err == nil,
		"expected_error":                   nativeUnionHintErrorName(err),
		"expected_root_completions":        recorder.rootDone,
		"expected_error_node_callbacks":    recorder.callbacks["error_node"],
		"expected_balanced_rule_callbacks": recorder.callbacks["enter_every_rule"] == recorder.callbacks["exit_every_rule"],
		"union_count":                      len(recorder.unions), "union": recorder.unionNode,
		"owner_chain": recorder.ownerChain, "root_source": recorder.rootSource,
		"direct_tabular_operator_count": recorder.operators,
		"parameters":                    recorder.params, "ordered_arms": recorder.arms,
		"native_observation": nil, "official_observation": nil,
		"union_parameters": recorder.paramsNode, "union_tables": recorder.tablesNode,
		"expected_syntax_resource": errors.Is(err, ErrSyntaxResource),
		"expected_callbacks":       recorder.callbacks, "pipe": recorder.pipe,
	}
	for field, rawWant := range expected {
		if containsString(ignored, field) {
			continue
		}
		if field == "forbidden_roles" {
			var forbidden []string
			if err := json.Unmarshal(rawWant, &forbidden); err != nil {
				t.Fatalf("decode forbidden_roles: %v", err)
			}
			for _, role := range forbidden {
				if recorder.roles[role] {
					t.Errorf("forbidden role %s appeared in native callback tree", role)
				}
			}
			continue
		}
		actual, ok := got[field]
		if !ok {
			t.Fatalf("fixture field %q is neither asserted nor explicitly ignored", field)
		}
		var want any
		if err := json.Unmarshal(rawWant, &want); err != nil {
			t.Fatalf("decode %s: %v", field, err)
		}
		actualJSON, err := json.Marshal(actual)
		if err != nil {
			t.Fatalf("marshal actual %s: %v", field, err)
		}
		var normalizedActual any
		if err := json.Unmarshal(actualJSON, &normalizedActual); err != nil {
			t.Fatalf("normalize actual %s: %v", field, err)
		}
		if !reflect.DeepEqual(normalizedActual, want) {
			t.Errorf("%s mismatch\n got: %#v\nwant: %#v", field, normalizedActual, want)
		}
	}
}

func nativeUnionHintErrorName(err error) any {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrInvalidSyntax):
		return "ErrInvalidSyntax"
	case errors.Is(err, ErrSyntaxResource):
		return "ErrSyntaxResource"
	default:
		return "other"
	}
}
