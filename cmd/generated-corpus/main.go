package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	sigma "github.com/craftedsignal/sigma-parser"

	kql "github.com/craftedsignal/kql-parser"
)

type generatedCase struct {
	ID       int64               `json:"id"`
	Seed     int64               `json:"seed"`
	Query    string              `json:"query"`
	Expected []expectedCondition `json:"expected"`
}

type expectedCondition struct {
	Field        string   `json:"field"`
	Operator     string   `json:"operator"`
	Value        string   `json:"value,omitempty"`
	Alternatives []string `json:"alternatives,omitempty"`
	Negated      bool     `json:"negated,omitempty"`
}

type queryEntry struct {
	Source string `json:"source"`
	Name   string `json:"name"`
	Query  string `json:"query"`
}

type inputQueryEntry struct {
	Source string `json:"source"`
	Name   string `json:"name"`
	Title  string `json:"title"`
	Query  string `json:"query"`
}

type runResult struct {
	ID           int64         `json:"id"`
	Query        string        `json:"query,omitempty"`
	SigmaYAML    string        `json:"sigma_yaml,omitempty"`
	BackKQL      string        `json:"back_kql,omitempty"`
	Entry        *queryEntry   `json:"entry,omitempty"`
	Verification *verification `json:"verification,omitempty"`
	Failure      *failure      `json:"failure,omitempty"`
}

type failure struct {
	Stage    string   `json:"stage"`
	Reason   string   `json:"reason"`
	Errors   []string `json:"errors,omitempty"`
	Expected []string `json:"expected,omitempty"`
	Actual   []string `json:"actual,omitempty"`
	Missing  []string `json:"missing,omitempty"`
	Extra    []string `json:"extra,omitempty"`
}

type verification struct {
	ExpectedConditions int `json:"expected_conditions"`
	ParserConditions   int `json:"parser_conditions"`
	SigmaConditions    int `json:"sigma_conditions"`
	BackConditions     int `json:"back_conditions"`
}

type summary struct {
	Total                  int64         `json:"total"`
	Passed                 int64         `json:"passed"`
	Failed                 int64         `json:"failed"`
	DuplicateQueries       int64         `json:"duplicate_queries"`
	ParserOracleCheck      int64         `json:"parser_oracle_checks"`
	SigmaCheck             int64         `json:"sigma_checks"`
	BackCheck              int64         `json:"back_conversion_checks"`
	ExpectedConds          int64         `json:"expected_conditions_compared"`
	ParserConds            int64         `json:"parser_conditions_compared"`
	SigmaConds             int64         `json:"sigma_conditions_compared"`
	BackConds              int64         `json:"back_conditions_compared"`
	KQLParseErrors         int64         `json:"kql_parse_errors"`
	ExpectedMismatch       int64         `json:"expected_mismatch"`
	SigmaParseErrors       int64         `json:"sigma_parse_errors"`
	UnsupportedConversions int64         `json:"unsupported_conversions"`
	SigmaMismatch          int64         `json:"sigma_mismatch"`
	BackKQLParseError      int64         `json:"back_kql_parse_errors"`
	BackKQLMismatch        int64         `json:"back_kql_mismatch"`
	Duration               time.Duration `json:"duration"`
}

type corpusWriter struct {
	file  *os.File
	enc   *json.Encoder
	first bool
}

type failureWriter struct {
	file *os.File
	enc  *json.Encoder
}

type sigmaRule struct {
	Title     string         `yaml:"title"`
	Status    string         `yaml:"status"`
	Logsource sigmaLogsource `yaml:"logsource"`
	Detection map[string]any `yaml:"detection"`
	Fields    []string       `yaml:"fields,omitempty"`
}

type sigmaLogsource struct {
	Category string `yaml:"category,omitempty"`
	Product  string `yaml:"product,omitempty"`
	Service  string `yaml:"service,omitempty"`
}

type normCondition struct {
	Field   string
	Op      string
	Value   string
	Negated bool
}

