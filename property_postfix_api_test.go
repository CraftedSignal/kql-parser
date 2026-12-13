package kql

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestPropertyPostfixOriginalAllAPIs(t *testing.T) {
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
	cases := []struct {
		index      int
		hash       string
		sources    []string
		conditions int
		commands   []string
	}{
		{85, "bf72cfb80c96a004278be5ecdb1711d8fecf216b90801c4d6044a8af1af48466", []string{"AzureActivity"}, 6, []string{"where", "extend", "mv-expand", "extend", "extend", "extend", "extend", "where", "where", "extend", "extend", "project"}},
		{86, "9c57c23a2e3f91fc718b524845c9b84e3c8d0d8d20003b04b4ac282e1aaa1918", []string{"AzureActivity"}, 6, []string{"where", "where", "extend", "extend", "extend", "extend", "where", "where", "extend", "extend", "project"}},
		{725, "c58b50f118d7d72ee75d51767048aa1f66527229eacf7bfdda390ee5d56ee46d", []string{"ExposureGraphEdges"}, 0, []string{"where", "where", "extend", "extend", "project"}},
		{881, "1a1129379d23de57757e0c8b3115d06cd4124b2ba53a4dd3fd5d9df8c655e560", []string{"CloudAppEvents"}, 3, []string{"where", "where", "extend", "extend", "extend", "where", "where", "extend", "summarize", "where"}},
		{978, "c173c9282ce500c225bf4b41dab299f7c6e9585a5adeba89243702853b74564e", []string{"IdentityInfo", "CloudAppEvents"}, 1, []string{"where", "extend", "extend", "where"}},
	}
	for _, c := range cases {
		q := corpus[c.index].Query
		sum := sha256.Sum256([]byte(q))
		if hex.EncodeToString(sum[:]) != c.hash {
			t.Fatalf("source %d hash mismatch", c.index)
		}
		ctx := context.Background()
		results := map[string]any{"extract": ExtractConditions(q), "extract-context": ExtractConditionsContext(ctx, q), "extract-declarations": ExtractConditionsWithDeclarations(q), "extract-declarations-context": ExtractConditionsWithDeclarationsContext(ctx, q), "semantic": AnalyzeQuery(q), "semantic-context": AnalyzeQueryContext(ctx, q), "semantic-declarations": AnalyzeQueryWithDeclarations(q), "semantic-declarations-context": AnalyzeQueryWithDeclarationsContext(ctx, q)}
		for name, result := range results {
			t.Run(fmt.Sprintf("%d/%s", c.index, name), func(t *testing.T) {
				b, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				var got struct {
					Errors     []string        `json:"errors"`
					Incomplete bool            `json:"expression_incomplete"`
					Expression json.RawMessage `json:"expression"`
					Sources    []string        `json:"data_sources"`
					Patterns   []string        `json:"data_source_patterns"`
					Conditions []Condition     `json:"conditions"`
					Flow       *QueryDataflow  `json:"dataflow"`
				}
				if err = json.Unmarshal(b, &got); err != nil {
					t.Fatal(err)
				}
				if len(got.Errors) != 0 || c.index != 978 && got.Incomplete || len(got.Expression) == 0 || len(got.Conditions) != c.conditions || !reflect.DeepEqual(got.Sources, c.sources) || len(got.Patterns) != 0 || got.Flow == nil {
					t.Fatalf("original structure: %s", b)
				}
				var commands []string
				for _, stage := range got.Flow.Stages {
					if stage.Pipeline == 0 {
						commands = append(commands, stage.Command)
					}
				}
				if !reflect.DeepEqual(commands, c.commands) {
					t.Fatalf("commands=%v want=%v", commands, c.commands)
				}
				for i, stage := range got.Flow.Stages {
					if stage.Pipeline != 0 {
						continue
					}
					if stage.PipeStage != i || len(stage.Inputs) != 1 || stage.ID == "" || stage.OutputScopeID == "" || i > 0 && stage.Inputs[0].ScopeID != got.Flow.Stages[i-1].OutputScopeID {
						t.Fatalf("stage edge: %+v", stage)
					}
				}
				var expr ConditionExpression
				if err = json.Unmarshal(got.Expression, &expr); err != nil {
					t.Fatal(err)
				}
				var scalars []string
				var walk func(*ConditionExpression)
				walk = func(x *ConditionExpression) {
					if x.Scalar != nil {
						scalars = append(scalars, x.Scalar.Text)
						if x.Scalar.PipeStage >= len(got.Flow.Stages) || x.Scalar.StageID != got.Flow.Stages[x.Scalar.PipeStage].ID || x.Scalar.InputScopeID != got.Flow.Stages[x.Scalar.PipeStage].Inputs[0].ScopeID {
							t.Fatalf("scalar owner: %+v", x.Scalar)
						}
					}
					for _, y := range x.Children {
						walk(y)
					}
				}
				walk(&expr)
				var shape func(*ConditionExpression) string
				shape = func(x *ConditionExpression) string {
					if len(x.Children) == 0 {
						return string(x.Operator)
					}
					parts := make([]string, 0, len(x.Children))
					for _, child := range x.Children {
						parts = append(parts, shape(child))
					}
					return string(x.Operator) + "(" + strings.Join(parts, ",") + ")"
				}
				expectedShapes := map[int]string{85: "and(condition,condition,or(condition,condition,condition),condition)", 86: "and(condition,condition,or(condition,condition,condition),condition)", 725: "and(scalar,scalar)", 881: "and(scalar,condition,condition,scalar,condition)", 978: "and(condition,scalar)"}
				if actual := shape(&expr); actual != expectedShapes[c.index] {
					t.Fatalf("boolean=%s want=%s", actual, expectedShapes[c.index])
				}
				var rawTree struct {
					Operator       string            `json:"operator"`
					ConditionIndex *int              `json:"condition_index"`
					Condition      *Condition        `json:"condition"`
					Children       []json.RawMessage `json:"children"`
				}
				if err = json.Unmarshal(got.Expression, &rawTree); err != nil {
					t.Fatal(err)
				}
				var seen []int
				var walkRaw func(json.RawMessage)
				walkRaw = func(raw json.RawMessage) {
					var node struct {
						Operator       string            `json:"operator"`
						ConditionIndex *int              `json:"condition_index"`
						Condition      *Condition        `json:"condition"`
						Children       []json.RawMessage `json:"children"`
					}
					if err := json.Unmarshal(raw, &node); err != nil {
						t.Fatal(err)
					}
					if node.Operator == "condition" {
						index := -1
						if node.Condition != nil {
							for i, candidate := range got.Conditions {
								if reflect.DeepEqual(*node.Condition, candidate) {
									index = i
									break
								}
							}
						} else if node.ConditionIndex != nil {
							index = *node.ConditionIndex
						}
						seen = append(seen, index)
					}
					for _, child := range node.Children {
						walkRaw(child)
					}
				}
				walkRaw(got.Expression)
				expectedIndices := make([]int, len(got.Conditions))
				for i := range expectedIndices {
					expectedIndices[i] = i
				}
				if len(seen) != len(expectedIndices) || len(seen) > 0 && !reflect.DeepEqual(seen, expectedIndices) {
					t.Fatalf("boolean leaf indices=%v want=%v", seen, expectedIndices)
				}

				expectedScalars := map[int][]string{725: {`TargetNodeCategories[0] == "AI"`, `SourceNodeCategories[1] == "security_finding"`}, 881: {`Timestamp > ago(1d)`, `parse_json(CopilotData)["Messages"][0]["isPrompt"] == 'true'`}, 978: {`UPN has_any(RiskUsers)`}}
				if !reflect.DeepEqual(scalars, expectedScalars[c.index]) {
					t.Fatalf("scalars=%q want=%q", scalars, expectedScalars[c.index])
				}
				type expectedCondition struct {
					field, op, value, source string
					stage                    int
				}
				common := []expectedCondition{{"OperationNameValue", "=~", "Microsoft.Network/networkSecurityGroups/write", `"Microsoft.Network/networkSecurityGroups/write"`, 0}, {"ActivityStatusValue", "==", "Accept", `"Accept"`, 0}, {"SourceAddressPrefix_", "==", "*", `'*'`, 7}, {"SourceAddressPrefixes_", "==", "", `''`, 7}, {"SourceAddressPrefixes_", "==", "0.0.0.0/0", `'0.0.0.0/0'`, 7}, {"Access", "==", "Allow", `"Allow"`, 8}}
				second := append([]expectedCondition(nil), common...)
				second[0].value = "Microsoft.Network/networkSecurityGroups/securityRules/write"
				second[0].source = `"Microsoft.Network/networkSecurityGroups/securityRules/write"`
				second[1].stage = 1
				for i := 2; i < len(second); i++ {
					second[i].stage--
				}
				expectedConditions := map[int][]expectedCondition{85: common, 86: second, 881: {{"ActionType", "==", "CopilotInteraction", `@"CopilotInteraction"`, 1}, {"CopilotPlugin", "==", "EnterpriseSearch", `"EnterpriseSearch"`, 5}, {"PromptCount", ">", "8", "8", 9}}, 978: {{"ActionType", "==", "Add app role assignment grant to user.", `@"Add app role assignment grant to user."`, 0}}}
				for i, want := range expectedConditions[c.index] {
					condition := got.Conditions[i]
					if condition.Field != want.field || condition.Operator != want.op || condition.Value != want.value || condition.PipeStage != want.stage || condition.Negated || condition.RHS == nil || condition.RHS.Source != want.source {
						t.Fatalf("condition %d got=%+v want=%+v", i, condition, want)
					}
					expectedKind := OperandString
					if c.index == 881 && i == 2 {
						expectedKind = OperandNumber
						if condition.RHS.Binding != "MonitorThreshold" {
							t.Fatalf("threshold: %+v", condition.RHS)
						}
					}
					if condition.RHS.Kind != expectedKind {
						t.Fatalf("typed RHS: %+v", condition.RHS)
					}
				}
				for _, stage := range got.Flow.Stages {
					if stage.Pipeline == 0 && !strings.Contains(q, stage.Source) {
						t.Fatalf("stage source not authored: %+v", stage)
					}
				}
				boundFields := map[int]map[string]string{85: {"SourceAddressPrefix_": "SourceAddressPrefix_", "SourceAddressPrefixes_": "SourceAddressPrefixes_", "Access": "Access"}, 86: {"SourceAddressPrefix_": "SourceAddressPrefix_", "SourceAddressPrefixes_": "SourceAddressPrefixes_", "Access": "Access"}, 881: {"CopilotPlugin": "CopilotPlugin", "PromptCount": "PromptCount"}}
				for _, condition := range got.Conditions {
					if field := boundFields[c.index][condition.Field]; field != "" {
						found := false
						for _, binding := range got.Flow.Bindings {
							if binding.Field == field && condition.FieldBinding != nil && condition.FieldBinding.BindingID == binding.ID {
								found = true
								break
							}
						}
						if !found {
							t.Fatalf("binding ownership %+v", condition)
						}
					}
				}
				for _, condition := range got.Conditions {
					if condition.PipeStage >= len(got.Flow.Stages) || condition.StageID != got.Flow.Stages[condition.PipeStage].ID || condition.InputScopeID != got.Flow.Stages[condition.PipeStage].Inputs[0].ScopeID || condition.FieldBinding == nil || condition.FieldBinding.ScopeID != condition.InputScopeID || condition.RHS == nil {
						t.Fatalf("condition owner: %+v", condition)
					}
				}
				requiredBindings := map[int]map[string]string{85: {"SecurityRules_": `todynamic(parse_json(tostring(parse_json(tostring(Properties_d.responseBody)).properties)).securityRules)`, "SourceAddressPrefix_": `tostring(parse_json(tostring(parse_json(tostring(SecurityRules_)).properties)).sourceAddressPrefix)`, "SourceAddressPrefixes_": `tostring(parse_json(tostring(parse_json(tostring(SecurityRules_)).properties)).sourceAddressPrefixes)`, "Access": `tostring(parse_json(tostring(parse_json(tostring(SecurityRules_)).properties)).access)`, "Port": `tostring(parse_json(tostring(parse_json(tostring(SecurityRules_)).properties)).destinationPortRange)`, "NsgName": `split(_ResourceId, '/')[8]`, "NsgRule": `split(_ResourceId, '/')[10]`}, 86: {"SourceAddressPrefix_": `tostring(parse_json(tostring(parse_json(tostring(Properties_d.responseBody)).properties)).sourceAddressPrefix)`, "SourceAddressPrefixes_": `tostring(parse_json(tostring(parse_json(tostring(Properties_d.requestbody)).properties)).sourceAddressPrefixes)`, "Access": `tostring(parse_json(tostring(parse_json(tostring(parse_json(Properties).responseBody)).properties)).access)`, "Port": `tostring(parse_json(tostring(parse_json(tostring(parse_json(Properties).responseBody)).properties)).destinationPortRange)`, "NsgName": `split(_ResourceId, '/')[8]`, "NsgRule": `split(_ResourceId, '/')[10]`}, 725: {"FindingDate": `parse_json(EdgeProperties)["rawData"]["publishedDate"]`, "SecurityRiskLevel": `parse_json(EdgeProperties)["rawData"]["risk"]["riskLevel"]`}, 881: {"UserID": `tostring(RawEventData.UserId)`, "CopilotData": `todynamic(RawEventData.CopilotEventData)`, "CopilotPlugin": `tostring(CopilotData.AISystemPlugin[0].Id)`, "AccountUPN": `UserID`, "PromptCount": `count()`}, 978: {"OauthApp": `parse_json(RawEventData)["Target"][3]["ID"]`, "UPN": `parse_json(RawEventData)["UserId"]`}}
				for field, text := range requiredBindings[c.index] {
					found := false
					for _, binding := range got.Flow.Bindings {
						if binding.Field == field && binding.Expression == text {
							found = true
							break
						}
					}
					if !found {
						t.Fatalf("missing binding %s=%s", field, text)
					}
				}

			})
		}
	}
}
