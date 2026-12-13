package kql

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestSearchInlineUnionOriginalAllAPIs(t *testing.T) {
	data, err := os.ReadFile("testdata/corpus.json")
	if err != nil {
		t.Fatal(err)
	}
	var corpus []struct {
		Query string `json:"query"`
	}
	if err = json.Unmarshal(data, &corpus); err != nil {
		t.Fatal(err)
	}
	hashes := []string{"4df3f0c19fe188f5c1d9abaa36ef36a7cb36cdd29acf24fd56bf6e1fc000ca7d", "18a1a6da694d7f17882d1e8f9502142d5850c3516b6094ae4bd0abba0bc2fd19", "09af29daf49d36de42f81b360ee2b5aa06582add14e249a63688e2039d493225", "da45589ae6b148120c9cb0d52eb643b2179a127ed1bc647519b600603e9e4022", "f0c62eaea197a0356d3e5a00f09b4accb7d354d0c1ef0583a21c259ad1592b4d", "26574ca69be42126c0b0a70ae8d1e9b91738230cb1740bb929331e51d6339978"}
	groups := []string{"event_record_agreementProperties_receiverPartnerName_s", "event_record_agreementProperties_senderPartnerName_s", "source_workflow_name_s", "event_record_agreementProperties_receiverPartnerName_s", "event_record_agreementProperties_senderPartnerName_s", "source_workflow_name_s"}
	for i, hash := range hashes {
		q := corpus[576+i].Query
		sum := sha256.Sum256([]byte(q))
		if hex.EncodeToString(sum[:]) != hash {
			t.Fatal("source hash mismatch")
		}
		start := strings.Index(q, "search ") + len("search ")
		end := strings.LastIndex(q, "\n| summarize")
		want := q[start:end]
		ctx := context.Background()
		cases := map[string]any{"extract": ExtractConditions(q), "extract-context": ExtractConditionsContext(ctx, q), "extract-declarations": ExtractConditionsWithDeclarations(q), "extract-declarations-context": ExtractConditionsWithDeclarationsContext(ctx, q), "semantic": AnalyzeQuery(q), "semantic-context": AnalyzeQueryContext(ctx, q), "semantic-declarations": AnalyzeQueryWithDeclarations(q), "semantic-declarations-context": AnalyzeQueryWithDeclarationsContext(ctx, q)}
		for name, result := range cases {
			t.Run(hash[:8]+"/"+name, func(t *testing.T) {
				b, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				var got struct {
					Errors       []string             `json:"errors"`
					Incomplete   bool                 `json:"expression_incomplete"`
					Expression   *ConditionExpression `json:"expression"`
					Conditions   []Condition          `json:"conditions"`
					Sources      []string             `json:"data_sources"`
					Aggregations []Aggregation        `json:"aggregations"`
					Flow         *QueryDataflow       `json:"dataflow"`
					Groups       []string             `json:"group_by_fields"`
				}
				if err = json.Unmarshal(b, &got); err != nil {
					t.Fatal(err)
				}
				if len(got.Errors) > 0 || got.Incomplete || got.Expression == nil || got.Expression.Operator != BooleanSearch || got.Expression.Search == nil || got.Expression.Search.Text != want || got.Expression.Search.Scope != "database" || len(got.Conditions) != 0 || len(got.Sources) != 0 {
					t.Fatalf("search ownership: %s", b)
				}
				if !reflect.DeepEqual(got.Groups, []string{groups[i]}) || len(got.Aggregations) != 1 || got.Aggregations[0].Function != "count" || got.Aggregations[0].Column != "AggregatedValue" || got.Aggregations[0].PipeStage != 1 || got.Flow == nil || len(got.Flow.Stages) != 2 || got.Flow.Stages[0].Command != "search" || got.Flow.Stages[0].PipeStage != 0 || got.Flow.Stages[1].Command != "summarize" || got.Flow.Stages[1].PipeStage != 1 {
					t.Fatalf("stage/aggregation ownership: %s", b)
				}
			})
		}
	}
}
