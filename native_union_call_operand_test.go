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
)

// TestWalkSyntaxContextNativeUnionCallOperandControls checks the frozen public
// syntax controls against owned callback observations. Parser contexts and
// tokens are converted to value maps while the callback is active.
func TestWalkSyntaxContextNativeUnionCallOperandControls(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "native_union_call_operand_controls.json"))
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
	if fixture.SchemaVersion != 1 || !reflect.DeepEqual(fixture.Ignored, []string{"observations"}) {
		t.Fatalf("fixture version/provenance allowlist changed: version=%d ignored=%v", fixture.SchemaVersion, fixture.Ignored)
	}
	if len(fixture.Cases) != 12 {
		t.Fatalf("frozen control count=%d, want 12", len(fixture.Cases))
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
			assertNativeUnionCallOperandControl(t, expected, fixture.Ignored)
		})
	}
}

type nativeUnionCallRecorder struct {
	*nativeUnionHintRecorder
	arms []map[string]any
}

func newNativeUnionCallRecorder(query string) *nativeUnionCallRecorder {
	return &nativeUnionCallRecorder{nativeUnionHintRecorder: newNativeUnionHintRecorder(query), arms: []map[string]any{}}
}

func (r *nativeUnionCallRecorder) EnterUnionOperator(c *UnionOperatorContext) {
	r.nativeUnionHintRecorder.EnterUnionOperator(c)
	r.arms = make([]map[string]any, 0, len(c.UnionTables().AllUnionTable()))
	for _, armContext := range c.UnionTables().AllUnionTable() {
		arm, ok := armContext.(*UnionTableContext)
		if !ok {
			r.snapshotErr = fmt.Sprintf("unexpected union table context %T", armContext)
			continue
		}
		armNode := ownedUnionHintNodeMap(r.nativeUnionHintRecorder, arm)
		tableName := arm.TableName()
		directCall := unionTableFunctionCall(arm)
		postfixes := make([]map[string]any, 0, len(arm.AllPostfixOperator()))
		for _, postfixContext := range arm.AllPostfixOperator() {
			postfix, ok := postfixContext.(*PostfixOperatorContext)
			if !ok {
				r.snapshotErr = fmt.Sprintf("unexpected postfix context %T", postfixContext)
				continue
			}
			node := ownedUnionHintNodeMap(r.nativeUnionHintRecorder, postfix)
			if call := postfix.FunctionCall(); call != nil {
				node["function_call"] = ownedUnionHintNodeMap(r.nativeUnionHintRecorder, call)
			}
			if property := postfix.PropertyMemberName(); property != nil {
				node["property_member_name"] = ownedUnionHintNodeMap(r.nativeUnionHintRecorder, property)
			}
			postfixes = append(postfixes, node)
		}
		var qualifiedTable any
		if tableName != nil {
			for _, child := range tableName.GetChildren() {
				if qualified, ok := child.(IQualifiedTableNameContext); ok {
					qualifiedTable = ownedUnionHintNodeMap(r.nativeUnionHintRecorder, qualified)
					break
				}
			}
		}
		argumentList := any(nil)
		argumentCount := 0
		if directCall != nil {
			argumentList = ownedUnionHintNodeMap(r.nativeUnionHintRecorder, directCall.ArgumentList())
			if directCall.ArgumentList() != nil {
				argumentCount = len(directCall.ArgumentList().AllArgument())
			}
		}
		armSnapshot := map[string]any{
			"union_table":          armNode,
			"table_name":           ownedUnionHintNodeMap(r.nativeUnionHintRecorder, tableName),
			"direct_function_call": ownedUnionHintNodeMap(r.nativeUnionHintRecorder, directCall),
			"postfix_operators":    postfixes,
		}
		if qualifiedTable != nil {
			armSnapshot["qualified_table_name"] = qualifiedTable
		}
		if directCall != nil {
			armSnapshot["argument_list"] = argumentList
			armSnapshot["argument_count"] = argumentCount
		}
		r.arms = append(r.arms, armSnapshot)
	}
}

// unionTableFunctionCall uses the generated typed accessor and checks that it
// names the direct child observed on the UnionTable context.
func unionTableFunctionCall(arm *UnionTableContext) IFunctionCallContext {
	accessor, ok := any(arm).(interface{ FunctionCall() IFunctionCallContext })
	if !ok {
		return nil
	}
	call := accessor.FunctionCall()
	if call == nil {
		return nil
	}
	for _, child := range arm.GetChildren() {
		if direct, ok := child.(IFunctionCallContext); ok && direct == call {
			return direct
		}
	}
	return nil
}

func assertNativeUnionCallOperandControl(t *testing.T, expected map[string]json.RawMessage, ignored []string) {
	t.Helper()
	var id, query string
	if err := json.Unmarshal(expected["id"], &id); err != nil {
		t.Fatalf("decode id: %v", err)
	}
	if err := json.Unmarshal(expected["query"], &query); err != nil {
		t.Fatalf("decode query: %v", err)
	}
	recorder := newNativeUnionCallRecorder(query)
	parseErr := WalkSyntaxContext(context.Background(), query, recorder)
	if recorder.snapshotErr != "" {
		t.Fatalf("owned snapshot failed: %s", recorder.snapshotErr)
	}
	if parseErr != nil {
		if !errors.Is(parseErr, ErrInvalidSyntax) || errors.Is(parseErr, ErrSyntaxResource) || errors.Is(parseErr, context.Canceled) || errors.Is(parseErr, context.DeadlineExceeded) {
			t.Fatalf("syntax failure identity mismatch: invalid=%t resource=%t canceled=%t deadline=%t", errors.Is(parseErr, ErrInvalidSyntax), errors.Is(parseErr, ErrSyntaxResource), errors.Is(parseErr, context.Canceled), errors.Is(parseErr, context.DeadlineExceeded))
		}
	}
	got := map[string]any{
		"id": id, "query": query,
		"expected_syntax_valid":         parseErr == nil,
		"expected_error":                nativeUnionCallErrorIdentity(parseErr),
		"expected_root_completions":     recorder.rootDone,
		"expected_error_node_callbacks": recorder.callbacks["error_node"],
		"expected_callbacks_balanced":   recorder.callbacks["enter_every_rule"] == recorder.callbacks["exit_every_rule"],
		"union_count":                   len(recorder.unions),
		"union":                         recorder.unionNode,
		"union_tables":                  recorder.tablesNode,
		"ordered_arms":                  recorder.arms,
		"pipeline_source":               recorder.rootSource,
		"expected_callbacks":            recorder.callbacks,
	}
	for field, rawWant := range expected {
		if containsString(ignored, field) {
			continue
		}
		actual, ok := got[field]
		if !ok {
			t.Fatalf("fixture field %q is neither observed nor explicitly ignored", field)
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

func nativeUnionCallErrorIdentity(err error) any {
	if err == nil {
		return nil
	}
	return map[string]any{
		"errors_Is_ErrInvalidSyntax":  errors.Is(err, ErrInvalidSyntax),
		"errors_Is_ErrSyntaxResource": errors.Is(err, ErrSyntaxResource),
	}
}
