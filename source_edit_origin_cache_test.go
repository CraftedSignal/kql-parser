package kql

import (
	"context"
	"strings"
	"testing"
)

func TestKQLSourceEditOriginsAcrossNestedPieces(t *testing.T) {
	query := `T | join (U | where A==1 | where B==2) on K | where C==3`
	for _, kind := range []string{"exact boundary", "multiple pieces", "insertion boundary"} {
		t.Run(kind, func(t *testing.T) {
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			src := newKQLMappedSource(query, budget)
			var join, a, b, outer kqlSourceOccurrence
			for _, o := range src.Occurrences {
				if o.Kind != "stage" {
					continue
				}
				switch query[o.Span.Start:o.Span.End] {
				case `where A==1`:
					a = o
				case `where B==2`:
					b = o
				case `where C==3`:
					outer = o
				default:
					if o.Command == "join" {
						join = o
					}
				}
			}
			if a.ID == 0 || b.ID == 0 || outer.ID == 0 || join.ID == 0 || len(src.Pieces) < 3 {
				t.Fatalf("fixture inventory: %+v", src.Occurrences)
			}
			edit := kqlSourceEdit{Start: a.Span.Start, End: a.Span.End, Rewrite: "synthetic-rewrite", Parts: []kqlSourcePart{{Text: "take 1", Origin: a.Span, OccurrenceID: a.ID}}}
			wantRewritten := map[int]bool{join.ID: true, a.ID: true}
			wantOrigin := a.Span
			switch kind {
			case "multiple pieces":
				edit.End = b.Span.End
				edit.Parts[0].Origin = kqlByteSpan{a.Span.Start, b.Span.End}
				edit.Parts[0].OccurrenceID = join.ID
				wantOrigin = edit.Parts[0].Origin
				wantRewritten[b.ID] = true
			case "insertion boundary":
				edit.Start = a.Span.End
				edit.End = a.Span.End
				edit.Parts[0].Origin = kqlByteSpan{a.Span.End, a.Span.End}
				wantOrigin = kqlByteSpan{}
			}
			if got := originOfEdit(src, edit, budget); got != wantOrigin {
				t.Fatalf("pre-edit origin=%+v want=%+v", got, wantOrigin)
			}
			result := applyKQLSourceEdits(src, []kqlSourceEdit{edit}, budget)
			want := query[:edit.Start] + "take 1" + query[edit.End:]
			if result.Text != want || result.Original != query {
				t.Fatalf("source text changed incorrectly: %q", result.Text)
			}
			for _, o := range result.Occurrences {
				if o.Span != src.Occurrences[o.ID].Span || o.ParentID != src.Occurrences[o.ID].ParentID || o.OwnerID != src.Occurrences[o.ID].OwnerID {
					t.Fatalf("authored owner mutated: %+v", o)
				}
				if (o.Rewrite == "synthetic-rewrite") != wantRewritten[o.ID] {
					t.Fatalf("rewrite escaped/intersected wrong owner: %+v", o)
				}
			}
			// Rewriting changes mapped text, never the input's occurrence inventory.
			for _, o := range src.Occurrences {
				if o.Rewrite != "" {
					t.Fatal("source occurrence aliasing")
				}
			}
			if got := originOfEdit(result, kqlSourceEdit{Start: edit.Start, End: edit.Start + len("take 1")}, budget); got != edit.Parts[0].Origin {
				t.Fatalf("generated piece origin lost: %+v", got)
			}
		})
	}
}

func TestKQLSourceEditOverlappingNestedSpansStillFailClosed(t *testing.T) {
	query := `T | join (U | where A==1 | where B==2) on K`
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	src := newKQLMappedSource(query, budget)
	start, end := strings.Index(query, "where A"), strings.Index(query, ") on")
	defer func() {
		failure := recover()
		if failure == nil || !strings.Contains(parseFailure(failure).Error(), "overlapping source edits") {
			t.Fatalf("overlap not rejected: %v", failure)
		}
	}()
	applyKQLSourceEdits(src, []kqlSourceEdit{{Start: start, End: end}, {Start: strings.Index(query, "where B"), End: end}}, budget)
}
