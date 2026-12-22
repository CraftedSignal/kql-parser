package kql

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// The281 exact source expectations were frozen before product edits/native
// baseline: SHA61c1a86438482fb0027cdeb8bdd69658c117f432c64ab880c088e4bbf7ca56e4.
// This includes204 suffix combinations,224 admitted and57 excluded/malformed
// queries overall. Additional boundary fixtures and14 old promotions were
// frozen before RED. Bounds are opaque scalar-clause source; valid compatible
// scalar values are caller preconditions. No bins/arrays/values are evaluated.
type rangeSeriesCase struct {
	name, query, source                          string
	outputs                                      []makeSeriesExpectedOutput
	excluded, foreign, absent, grouped, upstream bool
}

func rangeSeriesFrozenCases() []rangeSeriesCase {
	return []rangeSeriesCase{
		{name: "count-main-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=count() on T step 10m", source: "make-series Series=count() on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "count()"}, {"T", "T"}}},
		{name: "count-main-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=count() on T step 10m by Host", source: "make-series Series=count() on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "count()"}, {"T", "T"}}},
		{name: "count-main-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=count() on T step 10m by Team=Host", source: "make-series Series=count() on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "count()"}, {"T", "T"}}},
		{name: "count-main-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=count() default=0 on T step 10m", source: "make-series Series=count() default=0 on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "count()"}, {"T", "T"}}},
		{name: "count-main-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=count() default=0 on T step 10m by Host", source: "make-series Series=count() default=0 on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "count()"}, {"T", "T"}}},
		{name: "count-main-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=count() default=0 on T step 10m by Team=Host", source: "make-series Series=count() default=0 on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "count()"}, {"T", "T"}}},
		{name: "count-alternate-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=count() on T in range(StartTime,EndTime,10m)", source: "make-series Series=count() on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "count()"}, {"T", "T"}}},
		{name: "count-alternate-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=count() on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=count() on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "count()"}, {"T", "T"}}},
		{name: "count-alternate-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=count() on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=count() on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "count()"}, {"T", "T"}}},
		{name: "count-alternate-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=count() default=0 on T in range(StartTime,EndTime,10m)", source: "make-series Series=count() default=0 on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "count()"}, {"T", "T"}}},
		{name: "count-alternate-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=count() default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=count() default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "count()"}, {"T", "T"}}},
		{name: "count-alternate-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=count() default=0 on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=count() default=0 on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "count()"}, {"T", "T"}}},
		{name: "sum-main-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) on T step 10m", source: "make-series Series=sum(Value) on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "sum(Value)"}, {"T", "T"}}},
		{name: "sum-main-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) on T step 10m by Host", source: "make-series Series=sum(Value) on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "sum(Value)"}, {"T", "T"}}},
		{name: "sum-main-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) on T step 10m by Team=Host", source: "make-series Series=sum(Value) on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "sum(Value)"}, {"T", "T"}}},
		{name: "sum-main-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T step 10m", source: "make-series Series=sum(Value) default=0 on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "sum(Value)"}, {"T", "T"}}},
		{name: "sum-main-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T step 10m by Host", source: "make-series Series=sum(Value) default=0 on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "sum(Value)"}, {"T", "T"}}},
		{name: "sum-main-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T step 10m by Team=Host", source: "make-series Series=sum(Value) default=0 on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "sum(Value)"}, {"T", "T"}}},
		{name: "sum-alternate-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) on T in range(StartTime,EndTime,10m)", source: "make-series Series=sum(Value) on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "sum(Value)"}, {"T", "T"}}},
		{name: "sum-alternate-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=sum(Value) on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "sum(Value)"}, {"T", "T"}}},
		{name: "sum-alternate-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=sum(Value) on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "sum(Value)"}, {"T", "T"}}},
		{name: "sum-alternate-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m)", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "sum(Value)"}, {"T", "T"}}},
		{name: "sum-alternate-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "sum(Value)"}, {"T", "T"}}},
		{name: "sum-alternate-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "sum(Value)"}, {"T", "T"}}},
		{name: "min-main-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=min(Value) on T step 10m", source: "make-series Series=min(Value) on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "min(Value)"}, {"T", "T"}}},
		{name: "min-main-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=min(Value) on T step 10m by Host", source: "make-series Series=min(Value) on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "min(Value)"}, {"T", "T"}}},
		{name: "min-main-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=min(Value) on T step 10m by Team=Host", source: "make-series Series=min(Value) on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "min(Value)"}, {"T", "T"}}},
		{name: "min-main-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=min(Value) default=0 on T step 10m", source: "make-series Series=min(Value) default=0 on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "min(Value)"}, {"T", "T"}}},
		{name: "min-main-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=min(Value) default=0 on T step 10m by Host", source: "make-series Series=min(Value) default=0 on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "min(Value)"}, {"T", "T"}}},
		{name: "min-main-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=min(Value) default=0 on T step 10m by Team=Host", source: "make-series Series=min(Value) default=0 on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "min(Value)"}, {"T", "T"}}},
		{name: "min-alternate-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=min(Value) on T in range(StartTime,EndTime,10m)", source: "make-series Series=min(Value) on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "min(Value)"}, {"T", "T"}}},
		{name: "min-alternate-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=min(Value) on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=min(Value) on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "min(Value)"}, {"T", "T"}}},
		{name: "min-alternate-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=min(Value) on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=min(Value) on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "min(Value)"}, {"T", "T"}}},
		{name: "min-alternate-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=min(Value) default=0 on T in range(StartTime,EndTime,10m)", source: "make-series Series=min(Value) default=0 on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "min(Value)"}, {"T", "T"}}},
		{name: "min-alternate-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=min(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=min(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "min(Value)"}, {"T", "T"}}},
		{name: "min-alternate-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=min(Value) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=min(Value) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "min(Value)"}, {"T", "T"}}},
		{name: "max-main-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=max(Value) on T step 10m", source: "make-series Series=max(Value) on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "max(Value)"}, {"T", "T"}}},
		{name: "max-main-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=max(Value) on T step 10m by Host", source: "make-series Series=max(Value) on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "max(Value)"}, {"T", "T"}}},
		{name: "max-main-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=max(Value) on T step 10m by Team=Host", source: "make-series Series=max(Value) on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "max(Value)"}, {"T", "T"}}},
		{name: "max-main-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=max(Value) default=0 on T step 10m", source: "make-series Series=max(Value) default=0 on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "max(Value)"}, {"T", "T"}}},
		{name: "max-main-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=max(Value) default=0 on T step 10m by Host", source: "make-series Series=max(Value) default=0 on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "max(Value)"}, {"T", "T"}}},
		{name: "max-main-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=max(Value) default=0 on T step 10m by Team=Host", source: "make-series Series=max(Value) default=0 on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "max(Value)"}, {"T", "T"}}},
		{name: "max-alternate-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=max(Value) on T in range(StartTime,EndTime,10m)", source: "make-series Series=max(Value) on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "max(Value)"}, {"T", "T"}}},
		{name: "max-alternate-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=max(Value) on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=max(Value) on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "max(Value)"}, {"T", "T"}}},
		{name: "max-alternate-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=max(Value) on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=max(Value) on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "max(Value)"}, {"T", "T"}}},
		{name: "max-alternate-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=max(Value) default=0 on T in range(StartTime,EndTime,10m)", source: "make-series Series=max(Value) default=0 on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "max(Value)"}, {"T", "T"}}},
		{name: "max-alternate-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=max(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=max(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "max(Value)"}, {"T", "T"}}},
		{name: "max-alternate-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=max(Value) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=max(Value) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "max(Value)"}, {"T", "T"}}},
		{name: "avg-main-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=avg(Value) on T step 10m", source: "make-series Series=avg(Value) on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "avg(Value)"}, {"T", "T"}}},
		{name: "avg-main-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=avg(Value) on T step 10m by Host", source: "make-series Series=avg(Value) on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "avg(Value)"}, {"T", "T"}}},
		{name: "avg-main-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=avg(Value) on T step 10m by Team=Host", source: "make-series Series=avg(Value) on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "avg(Value)"}, {"T", "T"}}},
		{name: "avg-main-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=avg(Value) default=0 on T step 10m", source: "make-series Series=avg(Value) default=0 on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "avg(Value)"}, {"T", "T"}}},
		{name: "avg-main-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=avg(Value) default=0 on T step 10m by Host", source: "make-series Series=avg(Value) default=0 on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "avg(Value)"}, {"T", "T"}}},
		{name: "avg-main-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=avg(Value) default=0 on T step 10m by Team=Host", source: "make-series Series=avg(Value) default=0 on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "avg(Value)"}, {"T", "T"}}},
		{name: "avg-alternate-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=avg(Value) on T in range(StartTime,EndTime,10m)", source: "make-series Series=avg(Value) on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "avg(Value)"}, {"T", "T"}}},
		{name: "avg-alternate-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=avg(Value) on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=avg(Value) on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "avg(Value)"}, {"T", "T"}}},
		{name: "avg-alternate-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=avg(Value) on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=avg(Value) on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "avg(Value)"}, {"T", "T"}}},
		{name: "avg-alternate-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=avg(Value) default=0 on T in range(StartTime,EndTime,10m)", source: "make-series Series=avg(Value) default=0 on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "avg(Value)"}, {"T", "T"}}},
		{name: "avg-alternate-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=avg(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=avg(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "avg(Value)"}, {"T", "T"}}},
		{name: "avg-alternate-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=avg(Value) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=avg(Value) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "avg(Value)"}, {"T", "T"}}},
		{name: "dcount-main-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=dcount(Value) on T step 10m", source: "make-series Series=dcount(Value) on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "dcount(Value)"}, {"T", "T"}}},
		{name: "dcount-main-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=dcount(Value) on T step 10m by Host", source: "make-series Series=dcount(Value) on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "dcount(Value)"}, {"T", "T"}}},
		{name: "dcount-main-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=dcount(Value) on T step 10m by Team=Host", source: "make-series Series=dcount(Value) on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "dcount(Value)"}, {"T", "T"}}},
		{name: "dcount-main-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=dcount(Value) default=0 on T step 10m", source: "make-series Series=dcount(Value) default=0 on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "dcount(Value)"}, {"T", "T"}}},
		{name: "dcount-main-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=dcount(Value) default=0 on T step 10m by Host", source: "make-series Series=dcount(Value) default=0 on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "dcount(Value)"}, {"T", "T"}}},
		{name: "dcount-main-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=dcount(Value) default=0 on T step 10m by Team=Host", source: "make-series Series=dcount(Value) default=0 on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "dcount(Value)"}, {"T", "T"}}},
		{name: "dcount-alternate-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=dcount(Value) on T in range(StartTime,EndTime,10m)", source: "make-series Series=dcount(Value) on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "dcount(Value)"}, {"T", "T"}}},
		{name: "dcount-alternate-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=dcount(Value) on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=dcount(Value) on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "dcount(Value)"}, {"T", "T"}}},
		{name: "dcount-alternate-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=dcount(Value) on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=dcount(Value) on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "dcount(Value)"}, {"T", "T"}}},
		{name: "dcount-alternate-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=dcount(Value) default=0 on T in range(StartTime,EndTime,10m)", source: "make-series Series=dcount(Value) default=0 on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "dcount(Value)"}, {"T", "T"}}},
		{name: "dcount-alternate-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=dcount(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=dcount(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "dcount(Value)"}, {"T", "T"}}},
		{name: "dcount-alternate-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=dcount(Value) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=dcount(Value) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "dcount(Value)"}, {"T", "T"}}},
		{name: "stdev-main-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=stdev(Value) on T step 10m", source: "make-series Series=stdev(Value) on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "stdev(Value)"}, {"T", "T"}}},
		{name: "stdev-main-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=stdev(Value) on T step 10m by Host", source: "make-series Series=stdev(Value) on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "stdev(Value)"}, {"T", "T"}}},
		{name: "stdev-main-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=stdev(Value) on T step 10m by Team=Host", source: "make-series Series=stdev(Value) on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "stdev(Value)"}, {"T", "T"}}},
		{name: "stdev-main-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=stdev(Value) default=0 on T step 10m", source: "make-series Series=stdev(Value) default=0 on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "stdev(Value)"}, {"T", "T"}}},
		{name: "stdev-main-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=stdev(Value) default=0 on T step 10m by Host", source: "make-series Series=stdev(Value) default=0 on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "stdev(Value)"}, {"T", "T"}}},
		{name: "stdev-main-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=stdev(Value) default=0 on T step 10m by Team=Host", source: "make-series Series=stdev(Value) default=0 on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "stdev(Value)"}, {"T", "T"}}},
		{name: "stdev-alternate-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=stdev(Value) on T in range(StartTime,EndTime,10m)", source: "make-series Series=stdev(Value) on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "stdev(Value)"}, {"T", "T"}}},
		{name: "stdev-alternate-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=stdev(Value) on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=stdev(Value) on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "stdev(Value)"}, {"T", "T"}}},
		{name: "stdev-alternate-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=stdev(Value) on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=stdev(Value) on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "stdev(Value)"}, {"T", "T"}}},
		{name: "stdev-alternate-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=stdev(Value) default=0 on T in range(StartTime,EndTime,10m)", source: "make-series Series=stdev(Value) default=0 on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "stdev(Value)"}, {"T", "T"}}},
		{name: "stdev-alternate-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=stdev(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=stdev(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "stdev(Value)"}, {"T", "T"}}},
		{name: "stdev-alternate-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=stdev(Value) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=stdev(Value) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "stdev(Value)"}, {"T", "T"}}},
		{name: "variance-main-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variance(Value) on T step 10m", source: "make-series Series=variance(Value) on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "variance(Value)"}, {"T", "T"}}},
		{name: "variance-main-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variance(Value) on T step 10m by Host", source: "make-series Series=variance(Value) on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "variance(Value)"}, {"T", "T"}}},
		{name: "variance-main-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variance(Value) on T step 10m by Team=Host", source: "make-series Series=variance(Value) on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "variance(Value)"}, {"T", "T"}}},
		{name: "variance-main-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variance(Value) default=0 on T step 10m", source: "make-series Series=variance(Value) default=0 on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "variance(Value)"}, {"T", "T"}}},
		{name: "variance-main-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variance(Value) default=0 on T step 10m by Host", source: "make-series Series=variance(Value) default=0 on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "variance(Value)"}, {"T", "T"}}},
		{name: "variance-main-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variance(Value) default=0 on T step 10m by Team=Host", source: "make-series Series=variance(Value) default=0 on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "variance(Value)"}, {"T", "T"}}},
		{name: "variance-alternate-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variance(Value) on T in range(StartTime,EndTime,10m)", source: "make-series Series=variance(Value) on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "variance(Value)"}, {"T", "T"}}},
		{name: "variance-alternate-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variance(Value) on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=variance(Value) on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "variance(Value)"}, {"T", "T"}}},
		{name: "variance-alternate-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variance(Value) on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=variance(Value) on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "variance(Value)"}, {"T", "T"}}},
		{name: "variance-alternate-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variance(Value) default=0 on T in range(StartTime,EndTime,10m)", source: "make-series Series=variance(Value) default=0 on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "variance(Value)"}, {"T", "T"}}},
		{name: "variance-alternate-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variance(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=variance(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "variance(Value)"}, {"T", "T"}}},
		{name: "variance-alternate-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variance(Value) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=variance(Value) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "variance(Value)"}, {"T", "T"}}},
		{name: "variancep-main-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variancep(Value) on T step 10m", source: "make-series Series=variancep(Value) on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "variancep(Value)"}, {"T", "T"}}},
		{name: "variancep-main-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variancep(Value) on T step 10m by Host", source: "make-series Series=variancep(Value) on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "variancep(Value)"}, {"T", "T"}}},
		{name: "variancep-main-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variancep(Value) on T step 10m by Team=Host", source: "make-series Series=variancep(Value) on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "variancep(Value)"}, {"T", "T"}}},
		{name: "variancep-main-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variancep(Value) default=0 on T step 10m", source: "make-series Series=variancep(Value) default=0 on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "variancep(Value)"}, {"T", "T"}}},
		{name: "variancep-main-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variancep(Value) default=0 on T step 10m by Host", source: "make-series Series=variancep(Value) default=0 on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "variancep(Value)"}, {"T", "T"}}},
		{name: "variancep-main-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variancep(Value) default=0 on T step 10m by Team=Host", source: "make-series Series=variancep(Value) default=0 on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "variancep(Value)"}, {"T", "T"}}},
		{name: "variancep-alternate-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variancep(Value) on T in range(StartTime,EndTime,10m)", source: "make-series Series=variancep(Value) on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "variancep(Value)"}, {"T", "T"}}},
		{name: "variancep-alternate-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variancep(Value) on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=variancep(Value) on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "variancep(Value)"}, {"T", "T"}}},
		{name: "variancep-alternate-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variancep(Value) on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=variancep(Value) on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "variancep(Value)"}, {"T", "T"}}},
		{name: "variancep-alternate-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variancep(Value) default=0 on T in range(StartTime,EndTime,10m)", source: "make-series Series=variancep(Value) default=0 on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "variancep(Value)"}, {"T", "T"}}},
		{name: "variancep-alternate-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variancep(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=variancep(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "variancep(Value)"}, {"T", "T"}}},
		{name: "variancep-alternate-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variancep(Value) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=variancep(Value) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "variancep(Value)"}, {"T", "T"}}},
		{name: "countif-main-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=countif(Flag) on T step 10m", source: "make-series Series=countif(Flag) on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "countif(Flag)"}, {"T", "T"}}},
		{name: "countif-main-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=countif(Flag) on T step 10m by Host", source: "make-series Series=countif(Flag) on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "countif(Flag)"}, {"T", "T"}}},
		{name: "countif-main-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=countif(Flag) on T step 10m by Team=Host", source: "make-series Series=countif(Flag) on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "countif(Flag)"}, {"T", "T"}}},
		{name: "countif-main-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=countif(Flag) default=0 on T step 10m", source: "make-series Series=countif(Flag) default=0 on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "countif(Flag)"}, {"T", "T"}}},
		{name: "countif-main-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=countif(Flag) default=0 on T step 10m by Host", source: "make-series Series=countif(Flag) default=0 on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "countif(Flag)"}, {"T", "T"}}},
		{name: "countif-main-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=countif(Flag) default=0 on T step 10m by Team=Host", source: "make-series Series=countif(Flag) default=0 on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "countif(Flag)"}, {"T", "T"}}},
		{name: "countif-alternate-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=countif(Flag) on T in range(StartTime,EndTime,10m)", source: "make-series Series=countif(Flag) on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "countif(Flag)"}, {"T", "T"}}},
		{name: "countif-alternate-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=countif(Flag) on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=countif(Flag) on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "countif(Flag)"}, {"T", "T"}}},
		{name: "countif-alternate-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=countif(Flag) on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=countif(Flag) on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "countif(Flag)"}, {"T", "T"}}},
		{name: "countif-alternate-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=countif(Flag) default=0 on T in range(StartTime,EndTime,10m)", source: "make-series Series=countif(Flag) default=0 on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "countif(Flag)"}, {"T", "T"}}},
		{name: "countif-alternate-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=countif(Flag) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=countif(Flag) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "countif(Flag)"}, {"T", "T"}}},
		{name: "countif-alternate-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=countif(Flag) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=countif(Flag) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "countif(Flag)"}, {"T", "T"}}},
		{name: "sumif-main-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sumif(Value,Flag) on T step 10m", source: "make-series Series=sumif(Value,Flag) on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "sumif(Value,Flag)"}, {"T", "T"}}},
		{name: "sumif-main-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sumif(Value,Flag) on T step 10m by Host", source: "make-series Series=sumif(Value,Flag) on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "sumif(Value,Flag)"}, {"T", "T"}}},
		{name: "sumif-main-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sumif(Value,Flag) on T step 10m by Team=Host", source: "make-series Series=sumif(Value,Flag) on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "sumif(Value,Flag)"}, {"T", "T"}}},
		{name: "sumif-main-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sumif(Value,Flag) default=0 on T step 10m", source: "make-series Series=sumif(Value,Flag) default=0 on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "sumif(Value,Flag)"}, {"T", "T"}}},
		{name: "sumif-main-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sumif(Value,Flag) default=0 on T step 10m by Host", source: "make-series Series=sumif(Value,Flag) default=0 on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "sumif(Value,Flag)"}, {"T", "T"}}},
		{name: "sumif-main-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sumif(Value,Flag) default=0 on T step 10m by Team=Host", source: "make-series Series=sumif(Value,Flag) default=0 on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "sumif(Value,Flag)"}, {"T", "T"}}},
		{name: "sumif-alternate-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sumif(Value,Flag) on T in range(StartTime,EndTime,10m)", source: "make-series Series=sumif(Value,Flag) on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "sumif(Value,Flag)"}, {"T", "T"}}},
		{name: "sumif-alternate-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sumif(Value,Flag) on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=sumif(Value,Flag) on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "sumif(Value,Flag)"}, {"T", "T"}}},
		{name: "sumif-alternate-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sumif(Value,Flag) on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=sumif(Value,Flag) on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "sumif(Value,Flag)"}, {"T", "T"}}},
		{name: "sumif-alternate-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sumif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m)", source: "make-series Series=sumif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "sumif(Value,Flag)"}, {"T", "T"}}},
		{name: "sumif-alternate-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sumif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=sumif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "sumif(Value,Flag)"}, {"T", "T"}}},
		{name: "sumif-alternate-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sumif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=sumif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "sumif(Value,Flag)"}, {"T", "T"}}},
		{name: "avgif-main-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=avgif(Value,Flag) on T step 10m", source: "make-series Series=avgif(Value,Flag) on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "avgif(Value,Flag)"}, {"T", "T"}}},
		{name: "avgif-main-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=avgif(Value,Flag) on T step 10m by Host", source: "make-series Series=avgif(Value,Flag) on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "avgif(Value,Flag)"}, {"T", "T"}}},
		{name: "avgif-main-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=avgif(Value,Flag) on T step 10m by Team=Host", source: "make-series Series=avgif(Value,Flag) on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "avgif(Value,Flag)"}, {"T", "T"}}},
		{name: "avgif-main-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=avgif(Value,Flag) default=0 on T step 10m", source: "make-series Series=avgif(Value,Flag) default=0 on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "avgif(Value,Flag)"}, {"T", "T"}}},
		{name: "avgif-main-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=avgif(Value,Flag) default=0 on T step 10m by Host", source: "make-series Series=avgif(Value,Flag) default=0 on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "avgif(Value,Flag)"}, {"T", "T"}}},
		{name: "avgif-main-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=avgif(Value,Flag) default=0 on T step 10m by Team=Host", source: "make-series Series=avgif(Value,Flag) default=0 on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "avgif(Value,Flag)"}, {"T", "T"}}},
		{name: "avgif-alternate-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=avgif(Value,Flag) on T in range(StartTime,EndTime,10m)", source: "make-series Series=avgif(Value,Flag) on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "avgif(Value,Flag)"}, {"T", "T"}}},
		{name: "avgif-alternate-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=avgif(Value,Flag) on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=avgif(Value,Flag) on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "avgif(Value,Flag)"}, {"T", "T"}}},
		{name: "avgif-alternate-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=avgif(Value,Flag) on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=avgif(Value,Flag) on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "avgif(Value,Flag)"}, {"T", "T"}}},
		{name: "avgif-alternate-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=avgif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m)", source: "make-series Series=avgif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "avgif(Value,Flag)"}, {"T", "T"}}},
		{name: "avgif-alternate-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=avgif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=avgif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "avgif(Value,Flag)"}, {"T", "T"}}},
		{name: "avgif-alternate-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=avgif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=avgif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "avgif(Value,Flag)"}, {"T", "T"}}},
		{name: "minif-main-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=minif(Value,Flag) on T step 10m", source: "make-series Series=minif(Value,Flag) on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "minif(Value,Flag)"}, {"T", "T"}}},
		{name: "minif-main-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=minif(Value,Flag) on T step 10m by Host", source: "make-series Series=minif(Value,Flag) on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "minif(Value,Flag)"}, {"T", "T"}}},
		{name: "minif-main-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=minif(Value,Flag) on T step 10m by Team=Host", source: "make-series Series=minif(Value,Flag) on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "minif(Value,Flag)"}, {"T", "T"}}},
		{name: "minif-main-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=minif(Value,Flag) default=0 on T step 10m", source: "make-series Series=minif(Value,Flag) default=0 on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "minif(Value,Flag)"}, {"T", "T"}}},
		{name: "minif-main-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=minif(Value,Flag) default=0 on T step 10m by Host", source: "make-series Series=minif(Value,Flag) default=0 on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "minif(Value,Flag)"}, {"T", "T"}}},
		{name: "minif-main-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=minif(Value,Flag) default=0 on T step 10m by Team=Host", source: "make-series Series=minif(Value,Flag) default=0 on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "minif(Value,Flag)"}, {"T", "T"}}},
		{name: "minif-alternate-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=minif(Value,Flag) on T in range(StartTime,EndTime,10m)", source: "make-series Series=minif(Value,Flag) on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "minif(Value,Flag)"}, {"T", "T"}}},
		{name: "minif-alternate-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=minif(Value,Flag) on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=minif(Value,Flag) on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "minif(Value,Flag)"}, {"T", "T"}}},
		{name: "minif-alternate-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=minif(Value,Flag) on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=minif(Value,Flag) on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "minif(Value,Flag)"}, {"T", "T"}}},
		{name: "minif-alternate-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=minif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m)", source: "make-series Series=minif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "minif(Value,Flag)"}, {"T", "T"}}},
		{name: "minif-alternate-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=minif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=minif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "minif(Value,Flag)"}, {"T", "T"}}},
		{name: "minif-alternate-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=minif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=minif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "minif(Value,Flag)"}, {"T", "T"}}},
		{name: "maxif-main-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=maxif(Value,Flag) on T step 10m", source: "make-series Series=maxif(Value,Flag) on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "maxif(Value,Flag)"}, {"T", "T"}}},
		{name: "maxif-main-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=maxif(Value,Flag) on T step 10m by Host", source: "make-series Series=maxif(Value,Flag) on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "maxif(Value,Flag)"}, {"T", "T"}}},
		{name: "maxif-main-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=maxif(Value,Flag) on T step 10m by Team=Host", source: "make-series Series=maxif(Value,Flag) on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "maxif(Value,Flag)"}, {"T", "T"}}},
		{name: "maxif-main-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=maxif(Value,Flag) default=0 on T step 10m", source: "make-series Series=maxif(Value,Flag) default=0 on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "maxif(Value,Flag)"}, {"T", "T"}}},
		{name: "maxif-main-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=maxif(Value,Flag) default=0 on T step 10m by Host", source: "make-series Series=maxif(Value,Flag) default=0 on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "maxif(Value,Flag)"}, {"T", "T"}}},
		{name: "maxif-main-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=maxif(Value,Flag) default=0 on T step 10m by Team=Host", source: "make-series Series=maxif(Value,Flag) default=0 on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "maxif(Value,Flag)"}, {"T", "T"}}},
		{name: "maxif-alternate-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=maxif(Value,Flag) on T in range(StartTime,EndTime,10m)", source: "make-series Series=maxif(Value,Flag) on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "maxif(Value,Flag)"}, {"T", "T"}}},
		{name: "maxif-alternate-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=maxif(Value,Flag) on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=maxif(Value,Flag) on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "maxif(Value,Flag)"}, {"T", "T"}}},
		{name: "maxif-alternate-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=maxif(Value,Flag) on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=maxif(Value,Flag) on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "maxif(Value,Flag)"}, {"T", "T"}}},
		{name: "maxif-alternate-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=maxif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m)", source: "make-series Series=maxif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "maxif(Value,Flag)"}, {"T", "T"}}},
		{name: "maxif-alternate-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=maxif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=maxif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "maxif(Value,Flag)"}, {"T", "T"}}},
		{name: "maxif-alternate-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=maxif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=maxif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "maxif(Value,Flag)"}, {"T", "T"}}},
		{name: "dcountif-main-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=dcountif(Value,Flag) on T step 10m", source: "make-series Series=dcountif(Value,Flag) on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "dcountif(Value,Flag)"}, {"T", "T"}}},
		{name: "dcountif-main-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=dcountif(Value,Flag) on T step 10m by Host", source: "make-series Series=dcountif(Value,Flag) on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "dcountif(Value,Flag)"}, {"T", "T"}}},
		{name: "dcountif-main-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=dcountif(Value,Flag) on T step 10m by Team=Host", source: "make-series Series=dcountif(Value,Flag) on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "dcountif(Value,Flag)"}, {"T", "T"}}},
		{name: "dcountif-main-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=dcountif(Value,Flag) default=0 on T step 10m", source: "make-series Series=dcountif(Value,Flag) default=0 on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "dcountif(Value,Flag)"}, {"T", "T"}}},
		{name: "dcountif-main-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=dcountif(Value,Flag) default=0 on T step 10m by Host", source: "make-series Series=dcountif(Value,Flag) default=0 on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "dcountif(Value,Flag)"}, {"T", "T"}}},
		{name: "dcountif-main-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=dcountif(Value,Flag) default=0 on T step 10m by Team=Host", source: "make-series Series=dcountif(Value,Flag) default=0 on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "dcountif(Value,Flag)"}, {"T", "T"}}},
		{name: "dcountif-alternate-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=dcountif(Value,Flag) on T in range(StartTime,EndTime,10m)", source: "make-series Series=dcountif(Value,Flag) on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "dcountif(Value,Flag)"}, {"T", "T"}}},
		{name: "dcountif-alternate-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=dcountif(Value,Flag) on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=dcountif(Value,Flag) on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "dcountif(Value,Flag)"}, {"T", "T"}}},
		{name: "dcountif-alternate-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=dcountif(Value,Flag) on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=dcountif(Value,Flag) on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "dcountif(Value,Flag)"}, {"T", "T"}}},
		{name: "dcountif-alternate-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=dcountif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m)", source: "make-series Series=dcountif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "dcountif(Value,Flag)"}, {"T", "T"}}},
		{name: "dcountif-alternate-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=dcountif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=dcountif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "dcountif(Value,Flag)"}, {"T", "T"}}},
		{name: "dcountif-alternate-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=dcountif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=dcountif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "dcountif(Value,Flag)"}, {"T", "T"}}},
		{name: "varianceif-main-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=varianceif(Value,Flag) on T step 10m", source: "make-series Series=varianceif(Value,Flag) on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "varianceif(Value,Flag)"}, {"T", "T"}}},
		{name: "varianceif-main-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=varianceif(Value,Flag) on T step 10m by Host", source: "make-series Series=varianceif(Value,Flag) on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "varianceif(Value,Flag)"}, {"T", "T"}}},
		{name: "varianceif-main-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=varianceif(Value,Flag) on T step 10m by Team=Host", source: "make-series Series=varianceif(Value,Flag) on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "varianceif(Value,Flag)"}, {"T", "T"}}},
		{name: "varianceif-main-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=varianceif(Value,Flag) default=0 on T step 10m", source: "make-series Series=varianceif(Value,Flag) default=0 on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "varianceif(Value,Flag)"}, {"T", "T"}}},
		{name: "varianceif-main-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=varianceif(Value,Flag) default=0 on T step 10m by Host", source: "make-series Series=varianceif(Value,Flag) default=0 on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "varianceif(Value,Flag)"}, {"T", "T"}}},
		{name: "varianceif-main-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=varianceif(Value,Flag) default=0 on T step 10m by Team=Host", source: "make-series Series=varianceif(Value,Flag) default=0 on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "varianceif(Value,Flag)"}, {"T", "T"}}},
		{name: "varianceif-alternate-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=varianceif(Value,Flag) on T in range(StartTime,EndTime,10m)", source: "make-series Series=varianceif(Value,Flag) on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "varianceif(Value,Flag)"}, {"T", "T"}}},
		{name: "varianceif-alternate-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=varianceif(Value,Flag) on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=varianceif(Value,Flag) on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "varianceif(Value,Flag)"}, {"T", "T"}}},
		{name: "varianceif-alternate-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=varianceif(Value,Flag) on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=varianceif(Value,Flag) on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "varianceif(Value,Flag)"}, {"T", "T"}}},
		{name: "varianceif-alternate-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=varianceif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m)", source: "make-series Series=varianceif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "varianceif(Value,Flag)"}, {"T", "T"}}},
		{name: "varianceif-alternate-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=varianceif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=varianceif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "varianceif(Value,Flag)"}, {"T", "T"}}},
		{name: "varianceif-alternate-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=varianceif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=varianceif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "varianceif(Value,Flag)"}, {"T", "T"}}},
		{name: "variancepif-main-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variancepif(Value,Flag) on T step 10m", source: "make-series Series=variancepif(Value,Flag) on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "variancepif(Value,Flag)"}, {"T", "T"}}},
		{name: "variancepif-main-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variancepif(Value,Flag) on T step 10m by Host", source: "make-series Series=variancepif(Value,Flag) on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "variancepif(Value,Flag)"}, {"T", "T"}}},
		{name: "variancepif-main-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variancepif(Value,Flag) on T step 10m by Team=Host", source: "make-series Series=variancepif(Value,Flag) on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "variancepif(Value,Flag)"}, {"T", "T"}}},
		{name: "variancepif-main-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variancepif(Value,Flag) default=0 on T step 10m", source: "make-series Series=variancepif(Value,Flag) default=0 on T step 10m", outputs: []makeSeriesExpectedOutput{{"Series", "variancepif(Value,Flag)"}, {"T", "T"}}},
		{name: "variancepif-main-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variancepif(Value,Flag) default=0 on T step 10m by Host", source: "make-series Series=variancepif(Value,Flag) default=0 on T step 10m by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "variancepif(Value,Flag)"}, {"T", "T"}}},
		{name: "variancepif-main-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variancepif(Value,Flag) default=0 on T step 10m by Team=Host", source: "make-series Series=variancepif(Value,Flag) default=0 on T step 10m by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "variancepif(Value,Flag)"}, {"T", "T"}}},
		{name: "variancepif-alternate-False-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variancepif(Value,Flag) on T in range(StartTime,EndTime,10m)", source: "make-series Series=variancepif(Value,Flag) on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "variancepif(Value,Flag)"}, {"T", "T"}}},
		{name: "variancepif-alternate-False-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variancepif(Value,Flag) on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=variancepif(Value,Flag) on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "variancepif(Value,Flag)"}, {"T", "T"}}},
		{name: "variancepif-alternate-False-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variancepif(Value,Flag) on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=variancepif(Value,Flag) on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "variancepif(Value,Flag)"}, {"T", "T"}}},
		{name: "variancepif-alternate-True-none", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variancepif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m)", source: "make-series Series=variancepif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"Series", "variancepif(Value,Flag)"}, {"T", "T"}}},
		{name: "variancepif-alternate-True-bare", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variancepif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=variancepif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "variancepif(Value,Flag)"}, {"T", "T"}}},
		{name: "variancepif-alternate-True-alias", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=variancepif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", source: "make-series Series=variancepif(Value,Flag) default=0 on T in range(StartTime,EndTime,10m) by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "variancepif(Value,Flag)"}, {"T", "T"}}},
		{name: "main-control", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series RatioSeries=sum(_BilledSize) on TimeGenerated step 10m by Resource=_ResourceId", source: "make-series RatioSeries=sum(_BilledSize) on TimeGenerated step 10m by Resource=_ResourceId", outputs: []makeSeriesExpectedOutput{{"Resource", "_ResourceId"}, {"RatioSeries", "sum(_BilledSize)"}, {"TimeGenerated", "TimeGenerated"}}},
		{name: "default-only", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series RatioSeries=sum(_BilledSize) default=0 on TimeGenerated step 10m by Resource=_ResourceId", source: "make-series RatioSeries=sum(_BilledSize) default=0 on TimeGenerated step 10m by Resource=_ResourceId", outputs: []makeSeriesExpectedOutput{{"Resource", "_ResourceId"}, {"RatioSeries", "sum(_BilledSize)"}, {"TimeGenerated", "TimeGenerated"}}},
		{name: "bare-only", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series RatioSeries=sum(_BilledSize) on TimeGenerated step 10m by _ResourceId", source: "make-series RatioSeries=sum(_BilledSize) on TimeGenerated step 10m by _ResourceId", outputs: []makeSeriesExpectedOutput{{"_ResourceId", "_ResourceId"}, {"RatioSeries", "sum(_BilledSize)"}, {"TimeGenerated", "TimeGenerated"}}},
		{name: "alternate-only", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series RatioSeries=sum(_BilledSize) on TimeGenerated in range(StartTime,EndTime,10m) by Resource=_ResourceId", source: "make-series RatioSeries=sum(_BilledSize) on TimeGenerated in range(StartTime,EndTime,10m) by Resource=_ResourceId", outputs: []makeSeriesExpectedOutput{{"Resource", "_ResourceId"}, {"RatioSeries", "sum(_BilledSize)"}, {"TimeGenerated", "TimeGenerated"}}},
		{name: "source509-minimized", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series RatioSeries=sum(_BilledSize) default=0 on TimeGenerated in range(StartTime,EndTime,10m) by _ResourceId", source: "make-series RatioSeries=sum(_BilledSize) default=0 on TimeGenerated in range(StartTime,EndTime,10m) by _ResourceId", outputs: []makeSeriesExpectedOutput{{"_ResourceId", "_ResourceId"}, {"RatioSeries", "sum(_BilledSize)"}, {"TimeGenerated", "TimeGenerated"}}},
		{name: "source233-minimized", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Requests=count() default = 0 on timestamp in range(StartTime, EndTime, 1h) by type", source: "make-series Requests=count() default = 0 on timestamp in range(StartTime, EndTime, 1h) by type", outputs: []makeSeriesExpectedOutput{{"type", "type"}, {"Requests", "count()"}, {"timestamp", "timestamp"}}},
		{name: "source515-minimized", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series RatioSeries=avg(AgentLatencySeconds) default=0 on TimeGenerated in range(StartTime , EndTime,10m)", source: "make-series RatioSeries=avg(AgentLatencySeconds) default=0 on TimeGenerated in range(StartTime , EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"RatioSeries", "avg(AgentLatencySeconds)"}, {"TimeGenerated", "TimeGenerated"}}},
		{name: "actual-projected-input", query: "let StartTime=ago(6h); let EndTime=now(); Events | project V=Value,Time=T,H=Host | make-series Series=sum(V) default=0 on Time in range(StartTime,EndTime,10m) by H", source: "make-series Series=sum(V) default=0 on Time in range(StartTime,EndTime,10m) by H", outputs: []makeSeriesExpectedOutput{{"H", "H"}, {"Series", "sum(V)"}, {"Time", "Time"}}},
		{name: "upstream-filter", query: "let StartTime=ago(6h); let EndTime=now(); Events | where Keep == 1 | make-series Series=sum(V) default=0 on Time in range(StartTime,EndTime,10m) by H", source: "make-series Series=sum(V) default=0 on Time in range(StartTime,EndTime,10m) by H", outputs: []makeSeriesExpectedOutput{{"H", "H"}, {"Series", "sum(V)"}, {"Time", "Time"}}, upstream: true},
		{name: "grouped-positive", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(V) default=0 on Time in range(StartTime,EndTime,10m) by H | where (Series == 1 or H == \"a\") and Time == datetime(2026-01-01)", source: "make-series Series=sum(V) default=0 on Time in range(StartTime,EndTime,10m) by H", outputs: []makeSeriesExpectedOutput{{"H", "H"}, {"Series", "sum(V)"}, {"Time", "Time"}}, grouped: true},
		{name: "closed-output-missing-input", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(V) default=0 on Time in range(StartTime,EndTime,10m) by H | where V == 1", source: "make-series Series=sum(V) default=0 on Time in range(StartTime,EndTime,10m) by H", outputs: []makeSeriesExpectedOutput{{"H", "H"}, {"Series", "sum(V)"}, {"Time", "Time"}}, absent: true},
		{name: "quoted-trivia", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series [\"Series Out\"]=sum( /* value */ [\"Value\"]) default /* fill */ = 0 on [\"Time Out\"] in range(StartTime, EndTime, 10m) by [\"Host Out\"]", source: "make-series [\"Series Out\"]=sum( /* value */ [\"Value\"]) default /* fill */ = 0 on [\"Time Out\"] in range(StartTime, EndTime, 10m) by [\"Host Out\"]", outputs: []makeSeriesExpectedOutput{{"Host Out", "[\"Host Out\"]"}, {"Series Out", "sum( /* value */ [\"Value\"])"}, {"Time Out", "[\"Time Out\"]"}}},
		{name: "foreign-owner", query: "let F=(X:(T:datetime,Value:long,Host:string)){let StartTime=ago(6h); let EndTime=now(); X | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host}; F(datatable(T:datetime,Value:long,Host:string)[datetime(2026-01-01),1,\"a\"]) | where Series == 1", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "sum(Value)"}, {"T", "T"}}, foreign: true},
		{name: "default-one", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=1 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=sum(Value) default=1 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "default-real", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0.0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=sum(Value) default=0.0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "default-negative-zero", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=-0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=sum(Value) default=-0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "default-expression", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=1-1 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=sum(Value) default=1-1 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "default-null", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=double(null) on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=sum(Value) default=double(null) on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "default-name", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=Zero on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=sum(Value) default=Zero on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "duplicate-default", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=sum(Value) default=0 default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "numeric-bounds", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range(0,10,10m) by Host", source: "make-series Series=sum(Value) default=0 on T in range(0,10,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "literal-start", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range(datetime(2026-01-01),EndTime,10m) by Host", source: "make-series Series=sum(Value) default=0 on T in range(datetime(2026-01-01),EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "call-start", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range(ago(6h),EndTime,10m) by Host", source: "make-series Series=sum(Value) default=0 on T in range(ago(6h),EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "arithmetic-stop", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime+1h,10m) by Host", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime+1h,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "member-start", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range(Config.StartTime,EndTime,10m) by Host", source: "make-series Series=sum(Value) default=0 on T in range(Config.StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "indexed-start", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range(Bounds[0],EndTime,10m) by Host", source: "make-series Series=sum(Value) default=0 on T in range(Bounds[0],EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "empty-start", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range( ,EndTime,10m) by Host", source: "make-series Series=sum(Value) default=0 on T in range( ,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "missing-stop", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range(StartTime,,10m) by Host", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "two-range-args", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime) by Host", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "four-range-args", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m,1) by Host", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m,1) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "range-not-call", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range by Host", source: "make-series Series=sum(Value) default=0 on T in range by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "quoted-range", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in ['range'](StartTime,EndTime,10m) by Host", source: "make-series Series=sum(Value) default=0 on T in ['range'](StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "main-bounds", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T from StartTime to EndTime step 10m by Host", source: "make-series Series=sum(Value) default=0 on T from StartTime to EndTime step 10m by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "zero-step", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,0m) by Host", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,0m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "negative-step", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,-10m) by Host", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,-10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "numeric-step", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,1) by Host", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,1) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "scalar-step", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,Duration) by Host", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,Duration) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "computed-step", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,5m+5m) by Host", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,5m+5m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "month-step", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,1M) by Host", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,1M) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "year-step", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,1y) by Host", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,1y) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "two-groups", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host , Other", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host , Other", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "computed-bare-group", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by strcat(Host,\"x\")", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by strcat(Host,\"x\")", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "empty-group", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by ['']", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by ['']", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "metric-group-collision", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Series", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Series", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "axis-group-collision", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by T", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by T", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "metric-axis-collision", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series T=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series T=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "two-metrics", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value),Other=count() default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=sum(Value),Other=count() default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "automatic-metric", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "computed-value", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value+1) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=sum(Value+1) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "computed-axis", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T+1h in range(StartTime,EndTime,10m) by Host", source: "make-series Series=sum(Value) default=0 on T+1h in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "kind-option", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series kind=nonempty Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series kind=nonempty Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "missing-step", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T by Host", source: "make-series Series=sum(Value) default=0 on T by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "selected-callee-shadow", query: "let sum=1; let StartTime=ago(6h); let EndTime=now(); Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "missing-row-value", query: "let StartTime=ago(6h); let EndTime=now(); Events | project T,Host | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "scalar-only-row-value", query: "let Value=1; let StartTime=ago(6h); let EndTime=now(); Events | project T,Host | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "missing-row-axis", query: "let StartTime=ago(6h); let EndTime=now(); Events | project Value,Host | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "missing-row-group", query: "let StartTime=ago(6h); let EndTime=now(); Events | project Value,T | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "root-retained509", query: "let StartTime=ago(6h); let EndTime=now(); T | make-series RatioSeries=sum(_BilledSize) default=0 on TimeGenerated in range(StartTime, EndTime, 10m) by _ResourceId", source: "make-series RatioSeries=sum(_BilledSize) default=0 on TimeGenerated in range(StartTime, EndTime, 10m) by _ResourceId", outputs: []makeSeriesExpectedOutput{{"_ResourceId", "_ResourceId"}, {"RatioSeries", "sum(_BilledSize)"}, {"TimeGenerated", "TimeGenerated"}}},
		{name: "root-bare_count", query: "let StartTime=ago(6h); let EndTime=now(); T | make-series Requests=count() default=0 on timestamp in range(StartTime, EndTime, 1h) by type", source: "make-series Requests=count() default=0 on timestamp in range(StartTime, EndTime, 1h) by type", outputs: []makeSeriesExpectedOutput{{"type", "type"}, {"Requests", "count()"}, {"timestamp", "timestamp"}}},
		{name: "root-avg_nogroup", query: "let StartTime=ago(6h); let EndTime=now(); T | make-series RatioSeries=avg(AgentLatencySeconds) default=0 on TimeGenerated in range(StartTime,EndTime,10m)", source: "make-series RatioSeries=avg(AgentLatencySeconds) default=0 on TimeGenerated in range(StartTime,EndTime,10m)", outputs: []makeSeriesExpectedOutput{{"RatioSeries", "avg(AgentLatencySeconds)"}, {"TimeGenerated", "TimeGenerated"}}},
		{name: "root-main_default_bare", query: "let StartTime=ago(6h); let EndTime=now(); T | make-series total=sum(bytes) default=0 on ts step 1h by host", source: "make-series total=sum(bytes) default=0 on ts step 1h by host", outputs: []makeSeriesExpectedOutput{{"host", "host"}, {"total", "sum(bytes)"}, {"ts", "ts"}}},
		{name: "root-alternate_explicit", query: "let StartTime=ago(6h); let EndTime=now(); T | make-series total=sum(bytes) on ts in range(StartTime,EndTime,1h) by group=host", source: "make-series total=sum(bytes) on ts in range(StartTime,EndTime,1h) by group=host", outputs: []makeSeriesExpectedOutput{{"group", "host"}, {"total", "sum(bytes)"}, {"ts", "ts"}}},
		{name: "root-old_main", query: "let StartTime=ago(6h); let EndTime=now(); T | make-series total=sum(bytes) on ts step 1h by group=host", source: "make-series total=sum(bytes) on ts step 1h by group=host", outputs: []makeSeriesExpectedOutput{{"group", "host"}, {"total", "sum(bytes)"}, {"ts", "ts"}}},
		{name: "root-computed_low_bound", query: "let StartTime=ago(6h); let EndTime=now(); T | make-series total=sum(bytes) on ts in range(ago(1h),EndTime,1h)", source: "make-series total=sum(bytes) on ts in range(ago(1h),EndTime,1h)", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "root-computed_high_bound", query: "let StartTime=ago(6h); let EndTime=now(); T | make-series total=sum(bytes) on ts in range(StartTime,now(),1h)", source: "make-series total=sum(bytes) on ts in range(StartTime,now(),1h)", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "root-literal_bound", query: "let StartTime=ago(6h); let EndTime=now(); T | make-series total=sum(bytes) on ts in range(0,100,1h)", source: "make-series total=sum(bytes) on ts in range(0,100,1h)", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "root-computed_step", query: "let StartTime=ago(6h); let EndTime=now(); T | make-series total=sum(bytes) on ts in range(StartTime,EndTime,step)", source: "make-series total=sum(bytes) on ts in range(StartTime,EndTime,step)", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "root-nonzero_default", query: "let StartTime=ago(6h); let EndTime=now(); T | make-series total=sum(bytes) default=1 on ts step 1h", source: "make-series total=sum(bytes) default=1 on ts step 1h", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "root-null_default", query: "let StartTime=ago(6h); let EndTime=now(); T | make-series total=sum(bytes) default=double(null) on ts step 1h", source: "make-series total=sum(bytes) default=double(null) on ts step 1h", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "root-multiple_groups", query: "let StartTime=ago(6h); let EndTime=now(); T | make-series total=sum(bytes) default=0 on ts in range(StartTime,EndTime,1h) by host,zone", source: "make-series total=sum(bytes) default=0 on ts in range(StartTime,EndTime,1h) by host,zone", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "root-computed_group", query: "let StartTime=ago(6h); let EndTime=now(); T | make-series total=sum(bytes) default=0 on ts in range(StartTime,EndTime,1h) by group=tostring(host)", source: "make-series total=sum(bytes) default=0 on ts in range(StartTime,EndTime,1h) by group=tostring(host)", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "root-computed_metric", query: "let StartTime=ago(6h); let EndTime=now(); T | make-series total=sum(bytes/1024) default=0 on ts in range(StartTime,EndTime,1h) by host", source: "make-series total=sum(bytes/1024) default=0 on ts in range(StartTime,EndTime,1h) by host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "root-duplicate_axis", query: "let StartTime=ago(6h); let EndTime=now(); T | make-series ts=sum(bytes) default=0 on ts in range(StartTime,EndTime,1h)", source: "make-series ts=sum(bytes) default=0 on ts in range(StartTime,EndTime,1h)", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "root-duplicate_bare_group", query: "let StartTime=ago(6h); let EndTime=now(); T | make-series total=sum(bytes) default=0 on ts in range(StartTime,EndTime,1h) by total", source: "make-series total=sum(bytes) default=0 on ts in range(StartTime,EndTime,1h) by total", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "root-zero_step", query: "let StartTime=ago(6h); let EndTime=now(); T | make-series total=sum(bytes) default=0 on ts in range(StartTime,EndTime,0h)", source: "make-series total=sum(bytes) default=0 on ts in range(StartTime,EndTime,0h)", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "root-month_step", query: "let StartTime=ago(6h); let EndTime=now(); T | make-series total=sum(bytes) default=0 on ts in range(StartTime,EndTime,1M)", source: "make-series total=sum(bytes) default=0 on ts in range(StartTime,EndTime,1M)", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "unicode-names", query: "let StartTime=ago(6h); let EndTime=now(); Events | make-series [\"Série\"]=sum([\"Valeur\"]) default=0 on [\"Heure\"] in range(StartTime,EndTime,10m) by [\"Hôte\"]", source: "make-series [\"Série\"]=sum([\"Valeur\"]) default=0 on [\"Heure\"] in range(StartTime,EndTime,10m) by [\"Hôte\"]", outputs: []makeSeriesExpectedOutput{{"Hôte", "[\"Hôte\"]"}, {"Série", "sum([\"Valeur\"])"}, {"Heure", "[\"Heure\"]"}}},
	}
}
func rangeSeriesBoundaryCases() []rangeSeriesCase {
	return []rangeSeriesCase{
		{name: "bound-names-overlap-input", query: "Events | make-series Series=sum(Value) default=0 on T in range(Value,T,10m) by Host", source: "make-series Series=sum(Value) default=0 on T in range(Value,T,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "sum(Value)"}, {"T", "T"}}},
		{name: "bound-names-overlap-output", query: "Events | make-series Series=sum(Value) default=0 on T in range(Series,Host,10m) by Host", source: "make-series Series=sum(Value) default=0 on T in range(Series,Host,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "sum(Value)"}, {"T", "T"}}},
		{name: "unrelated-callee-shadow", query: "let avg=1; Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "sum(Value)"}, {"T", "T"}}},
		{name: "row-precedence", query: "let Value=1; Events | project Value=2,T,Host | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{{"Host", "Host"}, {"Series", "sum(Value)"}, {"T", "T"}}},
		{name: "scalar-axis", query: "let T=datetime(2026-01-01); Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "scalar-group", query: "let Host=\"x\"; Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "function-callee-shadow", query: "let sum=(x:long){x}; Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Host", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "truncated-1", query: "Events | make-series", source: "make-series", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "truncated-2", query: "Events | make-series Series", source: "make-series Series", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "truncated-3", query: "Events | make-series Series =", source: "make-series Series =", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "truncated-4", query: "Events | make-series Series = sum", source: "make-series Series = sum", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "truncated-5", query: "Events | make-series Series = sum (", source: "make-series Series = sum (", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "truncated-6", query: "Events | make-series Series = sum ( Value", source: "make-series Series = sum ( Value", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "truncated-7", query: "Events | make-series Series = sum ( Value )", source: "make-series Series = sum ( Value )", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "truncated-8", query: "Events | make-series Series = sum ( Value ) default", source: "make-series Series = sum ( Value ) default", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "truncated-9", query: "Events | make-series Series = sum ( Value ) default =", source: "make-series Series = sum ( Value ) default =", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "truncated-10", query: "Events | make-series Series = sum ( Value ) default = 0", source: "make-series Series = sum ( Value ) default = 0", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "truncated-11", query: "Events | make-series Series = sum ( Value ) default = 0 on", source: "make-series Series = sum ( Value ) default = 0 on", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "truncated-12", query: "Events | make-series Series = sum ( Value ) default = 0 on T", source: "make-series Series = sum ( Value ) default = 0 on T", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "truncated-13", query: "Events | make-series Series = sum ( Value ) default = 0 on T in", source: "make-series Series = sum ( Value ) default = 0 on T in", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "truncated-14", query: "Events | make-series Series = sum ( Value ) default = 0 on T in range", source: "make-series Series = sum ( Value ) default = 0 on T in range", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "truncated-15", query: "Events | make-series Series = sum ( Value ) default = 0 on T in range (", source: "make-series Series = sum ( Value ) default = 0 on T in range (", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "truncated-16", query: "Events | make-series Series = sum ( Value ) default = 0 on T in range ( StartTime", source: "make-series Series = sum ( Value ) default = 0 on T in range ( StartTime", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "truncated-17", query: "Events | make-series Series = sum ( Value ) default = 0 on T in range ( StartTime ,", source: "make-series Series = sum ( Value ) default = 0 on T in range ( StartTime ,", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "truncated-18", query: "Events | make-series Series = sum ( Value ) default = 0 on T in range ( StartTime , EndTime", source: "make-series Series = sum ( Value ) default = 0 on T in range ( StartTime , EndTime", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "truncated-19", query: "Events | make-series Series = sum ( Value ) default = 0 on T in range ( StartTime , EndTime ,", source: "make-series Series = sum ( Value ) default = 0 on T in range ( StartTime , EndTime ,", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "truncated-20", query: "Events | make-series Series = sum ( Value ) default = 0 on T in range ( StartTime , EndTime , 10m", source: "make-series Series = sum ( Value ) default = 0 on T in range ( StartTime , EndTime , 10m", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "delimiter-0", query: "Events | make-series Series=sum(Value) default=0 on T in range(StartTime EndTime,10m)", source: "make-series Series=sum(Value) default=0 on T in range(StartTime EndTime,10m)", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "delimiter-1", query: "Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime 10m)", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime 10m)", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "delimiter-2", query: "Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m))", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m))", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "delimiter-3", query: "Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by", outputs: []makeSeriesExpectedOutput{}, excluded: true},
		{name: "delimiter-4", query: "Events | make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Team=", source: "make-series Series=sum(Value) default=0 on T in range(StartTime,EndTime,10m) by Team=", outputs: []makeSeriesExpectedOutput{}, excluded: true},
	}
}

func rangeSeriesCheck(t *testing.T, tc rangeSeriesCase) {
	t.Helper()
	if identifierStepSeriesCheckPromotion(t, tc.query) {
		return
	}
	if mainBoundsSeriesCheckPromotion(t, tc.query) || arithmeticSeriesCheckPromotion(t, tc.query) {
		return
	}
	countifSeriesEach(t, tc.query, func(t *testing.T, o extremaObservation, value any) {
		if tc.excluded {
			extremaUnsupported(t, o, false)
			return
		}
		owner := o.root
		if tc.foreign {
			if o.body == nil {
				t.Fatal("missing owning callee")
			}
			owner = *o.body
		}
		stage := extremaRepresented(t, owner, tc.source, tc.outputs, tc.absent)
		// Output bindings are checked against the exact authored expressions by
		// extremaRepresented; independently require the immediately preceding rowset.
		prior := ""
		for _, s := range owner.flow.Stages {
			if s.ID == stage.ID {
				break
			}
			if s.Pipeline == stage.Pipeline {
				prior = s.OutputScopeID
			}
		}
		if prior != "" {
			if stage.Inputs[0].ScopeID != prior {
				t.Fatal("series bypassed actual upstream")
			}
		} else {
			found := false
			for _, s := range owner.flow.Scopes {
				if s.ID == stage.Inputs[0].ScopeID && s.Pipeline == stage.Pipeline {
					if tc.foreign {
						found = s.Mode == "parameter" && s.Target != nil && s.Target.QueryPath != ""
					} else {
						found = s.Mode == "input" && (s.Source == "T" || s.Source == "Events")
					}
				}
			}
			if !found {
				t.Fatal("lost physical/formal input owner")
			}
		}
		if tc.foreign {
			extremaCheckDownstream(t, o, extremaDownstreamCase{tc.name, tc.query, tc.source, "Series", 1, tc.outputs, true})
			if o.root.conditions[0].Operator != "==" || o.root.conditions[0].Value != "1" {
				t.Fatal("caller equality changed")
			}
			return
		}
		if tc.grouped {
			if len(owner.conditions) != 3 {
				t.Fatal("lost grouped leaves")
			}
			for i, ordinal := range []int{1, 0, 2} {
				c := owner.conditions[i]
				if !conditionalGroupedLiteralMatches(c, i) || c.Field != []string{"Series", "H", "Time"}[i] || !c.IsComputed || c.SourceField != "" || c.InputScopeID != stage.OutputScopeID || c.FieldBinding == nil || c.FieldBinding.Kind != "binding" || c.FieldBinding.BindingQueryPath != "" || c.FieldBinding.ScopeID != stage.OutputScopeID || c.FieldBinding.BindingID != stage.BindingIDs[ordinal] {
					t.Fatalf("authored equality output%d: %+v", i, c)
				}
			}
			conditionalGroupedLiteralSensitivity(t, owner.conditions)
			want := &ConditionExpression{Operator: BooleanAnd, Children: []*ConditionExpression{{Operator: BooleanOr, Children: []*ConditionExpression{{Operator: BooleanCondition, ConditionIndex: 0}, {Operator: BooleanCondition, ConditionIndex: 1}}}, {Operator: BooleanCondition, ConditionIndex: 2}}}
			if !reflect.DeepEqual(conditionalExpressionFingerprint(value, owner.conditions), fingerprintConditionExpression(want, owner.conditions)) {
				t.Fatal("authored AND/OR grouping changed")
			}
			return
		}
		if tc.absent {
			if len(owner.conditions) != 1 {
				t.Fatal("missing absence condition")
			}
			c := owner.conditions[0]
			if c.Field != "V" || c.SourceField != "" || c.InputScopeID != stage.OutputScopeID || c.FieldBinding == nil || c.FieldBinding.Kind != "absent" || c.FieldBinding.BindingID != "" {
				t.Fatalf("input column leaked: %+v", c)
			}
			found := false
			for _, d := range owner.flow.Diagnostics {
				if d.Code == "field_not_in_scope" && d.StageID == c.StageID {
					found = true
				}
			}
			if !found {
				t.Fatal("missing owned absence diagnostic")
			}
			return
		}
		if tc.upstream {
			if len(owner.conditions) != 1 {
				t.Fatal("bound/default became a predicate")
			}
			c := owner.conditions[0]
			if c.Field != "Keep" || c.Operator != "==" || c.Value != "1" || c.InputScopeID == stage.OutputScopeID || c.StageID == stage.ID {
				t.Fatalf("upstream ownership changed: %+v", c)
			}
			return
		}
		if !rangeSeriesNoFilters(value, owner.conditions) {
			t.Fatal("range/default/aggregate became a filter or Boolean root")
		}
	})
}
func TestMakeSeriesRangeLineagePublicAndJSON(t *testing.T) {
	cases := rangeSeriesFrozenCases()
	if len(cases) != 281 {
		t.Fatal("frozen case loss")
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if multipleGroupSeriesCheckPromotion(t, tc.query) {
				return
			}
			if numericBoundsSeriesCheckPromotion(t, tc.query) {
				return
			}
			if integerStepSeriesCheckPromotion(t, tc.query) {
				return
			}
			if numericDefaultSeriesCheckPromotion(t, tc.query) {
				return
			}
			rangeSeriesCheck(t, tc)
		})
	}
}
func TestMakeSeriesRangeLineageBoundariesAndJSON(t *testing.T) {
	for _, tc := range rangeSeriesBoundaryCases() {
		t.Run(tc.name, func(t *testing.T) { rangeSeriesCheck(t, tc) })
	}
}
func rangeSeriesPromotedCase(query string) (rangeSeriesCase, bool) {
	switch query {
	case "T | make-series Series=sum(V) on TS step 1h by G":
		return rangeSeriesCase{name: "unaliased_group", query: "T | make-series Series=sum(V) on TS step 1h by G", source: "make-series Series=sum(V) on TS step 1h by G", outputs: []makeSeriesExpectedOutput{{"G", "G"}, {"Series", "sum(V)"}, {"TS", "TS"}}}, true
	case "T | make-series Series=sum(V) default=0 on TS step 1h by GroupAlias=G":
		return rangeSeriesCase{name: "default", query: "T | make-series Series=sum(V) default=0 on TS step 1h by GroupAlias=G", source: "make-series Series=sum(V) default=0 on TS step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sum(V)"}, {"TS", "TS"}}}, true
	case "T | make-series Series=count() on TS step 1h by G":
		return rangeSeriesCase{name: "unaliased_group", query: "T | make-series Series=count() on TS step 1h by G", source: "make-series Series=count() on TS step 1h by G", outputs: []makeSeriesExpectedOutput{{"G", "G"}, {"Series", "count()"}, {"TS", "TS"}}}, true
	case "T | make-series Series=count() default=0 on TS step 1h by GroupAlias=G":
		return rangeSeriesCase{name: "default", query: "T | make-series Series=count() default=0 on TS step 1h by GroupAlias=G", source: "make-series Series=count() default=0 on TS step 1h by GroupAlias=G", outputs: []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "count()"}, {"TS", "TS"}}}, true
	case "T | make-series Mean=avg(V) default=0 on TS step 1h":
		return rangeSeriesCase{name: "default", query: "T | make-series Mean=avg(V) default=0 on TS step 1h", source: "make-series Mean=avg(V) default=0 on TS step 1h", outputs: []makeSeriesExpectedOutput{{"Mean", "avg(V)"}, {"TS", "TS"}}}, true
	case "T | make-series Metric=dcount(V) default=0 on TS step 1h":
		return rangeSeriesCase{name: "default", query: "T | make-series Metric=dcount(V) default=0 on TS step 1h", source: "make-series Metric=dcount(V) default=0 on TS step 1h", outputs: []makeSeriesExpectedOutput{{"Metric", "dcount(V)"}, {"TS", "TS"}}}, true
	case "T | make-series Metric=stdev(V) default=0 on TS step 1h":
		return rangeSeriesCase{name: "default", query: "T | make-series Metric=stdev(V) default=0 on TS step 1h", source: "make-series Metric=stdev(V) default=0 on TS step 1h", outputs: []makeSeriesExpectedOutput{{"Metric", "stdev(V)"}, {"TS", "TS"}}}, true
	case "T | make-series Metric=variance(V) default=0 on TS step 1h":
		return rangeSeriesCase{name: "default", query: "T | make-series Metric=variance(V) default=0 on TS step 1h", source: "make-series Metric=variance(V) default=0 on TS step 1h", outputs: []makeSeriesExpectedOutput{{"Metric", "variance(V)"}, {"TS", "TS"}}}, true
	case "T | make-series Metric=variancep(V) default=0 on TS step 1h":
		return rangeSeriesCase{name: "default", query: "T | make-series Metric=variancep(V) default=0 on TS step 1h", source: "make-series Metric=variancep(V) default=0 on TS step 1h", outputs: []makeSeriesExpectedOutput{{"Metric", "variancep(V)"}, {"TS", "TS"}}}, true
	case "Events | make-series Hits=countif(Flag) default=0 on T step 1h":
		return rangeSeriesCase{name: "default", query: "Events | make-series Hits=countif(Flag) default=0 on T step 1h", source: "make-series Hits=countif(Flag) default=0 on T step 1h", outputs: []makeSeriesExpectedOutput{{"Hits", "countif(Flag)"}, {"T", "T"}}}, true
	case "Events | make-series Series=sumif(Value,Flag) default=0 on T step 1h":
		return rangeSeriesCase{name: "operator-default", query: "Events | make-series Series=sumif(Value,Flag) default=0 on T step 1h", source: "make-series Series=sumif(Value,Flag) default=0 on T step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "sumif(Value,Flag)"}, {"T", "T"}}}, true
	case "Events | make-series Series=dcountif(Value,Flag) default=0 on T step 1h":
		return rangeSeriesCase{name: "dcountif-operator-default", query: "Events | make-series Series=dcountif(Value,Flag) default=0 on T step 1h", source: "make-series Series=dcountif(Value,Flag) default=0 on T step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "dcountif(Value,Flag)"}, {"T", "T"}}}, true
	case "Events | make-series Series=varianceif(Value,Flag) default=0 on T step 1h":
		return rangeSeriesCase{name: "varianceif-operator-default", query: "Events | make-series Series=varianceif(Value,Flag) default=0 on T step 1h", source: "make-series Series=varianceif(Value,Flag) default=0 on T step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "varianceif(Value,Flag)"}, {"T", "T"}}}, true
	case "Events | make-series Series=variancepif(Value,Flag) default=0 on T step 1h":
		return rangeSeriesCase{name: "variancepif-operator-default", query: "Events | make-series Series=variancepif(Value,Flag) default=0 on T step 1h", source: "make-series Series=variancepif(Value,Flag) default=0 on T step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "variancepif(Value,Flag)"}, {"T", "T"}}}, true
	}
	return rangeSeriesCase{}, false
}
func rangeSeriesCheckPromotion(t *testing.T, query string) bool {
	t.Helper()
	tc, ok := rangeSeriesPromotedCase(query)
	if ok {
		rangeSeriesCheck(t, tc)
	}
	return ok
}
func TestMakeSeriesRangeLineageDownstreamAndJSON(t *testing.T) {
	for _, tc := range rangeSeriesFrozenCases() {
		if tc.excluded || tc.foreign || tc.absent || tc.upstream || tc.grouped {
			continue
		}
		if tc.name != "source509-minimized" && tc.name != "source233-minimized" && tc.name != "source515-minimized" && tc.name != "actual-projected-input" {
			continue
		}
		for ordinal, out := range tc.outputs {
			t.Run(fmt.Sprintf("%s/%s", tc.name, out.field), func(t *testing.T) {
				query := tc.query + " | where ['" + out.field + "'] == 1"
				countifSeriesEach(t, query, func(t *testing.T, o extremaObservation, _ any) {
					extremaCheckDownstream(t, o, extremaDownstreamCase{tc.name, query, tc.source, out.field, ordinal, tc.outputs, false})
					c := o.root.conditions[0]
					if c.Operator != "==" || c.Value != "1" {
						t.Fatal("positive equality changed")
					}
				})
			})
		}
	}
}

func rangeSeriesNoFilters(value any, conditions []Condition) bool {
	return len(conditions) == 0 && conditionalExpressionFingerprint(value, conditions) == nil
}
func TestMakeSeriesRangeLineageValidatorCorruptions(t *testing.T) {
	source := "make-series RatioSeries=sum(_BilledSize) default=0 on TimeGenerated in range(StartTime,EndTime,10m) by _ResourceId"
	outputs := []makeSeriesExpectedOutput{{"_ResourceId", "_ResourceId"}, {"RatioSeries", "sum(_BilledSize)"}, {"TimeGenerated", "TimeGenerated"}}
	query := "let StartTime=ago(6h); let EndTime=now(); Events | project _BilledSize,TimeGenerated,_ResourceId | " + source
	for _, corruption := range []string{"drop-group", "drop-metric", "drop-axis", "change-group", "change-metric", "change-axis", "change-expression", "wrong-actual-input", "wrong-output-owner", "inject-bound-output"} {
		t.Run(corruption, func(t *testing.T) {
			r := ExtractConditions(query)
			extremaRepresented(t, makeSeriesPublicView{r.Errors, r.Dataflow, r.Conditions, r.Aggregations}, source, outputs, false)
			stage, scope := extremaStageScope(t, r.Dataflow)
			ordinal := 0
			if strings.HasSuffix(corruption, "metric") {
				ordinal = 1
			}
			if strings.HasSuffix(corruption, "axis") {
				ordinal = 2
			}
			bindingIndex := -1
			for i, b := range r.Dataflow.Bindings {
				if b.ID == stage.BindingIDs[ordinal] {
					bindingIndex = i
				}
			}
			if bindingIndex < 0 {
				t.Fatal("missing independently checked output")
			}
			switch {
			case strings.HasPrefix(corruption, "drop-"):
				r.Dataflow.Bindings = append(r.Dataflow.Bindings[:bindingIndex], r.Dataflow.Bindings[bindingIndex+1:]...)
			case strings.HasPrefix(corruption, "change-") && corruption != "change-expression":
				r.Dataflow.Bindings[bindingIndex].Field = "wrong-output"
			case corruption == "change-expression":
				r.Dataflow.Bindings[bindingIndex].Expression = "EndTime"
			case corruption == "wrong-actual-input":
				for _, s := range r.Dataflow.Scopes {
					if s.Mode == "input" && s.Source == "Events" {
						r.Dataflow.Bindings[bindingIndex].InputScopeID = s.ID
					}
				}
				if r.Dataflow.Bindings[bindingIndex].InputScopeID == stage.Inputs[0].ScopeID {
					t.Fatal("wrong-owner mutation was a no-op")
				}
			case corruption == "wrong-output-owner":
				scope.Pipeline++
			case corruption == "inject-bound-output":
				binding := r.Dataflow.Bindings[bindingIndex]
				binding.ID = "invented-bound"
				binding.Ordinal = 3
				binding.Field = "StartTime"
				binding.Expression = "StartTime"
				r.Dataflow.Bindings = append(r.Dataflow.Bindings, binding)
				stage.BindingIDs = append(stage.BindingIDs, binding.ID)
				scope.BindingIDs = append(scope.BindingIDs, binding.ID)
			}
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			defer func() {
				v := recover()
				failure, ok := v.(budgetAbort)
				if !ok || !strings.Contains(failure.err.Error(), "dataflow source unavailable") {
					t.Fatalf("expected controlled structural rejection, got %T %v", v, v)
				}
			}()
			finalizeDataflow(r, budget)
		})
	}
}
func TestMakeSeriesRangeLineagePredicateSensitivity(t *testing.T) {
	cases := rangeSeriesFrozenCases()
	var noFilter, grouped rangeSeriesCase
	for _, tc := range cases {
		if tc.name == "source509-minimized" {
			noFilter = tc
		}
		if tc.grouped {
			grouped = tc
		}
	}
	// Freeze/verify source relationships before corrupting any returned output.
	rangeSeriesCheck(t, noFilter)
	rangeSeriesCheck(t, grouped)
	p := ExtractConditions(noFilter.query)
	if !rangeSeriesNoFilters(p, p.Conditions) {
		t.Fatal("no-filter baseline failed")
	}
	p.Conditions = append(p.Conditions, Condition{Field: "StartTime", Operator: "==", Value: "0"})
	if rangeSeriesNoFilters(p, p.Conditions) {
		t.Fatal("injected bound filter accepted")
	}
	p = ExtractConditions(noFilter.query)
	p.Conditions = nil
	p.Expression = &ConditionExpression{Operator: BooleanCondition, ConditionIndex: 0}
	if rangeSeriesNoFilters(p, p.Conditions) {
		t.Fatal("injected bound Boolean root accepted")
	}
	g := ExtractConditions(grouped.query)
	expected := conditionalExpressionFingerprint(g, g.Conditions)
	if expected == nil {
		t.Fatal("missing independent grouped baseline")
	}
	g.Expression = nil
	if reflect.DeepEqual(conditionalExpressionFingerprint(g, g.Conditions), expected) {
		t.Fatal("lost grouped root accepted")
	}
	g = ExtractConditions(grouped.query)
	g.Expression.Operator = BooleanOr
	if reflect.DeepEqual(conditionalExpressionFingerprint(g, g.Conditions), expected) {
		t.Fatal("changed grouped connector accepted")
	}
	g = ExtractConditions(grouped.query)
	g.Conditions[1].Value = "wrong"
	if reflect.DeepEqual(conditionalExpressionFingerprint(g, g.Conditions), expected) {
		t.Fatal("changed grouped literal accepted")
	}
}
