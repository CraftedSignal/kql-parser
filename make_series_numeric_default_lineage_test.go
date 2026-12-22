package kql

import (
	"slices"
	"testing"
)

// Frozen root-authored facts precede product edits. Catch token-arm widening,
// partial inventories, wrong actual owners, and derived physical-row hints.
// This oracle checks source lineage through eight public APIs and typed JSON;
// it does not evaluate defaults, numeric types/ranges, arrays or backend rows.
type numericDefaultSeriesCase struct {
	name, query, source string
	outputs             []makeSeriesExpectedOutput
	inputs, sources     []string
	project, foreign    bool
}

func numericDefaultSeriesCases() []numericDefaultSeriesCase {
	return []numericDefaultSeriesCase{
		{"core/integer/count/step", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=1 on Ts step 1h | project Series | where Series == 1", "make-series Series=count() default=1 on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "count()"}, {"Ts", "Ts"}}, []string{"Ts"}, []string{}, true, false},
		{"core/integer/count/from", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=1 on Ts from StartTime step 1h | project Series | where Series == 1", "make-series Series=count() default=1 on Ts from StartTime step 1h", []makeSeriesExpectedOutput{{"Series", "count()"}, {"Ts", "Ts"}}, []string{"Ts"}, []string{}, true, false},
		{"core/integer/count/to", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=1 on Ts to EndTime step 1h | project Series | where Series == 1", "make-series Series=count() default=1 on Ts to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "count()"}, {"Ts", "Ts"}}, []string{"Ts"}, []string{}, true, false},
		{"core/integer/count/both", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=1 on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=count() default=1 on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "count()"}, {"Ts", "Ts"}}, []string{"Ts"}, []string{}, true, false},
		{"core/integer/count/range", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=1 on Ts in range(StartTime,EndTime,1h) | project Series | where Series == 1", "make-series Series=count() default=1 on Ts in range(StartTime,EndTime,1h)", []makeSeriesExpectedOutput{{"Series", "count()"}, {"Ts", "Ts"}}, []string{"Ts"}, []string{}, true, false},
		{"core/integer/direct/step", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=1 on Ts step 1h | project Series | where Series == 1", "make-series Series=sum(V) default=1 on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/integer/direct/from", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=1 on Ts from StartTime step 1h | project Series | where Series == 1", "make-series Series=sum(V) default=1 on Ts from StartTime step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/integer/direct/to", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=1 on Ts to EndTime step 1h | project Series | where Series == 1", "make-series Series=sum(V) default=1 on Ts to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/integer/direct/both", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=1 on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=sum(V) default=1 on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/integer/direct/range", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=1 on Ts in range(StartTime,EndTime,1h) | project Series | where Series == 1", "make-series Series=sum(V) default=1 on Ts in range(StartTime,EndTime,1h)", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/integer/conditional/step", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=1 on Ts step 1h | project Series | where Series == 1", "make-series Series=sumif(V,Flag) default=1 on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, []string{"V", "Flag", "Ts"}, []string{}, true, false},
		{"core/integer/conditional/from", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=1 on Ts from StartTime step 1h | project Series | where Series == 1", "make-series Series=sumif(V,Flag) default=1 on Ts from StartTime step 1h", []makeSeriesExpectedOutput{{"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, []string{"V", "Flag", "Ts"}, []string{}, true, false},
		{"core/integer/conditional/to", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=1 on Ts to EndTime step 1h | project Series | where Series == 1", "make-series Series=sumif(V,Flag) default=1 on Ts to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, []string{"V", "Flag", "Ts"}, []string{}, true, false},
		{"core/integer/conditional/both", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=1 on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=sumif(V,Flag) default=1 on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, []string{"V", "Flag", "Ts"}, []string{}, true, false},
		{"core/integer/conditional/range", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=1 on Ts in range(StartTime,EndTime,1h) | project Series | where Series == 1", "make-series Series=sumif(V,Flag) default=1 on Ts in range(StartTime,EndTime,1h)", []makeSeriesExpectedOutput{{"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, []string{"V", "Flag", "Ts"}, []string{}, true, false},
		{"core/integer/arithmetic/step", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V+2) default=1 on Ts step 1h | project Series | where Series == 1", "make-series Series=sum(V+2) default=1 on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V+2)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/integer/arithmetic/from", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V+2) default=1 on Ts from StartTime step 1h | project Series | where Series == 1", "make-series Series=sum(V+2) default=1 on Ts from StartTime step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V+2)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/integer/arithmetic/to", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V+2) default=1 on Ts to EndTime step 1h | project Series | where Series == 1", "make-series Series=sum(V+2) default=1 on Ts to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V+2)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/integer/arithmetic/both", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V+2) default=1 on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=sum(V+2) default=1 on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V+2)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/integer/arithmetic/range", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V+2) default=1 on Ts in range(StartTime,EndTime,1h) | project Series | where Series == 1", "make-series Series=sum(V+2) default=1 on Ts in range(StartTime,EndTime,1h)", []makeSeriesExpectedOutput{{"Series", "sum(V+2)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/long-upper/count/step", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=1L on Ts step 1h | project Series | where Series == 1", "make-series Series=count() default=1L on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "count()"}, {"Ts", "Ts"}}, []string{"Ts"}, []string{}, true, false},
		{"core/long-upper/count/from", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=1L on Ts from StartTime step 1h | project Series | where Series == 1", "make-series Series=count() default=1L on Ts from StartTime step 1h", []makeSeriesExpectedOutput{{"Series", "count()"}, {"Ts", "Ts"}}, []string{"Ts"}, []string{}, true, false},
		{"core/long-upper/count/to", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=1L on Ts to EndTime step 1h | project Series | where Series == 1", "make-series Series=count() default=1L on Ts to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "count()"}, {"Ts", "Ts"}}, []string{"Ts"}, []string{}, true, false},
		{"core/long-upper/count/both", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=1L on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=count() default=1L on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "count()"}, {"Ts", "Ts"}}, []string{"Ts"}, []string{}, true, false},
		{"core/long-upper/count/range", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=1L on Ts in range(StartTime,EndTime,1h) | project Series | where Series == 1", "make-series Series=count() default=1L on Ts in range(StartTime,EndTime,1h)", []makeSeriesExpectedOutput{{"Series", "count()"}, {"Ts", "Ts"}}, []string{"Ts"}, []string{}, true, false},
		{"core/long-upper/direct/step", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=1L on Ts step 1h | project Series | where Series == 1", "make-series Series=sum(V) default=1L on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/long-upper/direct/from", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=1L on Ts from StartTime step 1h | project Series | where Series == 1", "make-series Series=sum(V) default=1L on Ts from StartTime step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/long-upper/direct/to", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=1L on Ts to EndTime step 1h | project Series | where Series == 1", "make-series Series=sum(V) default=1L on Ts to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/long-upper/direct/both", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=1L on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=sum(V) default=1L on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/long-upper/direct/range", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=1L on Ts in range(StartTime,EndTime,1h) | project Series | where Series == 1", "make-series Series=sum(V) default=1L on Ts in range(StartTime,EndTime,1h)", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/long-upper/conditional/step", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=1L on Ts step 1h | project Series | where Series == 1", "make-series Series=sumif(V,Flag) default=1L on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, []string{"V", "Flag", "Ts"}, []string{}, true, false},
		{"core/long-upper/conditional/from", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=1L on Ts from StartTime step 1h | project Series | where Series == 1", "make-series Series=sumif(V,Flag) default=1L on Ts from StartTime step 1h", []makeSeriesExpectedOutput{{"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, []string{"V", "Flag", "Ts"}, []string{}, true, false},
		{"core/long-upper/conditional/to", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=1L on Ts to EndTime step 1h | project Series | where Series == 1", "make-series Series=sumif(V,Flag) default=1L on Ts to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, []string{"V", "Flag", "Ts"}, []string{}, true, false},
		{"core/long-upper/conditional/both", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=1L on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=sumif(V,Flag) default=1L on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, []string{"V", "Flag", "Ts"}, []string{}, true, false},
		{"core/long-upper/conditional/range", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=1L on Ts in range(StartTime,EndTime,1h) | project Series | where Series == 1", "make-series Series=sumif(V,Flag) default=1L on Ts in range(StartTime,EndTime,1h)", []makeSeriesExpectedOutput{{"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, []string{"V", "Flag", "Ts"}, []string{}, true, false},
		{"core/long-upper/arithmetic/step", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V+2) default=1L on Ts step 1h | project Series | where Series == 1", "make-series Series=sum(V+2) default=1L on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V+2)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/long-upper/arithmetic/from", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V+2) default=1L on Ts from StartTime step 1h | project Series | where Series == 1", "make-series Series=sum(V+2) default=1L on Ts from StartTime step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V+2)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/long-upper/arithmetic/to", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V+2) default=1L on Ts to EndTime step 1h | project Series | where Series == 1", "make-series Series=sum(V+2) default=1L on Ts to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V+2)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/long-upper/arithmetic/both", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V+2) default=1L on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=sum(V+2) default=1L on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V+2)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/long-upper/arithmetic/range", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V+2) default=1L on Ts in range(StartTime,EndTime,1h) | project Series | where Series == 1", "make-series Series=sum(V+2) default=1L on Ts in range(StartTime,EndTime,1h)", []makeSeriesExpectedOutput{{"Series", "sum(V+2)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/real-fraction/count/step", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=1.0 on Ts step 1h | project Series | where Series == 1", "make-series Series=count() default=1.0 on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "count()"}, {"Ts", "Ts"}}, []string{"Ts"}, []string{}, true, false},
		{"core/real-fraction/count/from", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=1.0 on Ts from StartTime step 1h | project Series | where Series == 1", "make-series Series=count() default=1.0 on Ts from StartTime step 1h", []makeSeriesExpectedOutput{{"Series", "count()"}, {"Ts", "Ts"}}, []string{"Ts"}, []string{}, true, false},
		{"core/real-fraction/count/to", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=1.0 on Ts to EndTime step 1h | project Series | where Series == 1", "make-series Series=count() default=1.0 on Ts to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "count()"}, {"Ts", "Ts"}}, []string{"Ts"}, []string{}, true, false},
		{"core/real-fraction/count/both", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=1.0 on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=count() default=1.0 on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "count()"}, {"Ts", "Ts"}}, []string{"Ts"}, []string{}, true, false},
		{"core/real-fraction/count/range", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=1.0 on Ts in range(StartTime,EndTime,1h) | project Series | where Series == 1", "make-series Series=count() default=1.0 on Ts in range(StartTime,EndTime,1h)", []makeSeriesExpectedOutput{{"Series", "count()"}, {"Ts", "Ts"}}, []string{"Ts"}, []string{}, true, false},
		{"core/real-fraction/direct/step", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=1.0 on Ts step 1h | project Series | where Series == 1", "make-series Series=sum(V) default=1.0 on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/real-fraction/direct/from", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=1.0 on Ts from StartTime step 1h | project Series | where Series == 1", "make-series Series=sum(V) default=1.0 on Ts from StartTime step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/real-fraction/direct/to", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=1.0 on Ts to EndTime step 1h | project Series | where Series == 1", "make-series Series=sum(V) default=1.0 on Ts to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/real-fraction/direct/both", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=1.0 on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=sum(V) default=1.0 on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/real-fraction/direct/range", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=1.0 on Ts in range(StartTime,EndTime,1h) | project Series | where Series == 1", "make-series Series=sum(V) default=1.0 on Ts in range(StartTime,EndTime,1h)", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/real-fraction/conditional/step", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=1.0 on Ts step 1h | project Series | where Series == 1", "make-series Series=sumif(V,Flag) default=1.0 on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, []string{"V", "Flag", "Ts"}, []string{}, true, false},
		{"core/real-fraction/conditional/from", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=1.0 on Ts from StartTime step 1h | project Series | where Series == 1", "make-series Series=sumif(V,Flag) default=1.0 on Ts from StartTime step 1h", []makeSeriesExpectedOutput{{"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, []string{"V", "Flag", "Ts"}, []string{}, true, false},
		{"core/real-fraction/conditional/to", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=1.0 on Ts to EndTime step 1h | project Series | where Series == 1", "make-series Series=sumif(V,Flag) default=1.0 on Ts to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, []string{"V", "Flag", "Ts"}, []string{}, true, false},
		{"core/real-fraction/conditional/both", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=1.0 on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=sumif(V,Flag) default=1.0 on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, []string{"V", "Flag", "Ts"}, []string{}, true, false},
		{"core/real-fraction/conditional/range", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=1.0 on Ts in range(StartTime,EndTime,1h) | project Series | where Series == 1", "make-series Series=sumif(V,Flag) default=1.0 on Ts in range(StartTime,EndTime,1h)", []makeSeriesExpectedOutput{{"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, []string{"V", "Flag", "Ts"}, []string{}, true, false},
		{"core/real-fraction/arithmetic/step", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V+2) default=1.0 on Ts step 1h | project Series | where Series == 1", "make-series Series=sum(V+2) default=1.0 on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V+2)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/real-fraction/arithmetic/from", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V+2) default=1.0 on Ts from StartTime step 1h | project Series | where Series == 1", "make-series Series=sum(V+2) default=1.0 on Ts from StartTime step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V+2)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/real-fraction/arithmetic/to", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V+2) default=1.0 on Ts to EndTime step 1h | project Series | where Series == 1", "make-series Series=sum(V+2) default=1.0 on Ts to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V+2)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/real-fraction/arithmetic/both", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V+2) default=1.0 on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=sum(V+2) default=1.0 on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V+2)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/real-fraction/arithmetic/range", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V+2) default=1.0 on Ts in range(StartTime,EndTime,1h) | project Series | where Series == 1", "make-series Series=sum(V+2) default=1.0 on Ts in range(StartTime,EndTime,1h)", []makeSeriesExpectedOutput{{"Series", "sum(V+2)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/hex-lower/count/step", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=0x10 on Ts step 1h | project Series | where Series == 1", "make-series Series=count() default=0x10 on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "count()"}, {"Ts", "Ts"}}, []string{"Ts"}, []string{}, true, false},
		{"core/hex-lower/count/from", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=0x10 on Ts from StartTime step 1h | project Series | where Series == 1", "make-series Series=count() default=0x10 on Ts from StartTime step 1h", []makeSeriesExpectedOutput{{"Series", "count()"}, {"Ts", "Ts"}}, []string{"Ts"}, []string{}, true, false},
		{"core/hex-lower/count/to", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=0x10 on Ts to EndTime step 1h | project Series | where Series == 1", "make-series Series=count() default=0x10 on Ts to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "count()"}, {"Ts", "Ts"}}, []string{"Ts"}, []string{}, true, false},
		{"core/hex-lower/count/both", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=0x10 on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=count() default=0x10 on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "count()"}, {"Ts", "Ts"}}, []string{"Ts"}, []string{}, true, false},
		{"core/hex-lower/count/range", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=0x10 on Ts in range(StartTime,EndTime,1h) | project Series | where Series == 1", "make-series Series=count() default=0x10 on Ts in range(StartTime,EndTime,1h)", []makeSeriesExpectedOutput{{"Series", "count()"}, {"Ts", "Ts"}}, []string{"Ts"}, []string{}, true, false},
		{"core/hex-lower/direct/step", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=0x10 on Ts step 1h | project Series | where Series == 1", "make-series Series=sum(V) default=0x10 on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/hex-lower/direct/from", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=0x10 on Ts from StartTime step 1h | project Series | where Series == 1", "make-series Series=sum(V) default=0x10 on Ts from StartTime step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/hex-lower/direct/to", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=0x10 on Ts to EndTime step 1h | project Series | where Series == 1", "make-series Series=sum(V) default=0x10 on Ts to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/hex-lower/direct/both", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=0x10 on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=sum(V) default=0x10 on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/hex-lower/direct/range", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=0x10 on Ts in range(StartTime,EndTime,1h) | project Series | where Series == 1", "make-series Series=sum(V) default=0x10 on Ts in range(StartTime,EndTime,1h)", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/hex-lower/conditional/step", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=0x10 on Ts step 1h | project Series | where Series == 1", "make-series Series=sumif(V,Flag) default=0x10 on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, []string{"V", "Flag", "Ts"}, []string{}, true, false},
		{"core/hex-lower/conditional/from", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=0x10 on Ts from StartTime step 1h | project Series | where Series == 1", "make-series Series=sumif(V,Flag) default=0x10 on Ts from StartTime step 1h", []makeSeriesExpectedOutput{{"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, []string{"V", "Flag", "Ts"}, []string{}, true, false},
		{"core/hex-lower/conditional/to", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=0x10 on Ts to EndTime step 1h | project Series | where Series == 1", "make-series Series=sumif(V,Flag) default=0x10 on Ts to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, []string{"V", "Flag", "Ts"}, []string{}, true, false},
		{"core/hex-lower/conditional/both", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=0x10 on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=sumif(V,Flag) default=0x10 on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, []string{"V", "Flag", "Ts"}, []string{}, true, false},
		{"core/hex-lower/conditional/range", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=0x10 on Ts in range(StartTime,EndTime,1h) | project Series | where Series == 1", "make-series Series=sumif(V,Flag) default=0x10 on Ts in range(StartTime,EndTime,1h)", []makeSeriesExpectedOutput{{"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, []string{"V", "Flag", "Ts"}, []string{}, true, false},
		{"core/hex-lower/arithmetic/step", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V+2) default=0x10 on Ts step 1h | project Series | where Series == 1", "make-series Series=sum(V+2) default=0x10 on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V+2)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/hex-lower/arithmetic/from", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V+2) default=0x10 on Ts from StartTime step 1h | project Series | where Series == 1", "make-series Series=sum(V+2) default=0x10 on Ts from StartTime step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V+2)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/hex-lower/arithmetic/to", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V+2) default=0x10 on Ts to EndTime step 1h | project Series | where Series == 1", "make-series Series=sum(V+2) default=0x10 on Ts to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V+2)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/hex-lower/arithmetic/both", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V+2) default=0x10 on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=sum(V+2) default=0x10 on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V+2)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"core/hex-lower/arithmetic/range", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V+2) default=0x10 on Ts in range(StartTime,EndTime,1h) | project Series | where Series == 1", "make-series Series=sum(V+2) default=0x10 on Ts in range(StartTime,EndTime,1h)", []makeSeriesExpectedOutput{{"Series", "sum(V+2)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"lexical/zero", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=0 on Ts step 1h | project Series | where Series == 1", "make-series Series=sum(V) default=0 on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"lexical/leading-zero", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=00 on Ts step 1h | project Series | where Series == 1", "make-series Series=sum(V) default=00 on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"lexical/long-lower", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=1l on Ts step 1h | project Series | where Series == 1", "make-series Series=sum(V) default=1l on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"lexical/real-zero", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=0.0 on Ts step 1h | project Series | where Series == 1", "make-series Series=sum(V) default=0.0 on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"lexical/exponent", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=1e2 on Ts step 1h | project Series | where Series == 1", "make-series Series=sum(V) default=1e2 on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"lexical/positive-exponent", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=1e+2 on Ts step 1h | project Series | where Series == 1", "make-series Series=sum(V) default=1e+2 on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"lexical/negative-exponent", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=1e-2 on Ts step 1h | project Series | where Series == 1", "make-series Series=sum(V) default=1e-2 on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"lexical/leading-dot", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=.5 on Ts step 1h | project Series | where Series == 1", "make-series Series=sum(V) default=.5 on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"lexical/leading-dot-exponent", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=.5e-2 on Ts step 1h | project Series | where Series == 1", "make-series Series=sum(V) default=.5e-2 on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"lexical/hex-upper", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=0Xf on Ts step 1h | project Series | where Series == 1", "make-series Series=sum(V) default=0Xf on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"callee/min", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=min(V) default=1 on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=min(V) default=1 on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "min(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"callee/max", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=max(V) default=1L on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=max(V) default=1L on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "max(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"callee/avg", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=avg(V) default=1.0 on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=avg(V) default=1.0 on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "avg(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"callee/dcount", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=dcount(V) default=0x10 on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=dcount(V) default=0x10 on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "dcount(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"callee/stdev", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=stdev(V) default=1 on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=stdev(V) default=1 on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "stdev(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"callee/variance", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=variance(V) default=1L on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=variance(V) default=1L on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "variance(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"callee/variancep", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=variancep(V) default=1.0 on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=variancep(V) default=1.0 on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "variancep(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"callee/countif", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=countif(Flag) default=0x10 on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=countif(Flag) default=0x10 on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "countif(Flag)"}, {"Ts", "Ts"}}, []string{"Flag", "Ts"}, []string{}, true, false},
		{"callee/avgif", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=avgif(V,Flag) default=1 on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=avgif(V,Flag) default=1 on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "avgif(V,Flag)"}, {"Ts", "Ts"}}, []string{"V", "Flag", "Ts"}, []string{}, true, false},
		{"callee/minif", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=minif(V,Flag) default=1L on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=minif(V,Flag) default=1L on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "minif(V,Flag)"}, {"Ts", "Ts"}}, []string{"V", "Flag", "Ts"}, []string{}, true, false},
		{"callee/maxif", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=maxif(V,Flag) default=1.0 on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=maxif(V,Flag) default=1.0 on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "maxif(V,Flag)"}, {"Ts", "Ts"}}, []string{"V", "Flag", "Ts"}, []string{}, true, false},
		{"callee/dcountif", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=dcountif(V,Flag) default=0x10 on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=dcountif(V,Flag) default=0x10 on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "dcountif(V,Flag)"}, {"Ts", "Ts"}}, []string{"V", "Flag", "Ts"}, []string{}, true, false},
		{"callee/varianceif", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=varianceif(V,Flag) default=1 on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=varianceif(V,Flag) default=1 on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "varianceif(V,Flag)"}, {"Ts", "Ts"}}, []string{"V", "Flag", "Ts"}, []string{}, true, false},
		{"callee/variancepif", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=variancepif(V,Flag) default=1L on Ts from StartTime to EndTime step 1h | project Series | where Series == 1", "make-series Series=variancepif(V,Flag) default=1L on Ts from StartTime to EndTime step 1h", []makeSeriesExpectedOutput{{"Series", "variancepif(V,Flag)"}, {"Ts", "Ts"}}, []string{"V", "Flag", "Ts"}, []string{}, true, false},
		{"group/G", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=1.0 on Ts step 1h by G | project Series | where Series == 1", "make-series Series=sum(V) default=1.0 on Ts step 1h by G", []makeSeriesExpectedOutput{{"G", "G"}, {"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts", "G"}, []string{}, true, false},
		{"group/GroupName", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=1.0 on Ts step 1h by GroupName=G | project Series | where Series == 1", "make-series Series=sum(V) default=1.0 on Ts step 1h by GroupName=G", []makeSeriesExpectedOutput{{"GroupName", "G"}, {"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts", "G"}, []string{}, true, false},
		{"trivia/block", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default/* d */=/* n */1.0 on Ts step 1h | project Series | where Series == 1", "make-series Series=sum(V) default/* d */=/* n */1.0 on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"trivia/newline", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default\n=\n1.0 on Ts step 1h | project Series | where Series == 1", "make-series Series=sum(V) default\n=\n1.0 on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
		{"foreign/actual", "let F=(X:(Ts:datetime,V:real)){X | make-series Series=sum(V) default=1.0 on Ts step 1h}; F((datatable(Ts:datetime,V:real)[])) | project Series | where Series == 1", "make-series Series=sum(V) default=1.0 on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, true},
		{"minimal/primary", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=1.0 on Ts step 1h | project Series | where Series == 1", "make-series Series=sum(V) default=1.0 on Ts step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"V", "Ts"}, []string{}, true, false},
	}
}

func numericDefaultHistoricalCases() []numericDefaultSeriesCase {
	return []numericDefaultSeriesCase{
		{"default-one", "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=1 on T in range(StartTime,EndTime,10m) by Host", "make-series Series=sum(Value) default=1 on T in range(StartTime,EndTime,10m) by Host", []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "sum(Value)"}, {"T", "T"}}, []string{"T", "Value", "Host"}, []string{"Events"}, false, false},
		{"default-real", "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0.0 on T in range(StartTime,EndTime,10m) by Host", "make-series Series=sum(Value) default=0.0 on T in range(StartTime,EndTime,10m) by Host", []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "sum(Value)"}, {"T", "T"}}, []string{"T", "Value", "Host"}, []string{"Events"}, false, false},
		{"root-nonzero_default", "let StartTime=ago(6h); let EndTime=now(); T | make-series total=sum(bytes) default=1 on ts step 1h", "make-series total=sum(bytes) default=1 on ts step 1h", []makeSeriesExpectedOutput{{"total", "sum(bytes)"}, {"ts", "ts"}}, []string{"ts", "bytes"}, []string{"T"}, false, false},
		{"role-8", "T | make-series Total=sum(V+1) default=1 on Ts step 1h", "make-series Total=sum(V+1) default=1 on Ts step 1h", []makeSeriesExpectedOutput{{"Total", "sum(V+1)"}, {"Ts", "Ts"}}, []string{"Ts", "V"}, []string{"T"}, false, false},
		{"unchanged/default", "datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=1 on Ts from datetime(2024-01-01) step 1h", "make-series Series=sum(V) default=1 on Ts from datetime(2024-01-01) step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, []string{"Ts", "V"}, []string{}, false, false},
	}
}

