package kql

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

func TestCompatibilityChildDebt(t *testing.T) {
	p := &ParseResult{Joins: []JoinInfo{{Subsearch: &ParseResult{ExpressionIncomplete: true, Errors: []string{"child error"}}}}}
	errors, incomplete := extractionDebt(p)
	if !incomplete || len(errors) != 1 || errors[0] != "child error" {
		t.Fatalf("child debt missing: %v %v", errors, incomplete)
	}
	s := &SemanticQuery{Joins: []SemanticJoin{{Subquery: &SemanticQuery{ExpressionIncomplete: true, Errors: []string{"child error"}}}}}
	errors, incomplete = semanticDebt(s)
	if !incomplete || len(errors) != 1 || errors[0] != "child error" {
		t.Fatalf("semantic child debt missing: %v %v", errors, incomplete)
	}
}

func extractionDebt(p *ParseResult) ([]string, bool) {
	return extractionDebtSeen(p, map[*ParseResult]bool{})
}
func extractionDebtSeen(p *ParseResult, seen map[*ParseResult]bool) ([]string, bool) {
	if seen[p] {
		return nil, false
	}
	seen[p] = true
	errors := append([]string{}, p.Errors...)
	incomplete := p.ExpressionIncomplete
	for _, s := range p.PartitionPredicateScopes {
		errors = append(errors, s.Errors...)
		incomplete = incomplete || s.ExpressionIncomplete || s.LetContextIncomplete
	}
	for _, s := range p.MvApplyPredicateScopes {
		e, i := extractionScopeDebt(s)
		errors = append(errors, e...)
		incomplete = incomplete || i
	}
	for _, j := range p.Joins {
		if j.Subsearch != nil {
			e, i := extractionDebtSeen(j.Subsearch, seen)
			errors = append(errors, e...)
			incomplete = incomplete || i
		}
	}
	if p.BindingGraph != nil {
		for _, v := range p.BindingGraph.Invocations {
			if v.Body != nil {
				e, i := extractionDebtSeen(v.Body, seen)
				errors = append(errors, e...)
				incomplete = incomplete || i
			}
			for _, a := range v.Arguments {
				if a.Query != nil {
					e, i := extractionDebtSeen(a.Query, seen)
					errors = append(errors, e...)
					incomplete = incomplete || i
				}
			}
		}
	}
	return errors, incomplete
}
func semanticDebt(p *SemanticQuery) ([]string, bool) {
	return semanticDebtSeen(p, map[*SemanticQuery]bool{})
}
func semanticDebtSeen(p *SemanticQuery, seen map[*SemanticQuery]bool) ([]string, bool) {
	if seen[p] {
		return nil, false
	}
	seen[p] = true
	errors := append([]string{}, p.Errors...)
	incomplete := p.ExpressionIncomplete
	for _, s := range p.PartitionPredicateScopes {
		errors = append(errors, s.Errors...)
		incomplete = incomplete || s.ExpressionIncomplete || s.LetContextIncomplete
	}
	for _, s := range p.MvApplyPredicateScopes {
		e, i := semanticScopeDebt(s)
		errors = append(errors, e...)
		incomplete = incomplete || i
	}
	for _, j := range p.Joins {
		if j.Subquery != nil {
			e, i := semanticDebtSeen(j.Subquery, seen)
			errors = append(errors, e...)
			incomplete = incomplete || i
		}
	}
	if p.BindingGraph != nil {
		for _, v := range p.BindingGraph.Invocations {
			if v.Body != nil {
				e, i := semanticDebtSeen(v.Body, seen)
				errors = append(errors, e...)
				incomplete = incomplete || i
			}
			for _, a := range v.Arguments {
				if a.Query != nil {
					e, i := semanticDebtSeen(a.Query, seen)
					errors = append(errors, e...)
					incomplete = incomplete || i
				}
			}
		}
	}
	return errors, incomplete
}

