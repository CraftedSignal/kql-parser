package kql

import (
	"reflect"
	"slices"
	"testing"
)

// Independently authored root facts9bbcc4a4 precede tests and product. Lost ordered
// expressions/row occurrences, wrong actual owners, partial publication, typed
// caller provenance and uncharged vector growth must fail. No group evaluation.
type arithmeticGroupCase struct {
	series numericDefaultSeriesCase
	groups [][]string
}

func arithmeticGroupSeriesCases() []arithmeticGroupCase {
	return []arithmeticGroupCase{
		{numericDefaultSeriesCase{"core/main/arithmetic-first/simple/count", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=count() on Axis step 1 by Bucket=G+1,Other=H | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by Bucket=G+1,Other=H", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Other", "H"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-first/simple/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=G+1,Other=H | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by Bucket=G+1,Other=H", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Other", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-first/simple/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis step 1 by Bucket=G+1,Other=H | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis step 1 by Bucket=G+1,Other=H", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Other", "H"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-first/simple/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V+2) on Axis step 1 by Bucket=G+1,Other=H | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis step 1 by Bucket=G+1,Other=H", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Other", "H"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-first/parenthesized/count", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=count() on Axis step 1 by Bucket=(G+1)*2,Other=H | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by Bucket=(G+1)*2,Other=H", []makeSeriesExpectedOutput{{"Bucket", "(G+1)*2"}, {"Other", "H"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-first/parenthesized/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=(G+1)*2,Other=H | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by Bucket=(G+1)*2,Other=H", []makeSeriesExpectedOutput{{"Bucket", "(G+1)*2"}, {"Other", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-first/parenthesized/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis step 1 by Bucket=(G+1)*2,Other=H | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis step 1 by Bucket=(G+1)*2,Other=H", []makeSeriesExpectedOutput{{"Bucket", "(G+1)*2"}, {"Other", "H"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-first/parenthesized/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V+2) on Axis step 1 by Bucket=(G+1)*2,Other=H | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis step 1 by Bucket=(G+1)*2,Other=H", []makeSeriesExpectedOutput{{"Bucket", "(G+1)*2"}, {"Other", "H"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-first/repeat/count", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=count() on Axis step 1 by Bucket=G+G,Other=H | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by Bucket=G+G,Other=H", []makeSeriesExpectedOutput{{"Bucket", "G+G"}, {"Other", "H"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G", "G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-first/repeat/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=G+G,Other=H | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by Bucket=G+G,Other=H", []makeSeriesExpectedOutput{{"Bucket", "G+G"}, {"Other", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G", "G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-first/repeat/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis step 1 by Bucket=G+G,Other=H | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis step 1 by Bucket=G+G,Other=H", []makeSeriesExpectedOutput{{"Bucket", "G+G"}, {"Other", "H"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G", "G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-first/repeat/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V+2) on Axis step 1 by Bucket=G+G,Other=H | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis step 1 by Bucket=G+G,Other=H", []makeSeriesExpectedOutput{{"Bucket", "G+G"}, {"Other", "H"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G", "G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-first/unary/count", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=count() on Axis step 1 by Bucket=-G,Other=H | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by Bucket=-G,Other=H", []makeSeriesExpectedOutput{{"Bucket", "-G"}, {"Other", "H"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-first/unary/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=-G,Other=H | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by Bucket=-G,Other=H", []makeSeriesExpectedOutput{{"Bucket", "-G"}, {"Other", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-first/unary/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis step 1 by Bucket=-G,Other=H | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis step 1 by Bucket=-G,Other=H", []makeSeriesExpectedOutput{{"Bucket", "-G"}, {"Other", "H"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-first/unary/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V+2) on Axis step 1 by Bucket=-G,Other=H | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis step 1 by Bucket=-G,Other=H", []makeSeriesExpectedOutput{{"Bucket", "-G"}, {"Other", "H"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-last/simple/count", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=count() on Axis step 1 by Other=H,Bucket=G+1 | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by Other=H,Bucket=G+1", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "G+1"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-last/simple/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Other=H,Bucket=G+1 | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by Other=H,Bucket=G+1", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "G+1"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-last/simple/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis step 1 by Other=H,Bucket=G+1 | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis step 1 by Other=H,Bucket=G+1", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "G+1"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-last/simple/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V+2) on Axis step 1 by Other=H,Bucket=G+1 | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis step 1 by Other=H,Bucket=G+1", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "G+1"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-last/parenthesized/count", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=count() on Axis step 1 by Other=H,Bucket=(G+1)*2 | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by Other=H,Bucket=(G+1)*2", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "(G+1)*2"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-last/parenthesized/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Other=H,Bucket=(G+1)*2 | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by Other=H,Bucket=(G+1)*2", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "(G+1)*2"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-last/parenthesized/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis step 1 by Other=H,Bucket=(G+1)*2 | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis step 1 by Other=H,Bucket=(G+1)*2", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "(G+1)*2"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-last/parenthesized/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V+2) on Axis step 1 by Other=H,Bucket=(G+1)*2 | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis step 1 by Other=H,Bucket=(G+1)*2", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "(G+1)*2"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-last/repeat/count", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=count() on Axis step 1 by Other=H,Bucket=G+G | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by Other=H,Bucket=G+G", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "G+G"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G", "G"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-last/repeat/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Other=H,Bucket=G+G | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by Other=H,Bucket=G+G", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "G+G"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G", "G"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-last/repeat/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis step 1 by Other=H,Bucket=G+G | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis step 1 by Other=H,Bucket=G+G", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "G+G"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G", "G"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-last/repeat/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V+2) on Axis step 1 by Other=H,Bucket=G+G | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis step 1 by Other=H,Bucket=G+G", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "G+G"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G", "G"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-last/unary/count", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=count() on Axis step 1 by Other=H,Bucket=-G | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by Other=H,Bucket=-G", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "-G"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-last/unary/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Other=H,Bucket=-G | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by Other=H,Bucket=-G", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "-G"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-last/unary/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis step 1 by Other=H,Bucket=-G | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis step 1 by Other=H,Bucket=-G", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "-G"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G"}}},
		{numericDefaultSeriesCase{"core/main/arithmetic-last/unary/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V+2) on Axis step 1 by Other=H,Bucket=-G | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis step 1 by Other=H,Bucket=-G", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "-G"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-first/simple/count", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=count() on Axis in range(0,10,1) by Bucket=G+1,Other=H | project Series | where Series == 1", "make-series Series=count() on Axis in range(0,10,1) by Bucket=G+1,Other=H", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Other", "H"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-first/simple/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,1) by Bucket=G+1,Other=H | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(0,10,1) by Bucket=G+1,Other=H", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Other", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-first/simple/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Bucket=G+1,Other=H | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Bucket=G+1,Other=H", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Other", "H"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-first/simple/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V+2) on Axis in range(0,10,1) by Bucket=G+1,Other=H | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis in range(0,10,1) by Bucket=G+1,Other=H", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Other", "H"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-first/parenthesized/count", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=count() on Axis in range(0,10,1) by Bucket=(G+1)*2,Other=H | project Series | where Series == 1", "make-series Series=count() on Axis in range(0,10,1) by Bucket=(G+1)*2,Other=H", []makeSeriesExpectedOutput{{"Bucket", "(G+1)*2"}, {"Other", "H"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-first/parenthesized/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,1) by Bucket=(G+1)*2,Other=H | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(0,10,1) by Bucket=(G+1)*2,Other=H", []makeSeriesExpectedOutput{{"Bucket", "(G+1)*2"}, {"Other", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-first/parenthesized/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Bucket=(G+1)*2,Other=H | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Bucket=(G+1)*2,Other=H", []makeSeriesExpectedOutput{{"Bucket", "(G+1)*2"}, {"Other", "H"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-first/parenthesized/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V+2) on Axis in range(0,10,1) by Bucket=(G+1)*2,Other=H | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis in range(0,10,1) by Bucket=(G+1)*2,Other=H", []makeSeriesExpectedOutput{{"Bucket", "(G+1)*2"}, {"Other", "H"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-first/repeat/count", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=count() on Axis in range(0,10,1) by Bucket=G+G,Other=H | project Series | where Series == 1", "make-series Series=count() on Axis in range(0,10,1) by Bucket=G+G,Other=H", []makeSeriesExpectedOutput{{"Bucket", "G+G"}, {"Other", "H"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G", "G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-first/repeat/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,1) by Bucket=G+G,Other=H | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(0,10,1) by Bucket=G+G,Other=H", []makeSeriesExpectedOutput{{"Bucket", "G+G"}, {"Other", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G", "G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-first/repeat/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Bucket=G+G,Other=H | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Bucket=G+G,Other=H", []makeSeriesExpectedOutput{{"Bucket", "G+G"}, {"Other", "H"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G", "G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-first/repeat/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V+2) on Axis in range(0,10,1) by Bucket=G+G,Other=H | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis in range(0,10,1) by Bucket=G+G,Other=H", []makeSeriesExpectedOutput{{"Bucket", "G+G"}, {"Other", "H"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G", "G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-first/unary/count", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=count() on Axis in range(0,10,1) by Bucket=-G,Other=H | project Series | where Series == 1", "make-series Series=count() on Axis in range(0,10,1) by Bucket=-G,Other=H", []makeSeriesExpectedOutput{{"Bucket", "-G"}, {"Other", "H"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-first/unary/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,1) by Bucket=-G,Other=H | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(0,10,1) by Bucket=-G,Other=H", []makeSeriesExpectedOutput{{"Bucket", "-G"}, {"Other", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-first/unary/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Bucket=-G,Other=H | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Bucket=-G,Other=H", []makeSeriesExpectedOutput{{"Bucket", "-G"}, {"Other", "H"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-first/unary/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V+2) on Axis in range(0,10,1) by Bucket=-G,Other=H | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis in range(0,10,1) by Bucket=-G,Other=H", []makeSeriesExpectedOutput{{"Bucket", "-G"}, {"Other", "H"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-last/simple/count", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=count() on Axis in range(0,10,1) by Other=H,Bucket=G+1 | project Series | where Series == 1", "make-series Series=count() on Axis in range(0,10,1) by Other=H,Bucket=G+1", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "G+1"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-last/simple/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,1) by Other=H,Bucket=G+1 | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(0,10,1) by Other=H,Bucket=G+1", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "G+1"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-last/simple/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Other=H,Bucket=G+1 | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Other=H,Bucket=G+1", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "G+1"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-last/simple/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V+2) on Axis in range(0,10,1) by Other=H,Bucket=G+1 | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis in range(0,10,1) by Other=H,Bucket=G+1", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "G+1"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-last/parenthesized/count", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=count() on Axis in range(0,10,1) by Other=H,Bucket=(G+1)*2 | project Series | where Series == 1", "make-series Series=count() on Axis in range(0,10,1) by Other=H,Bucket=(G+1)*2", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "(G+1)*2"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-last/parenthesized/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,1) by Other=H,Bucket=(G+1)*2 | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(0,10,1) by Other=H,Bucket=(G+1)*2", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "(G+1)*2"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-last/parenthesized/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Other=H,Bucket=(G+1)*2 | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Other=H,Bucket=(G+1)*2", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "(G+1)*2"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-last/parenthesized/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V+2) on Axis in range(0,10,1) by Other=H,Bucket=(G+1)*2 | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis in range(0,10,1) by Other=H,Bucket=(G+1)*2", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "(G+1)*2"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-last/repeat/count", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=count() on Axis in range(0,10,1) by Other=H,Bucket=G+G | project Series | where Series == 1", "make-series Series=count() on Axis in range(0,10,1) by Other=H,Bucket=G+G", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "G+G"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G", "G"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-last/repeat/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,1) by Other=H,Bucket=G+G | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(0,10,1) by Other=H,Bucket=G+G", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "G+G"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G", "G"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-last/repeat/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Other=H,Bucket=G+G | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Other=H,Bucket=G+G", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "G+G"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G", "G"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-last/repeat/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V+2) on Axis in range(0,10,1) by Other=H,Bucket=G+G | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis in range(0,10,1) by Other=H,Bucket=G+G", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "G+G"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G", "G"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-last/unary/count", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=count() on Axis in range(0,10,1) by Other=H,Bucket=-G | project Series | where Series == 1", "make-series Series=count() on Axis in range(0,10,1) by Other=H,Bucket=-G", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "-G"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-last/unary/sum", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,1) by Other=H,Bucket=-G | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(0,10,1) by Other=H,Bucket=-G", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "-G"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-last/unary/sumif", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Other=H,Bucket=-G | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by Other=H,Bucket=-G", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "-G"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G"}}},
		{numericDefaultSeriesCase{"core/range/arithmetic-last/unary/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:real,H:string)[] | make-series Series=sum(V+2) on Axis in range(0,10,1) by Other=H,Bucket=-G | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis in range(0,10,1) by Other=H,Bucket=-G", []makeSeriesExpectedOutput{{"Other", "H"}, {"Bucket", "-G"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false}, [][]string{[]string{"H"}, []string{"G"}}},
		{numericDefaultSeriesCase{"operators/0", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=1+G | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by Bucket=1+G", []makeSeriesExpectedOutput{{"Bucket", "1+G"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"operators/1", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=G-1 | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by Bucket=G-1", []makeSeriesExpectedOutput{{"Bucket", "G-1"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"operators/2", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=1-G | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by Bucket=1-G", []makeSeriesExpectedOutput{{"Bucket", "1-G"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"operators/3", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=G*2 | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by Bucket=G*2", []makeSeriesExpectedOutput{{"Bucket", "G*2"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"operators/4", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=2*G | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by Bucket=2*G", []makeSeriesExpectedOutput{{"Bucket", "2*G"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"operators/5", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=G/2 | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by Bucket=G/2", []makeSeriesExpectedOutput{{"Bucket", "G/2"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"operators/6", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=2/G | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by Bucket=2/G", []makeSeriesExpectedOutput{{"Bucket", "2/G"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"operators/7", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=G%2 | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by Bucket=G%2", []makeSeriesExpectedOutput{{"Bucket", "G%2"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"operators/8", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=2%G | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by Bucket=2%G", []makeSeriesExpectedOutput{{"Bucket", "2%G"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"operators/9", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=+G | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by Bucket=+G", []makeSeriesExpectedOutput{{"Bucket", "+G"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"operators/10", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=--G | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by Bucket=--G", []makeSeriesExpectedOutput{{"Bucket", "--G"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"operators/11", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=((+G-1)/2)%3 | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by Bucket=((+G-1)/2)%3", []makeSeriesExpectedOutput{{"Bucket", "((+G-1)/2)%3"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"constant/0", "datatable(Axis:long,V:real)[] | make-series Series=sum(V) on Axis step 1 by C=0 | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by C=0", []makeSeriesExpectedOutput{{"C", "0"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis"}, []string{}, true, false}, [][]string{[]string{}}},
		{numericDefaultSeriesCase{"constant/1", "datatable(Axis:long,V:real)[] | make-series Series=sum(V) on Axis step 1 by C=1 | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by C=1", []makeSeriesExpectedOutput{{"C", "1"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis"}, []string{}, true, false}, [][]string{[]string{}}},
		{numericDefaultSeriesCase{"constant/2", "datatable(Axis:long,V:real)[] | make-series Series=sum(V) on Axis step 1 by C=0L | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by C=0L", []makeSeriesExpectedOutput{{"C", "0L"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis"}, []string{}, true, false}, [][]string{[]string{}}},
		{numericDefaultSeriesCase{"constant/3", "datatable(Axis:long,V:real)[] | make-series Series=sum(V) on Axis step 1 by C=1l | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by C=1l", []makeSeriesExpectedOutput{{"C", "1l"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis"}, []string{}, true, false}, [][]string{[]string{}}},
		{numericDefaultSeriesCase{"constant/4", "datatable(Axis:long,V:real)[] | make-series Series=sum(V) on Axis step 1 by C=.5 | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by C=.5", []makeSeriesExpectedOutput{{"C", ".5"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis"}, []string{}, true, false}, [][]string{[]string{}}},
		{numericDefaultSeriesCase{"constant/5", "datatable(Axis:long,V:real)[] | make-series Series=sum(V) on Axis step 1 by C=1e2 | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by C=1e2", []makeSeriesExpectedOutput{{"C", "1e2"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis"}, []string{}, true, false}, [][]string{[]string{}}},
		{numericDefaultSeriesCase{"constant/6", "datatable(Axis:long,V:real)[] | make-series Series=sum(V) on Axis step 1 by C=0x1 | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by C=0x1", []makeSeriesExpectedOutput{{"C", "0x1"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis"}, []string{}, true, false}, [][]string{[]string{}}},
		{numericDefaultSeriesCase{"constant/7", "datatable(Axis:long,V:real)[] | make-series Series=sum(V) on Axis step 1 by C=1+2*3 | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by C=1+2*3", []makeSeriesExpectedOutput{{"C", "1+2*3"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis"}, []string{}, true, false}, [][]string{[]string{}}},
		{numericDefaultSeriesCase{"constant/8", "datatable(Axis:long,V:real)[] | make-series Series=sum(V) on Axis step 1 by C=-1 | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by C=-1", []makeSeriesExpectedOutput{{"C", "-1"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis"}, []string{}, true, false}, [][]string{[]string{}}},
		{numericDefaultSeriesCase{"constant/9", "datatable(Axis:long,V:real)[] | make-series Series=sum(V) on Axis step 1 by C=+(1) | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by C=+(1)", []makeSeriesExpectedOutput{{"C", "+(1)"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis"}, []string{}, true, false}, [][]string{[]string{}}},
		{numericDefaultSeriesCase{"constant/10", "datatable(Axis:long,V:real)[] | make-series Series=sum(V) on Axis step 1 by C=(1+2) | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by C=(1+2)", []makeSeriesExpectedOutput{{"C", "(1+2)"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis"}, []string{}, true, false}, [][]string{[]string{}}},
		{numericDefaultSeriesCase{"constant/11", "datatable(Axis:long,V:real)[] | make-series Series=sum(V) on Axis step 1 by C=0e10 | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by C=0e10", []makeSeriesExpectedOutput{{"C", "0e10"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis"}, []string{}, true, false}, [][]string{[]string{}}},
		{numericDefaultSeriesCase{"length/3", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by A=G+1,B=Q-2,H | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by A=G+1,B=Q-2,H", []makeSeriesExpectedOutput{{"A", "G+1"}, {"B", "Q-2"}, {"H", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "Q", "H"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"Q"}, []string{"H"}}},
		{numericDefaultSeriesCase{"length/4", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,1) by A=G+1,B=Q-2,C=G*Q,D=0 | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(0,10,1) by A=G+1,B=Q-2,C=G*Q,D=0", []makeSeriesExpectedOutput{{"A", "G+1"}, {"B", "Q-2"}, {"C", "G*Q"}, {"D", "0"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "Q"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"Q"}, []string{"G", "Q"}, []string{}}},
		{numericDefaultSeriesCase{"length/8", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by A=G+1,B=Q-2,C=G*Q,D=G+G,E=(G+Q)/2,F=0,GOut=+G,HOut=H | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by A=G+1,B=Q-2,C=G*Q,D=G+G,E=(G+Q)/2,F=0,GOut=+G,HOut=H", []makeSeriesExpectedOutput{{"A", "G+1"}, {"B", "Q-2"}, {"C", "G*Q"}, {"D", "G+G"}, {"E", "(G+Q)/2"}, {"F", "0"}, {"GOut", "+G"}, {"HOut", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "Q", "H"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"Q"}, []string{"G", "Q"}, []string{"G", "G"}, []string{"G", "Q"}, []string{}, []string{"G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"aliases/repeated-expression", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by A=G+1,B=G+1 | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by A=G+1,B=G+1", []makeSeriesExpectedOutput{{"A", "G+1"}, {"B", "G+1"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"G"}}},
		{numericDefaultSeriesCase{"aliases/same-upstream", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by G=Q+1,Q=G+2 | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by G=Q+1,Q=G+2", []makeSeriesExpectedOutput{{"G", "Q+1"}, {"Q", "G+2"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "Q", "G"}, []string{}, true, false}, [][]string{[]string{"Q"}, []string{"G"}}},
		{numericDefaultSeriesCase{"aliases/bare-mixture", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by G,Bucket=G+1 | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by G,Bucket=G+1", []makeSeriesExpectedOutput{{"G", "G"}, {"Bucket", "G+1"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"G"}}},
		{numericDefaultSeriesCase{"aliases/quoted-output-and-input", "datatable(Axis:long,V:real,Flag:bool,['G value']:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by ['Bucket out']=['G value']+1,Other=H | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by ['Bucket out']=['G value']+1,Other=H", []makeSeriesExpectedOutput{{"Bucket out", "['G value']+1"}, {"Other", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G value", "H"}, []string{}, true, false}, [][]string{[]string{"G value"}, []string{"H"}}},
		{numericDefaultSeriesCase{"aliases/quoted-simple-input", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=['G']+1,Other=['H'] | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by Bucket=['G']+1,Other=['H']", []makeSeriesExpectedOutput{{"Bucket", "['G']+1"}, {"Other", "['H']"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false}, [][]string{[]string{"G"}, []string{"H"}}},
		{numericDefaultSeriesCase{"trivia/internal", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=G /* operator */ + 1 | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by Bucket=G /* operator */ + 1", []makeSeriesExpectedOutput{{"Bucket", "G /* operator */ + 1"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"trivia/outer", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by /* alias */ Bucket /* assign */ = /* before */ G+1 /* after */ | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by /* alias */ Bucket /* assign */ = /* before */ G+1 /* after */", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"metric/min", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=min(V) on Axis step 1 by Bucket=G+1 | project Series | where Series == 1", "make-series Series=min(V) on Axis step 1 by Bucket=G+1", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Series", "min(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"metric/max", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=max(V) on Axis step 1 by Bucket=G+1 | project Series | where Series == 1", "make-series Series=max(V) on Axis step 1 by Bucket=G+1", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Series", "max(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"metric/avg", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=avg(V) on Axis step 1 by Bucket=G+1 | project Series | where Series == 1", "make-series Series=avg(V) on Axis step 1 by Bucket=G+1", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Series", "avg(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"metric/dcount", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=dcount(V) on Axis step 1 by Bucket=G+1 | project Series | where Series == 1", "make-series Series=dcount(V) on Axis step 1 by Bucket=G+1", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Series", "dcount(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"metric/stdev", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=stdev(V) on Axis step 1 by Bucket=G+1 | project Series | where Series == 1", "make-series Series=stdev(V) on Axis step 1 by Bucket=G+1", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Series", "stdev(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"metric/variance", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=variance(V) on Axis step 1 by Bucket=G+1 | project Series | where Series == 1", "make-series Series=variance(V) on Axis step 1 by Bucket=G+1", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Series", "variance(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"metric/variancep", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=variancep(V) on Axis step 1 by Bucket=G+1 | project Series | where Series == 1", "make-series Series=variancep(V) on Axis step 1 by Bucket=G+1", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Series", "variancep(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"metric/countif", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=countif(Flag) on Axis step 1 by Bucket=G+1 | project Series | where Series == 1", "make-series Series=countif(Flag) on Axis step 1 by Bucket=G+1", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Series", "countif(Flag)"}, {"Axis", "Axis"}}, []string{"Flag", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"metric/avgif", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=avgif(V,Flag) on Axis step 1 by Bucket=G+1 | project Series | where Series == 1", "make-series Series=avgif(V,Flag) on Axis step 1 by Bucket=G+1", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Series", "avgif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"metric/minif", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=minif(V,Flag) on Axis step 1 by Bucket=G+1 | project Series | where Series == 1", "make-series Series=minif(V,Flag) on Axis step 1 by Bucket=G+1", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Series", "minif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"metric/maxif", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=maxif(V,Flag) on Axis step 1 by Bucket=G+1 | project Series | where Series == 1", "make-series Series=maxif(V,Flag) on Axis step 1 by Bucket=G+1", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Series", "maxif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"metric/dcountif", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=dcountif(V,Flag) on Axis step 1 by Bucket=G+1 | project Series | where Series == 1", "make-series Series=dcountif(V,Flag) on Axis step 1 by Bucket=G+1", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Series", "dcountif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"metric/varianceif", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=varianceif(V,Flag) on Axis step 1 by Bucket=G+1 | project Series | where Series == 1", "make-series Series=varianceif(V,Flag) on Axis step 1 by Bucket=G+1", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Series", "varianceif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"metric/variancepif", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=variancepif(V,Flag) on Axis step 1 by Bucket=G+1 | project Series | where Series == 1", "make-series Series=variancepif(V,Flag) on Axis step 1 by Bucket=G+1", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Series", "variancepif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"roles/row-before-scalar", "let G=7; datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=G+1 | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by Bucket=G+1", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"roles/symbolic-open", "T | make-series Series=sum(V) on Axis step 1 by Bucket=G+1 | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by Bucket=G+1", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{"T"}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"neighbors/main-default-zero", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) default=0 on Axis from 0 to 10 step 1L by C=0 | project Series | where Series == 1", "make-series Series=sum(V) default=0 on Axis from 0 to 10 step 1L by C=0", []makeSeriesExpectedOutput{{"C", "0"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis"}, []string{}, true, false}, [][]string{[]string{}}},
		{numericDefaultSeriesCase{"neighbors/range-real-step", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,.5) by Bucket=G+1 | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(0,10,.5) by Bucket=G+1", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, true, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"roles/foreign", "let F=(X:(T:datetime,Value:real,Flag:bool,Host:string)){X | make-series Series=sumif(Value,Flag) on T step 1h by Bucket=Value+1,Other=Host}; F((datatable(T:datetime,Value:real,Flag:bool,Host:string)[])) | project Series | where Series == 1", "make-series Series=sumif(Value,Flag) on T step 1h by Bucket=Value+1,Other=Host", []makeSeriesExpectedOutput{{"Bucket", "Value+1"}, {"Other", "Host"}, {"Series", "sumif(Value,Flag)"}, {"T", "T"}}, []string{"Value", "Flag", "T", "Host"}, []string{}, true, true}, [][]string{[]string{"Value"}, []string{"Host"}}},
	}
}

func arithmeticGroupHistoricalCases() []arithmeticGroupCase {
	return []arithmeticGroupCase{
		{numericDefaultSeriesCase{"make_series_lineage_test.go/complex_group", "T | make-series Series=sum(V) on TS step 1h by GroupAlias=G+1", "make-series Series=sum(V) on TS step 1h by GroupAlias=G+1", []makeSeriesExpectedOutput{{"GroupAlias", "G+1"}, {"Series", "sum(V)"}, {"TS", "TS"}}, []string{"V", "TS", "G"}, []string{"T"}, false, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"make_series_count_lineage_test.go/complex_group", "T | make-series Series=count() on TS step 1h by GroupAlias=G+1", "make-series Series=count() on TS step 1h by GroupAlias=G+1", []makeSeriesExpectedOutput{{"GroupAlias", "G+1"}, {"Series", "count()"}, {"TS", "TS"}}, []string{"TS", "G"}, []string{"T"}, false, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"make_series_avg_lineage_test.go/computed-group", "T | make-series Mean=avg(V) on TS step 1h by Group=G+1", "make-series Mean=avg(V) on TS step 1h by Group=G+1", []makeSeriesExpectedOutput{{"Group", "G+1"}, {"Mean", "avg(V)"}, {"TS", "TS"}}, []string{"V", "TS", "G"}, []string{"T"}, false, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"make_series_numeric_lineage_test.go/computed-group/dcount", "T | make-series Metric=dcount(V) on TS step 1h by Group=G+1", "make-series Metric=dcount(V) on TS step 1h by Group=G+1", []makeSeriesExpectedOutput{{"Group", "G+1"}, {"Metric", "dcount(V)"}, {"TS", "TS"}}, []string{"V", "TS", "G"}, []string{"T"}, false, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"make_series_numeric_lineage_test.go/computed-group/stdev", "T | make-series Metric=stdev(V) on TS step 1h by Group=G+1", "make-series Metric=stdev(V) on TS step 1h by Group=G+1", []makeSeriesExpectedOutput{{"Group", "G+1"}, {"Metric", "stdev(V)"}, {"TS", "TS"}}, []string{"V", "TS", "G"}, []string{"T"}, false, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"make_series_numeric_lineage_test.go/computed-group/variance", "T | make-series Metric=variance(V) on TS step 1h by Group=G+1", "make-series Metric=variance(V) on TS step 1h by Group=G+1", []makeSeriesExpectedOutput{{"Group", "G+1"}, {"Metric", "variance(V)"}, {"TS", "TS"}}, []string{"V", "TS", "G"}, []string{"T"}, false, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"make_series_numeric_lineage_test.go/computed-group/variancep", "T | make-series Metric=variancep(V) on TS step 1h by Group=G+1", "make-series Metric=variancep(V) on TS step 1h by Group=G+1", []makeSeriesExpectedOutput{{"Group", "G+1"}, {"Metric", "variancep(V)"}, {"TS", "TS"}}, []string{"V", "TS", "G"}, []string{"T"}, false, false}, [][]string{[]string{"G"}}},
		{numericDefaultSeriesCase{"make_series_arithmetic_lineage_test.go/role-12", "T | make-series Total=sum(V+1) on Ts step 1h by Team=G+1", "make-series Total=sum(V+1) on Ts step 1h by Team=G+1", []makeSeriesExpectedOutput{{"Team", "G+1"}, {"Total", "sum(V+1)"}, {"Ts", "Ts"}}, []string{"V", "Ts", "G"}, []string{"T"}, false, false}, [][]string{[]string{"G"}}},
	}
}

type arithmeticGroupCallerCase struct {
	series numericDefaultSeriesCase
	want   makeSeriesCallerExpectation
}

func arithmeticGroupCallerCases() []arithmeticGroupCallerCase {
	return []arithmeticGroupCallerCase{
		{numericDefaultSeriesCase{"main-single", "datatable(Axis:long,V:real,G:long,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=G+1 | project Bucket | where Bucket == 2", "make-series Series=sum(V) on Axis step 1 by Bucket=G+1", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G"}, []string{}, false, false}, makeSeriesCallerExpectation{projectSource: "project Bucket", whereSource: "where Bucket == 2", fields: []string{"Bucket"}, leaves: []makeSeriesCallerLeaf{{0, Operand{Kind: OperandNumber, Source: "2", Value: "2"}}}, tree: &ConditionExpression{Operator: BooleanCondition, ConditionIndex: 0}}},
		{numericDefaultSeriesCase{"main-multiple", "datatable(Axis:long,V:real,G:long,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=G+1,Other=H | project Bucket,Other | where Bucket == 2 and Other == 'a'", "make-series Series=sum(V) on Axis step 1 by Bucket=G+1,Other=H", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Other", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, false, false}, makeSeriesCallerExpectation{projectSource: "project Bucket,Other", whereSource: "where Bucket == 2 and Other == 'a'", fields: []string{"Bucket", "Other"}, leaves: []makeSeriesCallerLeaf{{0, Operand{Kind: OperandNumber, Source: "2", Value: "2"}}, {1, Operand{Kind: OperandString, Source: "'a'", Value: "a"}}}, tree: &ConditionExpression{Operator: BooleanAnd, Children: []*ConditionExpression{&ConditionExpression{Operator: BooleanCondition, ConditionIndex: 0}, &ConditionExpression{Operator: BooleanCondition, ConditionIndex: 1}}}}},
		{numericDefaultSeriesCase{"range-multiple", "datatable(Axis:long,V:real,G:long,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,1) by Bucket=G+1,Other=H | project Bucket,Other | where Bucket == 2 and Other == 'a'", "make-series Series=sum(V) on Axis in range(0,10,1) by Bucket=G+1,Other=H", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Other", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, false, false}, makeSeriesCallerExpectation{projectSource: "project Bucket,Other", whereSource: "where Bucket == 2 and Other == 'a'", fields: []string{"Bucket", "Other"}, leaves: []makeSeriesCallerLeaf{{0, Operand{Kind: OperandNumber, Source: "2", Value: "2"}}, {1, Operand{Kind: OperandString, Source: "'a'", Value: "a"}}}, tree: &ConditionExpression{Operator: BooleanAnd, Children: []*ConditionExpression{&ConditionExpression{Operator: BooleanCondition, ConditionIndex: 0}, &ConditionExpression{Operator: BooleanCondition, ConditionIndex: 1}}}}},
		{numericDefaultSeriesCase{"main-reversed-projection", "datatable(Axis:long,V:real,G:long,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=G+1,Other=H | project Other,Bucket | where Bucket == 2 and Other == 'a'", "make-series Series=sum(V) on Axis step 1 by Bucket=G+1,Other=H", []makeSeriesExpectedOutput{{"Bucket", "G+1"}, {"Other", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, false, false}, makeSeriesCallerExpectation{projectSource: "project Other,Bucket", whereSource: "where Bucket == 2 and Other == 'a'", fields: []string{"Other", "Bucket"}, leaves: []makeSeriesCallerLeaf{{1, Operand{Kind: OperandNumber, Source: "2", Value: "2"}}, {0, Operand{Kind: OperandString, Source: "'a'", Value: "a"}}}, tree: &ConditionExpression{Operator: BooleanAnd, Children: []*ConditionExpression{&ConditionExpression{Operator: BooleanCondition, ConditionIndex: 0}, &ConditionExpression{Operator: BooleanCondition, ConditionIndex: 1}}}}},
		{numericDefaultSeriesCase{"foreign-mixed", "let F=(X:(T:datetime,Value:real,Flag:bool,Host:string)){X | make-series Series=sumif(Value,Flag) on T step 1h by Bucket=Value+1,Other=Host}; F((datatable(T:datetime,Value:real,Flag:bool,Host:string)[])) | project Bucket,Other | where Bucket == 2 and Other == 'a'", "make-series Series=sumif(Value,Flag) on T step 1h by Bucket=Value+1,Other=Host", []makeSeriesExpectedOutput{{"Bucket", "Value+1"}, {"Other", "Host"}, {"Series", "sumif(Value,Flag)"}, {"T", "T"}}, []string{"Value", "Flag", "T", "Host"}, []string{}, false, true}, makeSeriesCallerExpectation{projectSource: "project Bucket,Other", whereSource: "where Bucket == 2 and Other == 'a'", fields: []string{"Bucket", "Other"}, leaves: []makeSeriesCallerLeaf{{0, Operand{Kind: OperandNumber, Source: "2", Value: "2"}}, {1, Operand{Kind: OperandString, Source: "'a'", Value: "a"}}}, tree: &ConditionExpression{Operator: BooleanAnd, Children: []*ConditionExpression{&ConditionExpression{Operator: BooleanCondition, ConditionIndex: 0}, &ConditionExpression{Operator: BooleanCondition, ConditionIndex: 1}}}}},
	}
}

func arithmeticGroupExcludedCases() []struct {
	name, query string
	malformed   bool
} {
	return []struct {
		name, query string
		malformed   bool
	}{
		{"excluded/call", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=abs(G)", false},
		{"excluded/bin", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=bin(G,1)", false},
		{"excluded/string-call", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=tostring(G)", false},
		{"excluded/member", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=G.member", false},
		{"excluded/index", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=G[0]", false},
		{"excluded/string-operand", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=G+'1'", false},
		{"excluded/bool-operand", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=G+true", false},
		{"excluded/comparison", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=G>1", false},
		{"excluded/logical", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=G and Q", false},
		{"excluded/automatic", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by G+1", false},
		{"excluded/duplicate", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=G+1,Bucket=Q+1", false},
		{"excluded/decoded-duplicate", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=G+1,['Bucket']=Q+1", false},
		{"excluded/metric-collision", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Series=G+1", false},
		{"excluded/axis-collision", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Axis=G+1", false},
		{"excluded/read-new-alias", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by New=G+1,Other=New+1", false},
		{"excluded/missing-leaf", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=Missing+1", false},
		{"excluded/one-of-two-missing", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=G+Missing", false},
		{"excluded/repeated-missing", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=Missing+Missing", false},
		{"malformed/missing-operand", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=G+", true},
		{"malformed/leading-multiply", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=*G", true},
		{"malformed/empty-parentheses", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=()", true},
		{"malformed/unbalanced-open", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=(G+1", true},
		{"malformed/unbalanced-close", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=G+1)", true},
		{"malformed/internal-comma", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=(G,1)", true},
		{"malformed/empty-alias-value", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=", true},
		{"malformed/double-comma", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=G+1,,Other=H", true},
		{"malformed/trailing-comma", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=G+1,", true},
		{"malformed/chained-assignment", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 1 by Bucket=Other=G+1", true},
		{"excluded/scalar-only", "let G=7; datatable(Axis:long,V:real)[] | make-series Series=sum(V) on Axis step 1 by Bucket=G+1", false},
		{"excluded/projected-away", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | project Axis,V,H | make-series Series=sum(V) on Axis step 1 by Bucket=G+1", false},
		{"excluded/opaque-upstream", "T | evaluate opaque() | make-series Series=sum(V) on Axis step 1 by Bucket=G+1", false},
		{"neighbors/zero-step", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step 0 by Bucket=G+1", false},
		{"neighbors/signed-step", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis step -1 by Bucket=G+1", false},
		{"neighbors/computed-axis", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis+1 step 1 by Bucket=G+1", false},
		{"neighbors/computed-bound", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) on Axis from G+1 to 10 step 1 by Bucket=G+1", false},
		{"neighbors/signed-default", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=sum(V) default=-1 on Axis step 1 by Bucket=G+1", false},
		{"neighbors/unknown-callee", "datatable(Axis:long,V:real,Flag:bool,G:real,Q:real,H:string)[] | make-series Series=median(V) on Axis step 1 by Bucket=G+1", false},
	}
}

// Reflection keeps the frozen tests compilable before groupInputs is introduced.
func arithmeticGroupCheckPlan(t *testing.T, plan makeSeriesPlan, ok bool, tc arithmeticGroupCase) {
	t.Helper()
	multipleGroupCheckPlan(t, plan, ok, tc.series)
	groups := reflect.ValueOf(plan).FieldByName("groupInputs")
	if !groups.IsValid() || groups.Kind() != reflect.Slice || groups.Len() != len(tc.groups) {
		t.Fatal("missing authored group leaf associations")
	}
	for i, want := range tc.groups {
		got := groups.Index(i)
		if got.Kind() != reflect.Slice || got.Len() != len(want) {
			t.Fatalf("group%d leaf population changed", i)
		}
		for j, name := range want {
			if got.Index(j).Kind() != reflect.String || got.Index(j).String() != name {
				t.Fatalf("group%d leaf%d changed", i, j)
			}
		}
	}
}

func arithmeticGroupCheck(t *testing.T, tc arithmeticGroupCase) {
	t.Helper()
	numericDefaultSeriesCheck(t, tc.series)
	plan, ok := makeSeriesOutputs(tc.series.source, newTestParseBudget(t))
	arithmeticGroupCheckPlan(t, plan, ok, tc)
}

func arithmeticGroupSeriesCheckPromotion(t *testing.T, query string) bool {
	t.Helper()
	for _, tc := range arithmeticGroupHistoricalCases() {
		if tc.series.query == query {
			arithmeticGroupCheck(t, tc)
			return true
		}
	}
	return false
}

func TestMakeSeriesArithmeticGroupPublicAndJSON(t *testing.T) {
	cases := arithmeticGroupSeriesCases()
	if len(cases) != 117 {
		t.Fatal("frozen standard population changed")
	}
	for _, tc := range cases {
		t.Run(tc.series.name, func(t *testing.T) { arithmeticGroupCheck(t, tc) })
	}
}
func TestMakeSeriesArithmeticGroupHistoricalAndJSON(t *testing.T) {
	cases := arithmeticGroupHistoricalCases()
	if len(cases) != 8 {
		t.Fatal("frozen history population changed")
	}
	for _, tc := range cases {
		t.Run(tc.series.name, func(t *testing.T) { arithmeticGroupCheck(t, tc) })
	}
}
func TestMakeSeriesArithmeticGroupExcludedAndJSON(t *testing.T) {
	cases := arithmeticGroupExcludedCases()
	if len(cases) != 37 {
		t.Fatal("frozen excluded population changed")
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

func arithmeticGroupCheckCaller(t *testing.T, tc arithmeticGroupCallerCase, o extremaObservation, value any) DataflowStage {
	t.Helper()
	if !slices.Equal(o.sources, tc.series.sources) {
		t.Fatal("caller source inventory changed")
	}
	owner := o.root
	if tc.series.foreign {
		if o.body == nil {
			t.Fatal("missing caller body")
		}
		owner = *o.body
	}
	stage := extremaRepresented(t, owner, tc.series.source, tc.series.outputs, false)
	if tc.series.foreign {
		conditionalCheckActualInput(t, value, owner, stage, true)
		if len(owner.conditions) != 0 {
			t.Fatal("caller filter leaked into body")
		}
	} else {
		numericDefaultGeneratedInput(t, owner.flow, stage.Inputs[0].ScopeID, tc.series.inputs)
	}
	if !makeSeriesCallerMatches(t, value, stage, tc.series.foreign, tc.want) {
		t.Fatal("authored mixed caller projection/literal/tree ownership changed")
	}
	return stage
}
func TestMakeSeriesArithmeticGroupCallerPublicAndJSON(t *testing.T) {
	cases := arithmeticGroupCallerCases()
	if len(cases) != 5 {
		t.Fatal("frozen caller population changed")
	}
	for _, tc := range cases {
		t.Run(tc.series.name, func(t *testing.T) {
			countifSeriesEach(t, tc.series.query, func(t *testing.T, o extremaObservation, value any) { arithmeticGroupCheckCaller(t, tc, o, value) })
		})
	}
}
func arithmeticGroupResourceCase(t *testing.T) arithmeticGroupCase {
	t.Helper()
	for _, tc := range arithmeticGroupSeriesCases() {
		if tc.series.name == "length/8" {
			return tc
		}
	}
	t.Fatal("missing frozen arithmetic length/8 baseline")
	return arithmeticGroupCase{}
}
func TestMakeSeriesArithmeticGroupResources(t *testing.T) {
	tc := arithmeticGroupResourceCase(t)
	arithmeticGroupCheck(t, tc)
	makeSeriesCheckResources(t, tc.series, func(t *testing.T, plan makeSeriesPlan, ok bool) { arithmeticGroupCheckPlan(t, plan, ok, tc) })
}

func TestMakeSeriesArithmeticGroupValidatorCorruptions(t *testing.T) {
	// Each mutation begins with a source-checked fresh returned typed graph.
	for _, tc := range arithmeticGroupCallerCases() {
		t.Run(tc.series.name, func(t *testing.T) {
			countifSeriesEach(t, tc.series.query, func(t *testing.T, o extremaObservation, value any) {
				stage := arithmeticGroupCheckCaller(t, tc, o, value)
				mutations := []string{"project-owner", "missing-computed", "physical-hint", "numeric-as-string", "numeric-source", "numeric-value", "condition-count"}
				if len(tc.want.fields) == 2 {
					mutations = append(mutations, "project-binding-order", "string-value", "boolean-tree")
				}
				for _, mutation := range mutations {
					t.Run(mutation, func(t *testing.T) {
						subject := makeSeriesCloneForMutation(t, value)
						r := legacyParseResult(t, subject.value)
						if !makeSeriesCallerMatches(t, subject.value, stage, tc.series.foreign, tc.want) {
							t.Fatal("pristine mutation subject rejected")
						}
						numeric, stringLeaf := -1, -1
						for i, c := range *subject.conditions {
							if c.Field == "Bucket" {
								numeric = i
							}
							if c.Field == "Other" {
								stringLeaf = i
							}
						}
						if numeric < 0 {
							t.Fatal("missing checked numeric baseline leaf")
						}
						for i := range subject.flow.Stages {
							s := &subject.flow.Stages[i]
							if s.Source == tc.want.projectSource {
								switch mutation {
								case "project-binding-order":
									s.BindingIDs[0], s.BindingIDs[1] = s.BindingIDs[1], s.BindingIDs[0]
								case "project-owner":
									queryPath, scopeID := "", stage.Inputs[0].ScopeID
									if tc.series.foreign {
										if r.BindingGraph == nil || len(r.BindingGraph.Invocations) != 1 || len(r.BindingGraph.Invocations[0].Arguments) != 1 || r.BindingGraph.Invocations[0].Arguments[0].Input == nil {
											t.Fatal("missing unique checked actual constructor reference")
										}
										actual := r.BindingGraph.Invocations[0].Arguments[0].Input
										queryPath, scopeID = actual.QueryPath, actual.ScopeID
									}
									if s.Inputs[0].QueryPath == queryPath && s.Inputs[0].ScopeID == scopeID {
										t.Fatal("project-owner corruption did not change coordinates")
									}
									s.Inputs[0].QueryPath, s.Inputs[0].ScopeID = queryPath, scopeID
								}
							}
						}
						switch mutation {
						case "missing-computed":
							(*subject.conditions)[0].IsComputed = false
						case "physical-hint":
							(*subject.conditions)[0].SourceField = "G"
						case "numeric-as-string":
							(*subject.conditions)[numeric].RHS.Kind = OperandString
							(*subject.conditions)[numeric].RHS.Source = "'2'"
						case "numeric-source":
							(*subject.conditions)[numeric].RHS.Source = "2.0"
						case "numeric-value":
							(*subject.conditions)[numeric].RHS.Value = "3"
						case "string-value":
							(*subject.conditions)[stringLeaf].RHS.Value = "b"
						case "boolean-tree":
							*subject.operator = BooleanOr
						case "condition-count":
							(*subject.conditions) = append((*subject.conditions), (*subject.conditions)[0])
						}
						if makeSeriesCallerMatches(t, subject.value, stage, tc.series.foreign, tc.want) {
							t.Fatalf("caller accepted %s", mutation)
						}
					})
				}
				if semantic, ok := value.(*SemanticQuery); ok {
					t.Run("semantic-only-rhs", func(t *testing.T) {
						clone := makeSeriesCloneForMutation(t, semantic).value.(*SemanticQuery)
						if !makeSeriesCallerMatches(t, clone, stage, tc.series.foreign, tc.want) {
							t.Fatal("pristine semantic mutation subject rejected")
						}
						leaf := clone.Expression
						if len(tc.want.leaves) > 1 {
							leaf = leaf.Children[0]
						}
						if leaf.Condition == nil || leaf.Condition.RHS == nil || leaf.Condition.RHS.Kind != OperandNumber {
							t.Fatal("missing checked embedded numeric baseline")
						}
						flat := legacyParseResult(t, clone).Conditions
						leaf.Condition.RHS.Value = "3"
						if !reflect.DeepEqual(flat, legacyParseResult(t, clone).Conditions) {
							t.Fatal("semantic mutation changed flat leaves")
						}
						if makeSeriesCallerMatches(t, clone, stage, tc.series.foreign, tc.want) {
							t.Fatal("caller accepted semantic-only RHS disagreement")
						}
					})
				}
			})
		})
	}
	t.Run("group-input-scope", func(t *testing.T) {
		tc := arithmeticGroupResourceCase(t)
		r := ExtractConditions(tc.series.query)
		stage := checkMakeSeriesPublic(t, makeSeriesPublicView{r.Errors, r.Dataflow, r.Conditions, r.Aggregations}, tc.series.source, tc.series.outputs)
		found := false
		for i := range r.Dataflow.Bindings {
			if r.Dataflow.Bindings[i].ID == stage.BindingIDs[0] {
				r.Dataflow.Bindings[i].InputScopeID = stage.OutputScopeID
				found = true
			}
		}
		if !found {
			t.Fatal("missing checked group assignment")
		}
		metadataBudgetFailure(t, "dataflow source unavailable", func() { finalizeDataflow(r, newTestParseBudget(t)) })
	})
}
