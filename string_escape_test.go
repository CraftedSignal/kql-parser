package kql

import (
	"context"
	"strings"
	"testing"
)

// Microsoft TokenParser.ScanStringEscape/ScanOctalCode accepts one or two
// octal digits, or three only when the first digit is at most 3. Its value
// helper KustoFacts.DecodeOctal then consumes up to three decimal characters.
func TestKQLStringEscapeValues(t *testing.T) {
	for _, tc := range []struct{ literal, want string }{
		{`"\a"`, "\a"}, {`'\v'`, "\v"}, {`h"\a\v"`, "\a\v"},
		{`"\0"`, "\x00"}, {`"\7"`, "\x07"}, {`"\12"`, "\n"},
		{`"\00"`, "\x00"}, {`"\000"`, "\x00"}, {`"\177"`, "\x7f"}, {`"\200"`, "\u0080"}, {`"\377"`, "ÿ"}, {`"\xFF"`, "ÿ"},
		{`"\400"`, "Ā"}, {`"\777"`, "ǿ"}, {`"\378"`, "Ā"},
		{`"\08"`, "\b"}, {`"\1234"`, "S4"}, {`"\477"`, "Ŀ"},
		{`"\1١"`, "\u0639"}, {`"\0١"`, "\u0631"}, {`"\1𝟠"`, "\x01𝟠"},
		{`@"\a\v\377"`, `\a\v\377`},
	} {
		t.Run(tc.literal, func(t *testing.T) {
			if got := decodeKQLString(tc.literal); got != tc.want {
				t.Errorf("decode = %q (% x), want %q (% x)", got, []byte(got), tc.want, []byte(tc.want))
			}
			for _, query := range []string{
				`T | where Message == ` + tc.literal + ` and EventID == 1`,
				`let value = ` + tc.literal + `; T | where Message == value and EventID == 1`,
			} {
				if strings.HasPrefix(tc.literal, "h") && strings.HasPrefix(query, "let ") {
					continue
				}
				p, s := ExtractConditions(query), AnalyzeQuery(query)
				if len(Validate(query)) != 0 || len(p.Errors) != 0 || len(s.Errors) != 0 || len(p.Conditions) != 2 || len(s.Conditions) != 2 || p.ExpressionIncomplete || s.ExpressionIncomplete || p.Expression == nil || s.Expression == nil {
					t.Fatalf("query %s: parse=%+v semantic=%+v", query, p, s)
				}
				for _, c := range []Condition{p.Conditions[0], s.Conditions[0]} {
					if c.RHS == nil || c.RHS.Value != tc.want {
						t.Errorf("query %s: RHS=%+v want %q", query, c.RHS, tc.want)
					}
				}
			}
		})
	}
}

func TestKQLStringEscapeComposition(t *testing.T) {
	for _, query := range []string{
		`T | where Message == "\a" '\v' "\377"`,
	} {
		p, s := ExtractConditions(query), AnalyzeQuery(query)
		for _, cs := range [][]Condition{p.Conditions, s.Conditions} {
			if len(cs) != 1 || cs[0].RHS == nil || cs[0].RHS.Value != "\a\vÿ" {
				t.Fatalf("%s: conditions=%+v errors=%v / %v", query, cs, p.Errors, s.Errors)
			}
		}
	}
	query := `T | where Message in ("\a", '\v', "\377", @"\377")`
	p, s := ExtractConditions(query), AnalyzeQuery(query)
	for _, cs := range [][]Condition{p.Conditions, s.Conditions} {
		if len(cs) != 1 || len(cs[0].Alternatives) != 4 || cs[0].RHS == nil || len(cs[0].RHS.Items) != 4 {
			t.Fatalf("membership=%+v errors=%v / %v", cs, p.Errors, s.Errors)
		}
		for i, want := range []string{"\a", "\v", "ÿ", `\377`} {
			if cs[0].RHS.Items[i].Value != want {
				t.Errorf("alternative[%d]=%q want %q", i, cs[0].RHS.Items[i].Value, want)
			}
		}
	}
}

func TestKQLStringEscapeMalformed(t *testing.T) {
	for _, literal := range []string{`"\8"`, `"\9"`, `"\q"`, `"\x1"`, `"\u123"`, `"\"`} {
		query := `T | where Message == ` + literal + ` and EventID == 1`
		if len(Validate(query)) == 0 || len(ExtractConditions(query).Errors) == 0 || len(AnalyzeQuery(query).Errors) == 0 {
			t.Errorf("accepted malformed literal %s", literal)
		}
	}
}

func TestKQLStringEscapeBudgetAndCancel(t *testing.T) {
	source := `"\377\a\v"`
	limits := defaultParseLimits()
	limits.maxWork = 2 * (len(source) - 2)
	budget, cancel := newParseBudget(context.Background(), limits)
	defer cancel()
	if got := decodeKQLStringBudgeted(source, budget); got != "ÿ\a\v" || budget.work != limits.maxWork {
		t.Fatalf("decoded=%q work=%d", got, budget.work)
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	result := ExtractConditionsContext(ctx, `T | where Message == `+source)
	if len(result.Errors) == 0 || len(result.Conditions) != 0 || result.Expression != nil {
		t.Fatalf("cancel exposed partial result: %+v", result)
	}
}

func TestKQLStringEscapeAdjacentOctalBoundary(t *testing.T) {
	for _, literal := range []string{`"\1" "23"`, `'\1' '23'`, `h"\1" h"23"`, `"\1" "" "23"`, `"\1" "" "" "23"`, `h"\1" h"" h"23"`, `"\1" @"" "23"`, `"\01" "2"`} {
		p, s := ExtractConditions(`T | where Message == `+literal), AnalyzeQuery(`T | where Message == `+literal)
		want := "\x0123"
		if literal == `"\01" "2"` {
			want = "\x012"
		}
		for _, cs := range [][]Condition{p.Conditions, s.Conditions} {
			if len(cs) != 1 || cs[0].RHS == nil || cs[0].RHS.Value != want {
				t.Errorf("%s: conditions=%+v want=%q errors=%v / %v", literal, cs, want, p.Errors, s.Errors)
			}
		}
	}
}

func TestKQLStringEscapeDecimalBoundary(t *testing.T) {
	for _, tc := range []struct{ literal, want string }{
		{`"\1" "8"`, "\x018"}, {`"\1" "" "9"`, "\x019"},
		{`h"\1" h"" h"8"`, "\x018"}, {`"\1" "١"`, "\x01١"},
		{`"\18" "9"`, "\x109"}, {`"\1" "𝟠"`, "\x01𝟠"},
	} {
		p, s := ExtractConditions(`T | where Message == `+tc.literal), AnalyzeQuery(`T | where Message == `+tc.literal)
		for _, cs := range [][]Condition{p.Conditions, s.Conditions} {
			if len(cs) != 1 || cs[0].RHS == nil || cs[0].RHS.Value != tc.want {
				t.Errorf("%s: %+v want %q errors=%v / %v", tc.literal, cs, tc.want, p.Errors, s.Errors)
			}
		}
	}
}
