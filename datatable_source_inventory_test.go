package kql

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// datatable creates rows in the query, not a physical DatatableResult table:
// https://learn.microsoft.com/en-us/kusto/query/datatable-operator
func TestDatatableSourceInventory(t *testing.T) {
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{`datatable(X:long)[1,2] | where X==1`, nil},
		{`datatable /*c*/ (X:long)[1] | union DatatableResult`, []string{"DatatableResult"}},
		{"datatable // comment\n (X:long)[1] | union DatatableResult", []string{"DatatableResult"}},
		{`DatatableResult | union (datatable /*c*/ (X:long)[1]) | where X==1`, []string{"DatatableResult"}},

		{`datatable(X:dynamic)[dynamic({"nested":[1,2]})] | union DatatableResult | where X!=dynamic(null)`, []string{"DatatableResult"}},
		{`DatatableResult | join (datatable(Id:long)[1]) on Id`, []string{"DatatableResult"}},
		{`my_datatable | union (datatable(X:long)[1]) | where X==1`, []string{"my_datatable"}},
		{`datatable(X:long)[1] | union ['Data' 'tableResult'] | where X==1`, []string{"DatatableResult"}},
		{`datatable(X:long)[1] | union table("DatatableResult") | where X==1`, []string{"DatatableResult"}},

		{`Logs | union (datatable(X:long)[1,2]) | where X==1`, []string{"Logs"}},
		{`datatable(X:long)[1] | union DatatableResult | where X==1`, []string{"DatatableResult"}},
		{`DatatableResult | union (datatable(X:long)[1]) | where X==1`, []string{"DatatableResult"}},
		{`Logs | join (datatable(Id:long,X:string)[1,"x"]) on Id`, []string{"Logs"}},
		{`let R=materialize(datatable(X:long)[1]); Logs | union R | where X==1`, []string{"Logs"}},
		{`let n=toscalar(datatable(X:long)[1] | count); Logs | where X==n`, []string{"Logs"}},
		{`database("D").DatatableResult | where X==1`, []string{"DatatableResult"}},
		{`['DatatableResult'] | where X==1`, []string{"DatatableResult"}},
		{`datatable(X:string)["DatatableResult ] [ 源"] | union database("D").['A B'] | where X=="x"`, []string{"A B"}},
		{`datatable(X:string)["a" "b"] | union _dyn | where X=="ab"`, []string{"_dyn"}},
		{`let n=toscalar(SourceA | count); datatable(X:long)[1] | union DatatableResult | where X==n`, []string{"SourceA", "DatatableResult"}},
		{"let H = datatable(SHA256:string) [\n \"x\",\n \"y\"\n]; T", []string{"T"}},
		{"let H = datatable(SHA256:string) [\r\n \"é\", // row one\r\n \"x\"\r\n];\r\nT", []string{"T"}},
		{"let H = datatable(P:dynamic) [\n dynamic({\"a\":[1,2],\"quoted\":\"] , // [\"}),\n dynamic({\"b\":[3,4]})\n]; T", []string{"T"}},
		{"datatable(X:string) [\n \"a]\",\n \"b\"\n]", nil},
		{"T | join (datatable(Id:string) [\n \"x\",\n \"y\"\n]) on Id", []string{"T"}},
	} {
		t.Run(tc.query, func(t *testing.T) {
			allow := strings.Contains(tc.query, "let n=toscalar(") && strings.Contains(tc.query, "where X==n")
			assertShortSourceAPIs(t, tc.query, tc.want, allow)
		})
	}
}

