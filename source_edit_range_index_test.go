package kql

import (
	"context"
	"strings"
	"testing"
)

func TestKQLSourceEditsRangeIndexScales(t *testing.T) {
	for _, n := range []int{500, 1000} {
		text := strings.Repeat("αb", n)
		src := &kqlMappedSource{Original: text, Text: text, SelectedOwnerID: -1}
		edits := make([]kqlSourceEdit, 0, n)
		for i := 0; i < n; i++ {
			at := i * len("αb")
			src.Pieces = append(src.Pieces, kqlSourcePiece{Text: "αb", Origin: kqlByteSpan{at, at + len("αb")}, OccurrenceID: -1, Exact: true})
			edits = append(edits, kqlSourceEdit{Start: at, End: at + len("α")})
		}
		limits := defaultParseLimits()
		limits.maxWork = 30 * n
		budget := &parseBudget{ctx: context.Background(), limits: limits}
		got := applyKQLSourceEdits(src, edits, budget)
		if got.Text != strings.Repeat("b", n) || len(got.Pieces) != n {
			t.Fatalf("n=%d text/pieces mismatch", n)
		}
		for i, p := range got.Pieces {
			want := kqlByteSpan{i*3 + 2, i*3 + 3}
			if !p.Exact || p.Origin != want {
				t.Fatalf("piece %d=%+v want origin %+v", i, p, want)
			}
		}
	}
}

func TestKQLSourceEditsIndexedRangesPreserveOrigins(t *testing.T) {
	text := "αβγδ"
	src := &kqlMappedSource{Original: text, Text: text, SelectedOwnerID: -1, Pieces: []kqlSourcePiece{
		{Text: "α", Origin: kqlByteSpan{0, 2}, OccurrenceID: -1, Exact: true},
		{Text: "βγ", Origin: kqlByteSpan{2, 6}, OccurrenceID: -1, Exact: true},
		{Text: "δ", Origin: kqlByteSpan{6, 8}, OccurrenceID: -1, Exact: true},
	}}
	for _, tc := range []struct {
		name, want string
		edits      []kqlSourceEdit
		origins    []kqlByteSpan
	}{
		{"reordered partial copies", "αγβδ", []kqlSourceEdit{{Start: 2, End: 6, Parts: []kqlSourcePart{{Copy: &kqlByteSpan{4, 6}}, {Copy: &kqlByteSpan{2, 4}}}}}, []kqlByteSpan{{0, 2}, {4, 6}, {2, 4}, {6, 8}}},
		{"copy across pieces", "βγδ", []kqlSourceEdit{{Start: 0, End: 8, Parts: []kqlSourcePart{{Copy: &kqlByteSpan{2, 8}}}}}, []kqlByteSpan{{2, 8}}},
		{"adjacent deletion and empty insertion", "αδ", []kqlSourceEdit{{Start: 2, End: 2}, {Start: 2, End: 4}, {Start: 4, End: 6}}, []kqlByteSpan{{0, 2}, {6, 8}}},
		{"delete all", "", []kqlSourceEdit{{Start: 0, End: 8}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			budget := &parseBudget{ctx: context.Background(), limits: defaultParseLimits()}
			got := applyKQLSourceEdits(src, tc.edits, budget)
			if got.Text != tc.want || len(got.Pieces) != len(tc.origins) {
				t.Fatalf("got=%+v want text=%q origins=%v", got, tc.want, tc.origins)
			}
			for i, p := range got.Pieces {
				if !p.Exact || p.Origin != tc.origins[i] {
					t.Fatalf("piece %d=%+v", i, p)
				}
			}
		})
	}
	for _, canceled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		if canceled {
			cancel()
		}
		defer cancel()
		limits := defaultParseLimits()
		limits.maxWork = 1
		budget := &parseBudget{ctx: ctx, limits: limits}
		reason := reservationAbort(func() { applyKQLSourceEdits(src, []kqlSourceEdit{{Start: 2, End: 4}}, budget) })
		if reason == "" {
			t.Fatalf("canceled=%v: limits ignored", canceled)
		}
	}
}
