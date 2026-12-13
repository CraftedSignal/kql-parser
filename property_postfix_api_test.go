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
					Errors     []string          `json:"errors"`
					Incomplete bool              `json:"expression_incomplete"`
					Expression json.RawMessage   `json:"expression"`
					Fragments  []json.RawMessage `json:"expression_fragments"`
					Graph      struct {
						Invocations []struct {
							Complete    bool                 `json:"complete"`
							Diagnostics []DataflowDiagnostic `json:"diagnostics"`
						} `json:"invocations"`
					} `json:"binding_graph"`
					Sources      []string       `json:"data_sources"`
					Patterns     []string       `json:"data_source_patterns"`
					Conditions   []Condition    `json:"conditions"`
					Flow         *QueryDataflow `json:"dataflow"`
					Projected    []string       `json:"projected_fields"`
					Groups       []string       `json:"group_by_fields"`
					Aggregations []Aggregation  `json:"aggregations"`
				}
				if err = json.Unmarshal(b, &got); err != nil {
					t.Fatal(err)
				}
				if c.index == 978 {
					if !got.Incomplete || len(got.Expression) != 0 || len(got.Fragments) != 2 || len(got.Graph.Invocations) != 1 || got.Graph.Invocations[0].Complete || len(got.Graph.Invocations[0].Diagnostics) != 2 || got.Graph.Invocations[0].Diagnostics[0].Code != "unresolved_captured_binding" {
						t.Fatalf("missing captured-binding debt: %s", b)
					}
					combined := struct {
						Operator string            `json:"operator"`
						Children []json.RawMessage `json:"children"`
					}{"and", got.Fragments}
					got.Expression, err = json.Marshal(combined)
					if err != nil {
						t.Fatal(err)
					}
				} else if got.Incomplete {
					t.Fatalf("unexpected incomplete result: %s", b)
				}
				if len(got.Errors) != 0 || len(got.Expression) == 0 || len(got.Conditions) != c.conditions || !reflect.DeepEqual(got.Sources, c.sources) || len(got.Patterns) != 0 || got.Flow == nil {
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
				expectedStageSources := map[int][]string{
					85:  {"where OperationNameValue =~ \"Microsoft.Network/networkSecurityGroups/write\"\n    and ActivityStatusValue == \"Accept\"", "extend SecurityRules_ = todynamic(parse_json(tostring(parse_json(tostring(Properties_d.responseBody)).properties)).securityRules)", "mv-expand SecurityRules_", "extend SourceAddressPrefix_ = tostring(parse_json(tostring(parse_json(tostring(SecurityRules_)).properties)).sourceAddressPrefix)", "extend SourceAddressPrefixes_ = tostring(parse_json(tostring(parse_json(tostring(SecurityRules_)).properties)).sourceAddressPrefixes)", "extend Access = tostring(parse_json(tostring(parse_json(tostring(SecurityRules_)).properties)).access)", "extend Port = tostring(parse_json(tostring(parse_json(tostring(SecurityRules_)).properties)).destinationPortRange)", "where SourceAddressPrefix_ == '*' or SourceAddressPrefixes_ == '' or SourceAddressPrefixes_ == '0.0.0.0/0'", "where Access == \"Allow\"", "extend NsgName = split(_ResourceId, '/')[8]", "extend NsgRule = split(_ResourceId, '/')[10]", "project TimeGenerated, \n          NsgName, \n          NsgRule, \n          ResourceGroup, \n          SourceAddressPrefix_, \n          SourceAddressPrefixes_,\n\t\t  Port,\n          Caller,\n          CallerIpAddress"},
					86:  {"where OperationNameValue =~ \"Microsoft.Network/networkSecurityGroups/securityRules/write\"", "where ActivityStatusValue == \"Accept\"", "extend SourceAddressPrefix_ = tostring(parse_json(tostring(parse_json(tostring(Properties_d.responseBody)).properties)).sourceAddressPrefix)", "extend SourceAddressPrefixes_ = tostring(parse_json(tostring(parse_json(tostring(Properties_d.requestbody)).properties)).sourceAddressPrefixes)", "extend Access = tostring(parse_json(tostring(parse_json(tostring(parse_json(Properties).responseBody)).properties)).access)", "extend Port = tostring(parse_json(tostring(parse_json(tostring(parse_json(Properties).responseBody)).properties)).destinationPortRange)", "where SourceAddressPrefix_ == '*'\n    or SourceAddressPrefixes_ == ''\n    or SourceAddressPrefixes_ == '0.0.0.0/0'", "where Access == \"Allow\"", "extend NsgName = split(_ResourceId, '/')[8]", "extend NsgRule = split(_ResourceId, '/')[10]", "project TimeGenerated, \n    NsgName, \n    NsgRule, \n    ResourceGroup, \n    SourceAddressPrefix_, \n    SourceAddressPrefixes_,\n    Port,\n    Caller,\n    CallerIpAddress"},
					725: {"where TargetNodeCategories[0] == \"AI\"", "where SourceNodeCategories[1] == \"security_finding\"", "extend FindingDate = parse_json(EdgeProperties)[\"rawData\"][\"publishedDate\"]", "extend SecurityRiskLevel = parse_json(EdgeProperties)[\"rawData\"][\"risk\"][\"riskLevel\"]", "project FindingDate, SecurityRiskLevel, TargetNodeName, SourceNodeName"},
					881: {"where Timestamp > ago(1d)", "where ActionType == @\"CopilotInteraction\"", "extend UserID = tostring(RawEventData.UserId)", "extend CopilotData = todynamic(RawEventData.CopilotEventData)", "extend CopilotPlugin = tostring(CopilotData.AISystemPlugin[0].Id)", "where CopilotPlugin == \"EnterpriseSearch\"", "where parse_json(CopilotData)[\"Messages\"][0][\"isPrompt\"] == 'true'", "extend AccountUPN = UserID", "summarize PromptCount=count() by AccountUPN", "where PromptCount > MonitorThreshold"},
					978: {"where ActionType == @\"Add app role assignment grant to user.\"", "extend OauthApp = parse_json(RawEventData)[\"Target\"][3][\"ID\"]", "extend UPN = parse_json(RawEventData)[\"UserId\"]", "where UPN has_any(RiskUsers)\n\n// MIT" + "RE ATT&CK"},
				}
				if len(got.Flow.Stages) != len(expectedStageSources[c.index]) {
					t.Fatalf("stage count: %+v", got.Flow.Stages)
				}
				for i, stage := range got.Flow.Stages {
					if stage.Source != expectedStageSources[c.index][i] {
						t.Fatalf("stage %d source got=%q want=%q", i, stage.Source, expectedStageSources[c.index][i])
					}
				}
				projections := map[int][]string{85: {"TimeGenerated", "NsgName", "NsgRule", "ResourceGroup", "SourceAddressPrefix_", "SourceAddressPrefixes_", "Port", "Caller", "CallerIpAddress"}, 86: {"TimeGenerated", "NsgName", "NsgRule", "ResourceGroup", "SourceAddressPrefix_", "SourceAddressPrefixes_", "Port", "Caller", "CallerIpAddress"}, 725: {"FindingDate", "SecurityRiskLevel", "TargetNodeName", "SourceNodeName"}}
				if want := projections[c.index]; want != nil && !reflect.DeepEqual(got.Projected, want) {
					t.Fatalf("projected got=%v want=%v", got.Projected, want)
				}
				for _, condition := range got.Conditions {
					if condition.PipeStage >= len(got.Flow.Stages) || condition.StageID != got.Flow.Stages[condition.PipeStage].ID || condition.InputScopeID != got.Flow.Stages[condition.PipeStage].Inputs[0].ScopeID || condition.FieldBinding == nil || condition.FieldBinding.ScopeID != condition.InputScopeID || condition.RHS == nil {
						t.Fatalf("condition owner: %+v", condition)
					}
				}
				requiredBindings := map[int]map[string]string{85: {"SecurityRules_": `todynamic(parse_json(tostring(parse_json(tostring(Properties_d.responseBody)).properties)).securityRules)`, "SourceAddressPrefix_": `tostring(parse_json(tostring(parse_json(tostring(SecurityRules_)).properties)).sourceAddressPrefix)`, "SourceAddressPrefixes_": `tostring(parse_json(tostring(parse_json(tostring(SecurityRules_)).properties)).sourceAddressPrefixes)`, "Access": `tostring(parse_json(tostring(parse_json(tostring(SecurityRules_)).properties)).access)`, "Port": `tostring(parse_json(tostring(parse_json(tostring(SecurityRules_)).properties)).destinationPortRange)`, "NsgName": `split(_ResourceId, '/')[8]`, "NsgRule": `split(_ResourceId, '/')[10]`}, 86: {"SourceAddressPrefix_": `tostring(parse_json(tostring(parse_json(tostring(Properties_d.responseBody)).properties)).sourceAddressPrefix)`, "SourceAddressPrefixes_": `tostring(parse_json(tostring(parse_json(tostring(Properties_d.requestbody)).properties)).sourceAddressPrefixes)`, "Access": `tostring(parse_json(tostring(parse_json(tostring(parse_json(Properties).responseBody)).properties)).access)`, "Port": `tostring(parse_json(tostring(parse_json(tostring(parse_json(Properties).responseBody)).properties)).destinationPortRange)`, "NsgName": `split(_ResourceId, '/')[8]`, "NsgRule": `split(_ResourceId, '/')[10]`}, 725: {"FindingDate": `parse_json(EdgeProperties)["rawData"]["publishedDate"]`, "SecurityRiskLevel": `parse_json(EdgeProperties)["rawData"]["risk"]["riskLevel"]`}, 881: {"UserID": `tostring(RawEventData.UserId)`, "CopilotData": `todynamic(RawEventData.CopilotEventData)`, "CopilotPlugin": `tostring(CopilotData.AISystemPlugin[0].Id)`, "AccountUPN": `UserID`, "PromptCount": `count()`}, 978: {"OauthApp": `parse_json(RawEventData)["Target"][3]["ID"]`, "UPN": `parse_json(RawEventData)["UserId"]`}}
				bindingStages := map[int]map[string]int{85: {"SecurityRules_": 1, "SourceAddressPrefix_": 3, "SourceAddressPrefixes_": 4, "Access": 5, "Port": 6, "NsgName": 9, "NsgRule": 10}, 86: {"SourceAddressPrefix_": 2, "SourceAddressPrefixes_": 3, "Access": 4, "Port": 5, "NsgName": 8, "NsgRule": 9}, 725: {"FindingDate": 2, "SecurityRiskLevel": 3}, 881: {"UserID": 2, "CopilotData": 3, "CopilotPlugin": 4, "AccountUPN": 7, "PromptCount": 8}, 978: {"OauthApp": 1, "UPN": 2}}
				defining := map[string]FieldBinding{}
				for field, text := range requiredBindings[c.index] {
					stage := got.Flow.Stages[bindingStages[c.index][field]]
					var matches []FieldBinding
					for _, binding := range got.Flow.Bindings {
						if binding.Field == field && binding.Expression == text && binding.StageID == stage.ID && binding.Ordinal == 0 {
							matches = append(matches, binding)
						}
					}
					if len(matches) != 1 {
						t.Fatalf("binding %s=%s at %s: %+v", field, text, stage.ID, matches)
					}
					binding := matches[0]
					if binding.ID == "" || binding.InputScopeID != stage.Inputs[0].ScopeID || len(stage.BindingIDs) == 0 || stage.BindingIDs[0] != binding.ID {
						t.Fatalf("binding stage owner: %+v stage=%+v", binding, stage)
					}
					defining[field] = binding
				}
				boundFields := map[int][]string{85: {"SourceAddressPrefix_", "SourceAddressPrefixes_", "Access"}, 86: {"SourceAddressPrefix_", "SourceAddressPrefixes_", "Access"}, 881: {"CopilotPlugin", "PromptCount"}}
				for _, condition := range got.Conditions {
					for _, field := range boundFields[c.index] {
						if condition.Field == field && (condition.FieldBinding == nil || condition.FieldBinding.BindingID != defining[field].ID) {
							t.Fatalf("wrong binding for %+v", condition)
						}
					}
				}
				if c.index == 881 {
					stage := got.Flow.Stages[8]
					if !reflect.DeepEqual(got.Groups, []string{"AccountUPN"}) || len(got.Aggregations) != 1 {
						t.Fatalf("aggregate/groups: %+v %v", got.Aggregations, got.Groups)
					}
					aggregate := got.Aggregations[0]
					if aggregate.Function != "count" || aggregate.Column != "PromptCount" || aggregate.PipeStage != 8 || aggregate.StageID != stage.ID || aggregate.BindingID != defining["PromptCount"].ID || stage.OutputScopeID != got.Flow.Stages[9].Inputs[0].ScopeID {
						t.Fatalf("aggregate ownership: %+v", aggregate)
					}
					var groups []FieldBinding
					for _, binding := range got.Flow.Bindings {
						if binding.StageID == stage.ID && binding.Field == "AccountUPN" && binding.Expression == "AccountUPN" && binding.Ordinal == 1 && binding.Kind == "group" {
							groups = append(groups, binding)
						}
					}
					if len(groups) != 1 || groups[0].ID == defining["PromptCount"].ID || len(stage.BindingIDs) != 2 || stage.BindingIDs[0] != defining["PromptCount"].ID || stage.BindingIDs[1] != groups[0].ID || groups[0].InputScopeID != stage.Inputs[0].ScopeID {
						t.Fatalf("group binding: %+v stage=%+v", groups, stage)
					}
				}

			})
		}
	}
}
