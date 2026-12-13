package kql

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestWildcardNormalizationPreservesScalarMultiplication(t *testing.T) {
	for _, query := range []string{
		`T | where value* 100 > 90`,
		`T | summarize (mx, val) = arg_max(ts, todouble(used) *100 / todouble(total)) by group | where val > 90`,
		`let x = value* 100; T | where x > 90`,
	} {
		if got := stripTableWildcards(query); got != query {
			t.Errorf("stripTableWildcards(%q) = %q", query, got)
		}
	}
}

func TestWildcardNormalizationTableOperands(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{`union K*,Other`, `union K,Other`},
		{`union *_CL,Other`, `union _CL,Other`},
		{`union K*,['K*'],K`, `union K,['K*'],K`},
		{`union (A* | union B*,C*),D*`, `union (A | union B,C),D`},
		{`union (T | extend x=value* 100),K*`, `union (T | extend x=value* 100),K`},
		{`union database("D").K*,Other`, `union database("D").K,Other`},
	} {
		if got := stripTableWildcards(tc.input); got != tc.want {
			t.Errorf("%q: got %q want %q", tc.input, got, tc.want)
		}
	}
}

func TestWildcardNormalizationScalarPartitions(t *testing.T) {
	for _, spacing := range []string{"*", "* ", " *", " * ", "*\t", "\t*", "*\n", "\n*"} {
		for _, operands := range [][2]string{{"value", "other"}, {"value", "100"}, {"2.5", "0x10"}, {"(value)", "100"}, {"todouble(value)", "100"}, {"['Å field']", "100"}} {
			expr := operands[0] + spacing + operands[1]
			for _, template := range []string{"T | where x > %s", "T | extend x=%s | where x>90", "T | project x=%s", "T | summarize x=max(%s)", "T | summarize (a,b)=arg_max(t,%s)", "T | summarize count() by x=%s", "let x=%s; T | where x>90", "let F=(){%s}; T | where x>90", "T | join (U | extend x=%s | where x>90) on key", "union (T | extend x=%s),Other"} {
				query := fmt.Sprintf(template, expr)
				if got := stripTableWildcards(query); got != query {
					t.Errorf("%q: got %q", query, got)
				}
			}
		}
	}
}

func TestWildcardNormalizationRoleBoundaries(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{`let x=value*100; union K*,Other`, `let x=value*100; union K,Other`},
		{`let x=(value*100); union K*,Other`, `let x=(value*100); union K,Other`},
		{`let F=(){value*100}; union K*,Other`, `let F=(){value*100}; union K,Other`},
		{`let F=(){union K*,Other}; T`, `let F=(){union K,Other}; T`},
		{`union (T | summarize (a,b)=arg_max(t,x *100)),K*`, `union (T | summarize (a,b)=arg_max(t,x *100)),K`},
		{`union K* + Other, B*`, `union K* + Other, B*`},
		{`union K* 90, B*`, `union K* 90, B*`},
		{`union bogus=outer K*,Other`, `union bogus=outer K*,Other`},
		{`union kind=outer K*,Other`, `union kind=outer K,Other`},
		{`union hint.concurrency=2 K*,Other`, `union hint.concurrency=2 K,Other`},
		{`union K*,`, `union K*,`},
		{`union (A,*),B*`, `union (A,*),B*`},
		{`union database("D É") /* c* */ . K*,['源*'] | extend n=value* 100`, `union database("D É") /* c* */ . K,['源*'] | extend n=value* 100`},
		{`T | project-away Foo* | project-keep Bar* | project-reorder Baz*`, `T | project-away Foo* | project-keep Bar* | project-reorder Baz*`},
		{`union table('K*'),Other | extend s="x*100" // K*`, `union table('K*'),Other | extend s="x*100" // K*`},
	} {
		t.Run(tc.input, func(t *testing.T) {
			if got := stripTableWildcards(tc.input); got != tc.want {
				t.Errorf("unmapped: got %q want %q", got, tc.want)
			}
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			src := newKQLMappedSource(tc.input, budget)
			recorder := &kqlSourceRecorder{Source: src, Budget: budget}
			if got := stripTableWildcards(tc.input, recorder); got != tc.want || recorder.Source.Text != tc.want || recorder.Source.Original != tc.input {
				t.Errorf("mapped: got %q source=%q original=%q want %q", got, recorder.Source.Text, recorder.Source.Original, tc.want)
			}
		})
	}
}