func extractionScopeDebt(s MvApplyPredicateScope) ([]string, bool) {
	e := append([]string{}, s.Errors...)
	i := s.ExpressionIncomplete
	for _, child := range s.Scopes {
		ce, ci := extractionScopeDebt(child)
		e = append(e, ce...)
		i = i || ci
	}
	return e, i
}
func semanticScopeDebt(s SemanticMvApplyPredicateScope) ([]string, bool) {
	e := append([]string{}, s.Errors...)
	i := s.ExpressionIncomplete
	for _, child := range s.Scopes {
		ce, ci := semanticScopeDebt(child)
		e = append(e, ce...)
		i = i || ci
	}
	return e, i
}

type corpusManifest struct {
	SchemaVersion int               `json:"schema_version"`
	Language      string            `json:"language"`
	SourceFiles   map[string]string `json:"source_files"`
	Cases         []corpusEntry     `json:"cases"`
}
type corpusEntry struct {
	CaseID         string   `json:"case_id"`
	DisplayName    string   `json:"display_name"`
	InputSHA       string   `json:"input_sha256"`
	Classification string   `json:"classification"`
	Provenance     string   `json:"provenance"`
	APIs           []string `json:"apis"`
}
type compatibilityRow struct {
	CaseID               string   `json:"case_id"`
	API                  string   `json:"api"`
	InputSHA             string   `json:"input_sha256"`
	Revision             string   `json:"parser_revision"`
	Errors               []string `json:"errors"`
	ExpressionIncomplete bool     `json:"expression_incomplete"`
	ExpressionPresent    bool     `json:"expression_present"`
	ConditionCount       int      `json:"condition_count"`
	InternalFailure      bool     `json:"internal_failure"`
	Consumption          string   `json:"consumption"`
	Correctness          string   `json:"correctness"`
	ExpectationID        *string  `json:"expectation_id"`
	EvidenceRefs         []string `json:"evidence_refs"`
	RawResult            any      `json:"raw_result"`
}

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func readCorpusManifest() (corpusManifest, error) {
	var m corpusManifest
	b, err := os.ReadFile(".github/real-query-corpus.json")
	if err != nil {
		return m, err
	}
	err = json.Unmarshal(b, &m)
	return m, err
}
func validateCorpus(m corpusManifest, cases []QueryEntry) error {
	if m.SchemaVersion != 1 || m.Language != "kql" || len(m.SourceFiles) != 1 {
		return fmt.Errorf("invalid manifest")
	}
	b, err := os.ReadFile("testdata/corpus.json")
	if err != nil {
		return err
	}
	if m.SourceFiles["testdata/corpus.json"] != digest(b) {
		return fmt.Errorf("source hash mismatch")
	}
	counts := map[string]int{}
	n := 0
	for i, c := range cases {
		counts[c.Source]++
		if c.Source == "Generated" {
			continue
		}
		if c.Source != "AzureMonitor" && c.Source != "SlimKQL" && c.Source != "KQL_Intune" {
			return fmt.Errorf("unknown source %q", c.Source)
		}
		if n >= len(m.Cases) {
			return fmt.Errorf("missing entry")
		}
		e := m.Cases[n]
		n++
		if e.CaseID != fmt.Sprintf("testdata/corpus.json:%d", i) || e.DisplayName != c.Name || e.InputSHA != digest([]byte(c.Query)) || e.Classification != "unresolved" || e.Provenance != "unresolved" || !reflect.DeepEqual(e.APIs, []string{"ExtractConditions", "AnalyzeQuery"}) {
			return fmt.Errorf("case %d mismatch", i)
		}
	}
	if n != len(m.Cases) || !reflect.DeepEqual(counts, map[string]int{"Generated": 50000, "AzureMonitor": 652, "SlimKQL": 320, "KQL_Intune": 59}) {
		return fmt.Errorf("population mismatch: %v", counts)
	}
	return nil
}
func readCorpus() ([]QueryEntry, error) {
	b, err := os.ReadFile("testdata/corpus.json")
	if err != nil {
		return nil, err
	}
	var c []QueryEntry
	err = json.Unmarshal(b, &c)
	return c, err
}
func runCorpusCase(i int, query, api, revision string) (row compatibilityRow) {
	row = compatibilityRow{CaseID: fmt.Sprintf("testdata/corpus.json:%d", i), API: api, InputSHA: digest([]byte(query)), Revision: revision, Errors: []string{}, Consumption: "unverified", Correctness: "unverified", EvidenceRefs: []string{"large_corpus_test.go:TestLargeCorpusFuzz"}, RawResult: map[string]any{"error": "no result"}}
	defer func() {
		if r := recover(); r != nil {
			row.InternalFailure = true
			row.Errors = append(row.Errors, fmt.Sprint(r))
			row.RawResult = map[string]any{"panic": fmt.Sprint(r)}
		}
	}()
	switch api {
	case "ExtractConditions":
		result := ExtractConditions(query)
		if result == nil {
			row.InternalFailure = true
			return
		}
		row.RawResult = result
		row.Errors, row.ExpressionIncomplete = extractionDebt(result)
		row.ExpressionPresent = result.Expression != nil
		row.ConditionCount = len(result.Conditions)
	case "AnalyzeQuery":
		result := AnalyzeQuery(query)
		if result == nil {
			row.InternalFailure = true
			return
		}
		row.RawResult = result
		row.Errors, row.ExpressionIncomplete = semanticDebt(result)
		row.ExpressionPresent = result.Expression != nil
		row.ConditionCount = len(result.Conditions)
	default:
		row.InternalFailure = true
		row.Errors = append(row.Errors, "unknown API")
	}
	for _, e := range row.Errors {
		if strings.HasPrefix(e, "parser panic: ") {
			row.InternalFailure = true
		}
	}
	return
}
func TestCompatibilityInventoryFaults(t *testing.T) {
	m, err := readCorpusManifest()
	if err != nil {
		t.Fatal(err)
	}
	c, err := readCorpus()
	if err != nil {
		t.Fatal(err)
	}
	if err = validateCorpus(m, c); err != nil {
		t.Fatal(err)
	}
	if validateCorpus(m, c[:len(c)-1]) == nil {
		t.Fatal("missing case accepted")
	}
	c[0].Query += " "
	if validateCorpus(m, c) == nil {
		t.Fatal("changed case accepted")
	}
}
func TestCompatibilityRejectionDoesNotStopInventory(t *testing.T) {
	a := runCorpusCase(0, "T | where (", "ExtractConditions", strings.Repeat("0", 40))
	b := runCorpusCase(1, "T | where x == 1", "ExtractConditions", strings.Repeat("0", 40))
	if len(a.Errors) == 0 || len(b.Errors) != 0 || b.CaseID != "testdata/corpus.json:1" {
		t.Fatalf("rows: %+v %+v", a, b)
	}
}
func TestCompatibilityReport(t *testing.T) {
	m, err := readCorpusManifest()
	if err != nil {
		t.Fatal(err)
	}
	cases, err := readCorpus()
	if err != nil {
		t.Fatal(err)
	}
	if err = validateCorpus(m, cases); err != nil {
		t.Fatal(err)
	}
	path := os.Getenv("KQL_COMPATIBILITY_RESULTS")
	if path == "" {
		return
	}
	rev, err := exec.Command("git", "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	enc := json.NewEncoder(f)
	for i, c := range cases {
		if c.Source == "Generated" {
			continue
		}
		for _, api := range []string{"ExtractConditions", "AnalyzeQuery"} {
			if err = enc.Encode(runCorpusCase(i, c.Query, api, strings.TrimSpace(string(rev)))); err != nil {
				_ = f.Close()
				t.Fatal(err)
			}
		}
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
}
