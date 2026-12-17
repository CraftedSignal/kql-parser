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

type expectedPredicateUse struct {
	name       string
	start, end int
	text       string
}

var expectedPredicateUses = map[int][]expectedPredicateUse{
	340: {{"validTables", 646, 657, "QueryText has_any (validTables)"}},
	342: {{"validTables", 684, 695, "QueryText has_any (validTables)"}},
	343: {{"validTables", 669, 680, "QueryText has_any (validTables)"}},
	770: {{"OSINTSHA256", 839, 850, "SHA256 has_any(OSINTSHA256)"}, {"OSINTDOMAIN", 941, 952, "UrlDomain has_any(OSINTDOMAIN)"}, {"OSINTURL", 969, 977, "Url has_any(OSINTURL)"}, {"OSINTMD5", 1106, 1114, "MD5 has_any(OSINTMD5)"}, {"OSINTSHA1", 1132, 1141, "SHA1 has_any(OSINTSHA1)"}, {"OSINTSHA256", 1161, 1172, "SHA256 has_any(OSINTSHA256)"}, {"OSINTIP", 1319, 1326, "RemoteIP has_any (OSINTIP)"}, {"OSINTDOMAIN", 1350, 1361, "RemoteUrl has_any (OSINTDOMAIN)"}, {"OSINTDOMAIN", 1601, 1612, "HttpHost has_any(OSINTDOMAIN)"}},
	771: {{"OSINTSHA256", 892, 903, "SHA256 has_any(OSINTSHA256)"}, {"OSINTDOMAIN", 994, 1005, "UrlDomain has_any(OSINTDOMAIN)"}, {"OSINTURL", 1022, 1030, "Url has_any(OSINTURL)"}, {"OSINTMD5", 1159, 1167, "MD5 has_any(OSINTMD5)"}, {"OSINTSHA1", 1185, 1194, "SHA1 has_any(OSINTSHA1)"}, {"OSINTSHA256", 1214, 1225, "SHA256 has_any(OSINTSHA256)"}, {"OSINTIP", 1372, 1379, "RemoteIP has_any (OSINTIP)"}, {"OSINTDOMAIN", 1403, 1414, "RemoteUrl has_any (OSINTDOMAIN)"}, {"OSINTDOMAIN", 1654, 1665, "HttpHost has_any(OSINTDOMAIN)"}},
	772: {{"OSINTSHA256", 839, 850, "SHA256 has_any(OSINTSHA256)"}, {"OSINTDOMAIN", 941, 952, "UrlDomain has_any(OSINTDOMAIN)"}, {"OSINTURL", 969, 977, "Url has_any(OSINTURL)"}, {"OSINTMD5", 1106, 1114, "MD5 has_any(OSINTMD5)"}, {"OSINTSHA1", 1132, 1141, "SHA1 has_any(OSINTSHA1)"}, {"OSINTSHA256", 1161, 1172, "SHA256 has_any(OSINTSHA256)"}, {"OSINTIP", 1319, 1326, "RemoteIP has_any (OSINTIP)"}, {"OSINTDOMAIN", 1350, 1361, "RemoteUrl has_any (OSINTDOMAIN)"}, {"OSINTDOMAIN", 1601, 1612, "HttpHost has_any(OSINTDOMAIN)"}},
	773: {{"OSINTSHA256", 839, 850, "SHA256 has_any(OSINTSHA256)"}, {"OSINTDOMAIN", 941, 952, "UrlDomain has_any(OSINTDOMAIN)"}, {"OSINTURL", 969, 977, "Url has_any(OSINTURL)"}, {"OSINTMD5", 1106, 1114, "MD5 has_any(OSINTMD5)"}, {"OSINTSHA1", 1132, 1141, "SHA1 has_any(OSINTSHA1)"}, {"OSINTSHA256", 1161, 1172, "SHA256 has_any(OSINTSHA256)"}, {"OSINTIP", 1319, 1326, "RemoteIP has_any (OSINTIP)"}, {"OSINTDOMAIN", 1350, 1361, "RemoteUrl has_any (OSINTDOMAIN)"}, {"OSINTDOMAIN", 1601, 1612, "HttpHost has_any(OSINTDOMAIN)"}},
	774: {{"OSINTSHA256", 950, 961, "SHA256 has_any(OSINTSHA256)"}, {"OSINTDOMAIN", 1052, 1063, "UrlDomain has_any(OSINTDOMAIN)"}, {"OSINTURL", 1080, 1088, "Url has_any(OSINTURL)"}, {"OSINTMD5", 1217, 1225, "MD5 has_any(OSINTMD5)"}, {"OSINTSHA1", 1243, 1252, "SHA1 has_any(OSINTSHA1)"}, {"OSINTSHA256", 1272, 1283, "SHA256 has_any(OSINTSHA256)"}, {"OSINTIP", 1430, 1437, "RemoteIP has_any (OSINTIP)"}, {"OSINTDOMAIN", 1461, 1472, "RemoteUrl has_any (OSINTDOMAIN)"}, {"OSINTDOMAIN", 1712, 1723, "HttpHost has_any(OSINTDOMAIN)"}},
	775: {{"OSINTSHA256", 883, 894, "SHA256 has_any(OSINTSHA256)"}, {"OSINTDOMAIN", 985, 996, "UrlDomain has_any(OSINTDOMAIN)"}, {"OSINTURL", 1013, 1021, "Url has_any(OSINTURL)"}, {"OSINTMD5", 1150, 1158, "MD5 has_any(OSINTMD5)"}, {"OSINTSHA1", 1176, 1185, "SHA1 has_any(OSINTSHA1)"}, {"OSINTSHA256", 1205, 1216, "SHA256 has_any(OSINTSHA256)"}, {"OSINTIP", 1363, 1370, "RemoteIP has_any (OSINTIP)"}, {"OSINTDOMAIN", 1394, 1405, "RemoteUrl has_any (OSINTDOMAIN)"}, {"OSINTDOMAIN", 1645, 1656, "HttpHost has_any(OSINTDOMAIN)"}},
	837: {{"OSINTSHA256", 880, 891, "SHA256 has_any(OSINTSHA256)"}, {"OSINTDOMAIN", 982, 993, "UrlDomain has_any(OSINTDOMAIN)"}, {"OSINTURL", 1010, 1018, "Url has_any(OSINTURL)"}, {"OSINTMD5", 1147, 1155, "MD5 has_any(OSINTMD5)"}, {"OSINTSHA1", 1173, 1182, "SHA1 has_any(OSINTSHA1)"}, {"OSINTSHA256", 1202, 1213, "SHA256 has_any(OSINTSHA256)"}, {"OSINTIP", 1360, 1367, "RemoteIP has_any (OSINTIP)"}, {"OSINTDOMAIN", 1391, 1402, "RemoteUrl has_any (OSINTDOMAIN)"}, {"OSINTDOMAIN", 1642, 1653, "HttpHost has_any(OSINTDOMAIN)"}},
	843: {{"OSINTSHA256", 427, 438, "SHA256 has_any(OSINTSHA256)"}, {"OSINTSHA256", 570, 581, "SHA256 has_any(OSINTSHA256)"}},
	846: {{"OSINTSHA256", 2134, 2145, "SHA256 has_any(OSINTSHA256)"}, {"OSINTDOMAIN", 2236, 2247, "UrlDomain has_any(OSINTDOMAIN)"}, {"OSINTURL", 2264, 2272, "Url has_any(OSINTURL)"}, {"OSINTMD5", 2401, 2409, "MD5 has_any(OSINTMD5)"}, {"OSINTSHA1", 2427, 2436, "SHA1 has_any(OSINTSHA1)"}, {"OSINTSHA256", 2456, 2467, "SHA256 has_any(OSINTSHA256)"}, {"OSINTIP", 2614, 2621, "RemoteIP has_any (OSINTIP)"}, {"OSINTDOMAIN", 2645, 2656, "RemoteUrl has_any (OSINTDOMAIN)"}, {"OSINTDOMAIN", 2896, 2907, "HttpHost has_any(OSINTDOMAIN)"}},
	891: {{"OSINTSHA256", 750, 761, "SHA256 has_any(OSINTSHA256)"}, {"OSINTDOMAIN", 852, 863, "UrlDomain has_any(OSINTDOMAIN)"}, {"OSINTURL", 880, 888, "Url has_any(OSINTURL)"}, {"OSINTMD5", 1017, 1025, "MD5 has_any(OSINTMD5)"}, {"OSINTSHA1", 1043, 1052, "SHA1 has_any(OSINTSHA1)"}, {"OSINTSHA256", 1072, 1083, "SHA256 has_any(OSINTSHA256)"}, {"OSINTIP", 1230, 1237, "RemoteIP has_any (OSINTIP)"}, {"OSINTDOMAIN", 1261, 1272, "RemoteUrl has_any (OSINTDOMAIN)"}, {"OSINTDOMAIN", 1512, 1523, "HttpHost has_any(OSINTDOMAIN)"}},
	978: {{"RiskUsers", 1048, 1057, "UPN has_any(RiskUsers)"}},
}