var (
	tables = []string{"SecurityEvent", "DeviceProcessEvents", "DeviceNetworkEvents", "SigninLogs", "AuditLogs"}
	fields = []string{
		"EventID", "EventCode", "ActionType", "Status", "ResultType", "AccountName",
		"TargetUserName", "UserPrincipalName", "FileName", "ProcessCommandLine",
		"CommandLine", "InitiatingProcessFileName", "DeviceName", "Computer",
		"RemoteIP", "LocalIP", "IPAddress", "RemotePort", "LocalPort", "FolderPath",
		"SHA256", "AppDisplayName", "Location", "Message", "Count", "Duration", "Bytes",
	}
	numericFields = []string{"EventID", "EventCode", "RemotePort", "LocalPort", "Count", "Duration", "Bytes", "Level", "FailedAttempts"}
	stringFields  = []string{"ActionType", "Status", "ResultType", "AccountName", "TargetUserName", "UserPrincipalName", "FileName", "ProcessCommandLine", "CommandLine", "InitiatingProcessFileName", "DeviceName", "Computer", "RemoteIP", "LocalIP", "IPAddress", "FolderPath", "SHA256", "AppDisplayName", "Location", "Message"}
)

func main() {
	var (
		total       = flag.Int64("n", 1_000_000, "number of generated KQL queries to test")
		seed        = flag.Int64("seed", 4242, "base random seed; use a negative value for crypto-random choices")
		workers     = flag.Int("workers", runtime.NumCPU(), "parallel worker count")
		corpusPath  = flag.String("corpus", "testdata/generated/kql_sigma_roundtrip_corpus.json", "verified generated corpus JSON array path; empty disables writing")
		failPath    = flag.String("failures", "testdata/generated/kql_sigma_roundtrip_failures.jsonl", "failure JSONL path; empty disables writing")
		failLimit   = flag.Int("failure-limit", 1000, "maximum failure records to write")
		progress    = flag.Int64("progress", 10000, "print progress every N completed cases")
		strict      = flag.Bool("strict", false, "exit non-zero if any generated case fails")
		stopOnFirst = flag.Bool("stop-on-first", false, "stop scheduling new work after first failure")
		unique      = flag.Bool("unique", false, "write only unique query strings; keep generating until n unique verified queries are written")
		inputCorpus = flag.String("input-corpus", "", "JSON array of real query entries to verify instead of generated cases")
	)
	flag.Parse()

	if *total < 0 {
		fatalf("-n must be non-negative")
	}
	if *workers <= 0 {
		*workers = 1
	}

	cw, err := newCorpusWriter(*corpusPath)
	if err != nil {
		fatalf("open corpus writer: %v", err)
	}
	defer func() {
		if err := cw.close(); err != nil {
			fatalf("close corpus: %v", err)
		}
	}()

	fw, err := newFailureWriter(*failPath)
	if err != nil {
		fatalf("open failure writer: %v", err)
	}
	defer func() {
		if err := fw.close(); err != nil {
			fatalf("close failures: %v", err)
		}
	}()

	start := time.Now()
	if *inputCorpus != "" {
		s, failureRecords := runInputCorpus(*inputCorpus, *failLimit, cw, fw, start)
		printInputSummary(s, *inputCorpus, *failPath, failureRecords)
		if *strict && s.Failed > 0 {
			os.Exit(1)
		}
		return
	}

	s, failureRecords := runGenerated(*seed, *total, *workers, *failLimit, *progress, *stopOnFirst, *unique, cw, fw, start)
	printSummary(s, *corpusPath, *failPath, failureRecords)
	if *strict && s.Failed > 0 {
		os.Exit(1)
	}
}

func runInputCorpus(path string, failLimit int, cw *corpusWriter, fw *failureWriter, start time.Time) (summary, int) {
	data, err := os.ReadFile(path)
	if err != nil {
		fatalf("read input corpus: %v", err)
	}
	var entries []inputQueryEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		fatalf("parse input corpus: %v", err)
	}

	var s summary
	var failureRecords int
	for i, entry := range entries {
		if strings.TrimSpace(entry.Query) == "" {
			continue
		}
		s.Total++
		result := processInputEntry(int64(i), entry)
		if result.Failure == nil {
			s.Passed++
			if result.Verification != nil {
				s.SigmaCheck++
				s.BackCheck++
				s.ParserConds += int64(result.Verification.ParserConditions)
				s.SigmaConds += int64(result.Verification.SigmaConditions)
				s.BackConds += int64(result.Verification.BackConditions)
			}
			if result.Entry != nil {
				if err := cw.write(*result.Entry); err != nil {
					fatalf("write corpus: %v", err)
				}
			}
			continue
		}
		recordFailure(result, &s, &failureRecords, failLimit, fw)
	}
	s.Duration = time.Since(start)
	return s, failureRecords
}

