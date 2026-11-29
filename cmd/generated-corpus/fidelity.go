package main

import (
	"fmt"
	"math/big"
	"regexp"
	"regexp/syntax"
	"sort"
	"strconv"
	"strings"

	sigma "github.com/craftedsignal/sigma-parser"
	"gopkg.in/yaml.v3"

	kql "github.com/craftedsignal/kql-parser"
)

// This generator compares portable predicates, not complete tabular queries.
// Fail closed when a predicate or its pipeline cannot cross that boundary.
func kqlResultToSigmaYAML(id int64, r *kql.ParseResult) (string, error) {
	if r == nil || len(r.Conditions) == 0 {
		return "", fmt.Errorf("no KQL predicates")
	}
	if len(r.Joins) > 0 || len(r.Aggregations) > 0 || len(r.ComputedFields) > 0 || len(r.LetStatements) > 0 || len(r.Pipelines) > 1 {
		return "", fmt.Errorf("unsupported KQL pipeline: join, aggregation, computed value, variable, or nested pipeline")
	}
	if r.Dataflow == nil || !r.Dataflow.Complete {
		return "", fmt.Errorf("unsupported incomplete KQL dataflow")
	}
	lastFilter := -1
	for i, stage := range r.Dataflow.Stages {
		if stage.Command == "where" {
			lastFilter = i
		}
	}
	for i, stage := range r.Dataflow.Stages {
		switch stage.Command {
		case "where":
		case "project", "sort", "order":
			if i < lastFilter {
				return "", fmt.Errorf("unsupported %s before a filter", stage.Command)
			}
		default:
			return "", fmt.Errorf("unsupported rowset stage %q", stage.Command)
		}
	}
	rule := sigmaRule{Title: fmt.Sprintf("Generated KQL Roundtrip %d", id), Status: "test", Logsource: inferLogsource(r.Conditions), Detection: map[string]any{}}
	fields := map[string]bool{}
	names := make([]string, len(r.Conditions))
	for i, c := range r.Conditions {
		name := fmt.Sprintf("selection_%06d", i)
		raw, err := checkedKQLSelection(c)
		if err != nil {
			return "", err
		}
		rule.Detection[name] = raw
		names[i] = name
		if effectiveKQLNegation(c) {
			names[i] = "not " + name
		}
		fields[c.Field] = true
	}
	var render func(*kql.ConditionExpression) (string, error)
	render = func(e *kql.ConditionExpression) (string, error) {
		if e == nil {
			return "", fmt.Errorf("unsupported KQL predicate: missing expression")
		}
		if e.Operator == kql.BooleanCondition {
			if e.ConditionIndex < 0 || e.ConditionIndex >= len(names) {
				return "", fmt.Errorf("invalid condition index")
			}
			return names[e.ConditionIndex], nil
		}
		if e.Operator != kql.BooleanAnd && e.Operator != kql.BooleanOr {
			return "", fmt.Errorf("unsupported KQL opaque predicate %q", e.Operator)
		}
		if len(e.Children) == 0 {
			return "", fmt.Errorf("empty KQL Boolean expression")
		}
		parts := []string{}
		for _, child := range e.Children {
			p, err := render(child)
			if err != nil {
				return "", err
			}
			parts = append(parts, p)
		}
		return "(" + strings.Join(parts, " "+string(e.Operator)+" ") + ")", nil
	}
	expr, err := render(r.Expression)
	if err != nil {
		return "", err
	}
	rule.Detection["condition"] = expr
	for field := range fields {
		rule.Fields = append(rule.Fields, field)
	}
	sort.Strings(rule.Fields)
	data, err := yaml.Marshal(rule)
	return string(data), err
}

func checkedKQLOperator(c kql.Condition) (op string, cased bool, err error) {
	switch strings.TrimPrefix(c.Operator, "!") {
	case "==", "=", "in":
		return "=", true, nil
	case "=~", "~", "in~":
		return "=", false, nil
	case "contains", "startswith", "endswith":
		return strings.TrimPrefix(c.Operator, "!"), false, nil
	case "contains_cs", "startswith_cs", "endswith_cs":
		return strings.TrimSuffix(strings.TrimPrefix(c.Operator, "!"), "_cs"), true, nil
	case ">", ">=", "<", "<=":
		return c.Operator, true, nil
	case "matches regex":
		return "matches regex", true, nil
	default:
		return "", false, fmt.Errorf("unsupported KQL operator %q; term, presence, and unknown predicates are not approximated", c.Operator)
	}
}