func TestPredicateBindingOriginals(t *testing.T) {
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
		index   int
		hash    string
		minimum int
	}{
		{340, "edef8ddddb86381b41c04547502fae3140dbccab76ce4d6dffd6166a34c547cc", 1},
		{342, "6c62494670405e2afce10fa096834248de48a3b611175bc1334a9ff933097490", 1},
		{343, "df77f977f34e28e4992b0cf030a75421539ec1e03bdde931e927ecb9a610290e", 1},
		{770, "92702765bd18aa3ef89b4c040804f25def3866c2a7696e2a3a90378c5f71071b", 9},
		{771, "e341e484898ffe2ca6a119bda4f803f5c3fc8064871be0446787540cc8140b9a", 9},
		{772, "2dd1315dee62033406b98961925184a14585a76da73b2bfc48bebdc2b76f29af", 9},
		{773, "ca296e77d71ffa5c9eaf1e484d34f0e0f55f958ca7b864a6e522fdf7c216dd50", 9},
		{774, "3f05beb10bc8cd9fa2ca4bdd667bb15e5f1e32558c914bd7c4fa7debe361a12f", 9},
		{775, "7c1a631641259b47dd6f63836144d32be96dcb9a5911d23c8052f5fab9311211", 9},
		{837, "3d5fd87d5d455d018932cae74c2f2d289814c049bf302e3d5dddb8697b3e5be3", 9},
		{843, "d029b0955ac5361682b32905f1d863af3d5461973e1f4d4aacebdcf9b4a323a3", 2},
		{846, "83ebaaa43693c44f851ea476f28f4a8d05b012629c7bd9affc1c3b057b93dabd", 9},
		{891, "7e5d3c9828fade0e040bb629249abc06b4a2aaa034cb50933ec5115628d7beb1", 9},
		{978, "c173c9282ce500c225bf4b41dab299f7c6e9585a5adeba89243702853b74564e", 1},
	}
	for _, c := range cases {
		q := corpus[c.index].Query
		sum := sha256.Sum256([]byte(q))
		if hex.EncodeToString(sum[:]) != c.hash {
			t.Fatalf("hash %d", c.index)
		}
		ctx := context.Background()
		results := map[string]any{"extract": ExtractConditions(q), "extract-context": ExtractConditionsContext(ctx, q), "extract-declarations": ExtractConditionsWithDeclarations(q), "extract-declarations-context": ExtractConditionsWithDeclarationsContext(ctx, q), "semantic": AnalyzeQuery(q), "semantic-context": AnalyzeQueryContext(ctx, q), "semantic-declarations": AnalyzeQueryWithDeclarations(q), "semantic-declarations-context": AnalyzeQueryWithDeclarationsContext(ctx, q)}
		for name, r := range results {
			t.Run(fmt.Sprintf("%d/%s", c.index, name), func(t *testing.T) {
				b, err := json.Marshal(r)
				if err != nil {
					t.Fatal(err)
				}
				var v any
				if err = json.Unmarshal(b, &v); err != nil {
					t.Fatal(err)
				}
				ids := map[string]bool{}
				scalarTexts := map[string]string{}
				var walk func(any)
				walk = func(x any) {
					switch n := x.(type) {
					case map[string]any:
						if links, ok := n["tabular_inputs"].([]any); ok {
							for _, link := range links {
								m := link.(map[string]any)
								if m["resolution"] != "schema_dependent" {
									t.Fatalf("unexpected resolution: %v", m)
								}
								alt, ok := m["column_alternative"].(map[string]any)
								if !ok || alt["kind"] != "unknown" || alt["scope_id"] != n["input_scope_id"] {
									t.Fatalf("missing column alternative: %v", m)
								}
								if m["operand_ordinal"] != float64(0) || m["column_ordinal"] != float64(0) {
									t.Fatalf("invalid dependency ordinal: %v", m)
								}
								id, _ := m["invocation_id"].(string)
								if id != "" {
									ids[id] = true
									text, _ := n["text"].(string)
									if previous := scalarTexts[id]; previous != "" && previous != text {
										t.Fatalf("dependency reused with different text")
									}
									scalarTexts[id] = text
								}
							}
						}
						for _, child := range n {
							walk(child)
						}
					case []any:
						for _, child := range n {
							walk(child)
						}
					}
				}
				walk(v)
				if len(ids) != c.minimum {
					t.Fatalf("predicate-owned invocations: got=%d want=%d", len(ids), c.minimum)
				}
				var envelope struct {
					Graph struct {
						Declarations []BindingDeclaration `json:"declarations"`
						Invocations  []struct {
							ID                  string               `json:"id"`
							ParentID            string               `json:"parent_id"`
							Complete            bool                 `json:"complete"`
							PredicateResolution string               `json:"predicate_resolution"`
							Diagnostics         []DataflowDiagnostic `json:"diagnostics"`
							DeclarationID       string               `json:"declaration_id"`
							Kind                string               `json:"kind"`
							SourceSpan          AuthoredSourceSpan   `json:"source_span"`
							Body                json.RawMessage      `json:"body"`
						} `json:"invocations"`
					} `json:"binding_graph"`
				}
				if err = json.Unmarshal(b, &envelope); err != nil {
					t.Fatal(err)
				}
				declarations := map[string]BindingDeclaration{}
				for _, decl := range envelope.Graph.Declarations {
					declarations[decl.ID] = decl
				}
				matches := map[int]bool{}
				for _, inv := range envelope.Graph.Invocations {
					if !ids[inv.ID] {
						continue
					}
					decl := declarations[inv.DeclarationID]
					if inv.PredicateResolution != "schema_dependent" {
						t.Fatalf("invocation conditionality: %+v", inv)
					}
					matched := false
					for i, want := range expectedPredicateUses[c.index] {
						if inv.SourceSpan.StartByte == want.start && inv.SourceSpan.EndByte == want.end && decl.Name == want.name && inv.Kind == "let" && decl.Tabular && len(inv.Body) > 0 && string(inv.Body) != "null" {
							// These owners and paths follow the authored Scan declarations and where clauses.
							owner, position, stage, source, width := "", "scalar", 1, "where "+want.text, 0
							if c.index == 978 {
								stage = 3
								source += "\n\n// MIT" + "RE ATT&CK"
							}
							if c.index >= 770 && c.index != 978 {
								owners := []string{"ScanEmailAttachments", "ScanEmailURLs", "ScanEmailURLs", "ScanEndpointFiles", "ScanEndpointFiles", "ScanEndpointFiles", "ScanEndpointNetwork1", "ScanEndpointNetwork1", "ScanEndpointNetwork2"}
								positions := []string{"scalar", "or/0", "or/1", "or/0", "or/1", "or/2", "or/0", "or/1", "scalar"}
								stages := []int{1, 1, 1, 2, 2, 2, 2, 2, 4}
								if c.index == 843 {
									owners = []string{"ScanEmailAttachments", "ScanEndpointFiles"}
									positions = []string{"scalar", "scalar"}
									stages = []int{1, 2}
								}
								owner, position, stage = owners[i], positions[i], stages[i]
								if c.index != 843 {
									sources := []string{"where SHA256 has_any(OSINTSHA256)", "where UrlDomain has_any(OSINTDOMAIN) or Url has_any(OSINTURL)", "where UrlDomain has_any(OSINTDOMAIN) or Url has_any(OSINTURL)", "where MD5 has_any(OSINTMD5) or SHA1 has_any(OSINTSHA1) or SHA256 has_any(OSINTSHA256)", "where MD5 has_any(OSINTMD5) or SHA1 has_any(OSINTSHA1) or SHA256 has_any(OSINTSHA256)", "where MD5 has_any(OSINTMD5) or SHA1 has_any(OSINTSHA1) or SHA256 has_any(OSINTSHA256)", "where RemoteIP has_any (OSINTIP) or RemoteUrl has_any (OSINTDOMAIN)", "where RemoteIP has_any (OSINTIP) or RemoteUrl has_any (OSINTDOMAIN)", "where HttpHost has_any(OSINTDOMAIN)"}
									widths := []int{0, 2, 2, 3, 3, 3, 2, 2, 0}
									source, width = sources[i], widths[i]
								}
							}
							ownerBody := v
							if owner == "" {
								if inv.ParentID != "" {
									t.Fatalf("root occurrence has parent %q", inv.ParentID)
								}
							} else {
								foundOwner := false
								for _, parent := range envelope.Graph.Invocations {
									if parent.ID == inv.ParentID && declarations[parent.DeclarationID].Name == owner {
										if err = json.Unmarshal(parent.Body, &ownerBody); err != nil {
											t.Fatal(err)
										}
										foundOwner = true
										break
									}
								}
								if !foundOwner {
									t.Fatalf("expected parent %s for %s", owner, inv.ID)
								}
							}
							if !authoredScalarAt(ownerBody, inv.ID, want.text, position, stage, source, width) {
								t.Fatalf("owner or Boolean position %s %s: %s", owner, position, want.text)
							}
							if scalarTexts[inv.ID] != want.text {
								t.Fatalf("scalar source: got %q want %q", scalarTexts[inv.ID], want.text)
							}
							if matches[i] {
								t.Fatalf("reused source occurrence %+v", want)
							}
							matches[i] = true
							matched = true
							break
						}
					}
					if !matched {
						t.Fatalf("unexpected invocation %s %+v decl=%+v", inv.ID, inv.SourceSpan, decl)
					}
					var body ParseResult
					if err = json.Unmarshal(inv.Body, &body); err != nil {
						t.Fatal(err)
					}
					if decl.Name == "RiskUsers" {
						if inv.Complete || len(inv.Diagnostics) != 2 || inv.Diagnostics[0].Code != "unresolved_captured_binding" || inv.Diagnostics[0].Message != "captured scalar binding OauthRiskLevel depends on unknown row schema" || inv.Diagnostics[1].Code != "unresolved_captured_binding" || inv.Diagnostics[1].Message != "captured scalar binding OauthBlastRadius depends on unknown row schema" || body.ExpressionIncomplete || body.Dataflow == nil || !body.Dataflow.Complete || len(body.Conditions) != 3 || len(body.Dataflow.Stages) != 5 {
							t.Fatalf("RiskUsers body incomplete: %s", inv.Body)
						}
						fields := []string{"RiskLevel", "BlastRadius", "RiskState"}
						values := []string{"High", "High", "AtRisk"}
						operators := []string{"has", "has", "=="}
						for i, condition := range body.Conditions {
							if condition.Field != fields[i] || condition.Operator != operators[i] || condition.Value != values[i] || condition.PipeStage != i || condition.StageID != body.Dataflow.Stages[i].ID || condition.InputScopeID != body.Dataflow.Stages[i].Inputs[0].ScopeID || condition.Negated {
								t.Fatalf("RiskUsers predicate: %+v", condition)
							}
						}
						for i, binding := range []string{"OauthRiskLevel", "OauthBlastRadius"} {
							rhs := body.Conditions[i].RHS
							if rhs == nil || rhs.Kind != OperandList || len(rhs.Items) != 2 || !reflect.DeepEqual(body.Conditions[i].Alternatives, []string{"High", "Medium"}) {
								t.Fatalf("list predicate: %+v", body.Conditions[i])
							}
							for j, value := range []string{"High", "Medium"} {
								item := rhs.Items[j]
								if item.Kind != OperandString || item.Value != value || item.Source != `"`+value+`"` || item.Binding != binding {
									t.Fatalf("literal item: %+v", item)
								}
							}
						}
						last := body.Conditions[2]
						if last.Operator != "==" || last.RHS == nil || last.RHS.Kind != OperandString || last.RHS.Source != `"AtRisk"` {
							t.Fatalf("risk state: %+v", last)
						}
						if body.Expression == nil || body.Expression.Operator != BooleanAnd || len(body.Expression.Children) != 3 {
							t.Fatalf("RiskUsers Boolean: %+v", body.Expression)
						}
						var semanticBody struct {
							Expression *SemanticExpression `json:"expression"`
						}
						if err = json.Unmarshal(inv.Body, &semanticBody); err != nil {
							t.Fatal(err)
						}
						for i, leaf := range body.Expression.Children {
							if leaf.Operator != BooleanCondition || (!strings.HasPrefix(name, "semantic") && leaf.ConditionIndex != i) {
								t.Fatalf("RiskUsers Boolean leaf: %+v", leaf)
							}
							if strings.HasPrefix(name, "semantic") && (semanticBody.Expression == nil || len(semanticBody.Expression.Children) != 3 || semanticBody.Expression.Children[i].Condition == nil || !reflect.DeepEqual(*semanticBody.Expression.Children[i].Condition, body.Conditions[i])) {
								t.Fatalf("semantic leaf mismatch: %+v", semanticBody.Expression)
							}
						}
						expectedStages := []string{`where RiskLevel has_any(OauthRiskLevel)`, `where BlastRadius has_any(OauthBlastRadius)`, `where RiskState == "AtRisk"`, `summarize arg_max(TimeGenerated, *) by AccountUPN`, `distinct AccountUPN`}
						for i, stage := range body.Dataflow.Stages {
							if stage.Source != expectedStages[i] || stage.PipeStage != i || len(stage.Inputs) != 1 || i > 0 && stage.Inputs[0].ScopeID != body.Dataflow.Stages[i-1].OutputScopeID {
								t.Fatalf("child stage: %+v", stage)
							}
						}
						if len(body.Dataflow.Bindings) != 2 || len(body.Dataflow.Scopes) != 6 {
							t.Fatalf("child flow: %+v", body.Dataflow)
						}
						group, distinct := body.Dataflow.Bindings[0], body.Dataflow.Bindings[1]
						aggStage, distinctStage := body.Dataflow.Stages[3], body.Dataflow.Stages[4]
						if group.Field != "AccountUPN" || group.Kind != "group" || group.Expression != "AccountUPN" || group.StageID != aggStage.ID || group.InputScopeID != aggStage.Inputs[0].ScopeID || group.Ordinal != 0 || distinct.Field != "AccountUPN" || distinct.Kind != "passthrough" || distinct.StageID != distinctStage.ID || distinct.InputScopeID != aggStage.OutputScopeID || distinct.Ordinal != 0 || !body.Dataflow.Scopes[4].SchemaUnknown || body.Dataflow.Scopes[5].Mode != "closed" || !reflect.DeepEqual(body.Dataflow.Scopes[5].BindingIDs, []string{distinct.ID}) {
							t.Fatalf("child field ownership: %+v", body.Dataflow)
						}
						if body.Dataflow.Stages[3].Source != `summarize arg_max(TimeGenerated, *) by AccountUPN` || body.Dataflow.Stages[4].Source != `distinct AccountUPN` || len(body.Aggregations) != 1 || body.Aggregations[0].Result == nil || !body.Aggregations[0].Result.SchemaUnknown || body.Aggregations[0].Result.WildcardInputScopeID != body.Dataflow.Stages[3].Inputs[0].ScopeID {
							t.Fatalf("RiskUsers aggregate ownership: %s", inv.Body)
						}
					}
					types := map[string]string{"OSINTSHA256": "hash_sha256", "OSINTSHA1": "hash_sha1", "OSINTMD5": "hash_md5", "OSINTDOMAIN": "domain", "OSINTURL": "url", "OSINTIP": "ip"}
					if value := types[decl.Name]; value != "" {
						if len(body.Conditions) != 1 || body.Conditions[0].Field != "Type" || body.Conditions[0].Operator != "==" || body.Conditions[0].Value != value || body.Conditions[0].RHS == nil || body.Conditions[0].RHS.Kind != OperandString || body.Conditions[0].RHS.Source != `"`+value+`"` || body.Dataflow == nil || len(body.Dataflow.Stages) != 2 || body.Dataflow.Stages[0].Source != `where Type == "`+value+`"` || body.Dataflow.Stages[1].Source != `project Value` {
							t.Fatalf("OSINT body: %s", inv.Body)
						}
						found := false
						for _, child := range envelope.Graph.Invocations {
							if child.ParentID == inv.ID && declarations[child.DeclarationID].Name == "WeeklyOSINT" {
								var childBody ParseResult
								if err = json.Unmarshal(child.Body, &childBody); err != nil {
									t.Fatal(err)
								}
								// These fixed, hashed originals declare one WeeklyOSINT source
								// before the first semicolon; derive bytes from input, not output.
								authored := strings.SplitN(strings.SplitN(q, "let WeeklyOSINT=", 2)[1], ";", 2)[0]
								if !child.Complete || len(childBody.Errors) != 0 {
									t.Fatalf("constructor ownership incomplete: %s", child.Body)
								}
								assertExternaldataSource(t, &childBody, authored, []string{"Type", "Value", "Source"}, []string{"string", "string", "string"})
								found = true
							}
						}
						if !found {
							t.Fatalf("missing WeeklyOSINT child for %s", inv.ID)
						}
					}
					if decl.Name == "validTables" {
						if body.Dataflow == nil || len(body.Dataflow.Stages) != 2 || body.Dataflow.Stages[0].Source != `where TimeGenerated > ago(timerange)` || body.Dataflow.Stages[1].Source != `distinct DataType` || len(body.DataSources) != 1 || body.DataSources[0] != "Usage" {
							t.Fatalf("validTables body: %s", inv.Body)
						}
						if body.Expression == nil || body.Expression.Operator != BooleanScalar || body.Expression.Scalar == nil || body.Expression.Scalar.Text != "TimeGenerated > ago(timerange)" || body.Expression.Scalar.EnvironmentID == "" || body.Expression.Scalar.StageID != body.Dataflow.Stages[0].ID || body.Expression.Scalar.InputScopeID != body.Dataflow.Stages[0].Inputs[0].ScopeID || len(body.Dataflow.Bindings) != 1 || body.Dataflow.Bindings[0].Field != "DataType" || body.Dataflow.Bindings[0].StageID != body.Dataflow.Stages[1].ID || body.Dataflow.Bindings[0].InputScopeID != body.Dataflow.Stages[0].OutputScopeID || body.Dataflow.Bindings[0].Ordinal != 0 {
							t.Fatalf("validTables time or distinct owner: %s", inv.Body)
						}

					}

				}
				if len(matches) != len(expectedPredicateUses[c.index]) {
					t.Fatalf("missing source occurrence: %+v", matches)
				}

			})
		}
	}
}