func TestWildcardNormalizationUnionSubstringScalar(t *testing.T) {
	query := `T | extend unionValue = value * 100 | where unionValue > 90`
	if got := normalizeUnionParameters(query); got != query {
		t.Fatalf("normalization damaged scalar: %q", got)
	}
}

func TestWildcardNormalizationStandaloneUnionOwnership(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{`T | extend unionValue = value * 100 | where unionValue > 90`, `T | extend unionValue = value * 100 | where unionValue > 90`},
		{`T | extend x = unionfield * 100`, `T | extend x = unionfield * 100`},
		{`T | extend x = unionfun(value) * 100`, `T | extend x = unionfun(value) * 100`},
		{`T | extend x = "union" + value * 100`, `T | extend x = "union" + value * 100`},
		{"T | extend x=value // union\n | extend y=value * 100", "T | extend x=value // union\n | extend y=value * 100"},
		{`union T,Other | extend x=value * 100`, `union T,Other | extend x=value * 100`},
		{`union *,Other`, `union AllTables,Other`},
		{`union K*, *`, `union K, AllTables`},
		{`union (union *,Other),K*`, `union (union AllTables,Other),K`},
	} {
		t.Run(tc.input, func(t *testing.T) {
			if got := normalizeUnionParameters(tc.input); got != tc.want {
				t.Errorf("unmapped: got %q want %q", got, tc.want)
			}
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			src := newKQLMappedSource(tc.input, budget)
			recorder := &kqlSourceRecorder{Source: src, Budget: budget}
			if got := normalizeUnionParameters(tc.input, recorder); got != tc.want || recorder.Source.Text != tc.want || recorder.Source.Original != tc.input {
				t.Errorf("mapped: got %q source=%q want %q", got, recorder.Source.Text, tc.want)
			}
		})
	}
}

func TestWildcardNormalizationCurrentByteOffsets(t *testing.T) {
	query := `union database("D É") /* c* */ . K*,Other | extend n=value* 100`
	positions := tableWildcardDeletionOffsets(query, nil)
	want := strings.Index(query, "K*") + 1
	if len(positions) != 1 || !positions[want] {
		t.Fatalf("offsets=%v want byte %d", positions, want)
	}
}

func TestWildcardNormalizationLongCommentBudget(t *testing.T) {
	query := "union K*,Other /*" + strings.Repeat("x", 30000) + "*/ | where Value>90"
	for _, result := range []*ParseResult{ExtractConditions(query), ExtractConditionsContext(context.Background(), query)} {
		if len(result.Errors) != 0 || !reflect.DeepEqual(result.DataSourcePatterns, []string{"K*"}) || !reflect.DeepEqual(result.DataSources, []string{"Other"}) || len(result.Conditions) != 1 || result.Conditions[0].Field != "Value" || result.Conditions[0].Value != "90" || result.ExpressionIncomplete {
			t.Fatalf("long comment: errors=%v patterns=%v", result.Errors, result.DataSourcePatterns)
		}
	}
}

func TestWildcardNormalizationMixedPlanAndModes(t *testing.T) {
	q := `union K*, *, Other | where Value>90`
	for _, tc := range []struct {
		name, want string
		run        func(string, ...*kqlSourceRecorder) string
	}{
		{"attached", `union K, *, Other | where Value>90`, stripTableWildcards},
		{"standalone", `union K*, AllTables, Other | where Value>90`, replaceUnionWildcard},
		{"both", `union K, AllTables, Other | where Value>90`, normalizeUnionParameters},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			src := newKQLMappedSource(q, b)
			recorder := &kqlSourceRecorder{Source: src, Budget: b}
			if got := tc.run(q, recorder); got != tc.want || recorder.Source.Text != tc.want || recorder.Source.Original != q {
				t.Fatalf("got %q source %q want %q", got, recorder.Source.Text, tc.want)
			}
		})
	}
	p := ExtractConditions(q)
	if len(p.Errors) > 0 || !reflect.DeepEqual(p.DataSources, []string{"Other"}) || !reflect.DeepEqual(p.DataSourcePatterns, []string{"K*", "*"}) || len(p.Conditions) != 1 || p.Conditions[0].Field != "Value" || p.Conditions[0].Value != "90" {
		t.Fatalf("inventory/predicate: %+v", p)
	}
}

