package kql

import (
	"context"
	"strings"
	"testing"
)

func TestValidate_AcceptsQueries(t *testing.T) {
	for name, query := range map[string]string{
		"filter":                         `SecurityEvent | where EventID == 4625`,
		"print root":                     `print value = 1`,
		"table function call":            `SomeTableFunction()`,
		"datatable root":                 `datatable(x:int) [1]`,
		"parenthesized root":             `(SecurityEvent)`,
		"let followed by root":           `let x = 1; print value = x`,
		"lets":                           "let threshold = 5;\nlet allowed = dynamic([\"a\", \"b\"]);\nSigninLogs\n| where AppDisplayName !in (allowed)\n| summarize count() by UserPrincipalName\n| where count_ > threshold",
		"leading union":                  `union SecurityEvent, WindowsEvent | where EventID == 4625`,
		"multi-line subquery":            "union\n(\n\n    DeviceProcessEvents\n    | where FileName =~ \"cmd.exe\"\n),\n(\n\n    SecurityEvent\n    | where EventID == 4688\n)",
		"comments":                       "// header\nSecurityEvent // inline\n| where EventID == 4625",
		"url after a quote in a comment": "SecurityEvent\n| extend Note = 1 // a \"quoted note\n| extend References = \"https://example.com/a\"",
		"union in brackets":              "(\n    union\n\n    (DeviceFileEvents\n    | where Timestamp > ago(1d))\n)",
		"datetime with a space":          `SecurityEvent | where TimeGenerated between (datetime(2026-02-04 00:00:00) .. datetime(2026-02-04 23:59:59.123))`,
		"make-graph":                     "ExposureGraphEdges\n| make-graph SourceNodeId --> TargetNodeId with ExposureGraphNodes on NodeId",
		"notcontains":                    `DeviceFileEvents | where FolderPath notcontains @"C:\Windows" and FileName notcontainscs "x"`,
		"adjacent strings":               `DeviceProcessEvents | where ProcessCommandLine contains "cmd /c start " " /min" or FileName in ("a.exe" "b.exe", 'c' 'd')`,
		"union in a string":              `T | where Authorization has_any ("' OR ", " UNION ", " SLEEP(")`,
		"join conditions across lines":   "SigninLogs\n| join kind=leftouter IpHistory\non $left.Actor == $right.AccountUpn\nand $left.IPAddress == $right.IPAddress\n| extend Seen = coalesce(DaysSeen, 0)",
		"graph-match":                    "ExposureGraphEdges\n| make-graph SourceNodeId --> TargetNodeId with ExposureGraphNodes on NodeId\n| graph-match (SourceNode)-[anyEdge*1..3]->(TargetNode)\n    project IncomingNodeName = SourceNode.NodeName,\n    Edges = anyEdge.EdgeLabel\n| where isnotempty(IncomingNodeName)",
		"nested union":                   "union (union (A | where x == 1), (B | where y == 1)), (C | where z == 1)",
		"reserved words in brackets":     `T | where ['limit'] == 100 and host['scan'].vuln == 1`,
		"output keyword in brackets":     `T | where ['output'] matches regex "payload.*" and ['output.tokens'] >= 100`,
		"with_source":                    "union with_source=TableName SecurityEvent, WindowsEvent | where EventID == 4625",
	} {
		t.Run(name, func(t *testing.T) {
			if errs := Validate(query); len(errs) > 0 {
				t.Fatalf("Validate() = %q, want no errors", errs)
			}
		})
	}
}

func TestValidate_RejectsNonQueries(t *testing.T) {
	for name, query := range map[string]string{
		"markdown write-up":    "# Golden Ticket Detection\n## Description\nDetects forged tickets.\n## Query\nSecurityEvent | where EventID == 4769",
		"documentation text":   "Description: Detects forged tickets.\nQuery: SecurityEvent | where EventID == 4769",
		"two queries":          "SecurityEvent\n| where EventID == 4625\n\n\nSigninLogs\n| where ResultType != 0",
		"leading pipe":         "| where EventID == 4625",
		"logscale":             "#event_simpleName=ProcessRollup2 ParentBaseFileName=/notepad.exe/i",
		"suricata":             `alert dns $HOME_NET any -> any any (msg:"ET MALWARE"; dns.query; content:".me"; sid:1;)`,
		"yara":                 "rule Example {\n  strings:\n    $a = \"evil\"\n  condition:\n    $a\n}",
		"curly quotes":         `DeviceProcessEvents | where FileName in~ (“brave.exe”, “opera.exe”)`,
		"workbook parameter":   `SecurityEvent | where TimeGenerated {TimeRange}`,
		"escaped newline text": `SecurityEvent\r\n| where EventID == 4625`,
		"unknown operator":     `DeviceFileEvents | where FileName has_suffix ".exe"`,
	} {
		t.Run(name, func(t *testing.T) {
			if errs := Validate(query); len(errs) == 0 {
				t.Fatal("Validate() reported no errors")
			}
		})
	}
}

func TestValidate_RequiresTabularExpressionStatement(t *testing.T) {
	for name, query := range map[string]string{
		"let only":         `let x = 1;`,
		"multiple lets":    `let x = 1; let y = x + 1;`,
		"set only":         `set query_now = datetime(2024-01-01);`,
		"comment only":     `// no tabular result`,
		"let with comment": `let x = 1; // no tabular result`,
	} {
		t.Run(name, func(t *testing.T) {
			errs := Validate(query)
			if len(errs) == 0 || !strings.Contains(strings.ToLower(strings.Join(errs, " ")), "tabular expression") {
				t.Fatalf("Validate(%q) = %q, want a missing tabular-expression diagnostic", query, errs)
			}
		})
	}
}

func TestLetOnlyTextDoesNotPublishQueryDataflow(t *testing.T) {
	query := `let x = 1;`
	parsed := ExtractConditions(query)
	if len(parsed.Errors) == 0 || parsed.Dataflow != nil {
		t.Fatalf("ExtractConditions(%q) claimed a complete query result: %+v", query, parsed)
	}
	semantic := AnalyzeQuery(query)
	if len(semantic.Errors) == 0 || semantic.Dataflow != nil {
		t.Fatalf("AnalyzeQuery(%q) claimed a complete query result: %+v", query, semantic)
	}
}

func TestValidateMissingTabularExpressionHonorsBudgetAndCancellation(t *testing.T) {
	query := `let x = 1;`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := ValidateContext(ctx, query); len(got) == 0 || !strings.Contains(got[0], "context canceled") {
		t.Fatalf("canceled no-root validation = %q, want cancellation", got)
	}
	limits := defaultParseLimits()
	limits.maxOutputItems = 0
	if got := validateContext(context.Background(), query, limits); len(got) == 0 || !strings.Contains(got[0], "output items") {
		t.Fatalf("output-limited no-root validation = %q, want output limit", got)
	}
}

func TestValidate_ShortensExpectedTokenLists(t *testing.T) {
	errs := Validate("SecurityEvent | where")
	if len(errs) == 0 {
		t.Fatal("Validate() reported no errors")
	}
	for _, msg := range errs {
		if strings.Count(msg, ",") > 10 {
			t.Fatalf("error lists every expected token: %q", msg)
		}
	}
}