// authoredScalarAt verifies the occurrence within its containing result's Boolean tree.
func authoredScalarAt(body any, id, text, wantPath string, stage int, source string, width int) bool {
	m, ok := body.(map[string]any)
	if !ok {
		return false
	}
	var visit func(any, string) bool
	visit = func(x any, path string) bool {
		n, ok := x.(map[string]any)
		if !ok {
			return false
		}
		op, _ := n["operator"].(string)
		if op == "or" && width > 0 && len(asAnySlice(n["children"])) != width {
			return false
		}
		if op == "scalar" {
			scalar, _ := n["scalar"].(map[string]any)
			flow, _ := m["dataflow"].(map[string]any)
			stages := asAnySlice(flow["stages"])
			if stage >= len(stages) {
				return false
			}
			st, _ := stages[stage].(map[string]any)
			inputs := asAnySlice(st["inputs"])
			if len(inputs) != 1 {
				return false
			}
			input, _ := inputs[0].(map[string]any)
			if st["source"] != source || scalar["text"] != text || scalar["stage_id"] != st["id"] || scalar["input_scope_id"] != input["scope_id"] || scalar["environment_id"] == "" {
				return false
			}
			for _, raw := range asAnySlice(scalar["tabular_inputs"]) {
				link, _ := raw.(map[string]any)
				if link["invocation_id"] == id {
					return path == wantPath || path == "" && wantPath == "scalar"
				}
			}
		}
		if path == "" && op == "and" && authoredInterStageConjunction(m, n) {
			for _, child := range asAnySlice(n["children"]) {
				if visit(child, "") {
					return true
				}
			}
			return false
		}
		for i, child := range asAnySlice(n["children"]) {
			next := fmt.Sprintf("%s/%d", op, i)
			if path != "" {
				next = path + "/" + next
			}
			if visit(child, next) {
				return true
			}
		}
		return false
	}
	if visit(m["expression"], "") {
		return true
	}
	for _, f := range asAnySlice(m["expression_fragments"]) {
		if visit(f, "") {
			return true
		}
	}
	return false
}