func processInputEntry(id int64, entry inputQueryEntry) runResult {
	name := entry.Name
	if name == "" {
		name = entry.Title
	}
	result := runResult{
		ID:    id,
		Query: entry.Query,
		Entry: &queryEntry{
			Source: entry.Source,
			Name:   name,
			Query:  entry.Query,
		},
	}

	kqlResult := kql.ExtractConditions(entry.Query)
	if kqlResult == nil {
		result.Failure = &failure{Stage: "kql_parse", Reason: "ExtractConditions returned nil"}
		return result
	}
	if errors := unexpectedKQLErrors(kqlResult.Errors); len(errors) > 0 {
		result.Failure = &failure{Stage: "kql_parse", Reason: "KQL parser returned errors", Errors: errors}
		return result
	}

	actualKQL := normalizeKQLConditions(flattenKQLConditions(kqlResult))
	if len(actualKQL) == 0 {
		result.Failure = &failure{Stage: "kql_parse", Reason: "KQL parser extracted no conditions"}
		return result
	}

	sigmaYAML, err := kqlResultToSigmaYAML(id, kqlResult)
	if err != nil {
		result.Failure = &failure{Stage: "sigma_build", Reason: err.Error()}
		return result
	}
	result.SigmaYAML = sigmaYAML

	sigmaResult := sigma.ExtractConditions(sigmaYAML)
	if sigmaResult == nil {
		result.Failure = &failure{Stage: "sigma_parse", Reason: "Sigma ExtractConditions returned nil"}
		return result
	}
	if len(sigmaResult.Errors) > 0 {
		result.Failure = &failure{Stage: "sigma_parse", Reason: "Sigma parser returned errors", Errors: sigmaResult.Errors}
		return result
	}

	actualSigma := normalizeSigmaConditions(sigmaResult.Conditions)
	if missing, extra := compareConditionSets(actualKQL, actualSigma); len(missing) > 0 || len(extra) > 0 {
		result.Failure = &failure{
			Stage:    "sigma_mismatch",
			Reason:   "KQL parse result and Sigma parser result differ",
			Expected: conditionKeys(actualKQL),
			Actual:   conditionKeys(actualSigma),
			Missing:  conditionKeys(missing),
			Extra:    conditionKeys(extra),
		}
		return result
	}

	backKQL, err := sigmaResultToKQL(sigmaResult)
	if err != nil {
		result.Failure = &failure{Stage: "back_kql_build", Reason: err.Error()}
		return result
	}
	result.BackKQL = backKQL

	backResult := kql.ExtractConditions(backKQL)
	if backResult == nil {
		result.Failure = &failure{Stage: "back_kql_parse", Reason: "KQL parser returned nil for back-converted KQL"}
		return result
	}
	if errors := unexpectedKQLErrors(backResult.Errors); len(errors) > 0 {
		result.Failure = &failure{Stage: "back_kql_parse", Reason: "KQL parser returned errors for back-converted KQL", Errors: errors}
		return result
	}
	actualBack := normalizeKQLConditions(flattenKQLConditions(backResult))
	if missing, extra := compareConditionSets(actualSigma, actualBack); len(missing) > 0 || len(extra) > 0 {
		result.Failure = &failure{
			Stage:    "back_kql_mismatch",
			Reason:   "Sigma parser result and back-converted KQL parser result differ",
			Expected: conditionKeys(actualSigma),
			Actual:   conditionKeys(actualBack),
			Missing:  conditionKeys(missing),
			Extra:    conditionKeys(extra),
		}
		return result
	}

	result.Verification = &verification{
		ParserConditions: len(actualKQL),
		SigmaConditions:  len(actualSigma),
		BackConditions:   len(actualBack),
	}
	return result
}