func TestWildcardNormalizationCompoundTriviaAndWhitespace(t *testing.T) {
	for _, tc := range []struct{ name, query, want, source string }{
		{"closer", "union ['A' // ]\n 'B'], K* | where x==1", "union ['A' // ]\n 'B'], K | where x==1", "AB"},
		{"quote", "union ['A' // \"\n 'B'], K* | where x==1", "union ['A' // \"\n 'B'], K | where x==1", "AB"},
		{"line comment block markers", "union ['A' // /* ] \" */\r\n 'B'], K* | where x==1", "union ['A' // /* ] \" */\r\n 'B'], K | where x==1", "AB"},
		{"carriage return", "union ['A' // ]\r 'B'], K* | where x==1", "union ['A' // ]\r 'B'], K | where x==1", "AB"},
		{"compound", "union ['A' 'B'], K* | where x==1", "union ['A' 'B'], K | where x==1", "AB"},
		{"compound formfeed", "union ['A'\f'B'], K* | where x==1", "union ['A'\f'B'], K | where x==1", "AB"},
		{"literal block markers", "union ['Å/* ] */' 'B'], K* | where x==1", "union ['Å/* ] */' 'B'], K | where x==1", "Å/* ] */B"},
		{"outer block comment", "union K* /* // ] \" */, Other | where x==1", "union K /* // ] \" */, Other | where x==1", "Other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			src := newKQLMappedSource(tc.query, budget)
			recorder := &kqlSourceRecorder{Source: src, Budget: budget}
			if got := stripTableWildcards(tc.query, recorder); got != tc.want || recorder.Source.Text != tc.want || recorder.Source.Original != tc.query {
				t.Fatalf("mapped got=%q source=%q want=%q", got, recorder.Source.Text, tc.want)
			}
			positions := tableWildcardDeletionOffsets(tc.query, nil)
			star := strings.Index(tc.query, "K*") + 1
			if len(positions) != 1 || !positions[star] {
				t.Fatalf("offsets=%v want byte %d", positions, star)
			}
			sem := AnalyzeQueryWithDeclarations(tc.query)
			if len(sem.Errors) > 0 || !reflect.DeepEqual(sem.DataSources, []string{tc.source}) || !reflect.DeepEqual(sem.DataSourcePatterns, []string{"K*"}) || len(sem.Conditions) != 1 || sem.Conditions[0].Field != "x" || sem.ExpressionIncomplete {
				t.Fatalf("semantic result: %+v", sem)
			}
			p := ExtractConditions(tc.query)
			if len(p.Errors) > 0 || !reflect.DeepEqual(p.DataSources, []string{tc.source}) || !reflect.DeepEqual(p.DataSourcePatterns, []string{"K*"}) || len(p.Conditions) != 1 || p.Conditions[0].Field != "x" || p.Conditions[0].Operator != "==" || p.Conditions[0].Value != "1" || p.Conditions[0].RHS == nil || p.Conditions[0].RHS.Kind != OperandNumber || p.Conditions[0].RHS.Source != "1" || p.Conditions[0].Negated || p.ExpressionIncomplete {
				t.Fatalf("public result: %+v", p)
			}
		})
	}
	for _, space := range []string{" ", "\t", "\r", "\n", "\f", " \f"} {
		q := "union K*," + space + "Other | where x==1"
		want := "union K," + space + "Other | where x==1"
		if got := stripTableWildcards(q); got != want {
			t.Errorf("whitespace %q: got %q want %q", space, got, want)
		}
		b, cancel := newParseBudget(context.Background(), defaultParseLimits())
		src := newKQLMappedSource(q, b)
		recorder := &kqlSourceRecorder{Source: src, Budget: b}
		if got := stripTableWildcards(q, recorder); got != want || recorder.Source.Text != want || recorder.Source.Original != q {
			t.Errorf("mapped whitespace %q: got %q", space, got)
		}
		cancel()
		p := ExtractConditions(q)
		if len(p.Errors) > 0 || !reflect.DeepEqual(p.DataSources, []string{"Other"}) || !reflect.DeepEqual(p.DataSourcePatterns, []string{"K*"}) {
			t.Errorf("whitespace %q: %+v", space, p)
		}
	}
}

func TestWildcardNormalizationCompoundCommentUnterminated(t *testing.T) {
	q := `union ['A' // ] " /* K*,Other`
	if got := stripTableWildcards(q); got != q {
		t.Fatalf("unterminated compound changed: %q", got)
	}
	if len(ExtractConditions(q).Errors) == 0 {
		t.Fatal("unterminated compound accepted")
	}
}