func TestSourceLogicalLinesSkipsCommentDelimiterDecoys(t *testing.T) {
	for _, tc := range []struct {
		query string
		count int
	}{
		{"let H=datatable(X:string) [\n \"x\", // ] ) [\n \"y\"\n];\nT", 2},
		{`let H=datatable(X:string) ["x", /* ] ) [ */ "y"]; T`, 1},
	} {
		budget, stop := newParseBudget(context.Background(), defaultParseLimits())
		lines := splitSourceLogicalLines(tc.query, budget)
		stop()
		if len(lines) != tc.count {
			t.Fatalf("comment delimiter decoy produced %d logical lines, want %d: %#v", len(lines), tc.count, lines)
		}
		for _, line := range lines[:len(lines)-1] {
			if strings.Contains(line, "T") {
				t.Fatalf("comment delimiter decoy split the constructor incorrectly: %#v", lines)
			}
		}
	}

	for _, query := range []string{"//" + strings.Repeat("c", 8192) + "\n", "/*" + strings.Repeat("c", 8192) + "*/"} {
		limits := defaultParseLimits()
		limits.maxWork = 3
		budget, stop := newParseBudget(context.Background(), limits)
		func() {
			defer stop()
			defer func() {
				if value := recover(); value == nil || !strings.Contains(parseFailure(value).Error(), "work budget") {
					t.Errorf("expected bounded comment scan to reject low work budget, got %v", value)
				}
			}()
			splitSourceLogicalLines(query, budget)
		}()
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	budget, stop := newParseBudget(ctx, defaultParseLimits())
	func() {
		defer stop()
		defer func() {
			if value := recover(); value == nil || !strings.Contains(parseFailure(value).Error(), "context canceled") {
				t.Errorf("expected canceled comment scan, got %v", value)
			}
		}()
		splitSourceLogicalLines("/*"+strings.Repeat("c", 8192)+"*/", budget)
	}()
}

func TestMultilineDatatableLetPreservesPublicSourceAndJSON(t *testing.T) {
	for _, tc := range []struct{ query, wantLet string }{
		{"let H = datatable(SHA256:string) [\n \"x\",\n \"y\"\n]; T", "datatable(SHA256:string) [\n \"x\",\n \"y\"\n]"},
		{"let H = datatable(x:string) [\n \"x\", // row one\n \"y\"\n];\nT", "datatable(x:string) [\n \"x\", // row one\n \"y\"\n]"},
		{"let H = datatable(x:string) [\r\n \"x\", // row one\r\n \"y\"\r\n];\r\nT", "datatable(x:string) [\n \"x\", // row one\n \"y\"\n]"},
		{"let H = datatable(x:string) [\n \"x\", /* row one */\n \"y\"\n];\nT", "datatable(x:string) [\n \"x\", /* row one */\n \"y\"\n]"},
		{"let H = datatable(x:string) [\n \"// literal\",\n \"y\"\n];\nT", "datatable(x:string) [\n \"// literal\",\n \"y\"\n]"},
	} {
		t.Run(tc.query, func(t *testing.T) {
			for name, result := range map[string]any{
				"extract":         ExtractConditions(tc.query),
				"extract context": ExtractConditionsContext(context.Background(), tc.query),
				"analyze":         AnalyzeQuery(tc.query),
				"analyze context": AnalyzeQueryContext(context.Background(), tc.query),
			} {
				encoded, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				var fields struct {
					Errors        []string       `json:"errors"`
					DataSources   []string       `json:"data_sources"`
					LetStatements []LetStatement `json:"let_statements"`
					Dataflow      *QueryDataflow `json:"dataflow"`
				}
				if err := json.Unmarshal(encoded, &fields); err != nil {
					t.Fatal(err)
				}
				if len(fields.Errors) != 0 || !reflect.DeepEqual(fields.DataSources, []string{"T"}) {
					t.Fatalf("%s failed multiline let inventory/source mapping: %s", name, encoded)
				}
				if len(fields.LetStatements) != 1 || fields.LetStatements[0].Expression != tc.wantLet {
					t.Fatalf("%s changed authored multiline let span: %s", name, encoded)
				}
				if fields.Dataflow == nil || len(fields.Dataflow.Scopes) == 0 || fields.Dataflow.Scopes[0].Source != "T" {
					t.Fatalf("%s lost following query stage source: %s", name, encoded)
				}
			}
		})
	}
}

func TestTrailingLetCommentDoesNotConsumeSharedWorkBudget(t *testing.T) {
	for _, size := range []int{20_000, 40_000} {
		long := strings.Repeat("c", size)
		cases := []struct{ kind, query, expression string }{
			{"trailing", `let H=datatable(X:string)["x"]; //` + long + "\nT", `datatable(X:string)["x"]`},
			{"block in rows", `let H=datatable(X:string)["x", /*` + long + `*/ "y"]; T`, `datatable(X:string)["x", /*` + long + `*/ "y"]`},
		}
		if size == 20_000 {
			cases = append(cases, struct{ kind, query, expression string }{
				"line in rows", "let H=datatable(X:string)[\"x\", //" + long + "\n \"y\"]; T", "datatable(X:string)[\"x\", //" + long + "\n \"y\"]",
			})
		}
		for _, tc := range cases {
			t.Run(fmt.Sprintf("%s/%d", tc.kind, size), func(t *testing.T) {
				for name, result := range map[string]any{
					"extract":         ExtractConditions(tc.query),
					"extract context": ExtractConditionsContext(context.Background(), tc.query),
					"analyze":         AnalyzeQuery(tc.query),
					"analyze context": AnalyzeQueryContext(context.Background(), tc.query),
				} {
					encoded, err := json.Marshal(result)
					if err != nil {
						t.Fatal(err)
					}
					var fields struct {
						Errors        []string       `json:"errors"`
						DataSources   []string       `json:"data_sources"`
						LetStatements []LetStatement `json:"let_statements"`
					}
					if err := json.Unmarshal(encoded, &fields); err != nil {
						t.Fatal(err)
					}
					if len(fields.Errors) != 0 || !reflect.DeepEqual(fields.DataSources, []string{"T"}) {
						t.Fatalf("%s lost source or exceeded budget with a %d-byte comment: %s", name, size, encoded)
					}
					if len(fields.LetStatements) != 1 || fields.LetStatements[0].Expression != tc.expression {
						t.Fatalf("%s changed expression around a %d-byte comment: %s", name, size, encoded)
					}
				}
			})
		}
	}
}

func TestBareDatatableDoesNotBecomeKeywordSearch(t *testing.T) {
	query := `datatable(X:long)[1,2]`
	for _, api := range []struct {
		name string
		call func() any
	}{
		{"extract", func() any { return ExtractConditions(query) }},
		{"extract context", func() any { return ExtractConditionsContext(context.Background(), query) }},
		{"analyze", func() any { return AnalyzeQuery(query) }},
		{"analyze context", func() any { return AnalyzeQueryContext(context.Background(), query) }},
	} {
		t.Run(api.name, func(t *testing.T) {
			result := api.call()
			data, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				Errors      []string       `json:"errors"`
				Conditions  []Condition    `json:"conditions"`
				DataSources []string       `json:"data_sources"`
				Dataflow    *QueryDataflow `json:"dataflow"`
			}
			if err := json.Unmarshal(data, &got); err != nil {
				t.Fatal(err)
			}
			if len(got.Errors) != 0 || len(got.Conditions) != 0 || len(got.DataSources) != 0 {
				t.Fatalf("bare datatable was treated as a search or physical source: %+v", got)
			}
			if got.Dataflow == nil {
				t.Fatalf("valid constructor has no dataflow: %+v", got)
			}
			flow := got.Dataflow
			if !flow.Complete || len(flow.Scopes) != 1 || flow.Scopes[0].Mode != "closed" || len(flow.Stages) != 1 || flow.Stages[0].Command != "datatable" || flow.Stages[0].Source != query || flow.Stages[0].Effect != "generate" || len(flow.Stages[0].Inputs) != 0 || len(flow.Bindings) != 1 || flow.Bindings[0].Field != "X" || flow.Bindings[0].Kind != "generated" || flow.Bindings[0].DeclaredType != "long" || flow.Bindings[0].InputScopeID != "" || flow.Bindings[0].Expression != "" {
				t.Fatalf("bare constructor lost its authored nonphysical schema: %+v", flow)
			}
		})
	}
}