func numericDefaultGeneratedInput(t *testing.T, flow *QueryDataflow, scopeID string, fields []string) {
	t.Helper()
	var source *DataflowStage
	for i := range flow.Stages {
		s := &flow.Stages[i]
		if s.OutputScopeID == scopeID {
			source = s
		}
	}
	if source == nil || source.Command != "datatable" || source.Effect != "generate" || len(source.Inputs) != 0 {
		t.Fatal("series input lost its actual generated constructor owner")
	}
	for _, field := range fields {
		found := false
		for _, b := range flow.Bindings {
			if b.StageID == source.ID && b.Field == field && b.Kind == "generated" && b.InputScopeID == "" {
				found = true
			}
		}
		if !found {
			t.Fatalf("genuine input %q missing from actual generated owner", field)
		}
	}
}

func numericDefaultSeriesCheck(t *testing.T, tc numericDefaultSeriesCase) {
	t.Helper()
	countifSeriesEach(t, tc.query, func(t *testing.T, o extremaObservation, value any) {
		if !slices.Equal(o.sources, tc.sources) {
			t.Fatalf("physical inventory: got %v want %v", o.sources, tc.sources)
		}
		owner := o.root
		if tc.foreign {
			if o.body == nil {
				t.Fatal("missing owning function body")
			}
			owner = *o.body
		}
		stage := extremaRepresented(t, owner, tc.source, tc.outputs, false)
		if tc.foreign {
			r := legacyParseResult(t, value)
			if r.BindingGraph == nil || len(r.BindingGraph.Invocations) != 1 {
				t.Fatal("lost invocation owner")
			}
			inv := r.BindingGraph.Invocations[0]
			if len(inv.Arguments) != 1 || inv.Arguments[0].Name != "X" || inv.Arguments[0].Input == nil || inv.Arguments[0].Query == nil || inv.Arguments[0].Query.Dataflow == nil {
				t.Fatal("lost formal X and generated actual link")
			}
			arg := inv.Arguments[0]
			found := false
			for _, scope := range owner.flow.Scopes {
				if scope.ID == stage.Inputs[0].ScopeID && scope.Mode == "parameter" && scope.Target != nil && *scope.Target == *arg.Input {
					found = true
					for _, field := range tc.inputs {
						declared := false
						for _, column := range scope.ParameterFields {
							if column.Name == field {
								declared = true
							}
						}
						if !declared {
							t.Fatalf("formal X lost actual row field %q", field)
						}
					}
				}
			}
			if !found || arg.Input.QueryPath != "/binding_graph/invocations/0/arguments/0/query" || arg.Input.ScopeID != arg.Query.Dataflow.OutputScopeID {
				t.Fatal("formal and actual ownership coordinates changed")
			}
			numericDefaultGeneratedInput(t, arg.Query.Dataflow, arg.Input.ScopeID, tc.inputs)
			if len(owner.conditions) != 0 {
				t.Fatal("caller filter leaked into body")
			}
		} else if len(tc.sources) == 0 {
			numericDefaultGeneratedInput(t, owner.flow, stage.Inputs[0].ScopeID, tc.inputs)
		} else {
			found := false
			for _, scope := range owner.flow.Scopes {
				if scope.ID == stage.Inputs[0].ScopeID && scope.Mode == "input" && scope.Source == tc.sources[0] && scope.Pipeline == stage.Pipeline {
					found = true
				}
			}
			if !found {
				t.Fatal("series lost its actual symbolic upstream owner")
			}
		}
		if !tc.project {
			if !rangeSeriesNoFilters(value, o.root.conditions) {
				t.Fatal("historical source acquired a filter")
			}
			if owner.flow.OutputScopeID != stage.OutputScopeID {
				t.Fatal("historical source acquired downstream output")
			}
			return
		}
		var project *DataflowStage
		for i := range o.root.flow.Stages {
			s := &o.root.flow.Stages[i]
			if s.Source == "project Series" {
				project = s
			}
		}
		if project == nil || project.Effect != "project" || len(project.Inputs) != 1 || len(project.BindingIDs) != 1 {
			t.Fatal("lost caller project owner")
		}
		if tc.foreign {
			found := false
			for _, scope := range o.root.flow.Scopes {
				if scope.ID == project.Inputs[0].ScopeID && scope.Target != nil && scope.Target.QueryPath == "/binding_graph/invocations/0/body" && scope.Target.ScopeID == stage.OutputScopeID {
					found = true
				}
			}
			if !found {
				t.Fatal("caller project lost foreign body output link")
			}
		} else if project.Inputs[0].ScopeID != stage.OutputScopeID {
			t.Fatal("project bypassed derived series scope")
		}
		found := false
		for _, b := range o.root.flow.Bindings {
			if b.ID == project.BindingIDs[0] && b.StageID == project.ID && b.Kind == "passthrough" && b.Field == "Series" && b.Expression == "Series" && b.InputScopeID == project.Inputs[0].ScopeID {
				found = true
			}
		}
		if !found || len(o.root.conditions) != 1 {
			t.Fatal("lost project binding or sole caller equality")
		}
		c := o.root.conditions[0]
		if c.Field != "Series" || c.Operator != "==" || c.Value != "1" || !c.IsComputed || c.SourceField != "" || c.RHS == nil || c.RHS.Kind != OperandNumber || c.RHS.Source != "1" || c.RHS.Value != "1" || c.FieldBinding == nil || c.FieldBinding.Kind != "binding" || c.FieldBinding.BindingQueryPath != "" || c.FieldBinding.BindingID != project.BindingIDs[0] || c.FieldBinding.ScopeID != project.OutputScopeID || c.InputScopeID != project.OutputScopeID {
			t.Fatalf("caller equality lost typed RHS, project owner or empty physical hint: %+v", c)
		}
		filters := 0
		for _, s := range o.root.flow.Stages {
			if s.Command == "where" {
				filters++
				if s.ID != c.StageID || s.Source != "where Series == 1" || len(s.Inputs) != 1 || s.Inputs[0].ScopeID != project.OutputScopeID {
					t.Fatal("caller equality read outside project output")
				}
			}
		}
		if filters != 1 {
			t.Fatal("default introduced filter stages")
		}
	})
}

