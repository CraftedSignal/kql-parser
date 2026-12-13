package kql

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strconv"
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
				if c["field"] != field || c["operator"] != item.ops[n] || rhs["kind"] != "string" || rhs["value"] != item.values[n] || rhs["source"] != strconv.Quote(item.values[n]) {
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
			expression := item.node["expression"].(map[string]any)
			scalar := expression["children"].([]any)[0].(map[string]any)["scalar"].(map[string]any)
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
			r := ExtractConditions(query)
			if len(r.Errors) != 0 || len(r.Conditions) != 1 || len(r.Joins) != 1 || r.Joins[0].Subsearch == nil || len(r.Joins[0].Subsearch.Conditions) != 1 || r.Conditions[0].Field != "root" || r.Joins[0].Subsearch.Conditions[0].Field != "child" {
				t.Errorf("%q: errors=%v joins=%+v", query, r.Errors, r.Joins)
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
