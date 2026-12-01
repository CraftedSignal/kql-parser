package kql

import (
	"strconv"
	"strings"
)

// dottedQuotedSource reads a complete dotted source selector containing at
// least one bracket-quoted component. It does not interpret field access.
func dottedQuotedSource(text string, budget *parseBudget) (int, bool) {
	at, ok := letHeaderTrivia(text, 0, budget)
	if !ok {
		return 0, false
	}
	parts, hasQuoted, end := 0, false, 0
	for {
		if at >= len(text) {
			return 0, false
		}
		if text[at] == '[' {
			next, _, valid := columnNameSpan(text, at, budget)
			if !valid {
				// Preserve malformed string names for the shared validator;
				// a bare [expression] is a different Kusto construct.
				literal := at + 1
				if literal >= len(text) || !isStringLiteralStart(text, literal) {
					return 0, false
				}
				literalEnd := stringLiteralEnd(text, literal)
				if literalEnd <= literal || literalEnd >= len(text) || text[literalEnd] != ']' {
					return 0, false
				}
				next = literalEnd + 1
			} else {
				_, valid = decodedColumnName(text[at:next], budget)
				if !valid {
					return 0, false
				}
			}
			hasQuoted = true
			at = next
		} else {
			if !isIdentStart(text[at]) {
				return 0, false
			}
			for at < len(text) && isIdentChar(text[at]) {
				budget.step()
				at++
			}
		}
		parts++
		end = at
		if parts > 3 {
			return 0, false
		}
		at, ok = letHeaderTrivia(text, at, budget)
		if !ok {
			return 0, false
		}
		if at >= len(text) || text[at] != '.' {
			break
		}
		at, ok = letHeaderTrivia(text, at+1, budget)
		if !ok {
			return 0, false
		}
	}
	if parts < 2 || !hasQuoted {
		return 0, false
	}
	if at < len(text) && !strings.ContainsRune("|,;)", rune(text[at])) && !hasKeywordPrefix(strings.ToLower(text[at:]), "on") {
		return 0, false
	}
	return end, true
}

// Keep authored table paths intact through field-access normalization. The
// existing source-position scanner establishes ownership before shielding, so
// identical bracket expressions in filters are not changed.
func (p *typedProtection) shieldDottedSources(query string, budget *parseBudget, recorder *kqlSourceRecorder, inventory *kqlSelectorPreflight) string {
	if inventory != nil && !inventory.dottedSourcePossible {
		budget.step()
		return query
	}
	if !strings.Contains(query, "[") || !strings.Contains(query, ".") {
		return query
	}
	scan := authoredDataSourcePatterns(query, budget)
	var out strings.Builder
	var edits []kqlSourceEdit
	last := 0
	for _, span := range scan.spans {
		budget.step()
		if span.Start < last || span.End > len(query) {
			continue
		}
		source := query[span.Start:span.End]
		if end, ok := dottedQuotedSource(source, budget); !ok || end != len(source) {
			continue
		}
		marker := p.prefix + "shield_" + strconv.Itoa(p.next) + "__"
		p.next++
		budget.reserveOutput(1)
		budget.reserveMetadataStrings(0, marker, source)
		p.shields[marker] = source
		if recorder != nil && recorder.Source.Text == query {
			recorder.Source.Protected[marker] = kqlPiecesInRange(recorder.Source, span.Start, span.End, budget)
			owner := kqlOccurrenceAt(recorder.Source, span.Start, budget)
			origin := originOfEdit(recorder.Source, kqlSourceEdit{Start: span.Start, End: span.End}, budget)
			edits = append(edits, kqlSourceEdit{Start: span.Start, End: span.End, Parts: []kqlSourcePart{{Text: marker, Origin: origin, OccurrenceID: owner}}})
		}
		out.WriteString(query[last:span.Start])
		out.WriteString(marker)
		last = span.End
	}
	if last == 0 {
		return query
	}
	out.WriteString(query[last:])
	result := out.String()
	if len(edits) > 0 {
		*recorder.Source = *applyKQLSourceEdits(recorder.Source, edits, budget)
		if recorder.Source.Text != result {
			sourceAbort("dotted source shield edit mismatch")
		}
	}
	return result
}
