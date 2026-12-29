package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestDataflowRowCountLiteralNativeSourceShapes(t *testing.T) {
	cases := []struct {
		name       string
		query      string
		want       []string
		wantErrors bool
	}{
		{name: "take", query: `Events | take 5`, want: []string{"5"}},
		{name: "limit alias zero", query: `Events | limit 0`, want: []string{"0"}},
		{name: "leading zero spelling", query: `Events | take 0005`, want: []string{"0005"}},
		{name: "overflow spelling", query: `Events | take 18446744073709551616`, want: []string{"18446744073709551616"}},
		{name: "trivia", query: `Events | take /* count */ 5`, want: []string{"5"}},
		{name: "stage ownership", query: `Events | take 5 | take 6`, want: []string{"5", "6"}},
		{name: "nested ownership", query: `Events | join (Other | take 7) on Key | take 8`, want: []string{"8"}, wantErrors: false},
		{name: "parentheses", query: `Events | take (5)`, want: []string{""}},
		{name: "arithmetic", query: `Events | take 2 + 3`, want: []string{""}},
		{name: "positive sign", query: `Events | take +5`, want: []string{""}},
		{name: "negative sign", query: `Events | take -5`, want: []string{""}},
		{name: "long suffix", query: `Events | take 5L`, want: []string{""}},
		{name: "real", query: `Events | take 5.0`, want: []string{""}},
		{name: "hex", query: `Events | take 0x5`, want: []string{""}},
		{name: "function", query: `Events | take toint(5)`, want: []string{""}},
		{name: "field", query: `Events | take Count`, want: []string{""}},
		{name: "omitted argument recovery", query: `Events | take | project x`, wantErrors: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ExtractConditions(tc.query)
			if (len(got.Errors) > 0) != tc.wantErrors {
				t.Fatalf("parser status changed: errors=%v", got.Errors)
			}
			if got.Dataflow == nil {
				if tc.wantErrors {
					return
				}
				t.Fatal("missing dataflow")
			}
			var owned []DataflowStage
			for _, stage := range got.Dataflow.Stages {
				if stage.Command == "take" || stage.Command == "limit" {
					owned = append(owned, stage)
				}
			}
			if len(owned) != len(tc.want) {
				t.Fatalf("native stages=%+v want %d", owned, len(tc.want))
			}
			for i, stage := range owned {
				if stage.RowCountLiteral != tc.want[i] {
					t.Errorf("stage %s pipeline=%d pipe_stage=%d has literal %q, want %q", stage.ID, stage.Pipeline, stage.PipeStage, stage.RowCountLiteral, tc.want[i])
				}
				if tc.name == "stage ownership" && (stage.ID != []string{"t0", "t1"}[i] || stage.Pipeline != 0 || stage.PipeStage != i) {
					t.Errorf("count fact moved from native stage position: %+v", stage)
				}
			}
			if tc.name == "nested ownership" {
				if len(got.Joins) != 1 || got.Joins[0].Subsearch == nil || got.Joins[0].Subsearch.Dataflow == nil {
					t.Fatal("nested pipeline dataflow missing")
				}
				child := got.Joins[0].Subsearch.Dataflow.Stages
				if len(child) != 1 || child[0].RowCountLiteral != "7" || child[0].Pipeline != 0 || child[0].PipeStage != 0 {
					t.Fatalf("nested fact has wrong child owner: %+v", child)
				}
			}
		})
	}
}

func TestDataflowRowCountLiteralSurvivesPublicCopiesAndJSON(t *testing.T) {
	parsed := ExtractConditions(`Events | take 0005`)
	if len(parsed.Errors) != 0 || parsed.Dataflow == nil || len(parsed.Dataflow.Stages) != 1 || parsed.Dataflow.Stages[0].RowCountLiteral != "0005" {
		t.Fatalf("source fact missing: %+v", parsed)
	}
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	copy := semanticFromExtraction(parsed, budget)
	if copy == nil || copy.Dataflow == nil || len(copy.Dataflow.Stages) != 1 || copy.Dataflow.Stages[0].RowCountLiteral != "0005" {
		t.Fatalf("semantic dataflow clone lost source fact: %+v", copy)
	}
	encoded, err := json.Marshal(parsed)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"row_count_literal":"0005"`) {
		t.Fatalf("public JSON omitted or renamed source fact: %s", encoded)
	}
	var restored ParseResult
	if err := json.Unmarshal(encoded, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.Dataflow == nil || len(restored.Dataflow.Stages) != 1 || restored.Dataflow.Stages[0].RowCountLiteral != "0005" {
		t.Fatalf("JSON round trip lost source fact: %s", encoded)
	}
	empty := ExtractConditions(`Events | take Count`)
	emptyJSON, err := json.Marshal(empty)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(emptyJSON), `row_count_literal`) {
		t.Fatalf("unavailable fact should be omitted from public JSON: %s", emptyJSON)
	}
	if !json.Valid(encoded) {
		t.Fatalf("invalid public JSON: %s", encoded)
	}
}
