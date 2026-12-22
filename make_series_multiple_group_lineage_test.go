package kql

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Root-authored facts eee96be259e854ca5de4722d11387becce3cc0956c62ff4670b8ae7c662d5b47
// precede tests and product. Catch lost/reordered groups, alias leakage, partial
// publication, wrong actual/caller ownership, forged literals and uncharged work.
// This is source lineage only; no grouping values or backend execution is proved.
const multipleGroupBodyPath = "/binding_graph/invocations/0/body"

func multipleGroupSeriesCases() []numericDefaultSeriesCase {
	return []numericDefaultSeriesCase{
		{"core/main/GH/alias-mask-0/count", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=count() on Axis step 1 by G,H | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "H"}, []string{}, true, false},
		{"core/main/GH/alias-mask-0/sum", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by G,H | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"core/main/GH/alias-mask-0/sumif", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sumif(V,Flag) on Axis step 1 by G,H | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis step 1 by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "H"}, []string{}, true, false},
		{"core/main/GH/alias-mask-0/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V+2) on Axis step 1 by G,H | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis step 1 by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"core/main/GH/alias-mask-1/count", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=count() on Axis step 1 by GOut=G,H | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by GOut=G,H", []makeSeriesExpectedOutput{{"GOut", "G"}, {"H", "H"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "H"}, []string{}, true, false},
		{"core/main/GH/alias-mask-1/sum", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by GOut=G,H | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by GOut=G,H", []makeSeriesExpectedOutput{{"GOut", "G"}, {"H", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"core/main/GH/alias-mask-1/sumif", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sumif(V,Flag) on Axis step 1 by GOut=G,H | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis step 1 by GOut=G,H", []makeSeriesExpectedOutput{{"GOut", "G"}, {"H", "H"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "H"}, []string{}, true, false},
		{"core/main/GH/alias-mask-1/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V+2) on Axis step 1 by GOut=G,H | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis step 1 by GOut=G,H", []makeSeriesExpectedOutput{{"GOut", "G"}, {"H", "H"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"core/main/GH/alias-mask-2/count", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=count() on Axis step 1 by G,HOut=H | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by G,HOut=H", []makeSeriesExpectedOutput{{"G", "G"}, {"HOut", "H"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "H"}, []string{}, true, false},
		{"core/main/GH/alias-mask-2/sum", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by G,HOut=H | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by G,HOut=H", []makeSeriesExpectedOutput{{"G", "G"}, {"HOut", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"core/main/GH/alias-mask-2/sumif", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sumif(V,Flag) on Axis step 1 by G,HOut=H | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis step 1 by G,HOut=H", []makeSeriesExpectedOutput{{"G", "G"}, {"HOut", "H"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "H"}, []string{}, true, false},
		{"core/main/GH/alias-mask-2/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V+2) on Axis step 1 by G,HOut=H | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis step 1 by G,HOut=H", []makeSeriesExpectedOutput{{"G", "G"}, {"HOut", "H"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"core/main/GH/alias-mask-3/count", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=count() on Axis step 1 by GOut=G,HOut=H | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by GOut=G,HOut=H", []makeSeriesExpectedOutput{{"GOut", "G"}, {"HOut", "H"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "H"}, []string{}, true, false},
		{"core/main/GH/alias-mask-3/sum", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by GOut=G,HOut=H | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by GOut=G,HOut=H", []makeSeriesExpectedOutput{{"GOut", "G"}, {"HOut", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"core/main/GH/alias-mask-3/sumif", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sumif(V,Flag) on Axis step 1 by GOut=G,HOut=H | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis step 1 by GOut=G,HOut=H", []makeSeriesExpectedOutput{{"GOut", "G"}, {"HOut", "H"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "H"}, []string{}, true, false},
		{"core/main/GH/alias-mask-3/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V+2) on Axis step 1 by GOut=G,HOut=H | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis step 1 by GOut=G,HOut=H", []makeSeriesExpectedOutput{{"GOut", "G"}, {"HOut", "H"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"core/main/HG/alias-mask-0/count", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=count() on Axis step 1 by H,G | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by H,G", []makeSeriesExpectedOutput{{"H", "H"}, {"G", "G"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "H", "G"}, []string{}, true, false},
		{"core/main/HG/alias-mask-0/sum", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by H,G | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by H,G", []makeSeriesExpectedOutput{{"H", "H"}, {"G", "G"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false},
		{"core/main/HG/alias-mask-0/sumif", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sumif(V,Flag) on Axis step 1 by H,G | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis step 1 by H,G", []makeSeriesExpectedOutput{{"H", "H"}, {"G", "G"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "H", "G"}, []string{}, true, false},
		{"core/main/HG/alias-mask-0/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V+2) on Axis step 1 by H,G | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis step 1 by H,G", []makeSeriesExpectedOutput{{"H", "H"}, {"G", "G"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false},
		{"core/main/HG/alias-mask-1/count", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=count() on Axis step 1 by HOut=H,G | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by HOut=H,G", []makeSeriesExpectedOutput{{"HOut", "H"}, {"G", "G"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "H", "G"}, []string{}, true, false},
		{"core/main/HG/alias-mask-1/sum", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by HOut=H,G | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by HOut=H,G", []makeSeriesExpectedOutput{{"HOut", "H"}, {"G", "G"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false},
		{"core/main/HG/alias-mask-1/sumif", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sumif(V,Flag) on Axis step 1 by HOut=H,G | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis step 1 by HOut=H,G", []makeSeriesExpectedOutput{{"HOut", "H"}, {"G", "G"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "H", "G"}, []string{}, true, false},
		{"core/main/HG/alias-mask-1/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V+2) on Axis step 1 by HOut=H,G | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis step 1 by HOut=H,G", []makeSeriesExpectedOutput{{"HOut", "H"}, {"G", "G"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false},
		{"core/main/HG/alias-mask-2/count", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=count() on Axis step 1 by H,GOut=G | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by H,GOut=G", []makeSeriesExpectedOutput{{"H", "H"}, {"GOut", "G"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "H", "G"}, []string{}, true, false},
		{"core/main/HG/alias-mask-2/sum", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by H,GOut=G | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by H,GOut=G", []makeSeriesExpectedOutput{{"H", "H"}, {"GOut", "G"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false},
		{"core/main/HG/alias-mask-2/sumif", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sumif(V,Flag) on Axis step 1 by H,GOut=G | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis step 1 by H,GOut=G", []makeSeriesExpectedOutput{{"H", "H"}, {"GOut", "G"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "H", "G"}, []string{}, true, false},
		{"core/main/HG/alias-mask-2/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V+2) on Axis step 1 by H,GOut=G | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis step 1 by H,GOut=G", []makeSeriesExpectedOutput{{"H", "H"}, {"GOut", "G"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false},
		{"core/main/HG/alias-mask-3/count", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=count() on Axis step 1 by HOut=H,GOut=G | project Series | where Series == 1", "make-series Series=count() on Axis step 1 by HOut=H,GOut=G", []makeSeriesExpectedOutput{{"HOut", "H"}, {"GOut", "G"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "H", "G"}, []string{}, true, false},
		{"core/main/HG/alias-mask-3/sum", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by HOut=H,GOut=G | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by HOut=H,GOut=G", []makeSeriesExpectedOutput{{"HOut", "H"}, {"GOut", "G"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false},
		{"core/main/HG/alias-mask-3/sumif", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sumif(V,Flag) on Axis step 1 by HOut=H,GOut=G | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis step 1 by HOut=H,GOut=G", []makeSeriesExpectedOutput{{"HOut", "H"}, {"GOut", "G"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "H", "G"}, []string{}, true, false},
		{"core/main/HG/alias-mask-3/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V+2) on Axis step 1 by HOut=H,GOut=G | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis step 1 by HOut=H,GOut=G", []makeSeriesExpectedOutput{{"HOut", "H"}, {"GOut", "G"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false},
		{"core/range/GH/alias-mask-0/count", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=count() on Axis in range(0,10,1) by G,H | project Series | where Series == 1", "make-series Series=count() on Axis in range(0,10,1) by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "H"}, []string{}, true, false},
		{"core/range/GH/alias-mask-0/sum", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,1) by G,H | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(0,10,1) by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"core/range/GH/alias-mask-0/sumif", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by G,H | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "H"}, []string{}, true, false},
		{"core/range/GH/alias-mask-0/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V+2) on Axis in range(0,10,1) by G,H | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis in range(0,10,1) by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"core/range/GH/alias-mask-1/count", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=count() on Axis in range(0,10,1) by GOut=G,H | project Series | where Series == 1", "make-series Series=count() on Axis in range(0,10,1) by GOut=G,H", []makeSeriesExpectedOutput{{"GOut", "G"}, {"H", "H"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "H"}, []string{}, true, false},
		{"core/range/GH/alias-mask-1/sum", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,1) by GOut=G,H | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(0,10,1) by GOut=G,H", []makeSeriesExpectedOutput{{"GOut", "G"}, {"H", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"core/range/GH/alias-mask-1/sumif", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by GOut=G,H | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by GOut=G,H", []makeSeriesExpectedOutput{{"GOut", "G"}, {"H", "H"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "H"}, []string{}, true, false},
		{"core/range/GH/alias-mask-1/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V+2) on Axis in range(0,10,1) by GOut=G,H | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis in range(0,10,1) by GOut=G,H", []makeSeriesExpectedOutput{{"GOut", "G"}, {"H", "H"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"core/range/GH/alias-mask-2/count", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=count() on Axis in range(0,10,1) by G,HOut=H | project Series | where Series == 1", "make-series Series=count() on Axis in range(0,10,1) by G,HOut=H", []makeSeriesExpectedOutput{{"G", "G"}, {"HOut", "H"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "H"}, []string{}, true, false},
		{"core/range/GH/alias-mask-2/sum", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,1) by G,HOut=H | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(0,10,1) by G,HOut=H", []makeSeriesExpectedOutput{{"G", "G"}, {"HOut", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"core/range/GH/alias-mask-2/sumif", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by G,HOut=H | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by G,HOut=H", []makeSeriesExpectedOutput{{"G", "G"}, {"HOut", "H"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "H"}, []string{}, true, false},
		{"core/range/GH/alias-mask-2/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V+2) on Axis in range(0,10,1) by G,HOut=H | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis in range(0,10,1) by G,HOut=H", []makeSeriesExpectedOutput{{"G", "G"}, {"HOut", "H"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"core/range/GH/alias-mask-3/count", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=count() on Axis in range(0,10,1) by GOut=G,HOut=H | project Series | where Series == 1", "make-series Series=count() on Axis in range(0,10,1) by GOut=G,HOut=H", []makeSeriesExpectedOutput{{"GOut", "G"}, {"HOut", "H"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "G", "H"}, []string{}, true, false},
		{"core/range/GH/alias-mask-3/sum", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,1) by GOut=G,HOut=H | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(0,10,1) by GOut=G,HOut=H", []makeSeriesExpectedOutput{{"GOut", "G"}, {"HOut", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"core/range/GH/alias-mask-3/sumif", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by GOut=G,HOut=H | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by GOut=G,HOut=H", []makeSeriesExpectedOutput{{"GOut", "G"}, {"HOut", "H"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "H"}, []string{}, true, false},
		{"core/range/GH/alias-mask-3/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V+2) on Axis in range(0,10,1) by GOut=G,HOut=H | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis in range(0,10,1) by GOut=G,HOut=H", []makeSeriesExpectedOutput{{"GOut", "G"}, {"HOut", "H"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"core/range/HG/alias-mask-0/count", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=count() on Axis in range(0,10,1) by H,G | project Series | where Series == 1", "make-series Series=count() on Axis in range(0,10,1) by H,G", []makeSeriesExpectedOutput{{"H", "H"}, {"G", "G"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "H", "G"}, []string{}, true, false},
		{"core/range/HG/alias-mask-0/sum", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,1) by H,G | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(0,10,1) by H,G", []makeSeriesExpectedOutput{{"H", "H"}, {"G", "G"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false},
		{"core/range/HG/alias-mask-0/sumif", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by H,G | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by H,G", []makeSeriesExpectedOutput{{"H", "H"}, {"G", "G"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "H", "G"}, []string{}, true, false},
		{"core/range/HG/alias-mask-0/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V+2) on Axis in range(0,10,1) by H,G | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis in range(0,10,1) by H,G", []makeSeriesExpectedOutput{{"H", "H"}, {"G", "G"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false},
		{"core/range/HG/alias-mask-1/count", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=count() on Axis in range(0,10,1) by HOut=H,G | project Series | where Series == 1", "make-series Series=count() on Axis in range(0,10,1) by HOut=H,G", []makeSeriesExpectedOutput{{"HOut", "H"}, {"G", "G"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "H", "G"}, []string{}, true, false},
		{"core/range/HG/alias-mask-1/sum", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,1) by HOut=H,G | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(0,10,1) by HOut=H,G", []makeSeriesExpectedOutput{{"HOut", "H"}, {"G", "G"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false},
		{"core/range/HG/alias-mask-1/sumif", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by HOut=H,G | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by HOut=H,G", []makeSeriesExpectedOutput{{"HOut", "H"}, {"G", "G"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "H", "G"}, []string{}, true, false},
		{"core/range/HG/alias-mask-1/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V+2) on Axis in range(0,10,1) by HOut=H,G | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis in range(0,10,1) by HOut=H,G", []makeSeriesExpectedOutput{{"HOut", "H"}, {"G", "G"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false},
		{"core/range/HG/alias-mask-2/count", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=count() on Axis in range(0,10,1) by H,GOut=G | project Series | where Series == 1", "make-series Series=count() on Axis in range(0,10,1) by H,GOut=G", []makeSeriesExpectedOutput{{"H", "H"}, {"GOut", "G"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "H", "G"}, []string{}, true, false},
		{"core/range/HG/alias-mask-2/sum", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,1) by H,GOut=G | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(0,10,1) by H,GOut=G", []makeSeriesExpectedOutput{{"H", "H"}, {"GOut", "G"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false},
		{"core/range/HG/alias-mask-2/sumif", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by H,GOut=G | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by H,GOut=G", []makeSeriesExpectedOutput{{"H", "H"}, {"GOut", "G"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "H", "G"}, []string{}, true, false},
		{"core/range/HG/alias-mask-2/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V+2) on Axis in range(0,10,1) by H,GOut=G | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis in range(0,10,1) by H,GOut=G", []makeSeriesExpectedOutput{{"H", "H"}, {"GOut", "G"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false},
		{"core/range/HG/alias-mask-3/count", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=count() on Axis in range(0,10,1) by HOut=H,GOut=G | project Series | where Series == 1", "make-series Series=count() on Axis in range(0,10,1) by HOut=H,GOut=G", []makeSeriesExpectedOutput{{"HOut", "H"}, {"GOut", "G"}, {"Series", "count()"}, {"Axis", "Axis"}}, []string{"Axis", "H", "G"}, []string{}, true, false},
		{"core/range/HG/alias-mask-3/sum", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,1) by HOut=H,GOut=G | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(0,10,1) by HOut=H,GOut=G", []makeSeriesExpectedOutput{{"HOut", "H"}, {"GOut", "G"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false},
		{"core/range/HG/alias-mask-3/sumif", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by HOut=H,GOut=G | project Series | where Series == 1", "make-series Series=sumif(V,Flag) on Axis in range(0,10,1) by HOut=H,GOut=G", []makeSeriesExpectedOutput{{"HOut", "H"}, {"GOut", "G"}, {"Series", "sumif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "H", "G"}, []string{}, true, false},
		{"core/range/HG/alias-mask-3/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V+2) on Axis in range(0,10,1) by HOut=H,GOut=G | project Series | where Series == 1", "make-series Series=sum(V+2) on Axis in range(0,10,1) by HOut=H,GOut=G", []makeSeriesExpectedOutput{{"HOut", "H"}, {"GOut", "G"}, {"Series", "sum(V+2)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false},
		{"length/3", "datatable(Axis:long,V:real,Flag:bool,G0:string,G1:string,G2:string)[] | make-series Series=sum(V) on Axis step 1 by G0,G1,G2 | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by G0,G1,G2", []makeSeriesExpectedOutput{{"G0", "G0"}, {"G1", "G1"}, {"G2", "G2"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G0", "G1", "G2"}, []string{}, true, false},
		{"length/4", "datatable(Axis:long,V:real,Flag:bool,G0:string,G1:string,G2:string,G3:string)[] | make-series Series=sum(V) on Axis step 1 by G0,G1,G2,G3 | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by G0,G1,G2,G3", []makeSeriesExpectedOutput{{"G0", "G0"}, {"G1", "G1"}, {"G2", "G2"}, {"G3", "G3"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G0", "G1", "G2", "G3"}, []string{}, true, false},
		{"length/8", "datatable(Axis:long,V:real,Flag:bool,G0:string,G1:string,G2:string,G3:string,G4:string,G5:string,G6:string,G7:string)[] | make-series Series=sum(V) on Axis step 1 by G0,G1,G2,G3,G4,G5,G6,G7 | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by G0,G1,G2,G3,G4,G5,G6,G7", []makeSeriesExpectedOutput{{"G0", "G0"}, {"G1", "G1"}, {"G2", "G2"}, {"G3", "G3"}, {"G4", "G4"}, {"G5", "G5"}, {"G6", "G6"}, {"G7", "G7"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G0", "G1", "G2", "G3", "G4", "G5", "G6", "G7"}, []string{}, true, false},
		{"ownership/repeated-source", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by First=G,Second=G,Third=H | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by First=G,Second=G,Third=H", []makeSeriesExpectedOutput{{"First", "G"}, {"Second", "G"}, {"Third", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"ownership/simultaneous-aliases", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by G=H,H=G | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by G=H,H=G", []makeSeriesExpectedOutput{{"G", "H"}, {"H", "G"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "H", "G"}, []string{}, true, false},
		{"quoted/source-names", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by ['G'],['H'] | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by ['G'],['H']", []makeSeriesExpectedOutput{{"G", "['G']"}, {"H", "['H']"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"quoted/output-names", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by ['G out']=G,['H out']=H | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by ['G out']=G,['H out']=H", []makeSeriesExpectedOutput{{"G out", "G"}, {"H out", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"trivia/comma-and-alias", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by First /* a */ = G ,\n Second=H | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by First /* a */ = G ,\n Second=H", []makeSeriesExpectedOutput{{"First", "G"}, {"Second", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"ownership/symbolic-open", "T | make-series Series=sum(V) on Axis step 1 by G,H | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{"T"}, true, false},
		{"ownership/row-before-scalar", "let G='shadow'; datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by G,H | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 1 by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"ownership/foreign-generated-actual", "let F=(X:(T:datetime,Value:real,Flag:bool,Host:string)){X | make-series Series=sumif(Value,Flag) on T step 1h by Team=Host,Other=Host}; F((datatable(T:datetime,Value:real,Flag:bool,Host:string)[])) | project Series | where Series == 1", "make-series Series=sumif(Value,Flag) on T step 1h by Team=Host,Other=Host", []makeSeriesExpectedOutput{{"Team", "Host"}, {"Other", "Host"}, {"Series", "sumif(Value,Flag)"}, {"T", "T"}}, []string{"Value", "Flag", "T", "Host"}, []string{}, true, true},
		{"callee/min", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=min(V) on Axis step 1 by G,H | project Series | where Series == 1", "make-series Series=min(V) on Axis step 1 by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "min(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"callee/max", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=max(V) on Axis step 1 by G,H | project Series | where Series == 1", "make-series Series=max(V) on Axis step 1 by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "max(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"callee/avg", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=avg(V) on Axis step 1 by G,H | project Series | where Series == 1", "make-series Series=avg(V) on Axis step 1 by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "avg(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"callee/dcount", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=dcount(V) on Axis step 1 by G,H | project Series | where Series == 1", "make-series Series=dcount(V) on Axis step 1 by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "dcount(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"callee/stdev", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=stdev(V) on Axis step 1 by G,H | project Series | where Series == 1", "make-series Series=stdev(V) on Axis step 1 by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "stdev(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"callee/variance", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=variance(V) on Axis step 1 by G,H | project Series | where Series == 1", "make-series Series=variance(V) on Axis step 1 by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "variance(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"callee/variancep", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=variancep(V) on Axis step 1 by G,H | project Series | where Series == 1", "make-series Series=variancep(V) on Axis step 1 by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "variancep(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"callee/countif", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=countif(Flag) on Axis step 1 by G,H | project Series | where Series == 1", "make-series Series=countif(Flag) on Axis step 1 by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "countif(Flag)"}, {"Axis", "Axis"}}, []string{"Flag", "Axis", "G", "H"}, []string{}, true, false},
		{"callee/avgif", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=avgif(V,Flag) on Axis step 1 by G,H | project Series | where Series == 1", "make-series Series=avgif(V,Flag) on Axis step 1 by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "avgif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "H"}, []string{}, true, false},
		{"callee/minif", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=minif(V,Flag) on Axis step 1 by G,H | project Series | where Series == 1", "make-series Series=minif(V,Flag) on Axis step 1 by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "minif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "H"}, []string{}, true, false},
		{"callee/maxif", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=maxif(V,Flag) on Axis step 1 by G,H | project Series | where Series == 1", "make-series Series=maxif(V,Flag) on Axis step 1 by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "maxif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "H"}, []string{}, true, false},
		{"callee/dcountif", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=dcountif(V,Flag) on Axis step 1 by G,H | project Series | where Series == 1", "make-series Series=dcountif(V,Flag) on Axis step 1 by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "dcountif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "H"}, []string{}, true, false},
		{"callee/varianceif", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=varianceif(V,Flag) on Axis step 1 by G,H | project Series | where Series == 1", "make-series Series=varianceif(V,Flag) on Axis step 1 by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "varianceif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "H"}, []string{}, true, false},
		{"callee/variancepif", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=variancepif(V,Flag) on Axis step 1 by G,H | project Series | where Series == 1", "make-series Series=variancepif(V,Flag) on Axis step 1 by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "variancepif(V,Flag)"}, {"Axis", "Axis"}}, []string{"V", "Flag", "Axis", "G", "H"}, []string{}, true, false},
		{"interaction/long", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) default=1L on Axis from 0L to 10L step 1L by G,H | project Series | where Series == 1", "make-series Series=sum(V) default=1L on Axis from 0L to 10L step 1L by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"interaction/real", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) default=.5 on Axis from .0 to 10.0 step .5 by G,H | project Series | where Series == 1", "make-series Series=sum(V) default=.5 on Axis from .0 to 10.0 step .5 by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"interaction/range-hex-default", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) default=0x1 on Axis in range(0,10,1) by G,H | project Series | where Series == 1", "make-series Series=sum(V) default=0x1 on Axis in range(0,10,1) by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"interaction/identifier-step", "let Step=1; datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step Step by G,H | project Series | where Series == 1", "make-series Series=sum(V) on Axis step Step by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"interaction/identifier-bounds", "let Start=0; let End=10; datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis from Start to End step 1 by G,H | project Series | where Series == 1", "make-series Series=sum(V) on Axis from Start to End step 1 by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
		{"interaction/datetime-duration", "datatable(Axis:datetime,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) default=0 on Axis from datetime(2024-01-01) to datetime(2024-01-02) step 1h by G,H | project Series | where Series == 1", "make-series Series=sum(V) default=0 on Axis from datetime(2024-01-01) to datetime(2024-01-02) step 1h by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false},
	}
}

func multipleGroupHistoricalCases() []numericDefaultSeriesCase {
	return []numericDefaultSeriesCase{
		{"make_series_range_lineage_test.go/two-groups", "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host , Other", "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host , Other", []makeSeriesExpectedOutput{{"Host", "Host"}, {"Other", "Other"}, {"Series", "sum(Value)"}, {"T", "T"}}, []string{"Value", "T", "Host", "Other"}, []string{"Events"}, false, false},
		{"make_series_range_lineage_test.go/root-multiple_groups", "let StartTime=ago(6h); let EndTime=now(); T | make-series total=sum(bytes) default=0 on ts in range(StartTime,EndTime,1h) by host,zone", "make-series total=sum(bytes) default=0 on ts in range(StartTime,EndTime,1h) by host,zone", []makeSeriesExpectedOutput{{"host", "host"}, {"zone", "zone"}, {"total", "sum(bytes)"}, {"ts", "ts"}}, []string{"bytes", "ts", "host", "zone"}, []string{"T"}, false, false},
		{"make_series_count_lineage_test.go/two_groups", "T | make-series Series=count() on TS step 1h by GroupAlias=G, Other=H", "make-series Series=count() on TS step 1h by GroupAlias=G, Other=H", []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Other", "H"}, {"Series", "count()"}, {"TS", "TS"}}, []string{"TS", "G", "H"}, []string{"T"}, false, false},
		{"make_series_conditional_lineage_test.go/operator-two-groups", "Events | make-series Series=sumif(Value,Flag) on T step 1h by Team=Host,Other=Host", "make-series Series=sumif(Value,Flag) on T step 1h by Team=Host,Other=Host", []makeSeriesExpectedOutput{{"Team", "Host"}, {"Other", "Host"}, {"Series", "sumif(Value,Flag)"}, {"T", "T"}}, []string{"Value", "Flag", "T", "Host"}, []string{"Events"}, false, false},
		{"make_series_countif_lineage_test.go/multiple-groups", "Events | make-series Hits=countif(Flag) on T step 1h by Team=Tenant,Other=Host", "make-series Hits=countif(Flag) on T step 1h by Team=Tenant,Other=Host", []makeSeriesExpectedOutput{{"Team", "Tenant"}, {"Other", "Host"}, {"Hits", "countif(Flag)"}, {"T", "T"}}, []string{"Flag", "T", "Tenant", "Host"}, []string{"Events"}, false, false},
		{"make_series_statistical_conditional_lineage_test.go/dcountif-operator-two-groups", "Events | make-series Series=dcountif(Value,Flag) on T step 1h by Team=Host,Other=Host", "make-series Series=dcountif(Value,Flag) on T step 1h by Team=Host,Other=Host", []makeSeriesExpectedOutput{{"Team", "Host"}, {"Other", "Host"}, {"Series", "dcountif(Value,Flag)"}, {"T", "T"}}, []string{"Value", "Flag", "T", "Host"}, []string{"Events"}, false, false},
		{"make_series_statistical_conditional_lineage_test.go/varianceif-operator-two-groups", "Events | make-series Series=varianceif(Value,Flag) on T step 1h by Team=Host,Other=Host", "make-series Series=varianceif(Value,Flag) on T step 1h by Team=Host,Other=Host", []makeSeriesExpectedOutput{{"Team", "Host"}, {"Other", "Host"}, {"Series", "varianceif(Value,Flag)"}, {"T", "T"}}, []string{"Value", "Flag", "T", "Host"}, []string{"Events"}, false, false},
		{"make_series_statistical_conditional_lineage_test.go/variancepif-operator-two-groups", "Events | make-series Series=variancepif(Value,Flag) on T step 1h by Team=Host,Other=Host", "make-series Series=variancepif(Value,Flag) on T step 1h by Team=Host,Other=Host", []makeSeriesExpectedOutput{{"Team", "Host"}, {"Other", "Host"}, {"Series", "variancepif(Value,Flag)"}, {"T", "T"}}, []string{"Value", "Flag", "T", "Host"}, []string{"Events"}, false, false},
		{"make_series_lineage_test.go/two_groups", "T | make-series Series=sum(V) on TS step 1h by GroupAlias=G, Other=H", "make-series Series=sum(V) on TS step 1h by GroupAlias=G, Other=H", []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Other", "H"}, {"Series", "sum(V)"}, {"TS", "TS"}}, []string{"V", "TS", "G", "H"}, []string{"T"}, false, false},
	}
}

// Exact whole-query equality alone promotes immutable historical declarations.
func multipleGroupSeriesCheckPromotion(t *testing.T, query string) bool {
	t.Helper()
	for _, tc := range multipleGroupHistoricalCases() {
		if tc.query == query {
			numericDefaultSeriesCheck(t, tc)
			return true
		}
	}
	return false
}

func TestMakeSeriesMultipleGroupPublicAndJSON(t *testing.T) {
	cases := multipleGroupSeriesCases()
	if len(cases) != 95 {
		t.Fatal("frozen standard case loss")
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { numericDefaultSeriesCheck(t, tc) })
	}
}

func TestMakeSeriesMultipleGroupHistoricalAndJSON(t *testing.T) {
	cases := multipleGroupHistoricalCases()
	if len(cases) != 9 {
		t.Fatal("frozen history loss")
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { numericDefaultSeriesCheck(t, tc) })
	}
}

func TestMakeSeriesMultipleGroupExcludedAndJSON(t *testing.T) {
	cases := []struct{ name, query string }{
		{"list/empty", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by  | project Series | where Series == 1"},
		{"list/leading-comma", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by ,G,H | project Series | where Series == 1"},
		{"list/trailing-comma", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by G,H, | project Series | where Series == 1"},
		{"list/double-comma", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by G,,H | project Series | where Series == 1"},
		{"list/missing-comma", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by G H | project Series | where Series == 1"},
		{"list/empty-alias-source", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by First=,H | project Series | where Series == 1"},
		{"list/missing-last-source", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by G,Second= | project Series | where Series == 1"},
		{"list/missing-alias-name", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by G,=H | project Series | where Series == 1"},
		{"list/chained-equals", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by First=G=H,H | project Series | where Series == 1"},
		{"list/arithmetic", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by G,H+1 | project Series | where Series == 1"},
		{"list/call", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by G,tolower(H) | project Series | where Series == 1"},
		{"list/member", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by G,H.x | project Series | where Series == 1"},
		{"list/index", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by G,H[0] | project Series | where Series == 1"},
		{"list/number", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by G,1 | project Series | where Series == 1"},
		{"list/parenthesized", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by G,(H) | project Series | where Series == 1"},
		{"list/extra-token", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by G,H extra | project Series | where Series == 1"},
		{"list/empty-quoted", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by G,[''] | project Series | where Series == 1"},
		{"collision/same-bare", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by G,G | project Series | where Series == 1"},
		{"collision/same-alias", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by First=G,First=H | project Series | where Series == 1"},
		{"collision/bare-alias", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by G,G=H | project Series | where Series == 1"},
		{"collision/decoded-alias", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by ['Same']=G,Same=H | project Series | where Series == 1"},
		{"collision/metric", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by G,Series=H | project Series | where Series == 1"},
		{"collision/axis", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by G,Axis=H | project Series | where Series == 1"},
		{"ownership/missing-closed", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by G,Missing | project Series | where Series == 1"},
		{"ownership/scalar-only", "let Missing='x'; datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by G,Missing | project Series | where Series == 1"},
		{"ownership/earlier-new-alias", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by New=G,Other=New | project Series | where Series == 1"},
		{"ownership/removed-closed", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | project Axis,V,G | make-series Series=sum(V) on Axis step 1 by G,H | project Series | where Series == 1"},
		{"ownership/opaque-actual", "T | evaluate opaque() | make-series Series=sum(V) on Axis step 1 by G,H | project Series | where Series == 1"},
		{"neighbor/zero-integer-step", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 0 by G,H | project Series | where Series == 1"},
		{"neighbor/zero-real-step", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 0e10 by G,H | project Series | where Series == 1"},
		{"neighbor/unary-step", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step -1 by G,H | project Series | where Series == 1"},
		{"neighbor/range-extra", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis in range(0,10,1,2) by G,H | project Series | where Series == 1"},
		{"neighbor/general-default", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) default=1+1 on Axis step 1 by G,H | project Series | where Series == 1"},
		{"neighbor/axis-expression", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis+1 step 1 by G,H | project Series | where Series == 1"},
		{"neighbor/multiple-metrics", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V),Other=count() on Axis step 1 by G,H | project Series | where Series == 1"},
	}
	if len(cases) != 35 {
		t.Fatal("frozen exclusion loss")
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			countifSeriesEach(t, tc.query, func(t *testing.T, o extremaObservation, _ any) { extremaUnsupported(t, o, false) })
		})
	}
}

type multipleGroupCallerCase struct {
	series       numericDefaultSeriesCase
	where        string
	outer, inner BooleanOperator
}

func multipleGroupCallerCases() []multipleGroupCallerCase {
	return []multipleGroupCallerCase{
		{numericDefaultSeriesCase{"caller/direct-and-or", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by G,H | project G,H | where (G == 'a' or H == 'b') and G == 'c'", "make-series Series=sum(V) on Axis step 1 by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false}, "where (G == 'a' or H == 'b') and G == 'c'", BooleanAnd, BooleanOr},
		{numericDefaultSeriesCase{"caller/direct-or-and", "datatable(Axis:long,V:real,Flag:bool,G:string,H:string)[] | make-series Series=sum(V) on Axis step 1 by G,H | project G,H | where (G == 'a' and H == 'b') or G == 'c'", "make-series Series=sum(V) on Axis step 1 by G,H", []makeSeriesExpectedOutput{{"G", "G"}, {"H", "H"}, {"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis", "G", "H"}, []string{}, true, false}, "where (G == 'a' and H == 'b') or G == 'c'", BooleanOr, BooleanAnd},
		{numericDefaultSeriesCase{"caller/foreign-and-or", "let F=(X:(T:datetime,Value:real,Flag:bool,Host:string)){X | make-series Series=sumif(Value,Flag) on T step 1h by G=Host,H=Host}; F((datatable(T:datetime,Value:real,Flag:bool,Host:string)[])) | project G,H | where (G == 'a' or H == 'b') and G == 'c'", "make-series Series=sumif(Value,Flag) on T step 1h by G=Host,H=Host", []makeSeriesExpectedOutput{{"G", "Host"}, {"H", "Host"}, {"Series", "sumif(Value,Flag)"}, {"T", "T"}}, []string{"Value", "Flag", "T", "Host"}, []string{}, true, true}, "where (G == 'a' or H == 'b') and G == 'c'", BooleanAnd, BooleanOr},
	}
}

// Only the missing caller assertion: consume the exact returned DTO/typed JSON,
// never reparse or copy the shared API/actual/foreign adapters.
type makeSeriesCallerLeaf struct {
	projectionOrdinal int
	rhs               Operand
}
type makeSeriesCallerExpectation struct {
	projectSource, whereSource string
	fields                     []string
	leaves                     []makeSeriesCallerLeaf
	tree                       *ConditionExpression
}

func multipleGroupCallerMatches(t *testing.T, value any, series DataflowStage, tc multipleGroupCallerCase) bool {
	want := makeSeriesCallerExpectation{projectSource: "project G,H", whereSource: tc.where, fields: []string{"G", "H"}, leaves: []makeSeriesCallerLeaf{{0, Operand{Kind: OperandString, Source: "'a'", Value: "a"}}, {1, Operand{Kind: OperandString, Source: "'b'", Value: "b"}}, {0, Operand{Kind: OperandString, Source: "'c'", Value: "c"}}}, tree: &ConditionExpression{Operator: tc.outer, Children: []*ConditionExpression{{Operator: tc.inner, Children: []*ConditionExpression{{Operator: BooleanCondition, ConditionIndex: 0}, {Operator: BooleanCondition, ConditionIndex: 1}}}, {Operator: BooleanCondition, ConditionIndex: 2}}}}
	return makeSeriesCallerMatches(t, value, series, tc.series.foreign, want)
}

func makeSeriesCallerMatches(t *testing.T, value any, series DataflowStage, foreign bool, want makeSeriesCallerExpectation) bool {
	t.Helper()
	r := legacyParseResult(t, value)
	flow := r.Dataflow
	if len(r.Errors) != 0 || flow == nil || !flow.Complete || len(flow.Diagnostics) != 0 || len(r.Aggregations) != 0 || len(r.Conditions) != len(want.leaves) {
		return false
	}
	var project, where *DataflowStage
	for i := range flow.Stages {
		s := &flow.Stages[i]
		if s.Source == want.projectSource {
			if project != nil {
				return false
			}
			project = s
		}
		if s.Source == want.whereSource {
			if where != nil {
				return false
			}
			where = s
		}
	}
	if project == nil || project.Effect != "project" || len(project.Inputs) != 1 || project.Inputs[0].QueryPath != "" || len(project.BindingIDs) != len(want.fields) || where == nil || len(where.Inputs) != 1 || where.Inputs[0].QueryPath != "" || where.Inputs[0].ScopeID != project.OutputScopeID {
		return false
	}
	var scope *FieldScope
	linked := false
	for i := range flow.Scopes {
		s := &flow.Scopes[i]
		if s.ID == project.OutputScopeID {
			scope = s
		}
		if s.ID == project.Inputs[0].ScopeID {
			if foreign {
				linked = s.Target != nil && s.Target.QueryPath == multipleGroupBodyPath && s.Target.ScopeID == series.OutputScopeID
			} else {
				linked = s.ID == series.OutputScopeID
			}
		}
	}
	if !linked || scope == nil || scope.Mode != "closed" || scope.ParentID != project.Inputs[0].ScopeID || scope.Pipeline != project.Pipeline || !slices.Equal(scope.BindingIDs, project.BindingIDs) || scope.SchemaUnknown || len(scope.RemovedFields) != 0 {
		return false
	}
	fields := want.fields
	for i, field := range fields {
		found := false
		for _, b := range flow.Bindings {
			if b.ID == project.BindingIDs[i] {
				found = b.StageID == project.ID && b.Ordinal == i && b.Kind == "passthrough" && b.Field == field && b.Expression == field && b.InputScopeID == project.Inputs[0].ScopeID && b.DeclaredType == ""
			}
		}
		if !found {
			return false
		}
	}
	for i, c := range r.Conditions {
		ordinal := want.leaves[i].projectionOrdinal
		if ordinal < 0 || ordinal >= len(fields) {
			return false
		}
		rhs := want.leaves[i].rhs
		literal := rhs.Value
		if c.Field != fields[ordinal] || c.Operator != "==" || c.Negated || c.ValueReference != "" || len(c.Alternatives) != 0 || c.Value != literal || !reflect.DeepEqual(c.RHS, &rhs) || !c.IsComputed || c.SourceField != "" || c.StageID != where.ID || c.InputScopeID != project.OutputScopeID || c.FieldBinding == nil || c.FieldBinding.Kind != "binding" || c.FieldBinding.BindingQueryPath != "" || c.FieldBinding.BindingID != project.BindingIDs[ordinal] || c.FieldBinding.ScopeID != project.OutputScopeID {
			return false
		}
	}
	return reflect.DeepEqual(conditionalExpressionFingerprint(value, r.Conditions), fingerprintConditionExpression(want.tree, r.Conditions))
}

func multipleGroupCheckCaller(t *testing.T, tc multipleGroupCallerCase, o extremaObservation, value any) DataflowStage {
	t.Helper()
	if !slices.Equal(o.sources, tc.series.sources) {
		t.Fatal("caller physical source inventory changed")
	}
	owner := o.root
	if tc.series.foreign {
		if o.body == nil {
			t.Fatal("missing owning body")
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
	if !multipleGroupCallerMatches(t, value, stage, tc) {
		t.Fatal("source-authored caller projection/literal/Boolean ownership changed")
	}
	return stage
}

func TestMakeSeriesMultipleGroupCallerPublicAndJSON(t *testing.T) {
	cases := multipleGroupCallerCases()
	if len(cases) != 3 {
		t.Fatal("frozen caller loss")
	}
	for _, tc := range cases {
		t.Run(tc.series.name, func(t *testing.T) {
			countifSeriesEach(t, tc.series.query, func(t *testing.T, o extremaObservation, value any) { multipleGroupCheckCaller(t, tc, o, value) })
		})
	}
}

func multipleGroupResourceCase(t *testing.T) numericDefaultSeriesCase {
	t.Helper()
	for _, tc := range multipleGroupSeriesCases() {
		if tc.name == "length/8" {
			return tc
		}
	}
	t.Fatal("missing frozen length/8 baseline")
	return numericDefaultSeriesCase{}
}

func multipleGroupCheckPlan(t *testing.T, plan makeSeriesPlan, ok bool, tc numericDefaultSeriesCase) {
	t.Helper()
	if !ok || len(plan.outputs) != len(tc.outputs) {
		t.Fatal("group owner lost complete inventory")
	}
	for i, want := range tc.outputs {
		out := plan.outputs[i]
		if out.field != want.field || out.expression != want.expression || out.kind != "assignment" {
			t.Fatalf("group owner output%d changed", i)
		}
	}
}

func TestMakeSeriesMultipleGroupResources(t *testing.T) {
	tc := multipleGroupResourceCase(t)
	// Independent source roles first, including last group and caller provenance.
	numericDefaultSeriesCheck(t, tc)
	makeSeriesCheckResources(t, tc, func(t *testing.T, plan makeSeriesPlan, ok bool) { multipleGroupCheckPlan(t, plan, ok, tc) })
}

func makeSeriesCheckResources(t *testing.T, tc numericDefaultSeriesCase, checkPlan func(*testing.T, makeSeriesPlan, bool)) {
	t.Helper()
	for _, declarations := range []bool{false, true} {
		for _, semantic := range []bool{false, true} {
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			budget.includeLetDeclarations = declarations
			baseline := extractConditionsInternal(tc.query, budget)
			var value any = baseline
			if semantic {
				value = semanticFromExtraction(baseline, budget)
			}
			r := legacyParseResult(t, value)
			checkMakeSeriesPublic(t, makeSeriesPublicView{r.Errors, r.Dataflow, r.Conditions, r.Aggregations}, tc.source, tc.outputs)
			used := budget.work
			cancel()
			for _, delta := range []int{0, -1} {
				limits := defaultParseLimits()
				limits.maxWork = used + delta
				if semantic {
					value = analyzeQueryContextOptions(context.Background(), tc.query, limits, declarations)
				} else {
					value = extractConditionsContextOptions(context.Background(), tc.query, limits, declarations)
				}
				r = legacyParseResult(t, value)
				if delta == 0 {
					checkMakeSeriesPublic(t, makeSeriesPublicView{r.Errors, r.Dataflow, r.Conditions, r.Aggregations}, tc.source, tc.outputs)
				} else if len(r.Errors) != 1 || !strings.Contains(r.Errors[0], "work budget") || r.Dataflow != nil || r.BindingGraph != nil || r.Expression != nil || len(r.Conditions) != 0 {
					t.Fatal("full request budget leaked authority")
				}
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, value := range []any{ExtractConditionsContext(ctx, tc.query), ExtractConditionsWithDeclarationsContext(ctx, tc.query), AnalyzeQueryContext(ctx, tc.query), AnalyzeQueryWithDeclarationsContext(ctx, tc.query)} {
		r := legacyParseResult(t, value)
		if len(r.Errors) != 1 || !strings.Contains(r.Errors[0], "canceled") || r.Dataflow != nil || r.BindingGraph != nil || r.Expression != nil || len(r.Conditions) != 0 {
			t.Fatal("entry cancellation leaked authority")
		}
	}
	t.Run("direct-owner-entry", func(t *testing.T) {
		budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
		defer cancel()
		plan, ok := makeSeriesOutputs(tc.source, budget)
		checkPlan(t, plan, ok)
		for _, delta := range []int{0, -1} {
			limits := defaultParseLimits()
			limits.maxWork = budget.work + delta
			b, stop := newParseBudget(context.Background(), limits)
			if delta == 0 {
				p, valid := makeSeriesOutputs(tc.source, b)
				checkPlan(t, p, valid)
			} else {
				metadataBudgetFailure(t, "work budget", func() { makeSeriesOutputs(tc.source, b) })
			}
			stop()
		}
	})
	t.Run("direct-finalizer-entry", func(t *testing.T) {
		returned := ExtractConditions(tc.query)
		checkMakeSeriesPublic(t, makeSeriesPublicView{returned.Errors, returned.Dataflow, returned.Conditions, returned.Aggregations}, tc.source, tc.outputs)
		budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
		defer cancel()
		baseline := extremaTypedJSON(t, returned)
		finalizeDataflow(baseline, budget)
		for _, delta := range []int{0, -1} {
			limits := defaultParseLimits()
			limits.maxWork = budget.work + delta
			b, stop := newParseBudget(context.Background(), limits)
			clone := extremaTypedJSON(t, returned)
			if delta == 0 {
				finalizeDataflow(clone, b)
				checkMakeSeriesPublic(t, makeSeriesPublicView{clone.Errors, clone.Dataflow, clone.Conditions, clone.Aggregations}, tc.source, tc.outputs)
			} else {
				metadataBudgetFailure(t, "work budget", func() { finalizeDataflow(clone, b) })
			}
			stop()
		}
	})
}

// Preserve the actual returned DTO type while exposing only common mutation
// targets. Normalizing a semantic tree into ConditionExpression loses leaf IDs.
type makeSeriesMutationClone struct {
	value      any
	flow       *QueryDataflow
	conditions *[]Condition
	operator   *BooleanOperator
}

func makeSeriesCloneForMutation(t *testing.T, value any) makeSeriesMutationClone {
	t.Helper()
	switch original := value.(type) {
	case *ParseResult:
		clone := extremaTypedJSON(t, original)
		if clone.Dataflow == nil || clone.Expression == nil {
			t.Fatal("missing checked extraction mutation subject")
		}
		return makeSeriesMutationClone{clone, clone.Dataflow, &clone.Conditions, &clone.Expression.Operator}
	case *SemanticQuery:
		clone := extremaTypedJSON(t, original)
		if clone.Dataflow == nil || clone.Expression == nil {
			t.Fatal("missing checked semantic mutation subject")
		}
		return makeSeriesMutationClone{clone, clone.Dataflow, &clone.Conditions, &clone.Expression.Operator}
	default:
		t.Fatal("unexpected mutation subject type")
		return makeSeriesMutationClone{}
	}
}

func TestMakeSeriesMultipleGroupValidatorCorruptions(t *testing.T) {
	for _, tc := range multipleGroupCallerCases() {
		if tc.series.name == "caller/direct-or-and" {
			continue
		}
		t.Run(tc.series.name, func(t *testing.T) {
			countifSeriesEach(t, tc.series.query, func(t *testing.T, o extremaObservation, value any) {
				stage := multipleGroupCheckCaller(t, tc, o, value)
				for _, mutation := range []string{"projection-ids", "project-input", "computed", "physical-hint", "typed-literal", "grouping"} {
					subject := makeSeriesCloneForMutation(t, value)
					if !multipleGroupCallerMatches(t, subject.value, stage, tc) {
						t.Fatal("pristine mutation subject rejected")
					}
					switch mutation {
					case "projection-ids":
						for i := range subject.flow.Stages {
							s := &subject.flow.Stages[i]
							if s.Source == "project G,H" {
								s.BindingIDs[0], s.BindingIDs[1] = s.BindingIDs[1], s.BindingIDs[0]
							}
						}
					case "project-input":
						for i := range subject.flow.Stages {
							if subject.flow.Stages[i].Source == "project G,H" {
								subject.flow.Stages[i].Inputs[0].ScopeID = "wrong-owner"
							}
						}
					case "computed":
						(*subject.conditions)[0].IsComputed = false
					case "physical-hint":
						(*subject.conditions)[0].SourceField = "physical-G"
					case "typed-literal":
						(*subject.conditions)[0].RHS.Value = "wrong"
					case "grouping":
						*subject.operator = BooleanOr
					}
					if multipleGroupCallerMatches(t, subject.value, stage, tc) {
						t.Fatalf("caller guard accepted %s", mutation)
					}
				}
				if semantic, ok := value.(*SemanticQuery); ok {
					clone := makeSeriesCloneForMutation(t, semantic).value.(*SemanticQuery)
					if !multipleGroupCallerMatches(t, clone, stage, tc) {
						t.Fatal("pristine semantic mutation subject rejected")
					}
					flat := legacyParseResult(t, clone).Conditions
					clone.Expression.Children[0].Children[0].Condition.RHS.Source = "wrong-embedded-literal"
					if !reflect.DeepEqual(flat, legacyParseResult(t, clone).Conditions) {
						t.Fatal("semantic mutation changed flat leaves")
					}
					if multipleGroupCallerMatches(t, clone, stage, tc) {
						t.Fatal("caller guard accepted semantic embedded literal disagreement")
					}
				}
			})
		})
	}
	t.Run("group-actual-input", func(t *testing.T) {
		tc := multipleGroupResourceCase(t)
		r := ExtractConditions(tc.query)
		stage := checkMakeSeriesPublic(t, makeSeriesPublicView{r.Errors, r.Dataflow, r.Conditions, r.Aggregations}, tc.source, tc.outputs)
		for i := range r.Dataflow.Bindings {
			if r.Dataflow.Bindings[i].ID == stage.BindingIDs[0] {
				r.Dataflow.Bindings[i].InputScopeID = "wrong-actual-owner"
			}
		}
		metadataBudgetFailure(t, "dataflow source unavailable", func() { finalizeDataflow(r, newTestParseBudget(t)) })
	})
}