func unexpectedKQLErrors(errors []string) []string {
	var unexpected []string
	for _, err := range errors {
		switch err {
		case "parser-native portable predicate extraction emitted conditions",
			"parser-native keyword extraction emitted _keyword_ condition":
			continue
		default:
			unexpected = append(unexpected, err)
		}
	}
	return unexpected
}

func runGenerated(seed, target int64, workers, failLimit int, progress int64, stopOnFirst, unique bool, cw *corpusWriter, fw *failureWriter, start time.Time) (summary, int) {
	if unique {
		return runGeneratedUnique(seed, target, workers, failLimit, progress, stopOnFirst, cw, fw, start)
	}
	return runGeneratedFixed(seed, target, workers, failLimit, progress, stopOnFirst, cw, fw, start)
}

func runGeneratedFixed(seed, total int64, workers, failLimit int, progress int64, stopOnFirst bool, cw *corpusWriter, fw *failureWriter, start time.Time) (summary, int) {
	return runGeneratedOrdered(seed, total, workers, failLimit, progress, stopOnFirst, false, cw, fw, start)
}
func runGeneratedUnique(seed, total int64, workers, failLimit int, progress int64, stopOnFirst bool, cw *corpusWriter, fw *failureWriter, start time.Time) (summary, int) {
	return runGeneratedOrdered(seed, total, workers, failLimit, progress, stopOnFirst, true, cw, fw, start)
}

func acceptResult(result runResult, s *summary, failureRecords *int, failLimit int, cw *corpusWriter, fw *failureWriter) {
	s.Total++
	if result.Failure == nil {
		s.Passed++
		recordVerification(result, s)
		if result.Entry != nil {
			if err := cw.write(*result.Entry); err != nil {
				fatalf("write corpus: %v", err)
			}
		}
		return
	}
	recordFailure(result, s, failureRecords, failLimit, fw)
}

func recordVerification(result runResult, s *summary) {
	if result.Verification == nil {
		return
	}
	s.ParserOracleCheck++
	s.SigmaCheck++
	s.BackCheck++
	s.ExpectedConds += int64(result.Verification.ExpectedConditions)
	s.ParserConds += int64(result.Verification.ParserConditions)
	s.SigmaConds += int64(result.Verification.SigmaConditions)
	s.BackConds += int64(result.Verification.BackConditions)
}

func recordFailure(result runResult, s *summary, failureRecords *int, failLimit int, fw *failureWriter) {
	s.Failed++
	countFailureStage(s, result.Failure.Stage)
	if *failureRecords < failLimit {
		if err := fw.write(result); err != nil {
			fatalf("write failure: %v", err)
		}
		(*failureRecords)++
	}
}

