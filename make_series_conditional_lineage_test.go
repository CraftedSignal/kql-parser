package kql

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

// Frozen before product edits: root17 expectations and exact147 case packet
// SHA256 0f096aa3ea8d31b17911fb3af440043811e368b9aca85c0f38fd1048066bcdb1.
// Additive root adjudication retains the original row-precondition-unproved
// negative and adds one proved-row positive: all148 cases execute.
// Loss/reordering of either authored argument, admission without its row-column
// proof, wrong upstream owner, physical hints, leaked inputs or Boolean shape
// changes must fail. No type inference, aggregate values or backend claim.
type conditionalSeriesCase struct {
	name, query, classification, source  string
	outputs                              []makeSeriesExpectedOutput
	foreign, groupedPredicate, provedRow bool
}

func conditionalSeriesCases() []conditionalSeriesCase {
	return []conditionalSeriesCase{
		{name: "sumif-base", query: "Events | make-series Series=sumif(Value,Flag) on T step 1h", classification: "admitted", source: "make-series Series=sumif(Value,Flag) on T step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "sumif(Value,Flag)"}, {"T", "T"}}},
		{name: "sumif-grouped", query: "Events | make-series Series=sumif(Value,Flag) on T step 1h by Team=Host", classification: "admitted", source: "make-series Series=sumif(Value,Flag) on T step 1h by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "sumif(Value,Flag)"}, {"T", "T"}}},
		{name: "sumif-foreign", query: "let F=(X:(T:datetime,Value:long,Flag:bool,Host:string)){X | make-series Series=sumif(Value,Flag) on T step 1h by Team=Host}; F(datatable(T:datetime,Value:long,Flag:bool,Host:string)[datetime(2026-01-01),1,true,'a']) | where Series == 1", classification: "admitted", source: "make-series Series=sumif(Value,Flag) on T step 1h by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "sumif(Value,Flag)"}, {"T", "T"}}, foreign: true},
		{name: "sumif-trivia-quoted", query: "Events | make-series ['Series Out']=sumif( /* value */ [\"Value\"], /* predicate */ ['Flag']) on ['Event Time'] step 1h by ['Team Out']=['Host Name']", classification: "admitted", source: "make-series ['Series Out']=sumif( /* value */ [\"Value\"], /* predicate */ ['Flag']) on ['Event Time'] step 1h by ['Team Out']=['Host Name']", outputs: []makeSeriesExpectedOutput{{"Team Out", "['Host Name']"}, {"Series Out", "sumif( /* value */ [\"Value\"], /* predicate */ ['Flag'])"}, {"Event Time", "['Event Time']"}}},
		{name: "sumif-zero", query: "Events | where Keep == 1 | make-series Series=sumif() on T step 1h", classification: "valid-excluded"},
		{name: "sumif-one", query: "Events | where Keep == 1 | make-series Series=sumif(Value) on T step 1h", classification: "valid-excluded"},
		{name: "sumif-three", query: "Events | where Keep == 1 | make-series Series=sumif(Value,Flag,Other) on T step 1h", classification: "valid-excluded"},
		{name: "sumif-literal-value", query: "Events | where Keep == 1 | make-series Series=sumif(1,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "sumif-computed-value", query: "Events | where Keep == 1 | make-series Series=sumif(Value+1,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "sumif-member-value", query: "Events | where Keep == 1 | make-series Series=sumif(Value.x,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "sumif-indexed-value", query: "Events | where Keep == 1 | make-series Series=sumif(Value[0],Flag) on T step 1h", classification: "valid-excluded"},
		{name: "sumif-literal-predicate", query: "Events | where Keep == 1 | make-series Series=sumif(Value,true) on T step 1h", classification: "valid-excluded"},
		{name: "sumif-computed-predicate", query: "Events | where Keep == 1 | make-series Series=sumif(Value,Flag==true) on T step 1h", classification: "valid-excluded"},
		{name: "sumif-member-predicate", query: "Events | where Keep == 1 | make-series Series=sumif(Value,Flag.x) on T step 1h", classification: "valid-excluded"},
		{name: "sumif-indexed-predicate", query: "Events | where Keep == 1 | make-series Series=sumif(Value,Flag[0]) on T step 1h", classification: "valid-excluded"},
		{name: "sumif-wrapped-value", query: "Events | where Keep == 1 | make-series Series=sumif((Value),Flag) on T step 1h", classification: "valid-excluded"},
		{name: "sumif-wrapped-predicate", query: "Events | where Keep == 1 | make-series Series=sumif(Value,(Flag)) on T step 1h", classification: "valid-excluded"},
		{name: "sumif-empty-value", query: "Events | where Keep == 1 | make-series Series=sumif([''],Flag) on T step 1h", classification: "valid-excluded"},
		{name: "sumif-empty-predicate", query: "Events | where Keep == 1 | make-series Series=sumif(Value,['']) on T step 1h", classification: "valid-excluded"},
		{name: "sumif-missing-value", query: "Events | project Flag,T | make-series Series=sumif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "sumif-missing-predicate", query: "Events | project Value,T | make-series Series=sumif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "sumif-scalar-value", query: "let Value=1; Events | project Flag,T | make-series Series=sumif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "sumif-scalar-predicate", query: "let Flag=true; Events | project Value,T | make-series Series=sumif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "sumif-upper", query: "Events | make-series Series=SUMIF(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "sumif-mixed", query: "Events | make-series Series=Sumif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "sumif-quoted", query: "Events | make-series Series=['sumif'](Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "sumif-escaped-quoted", query: "Events | make-series Series=['sumif' ''](Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "sumif-scalar-shadow", query: "let sumif=1; Events | make-series Series=sumif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "sumif-function-shadow", query: "let sumif=(x:long,p:bool){x}; Events | make-series Series=sumif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "sumif-leading-comma", query: "Events | make-series Series=sumif(,Flag) on T step 1h", classification: "malformed"},
		{name: "sumif-trailing-comma", query: "Events | make-series Series=sumif(Value,) on T step 1h", classification: "malformed"},
		{name: "sumif-double-comma", query: "Events | make-series Series=sumif(Value,,Flag) on T step 1h", classification: "malformed"},
		{name: "avgif-base", query: "Events | make-series Series=avgif(Value,Flag) on T step 1h", classification: "admitted", source: "make-series Series=avgif(Value,Flag) on T step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "avgif(Value,Flag)"}, {"T", "T"}}},
		{name: "avgif-grouped", query: "Events | make-series Series=avgif(Value,Flag) on T step 1h by Team=Host", classification: "admitted", source: "make-series Series=avgif(Value,Flag) on T step 1h by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "avgif(Value,Flag)"}, {"T", "T"}}},
		{name: "avgif-foreign", query: "let F=(X:(T:datetime,Value:long,Flag:bool,Host:string)){X | make-series Series=avgif(Value,Flag) on T step 1h by Team=Host}; F(datatable(T:datetime,Value:long,Flag:bool,Host:string)[datetime(2026-01-01),1,true,'a']) | where Series == 1", classification: "admitted", source: "make-series Series=avgif(Value,Flag) on T step 1h by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "avgif(Value,Flag)"}, {"T", "T"}}, foreign: true},
		{name: "avgif-trivia-quoted", query: "Events | make-series ['Series Out']=avgif( /* value */ [\"Value\"], /* predicate */ ['Flag']) on ['Event Time'] step 1h by ['Team Out']=['Host Name']", classification: "admitted", source: "make-series ['Series Out']=avgif( /* value */ [\"Value\"], /* predicate */ ['Flag']) on ['Event Time'] step 1h by ['Team Out']=['Host Name']", outputs: []makeSeriesExpectedOutput{{"Team Out", "['Host Name']"}, {"Series Out", "avgif( /* value */ [\"Value\"], /* predicate */ ['Flag'])"}, {"Event Time", "['Event Time']"}}},
		{name: "avgif-zero", query: "Events | where Keep == 1 | make-series Series=avgif() on T step 1h", classification: "valid-excluded"},
		{name: "avgif-one", query: "Events | where Keep == 1 | make-series Series=avgif(Value) on T step 1h", classification: "valid-excluded"},
		{name: "avgif-three", query: "Events | where Keep == 1 | make-series Series=avgif(Value,Flag,Other) on T step 1h", classification: "valid-excluded"},
		{name: "avgif-literal-value", query: "Events | where Keep == 1 | make-series Series=avgif(1,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "avgif-computed-value", query: "Events | where Keep == 1 | make-series Series=avgif(Value+1,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "avgif-member-value", query: "Events | where Keep == 1 | make-series Series=avgif(Value.x,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "avgif-indexed-value", query: "Events | where Keep == 1 | make-series Series=avgif(Value[0],Flag) on T step 1h", classification: "valid-excluded"},
		{name: "avgif-literal-predicate", query: "Events | where Keep == 1 | make-series Series=avgif(Value,true) on T step 1h", classification: "valid-excluded"},
		{name: "avgif-computed-predicate", query: "Events | where Keep == 1 | make-series Series=avgif(Value,Flag==true) on T step 1h", classification: "valid-excluded"},
		{name: "avgif-member-predicate", query: "Events | where Keep == 1 | make-series Series=avgif(Value,Flag.x) on T step 1h", classification: "valid-excluded"},
		{name: "avgif-indexed-predicate", query: "Events | where Keep == 1 | make-series Series=avgif(Value,Flag[0]) on T step 1h", classification: "valid-excluded"},
		{name: "avgif-wrapped-value", query: "Events | where Keep == 1 | make-series Series=avgif((Value),Flag) on T step 1h", classification: "valid-excluded"},
		{name: "avgif-wrapped-predicate", query: "Events | where Keep == 1 | make-series Series=avgif(Value,(Flag)) on T step 1h", classification: "valid-excluded"},
		{name: "avgif-empty-value", query: "Events | where Keep == 1 | make-series Series=avgif([''],Flag) on T step 1h", classification: "valid-excluded"},
		{name: "avgif-empty-predicate", query: "Events | where Keep == 1 | make-series Series=avgif(Value,['']) on T step 1h", classification: "valid-excluded"},
		{name: "avgif-missing-value", query: "Events | project Flag,T | make-series Series=avgif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "avgif-missing-predicate", query: "Events | project Value,T | make-series Series=avgif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "avgif-scalar-value", query: "let Value=1; Events | project Flag,T | make-series Series=avgif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "avgif-scalar-predicate", query: "let Flag=true; Events | project Value,T | make-series Series=avgif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "avgif-upper", query: "Events | make-series Series=AVGIF(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "avgif-mixed", query: "Events | make-series Series=Avgif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "avgif-quoted", query: "Events | make-series Series=['avgif'](Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "avgif-escaped-quoted", query: "Events | make-series Series=['avgif' ''](Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "avgif-scalar-shadow", query: "let avgif=1; Events | make-series Series=avgif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "avgif-function-shadow", query: "let avgif=(x:long,p:bool){x}; Events | make-series Series=avgif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "avgif-leading-comma", query: "Events | make-series Series=avgif(,Flag) on T step 1h", classification: "malformed"},
		{name: "avgif-trailing-comma", query: "Events | make-series Series=avgif(Value,) on T step 1h", classification: "malformed"},
		{name: "avgif-double-comma", query: "Events | make-series Series=avgif(Value,,Flag) on T step 1h", classification: "malformed"},
		{name: "minif-base", query: "Events | make-series Series=minif(Value,Flag) on T step 1h", classification: "admitted", source: "make-series Series=minif(Value,Flag) on T step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "minif(Value,Flag)"}, {"T", "T"}}},
		{name: "minif-grouped", query: "Events | make-series Series=minif(Value,Flag) on T step 1h by Team=Host", classification: "admitted", source: "make-series Series=minif(Value,Flag) on T step 1h by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "minif(Value,Flag)"}, {"T", "T"}}},
		{name: "minif-foreign", query: "let F=(X:(T:datetime,Value:long,Flag:bool,Host:string)){X | make-series Series=minif(Value,Flag) on T step 1h by Team=Host}; F(datatable(T:datetime,Value:long,Flag:bool,Host:string)[datetime(2026-01-01),1,true,'a']) | where Series == 1", classification: "admitted", source: "make-series Series=minif(Value,Flag) on T step 1h by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "minif(Value,Flag)"}, {"T", "T"}}, foreign: true},
		{name: "minif-trivia-quoted", query: "Events | make-series ['Series Out']=minif( /* value */ [\"Value\"], /* predicate */ ['Flag']) on ['Event Time'] step 1h by ['Team Out']=['Host Name']", classification: "admitted", source: "make-series ['Series Out']=minif( /* value */ [\"Value\"], /* predicate */ ['Flag']) on ['Event Time'] step 1h by ['Team Out']=['Host Name']", outputs: []makeSeriesExpectedOutput{{"Team Out", "['Host Name']"}, {"Series Out", "minif( /* value */ [\"Value\"], /* predicate */ ['Flag'])"}, {"Event Time", "['Event Time']"}}},
		{name: "minif-zero", query: "Events | where Keep == 1 | make-series Series=minif() on T step 1h", classification: "valid-excluded"},
		{name: "minif-one", query: "Events | where Keep == 1 | make-series Series=minif(Value) on T step 1h", classification: "valid-excluded"},
		{name: "minif-three", query: "Events | where Keep == 1 | make-series Series=minif(Value,Flag,Other) on T step 1h", classification: "valid-excluded"},
		{name: "minif-literal-value", query: "Events | where Keep == 1 | make-series Series=minif(1,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "minif-computed-value", query: "Events | where Keep == 1 | make-series Series=minif(Value+1,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "minif-member-value", query: "Events | where Keep == 1 | make-series Series=minif(Value.x,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "minif-indexed-value", query: "Events | where Keep == 1 | make-series Series=minif(Value[0],Flag) on T step 1h", classification: "valid-excluded"},
		{name: "minif-literal-predicate", query: "Events | where Keep == 1 | make-series Series=minif(Value,true) on T step 1h", classification: "valid-excluded"},
		{name: "minif-computed-predicate", query: "Events | where Keep == 1 | make-series Series=minif(Value,Flag==true) on T step 1h", classification: "valid-excluded"},
		{name: "minif-member-predicate", query: "Events | where Keep == 1 | make-series Series=minif(Value,Flag.x) on T step 1h", classification: "valid-excluded"},
		{name: "minif-indexed-predicate", query: "Events | where Keep == 1 | make-series Series=minif(Value,Flag[0]) on T step 1h", classification: "valid-excluded"},
		{name: "minif-wrapped-value", query: "Events | where Keep == 1 | make-series Series=minif((Value),Flag) on T step 1h", classification: "valid-excluded"},
		{name: "minif-wrapped-predicate", query: "Events | where Keep == 1 | make-series Series=minif(Value,(Flag)) on T step 1h", classification: "valid-excluded"},
		{name: "minif-empty-value", query: "Events | where Keep == 1 | make-series Series=minif([''],Flag) on T step 1h", classification: "valid-excluded"},
		{name: "minif-empty-predicate", query: "Events | where Keep == 1 | make-series Series=minif(Value,['']) on T step 1h", classification: "valid-excluded"},
		{name: "minif-missing-value", query: "Events | project Flag,T | make-series Series=minif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "minif-missing-predicate", query: "Events | project Value,T | make-series Series=minif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "minif-scalar-value", query: "let Value=1; Events | project Flag,T | make-series Series=minif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "minif-scalar-predicate", query: "let Flag=true; Events | project Value,T | make-series Series=minif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "minif-upper", query: "Events | make-series Series=MINIF(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "minif-mixed", query: "Events | make-series Series=Minif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "minif-quoted", query: "Events | make-series Series=['minif'](Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "minif-escaped-quoted", query: "Events | make-series Series=['minif' ''](Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "minif-scalar-shadow", query: "let minif=1; Events | make-series Series=minif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "minif-function-shadow", query: "let minif=(x:long,p:bool){x}; Events | make-series Series=minif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "minif-leading-comma", query: "Events | make-series Series=minif(,Flag) on T step 1h", classification: "malformed"},
		{name: "minif-trailing-comma", query: "Events | make-series Series=minif(Value,) on T step 1h", classification: "malformed"},
		{name: "minif-double-comma", query: "Events | make-series Series=minif(Value,,Flag) on T step 1h", classification: "malformed"},
		{name: "maxif-base", query: "Events | make-series Series=maxif(Value,Flag) on T step 1h", classification: "admitted", source: "make-series Series=maxif(Value,Flag) on T step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "maxif(Value,Flag)"}, {"T", "T"}}},
		{name: "maxif-grouped", query: "Events | make-series Series=maxif(Value,Flag) on T step 1h by Team=Host", classification: "admitted", source: "make-series Series=maxif(Value,Flag) on T step 1h by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "maxif(Value,Flag)"}, {"T", "T"}}},
		{name: "maxif-foreign", query: "let F=(X:(T:datetime,Value:long,Flag:bool,Host:string)){X | make-series Series=maxif(Value,Flag) on T step 1h by Team=Host}; F(datatable(T:datetime,Value:long,Flag:bool,Host:string)[datetime(2026-01-01),1,true,'a']) | where Series == 1", classification: "admitted", source: "make-series Series=maxif(Value,Flag) on T step 1h by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "maxif(Value,Flag)"}, {"T", "T"}}, foreign: true},
		{name: "maxif-trivia-quoted", query: "Events | make-series ['Series Out']=maxif( /* value */ [\"Value\"], /* predicate */ ['Flag']) on ['Event Time'] step 1h by ['Team Out']=['Host Name']", classification: "admitted", source: "make-series ['Series Out']=maxif( /* value */ [\"Value\"], /* predicate */ ['Flag']) on ['Event Time'] step 1h by ['Team Out']=['Host Name']", outputs: []makeSeriesExpectedOutput{{"Team Out", "['Host Name']"}, {"Series Out", "maxif( /* value */ [\"Value\"], /* predicate */ ['Flag'])"}, {"Event Time", "['Event Time']"}}},
		{name: "maxif-zero", query: "Events | where Keep == 1 | make-series Series=maxif() on T step 1h", classification: "valid-excluded"},
		{name: "maxif-one", query: "Events | where Keep == 1 | make-series Series=maxif(Value) on T step 1h", classification: "valid-excluded"},
		{name: "maxif-three", query: "Events | where Keep == 1 | make-series Series=maxif(Value,Flag,Other) on T step 1h", classification: "valid-excluded"},
		{name: "maxif-literal-value", query: "Events | where Keep == 1 | make-series Series=maxif(1,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "maxif-computed-value", query: "Events | where Keep == 1 | make-series Series=maxif(Value+1,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "maxif-member-value", query: "Events | where Keep == 1 | make-series Series=maxif(Value.x,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "maxif-indexed-value", query: "Events | where Keep == 1 | make-series Series=maxif(Value[0],Flag) on T step 1h", classification: "valid-excluded"},
		{name: "maxif-literal-predicate", query: "Events | where Keep == 1 | make-series Series=maxif(Value,true) on T step 1h", classification: "valid-excluded"},
		{name: "maxif-computed-predicate", query: "Events | where Keep == 1 | make-series Series=maxif(Value,Flag==true) on T step 1h", classification: "valid-excluded"},
		{name: "maxif-member-predicate", query: "Events | where Keep == 1 | make-series Series=maxif(Value,Flag.x) on T step 1h", classification: "valid-excluded"},
		{name: "maxif-indexed-predicate", query: "Events | where Keep == 1 | make-series Series=maxif(Value,Flag[0]) on T step 1h", classification: "valid-excluded"},
		{name: "maxif-wrapped-value", query: "Events | where Keep == 1 | make-series Series=maxif((Value),Flag) on T step 1h", classification: "valid-excluded"},
		{name: "maxif-wrapped-predicate", query: "Events | where Keep == 1 | make-series Series=maxif(Value,(Flag)) on T step 1h", classification: "valid-excluded"},
		{name: "maxif-empty-value", query: "Events | where Keep == 1 | make-series Series=maxif([''],Flag) on T step 1h", classification: "valid-excluded"},
		{name: "maxif-empty-predicate", query: "Events | where Keep == 1 | make-series Series=maxif(Value,['']) on T step 1h", classification: "valid-excluded"},
		{name: "maxif-missing-value", query: "Events | project Flag,T | make-series Series=maxif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "maxif-missing-predicate", query: "Events | project Value,T | make-series Series=maxif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "maxif-scalar-value", query: "let Value=1; Events | project Flag,T | make-series Series=maxif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "maxif-scalar-predicate", query: "let Flag=true; Events | project Value,T | make-series Series=maxif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "maxif-upper", query: "Events | make-series Series=MAXIF(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "maxif-mixed", query: "Events | make-series Series=Maxif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "maxif-quoted", query: "Events | make-series Series=['maxif'](Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "maxif-escaped-quoted", query: "Events | make-series Series=['maxif' ''](Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "maxif-scalar-shadow", query: "let maxif=1; Events | make-series Series=maxif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "maxif-function-shadow", query: "let maxif=(x:long,p:bool){x}; Events | make-series Series=maxif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "maxif-leading-comma", query: "Events | make-series Series=maxif(,Flag) on T step 1h", classification: "malformed"},
		{name: "maxif-trailing-comma", query: "Events | make-series Series=maxif(Value,) on T step 1h", classification: "malformed"},
		{name: "maxif-double-comma", query: "Events | make-series Series=maxif(Value,,Flag) on T step 1h", classification: "malformed"},
		{name: "operator-default", query: "Events | make-series Series=sumif(Value,Flag) default=0 on T step 1h", classification: "valid-excluded"},
		{name: "operator-bounds", query: "Events | make-series Series=sumif(Value,Flag) on T from datetime(2026-01-01) to datetime(2026-01-02) step 1h", classification: "valid-excluded"},
		{name: "operator-alternate-range", query: "Events | make-series Series=sumif(Value,Flag) on T in range(0,10,1)", classification: "valid-excluded"},
		{name: "operator-two-metrics", query: "Events | make-series Series=sumif(Value,Flag), Other=avgif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "operator-two-groups", query: "Events | make-series Series=sumif(Value,Flag) on T step 1h by Team=Host,Other=Host", classification: "valid-excluded"},
		{name: "operator-kind", query: "Events | make-series kind=nonempty Series=sumif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "operator-zero-step", query: "Events | make-series Series=sumif(Value,Flag) on T step 0h", classification: "valid-excluded"},
		{name: "operator-negative-step", query: "Events | make-series Series=sumif(Value,Flag) on T step -1h", classification: "valid-excluded"},
		{name: "operator-month-step", query: "Events | make-series Series=sumif(Value,Flag) on T step 1M", classification: "valid-excluded"},
		{name: "operator-computed-axis", query: "Events | make-series Series=sumif(Value,Flag) on T+1 step 1h", classification: "valid-excluded"},
		{name: "operator-computed-group", query: "Events | make-series Series=sumif(Value,Flag) on T step 1h by Team=strcat(Host,\"x\")", classification: "valid-excluded"},
		{name: "operator-duplicate-output", query: "Events | make-series T=sumif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "operator-automatic-name", query: "Events | make-series sumif(Value,Flag) on T step 1h", classification: "valid-excluded"},
		{name: "missing-step", query: "Events | make-series Series=sumif(Value,Flag) on T", classification: "public-normalized-excluded"},
		{name: "root-closed_projection", query: "Events | project V=Value,F=Flag,Time=T,H=Host | make-series Series=avgif(V,F) on Time step 1h by Team=H", classification: "admitted", source: "make-series Series=avgif(V,F) on Time step 1h by Team=H", outputs: []makeSeriesExpectedOutput{{"Team", "H"}, {"Series", "avgif(V,F)"}, {"Time", "Time"}}},
		{name: "root-row_column_precedence", query: "let Flag=true; Events | project Value,Flag,T | make-series Series=maxif(Value,Flag) on T step 1h", classification: "upstream-precondition-unproved-excluded", source: "make-series Series=maxif(Value,Flag) on T step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "maxif(Value,Flag)"}, {"T", "T"}}},
		{name: "root-repeated_argument_identity", query: "Events | make-series Series=minif(Value,Value) on T step 1h", classification: "admitted", source: "make-series Series=minif(Value,Value) on T step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "minif(Value,Value)"}, {"T", "T"}}},
		{name: "root-positive_grouped_downstream", query: "Events | make-series Series=sumif(Value,Flag) on T step 1h by Team=Host | where (Series == 1 or Team == \"a\") and T == datetime(2026-01-01)", classification: "admitted", source: "make-series Series=sumif(Value,Flag) on T step 1h by Team=Host", outputs: []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", "sumif(Value,Flag)"}, {"T", "T"}}, groupedPredicate: true},
		{name: "root-proved-row_column_precedence", query: "let Flag=false; Events | project Value,Flag=true,T | make-series Series=maxif(Value,Flag) on T step 1h", classification: "admitted", source: "make-series Series=maxif(Value,Flag) on T step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "maxif(Value,Flag)"}, {"T", "T"}}},
		{name: "root-quoted_argument_columns", query: "Events | make-series Series=sumif([\"Value\"],[\"Flag\"]) on T step 1h", classification: "admitted", source: "make-series Series=sumif([\"Value\"],[\"Flag\"]) on T step 1h", outputs: []makeSeriesExpectedOutput{{"Series", "sumif([\"Value\"],[\"Flag\"])"}, {"T", "T"}}},
	}
}

func conditionalCheckActualInput(t *testing.T, value any, v makeSeriesPublicView, stage DataflowStage, foreign bool) {
	t.Helper()
	prior := ""
	for _, s := range v.flow.Stages {
		if s.ID == stage.ID {
			break
		}
		if s.Pipeline == stage.Pipeline {
			prior = s.OutputScopeID
		}
	}
	if prior != "" {
		if stage.Inputs[0].ScopeID != prior {
			t.Fatal("make-series bypassed actual preceding stage")
		}
		return
	}
	var input *FieldScope
	for i := range v.flow.Scopes {
		if v.flow.Scopes[i].ID == stage.Inputs[0].ScopeID {
			input = &v.flow.Scopes[i]
			break
		}
	}
	if input == nil {
		t.Fatal("missing actual input scope")
	}
	if !foreign {
		if input.Mode != "input" || input.Source != "Events" || input.Pipeline != stage.Pipeline {
			t.Fatalf("physical input owner: %+v", input)
		}
		return
	}
	r := legacyParseResult(t, value)
	if r.BindingGraph == nil || len(r.BindingGraph.Invocations) != 1 {
		t.Fatal("missing actual invocation")
	}
	inv := r.BindingGraph.Invocations[0]
	if !inv.Complete || len(inv.Arguments) != 1 || inv.Arguments[0].Input == nil || inv.Arguments[0].Query == nil || inv.Arguments[0].Query.Dataflow == nil {
		t.Fatal("missing actual rowset graph")
	}
	actual := inv.Arguments[0]
	if input.Mode != "parameter" || input.Target == nil || !reflect.DeepEqual(input.Target, actual.Input) || input.InvocationID != inv.ID || input.FormalOrdinal == nil || *input.FormalOrdinal != 0 {
		t.Fatalf("formal input did not retain actual owner: %+v actual=%+v", input, actual.Input)
	}
	if actual.Input.QueryPath != "/binding_graph/invocations/0/arguments/0/query" || actual.Input.ScopeID != actual.Query.Dataflow.OutputScopeID {
		t.Fatal("formal references wrong actual query")
	}
	var names []string
	for _, b := range actual.Query.Dataflow.Bindings {
		names = append(names, b.Field)
	}
	if !reflect.DeepEqual(names, []string{"T", "Value", "Flag", "Host"}) {
		t.Fatalf("actual constructor columns: %v", names)
	}
}

func conditionalExpressionFingerprint(value any, conditions []Condition) any {
	switch r := value.(type) {
	case *ParseResult:
		if r.ExpressionIncomplete || r.Expression == nil {
			return nil
		}
		return fingerprintConditionExpression(r.Expression, conditions)
	case *SemanticQuery:
		if r.ExpressionIncomplete || r.Expression == nil {
			return nil
		}
		return fingerprintSemanticExpression(r.Expression)
	default:
		panic("unexpected public value")
	}
}

// These literal expectations come from the frozen authored query, not a DTO.
// Typed datetime remains unevaluated: its Operand.Value is empty, while the
// legacy flat display retains the authored constructor (extractValue).
func conditionalGroupedLiteralMatches(condition Condition, index int) bool {
	values := []string{"1", "a", "datetime(2026-01-01)"}
	rhs := []Operand{
		{Kind: OperandNumber, Source: "1", Value: "1"},
		{Kind: OperandString, Source: `"a"`, Value: "a"},
		{Kind: OperandTyped, Source: "datetime(2026-01-01)", Type: "datetime"},
	}
	return index >= 0 && index < len(values) && condition.Operator == "==" && !condition.Negated && condition.ValueReference == "" && len(condition.Alternatives) == 0 && condition.Value == values[index] && reflect.DeepEqual(condition.RHS, &rhs[index])
}

// Exercise the exact same independent guard against copied real public output.
func conditionalGroupedLiteralSensitivity(t *testing.T, conditions []Condition) {
	t.Helper()
	for i, original := range conditions {
		for _, part := range []string{"display", "source", "kind", "value", "type"} {
			corrupt := original
			rhs := *original.RHS
			corrupt.RHS = &rhs
			switch part {
			case "display":
				corrupt.Value = "wrong-display"
			case "source":
				rhs.Source = "wrong-source"
			case "kind":
				rhs.Kind = OperandField
			case "value":
				rhs.Value = "wrong-value"
			case "type":
				rhs.Type = "wrong-type"
			}
			if conditionalGroupedLiteralMatches(corrupt, i) {
				t.Fatalf("independent literal guard accepted leaf%d/%s corruption", i, part)
			}
		}
	}
}

func TestMakeSeriesConditionalLineagePublicAndJSON(t *testing.T) {
	cases := conditionalSeriesCases()
	if len(cases) != 148 {
		t.Fatalf("frozen case count: %d", len(cases))
	}
	conditionalSeriesCheckCases(t, cases)
}

func conditionalSeriesCheckCases(t *testing.T, cases []conditionalSeriesCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if multipleGroupSeriesCheckPromotion(t, tc.query) {
				return
			}
			if numericBoundsSeriesCheckPromotion(t, tc.query) {
				return
			}
			if mainBoundsSeriesCheckPromotion(t, tc.query) || rangeSeriesCheckPromotion(t, tc.query) {
				return
			}
			countifSeriesEach(t, tc.query, func(t *testing.T, o extremaObservation, value any) {
				if tc.classification != "admitted" {
					switch tc.classification {
					case "valid-excluded":
						if len(o.root.errors) != 0 {
							t.Fatalf("frozen valid-excluded classification discrepancy: %v", o.root.errors)
						}
					case "malformed":
						if len(o.root.errors) == 0 {
							t.Fatal("frozen malformed classification discrepancy: missing diagnostics")
						}
					case "upstream-precondition-unproved-excluded":
						if len(o.root.errors) != 0 || o.root.flow == nil {
							t.Fatal("missing accepted upstream-opaque fixture")
						}
						projectFound := false
						for _, stage := range o.root.flow.Stages {
							if stage.Command == "project" {
								if stage.Effect != "opaque" || len(stage.BindingIDs) != 0 {
									t.Fatal("unproved project invented row bindings")
								}
								for _, d := range o.root.flow.Diagnostics {
									if d.StageID == stage.ID && d.Code == "unsupported_stage_dataflow" {
										projectFound = true
									}
								}
							}
						}
						if !projectFound {
							t.Fatal("missing upstream project opaque diagnostic")
						}
					case "public-normalized-excluded":
					default:
						t.Fatal("unrecognized frozen classification")
					}
					extremaUnsupported(t, o, false)
					if strings.Contains(tc.query, "where Keep == 1") && len(o.root.errors) == 0 {
						if len(o.root.conditions) != 1 || o.root.conditions[0].Field != "Keep" || o.root.conditions[0].Operator != "==" || o.root.conditions[0].Value != "1" {
							t.Fatalf("lost earlier independent filter: %+v", o.root.conditions)
						}
					}
					return
				}
				owner := o.root
				if tc.foreign {
					if o.body == nil {
						t.Fatal("missing invocation body")
					}
					owner = *o.body
				}
				stage := extremaRepresented(t, owner, tc.source, tc.outputs, false)
				conditionalCheckActualInput(t, value, owner, stage, tc.foreign)
				if tc.name == "root-proved-row_column_precedence" || tc.provedRow {
					found := false
					for _, binding := range owner.flow.Bindings {
						if binding.Field == "Flag" && binding.Expression == "true" && binding.Kind == "assignment" {
							for _, upstream := range owner.flow.Stages {
								if upstream.ID == binding.StageID && upstream.Command == "project" && upstream.OutputScopeID == stage.Inputs[0].ScopeID {
									found = true
								}
							}
						}
					}
					if !found {
						t.Fatal("predicate row binding was not proved by actual project assignment")
					}
				}
				if len(owner.conditions) != 0 && !tc.groupedPredicate {
					t.Fatal("aggregate predicate became row filter")
				}
				if tc.foreign {
					extremaCheckDownstream(t, o, extremaDownstreamCase{tc.name, tc.query, tc.source, "Series", 1, tc.outputs, true})
					if o.root.conditions[0].Operator != "==" || o.root.conditions[0].Value != "1" {
						t.Fatal("caller equality changed")
					}
				} else if tc.groupedPredicate {
					if len(o.root.conditions) != 3 {
						t.Fatal("lost grouped predicate leaves")
					}
					for i, ordinal := range []int{1, 0, 2} {
						c := o.root.conditions[i]
						if !conditionalGroupedLiteralMatches(c, i) {
							t.Fatalf("source-authored grouped literal %d changed: %+v RHS=%+v", i, c, c.RHS)
						}
						if c.Field != []string{"Series", "Team", "T"}[i] || c.Operator != "==" || !c.IsComputed || c.SourceField != "" || c.InputScopeID != stage.OutputScopeID || c.FieldBinding == nil || c.FieldBinding.Kind != "binding" || c.FieldBinding.BindingQueryPath != "" || c.FieldBinding.ScopeID != stage.OutputScopeID || c.FieldBinding.BindingID != stage.BindingIDs[ordinal] {
							t.Fatalf("grouped output ownership: %+v", c)
						}
					}
					conditionalGroupedLiteralSensitivity(t, o.root.conditions)
					want := &ConditionExpression{Operator: BooleanAnd, Children: []*ConditionExpression{{Operator: BooleanOr, Children: []*ConditionExpression{{Operator: BooleanCondition, ConditionIndex: 0}, {Operator: BooleanCondition, ConditionIndex: 1}}}, {Operator: BooleanCondition, ConditionIndex: 2}}}
					if !reflect.DeepEqual(conditionalExpressionFingerprint(value, o.root.conditions), fingerprintConditionExpression(want, o.root.conditions)) {
						t.Fatal("authored AND(OR(...),...) shape changed")
					}
					// Semantic expression leaves are separate public values: an unchanged
					// guarded flat list cannot mask a wrong embedded literal.
					if semantic, ok := value.(*SemanticQuery); ok {
						leaves := []*SemanticExpression{semantic.Expression.Children[0].Children[0], semantic.Expression.Children[0].Children[1], semantic.Expression.Children[1]}
						expected := fingerprintConditionExpression(want, o.root.conditions)
						for i, leaf := range leaves {
							original := leaf.Condition
							corrupt := *original
							rhs := *original.RHS
							rhs.Source = "wrong-semantic-literal"
							corrupt.RHS = &rhs
							leaf.Condition = &corrupt
							accepted := reflect.DeepEqual(fingerprintSemanticExpression(semantic.Expression), expected)
							leaf.Condition = original
							if accepted {
								t.Fatalf("semantic embedded literal%d disagreement accepted", i)
							}
						}
					}
					// A different grouping of the same leaves must not satisfy this oracle.
					wrong := &ConditionExpression{Operator: BooleanOr, Children: []*ConditionExpression{{Operator: BooleanAnd, Children: []*ConditionExpression{{Operator: BooleanCondition, ConditionIndex: 0}, {Operator: BooleanCondition, ConditionIndex: 1}}}, {Operator: BooleanCondition, ConditionIndex: 2}}}
					if reflect.DeepEqual(conditionalExpressionFingerprint(value, o.root.conditions), fingerprintConditionExpression(wrong, o.root.conditions)) {
						t.Fatal("Boolean oracle accepted changed grouping")
					}
				} else if len(o.root.conditions) != 0 {
					t.Fatal("unexpected root filter")
				}
			})
		})
	}
}

func TestMakeSeriesConditionalLineageClosedOutputAndJSON(t *testing.T) {
	for _, callee := range []string{"sumif", "avgif", "minif", "maxif"} {
		source := "make-series Series=" + callee + "(Value,Flag) on T step 1h by Team=Host"
		outputs := []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", callee + "(Value,Flag)"}, {"T", "T"}}
		for _, field := range []string{"Value", "Flag"} {
			t.Run(callee+"/"+field, func(t *testing.T) {
				conditionalSeriesCheckClosedOutput(t, "Events | "+source+" | where "+field+"==1", source, outputs, field)
			})
		}
	}
}

func conditionalSeriesCheckClosedOutput(t *testing.T, query, source string, outputs []makeSeriesExpectedOutput, field string) {
	t.Helper()
	countifSeriesEach(t, query, func(t *testing.T, o extremaObservation, _ any) {
		stage := extremaRepresented(t, o.root, source, outputs, true)
		if len(o.root.conditions) != 1 {
			t.Fatal("missing absent-column filter")
		}
		c := o.root.conditions[0]
		if c.Field != field || c.FieldBinding == nil || c.FieldBinding.Kind != "absent" || c.FieldBinding.ScopeID != stage.OutputScopeID || c.FieldBinding.BindingID != "" {
			t.Fatalf("input column leaked past series closed output: %+v", c)
		}
		found := false
		for _, d := range o.root.flow.Diagnostics {
			if d.Code == "field_not_in_scope" && d.StageID == c.StageID {
				found = true
			}
		}
		if !found {
			t.Fatal("absent field lacks owned diagnostic")
		}
		if c.InputScopeID != stage.OutputScopeID || c.FieldBinding.BindingQueryPath != "" || c.SourceField != "" {
			t.Fatalf("absent field changed owner or acquired physical source hint: %+v", c)
		}
	})
}

func TestMakeSeriesConditionalLineageValidatorCorruptions(t *testing.T) {
	conditionalSeriesCheckValidatorCorruptions(t, "sumif")
}

func conditionalSeriesCheckValidatorCorruptions(t *testing.T, callee string) {
	t.Helper()
	for _, corruption := range []string{"lost-source-predicate", "swapped-source-arguments", "lost-binding-predicate", "swapped-binding-arguments", "different-binding-predicate", "wrong-input-owner", "output-owner", "local-physical-hint", "foreign-physical-hint"} {
		t.Run(corruption, func(t *testing.T) {
			source := "make-series Series=" + callee + "(Value,Flag) on T step 1h by Team=Host"
			query := "Events | project T,Value,Flag,Host | " + source + " | where Series == 1"
			foreign := corruption == "foreign-physical-hint"
			if foreign {
				query = "let F=(X:(T:datetime,Value:long,Flag:bool,Host:string)){X | " + source + "}; F(datatable(T:datetime,Value:long,Flag:bool,Host:string)[datetime(2026-01-01),1,true,'a']) | where Series == 1"
			}
			r := ExtractConditions(query)
			owner := r
			if foreign {
				if r.BindingGraph == nil || len(r.BindingGraph.Invocations) != 1 || r.BindingGraph.Invocations[0].Body == nil {
					t.Fatal("missing foreign baseline")
				}
				owner = r.BindingGraph.Invocations[0].Body
			}
			outputs := []makeSeriesExpectedOutput{{"Team", "Host"}, {"Series", callee + "(Value,Flag)"}, {"T", "T"}}
			rootView := makeSeriesPublicView{r.Errors, r.Dataflow, r.Conditions, r.Aggregations}
			observation := extremaObservation{root: rootView}
			if foreign {
				bodyView := makeSeriesPublicView{owner.Errors, owner.Dataflow, owner.Conditions, owner.Aggregations}
				observation.body = &bodyView
			}
			extremaCheckDownstream(t, observation, extremaDownstreamCase{corruption, query, source, "Series", 1, outputs, foreign})
			stage, scope := extremaStageScope(t, owner.Dataflow)
			var metric *FieldBinding
			for i := range owner.Dataflow.Bindings {
				if owner.Dataflow.Bindings[i].ID == stage.BindingIDs[1] {
					metric = &owner.Dataflow.Bindings[i]
					break
				}
			}
			if metric == nil || metric.Expression != callee+"(Value,Flag)" {
				t.Fatal("missing independent metric baseline")
			}
			switch corruption {
			case "lost-source-predicate":
				stage.Source = "make-series Series=" + callee + "(Value) on T step 1h by Team=Host"
			case "swapped-source-arguments":
				stage.Source = "make-series Series=" + callee + "(Flag,Value) on T step 1h by Team=Host"
			case "lost-binding-predicate":
				metric.Expression = callee + "(Value)"
			case "swapped-binding-arguments":
				metric.Expression = callee + "(Flag,Value)"
			case "different-binding-predicate":
				metric.Expression = callee + "(Value,Other)"
			case "wrong-input-owner":
				for _, s := range owner.Dataflow.Scopes {
					if s.Mode == "input" && s.Source == "Events" {
						metric.InputScopeID = s.ID
					}
				}
				if metric.InputScopeID == stage.Inputs[0].ScopeID {
					t.Fatal("wrong-owner injection was a no-op")
				}
			case "output-owner":
				scope.Pipeline++
			case "local-physical-hint", "foreign-physical-hint":
				r.Conditions[0].SourceField = "Value"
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
