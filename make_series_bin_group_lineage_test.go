package kql

import (
	"reflect"
	"slices"
	"testing"
)

// Frozen root facts precede product. Catch internal comma loss, call widening,
// wrong or partial actual-row ownership, occurrence reordering and caller
// provenance loss. These are source lineage checks, never bin-value evaluation.
type binGroupFact struct {
	arithmeticGroupCase
	metricInputs []string
}

func binGroupPublicCases() []binGroupFact {
	return []binGroupFact{
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/main/bin-first/direct/count", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis from 0 to 10 step 1 by Bucket=bin(G,2),Other=H | project Series | where Series == 1", "make-series Series=count() on Axis from 0 to 10 step 1 by Bucket=bin(G,2),Other=H", []makeSeriesExpectedOutput{{"Bucket", "bin(G,2)"}, {"Other", "H"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "H"}, []string{}, true, false}, groups: [][]string{{"G"}, {"H"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/main/bin-first/direct/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis from 0 to 10 step 1 by Bucket=bin(G,2),Other=H | project Series | where Series == 1", "make-series Series=sum(V) on Axis from 0 to 10 step 1 by Bucket=bin(G,2),Other=H", []makeSeriesExpectedOutput{{"Bucket", "bin(G,2)"}, {"Other", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false}, groups: [][]string{{"G"}, {"H"}}}, metricInputs: []string{"V"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/main/bin-first/direct/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis from 0 to 10 step 1 by Bucket=bin(G,2),Other=H | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis from 0 to 10 step 1 by Bucket=bin(G,2),Other=H", []makeSeriesExpectedOutput{{"Bucket", "bin(G,2)"}, {"Other", "H"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "H"}, []string{}, true, false}, groups: [][]string{{"G"}, {"H"}}}, metricInputs: []string{"V", "Flag"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/main/bin-first/first-arithmetic/count", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis from 0 to 10 step 1 by Bucket=bin((G+Q)*2,2),Other=H | project Series | where Series == 1", "make-series Series=count() on Axis from 0 to 10 step 1 by Bucket=bin((G+Q)*2,2),Other=H", []makeSeriesExpectedOutput{{"Bucket", "bin((G+Q)*2,2)"}, {"Other", "H"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "Q", "H"}, []string{}, true, false}, groups: [][]string{{"G", "Q"}, {"H"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/main/bin-first/first-arithmetic/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis from 0 to 10 step 1 by Bucket=bin((G+Q)*2,2),Other=H | project Series | where Series == 1", "make-series Series=sum(V) on Axis from 0 to 10 step 1 by Bucket=bin((G+Q)*2,2),Other=H", []makeSeriesExpectedOutput{{"Bucket", "bin((G+Q)*2,2)"}, {"Other", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "Q", "H"}, []string{}, true, false}, groups: [][]string{{"G", "Q"}, {"H"}}}, metricInputs: []string{"V"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/main/bin-first/first-arithmetic/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis from 0 to 10 step 1 by Bucket=bin((G+Q)*2,2),Other=H | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis from 0 to 10 step 1 by Bucket=bin((G+Q)*2,2),Other=H", []makeSeriesExpectedOutput{{"Bucket", "bin((G+Q)*2,2)"}, {"Other", "H"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "Q", "H"}, []string{}, true, false}, groups: [][]string{{"G", "Q"}, {"H"}}}, metricInputs: []string{"V", "Flag"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/main/bin-first/second-arithmetic/count", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis from 0 to 10 step 1 by Bucket=bin(G,Q+1),Other=H | project Series | where Series == 1", "make-series Series=count() on Axis from 0 to 10 step 1 by Bucket=bin(G,Q+1),Other=H", []makeSeriesExpectedOutput{{"Bucket", "bin(G,Q+1)"}, {"Other", "H"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "Q", "H"}, []string{}, true, false}, groups: [][]string{{"G", "Q"}, {"H"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/main/bin-first/second-arithmetic/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis from 0 to 10 step 1 by Bucket=bin(G,Q+1),Other=H | project Series | where Series == 1", "make-series Series=sum(V) on Axis from 0 to 10 step 1 by Bucket=bin(G,Q+1),Other=H", []makeSeriesExpectedOutput{{"Bucket", "bin(G,Q+1)"}, {"Other", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "Q", "H"}, []string{}, true, false}, groups: [][]string{{"G", "Q"}, {"H"}}}, metricInputs: []string{"V"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/main/bin-first/second-arithmetic/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis from 0 to 10 step 1 by Bucket=bin(G,Q+1),Other=H | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis from 0 to 10 step 1 by Bucket=bin(G,Q+1),Other=H", []makeSeriesExpectedOutput{{"Bucket", "bin(G,Q+1)"}, {"Other", "H"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "Q", "H"}, []string{}, true, false}, groups: [][]string{{"G", "Q"}, {"H"}}}, metricInputs: []string{"V", "Flag"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/main/bin-first/ordered-repeats/count", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis from 0 to 10 step 1 by Bucket=bin(G+G,Q+G),Other=H | project Series | where Series == 1", "make-series Series=count() on Axis from 0 to 10 step 1 by Bucket=bin(G+G,Q+G),Other=H", []makeSeriesExpectedOutput{{"Bucket", "bin(G+G,Q+G)"}, {"Other", "H"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "Q", "H"}, []string{}, true, false}, groups: [][]string{{"G", "G", "Q", "G"}, {"H"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/main/bin-first/ordered-repeats/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis from 0 to 10 step 1 by Bucket=bin(G+G,Q+G),Other=H | project Series | where Series == 1", "make-series Series=sum(V) on Axis from 0 to 10 step 1 by Bucket=bin(G+G,Q+G),Other=H", []makeSeriesExpectedOutput{{"Bucket", "bin(G+G,Q+G)"}, {"Other", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "Q", "H"}, []string{}, true, false}, groups: [][]string{{"G", "G", "Q", "G"}, {"H"}}}, metricInputs: []string{"V"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/main/bin-first/ordered-repeats/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis from 0 to 10 step 1 by Bucket=bin(G+G,Q+G),Other=H | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis from 0 to 10 step 1 by Bucket=bin(G+G,Q+G),Other=H", []makeSeriesExpectedOutput{{"Bucket", "bin(G+G,Q+G)"}, {"Other", "H"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "Q", "H"}, []string{}, true, false}, groups: [][]string{{"G", "G", "Q", "G"}, {"H"}}}, metricInputs: []string{"V", "Flag"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/main/bin-last/direct/count", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis from 0 to 10 step 1 by Other=H,Bucket=bin(G,2) | project Series | where Series == 1", "make-series Series=count() on Axis from 0 to 10 step 1 by Other=H,Bucket=bin(G,2)", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "bin(G,2)"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "H", "G"}, []string{}, true, false}, groups: [][]string{{"H"}, {"G"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/main/bin-last/direct/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis from 0 to 10 step 1 by Other=H,Bucket=bin(G,2) | project Series | where Series == 1", "make-series Series=sum(V) on Axis from 0 to 10 step 1 by Other=H,Bucket=bin(G,2)", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "bin(G,2)"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false}, groups: [][]string{{"H"}, {"G"}}}, metricInputs: []string{"V"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/main/bin-last/direct/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis from 0 to 10 step 1 by Other=H,Bucket=bin(G,2) | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis from 0 to 10 step 1 by Other=H,Bucket=bin(G,2)", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "bin(G,2)"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "H", "G"}, []string{}, true, false}, groups: [][]string{{"H"}, {"G"}}}, metricInputs: []string{"V", "Flag"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/main/bin-last/first-arithmetic/count", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis from 0 to 10 step 1 by Other=H,Bucket=bin((G+Q)*2,2) | project Series | where Series == 1", "make-series Series=count() on Axis from 0 to 10 step 1 by Other=H,Bucket=bin((G+Q)*2,2)", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "bin((G+Q)*2,2)"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "H", "G", "Q"}, []string{}, true, false}, groups: [][]string{{"H"}, {"G", "Q"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/main/bin-last/first-arithmetic/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis from 0 to 10 step 1 by Other=H,Bucket=bin((G+Q)*2,2) | project Series | where Series == 1", "make-series Series=sum(V) on Axis from 0 to 10 step 1 by Other=H,Bucket=bin((G+Q)*2,2)", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "bin((G+Q)*2,2)"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G", "Q"}, []string{}, true, false}, groups: [][]string{{"H"}, {"G", "Q"}}}, metricInputs: []string{"V"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/main/bin-last/first-arithmetic/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis from 0 to 10 step 1 by Other=H,Bucket=bin((G+Q)*2,2) | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis from 0 to 10 step 1 by Other=H,Bucket=bin((G+Q)*2,2)", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "bin((G+Q)*2,2)"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "H", "G", "Q"}, []string{}, true, false}, groups: [][]string{{"H"}, {"G", "Q"}}}, metricInputs: []string{"V", "Flag"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/main/bin-last/second-arithmetic/count", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis from 0 to 10 step 1 by Other=H,Bucket=bin(G,Q+1) | project Series | where Series == 1", "make-series Series=count() on Axis from 0 to 10 step 1 by Other=H,Bucket=bin(G,Q+1)", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "bin(G,Q+1)"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "H", "G", "Q"}, []string{}, true, false}, groups: [][]string{{"H"}, {"G", "Q"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/main/bin-last/second-arithmetic/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis from 0 to 10 step 1 by Other=H,Bucket=bin(G,Q+1) | project Series | where Series == 1", "make-series Series=sum(V) on Axis from 0 to 10 step 1 by Other=H,Bucket=bin(G,Q+1)", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "bin(G,Q+1)"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G", "Q"}, []string{}, true, false}, groups: [][]string{{"H"}, {"G", "Q"}}}, metricInputs: []string{"V"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/main/bin-last/second-arithmetic/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis from 0 to 10 step 1 by Other=H,Bucket=bin(G,Q+1) | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis from 0 to 10 step 1 by Other=H,Bucket=bin(G,Q+1)", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "bin(G,Q+1)"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "H", "G", "Q"}, []string{}, true, false}, groups: [][]string{{"H"}, {"G", "Q"}}}, metricInputs: []string{"V", "Flag"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/main/bin-last/ordered-repeats/count", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis from 0 to 10 step 1 by Other=H,Bucket=bin(G+G,Q+G) | project Series | where Series == 1", "make-series Series=count() on Axis from 0 to 10 step 1 by Other=H,Bucket=bin(G+G,Q+G)", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "bin(G+G,Q+G)"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "H", "G", "Q"}, []string{}, true, false}, groups: [][]string{{"H"}, {"G", "G", "Q", "G"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/main/bin-last/ordered-repeats/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis from 0 to 10 step 1 by Other=H,Bucket=bin(G+G,Q+G) | project Series | where Series == 1", "make-series Series=sum(V) on Axis from 0 to 10 step 1 by Other=H,Bucket=bin(G+G,Q+G)", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "bin(G+G,Q+G)"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G", "Q"}, []string{}, true, false}, groups: [][]string{{"H"}, {"G", "G", "Q", "G"}}}, metricInputs: []string{"V"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/main/bin-last/ordered-repeats/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis from 0 to 10 step 1 by Other=H,Bucket=bin(G+G,Q+G) | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis from 0 to 10 step 1 by Other=H,Bucket=bin(G+G,Q+G)", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "bin(G+G,Q+G)"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "H", "G", "Q"}, []string{}, true, false}, groups: [][]string{{"H"}, {"G", "G", "Q", "G"}}}, metricInputs: []string{"V", "Flag"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/range/bin-first/direct/count", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis in range(0,10,1) by Bucket=bin(G,2),Other=H | project Series | where Series == 1", "make-series Series=count() on Axis in range(0,10,1) by Bucket=bin(G,2),Other=H", []makeSeriesExpectedOutput{{"Bucket", "bin(G,2)"}, {"Other", "H"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "H"}, []string{}, true, false}, groups: [][]string{{"G"}, {"H"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/range/bin-first/direct/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,1) by Bucket=bin(G,2),Other=H | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(0,10,1) by Bucket=bin(G,2),Other=H", []makeSeriesExpectedOutput{{"Bucket", "bin(G,2)"}, {"Other", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false}, groups: [][]string{{"G"}, {"H"}}}, metricInputs: []string{"V"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/range/bin-first/direct/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Bucket=bin(G,2),Other=H | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Bucket=bin(G,2),Other=H", []makeSeriesExpectedOutput{{"Bucket", "bin(G,2)"}, {"Other", "H"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "H"}, []string{}, true, false}, groups: [][]string{{"G"}, {"H"}}}, metricInputs: []string{"V", "Flag"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/range/bin-first/first-arithmetic/count", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis in range(0,10,1) by Bucket=bin((G+Q)*2,2),Other=H | project Series | where Series == 1", "make-series Series=count() on Axis in range(0,10,1) by Bucket=bin((G+Q)*2,2),Other=H", []makeSeriesExpectedOutput{{"Bucket", "bin((G+Q)*2,2)"}, {"Other", "H"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "Q", "H"}, []string{}, true, false}, groups: [][]string{{"G", "Q"}, {"H"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/range/bin-first/first-arithmetic/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,1) by Bucket=bin((G+Q)*2,2),Other=H | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(0,10,1) by Bucket=bin((G+Q)*2,2),Other=H", []makeSeriesExpectedOutput{{"Bucket", "bin((G+Q)*2,2)"}, {"Other", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "Q", "H"}, []string{}, true, false}, groups: [][]string{{"G", "Q"}, {"H"}}}, metricInputs: []string{"V"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/range/bin-first/first-arithmetic/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Bucket=bin((G+Q)*2,2),Other=H | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Bucket=bin((G+Q)*2,2),Other=H", []makeSeriesExpectedOutput{{"Bucket", "bin((G+Q)*2,2)"}, {"Other", "H"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "Q", "H"}, []string{}, true, false}, groups: [][]string{{"G", "Q"}, {"H"}}}, metricInputs: []string{"V", "Flag"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/range/bin-first/second-arithmetic/count", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis in range(0,10,1) by Bucket=bin(G,Q+1),Other=H | project Series | where Series == 1", "make-series Series=count() on Axis in range(0,10,1) by Bucket=bin(G,Q+1),Other=H", []makeSeriesExpectedOutput{{"Bucket", "bin(G,Q+1)"}, {"Other", "H"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "Q", "H"}, []string{}, true, false}, groups: [][]string{{"G", "Q"}, {"H"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/range/bin-first/second-arithmetic/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,1) by Bucket=bin(G,Q+1),Other=H | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(0,10,1) by Bucket=bin(G,Q+1),Other=H", []makeSeriesExpectedOutput{{"Bucket", "bin(G,Q+1)"}, {"Other", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "Q", "H"}, []string{}, true, false}, groups: [][]string{{"G", "Q"}, {"H"}}}, metricInputs: []string{"V"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/range/bin-first/second-arithmetic/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Bucket=bin(G,Q+1),Other=H | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Bucket=bin(G,Q+1),Other=H", []makeSeriesExpectedOutput{{"Bucket", "bin(G,Q+1)"}, {"Other", "H"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "Q", "H"}, []string{}, true, false}, groups: [][]string{{"G", "Q"}, {"H"}}}, metricInputs: []string{"V", "Flag"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/range/bin-first/ordered-repeats/count", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis in range(0,10,1) by Bucket=bin(G+G,Q+G),Other=H | project Series | where Series == 1", "make-series Series=count() on Axis in range(0,10,1) by Bucket=bin(G+G,Q+G),Other=H", []makeSeriesExpectedOutput{{"Bucket", "bin(G+G,Q+G)"}, {"Other", "H"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "Q", "H"}, []string{}, true, false}, groups: [][]string{{"G", "G", "Q", "G"}, {"H"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/range/bin-first/ordered-repeats/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,1) by Bucket=bin(G+G,Q+G),Other=H | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(0,10,1) by Bucket=bin(G+G,Q+G),Other=H", []makeSeriesExpectedOutput{{"Bucket", "bin(G+G,Q+G)"}, {"Other", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "Q", "H"}, []string{}, true, false}, groups: [][]string{{"G", "G", "Q", "G"}, {"H"}}}, metricInputs: []string{"V"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/range/bin-first/ordered-repeats/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Bucket=bin(G+G,Q+G),Other=H | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Bucket=bin(G+G,Q+G),Other=H", []makeSeriesExpectedOutput{{"Bucket", "bin(G+G,Q+G)"}, {"Other", "H"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "Q", "H"}, []string{}, true, false}, groups: [][]string{{"G", "G", "Q", "G"}, {"H"}}}, metricInputs: []string{"V", "Flag"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/range/bin-last/direct/count", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis in range(0,10,1) by Other=H,Bucket=bin(G,2) | project Series | where Series == 1", "make-series Series=count() on Axis in range(0,10,1) by Other=H,Bucket=bin(G,2)", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "bin(G,2)"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "H", "G"}, []string{}, true, false}, groups: [][]string{{"H"}, {"G"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/range/bin-last/direct/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,1) by Other=H,Bucket=bin(G,2) | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(0,10,1) by Other=H,Bucket=bin(G,2)", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "bin(G,2)"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false}, groups: [][]string{{"H"}, {"G"}}}, metricInputs: []string{"V"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/range/bin-last/direct/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Other=H,Bucket=bin(G,2) | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Other=H,Bucket=bin(G,2)", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "bin(G,2)"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "H", "G"}, []string{}, true, false}, groups: [][]string{{"H"}, {"G"}}}, metricInputs: []string{"V", "Flag"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/range/bin-last/first-arithmetic/count", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis in range(0,10,1) by Other=H,Bucket=bin((G+Q)*2,2) | project Series | where Series == 1", "make-series Series=count() on Axis in range(0,10,1) by Other=H,Bucket=bin((G+Q)*2,2)", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "bin((G+Q)*2,2)"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "H", "G", "Q"}, []string{}, true, false}, groups: [][]string{{"H"}, {"G", "Q"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/range/bin-last/first-arithmetic/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,1) by Other=H,Bucket=bin((G+Q)*2,2) | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(0,10,1) by Other=H,Bucket=bin((G+Q)*2,2)", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "bin((G+Q)*2,2)"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G", "Q"}, []string{}, true, false}, groups: [][]string{{"H"}, {"G", "Q"}}}, metricInputs: []string{"V"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/range/bin-last/first-arithmetic/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Other=H,Bucket=bin((G+Q)*2,2) | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Other=H,Bucket=bin((G+Q)*2,2)", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "bin((G+Q)*2,2)"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "H", "G", "Q"}, []string{}, true, false}, groups: [][]string{{"H"}, {"G", "Q"}}}, metricInputs: []string{"V", "Flag"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/range/bin-last/second-arithmetic/count", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis in range(0,10,1) by Other=H,Bucket=bin(G,Q+1) | project Series | where Series == 1", "make-series Series=count() on Axis in range(0,10,1) by Other=H,Bucket=bin(G,Q+1)", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "bin(G,Q+1)"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "H", "G", "Q"}, []string{}, true, false}, groups: [][]string{{"H"}, {"G", "Q"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/range/bin-last/second-arithmetic/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,1) by Other=H,Bucket=bin(G,Q+1) | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(0,10,1) by Other=H,Bucket=bin(G,Q+1)", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "bin(G,Q+1)"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G", "Q"}, []string{}, true, false}, groups: [][]string{{"H"}, {"G", "Q"}}}, metricInputs: []string{"V"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/range/bin-last/second-arithmetic/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Other=H,Bucket=bin(G,Q+1) | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Other=H,Bucket=bin(G,Q+1)", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "bin(G,Q+1)"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "H", "G", "Q"}, []string{}, true, false}, groups: [][]string{{"H"}, {"G", "Q"}}}, metricInputs: []string{"V", "Flag"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/range/bin-last/ordered-repeats/count", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis in range(0,10,1) by Other=H,Bucket=bin(G+G,Q+G) | project Series | where Series == 1", "make-series Series=count() on Axis in range(0,10,1) by Other=H,Bucket=bin(G+G,Q+G)", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "bin(G+G,Q+G)"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "H", "G", "Q"}, []string{}, true, false}, groups: [][]string{{"H"}, {"G", "G", "Q", "G"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/range/bin-last/ordered-repeats/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,1) by Other=H,Bucket=bin(G+G,Q+G) | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(0,10,1) by Other=H,Bucket=bin(G+G,Q+G)", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "bin(G+G,Q+G)"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G", "Q"}, []string{}, true, false}, groups: [][]string{{"H"}, {"G", "G", "Q", "G"}}}, metricInputs: []string{"V"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"core/range/bin-last/ordered-repeats/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Other=H,Bucket=bin(G+G,Q+G) | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Other=H,Bucket=bin(G+G,Q+G)", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "bin(G+G,Q+G)"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "H", "G", "Q"}, []string{}, true, false}, groups: [][]string{{"H"}, {"G", "G", "Q", "G"}}}, metricInputs: []string{"V", "Flag"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"supplement/sole", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis step 1 by Bucket=bin(G,2) | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by Bucket=bin(G,2)", []makeSeriesExpectedOutput{{"Bucket", "bin(G,2)"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G"}, []string{}, true, false}, groups: [][]string{{"G"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"supplement/two-bins", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis step 1 by Bucket=bin(G,2),Other=bin(Q,4) | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by Bucket=bin(G,2),Other=bin(Q,4)", []makeSeriesExpectedOutput{{"Bucket", "bin(G,2)"}, {"Other", "bin(Q,4)"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "Q"}, []string{}, true, false}, groups: [][]string{{"G"}, {"Q"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"supplement/mixed-three", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis step 1 by Bare=H,Bucket=bin(G,2),Arithmetic=Q+1 | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by Bare=H,Bucket=bin(G,2),Arithmetic=Q+1", []makeSeriesExpectedOutput{{"Bare", "H"}, {"Bucket", "bin(G,2)"}, {"Arithmetic", "Q+1"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "H", "G", "Q"}, []string{}, true, false}, groups: [][]string{{"H"}, {"G"}, {"Q"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"supplement/constant", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis step 1 by Bucket=bin(8,2) | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by Bucket=bin(8,2)", []makeSeriesExpectedOutput{{"Bucket", "bin(8,2)"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis"}, []string{}, true, false}, groups: [][]string{{}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"supplement/unary", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis step 1 by Bucket=bin(-G,+2) | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by Bucket=bin(-G,+2)", []makeSeriesExpectedOutput{{"Bucket", "bin(-G,+2)"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G"}, []string{}, true, false}, groups: [][]string{{"G"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"supplement/subtraction", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis step 1 by Bucket=bin(G-Q,2) | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by Bucket=bin(G-Q,2)", []makeSeriesExpectedOutput{{"Bucket", "bin(G-Q,2)"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "Q"}, []string{}, true, false}, groups: [][]string{{"G", "Q"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"supplement/division", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis step 1 by Bucket=bin(G/2,Q/2) | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by Bucket=bin(G/2,Q/2)", []makeSeriesExpectedOutput{{"Bucket", "bin(G/2,Q/2)"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "Q"}, []string{}, true, false}, groups: [][]string{{"G", "Q"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"supplement/modulo", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis step 1 by Bucket=bin(G%2,Q%2+1) | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by Bucket=bin(G%2,Q%2+1)", []makeSeriesExpectedOutput{{"Bucket", "bin(G%2,Q%2+1)"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "Q"}, []string{}, true, false}, groups: [][]string{{"G", "Q"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"supplement/real", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis step 1 by Bucket=bin(G,2.0) | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by Bucket=bin(G,2.0)", []makeSeriesExpectedOutput{{"Bucket", "bin(G,2.0)"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G"}, []string{}, true, false}, groups: [][]string{{"G"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"supplement/hex", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis step 1 by Bucket=bin(G,0x2) | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by Bucket=bin(G,0x2)", []makeSeriesExpectedOutput{{"Bucket", "bin(G,0x2)"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G"}, []string{}, true, false}, groups: [][]string{{"G"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"supplement/group-alias-bin", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis step 1 by bin=G,Bucket=bin(Q,2) | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by bin=G,Bucket=bin(Q,2)", []makeSeriesExpectedOutput{{"bin", "G"}, {"Bucket", "bin(Q,2)"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "Q"}, []string{}, true, false}, groups: [][]string{{"G"}, {"Q"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"supplement/quoted-trivia", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis step 1 by Bucket=bin ( /*G*/ ['G'] + G , (2) ) | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by Bucket=bin ( /*G*/ ['G'] + G , (2) )", []makeSeriesExpectedOutput{{"Bucket", "bin ( /*G*/ ['G'] + G , (2) )"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G"}, []string{}, true, false}, groups: [][]string{{"G", "G"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"supplement/metric-arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V+2) on Axis step 1 by Bucket=bin(G,2) | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis step 1 by Bucket=bin(G,2)", []makeSeriesExpectedOutput{{"Bucket", "bin(G,2)"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, true, false}, groups: [][]string{{"G"}}}, metricInputs: []string{"V"}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"supplement/row-before-scalar", "let G=9; datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis step 1 by Bucket=bin(G,2) | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by Bucket=bin(G,2)", []makeSeriesExpectedOutput{{"Bucket", "bin(G,2)"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G"}, []string{}, true, false}, groups: [][]string{{"G"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"supplement/unrelated-case-binding", "let Bin=1; datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis step 1 by Bucket=bin(G,2) | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by Bucket=bin(G,2)", []makeSeriesExpectedOutput{{"Bucket", "bin(G,2)"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G"}, []string{}, true, false}, groups: [][]string{{"G"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"supplement/symbolic-input", "Events | make-series Series=count() on Axis step 1 by Bucket=bin(G,2) | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by Bucket=bin(G,2)", []makeSeriesExpectedOutput{{"Bucket", "bin(G,2)"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G"}, []string{"Events"}, true, false}, groups: [][]string{{"G"}}}, metricInputs: []string{}},
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"supplement/resource-eight-groups", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis step 1 by B0=bin(G+G,Q+G),B1=bin(G+G,Q+G),B2=bin(G+G,Q+G),B3=bin(G+G,Q+G),B4=bin(G+G,Q+G),B5=bin(G+G,Q+G),B6=bin(G+G,Q+G),B7=bin(G+G,Q+G) | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by B0=bin(G+G,Q+G),B1=bin(G+G,Q+G),B2=bin(G+G,Q+G),B3=bin(G+G,Q+G),B4=bin(G+G,Q+G),B5=bin(G+G,Q+G),B6=bin(G+G,Q+G),B7=bin(G+G,Q+G)", []makeSeriesExpectedOutput{{"B0", "bin(G+G,Q+G)"}, {"B1", "bin(G+G,Q+G)"}, {"B2", "bin(G+G,Q+G)"}, {"B3", "bin(G+G,Q+G)"}, {"B4", "bin(G+G,Q+G)"}, {"B5", "bin(G+G,Q+G)"}, {"B6", "bin(G+G,Q+G)"}, {"B7", "bin(G+G,Q+G)"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "Q"}, []string{}, true, false}, groups: [][]string{{"G", "G", "Q", "G"}, {"G", "G", "Q", "G"}, {"G", "G", "Q", "G"}, {"G", "G", "Q", "G"}, {"G", "G", "Q", "G"}, {"G", "G", "Q", "G"}, {"G", "G", "Q", "G"}, {"G", "G", "Q", "G"}}}, metricInputs: []string{}},
	}
}

func binGroupHistoricalCases() []binGroupFact {
	return []binGroupFact{
		{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"history/excluded-bin", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=bin(G,1)", "make-series Series=sum(V) on Axis step 1 by Bucket=bin(G,1)", []makeSeriesExpectedOutput{{"Bucket", "bin(G,1)"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, false, false}, groups: [][]string{{"G"}}}, metricInputs: []string{"V"}},
	}
}

func binGroupCallerCases() []struct {
	fact binGroupFact
	want makeSeriesCallerExpectation
} {
	return []struct {
		fact binGroupFact
		want makeSeriesCallerExpectation
	}{
		{binGroupFact{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"caller/single", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis step 1 by Bucket=bin(G,2),Other=H | project Bucket | where Bucket == 2", "make-series Series=count() on Axis step 1 by Bucket=bin(G,2),Other=H", []makeSeriesExpectedOutput{{"Bucket", "bin(G,2)"}, {"Other", "H"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "H"}, []string{}, false, false}, groups: [][]string{{"G"}, {"H"}}}, metricInputs: []string{}}, makeSeriesCallerExpectation{projectSource: "project Bucket", whereSource: "where Bucket == 2", fields: []string{"Bucket"}, leaves: []makeSeriesCallerLeaf{{0, Operand{Kind: OperandNumber, Source: "2", Value: "2"}}}, tree: &ConditionExpression{Operator: BooleanCondition, ConditionIndex: 0}}},
		{binGroupFact{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"caller/grouped-or-and", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=count() on Axis step 1 by Bucket=bin(G,2),Other=H | project Other,Bucket | where (Bucket == 2 or Bucket == 4) and Other == 'a'", "make-series Series=count() on Axis step 1 by Bucket=bin(G,2),Other=H", []makeSeriesExpectedOutput{{"Bucket", "bin(G,2)"}, {"Other", "H"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "H"}, []string{}, false, false}, groups: [][]string{{"G"}, {"H"}}}, metricInputs: []string{}}, makeSeriesCallerExpectation{projectSource: "project Other,Bucket", whereSource: "where (Bucket == 2 or Bucket == 4) and Other == 'a'", fields: []string{"Other", "Bucket"}, leaves: []makeSeriesCallerLeaf{{1, Operand{Kind: OperandNumber, Source: "2", Value: "2"}}, {1, Operand{Kind: OperandNumber, Source: "4", Value: "4"}}, {0, Operand{Kind: OperandString, Source: "'a'", Value: "a"}}}, tree: &ConditionExpression{Operator: BooleanAnd, Children: []*ConditionExpression{{Operator: BooleanOr, Children: []*ConditionExpression{{Operator: BooleanCondition, ConditionIndex: 0}, {Operator: BooleanCondition, ConditionIndex: 1}}}, {Operator: BooleanCondition, ConditionIndex: 2}}}}},
		{binGroupFact{arithmeticGroupCase: arithmeticGroupCase{series: numericDefaultSeriesCase{"caller/foreign", "let F=(X:(T:datetime,Value:real,Flag:bool,Host:string)){X | make-series Series=sumif(Value,Flag) on T step 1h by Bucket=bin(Value,2),Other=Host}; F((datatable(T:datetime,Value:real,Flag:bool,Host:string)[])) | project Bucket,Other | where Bucket == 2 and Other == 'a'", "make-series Series=sumif(Value,Flag) on T step 1h by Bucket=bin(Value,2),Other=Host", []makeSeriesExpectedOutput{{"Bucket", "bin(Value,2)"}, {"Other", "Host"}, {"Series", "sumif(Value,Flag)"}, {"T", "T"}}, []string{"Value", "Flag", "T", "Host"}, []string{}, false, true}, groups: [][]string{{"Value"}, {"Host"}}}, metricInputs: []string{"Value", "Flag"}}, makeSeriesCallerExpectation{projectSource: "project Bucket,Other", whereSource: "where Bucket == 2 and Other == 'a'", fields: []string{"Bucket", "Other"}, leaves: []makeSeriesCallerLeaf{{0, Operand{Kind: OperandNumber, Source: "2", Value: "2"}}, {1, Operand{Kind: OperandString, Source: "'a'", Value: "a"}}}, tree: &ConditionExpression{Operator: BooleanAnd, Children: []*ConditionExpression{{Operator: BooleanCondition, ConditionIndex: 0}, {Operator: BooleanCondition, ConditionIndex: 1}}}}},
	}
}

func binGroupExcludedCases() []struct {
	name, query string
	malformed   bool
} {
	return []struct {
		name, query string
		malformed   bool
	}{
		{"excluded/unknown-call", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=abs(G)", false},
		{"excluded/wrong-arity-zero", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=bin()", false},
		{"excluded/wrong-arity-one", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=bin(G)", false},
		{"excluded/wrong-arity-three", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=bin(G,2,Q)", false},
		{"excluded/nested-first", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=bin(bin(G,2),2)", false},
		{"excluded/nested-second", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=bin(G,bin(Q,2))", false},
		{"excluded/around-call", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=bin(G,2)+1", false},
		{"excluded/outer-parentheses", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=(bin(G,2))", false},
		{"excluded/case-callee", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=BIN(G,2)", false},
		{"excluded/quoted-callee", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=['bin'](G,2)", false},
		{"excluded/member", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=bin(G.member,2)", false},
		{"excluded/index", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=bin(G[0],2)", false},
		{"excluded/string", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=bin(G,'2')", false},
		{"excluded/bool", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=bin(G,true)", false},
		{"excluded/comparison", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=bin(G>1,2)", false},
		{"excluded/missing-first", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=bin(Missing,2)", false},
		{"excluded/missing-second", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=bin(G,Missing)", false},
		{"excluded/metric-call", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(bin(V,1)) on Axis step 1 by Bucket=bin(G,2)", false},
		{"excluded/duplicate", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=bin(G,2),Bucket=H", false},
		{"excluded/axis-collision", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Axis=bin(G,2)", false},
		{"excluded/metric-collision", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Series=bin(G,2)", false},
		{"excluded/earlier-alias", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by First=bin(G,2),Second=bin(First,2)", false},
		{"excluded/automatic", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by bin(G,2)", false},
		{"excluded/shadow-scalar", "let bin=1; datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=bin(G,2)", false},
		{"excluded/shadow-function", "let bin=(x:real,y:real){x+y}; datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=bin(G,2)", false},
		{"excluded/shadow-tabular", "let bin=datatable(X:long)[]; datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=bin(G,2)", false},
		{"excluded/projected-away", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | project Axis,V,H | make-series Series=sum(V) on Axis step 1 by Bucket=bin(G,2)", false},
		{"excluded/scalar-first", "let Missing=2; datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=bin(Missing,2)", false},
		{"excluded/empty-first", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=bin(,2)", true},
		{"excluded/empty-second", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=bin(G,)", true},
	}
}

func binGroupCheckPlan(t *testing.T, tc binGroupFact) {
	t.Helper()
	plan, ok := makeSeriesOutputs(tc.series.source, newTestParseBudget(t))
	arithmeticGroupCheckPlan(t, plan, ok, tc.arithmeticGroupCase)
	if !slices.Equal(plan.metricInputs, tc.metricInputs) {
		t.Fatal("metric argument occurrences changed")
	}
}
func binGroupCheck(t *testing.T, tc binGroupFact) {
	t.Helper()
	arithmeticGroupCheck(t, tc.arithmeticGroupCase)
	binGroupCheckPlan(t, tc)
}
func TestMakeSeriesBinGroupPublicAndJSON(t *testing.T) {
	cases := binGroupPublicCases()
	if len(cases) != 65 {
		t.Fatal("frozen public population changed")
	}
	for _, tc := range cases {
		t.Run(tc.series.name, func(t *testing.T) { binGroupCheck(t, tc) })
	}
}
func binGroupCheckPromotion(t *testing.T, query string) bool {
	t.Helper()
	for _, tc := range binGroupHistoricalCases() {
		if tc.series.query == query {
			binGroupCheck(t, tc)
			return true
		}
	}
	return false
}
func TestMakeSeriesBinGroupHistoricalAndJSON(t *testing.T) {
	cases := binGroupHistoricalCases()
	if len(cases) != 1 {
		t.Fatal("frozen history population changed")
	}
	for _, tc := range cases {
		t.Run(tc.series.name, func(t *testing.T) { binGroupCheck(t, tc) })
	}
}
func TestMakeSeriesBinGroupExcludedAndJSON(t *testing.T) {
	cases := binGroupExcludedCases()
	if len(cases) != 30 {
		t.Fatal("frozen exclusion population changed")
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			countifSeriesEach(t, tc.query, func(t *testing.T, o extremaObservation, _ any) {
				if !tc.malformed && (len(o.root.errors) != 0 || o.body != nil && len(o.body.errors) != 0) {
					t.Fatal("native-valid excluded source gained syntax rejection")
				}
				extremaUnsupported(t, o, false)
			})
		})
	}
}
func TestMakeSeriesBinGroupCallerPublicAndJSON(t *testing.T) {
	cases := binGroupCallerCases()
	if len(cases) != 3 {
		t.Fatal("frozen caller population changed")
	}
	for _, tc := range cases {
		t.Run(tc.fact.series.name, func(t *testing.T) {
			binGroupCheckPlan(t, tc.fact)
			countifSeriesEach(t, tc.fact.series.query, func(t *testing.T, o extremaObservation, value any) {
				arithmeticGroupCheckCaller(t, arithmeticGroupCallerCase{tc.fact.series, tc.want}, o, value)
			})
		})
	}
}
func TestMakeSeriesBinGroupResources(t *testing.T) {
	var tc binGroupFact
	for _, c := range binGroupPublicCases() {
		if c.series.name == "supplement/resource-eight-groups" {
			tc = c
		}
	}
	if tc.series.query == "" {
		t.Fatal("missing frozen length8")
	}
	binGroupCheck(t, tc)
	makeSeriesCheckResources(t, tc.series, func(t *testing.T, plan makeSeriesPlan, ok bool) {
		arithmeticGroupCheckPlan(t, plan, ok, tc.arithmeticGroupCase)
	})
}
func TestMakeSeriesBinGroupLocalTablePublicAndJSON(t *testing.T) {
	query := "let T=datatable(TS:long,G:long)[0,1,1,3]; T | make-series Series=count() on TS from 0 to 10 step 1 by Group=bin(G,2)"
	source := "make-series Series=count() on TS from 0 to 10 step 1 by Group=bin(G,2)"
	outputs := []makeSeriesExpectedOutput{{"Group", "bin(G,2)"}, {"Series", "count()"}, {"TS", "TS"}}
	plan, ok := makeSeriesOutputs(source, newTestParseBudget(t))
	arithmeticGroupCheckPlan(t, plan, ok, arithmeticGroupCase{series: numericDefaultSeriesCase{source: source, outputs: outputs}, groups: [][]string{{"G"}}})
	countifSeriesEach(t, query, func(t *testing.T, o extremaObservation, value any) {
		if len(o.sources) != 0 {
			t.Fatal("local T gained physical source")
		}
		stage := extremaRepresented(t, o.root, source, outputs, false)
		r := legacyParseResult(t, value)
		if r.BindingGraph == nil || len(r.BindingGraph.Invocations) != 1 || r.BindingGraph.Invocations[0].Body == nil {
			t.Fatal("lost T constructor body")
		}
		body := r.BindingGraph.Invocations[0].Body
		if body.Dataflow == nil || !body.Dataflow.Complete || len(body.Errors) != 0 || len(body.Dataflow.Stages) != 1 {
			t.Fatal("lost complete T constructor")
		}
		constructor := body.Dataflow.Stages[0]
		if constructor.Command != "datatable" || constructor.Source != "datatable(TS:long,G:long)[0,1,1,3]" || constructor.Effect != "generate" || len(constructor.Inputs) != 0 || constructor.OutputScopeID != body.Dataflow.OutputScopeID || len(constructor.BindingIDs) != 2 {
			t.Fatal("wrong actual constructor")
		}
		found := false
		for _, scope := range r.Dataflow.Scopes {
			if scope.ID == stage.Inputs[0].ScopeID {
				found = scope.Mode == "reference" && scope.Source == "T" && scope.Target != nil && scope.Target.QueryPath == "/binding_graph/invocations/0/body" && scope.Target.ScopeID == constructor.OutputScopeID
			}
		}
		if !found {
			t.Fatal("T reference lost complete constructor target coordinates")
		}
		for i, want := range []struct{ name, kind string }{{"TS", "long"}, {"G", "long"}} {
			found = false
			for _, b := range body.Dataflow.Bindings {
				if b.ID == constructor.BindingIDs[i] {
					found = b.StageID == constructor.ID && b.Ordinal == i && b.Kind == "generated" && b.Field == want.name && b.DeclaredType == want.kind && b.Expression == "" && b.InputScopeID == ""
				}
			}
			if !found {
				t.Fatal("T lost ordered generated schema owner")
			}
		}
	})
}

func TestMakeSeriesBinGroupValidatorCorruptions(t *testing.T) {
	for _, tc := range binGroupCallerCases() {
		if len(tc.want.leaves) < 2 {
			continue
		}
		t.Run(tc.fact.series.name, func(t *testing.T) {
			countifSeriesEach(t, tc.fact.series.query, func(t *testing.T, o extremaObservation, value any) {
				stage := arithmeticGroupCheckCaller(t, arithmeticGroupCallerCase{tc.fact.series, tc.want}, o, value)
				for _, mutation := range []string{"typed-rhs", "boolean-tree"} {
					t.Run(mutation, func(t *testing.T) {
						subject := makeSeriesCloneForMutation(t, value)
						if !makeSeriesCallerMatches(t, subject.value, stage, tc.fact.series.foreign, tc.want) {
							t.Fatal("pristine typed clone rejected")
						}
						if mutation == "typed-rhs" {
							(*subject.conditions)[0].RHS.Value = "3"
						} else {
							*subject.operator = BooleanOr
						}
						if makeSeriesCallerMatches(t, subject.value, stage, tc.fact.series.foreign, tc.want) {
							t.Fatal("caller accepted corruption")
						}
					})
				}
				if semantic, ok := value.(*SemanticQuery); ok {
					t.Run("embedded-rhs", func(t *testing.T) {
						clone := makeSeriesCloneForMutation(t, semantic).value.(*SemanticQuery)
						if !makeSeriesCallerMatches(t, clone, stage, tc.fact.series.foreign, tc.want) {
							t.Fatal("pristine semantic clone rejected")
						}
						leaf := clone.Expression.Children[0]
						if leaf.Condition == nil {
							leaf = leaf.Children[0]
						}
						if leaf.Condition == nil || leaf.Condition.RHS == nil || leaf.Condition.RHS.Kind != OperandNumber {
							t.Fatal("missing numeric baseline")
						}
						flat := legacyParseResult(t, clone).Conditions
						leaf.Condition.RHS.Value = "3"
						if !reflect.DeepEqual(flat, legacyParseResult(t, clone).Conditions) {
							t.Fatal("embedded mutation changed flat leaves")
						}
						if makeSeriesCallerMatches(t, clone, stage, tc.fact.series.foreign, tc.want) {
							t.Fatal("caller accepted embedded disagreement")
						}
					})
				}
				// Finalizer mutations also start from a pristine accepted returned DTO.
				for _, mutation := range []string{"expression", "owner"} {
					t.Run(mutation, func(t *testing.T) {
						subject := makeSeriesCloneForMutation(t, value)
						if !makeSeriesCallerMatches(t, subject.value, stage, tc.fact.series.foreign, tc.want) {
							t.Fatal("pristine finalizer clone rejected")
						}
						r := legacyParseResult(t, subject.value)
						finalizeDataflow(r, newTestParseBudget(t))
						flow := r.Dataflow
						if tc.fact.series.foreign {
							flow = r.BindingGraph.Invocations[0].Body.Dataflow
						}
						found := false
						for i := range flow.Bindings {
							b := &flow.Bindings[i]
							if b.ID == stage.BindingIDs[0] {
								found = true
								if mutation == "expression" {
									b.Expression = "bin(Value,99)"
								} else {
									b.InputScopeID = stage.OutputScopeID
								}
							}
						}
						if !found {
							t.Fatal("missing checked mutation target")
						}
						metadataBudgetFailure(t, "dataflow source unavailable", func() { finalizeDataflow(r, newTestParseBudget(t)) })
					})
				}
			})
		})
	}
}
