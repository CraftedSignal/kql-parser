package kql

import "testing"

// Restoring protected bytes must preserve authenticated sub-intervals; claiming
// different bytes as exact must fail rather than creating operand ownership.
func TestSearchRestorationExactSource(t *testing.T) {
	b := newTestParseBudget(t)
	q := `search in (U) Key has_any(IDs)`
	s := newKQLMappedSource(q, b)
	rec := &kqlSourceRecorder{Source: s}
	protected, p := protectSearchClausesWithSource(q, b, rec)
	p.restore(protected, b, rec)
	owners := &kqlSourceOwners{source: rec.Source}
	span, ok := owners.authoredOrigin(kqlByteSpan{14, 17}, b)
	if !ok || span != (kqlByteSpan{14, 17}) {
		t.Fatalf("restored source lost exact interval: %v %v", span, ok)
	}
}
func TestSearchExactSourceRejectsFabrication(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		origin     kqlByteSpan
	}{
		{"mismatched text", "where!", kqlByteSpan{0, 6}},
		{"wrong origin", "search", kqlByteSpan{1, 7}},
		{"split UTF8", "x", kqlByteSpan{9, 10}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newTestParseBudget(t)
			s := newKQLMappedSource(`search "α"`, b)
			defer func() {
				if recover() == nil {
					t.Fatal("fabricated exact bytes accepted")
				}
			}()
			applyKQLSourceEdits(s, []kqlSourceEdit{{Start: 0, End: 6, Parts: []kqlSourcePart{{Text: tc.text, Origin: tc.origin, OccurrenceID: 0, Exact: true}}}}, b)
		})
	}
}