func processCase(tc generatedCase) runResult {
	result := runResult{ID: tc.ID, Query: tc.Query}

	kqlResult := kql.ExtractConditions(tc.Query)
	if kqlResult == nil {
		result.Failure = &failure{Stage: "kql_parse", Reason: "ExtractConditions returned nil"}
		return result
	}
	if len(kqlResult.Errors) > 0 {
		result.Failure = &failure{Stage: "kql_parse", Reason: "KQL parser returned errors", Errors: kqlResult.Errors}
		return result
	}

	expected := normalizeExpected(tc.Expected)
	actualKQL := normalizeKQLConditions(flattenKQLConditions(kqlResult))
	if missing, extra := compareConditionSets(expected, actualKQL); len(missing) > 0 || len(extra) > 0 {
		result.Failure = &failure{
			Stage:    "expected_mismatch",
			Reason:   "KQL parser extraction differed from generated semantic oracle",
			Expected: conditionKeys(expected),
			Actual:   conditionKeys(actualKQL),
			Missing:  conditionKeys(missing),
			Extra:    conditionKeys(extra),
		}
		return result
	}

	sigmaYAML, err := kqlResultToSigmaYAML(tc.ID, kqlResult)
	if err != nil {
		result.Failure = &failure{Stage: "sigma_build", Reason: err.Error()}
		return result
	}
	result.SigmaYAML = sigmaYAML

	sigmaResult := sigma.ExtractConditions(sigmaYAML)
	if sigmaResult == nil {
		result.Failure = &failure{Stage: "sigma_parse", Reason: "Sigma ExtractConditions returned nil"}
		return result
	}
	if len(sigmaResult.Errors) > 0 {
		result.Failure = &failure{Stage: "sigma_parse", Reason: "Sigma parser returned errors", Errors: sigmaResult.Errors}
		return result
	}

	actualSigma := normalizeSigmaConditions(sigmaResult.Conditions)
	if missing, extra := compareConditionSets(actualKQL, actualSigma); len(missing) > 0 || len(extra) > 0 {
		result.Failure = &failure{
			Stage:    "sigma_mismatch",
			Reason:   "KQL parse result and Sigma parser result differ",
			Expected: conditionKeys(actualKQL),
			Actual:   conditionKeys(actualSigma),
			Missing:  conditionKeys(missing),
			Extra:    conditionKeys(extra),
		}
		return result
	}

	backKQL, err := sigmaResultToKQL(sigmaResult)
	if err != nil {
		result.Failure = &failure{Stage: "back_kql_build", Reason: err.Error()}
		return result
	}
	result.BackKQL = backKQL

	backResult := kql.ExtractConditions(backKQL)
	if backResult == nil {
		result.Failure = &failure{Stage: "back_kql_parse", Reason: "KQL parser returned nil for back-converted KQL"}
		return result
	}
	if len(backResult.Errors) > 0 {
		result.Failure = &failure{Stage: "back_kql_parse", Reason: "KQL parser returned errors for back-converted KQL", Errors: backResult.Errors}
		return result
	}
	actualBack := normalizeKQLConditions(flattenKQLConditions(backResult))
	if missing, extra := compareConditionSets(actualSigma, actualBack); len(missing) > 0 || len(extra) > 0 {
		result.Failure = &failure{
			Stage:    "back_kql_mismatch",
			Reason:   "Sigma parser result and back-converted KQL parser result differ",
			Expected: conditionKeys(actualSigma),
			Actual:   conditionKeys(actualBack),
			Missing:  conditionKeys(missing),
			Extra:    conditionKeys(extra),
		}
		return result
	}

	result.Entry = &queryEntry{
		Source: "generated_kql_sigma_roundtrip",
		Name:   fmt.Sprintf("generated_%09d", tc.ID),
		Query:  tc.Query,
	}
	result.Verification = &verification{
		ExpectedConditions: len(expected),
		ParserConditions:   len(actualKQL),
		SigmaConditions:    len(actualSigma),
		BackConditions:     len(actualBack),
	}
	return result
}

func processID(seed, id int64) (result runResult) {
	result = runResult{ID: id}
	defer func() {
		if r := recover(); r != nil {
			result.Failure = &failure{Stage: "generator_panic", Reason: fmt.Sprintf("panic while generating or processing case: %v", r)}
		}
	}()
	return processCase(generateCase(seed, id))
}

func generateCase(seed, id int64) generatedCase {
	return generateBoundedSemanticCase(seed, id)
}

func renderCondition(cond expectedCondition) string {
	if len(cond.Alternatives) > 0 {
		if cond.Negated {
			return fmt.Sprintf("%s !in (%s)", cond.Field, joinKQLValues(cond.Alternatives))
		}
		return fmt.Sprintf("%s in (%s)", cond.Field, joinKQLValues(cond.Alternatives))
	}
	body := ""
	switch cond.Operator {
	case "contains", "has", "startswith", "endswith":
		body = fmt.Sprintf("%s %s %s", cond.Field, cond.Operator, formatKQLValue(cond.Value))
	default:
		body = fmt.Sprintf("%s %s %s", cond.Field, cond.Operator, formatKQLValue(cond.Value))
	}
	if cond.Negated {
		return "not(" + body + ")"
	}
	return body
}

func flattenKQLConditions(result *kql.ParseResult) []kql.Condition {
	if result == nil {
		return nil
	}
	conditions := append([]kql.Condition(nil), result.Conditions...)
	for _, join := range result.Joins {
		conditions = append(conditions, flattenKQLConditions(join.Subsearch)...)
	}
	return conditions
}