// Permit a pipeline conjunction only after every child has one independently
// verified stage/read owner and those owners are distinct across the children.
// Same-stage AND and NOT retain their authored Boolean path.
func authoredInterStageConjunction(body, expression map[string]any) bool {
	flow, _ := body["dataflow"].(map[string]any)
	reads := map[string]string{}
	for _, raw := range asAnySlice(flow["stages"]) {
		stage, _ := raw.(map[string]any)
		inputs := asAnySlice(stage["inputs"])
		if len(inputs) == 1 {
			input, _ := inputs[0].(map[string]any)
			id, _ := stage["id"].(string)
			scope, _ := input["scope_id"].(string)
			reads[id] = scope
		}
	}
	var owner func(any) (string, bool)
	owner = func(raw any) (string, bool) {
		node, ok := raw.(map[string]any)
		if !ok {
			return "", false
		}
		op, _ := node["operator"].(string)
		var payload map[string]any
		switch op {
		case "scalar":
			payload, _ = node["scalar"].(map[string]any)
		case "condition":
			payload, _ = node["condition"].(map[string]any)
			if payload == nil {
				index, ok := node["condition_index"].(float64)
				conditions := asAnySlice(body["conditions"])
				if !ok || index < 0 || int(index) >= len(conditions) || index != float64(int(index)) {
					return "", false
				}
				payload, _ = conditions[int(index)].(map[string]any)
			}
		case "and", "or":
			children := asAnySlice(node["children"])
			if len(children) < 2 {
				return "", false
			}
			id := ""
			for _, child := range children {
				next, ok := owner(child)
				if !ok || id != "" && id != next {
					return "", false
				}
				id = next
			}
			return id, true
		default:
			return "", false
		}
		id, _ := payload["stage_id"].(string)
		scope, _ := payload["input_scope_id"].(string)
		return id, id != "" && scope != "" && reads[id] == scope
	}
	children := asAnySlice(expression["children"])
	if len(children) < 2 {
		return false
	}
	seen := map[string]bool{}
	seenReads := map[string]bool{}
	for _, child := range children {
		id, ok := owner(child)
		if !ok || seen[id] || seenReads[reads[id]] {
			return false
		}
		seen[id] = true
		seenReads[reads[id]] = true
	}
	return true
}

