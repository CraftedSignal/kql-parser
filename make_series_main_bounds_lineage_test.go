package kql

import (
	"context"
	"fmt"
	"testing"
)

// Frozen independent expectations before product: lost authored source, output
// order, actual ownership, atomic withholding, or derived predicate identity
// must fail. Bounds are source shape only, including typed-null datetime tokens.
const mainBoundsSeriesSeed = "datatable(Ts:datetime, V:real)[] | make-series Series=sum(V) on Ts from datetime(2024-01-01) to datetime(2024-01-02) step 1h | project Series | where Series == 1"
const mainBoundsSeriesSeedSource = "make-series Series=sum(V) on Ts from datetime(2024-01-01) to datetime(2024-01-02) step 1h"

type mainBoundsSeriesCase struct {
	name, query, source, projectedField, projectSource string
	outputs                                            []makeSeriesExpectedOutput
	foreign, grouped                                   bool
}

func mainBoundsSeriesCases() []mainBoundsSeriesCase {
	return []mainBoundsSeriesCase{
		{name: "matrix/zero/none/none", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=0 on Ts step 1h by GroupAlias=G | project Series", source: "make-series Series=count() default=0 on Ts step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "count()"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/zero/none/name", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=0 on Ts to EndTime step 1h by GroupAlias=G | project Series", source: "make-series Series=count() default=0 on Ts to EndTime step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "count()"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/zero/none/datetime", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=0 on Ts to datetime(2024-01-02) step 1h by GroupAlias=G | project Series", source: "make-series Series=count() default=0 on Ts to datetime(2024-01-02) step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "count()"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/zero/name/none", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=0 on Ts from StartTime step 1h by GroupAlias=G | project Series", source: "make-series Series=count() default=0 on Ts from StartTime step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "count()"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/zero/name/name", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=0 on Ts from StartTime to EndTime step 1h by GroupAlias=G | project Series", source: "make-series Series=count() default=0 on Ts from StartTime to EndTime step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "count()"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/zero/name/datetime", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=0 on Ts from StartTime to datetime(2024-01-02) step 1h by GroupAlias=G | project Series", source: "make-series Series=count() default=0 on Ts from StartTime to datetime(2024-01-02) step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "count()"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/zero/datetime/none", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=0 on Ts from datetime(2024-01-01) step 1h by GroupAlias=G | project Series", source: "make-series Series=count() default=0 on Ts from datetime(2024-01-01) step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "count()"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/zero/datetime/name", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=0 on Ts from datetime(2024-01-01) to EndTime step 1h by GroupAlias=G | project Series", source: "make-series Series=count() default=0 on Ts from datetime(2024-01-01) to EndTime step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "count()"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/zero/datetime/datetime", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=count() default=0 on Ts from datetime(2024-01-01) to datetime(2024-01-02) step 1h by GroupAlias=G | project Series", source: "make-series Series=count() default=0 on Ts from datetime(2024-01-01) to datetime(2024-01-02) step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "count()"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/one/none/none", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=0 on Ts step 1h by GroupAlias=G | project Series", source: "make-series Series=sum(V) default=0 on Ts step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sum(V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/one/none/name", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=0 on Ts to EndTime step 1h by GroupAlias=G | project Series", source: "make-series Series=sum(V) default=0 on Ts to EndTime step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sum(V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/one/none/datetime", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=0 on Ts to datetime(2024-01-02) step 1h by GroupAlias=G | project Series", source: "make-series Series=sum(V) default=0 on Ts to datetime(2024-01-02) step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sum(V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/one/name/none", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=0 on Ts from StartTime step 1h by GroupAlias=G | project Series", source: "make-series Series=sum(V) default=0 on Ts from StartTime step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sum(V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/one/name/name", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=0 on Ts from StartTime to EndTime step 1h by GroupAlias=G | project Series", source: "make-series Series=sum(V) default=0 on Ts from StartTime to EndTime step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sum(V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/one/name/datetime", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=0 on Ts from StartTime to datetime(2024-01-02) step 1h by GroupAlias=G | project Series", source: "make-series Series=sum(V) default=0 on Ts from StartTime to datetime(2024-01-02) step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sum(V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/one/datetime/none", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=0 on Ts from datetime(2024-01-01) step 1h by GroupAlias=G | project Series", source: "make-series Series=sum(V) default=0 on Ts from datetime(2024-01-01) step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sum(V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/one/datetime/name", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=0 on Ts from datetime(2024-01-01) to EndTime step 1h by GroupAlias=G | project Series", source: "make-series Series=sum(V) default=0 on Ts from datetime(2024-01-01) to EndTime step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sum(V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/one/datetime/datetime", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=0 on Ts from datetime(2024-01-01) to datetime(2024-01-02) step 1h by GroupAlias=G | project Series", source: "make-series Series=sum(V) default=0 on Ts from datetime(2024-01-01) to datetime(2024-01-02) step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sum(V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/two/none/none", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=0 on Ts step 1h by GroupAlias=G | project Series", source: "make-series Series=sumif(V,Flag) default=0 on Ts step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/two/none/name", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=0 on Ts to EndTime step 1h by GroupAlias=G | project Series", source: "make-series Series=sumif(V,Flag) default=0 on Ts to EndTime step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/two/none/datetime", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=0 on Ts to datetime(2024-01-02) step 1h by GroupAlias=G | project Series", source: "make-series Series=sumif(V,Flag) default=0 on Ts to datetime(2024-01-02) step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/two/name/none", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=0 on Ts from StartTime step 1h by GroupAlias=G | project Series", source: "make-series Series=sumif(V,Flag) default=0 on Ts from StartTime step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/two/name/name", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=0 on Ts from StartTime to EndTime step 1h by GroupAlias=G | project Series", source: "make-series Series=sumif(V,Flag) default=0 on Ts from StartTime to EndTime step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/two/name/datetime", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=0 on Ts from StartTime to datetime(2024-01-02) step 1h by GroupAlias=G | project Series", source: "make-series Series=sumif(V,Flag) default=0 on Ts from StartTime to datetime(2024-01-02) step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/two/datetime/none", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=0 on Ts from datetime(2024-01-01) step 1h by GroupAlias=G | project Series", source: "make-series Series=sumif(V,Flag) default=0 on Ts from datetime(2024-01-01) step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/two/datetime/name", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=0 on Ts from datetime(2024-01-01) to EndTime step 1h by GroupAlias=G | project Series", source: "make-series Series=sumif(V,Flag) default=0 on Ts from datetime(2024-01-01) to EndTime step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/two/datetime/datetime", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V,Flag) default=0 on Ts from datetime(2024-01-01) to datetime(2024-01-02) step 1h by GroupAlias=G | project Series", source: "make-series Series=sumif(V,Flag) default=0 on Ts from datetime(2024-01-01) to datetime(2024-01-02) step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sumif(V,Flag)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/arithmetic/none/none", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum((V+2)*V) default=0 on Ts step 1h by GroupAlias=G | project Series", source: "make-series Series=sum((V+2)*V) default=0 on Ts step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sum((V+2)*V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/arithmetic/none/name", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum((V+2)*V) default=0 on Ts to EndTime step 1h by GroupAlias=G | project Series", source: "make-series Series=sum((V+2)*V) default=0 on Ts to EndTime step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sum((V+2)*V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/arithmetic/none/datetime", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum((V+2)*V) default=0 on Ts to datetime(2024-01-02) step 1h by GroupAlias=G | project Series", source: "make-series Series=sum((V+2)*V) default=0 on Ts to datetime(2024-01-02) step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sum((V+2)*V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/arithmetic/name/none", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum((V+2)*V) default=0 on Ts from StartTime step 1h by GroupAlias=G | project Series", source: "make-series Series=sum((V+2)*V) default=0 on Ts from StartTime step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sum((V+2)*V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/arithmetic/name/name", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum((V+2)*V) default=0 on Ts from StartTime to EndTime step 1h by GroupAlias=G | project Series", source: "make-series Series=sum((V+2)*V) default=0 on Ts from StartTime to EndTime step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sum((V+2)*V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/arithmetic/name/datetime", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum((V+2)*V) default=0 on Ts from StartTime to datetime(2024-01-02) step 1h by GroupAlias=G | project Series", source: "make-series Series=sum((V+2)*V) default=0 on Ts from StartTime to datetime(2024-01-02) step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sum((V+2)*V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/arithmetic/datetime/none", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum((V+2)*V) default=0 on Ts from datetime(2024-01-01) step 1h by GroupAlias=G | project Series", source: "make-series Series=sum((V+2)*V) default=0 on Ts from datetime(2024-01-01) step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sum((V+2)*V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/arithmetic/datetime/name", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum((V+2)*V) default=0 on Ts from datetime(2024-01-01) to EndTime step 1h by GroupAlias=G | project Series", source: "make-series Series=sum((V+2)*V) default=0 on Ts from datetime(2024-01-01) to EndTime step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sum((V+2)*V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "matrix/arithmetic/datetime/datetime", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum((V+2)*V) default=0 on Ts from datetime(2024-01-01) to datetime(2024-01-02) step 1h by GroupAlias=G | project Series", source: "make-series Series=sum((V+2)*V) default=0 on Ts from datetime(2024-01-01) to datetime(2024-01-02) step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sum((V+2)*V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "family/min", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=min(V) on Ts from StartTime to datetime(2024-01-02) step 1h | project Series", source: "make-series Series=min(V) on Ts from StartTime to datetime(2024-01-02) step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "min(V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "family/max", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=max(V) on Ts from StartTime to datetime(2024-01-02) step 1h | project Series", source: "make-series Series=max(V) on Ts from StartTime to datetime(2024-01-02) step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "max(V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "family/avg", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=avg(V) on Ts from StartTime to datetime(2024-01-02) step 1h | project Series", source: "make-series Series=avg(V) on Ts from StartTime to datetime(2024-01-02) step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "avg(V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "family/dcount", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=dcount(V) on Ts from StartTime to datetime(2024-01-02) step 1h | project Series", source: "make-series Series=dcount(V) on Ts from StartTime to datetime(2024-01-02) step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "dcount(V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "family/stdev", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=stdev(V) on Ts from StartTime to datetime(2024-01-02) step 1h | project Series", source: "make-series Series=stdev(V) on Ts from StartTime to datetime(2024-01-02) step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "stdev(V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "family/variance", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=variance(V) on Ts from StartTime to datetime(2024-01-02) step 1h | project Series", source: "make-series Series=variance(V) on Ts from StartTime to datetime(2024-01-02) step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "variance(V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "family/variancep", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=variancep(V) on Ts from StartTime to datetime(2024-01-02) step 1h | project Series", source: "make-series Series=variancep(V) on Ts from StartTime to datetime(2024-01-02) step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "variancep(V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "family/countif", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=countif(Flag) on Ts from StartTime to datetime(2024-01-02) step 1h | project Series", source: "make-series Series=countif(Flag) on Ts from StartTime to datetime(2024-01-02) step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "countif(Flag)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "family/avgif", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=avgif(V,Flag) on Ts from StartTime to datetime(2024-01-02) step 1h | project Series", source: "make-series Series=avgif(V,Flag) on Ts from StartTime to datetime(2024-01-02) step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "avgif(V,Flag)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "family/minif", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=minif(V,Flag) on Ts from StartTime to datetime(2024-01-02) step 1h | project Series", source: "make-series Series=minif(V,Flag) on Ts from StartTime to datetime(2024-01-02) step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "minif(V,Flag)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "family/maxif", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=maxif(V,Flag) on Ts from StartTime to datetime(2024-01-02) step 1h | project Series", source: "make-series Series=maxif(V,Flag) on Ts from StartTime to datetime(2024-01-02) step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "maxif(V,Flag)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "family/dcountif", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=dcountif(V,Flag) on Ts from StartTime to datetime(2024-01-02) step 1h | project Series", source: "make-series Series=dcountif(V,Flag) on Ts from StartTime to datetime(2024-01-02) step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "dcountif(V,Flag)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "family/varianceif", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=varianceif(V,Flag) on Ts from StartTime to datetime(2024-01-02) step 1h | project Series", source: "make-series Series=varianceif(V,Flag) on Ts from StartTime to datetime(2024-01-02) step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "varianceif(V,Flag)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "family/variancepif", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=variancepif(V,Flag) on Ts from StartTime to datetime(2024-01-02) step 1h | project Series", source: "make-series Series=variancepif(V,Flag) on Ts from StartTime to datetime(2024-01-02) step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "variancepif(V,Flag)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "primary/direct-sum", query: "datatable(Ts:datetime, V:real)[] | make-series Series=sum(V) on Ts from datetime(2024-01-01) to datetime(2024-01-02) step 1h | project Series", source: "make-series Series=sum(V) on Ts from datetime(2024-01-01) to datetime(2024-01-02) step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "retained-source-v1/0", query: "datatable(Ts:datetime, Price:real, Units:real)[] | make-series Total=sum(Price * Units) on Ts from datetime(2024-01-01) to datetime(2024-01-02) step 1h | project Total", source: "make-series Total=sum(Price * Units) on Ts from datetime(2024-01-01) to datetime(2024-01-02) step 1h", outputs: []makeSeriesExpectedOutput{{"Total", "sum(Price * Units)"}, {"Ts", "Ts"}}, projectedField: "Total", projectSource: "project Total", foreign: false, grouped: false},
		{name: "retained-source-v1/1", query: "datatable(Ts:datetime, Price:real, Units:real)[] | make-series Total=sum(Price) on Ts from datetime(2024-01-01) to datetime(2024-01-02) step 1h | project Total", source: "make-series Total=sum(Price) on Ts from datetime(2024-01-01) to datetime(2024-01-02) step 1h", outputs: []makeSeriesExpectedOutput{{"Total", "sum(Price)"}, {"Ts", "Ts"}}, projectedField: "Total", projectSource: "project Total", foreign: false, grouped: false},
		{name: "ownership/typed-null-source-only", query: "datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from datetime( null ) to datetime( 2024-01-02 ) step 1h | project Series", source: "make-series Series=sum(V) on Ts from datetime( null ) to datetime( 2024-01-02 ) step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "ownership/datetime-trivia", query: "datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from datetime \n( 2024-01-01T10:30:45.125Z ) step 1h | project Series", source: "make-series Series=sum(V) on Ts from datetime \n( 2024-01-01T10:30:45.125Z ) step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "ownership/actual-projected-input", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | project Value=V, Time=Ts, Host=G | make-series Series=sum(Value) on Time from StartTime to EndTime step 1h by Host | project Series", source: "make-series Series=sum(Value) on Time from StartTime to EndTime step 1h by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "sum(Value)"}, {"Time", "Time"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
		{name: "ownership/symbolic-open-input", query: "T | make-series Series=sum(V) on Ts from StartTime to EndTime step 1h", source: "make-series Series=sum(V) on Ts from StartTime to EndTime step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, projectedField: "", projectSource: "", foreign: false, grouped: false},
		{name: "ownership/bound-name-overlap", query: "datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from V to Ts step 1h", source: "make-series Series=sum(V) on Ts from V to Ts step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, projectedField: "", projectSource: "", foreign: false, grouped: false},
		{name: "ownership/quoted-unicode-trivia", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable([\"Time Ω\"]:datetime,[\"Value Ω\"]:real,[\"Host Ω\"]:string)[] | make-series [\"Series Out\"]=sum( /* value */ [\"Value Ω\"]) default /* fill */ = 0 on [\"Time Ω\"] from /* start */ StartTime to datetime(2024-01-02) step 1h by [\"Group Ω\"]=[\"Host Ω\"] | project [\"Series Out\"]", source: "make-series [\"Series Out\"]=sum( /* value */ [\"Value Ω\"]) default /* fill */ = 0 on [\"Time Ω\"] from /* start */ StartTime to datetime(2024-01-02) step 1h by [\"Group Ω\"]=[\"Host Ω\"]", outputs: []makeSeriesExpectedOutput{{"Group Ω", "[\"Host Ω\"]"}, {"Series Out", "sum( /* value */ [\"Value Ω\"])"}, {"Time Ω", "[\"Time Ω\"]"}}, projectedField: "Series Out", projectSource: "project [\"Series Out\"]", foreign: false, grouped: false},
		{name: "ownership/foreign-body", query: "let F=(X:(Ts:datetime,V:real)){X | make-series Total=sum(V) on Ts from datetime(2024-01-01) to datetime(2024-01-02) step 1h}; F(datatable(Ts:datetime,V:real)[]) | where Total == 1", source: "make-series Total=sum(V) on Ts from datetime(2024-01-01) to datetime(2024-01-02) step 1h", outputs: []makeSeriesExpectedOutput{{"Total", "sum(V)"}, {"Ts", "Ts"}}, projectedField: "", projectSource: "", foreign: true, grouped: false},
		{name: "ownership/grouped-positive", query: "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); Events | make-series Series=sum(V) on Time from StartTime to EndTime step 10m by H | where (Series == 1 or H == \"a\") and Time == datetime(2026-01-01)", source: "make-series Series=sum(V) on Time from StartTime to EndTime step 10m by H", outputs: []makeSeriesExpectedOutput{{"H", "H"}, {"Series", "sum(V)"}, {"Time", "Time"}}, projectedField: "", projectSource: "", foreign: false, grouped: true},
		{name: "native/exact-source-oracle", query: "datatable(Ts:datetime, V:real)[] | make-series Series=sum(V) on Ts from datetime(2024-01-01) to datetime(2024-01-02) step 1h | project Series | where Series == 1", source: "make-series Series=sum(V) on Ts from datetime(2024-01-01) to datetime(2024-01-02) step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Ts", "Ts"}}, projectedField: "Series", projectSource: "project Series", foreign: false, grouped: false},
	}
}

func mainBoundsSeriesCheck(t *testing.T, tc mainBoundsSeriesCase) {
	t.Helper()
	if tc.grouped {
		rangeSeriesCheck(t, rangeSeriesCase{name: tc.name, query: tc.query, source: tc.source, outputs: tc.outputs, grouped: true})
		return
	}
	countifSeriesEach(t, tc.query, func(t *testing.T, o extremaObservation, value any) {
		owner := o.root
		if tc.foreign {
			if o.body == nil {
				t.Fatal("missing bounds callee owner")
			}
			owner = *o.body
		}
		stage := extremaRepresented(t, owner, tc.source, tc.outputs, false)
		prior := ""
		for _, s := range owner.flow.Stages {
			if s.ID == stage.ID {
				break
			}
			if s.Pipeline == stage.Pipeline {
				prior = s.OutputScopeID
			}
		}
		if prior != "" && stage.Inputs[0].ScopeID != prior {
			t.Fatal("bounds bypassed actual upstream")
		}
		if tc.foreign {
			extremaCheckDownstream(t, o, extremaDownstreamCase{tc.name, tc.query, tc.source, "Total", 0, tc.outputs, true})
			if o.root.conditions[0].Operator != "==" || o.root.conditions[0].Value != "1" {
				t.Fatal("foreign equality changed")
			}
			return
		}
		if tc.projectedField != "" {
			found := false
			for _, s := range owner.flow.Stages {
				if s.Source != tc.projectSource {
					continue
				}
				if s.Effect != "project" || len(s.Inputs) != 1 || s.Inputs[0].ScopeID != stage.OutputScopeID || len(s.BindingIDs) != 1 {
					t.Fatal("project owner changed")
				}
				for _, b := range owner.flow.Bindings {
					if b.ID == s.BindingIDs[0] {
						found = b.Field == tc.projectedField && b.Kind == "passthrough" && b.InputScopeID == stage.OutputScopeID
					}
				}
			}
			if !found {
				t.Fatal("lost projected derived output")
			}
		}
		if tc.query == mainBoundsSeriesSeed {
			if err := mainBoundsSeriesSeedError(owner); err != nil {
				t.Fatal(err)
			}
		} else if !rangeSeriesNoFilters(value, owner.conditions) {
			t.Fatal("bound became filter or Boolean root")
		}
	})
}

func TestMakeSeriesMainBoundsPublicAndJSON(t *testing.T) {
	cases := mainBoundsSeriesCases()
	if len(cases) != 62 {
		t.Fatal("independent positive fixture loss")
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { mainBoundsSeriesCheck(t, tc) })
	}
}

// Exact query dispatch, never a syntax/prefix-based promotion.
func mainBoundsSeriesCheckPromotion(t *testing.T, query string) bool {
	t.Helper()
	var tc mainBoundsSeriesCase
	switch query {
	case "T | make-series Series=sum(V) on TS from datetime(2026-01-01) step 1h by GroupAlias=G":
		tc = mainBoundsSeriesCase{query: query, source: "make-series Series=sum(V) on TS from datetime(2026-01-01) step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sum(V)"}, {"TS", "TS"}}}
	case "T | make-series Series=sum(V) on TS to datetime(2026-01-02) step 1h by GroupAlias=G":
		tc = mainBoundsSeriesCase{query: query, source: "make-series Series=sum(V) on TS to datetime(2026-01-02) step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sum(V)"}, {"TS", "TS"}}}
	case "T | make-series Series=count() on TS from datetime(2026-01-01) step 1h by GroupAlias=G":
		tc = mainBoundsSeriesCase{query: query, source: "make-series Series=count() on TS from datetime(2026-01-01) step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "count()"}, {"TS", "TS"}}}
	case "T | make-series Series=count() on TS to datetime(2026-01-02) step 1h by GroupAlias=G":
		tc = mainBoundsSeriesCase{query: query, source: "make-series Series=count() on TS to datetime(2026-01-02) step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "count()"}, {"TS", "TS"}}}
	case "Events | make-series Hits=countif(Flag) on T from datetime(2026-01-01) to datetime(2026-01-02) step 1h":
		tc = mainBoundsSeriesCase{query: query, source: "make-series Hits=countif(Flag) on T from datetime(2026-01-01) to datetime(2026-01-02) step 1h", outputs: []makeSeriesExpectedOutput{{"Hits", "countif(Flag)"}, {"T", "T"}}}
	case "Events | make-series Series=sumif(Value,Flag) on T from datetime(2026-01-01) to datetime(2026-01-02) step 1h":
		tc = mainBoundsSeriesCase{query: query, source: "make-series Series=sumif(Value,Flag) on T from datetime(2026-01-01) to datetime(2026-01-02) step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "sumif(Value,Flag)"}, {"T", "T"}}}
	case "Events | make-series Series=dcountif(Value,Flag) on T from datetime(2026-01-01) to datetime(2026-01-02) step 1h":
		tc = mainBoundsSeriesCase{query: query, source: "make-series Series=dcountif(Value,Flag) on T from datetime(2026-01-01) to datetime(2026-01-02) step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "dcountif(Value,Flag)"}, {"T", "T"}}}
	case "Events | make-series Series=varianceif(Value,Flag) on T from datetime(2026-01-01) to datetime(2026-01-02) step 1h":
		tc = mainBoundsSeriesCase{query: query, source: "make-series Series=varianceif(Value,Flag) on T from datetime(2026-01-01) to datetime(2026-01-02) step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "varianceif(Value,Flag)"}, {"T", "T"}}}
	case "Events | make-series Series=variancepif(Value,Flag) on T from datetime(2026-01-01) to datetime(2026-01-02) step 1h":
		tc = mainBoundsSeriesCase{query: query, source: "make-series Series=variancepif(Value,Flag) on T from datetime(2026-01-01) to datetime(2026-01-02) step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "variancepif(Value,Flag)"}, {"T", "T"}}}
	case "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T from StartTime to EndTime step 10m by Host":
		tc = mainBoundsSeriesCase{query: query, source: "make-series Series=sum(Value) default=0 on T from StartTime to EndTime step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "sum(Value)"}, {"T", "T"}}}
	case "T | make-series Total=sum(V+1) on Ts from datetime(2024-01-01) step 1h":
		tc = mainBoundsSeriesCase{query: query, source: "make-series Total=sum(V+1) on Ts from datetime(2024-01-01) step 1h", outputs: []makeSeriesExpectedOutput{{"Total", "sum(V+1)"}, {"Ts", "Ts"}}}
	default:
		return false
	}
	mainBoundsSeriesCheck(t, tc)
	return true
}

func TestMakeSeriesMainBoundsExcludedAndJSON(t *testing.T) {
	cases := []struct{ name, query string }{
		{"atom/0", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from 1 step 1h"},
		{"atom/1", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from 1L step 1h"},
		{"atom/2", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from 1.25 step 1h"},
		{"atom/3", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from 0x10 step 1h"},
		{"atom/4", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from 1h step 1h"},
		{"atom/5", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from timespan(01:00:00) step 1h"},
		{"atom/6", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from \"2024-01-01\" step 1h"},
		{"atom/7", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from true step 1h"},
		{"atom/8", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from false step 1h"},
		{"atom/9", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from null step 1h"},
		{"atom/10", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from dynamic(1) step 1h"},
		{"atom/11", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from now() step 1h"},
		{"atom/12", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from ago(1h) step 1h"},
		{"atom/13", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from (StartTime) step 1h"},
		{"atom/14", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from +StartTime step 1h"},
		{"atom/15", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from StartTime+1h step 1h"},
		{"atom/16", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from Obj.Start step 1h"},
		{"atom/17", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from Obj[0] step 1h"},
		{"atom/18", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from [\"StartTime\"] step 1h"},
		{"clauses/reverse", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts to EndTime from StartTime step 1h"},
		{"clauses/repeat-from", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from StartTime from StartTime step 1h"},
		{"clauses/repeat-to", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts to EndTime to EndTime step 1h"},
		{"clauses/missing-from", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from step 1h"},
		{"clauses/missing-to", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts to step 1h"},
		{"clauses/missing-step", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from StartTime to EndTime"},
		{"clauses/hybrid", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from StartTime in range(StartTime,EndTime,1h)"},
		{"clauses/trailing-from", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts step 1h from StartTime"},
		{"unchanged/missing-row", "let StartTime=datetime(2024-01-01); let EndTime=datetime(2024-01-02); datatable(Ts:datetime)[] | make-series Series=sum(V) on Ts from StartTime step 1h"},
		{"unchanged/scalar-row", "let V=1; T | make-series Series=sum(V) on Ts from datetime(2024-01-01) step 1h"},
		{"unchanged/opaque-input", "T | invoke Unknown() | make-series Series=sum(V) on Ts from datetime(2024-01-01) step 1h"},
		{"unchanged/callee-shadow", "let sum=1; datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from datetime(2024-01-01) step 1h"},
		{"unchanged/conditional-expression", "datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sumif(V+1,Flag) on Ts from datetime(2024-01-01) step 1h"},
		{"unchanged/default", "datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) default=1 on Ts from datetime(2024-01-01) step 1h"},
		{"unchanged/computed-axis", "datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts+1h from datetime(2024-01-01) step 1h"},
		{"unchanged/step", "datatable(Ts:datetime,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Ts from datetime(2024-01-01) step (1h)"},
	}
	if len(cases) != 35 {
		t.Fatal("independent negative fixture loss")
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if realBoundsSeriesCheckPromotion(t, tc.query) {
				return
			}
			if numericBoundsSeriesCheckPromotion(t, tc.query) {
				return
			}
			if numericDefaultSeriesCheckPromotion(t, tc.query) {
				return
			}
			countifSeriesEach(t, tc.query, func(t *testing.T, o extremaObservation, _ any) {
				// Malformed queries may withhold the graph entirely. If a make-series
				// stage is published, it must be wholly opaque with no partial bindings.
				if o.root.flow == nil {
					if len(o.root.errors) == 0 {
						t.Fatal("missing unsupported graph without diagnostics")
					}
					return
				}
				found := false
				for _, s := range o.root.flow.Stages {
					if s.Command != "make-series" {
						continue
					}
					found = true
					if s.Effect != "opaque" || len(s.BindingIDs) != 0 || o.root.flow.Complete {
						t.Fatal("unsupported bounds published authority")
					}
					for _, b := range o.root.flow.Bindings {
						if b.StageID == s.ID {
							t.Fatal("partial bounds output")
						}
					}
				}
				if !found && len(o.root.errors) == 0 {
					t.Fatal("unsupported stage silently disappeared")
				}
			})
		})
	}
}

// This exact native-seed oracle consumes only already-returned public results.
func mainBoundsSeriesSeedError(v makeSeriesPublicView) error {
	if len(v.errors) != 0 || v.flow == nil || !v.flow.Complete || len(v.flow.Diagnostics) != 0 || len(v.aggregations) != 0 {
		return fmt.Errorf("seed lacks complete owned flow")
	}
	var series, project DataflowStage
	prior := ""
	for _, s := range v.flow.Stages {
		if s.Command == "make-series" {
			series = s
			if len(s.Inputs) != 1 || s.Inputs[0].ScopeID != prior || s.Source != mainBoundsSeriesSeedSource || s.Effect != "project" || len(s.BindingIDs) != 2 {
				return fmt.Errorf("seed series source/input/inventory")
			}
		}
		if s.Source == "project Series" {
			project = s
		}
		prior = s.OutputScopeID
	}
	if series.ID == "" || project.ID == "" || len(project.Inputs) != 1 || project.Inputs[0].ScopeID != series.OutputScopeID || len(project.BindingIDs) != 1 || project.Effect != "project" {
		return fmt.Errorf("seed project owner")
	}
	for _, s := range []DataflowStage{series, project} {
		found := false
		for _, scope := range v.flow.Scopes {
			if scope.ID == s.OutputScopeID {
				found = scope.Mode == "closed" && len(scope.BindingIDs) == len(s.BindingIDs)
			}
		}
		if !found {
			return fmt.Errorf("seed output scope")
		}
	}
	count := 0
	for _, b := range v.flow.Bindings {
		if b.StageID == series.ID {
			i := b.Ordinal
			if i < 0 || i > 1 || b.ID != series.BindingIDs[i] || b.Field != []string{"Series", "Ts"}[i] || b.Expression != []string{"sum(V)", "Ts"}[i] || b.Kind != "assignment" || b.InputScopeID != series.Inputs[0].ScopeID {
				return fmt.Errorf("seed series assignment")
			}
			count++
		}
		if b.StageID == project.ID {
			if b.ID != project.BindingIDs[0] || b.Ordinal != 0 || b.Field != "Series" || b.Expression != "Series" || b.Kind != "passthrough" || b.InputScopeID != series.OutputScopeID {
				return fmt.Errorf("seed project binding")
			}
			count++
		}
	}
	if count != 3 || len(v.conditions) != 1 {
		return fmt.Errorf("seed binding/predicate count")
	}
	c := v.conditions[0]
	if c.Field != "Series" || c.Operator != "==" || c.Value != "1" || !c.IsComputed || c.SourceField != "" || c.InputScopeID != project.OutputScopeID || c.FieldBinding == nil || c.FieldBinding.Kind != "binding" || c.FieldBinding.ScopeID != project.OutputScopeID || c.FieldBinding.BindingID != project.BindingIDs[0] || c.FieldBinding.BindingQueryPath != "" {
		return fmt.Errorf("seed derived predicate owner")
	}
	return nil
}

func TestMakeSeriesMainBoundsNativeOracleSensitivity(t *testing.T) {
	for _, original := range []any{ExtractConditions(mainBoundsSeriesSeed), AnalyzeQueryWithDeclarations(mainBoundsSeriesSeed)} {
		for _, corruption := range []string{"metric-expression", "predicate-binding", "physical-hint"} {
			t.Run(fmt.Sprintf("%T/%s", original, corruption), func(t *testing.T) {
				// Typed serialization produces a detached clone of the real returned data.
				v := extremaTypedJSON(t, legacyParseResult(t, original))
				view := makeSeriesPublicView{v.Errors, v.Dataflow, v.Conditions, v.Aggregations}
				if err := mainBoundsSeriesSeedError(view); err != nil {
					t.Fatal(err)
				}
				switch corruption {
				case "metric-expression":
					for i, b := range v.Dataflow.Bindings {
						if b.Field == "Series" && b.Expression == "sum(V)" {
							v.Dataflow.Bindings[i].Expression = "sum(Ts)"
						}
					}
				case "predicate-binding":
					v.Conditions[0].FieldBinding.BindingID = "invented-owner"
				case "physical-hint":
					v.Conditions[0].SourceField = "V"
				}
				if mainBoundsSeriesSeedError(view) == nil {
					t.Fatal("seed oracle accepted deliberate corruption")
				}
			})
		}
	}
}

func TestMakeSeriesMainBoundsResources(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a, b := ExtractConditionsContext(ctx, mainBoundsSeriesSeed), AnalyzeQueryContext(ctx, mainBoundsSeriesSeed)
	if len(a.Errors) == 0 || len(b.Errors) == 0 || a.Dataflow != nil || b.Dataflow != nil || a.BindingGraph != nil || b.BindingGraph != nil || len(a.Conditions)+len(b.Conditions) != 0 {
		t.Fatal("cancellation published partial authority")
	}
	l := defaultParseLimits()
	l.maxWork = 1
	a, b = extractConditionsContext(context.Background(), mainBoundsSeriesSeed, l), analyzeQueryContext(context.Background(), mainBoundsSeriesSeed, l)
	if len(a.Errors) == 0 || len(b.Errors) == 0 || a.Dataflow != nil || b.Dataflow != nil || a.BindingGraph != nil || b.BindingGraph != nil || len(a.Conditions)+len(b.Conditions) != 0 {
		t.Fatal("tiny work published partial authority")
	}
}