func dedupeNorm(conditions []normCondition) []normCondition {
	seen := make(map[normCondition]bool, len(conditions))
	result := make([]normCondition, 0, len(conditions))
	for _, cond := range conditions {
		if !seen[cond] {
			seen[cond] = true
			result = append(result, cond)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		return conditionKey(result[i]) < conditionKey(result[j])
	})
	return result
}

func compareConditionSets(expected, actual []normCondition) ([]normCondition, []normCondition) {
	actualSet := make(map[normCondition]bool, len(actual))
	for _, cond := range actual {
		actualSet[cond] = true
	}
	var missing []normCondition
	for _, cond := range expected {
		if !actualSet[cond] {
			missing = append(missing, cond)
		}
	}
	expectedSet := make(map[normCondition]bool, len(expected))
	for _, cond := range expected {
		expectedSet[cond] = true
	}
	var extra []normCondition
	for _, cond := range actual {
		if !expectedSet[cond] {
			extra = append(extra, cond)
		}
	}
	return missing, extra
}

func conditionKeys(conditions []normCondition) []string {
	keys := make([]string, len(conditions))
	for i, cond := range conditions {
		keys[i] = conditionKey(cond)
	}
	sort.Strings(keys)
	return keys
}

func conditionKey(cond normCondition) string {
	prefix := ""
	if cond.Negated {
		prefix = "!"
	}
	return prefix + cond.Field + "|" + cond.Op + "|" + cond.Value
}

func conditionValues(value string, alternatives []string) []string {
	if len(alternatives) > 0 {
		out := append([]string(nil), alternatives...)
		sort.Strings(out)
		return out
	}
	return []string{value}
}

func joinAlternativeExpressions(values []string, render func(string) string) string {
	if len(values) == 0 {
		return render("")
	}
	if len(values) == 1 {
		return render(values[0])
	}
	parts := make([]string, 0, len(values))
	for _, value := range values {
		parts = append(parts, render(value))
	}
	return "(" + strings.Join(parts, " or ") + ")"
}

func formatKQLValue(value string) string {
	if isNumeric(value) || strings.EqualFold(value, "true") || strings.EqualFold(value, "false") {
		return value
	}
	return strconv.Quote(value)
}

func joinKQLValues(values []string) string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		out = append(out, formatKQLValue(value))
	}
	return strings.Join(out, ", ")
}

func inferLogsource(conditions []kql.Condition) sigmaLogsource {
	for _, cond := range conditions {
		field := strings.ToLower(cond.Field)
		if strings.Contains(field, "process") || strings.EqualFold(cond.Field, "FileName") || strings.EqualFold(cond.Field, "CommandLine") {
			return sigmaLogsource{Category: "process_creation", Product: "windows"}
		}
		if strings.Contains(field, "ip") || strings.Contains(field, "port") {
			return sigmaLogsource{Category: "network_connection", Product: "windows"}
		}
	}
	return sigmaLogsource{Category: "generic", Product: "windows"}
}

func contains(values []string, needle string) bool {
	for _, value := range values {
		if value == needle {
			return true
		}
	}
	return false
}

func isNumeric(value string) bool {
	if value == "" {
		return false
	}
	_, err := strconv.ParseFloat(value, 64)
	return err == nil
}

func seedForCase(seed, id int64) int64 {
	x := uint64(seed) + 0x9e3779b97f4a7c15 + uint64(id)*0xbf58476d1ce4e5b9
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return int64(x ^ (x >> 31))
}