// Only complete query equality can promote immutable historical rows.
func numericDefaultSeriesCheckPromotion(t *testing.T, query string) bool {
	t.Helper()
	for _, tc := range numericDefaultHistoricalCases() {
		if tc.query == query {
			numericDefaultSeriesCheck(t, tc)
			return true
		}
	}
	return false
}

func TestMakeSeriesNumericDefaultPublicAndJSON(t *testing.T) {
	cases := numericDefaultSeriesCases()
	if len(cases) != 110 {
		t.Fatal("frozen numeric default fixture loss")
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { numericDefaultSeriesCheck(t, tc) })
	}
}

func TestMakeSeriesNumericDefaultHistoricalAndJSON(t *testing.T) {
	cases := numericDefaultHistoricalCases()
	if len(cases) != 5 {
		t.Fatal("frozen historical promotion loss")
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { numericDefaultSeriesCheck(t, tc) })
	}
}

func TestMakeSeriesNumericDefaultExcludedAndJSON(t *testing.T) {
	cases := []struct{ name, query string }{
		{"unary-plus", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=+1 on Ts step 1h | project Series | where Series == 1"},
		{"unary-minus", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=-1 on Ts step 1h | project Series | where Series == 1"},
		{"signed-zero", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=-0 on Ts step 1h | project Series | where Series == 1"},
		{"parenthesized", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=(1) on Ts step 1h | project Series | where Series == 1"},
		{"binary", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=1-1 on Ts step 1h | project Series | where Series == 1"},
		{"call", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=abs(1) on Ts step 1h | project Series | where Series == 1"},
		{"typed-number", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=long(1) on Ts step 1h | project Series | where Series == 1"},
		{"typed-null", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=double(null) on Ts step 1h | project Series | where Series == 1"},
		{"name", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=Zero on Ts step 1h | project Series | where Series == 1"},
		{"quoted-name", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=[\"Zero\"] on Ts step 1h | project Series | where Series == 1"},
		{"string", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=\"1\" on Ts step 1h | project Series | where Series == 1"},
		{"boolean", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=true on Ts step 1h | project Series | where Series == 1"},
		{"null", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=null on Ts step 1h | project Series | where Series == 1"},
		{"duration", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=1h on Ts step 1h | project Series | where Series == 1"},
		{"decimal-spelling-minute", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=1.25m on Ts step 1h | project Series | where Series == 1"},
		{"decimal-spelling-month", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=1M on Ts step 1h | project Series | where Series == 1"},
		{"member", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=Obj.Value on Ts step 1h | project Series | where Series == 1"},
		{"index", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=Obj[0] on Ts step 1h | project Series | where Series == 1"},
		{"incomplete-real", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=1. on Ts step 1h | project Series | where Series == 1"},
		{"two-atoms", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=1 2 on Ts step 1h | project Series | where Series == 1"},
		{"guard/missing-metric", "datatable(Ts:datetime)[] | make-series Series=sum(V) default=1.0 on Ts step 1h"},
		{"guard/missing-axis", "datatable(V:real)[] | make-series Series=sum(V) default=1.0 on Ts step 1h"},
		{"guard/opaque-input", "T | invoke f() | make-series Series=sum(V) default=1.0 on Ts step 1h"},
		{"guard/callee-shadow", "let sum=1; datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=1.0 on Ts step 1h"},
		{"clause/duplicate", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default=1.0 default=2 on Ts step 1h"},
		{"clause/missing-atom", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default= on Ts step 1h"},
		{"clause/missing-assign", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) default 1.0 on Ts step 1h"},
		{"clause/reverse", "datatable(Ts:datetime,V:real)[] | make-series Series=sum(V) on Ts default=1.0 step 1h"},
	}
	if len(cases) != 28 {
		t.Fatal("frozen numeric default exclusion loss")
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			countifSeriesEach(t, tc.query, func(t *testing.T, o extremaObservation, _ any) { extremaUnsupported(t, o, false) })
		})
	}
}
