package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	sigma "github.com/craftedsignal/sigma-parser"

	kql "github.com/craftedsignal/kql-parser"
)

func TestSigmaDefaultCaseFidelity(t *testing.T) {
	r := sigma.ExtractConditions("title: t\ndetection:\n  sel: {F: 'Admin'}\n  condition: sel\n")
	q, e := sigmaResultToKQL(r)
	if e != nil || !strings.Contains(q, `["F"] =~ "Admin"`) {
		t.Fatalf("case lost: %s %v", q, e)
	}
}
func TestKQLCaseFidelity(t *testing.T) {
	r := kql.ExtractConditions(`T | where F == "Admin"`)
	s, e := kqlResultToSigmaYAML(1, r)
	if e != nil || !strings.Contains(s, "F|cased:") {
		t.Fatalf("case lost: %s %v", s, e)
	}
}
func TestRejectTermAsSubstring(t *testing.T) {
	_, e := kqlResultToSigmaYAML(1, kql.ExtractConditions(`T | where F has "abc"`))
	if e == nil {
		t.Fatal("term search fabricated as substring")
	}
}

func TestCheckedRoundTripSupportedPredicates(t *testing.T) {
	for _, query := range []string{
		`T | where F == "Admin"`, `T | where F =~ "Admin"`, `T | where F != "Admin"`, `T | where F !~ "Admin"`,
		`T | where F contains "Admin"`, `T | where F contains_cs "Admin"`, `T | where F !contains_cs "Admin"`,
		`T | where F startswith_cs "A"`, `T | where F endswith "Z"`, `T | where F in ("A", "B")`, `T | where F !in~ ("A", "B")`,
		`T | where F == "42"`, `T | where F == "false"`, `T | where F == "a*b?c"`, `T | where F == @"C:\dir\file"`,
		`T | where F > 42`, `T | where F == false`, `T | where F >= 1.25`,
		`T | where (F == "A" or G == "B") and H contains_cs "C"`,
		`T | where not(F == "A" or (G contains "B" and H == "C"))`,
		`T | where F matches regex "^a[bc].*"`,
	} {
		t.Run(query, func(t *testing.T) {
			parsed := kql.ExtractConditions(query)
			source, err := kqlResultToSigmaYAML(7, parsed)
			if err != nil {
				t.Fatal(err)
			}
			sig := sigma.ExtractConditions(source)
			if len(sig.Errors) > 0 {
				t.Fatal(sig.Errors)
			}
			back, err := sigmaResultToKQL(sig)
			if err != nil {
				t.Fatal(err)
			}
			again := kql.ExtractConditions(back)
			if len(again.Errors) > 0 {
				t.Fatal(again.Errors)
			}
			want, got := normalizeKQLConditions(parsed.Conditions), normalizeKQLConditions(again.Conditions)
			if missing, extra := compareConditionSets(want, got); len(missing)+len(extra) > 0 {
				t.Fatalf("predicate semantics differ\n%s\n%s\nwant=%+v got=%+v", source, back, want, got)
			}
		})
	}
}