var decimalOperand = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)

func checkedKQLSelection(c kql.Condition) (any, error) {
	if strings.Contains(c.Field, ".") {
		return nil, fmt.Errorf("unsupported ambiguous dotted field %q: property/column provenance unavailable", c.Field)
	}
	op, cased, err := checkedKQLOperator(c)
	if err != nil {
		return nil, err
	}
	if c.Field == "" || strings.Contains(c.Field, "|") || c.IsComputed || c.ValueReference != "" || c.RHS == nil {
		return nil, fmt.Errorf("unsupported KQL field or untyped/reference operand %q", c.Field)
	}
	operands := []kql.Operand{*c.RHS}
	if c.RHS.Kind == kql.OperandList {
		operands = c.RHS.Items
	}
	if len(operands) == 0 {
		return nil, fmt.Errorf("empty KQL operand list")
	}
	key := c.Field
	var modifier string
	switch op {
	case "=":
	case "contains", "startswith", "endswith":
		modifier = "|" + op
	case "matches regex":
		modifier = "|re"
	case ">":
		modifier = "|gt"
	case ">=":
		modifier = "|gte"
	case "<":
		modifier = "|lt"
	case "<=":
		modifier = "|lte"
	}
	values := make([]any, 0, len(operands))
	kind := operands[0].Kind
	for _, operand := range operands {
		if operand.Kind != kind {
			return nil, fmt.Errorf("mixed KQL operand types")
		}
		switch operand.Kind {
		case kql.OperandString:
			if op == ">" || op == ">=" || op == "<" || op == "<=" {
				return nil, fmt.Errorf("string ordering is not a Sigma numeric comparison")
			}
			if op == "matches regex" {
				if err := portableRegex(operand.Value); err != nil {
					return nil, err
				}
				values = append(values, operand.Value)
			} else {
				values = append(values, escapeSigmaLiteral(operand.Value))
			}
		case kql.OperandNumber:
			if op != "=" && op != ">" && op != ">=" && op != "<" && op != "<=" {
				return nil, fmt.Errorf("numeric operand with string operator")
			}
			if !decimalOperand.MatchString(operand.Value) || len(operand.Value) > 128 {
				return nil, fmt.Errorf("unsupported numeric operand %q", operand.Value)
			}
			tag := "!!int"
			if strings.ContainsAny(operand.Value, ".eE") {
				tag = "!!float"
			}
			values = append(values, &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: operand.Value})
		case kql.OperandBool:
			if op != "=" {
				return nil, fmt.Errorf("boolean operand with non-equality operator")
			}
			value, err := strconv.ParseBool(operand.Value)
			if err != nil {
				return nil, err
			}
			values = append(values, value)
		default:
			return nil, fmt.Errorf("unsupported KQL operand kind %q", operand.Kind)
		}
	}
	if kind == kql.OperandString && cased && op != "matches regex" {
		key += "|cased"
	}
	key += modifier
	value := values[0]
	if len(values) > 1 {
		value = values
	}
	return map[string]any{key: value}, nil
}
func escapeSigmaLiteral(s string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`).Replace(s)
}

func sigmaResultToKQL(r *sigma.ParseResult) (string, error) {
	if r == nil || len(r.Errors) > 0 || len(r.Conditions) == 0 {
		return "", fmt.Errorf("invalid or empty Sigma predicates")
	}
	if len(r.Commands) > 0 || len(r.GroupByFields) > 0 || r.Timeframe != "" {
		return "", fmt.Errorf("sigma stream predicates unsupported")
	}
	var render func(*sigma.Expression) (string, error)
	render = func(e *sigma.Expression) (string, error) {
		if e == nil {
			return "", fmt.Errorf("missing Sigma Boolean expression")
		}
		switch e.Kind {
		case sigma.ExpressionCondition:
			if e.Condition == nil {
				return "", fmt.Errorf("missing Sigma leaf")
			}
			return checkedSigmaCondition(*e.Condition)
		case sigma.ExpressionNot:
			if len(e.Children) != 1 {
				return "", fmt.Errorf("invalid NOT")
			}
			p, err := render(e.Children[0])
			return "not(" + p + ")", err
		case sigma.ExpressionAnd, sigma.ExpressionOr:
			if len(e.Children) == 0 {
				return "", fmt.Errorf("empty Sigma group")
			}
			parts := []string{}
			for _, child := range e.Children {
				p, err := render(child)
				if err != nil {
					return "", err
				}
				parts = append(parts, p)
			}
			return "(" + strings.Join(parts, " "+string(e.Kind)+" ") + ")", nil
		default:
			return "", fmt.Errorf("unsupported Sigma expression %q", e.Kind)
		}
	}
	body, err := render(r.Expression)
	if err != nil {
		return "", err
	}
	return "SecurityEvent | where " + body, nil
}

func checkedSigmaCondition(c sigma.Condition) (string, error) {
	if strings.Contains(c.Field, ".") {
		return "", fmt.Errorf("unsupported ambiguous dotted field %q: property/column provenance unavailable", c.Field)
	}
	if c.Field == "" || c.BinaryValue != nil || c.NullTest || c.ValueReference != "" || c.RequiresExpansion || c.DatePart != "" {
		return "", fmt.Errorf("unsupported Sigma typed, keyword, reference, or pipeline operand")
	}
	field := kqlIdentifier(c.Field)
	var body string
	if c.WildcardValue != nil {
		allLiteral := true
		var literal strings.Builder
		for _, token := range c.WildcardValue.Tokens {
			if token.Kind != "literal" {
				allLiteral = false
				break
			}
			literal.WriteString(token.Value)
		}
		if allLiteral {
			c.WildcardValue = nil
			c.Operator = "="
			c.Value = literal.String()
			return checkedSigmaCondition(c)
		}
		if len(c.Alternatives) > 0 {
			return "", fmt.Errorf("wildcard alternatives lack per-value tokens")
		}
		pattern, err := wildcardKustoRegex(c.WildcardValue, c.CaseSensitive)
		if err != nil {
			return "", err
		}
		body = field + " matches regex " + strconv.Quote(pattern)
	} else {
		values := conditionValues(c.Value, c.Alternatives)
		op := c.Operator
		switch op {
		case "=":
			if c.NumberText != "" {
				return sigmaTypedComparison(c, field, c.NumberText)
			}
			if c.BoolValue != "" {
				return sigmaTypedComparison(c, field, c.BoolValue)
			}
			op = "=~"
			if c.CaseSensitive {
				op = "=="
			}
		case "contains", "startswith", "endswith":
			if c.CaseSensitive {
				op += "_cs"
			}
		case ">", ">=", "<", "<=":
			if c.NumberText == "" {
				return "", fmt.Errorf("comparison lacks authoritative numeric operand")
			}
			return sigmaTypedComparison(c, field, c.NumberText)
		case "matches":
			for _, v := range values {
				if err := portableRegex(v); err != nil {
					return "", err
				}
			}
			flags := ""
			if !c.CaseSensitive {
				flags += "i"
			}
			if c.Multiline {
				flags += "m"
			}
			if c.DotAll {
				flags += "s"
			}
			op = "matches regex"
			if flags != "" {
				for i, v := range values {
					values[i] = "(?" + flags + ")" + v
				}
			}
		default:
			return "", fmt.Errorf("unsupported Sigma operator %q", c.Operator)
		}
		body = joinAlternativeExpressions(values, func(v string) string { return field + " " + op + " " + strconv.Quote(v) })
	}
	if c.Negated {
		body = "not(" + body + ")"
	}
	return body, nil
}
func sigmaTypedComparison(c sigma.Condition, field, value string) (string, error) {
	if len(c.Alternatives) > 0 {
		return "", fmt.Errorf("typed alternatives unsupported")
	}
	if c.BoolValue != "" {
		if value != "true" && value != "false" {
			return "", fmt.Errorf("invalid Boolean")
		}
	} else if !decimalOperand.MatchString(value) || len(value) > 128 {
		return "", fmt.Errorf("unsupported numeric operand")
	}
	op := c.Operator
	if op == "=" {
		op = "=="
	}
	body := field + " " + op + " " + value
	if c.Negated {
		body = "not(" + body + ")"
	}
	return body, nil
}
func kqlIdentifier(field string) string { return "[" + strconv.Quote(field) + "]" }
func wildcardKustoRegex(w *sigma.WildcardOperand, cased bool) (string, error) {
	var b strings.Builder
	b.WriteString("(?s)")
	if !cased {
		b.WriteString("(?i)")
	}
	b.WriteString(`\A`)
	for _, t := range w.Tokens {
		switch t.Kind {
		case "literal":
			b.WriteString(regexp.QuoteMeta(t.Value))
		case "star":
			if t.Value != "" {
				return "", fmt.Errorf("invalid star token")
			}
			b.WriteString(".*")
		case "any":
			if t.Value != "" {
				return "", fmt.Errorf("invalid any token")
			}
			b.WriteByte('.')
		default:
			return "", fmt.Errorf("unknown wildcard token %q", t.Kind)
		}
	}
	b.WriteString(`\z`)
	return b.String(), nil
}

// Restrict authored PCRE to a conservative shared subset. In particular PCRE $
// accepts a final newline, and shorthand classes have different Unicode defaults.
func portableRegex(pattern string) error {
	escaped, inClass := false, false
	for _, r := range pattern {
		if escaped {
			if !strings.ContainsRune(`\.*+?()|[]{}^$-`, r) {
				return fmt.Errorf("unsupported PCRE escape \\%c", r)
			}
			escaped = false
			continue
		}
		if r == '\\' {
			escaped = true
			continue
		}
		if r == '$' && !inClass {
			return fmt.Errorf("PCRE end anchor has different target semantics")
		}
		switch r {
		case '[':
			if inClass {
				return fmt.Errorf("nested regex character classes unsupported")
			}
			inClass = true
		case ']':
			inClass = false
		}
	}
	if escaped {
		return fmt.Errorf("trailing regex escape")
	}
	if strings.Contains(pattern, "(?") || strings.Contains(pattern, "&&") || strings.Contains(pattern, "--") || strings.Contains(pattern, "~~") {
		return fmt.Errorf("extended PCRE/target syntax unsupported")
	}
	if _, err := syntax.Parse(pattern, syntax.Perl); err != nil {
		return fmt.Errorf("unsupported regex: %w", err)
	}
	return nil
}

func normalizedKQL(c kql.Condition) normCondition {
	op, cased, err := checkedKQLOperator(c)
	if err != nil {
		return normCondition{Field: c.Field, Op: "unsupported:" + err.Error()}
	}
	value := c.Value
	kind := "unknown"
	if c.RHS != nil {
		kind = string(c.RHS.Kind)
		value = c.RHS.Value
	}
	if kind == "number" {
		value = canonicalNumber(value)
	}
	negated := c.Negated
	if strings.HasPrefix(c.Operator, "!") {
		negated = !negated
	}
	if c.Operator == "!=" {
		negated = !c.Negated
	}
	return normCondition{Field: c.Field, Op: fmt.Sprintf("%s/%s/%t", op, kind, cased), Value: value, Negated: negated}
}
func normalizeKQLConditions(conditions []kql.Condition) []normCondition {
	out := []normCondition{}
	for _, c := range conditions {
		if c.RHS != nil && c.RHS.Kind == kql.OperandList {
			for _, item := range c.RHS.Items {
				copy := c
				copy.RHS = &item
				out = append(out, normalizedKQL(copy))
			}
		} else {
			out = append(out, normalizedKQL(c))
		}
	}
	return dedupeNorm(out)
}
func normalizeExpected(conditions []expectedCondition) []normCondition {
	out := []normCondition{}
	for _, c := range conditions {
		for _, value := range conditionValues(c.Value, c.Alternatives) {
			kind := kql.OperandString
			if isNumeric(value) {
				kind = kql.OperandNumber
			} else if value == "true" || value == "false" {
				kind = kql.OperandBool
			}
			parsed := kql.Condition{Field: c.Field, Operator: c.Operator, Negated: c.Negated, Value: value, RHS: &kql.Operand{Kind: kind, Value: value}}
			out = append(out, normalizedKQL(parsed))
		}
	}
	return dedupeNorm(out)
}

func normalizeSigmaConditions(conditions []sigma.Condition) []normCondition {
	out := []normCondition{}
	for _, c := range conditions {
		rendered, err := checkedSigmaCondition(c)
		if err != nil {
			out = append(out, normCondition{Field: c.Field, Op: "unsupported:" + err.Error()})
			continue
		}
		r := kql.ExtractConditions("T | where " + rendered)
		out = append(out, normalizeKQLConditions(r.Conditions)...)
	}
	return dedupeNorm(out)
}
func canonicalNumber(s string) string {
	if len(s) > 128 {
		return s
	}
	if pos := strings.IndexAny(s, "eE"); pos >= 0 {
		exp, err := strconv.Atoi(s[pos+1:])
		if err != nil || exp < -1024 || exp > 1024 {
			return s
		}
	}
	if n, ok := new(big.Rat).SetString(s); ok {
		return n.RatString()
	}
	return s
}

func effectiveKQLNegation(c kql.Condition) bool {
	return c.Negated != strings.HasPrefix(c.Operator, "!")
}