func asAnySlice(v any) []any { a, _ := v.([]any); return a }

// A source-schema repair can turn old fragments into a complete conjunction.
// This helper oracle must distinguish separate authored stages from a new
// same-stage Boolean wrapper and reject corrupt source/read ownership.
func TestAuthoredScalarAtInterStageConjunction(t *testing.T) {
	makeBody := func() map[string]any {
		leaf := func(id, scope, text string) map[string]any {
			return map[string]any{"operator": "scalar", "scalar": map[string]any{"stage_id": id, "input_scope_id": scope, "environment_id": "e0", "text": text, "tabular_inputs": []any{map[string]any{"invocation_id": "i0"}}}}
		}
		return map[string]any{"dataflow": map[string]any{"stages": []any{map[string]any{"id": "t0", "source": "where A==1", "inputs": []any{map[string]any{"scope_id": "s0"}}}, map[string]any{"id": "t1", "source": "where X has_any(Y)", "inputs": []any{map[string]any{"scope_id": "s1"}}}}}, "expression": map[string]any{"operator": "and", "children": []any{leaf("t0", "s0", "A==1"), leaf("t1", "s1", "X has_any(Y)")}}}
	}
	for _, tc := range []struct {
		name   string
		change func(map[string]any)
		want   bool
	}{
		{"distinct stages", func(map[string]any) {}, true},
		{"same stage wrapping", func(m map[string]any) {
			children := m["expression"].(map[string]any)["children"].([]any)
			first := children[0].(map[string]any)["scalar"].(map[string]any)
			first["stage_id"] = "t1"
			first["input_scope_id"] = "s1"
		}, false},
		{"wrong stage", func(m map[string]any) {
			m["expression"].(map[string]any)["children"].([]any)[1].(map[string]any)["scalar"].(map[string]any)["stage_id"] = "t0"
		}, false},
		{"wrong read", func(m map[string]any) {
			m["expression"].(map[string]any)["children"].([]any)[1].(map[string]any)["scalar"].(map[string]any)["input_scope_id"] = "s0"
		}, false},
		{"not wrapper", func(m map[string]any) {
			e := m["expression"].(map[string]any)
			m["expression"] = map[string]any{"operator": "not", "children": []any{e}}
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := makeBody()
			tc.change(m)
			if got := authoredScalarAt(m, "i0", "X has_any(Y)", "scalar", 1, "where X has_any(Y)", 0); got != tc.want {
				t.Fatalf("got %t want %t", got, tc.want)
			}
		})
	}
	t.Run("missing OR child", func(t *testing.T) {
		m := makeBody()
		children := m["expression"].(map[string]any)["children"].([]any)
		children[1] = map[string]any{"operator": "or", "children": []any{children[1]}}
		if authoredScalarAt(m, "i0", "X has_any(Y)", "or/0", 1, "where X has_any(Y)", 2) {
			t.Fatal("missing OR child accepted")
		}
	})
}