func TestWildcardAuthorityAndRegexFlags(t *testing.T) {
	for _, mods := range []string{"", "|cased", "|contains", "|startswith", "|endswith"} {
		source := "title: t\ndetection:\n  sel: {F" + mods + ": 'a?b'}\n  condition: sel\n"
		parsed := sigma.ExtractConditions(source)
		// Neither legacy regex text nor flags own the match when tokens exist.
		parsed.Expression.Condition.Value = "WRONG"
		parsed.Expression.Condition.DotAll = false
		query, err := sigmaResultToKQL(parsed)
		if err != nil {
			t.Fatal(err)
		}
		back := kql.ExtractConditions(query)
		if len(back.Errors) > 0 || len(back.Conditions) != 1 {
			t.Fatalf("back %+v", back)
		}
		pattern := back.Conditions[0].RHS.Value
		re, err := regexp.Compile(pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, value := range []string{"axb", "axb\n", "a\nb", "a\nb\n", "A🌍B", "a\r\nb", "xa\nby"} {
			want := referenceGlob([]rune("a?b"), []rune(value), strings.Contains(mods, "contains") || strings.Contains(mods, "endswith"), strings.Contains(mods, "contains") || strings.Contains(mods, "startswith"), strings.Contains(mods, "cased"))
			if re.MatchString(value) != want {
				t.Fatalf("mods%s pattern%q value%q want%t", mods, pattern, value, want)
			}
		}
	}
	for _, mods := range []string{"re", "re|i", "re|s", "re|m|s"} {
		parsed := sigma.ExtractConditions("title: t\ndetection:\n  sel: {F|" + mods + ": 'a.b'}\n  condition: sel\n")
		query, err := sigmaResultToKQL(parsed)
		if err != nil {
			t.Fatal(err)
		}
		back := kql.ExtractConditions(query)
		re, err := regexp.Compile(back.Conditions[0].RHS.Value)
		if err != nil {
			t.Fatal(err)
		}
		if re.MatchString("a\nb") != strings.Contains(mods, "|s") {
			t.Fatalf("DotAll lost: %s", query)
		}
		if re.MatchString("AXB") != strings.Contains(mods, "|i") {
			t.Fatalf("case lost: %s", query)
		}
	}
}

// Independent rune glob oracle; it never parses or emits regular expressions.
func referenceGlob(pattern, value []rune, openStart, openEnd, cased bool) bool {
	var match func(int, int) bool
	match = func(i, j int) bool {
		if i == len(pattern) {
			return j == len(value) || openEnd
		}
		if pattern[i] == '*' {
			return match(i+1, j) || j < len(value) && match(i, j+1)
		}
		if j == len(value) {
			return false
		}
		equal := pattern[i] == '?' || pattern[i] == value[j]
		if !cased {
			equal = pattern[i] == '?' || strings.EqualFold(string(pattern[i]), string(value[j]))
		}
		return equal && match(i+1, j+1)
	}
	for start := 0; start <= len(value); start++ {
		if match(0, start) {
			return true
		}
		if !openStart {
			break
		}
	}
	return false
}

func TestUnsupportedShapesAreExplicit(t *testing.T) {
	for _, query := range []string{`T | where F has "x"`, `T | where isnotempty(F)`, `T | where F > "x"`, `T | where F == G`, `T | where F == dynamic([1])`, `T | where F matches regex "a$"`, `T | where F matches regex @"\w+"`, `T | where opaque(F)`, `T | where F=="x" | distinct F`, `T | top 3 by F | where F=="x"`, `T | mv-expand F | where F=="x"`, `T | where F=="x" | take 1`, `T | project F | where F=="x"`, `T | summarize n=count() | where n>3`, `T | where F=="x" | join (U | where G=="y") on K`} {
		if _, err := kqlResultToSigmaYAML(1, kql.ExtractConditions(query)); err == nil {
			t.Fatalf("fabricated translation: %s", query)
		}
	}
	for _, entry := range []string{"F|exists: true", "F: null", "F|utf16le: x", "F|cidr: 10.0.0.0/8", "F|expand: '%x%'", "F|fieldref: G", "F|hour: 12", "F|re: 'x$'", "F|re: '(?=x)'", "F|re: '\\w+'"} {
		parsed := sigma.ExtractConditions("title: t\ndetection:\n  sel: {" + entry + "}\n  condition: sel\n")
		if _, err := sigmaResultToKQL(parsed); err == nil {
			t.Fatalf("fabricated Sigma translation: %s", entry)
		}
	}
}

func TestNormalizationDoesNotHideCaseTypesOrEscapes(t *testing.T) {
	for _, pair := range [][2]string{{`F == "X"`, `F =~ "X"`}, {`F == "42"`, `F == 42`}, {`F == "false"`, `F == false`}, {`F contains_cs "x"`, `F contains "x"`}, {`F == @"a\\b"`, `F == @"a\b"`}, {`F == "x"`, `f == "x"`}} {
		left := normalizeKQLConditions(kql.ExtractConditions("T | where " + pair[0]).Conditions)
		right := normalizeKQLConditions(kql.ExtractConditions("T | where " + pair[1]).Conditions)
		if missing, extra := compareConditionSets(left, right); len(missing)+len(extra) == 0 {
			t.Fatalf("oracle hid distinction: %v", pair)
		}
	}
}

func TestBooleanTopologySurvivesRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		expression string
		want       func(bool, bool, bool) bool
	}{
		{`(A == "x" or B == "x") and C == "x"`, func(a, b, c bool) bool { return (a || b) && c }},
		{`not(A == "x" or (B == "x" and C == "x"))`, func(a, b, c bool) bool { return !a && (!b || !c) }},
	} {
		r := kql.ExtractConditions("T | where " + tc.expression)
		s, err := kqlResultToSigmaYAML(1, r)
		if err != nil {
			t.Fatal(err)
		}
		back, err := sigmaResultToKQL(sigma.ExtractConditions(s))
		if err != nil {
			t.Fatal(err)
		}
		parsed := kql.ExtractConditions(back)
		for bits := 0; bits < 8; bits++ {
			event := map[string]bool{"A": bits&1 != 0, "B": bits&2 != 0, "C": bits&4 != 0}
			var eval func(*kql.ConditionExpression) bool
			eval = func(e *kql.ConditionExpression) bool {
				if e.Operator == kql.BooleanCondition {
					c := parsed.Conditions[e.ConditionIndex]
					return event[c.Field] != effectiveKQLNegation(c)
				}
				value := e.Operator == kql.BooleanAnd
				for _, child := range e.Children {
					if e.Operator == kql.BooleanAnd {
						value = value && eval(child)
					} else {
						value = value || eval(child)
					}
				}
				return value
			}
			if got, want := eval(parsed.Expression), tc.want(event["A"], event["B"], event["C"]); got != want {
				t.Fatalf("topology lost %s bits%d back%s", tc.expression, bits, back)
			}
		}
	}
}

