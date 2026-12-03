package kql

import (
	"context"
	"reflect"
	"testing"
)

func TestSetStatementsAreNotDataSources(t *testing.T) {
	tests := []struct {
		query string
		want  []string
	}{
		{`set querytrace=false; T | where X == 1`, []string{"T"}},
		{`set querytrace; T`, []string{"T"}},
		{`set where=true; T`, []string{"T"}},
		{`set 123=true; T`, []string{"T"}},
		{`set true=true; T`, []string{"T"}},
		{`SeT /* option */ querytrace = false; U; set querytrace=true; T`, []string{"U", "T"}},
		{`let q = T; set querytrace=false; q`, []string{"T"}},
		{`SET`, []string{"SET"}},
		{`['set']`, []string{"set"}},
		{`['SET']`, []string{"SET"}},
		{`['where']`, []string{"where"}},
		{`['123']`, []string{"123"}},
	}
	for _, test := range tests {
		t.Run(test.query, func(t *testing.T) {
			query, want := test.query, test.want
			for name, got := range map[string][]string{
				"extract":         ExtractConditions(query).DataSources,
				"extract context": ExtractConditionsContext(context.Background(), query).DataSources,
				"analyze":         AnalyzeQuery(query).DataSources,
				"analyze context": AnalyzeQueryContext(context.Background(), query).DataSources,
			} {
				if !reflect.DeepEqual(got, want) {
					t.Errorf("%s sources = %q, want %q", name, got, want)
				}
			}
		})
	}

	for _, run := range []struct {
		name string
		got  *ParseBatchResult
	}{
		{"batch", ParseBatch(`set querytrace=false; T | where X == 1`)},
		{"context batch", ParseBatchContext(context.Background(), `set querytrace=false; T | where X == 1`)},
	} {
		if len(run.got.Errors) != 0 || len(run.got.Results) != 1 || !reflect.DeepEqual(run.got.Results[0].Result.DataSources, []string{"T"}) {
			t.Errorf("%s result = %+v, want one query result with T as its source", run.name, run.got)
		}
	}

	if got := ExtractConditions(`U; set querytrace=false; T`).DataSources; !reflect.DeepEqual(got, []string{"U", "T"}) {
		t.Errorf("source order = %q, want [U T]", got)
	}
	if errs := ValidateBatch(`set querytrace=false; T | where X == 1`); len(errs) != 0 {
		t.Errorf("batch validation errors = %q", errs)
	}
	for _, option := range []string{
		"where", "project", "extend", "summarize", "sort", "top", "take", "join",
		"union", "lookup", "count", "distinct", "search", "parse", "evaluate",
		"render", "let", "set", "as", "by", "on", "with", "of", "default", "step",
		"range", "print", "asc", "desc", "inner", "outer", "left", "right", "true",
		"false", "string", "int", "long", "bool", "datetime", "timespan", "dynamic",
		"real", "double", "decimal", "guid", "kind", "from", "to", "123",
	} {
		if !isKQLSetStatement("set "+option+"=true", nil) {
			t.Errorf("parser-accepted set option %q was not recognized structurally", option)
		}
	}
	for _, malformed := range []string{"set where T", "set 123 T", "set notruncation T"} {
		if isKQLSetStatement(malformed, nil) {
			t.Errorf("malformed set statement %q was accepted after parser recovery", malformed)
		}
	}
}
