package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestGeneratedSourceDoesNotProveInputEventType(t *testing.T) {
	for _, q := range []string{
		`print EventID=4688 | where EventID==4688`,
		`range EventID from 4688 to 4688 step 1 | where EventID==4688`,
		`datatable(EventID:long)[4688] | where EventID==4688`,
	} {
		for _, r := range []*ParseResult{ExtractConditions(q), ExtractConditionsContext(context.Background(), q)} {
			if len(r.Errors) > 0 {
				t.Fatalf("%s: %v", q, r.Errors)
			}
			if len(r.Conditions) != 1 {
				t.Fatalf("missing predicate %s: %+v", q, r.Conditions)
			}
			for n := 0; n < 2; n++ {
				wantSource := ""
				if strings.HasPrefix(q, "datatable") {
					wantSource = strings.SplitN(q, " |", 2)[0]
				}
				if len(r.Pipelines) != 1 || r.Pipelines[0].Source != wantSource {
					t.Errorf("authored source changed: %+v", r.Pipelines)
				}
				if got := GetEventTypeFromConditions(r); got != "" {
					t.Errorf("%s pass%d: %s", q, n, got)
				}
				if r.Dataflow == nil || !r.Dataflow.Complete || len(r.Dataflow.Bindings) != 1 || r.Dataflow.Bindings[0].Kind != "generated" {
					t.Errorf("generated source lost its column owner: %s %+v", q, r.Dataflow)
				}
				if ref := r.Conditions[0].FieldBinding; ref == nil || ref.Kind != "binding" || ref.BindingID != r.Dataflow.Bindings[0].ID || !r.Conditions[0].IsComputed || r.Conditions[0].SourceField != "" {
					t.Errorf("generated column lost nonphysical binding: %+v", r.Conditions[0])
				}
				raw, _ := json.Marshal(r)
				r = &ParseResult{}
				if err := json.Unmarshal(raw, r); err != nil {
					t.Fatal(err)
				}
			}
		}
		for _, s := range []*SemanticQuery{AnalyzeQuery(q), AnalyzeQueryContext(context.Background(), q)} {
			if len(s.Errors) > 0 || s.Dataflow == nil || !s.Dataflow.Complete {
				t.Errorf("semantic generated source: %s %+v", q, s)
			}
		}
	}
}

func TestGeneratedSourceScopeAndNamedControls(t *testing.T) {
	for _, q := range []string{
		`print EventID=4688`,
		`range EventID from 4688 to 4688 step 1`,
		`(print EventID=4688) | where EventID==4688`,
		`(datatable(EventID:long)[4688]) | where EventID==4688`,
	} {
		r := ExtractConditions(q)
		if len(r.Errors) > 0 || r.Dataflow == nil || !r.Dataflow.Complete || len(r.Dataflow.Diagnostics) != 0 {
			t.Errorf("generated source lost represented scope %s: %+v", q, r)
		}
		if got := GetEventTypeFromConditions(r); got != "" {
			t.Errorf("%s: %s", q, got)
		}
	}
	union := ExtractConditions(`union (print EventID=4688), (SecurityEvent | where EventID==4688)`)
	if len(union.Errors) > 0 || union.Dataflow == nil || union.Dataflow.Complete || len(union.Dataflow.Diagnostics) == 0 || GetEventTypeFromConditions(union) != "" {
		t.Fatalf("union output must remain unsupported: %+v", union)
	}
	for _, q := range []string{
		`SecurityEvent | where EventID==4688`,
		`DatatableResult | where EventID==4688`,
		`['datatable'] | where EventID==4688`,
		`['print'] | where EventID==4688`,
		`['range'] | where EventID==4688`,
		`database("D").['datatable'] | where EventID==4688`,
		`SecurityEvent | where EventID==4688 and Text=="datatable(EventID:long)[4688]"`,
	} {
		r := ExtractConditions(q)
		if len(r.Errors) > 0 || r.Dataflow == nil || !r.Dataflow.Complete {
			t.Fatalf("named control %s: %+v", q, r)
		}
		if got := GetEventTypeFromConditions(r); got != "windows_4688" {
			t.Errorf("named control %s: %s", q, got)
		}
	}
	r := ExtractConditions(`SecurityEvent | join (print EventID=4688 | where EventID==4688) on EventID`)
	if len(r.Errors) > 0 || len(r.Joins) != 1 || r.Joins[0].Subsearch == nil {
		t.Fatalf("child missing: %+v", r)
	}
	child := r.Joins[0].Subsearch
	if child.Dataflow == nil || !child.Dataflow.Complete || GetEventTypeFromConditions(child) != "" || len(child.Conditions) != 1 || child.Conditions[0].FieldBinding.Kind != "binding" || len(child.Dataflow.Bindings) != 1 || child.Dataflow.Bindings[0].Kind != "generated" {
		t.Fatalf("child generated provenance: %+v", child)
	}
}

func TestGeneratedSourceResources(t *testing.T) {
	q := `datatable(EventID:long)[4688] | where EventID==4688`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	limits := defaultParseLimits()
	limits.maxWork = 1
	for _, r := range []*ParseResult{ExtractConditionsContext(ctx, q), extractConditionsContext(context.Background(), q, limits)} {
		if len(r.Errors) == 0 || r.Dataflow != nil || GetEventTypeFromConditions(r) != "" {
			t.Errorf("resource failure retained confidence: %+v", r)
		}
	}
	for _, q := range []string{`print EventID= | where EventID==4688`, `datatable(EventID:long)[4688 | where EventID==4688`} {
		if r := ExtractConditions(q); len(r.Errors) == 0 || GetEventTypeFromConditions(r) != "" {
			t.Errorf("malformed source: %+v", r)
		}
	}
}