func TestCorpusOrderIndependentOfWorkers(t *testing.T) {
	for _, unique := range []bool{false, true} {
		outputs := [][]byte{}
		for _, workers := range []int{1, 4} {
			dir := t.TempDir()
			corpus := filepath.Join(dir, "corpus.json")
			failures := filepath.Join(dir, "failures.jsonl")
			cw, err := newCorpusWriter(corpus)
			if err != nil {
				t.Fatal(err)
			}
			fw, err := newFailureWriter(failures)
			if err != nil {
				t.Fatal(err)
			}
			target := int64(20)
			if unique {
				target = 4
			}
			stats, _ := runGenerated(4242, target, workers, 100, 0, false, unique, cw, fw, time.Now())
			if err := cw.close(); err != nil {
				t.Fatal(err)
			}
			if err := fw.close(); err != nil {
				t.Fatal(err)
			}
			if stats.Passed == 0 {
				t.Fatal("no supported fixture control")
			}
			for _, path := range []string{corpus, failures} {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				outputs = append(outputs, data)
			}
		}
		if !bytes.Equal(outputs[0], outputs[2]) || !bytes.Equal(outputs[1], outputs[3]) {
			t.Fatalf("nondeterministic corpus unique=%t", unique)
		}
	}
}

func TestActualParserNegativeOperatorRoles(t *testing.T) {
	for _, query := range []string{`T | where F != "x"`, `T | where F !in ("x", "y")`, `T | where F !in~ ("x", "y")`, `T | where not(F != "x")`, `T | where not(F !in ("x", "y"))`} {
		r := kql.ExtractConditions(query)
		if len(r.Conditions) != 1 {
			t.Fatal(r.Errors)
		}
		c := r.Conditions[0]
		op, cased, err := checkedKQLOperator(c)
		if err != nil || op != "=" {
			t.Fatalf("operator role %+v %s %t %v", c, op, cased, err)
		}
		wantNegated := !strings.Contains(query, "not(")
		if effectiveKQLNegation(c) != wantNegated {
			t.Fatalf("wrong actual parser negation %+v", c)
		}
	}
}

func TestAmbiguousDottedFieldsAreExcluded(t *testing.T) {
	// The parser's flat Field currently does not distinguish dynamic-property
	// access from a quoted column whose name contains a dot. Do not certify a
	// round trip that silently changes one role into the other.
	for _, query := range []string{`T | where Bag.foo == "x"`, `T | where Bag["foo"] == "x"`, `T | where ["Bag.foo"] == "x"`} {
		result := processInputEntry(1, inputQueryEntry{Query: query})
		if result.Failure == nil || result.Failure.Stage != "sigma_build" || !strings.Contains(result.Failure.Reason, "ambiguous dotted field") {
			t.Fatalf("ambiguous LHS was certified: %s %+v", query, result)
		}
	}
	parsed := sigma.ExtractConditions("title: t\ndetection:\n  sel: {'Bag.foo|cased': x}\n  condition: sel\n")
	if len(parsed.Errors) > 0 {
		t.Fatal(parsed.Errors)
	}
	if _, err := sigmaResultToKQL(parsed); err == nil || !strings.Contains(err.Error(), "ambiguous dotted field") {
		t.Fatalf("reverse dotted role was fabricated: %v", err)
	}
	control := processInputEntry(2, inputQueryEntry{Query: `T | where Bag_foo == "x"`})
	if control.Failure != nil {
		t.Fatalf("ordinary field control excluded: %+v", control.Failure)
	}
}