func TestGeneratedTabularSourcesDoNotBecomeKeywordSearches(t *testing.T) {
	for _, query := range []string{
		`datatable(X:long)[1,2]`,
		`print 1`,
		`range X from 1 to 2 step 1`,
	} {
		for _, result := range []*ParseResult{ExtractConditions(query), ExtractConditionsContext(context.Background(), query)} {
			if len(result.Errors) != 0 || len(result.Conditions) != 0 {
				t.Errorf("generated table %q entered keyword recovery: %+v", query, result)
			}
		}
	}
	for _, query := range []string{
		`DatatableResult | where X==1`,
		`my_datatable | where X==1`,
	} {
		result := ExtractConditions(query)
		if len(result.Errors) != 0 || len(result.DataSources) != 1 || result.DataSources[0] != strings.Split(query, " ")[0] {
			t.Errorf("named table %q was not preserved as an authored source: %+v", query, result)
		}
	}
}

func TestDatatableSourceInventoryLimitsAndRecovery(t *testing.T) {
	q := "let H = datatable(X:string) [\n \"x\",\n \"y\"\n]; T"
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	limits := defaultParseLimits()
	limits.maxWork = 1
	for _, r := range []*ParseResult{ExtractConditionsContext(ctx, q), extractConditionsContext(context.Background(), q, limits)} {
		if len(r.Errors) == 0 || len(r.DataSources) != 0 {
			t.Fatalf("resource failure leaked inventory: %+v", r)
		}
	}
	if r := AnalyzeQueryContext(ctx, q); len(r.Errors) == 0 || len(r.DataSources) != 0 {
		t.Fatalf("canceled semantic inventory: %+v", r)
	}
	for _, q := range []string{`datatable /* unterminated`, `datatable(X:long)[1`, `datatable(X:string)["unterminated]`, `datatable(X:long)[1] trailing`, "datatable(X:string) [\n \"x\"", "let H = datatable(X:string) [\n \"x\", // row comment\n \"y\"; T"} {
		for _, r := range []*ParseResult{ExtractConditions(q), ExtractConditionsContext(context.Background(), q)} {
			if len(r.Errors) == 0 {
				t.Fatalf("malformed constructor accepted: %+v", r)
			}
			for _, name := range r.DataSources {
				if name == "DatatableResult" {
					t.Fatalf("surrogate leaked during recovery: %+v", r)
				}
			}
		}
	}
	for _, kind := range []string{"items", "bytes"} {
		limits := defaultParseLimits()
		if kind == "items" {
			limits.maxMetadataItems = 1
		} else {
			limits.maxMetadataBytes = 1
		}
		budget, stop := newParseBudget(context.Background(), limits)
		func() {
			defer stop()
			defer func() {
				v := recover()
				if v == nil || !strings.Contains(parseFailure(v).Error(), "metadata") {
					t.Errorf("expected bounded metadata rejection, got %v", v)
				}
			}()
			authoredDataSourcePatterns(q, budget)
		}()
	}
}

func TestRecoveredDatatableDoesNotSuppressKeywordFallback(t *testing.T) {
	result := ExtractConditions(`datatable(X:long)[1] trailing`)
	if len(result.Errors) == 0 {
		t.Fatalf("invalid trailing input was accepted: %+v", result)
	}
	if !containsString(result.Errors, portableKeywordExtractionNote) {
		t.Fatalf("recovered invalid input suppressed generic keyword fallback: %+v", result)
	}
}
