package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestMembershipSourceDependencies(t *testing.T) {
	for _, op := range []string{"in", "!in", "in~", "!in~", "has_any", "has_all"} {
		q := `SecurityEvent | where Account ` + op + ` ((SigninLogs | project UserPrincipalName))`
		for _, got := range [][]string{ExtractConditions(q).DataSources, AnalyzeQuery(q).DataSources} {
			if !reflect.DeepEqual(got, []string{"SecurityEvent", "SigninLogs"}) {
				t.Errorf("%s: %q", q, got)
			}
		}
	}
}

func TestMembershipSourceInventoryBoundaries(t *testing.T) {
	cases := []struct {
		q               string
		exact, patterns []string
	}{
		{`T | where X in ((union K*,['源 A'],database("D").B))`, []string{"T", "源 A", "B"}, []string{"K*"}},

		{"T | where X in ( /* α */ (['源 A'] // comment\n | project X))", []string{"T", "源 A"}, nil},
		{`let U=Physical; T | where X in ((U | project X))`, []string{"Physical", "T"}, nil},
		{`let F = () { Hidden | where X == 1 }; T | where X==1`, []string{"T"}, nil},
		{`T | where X in ((datatable(X:string)["a"]))`, []string{"T"}, nil},
		{`T | where X in ((print X="a"))`, []string{"T"}, nil},
		{`T | where X in (Unknown, (Unknown), dynamic(["U | project X"]))`, []string{"T"}, nil},
		{`T | where X in (foo(U))`, []string{"T"}, nil},
		{`T | where X=="in ((Ghost | project X))"`, []string{"T"}, nil},
		{`T /* in ((Ghost | project X)) */ | where X==1`, []string{"T"}, nil},
		{`T | project ['in ((Ghost | project X))']`, []string{"T"}, nil},
		{`T | where X in ((U | where Y in ((V | project Y)) | project X))`, []string{"T", "U", "V"}, nil},
	}
	for _, c := range cases {
		t.Run(c.q, func(t *testing.T) {
			r := ExtractConditions(c.q)
			if len(r.Errors) > 0 || !reflect.DeepEqual(r.DataSources, c.exact) || !reflect.DeepEqual(r.DataSourcePatterns, c.patterns) {
				t.Fatalf("got sources=%q patterns=%q errors=%q", r.DataSources, r.DataSourcePatterns, r.Errors)
			}
		})
	}
}

func TestMembershipSourceInventoryFailureBounds(t *testing.T) {
	for _, q := range []string{`T | where X in ((U | project X)`, `T | where X in ("a", (U | project X), 3)`} {
		r := ExtractConditions(q)
		if len(r.Errors) == 0 || len(r.DataSources) != 0 || len(r.DataSourcePatterns) != 0 {
			t.Fatalf("unsupported query retained source certainty: %+v", r)
		}
	}
	q := `T | where X in ((U | project X))`
	limits := defaultParseLimits()
	limits.maxWork = 1
	r := extractConditionsContext(context.Background(), q, limits)
	if len(r.Errors) == 0 || len(r.DataSources) != 0 {
		t.Fatalf("budget retained source certainty: %+v", r)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r = ExtractConditionsContext(ctx, q)
	if len(r.Errors) == 0 || len(r.DataSources) != 0 {
		t.Fatalf("cancellation retained source certainty: %+v", r)
	}
}

func TestMembershipSourceExcludesFunctionBodyTokens(t *testing.T) {
	q := `let F = () { Hidden | where X in ((Ghost | project X)) }; T | where X==1`
	b, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	if got := sourceWrappers(q, searchTokens(q, b), b); len(got) != 0 {
		t.Fatalf("function body inventoried: %+v", got)
	}
}

func TestMembershipSourceInventoryLimitsAndJSON(t *testing.T) {
	q := `T | where X in ((union K*,U))`
	for _, value := range []any{ExtractConditions(q), AnalyzeQuery(q)} {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var decoded struct {
			Sources  []string `json:"data_sources"`
			Patterns []string `json:"data_source_patterns"`
		}
		if err = json.Unmarshal(raw, &decoded); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(decoded.Sources, []string{"T", "U"}) || !reflect.DeepEqual(decoded.Patterns, []string{"K*"}) {
			t.Fatalf("JSON inventory %s", raw)
		}
	}
	for _, set := range []func(*parseLimits){func(l *parseLimits) { l.maxMetadataItems = 1 }, func(l *parseLimits) { l.maxNestingDepth = 1 }} {
		limits := defaultParseLimits()
		set(&limits)
		r := extractConditionsContext(context.Background(), q, limits)
		if len(r.Errors) == 0 || len(r.DataSources) != 0 || len(r.DataSourcePatterns) != 0 {
			t.Fatalf("limit retained certainty: %+v", r)
		}
	}
	deep := `T | where X in (` + strings.Repeat("(", 65) + `U | project X` + strings.Repeat(")", 65) + `)`
	r := ExtractConditions(deep)
	if len(r.Errors) == 0 || len(r.DataSources) != 0 {
		t.Fatalf("deep operand retained certainty: %+v", r)
	}
}

func TestMembershipPipelessQualifiedSources(t *testing.T) {
	for _, op := range []string{"in", "!in", "in~", "!in~", "has_any", "has_all"} {
		for _, selector := range []string{`database("D").B`, `cluster("C").database("D").B`, `workspace("W").B`, `app("A").B`} {
			q := `T | where X ` + op + ` ((` + selector + `))`
			for _, sources := range [][]string{ExtractConditions(q).DataSources, AnalyzeQuery(q).DataSources} {
				if !reflect.DeepEqual(sources, []string{"T", "B"}) {
					t.Errorf("%s: %q", q, sources)
				}
			}
		}
	}
	for _, operand := range []string{`database`, `cluster`, `workspace`, `app`, `"database(\"D\").Ghost"`, `dynamic(["workspace", "app"])`} {
		q := `T | where X in (` + operand + `)`
		r := ExtractConditions(q)
		if len(r.Errors) > 0 || !reflect.DeepEqual(r.DataSources, []string{"T"}) {
			t.Errorf("%s: %+v", q, r)
		}
	}
}

func TestMembershipPreflightKeepsOuterOperandScope(t *testing.T) {
	for _, operand := range []string{`(database("D").B)`, `(U | project X)`} {
		expected := "U"
		if strings.Contains(operand, "database") {
			expected = "B"
		}
		for _, items := range []string{`tostring(Y in (1,2)), ` + operand, operand + `, tostring(Y in (1,2))`, `tostring(Y in (tostring(Z in (1,2)))), ` + operand} {
			q := `T | where X has_any (` + items + `)`
			for _, sources := range [][]string{ExtractConditions(q).DataSources, AnalyzeQuery(q).DataSources} {
				if !reflect.DeepEqual(sources, []string{"T", expected}) {
					t.Errorf("%s: %q", q, sources)
				}
			}
		}
	}
	q := `T | where X has_any (tostring(Y in (1,2)), tostring(Z in (3,4)))`
	r := ExtractConditions(q)
	if len(r.Errors) > 0 || !reflect.DeepEqual(r.DataSources, []string{"T"}) {
		t.Fatalf("scalar nesting: %+v", r)
	}
}