func newCorpusWriter(path string) (*corpusWriter, error) {
	if path == "" {
		return &corpusWriter{}, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	file, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	if _, err := file.WriteString("[\n"); err != nil {
		_ = file.Close()
		return nil, err
	}
	return &corpusWriter{file: file, enc: json.NewEncoder(file), first: true}, nil
}

func (w *corpusWriter) write(entry queryEntry) error {
	if w.file == nil {
		return nil
	}
	if !w.first {
		if _, err := w.file.WriteString(",\n"); err != nil {
			return err
		}
	}
	w.first = false
	return w.enc.Encode(entry)
}

func (w *corpusWriter) close() error {
	if w.file == nil {
		return nil
	}
	if _, err := w.file.WriteString("]\n"); err != nil {
		_ = w.file.Close()
		return err
	}
	return w.file.Close()
}

func newFailureWriter(path string) (*failureWriter, error) {
	if path == "" {
		return &failureWriter{}, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	file, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	return &failureWriter{file: file, enc: json.NewEncoder(file)}, nil
}

func (w *failureWriter) write(result runResult) error {
	if w.file == nil {
		return nil
	}
	return w.enc.Encode(result)
}

func (w *failureWriter) close() error {
	if w.file == nil {
		return nil
	}
	return w.file.Close()
}

func countFailureStage(s *summary, stage string) {
	switch stage {
	case "sigma_build", "back_kql_build":
		s.UnsupportedConversions++
	case "kql_parse":
		s.KQLParseErrors++
	case "expected_mismatch":
		s.ExpectedMismatch++
	case "sigma_parse":
		s.SigmaParseErrors++
	case "sigma_mismatch":
		s.SigmaMismatch++
	case "back_kql_parse":
		s.BackKQLParseError++
	case "back_kql_mismatch":
		s.BackKQLMismatch++
	}
}

func printProgress(s summary, total int64, start time.Time) {
	elapsed := time.Since(start)
	rate := float64(s.Total) / elapsed.Seconds()
	remaining := ""
	if rate > 0 && total > s.Total {
		remaining = fmt.Sprintf(", eta=%s", time.Duration(float64(total-s.Total)/rate)*time.Second)
	}
	duplicates := ""
	if s.DuplicateQueries > 0 {
		duplicates = fmt.Sprintf(" duplicates=%d", s.DuplicateQueries)
	}
	fmt.Fprintf(os.Stderr, "processed=%d/%d passed=%d failed=%d%s rate=%.0f/s%s\n", s.Total, total, s.Passed, s.Failed, duplicates, rate, remaining)
}

func printSummary(s summary, corpusPath, failPath string, failureRecords int) {
	fmt.Printf("generated=%d passed=%d failed=%d duplicates=%d duration=%s\n", s.Total, s.Passed, s.Failed, s.DuplicateQueries, s.Duration)
	fmt.Printf("assertions: parser_oracle=%d sigma=%d back_conversion=%d\n", s.ParserOracleCheck, s.SigmaCheck, s.BackCheck)
	fmt.Printf("conditions compared: expected=%d parser=%d sigma=%d back=%d\n", s.ExpectedConds, s.ParserConds, s.SigmaConds, s.BackConds)
	fmt.Printf("unsupported conversions: %d\n", s.UnsupportedConversions)
	fmt.Printf("failures: kql_parse=%d expected_mismatch=%d sigma_parse=%d sigma_mismatch=%d back_kql_parse=%d back_kql_mismatch=%d\n",
		s.KQLParseErrors, s.ExpectedMismatch, s.SigmaParseErrors, s.SigmaMismatch, s.BackKQLParseError, s.BackKQLMismatch)
	if corpusPath != "" {
		fmt.Printf("verified corpus: %s\n", corpusPath)
	}
	if failPath != "" {
		fmt.Printf("failure records: %s (%d written)\n", failPath, failureRecords)
	}
}

func printInputSummary(s summary, inputPath, failPath string, failureRecords int) {
	fmt.Printf("input=%s total=%d passed=%d failed=%d duration=%s\n", inputPath, s.Total, s.Passed, s.Failed, s.Duration)
	fmt.Printf("assertions: sigma=%d back_conversion=%d\n", s.SigmaCheck, s.BackCheck)
	fmt.Printf("conditions compared: parser=%d sigma=%d back=%d\n", s.ParserConds, s.SigmaConds, s.BackConds)
	fmt.Printf("unsupported conversions: %d\n", s.UnsupportedConversions)
	fmt.Printf("failures: kql_parse=%d sigma_parse=%d sigma_mismatch=%d back_kql_parse=%d back_kql_mismatch=%d\n",
		s.KQLParseErrors, s.SigmaParseErrors, s.SigmaMismatch, s.BackKQLParseError, s.BackKQLMismatch)
	if failPath != "" {
		fmt.Printf("failure records: %s (%d written)\n", failPath, failureRecords)
	}
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
