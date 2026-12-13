package kql

import (
	"strings"
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

func TestRecoveredExpressionSpanPublic(t *testing.T) {
	for _, query := range []string{"project 0= ,", "T | project x= ,", "T | extend x= ,"} {
		t.Run(query, func(t *testing.T) {
			for _, value := range allQueryAPIs(query) {
				r := legacyParseResult(t, value)
				if len(r.Errors) == 0 || hasRecoveredParserPanic(r.Errors) || (!strings.Contains(strings.Join(r.Errors, " "), "mismatched input") && !strings.Contains(strings.Join(r.Errors, " "), "missing")) {
					t.Errorf("%T: expected ordinary syntax diagnostic, got %v", value, r.Errors)
				}
				if len(r.Conditions) != 0 || r.Dataflow != nil || r.BindingGraph != nil {
					t.Errorf("%T: unexpected conditions or authoritative graph: %+v", value, r)
				}
			}
		})
	}
}

type recoverySpanToken struct {
	antlr.Token
	stream      antlr.CharStream
	start, stop int
}

func (t recoverySpanToken) GetStart() int                    { return t.start }
func (t recoverySpanToken) GetStop() int                     { return t.stop }
func (t recoverySpanToken) GetInputStream() antlr.CharStream { return t.stream }

func TestKQLSourceTextRecoveredIntervals(t *testing.T) {
	stream := antlr.NewInputStream("éx界")
	for _, tc := range []struct {
		name        string
		first, last int
		want        string
	}{
		{"one", 1, 1, "x"}, {"all", 0, 2, "éx界"}, {"final", 2, 2, "界"},
		{"negative-start", -1, 1, ""}, {"negative-stop", 0, -1, ""}, {"reversed", 2, 0, ""},
		{"start-at-end", 3, 3, ""}, {"start-beyond", 4, 4, ""}, {"stop-at-end", 0, 3, ""}, {"stop-beyond", 0, 4, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := NewEmptyExpressionContext()
			ctx.SetStart(recoverySpanToken{start: tc.first, stop: tc.first, stream: stream})
			ctx.SetStop(recoverySpanToken{start: tc.last, stop: tc.last, stream: stream})
			if got := kqlSourceText(ctx); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			_, invalid := kqlSourceTextWithStatus(ctx, nil)
			if invalid != (tc.want == "") {
				t.Fatalf("invalid interval = %t", invalid)
			}
		})
	}
	if got := kqlSourceText(nil); got != "" {
		t.Fatalf("nil context: %q", got)
	}
	ctx := NewEmptyExpressionContext()
	if text, invalid := kqlSourceTextWithStatus(ctx, nil); text != "" || invalid {
		t.Fatalf("missing tokens: text=%q invalid=%t", text, invalid)
	}
	if got := kqlSourceText(ctx); got != ctx.GetText() {
		t.Fatalf("missing tokens: %q", got)
	}
	ctx.SetStart(recoverySpanToken{start: 0, stop: 0, stream: stream})
	if got := kqlSourceText(ctx); got != ctx.GetText() {
		t.Fatalf("missing stop: %q", got)
	}
	ctx.SetStart(nil)
	ctx.SetStop(recoverySpanToken{start: 0, stop: 0, stream: stream})
	if got := kqlSourceText(ctx); got != ctx.GetText() {
		t.Fatalf("missing start: %q", got)
	}
	ctx.SetStart(recoverySpanToken{start: 0, stop: 0})
	ctx.SetStop(recoverySpanToken{start: 0, stop: 0})
	if got := kqlSourceText(ctx); got != ctx.GetText() {
		t.Fatalf("missing stream: %q", got)
	}
	if _, invalid := kqlSourceTextWithStatus(ctx, nil); invalid {
		t.Fatal("missing stream classified as invalid interval")
	}
}

func TestRecoveredSourceStatusIsRequestLocal(t *testing.T) {
	stream := antlr.NewInputStream("abc")
	ctx := NewEmptyExpressionContext()
	ctx.SetStart(recoverySpanToken{start: 2, stop: 2, stream: stream})
	ctx.SetStop(recoverySpanToken{start: 0, stop: 0, stream: stream})
	first := newTypedProtection("")
	if got := first.sourceOf(ctx); got != "" || !first.invalidSourceInterval {
		t.Fatalf("invalid text=%q flag=%t", got, first.invalidSourceInterval)
	}
	second := newTypedProtection("")
	if got := second.sourceOf(NewEmptyExpressionContext()); got != "" || second.invalidSourceInterval {
		t.Fatalf("empty fallback text=%q flag=%t", got, second.invalidSourceInterval)
	}
	ctx.SetStart(recoverySpanToken{start: 0, stop: 0, stream: stream})
	if got := second.sourceOf(ctx); got != "a" || second.invalidSourceInterval {
		t.Fatalf("valid text=%q flag=%t", got, second.invalidSourceInterval)
	}
}

func TestRecoveredExpressionSpanKeepsSibling(t *testing.T) {
	for _, op := range []string{"project", "extend"} {
		query := "T | where Keep==1 | " + op + " x= ,"
		for _, value := range allQueryAPIs(query) {
			r := legacyParseResult(t, value)
			if len(r.Errors) == 0 || hasRecoveredParserPanic(r.Errors) || r.Dataflow != nil || len(r.Conditions) != 1 {
				t.Errorf("%s %T: errors=%v flow=%v conditions=%+v", op, value, r.Errors, r.Dataflow, r.Conditions)
				continue
			}
			c := r.Conditions[0]
			if c.Field != "Keep" || c.Operator != "==" || c.RHS == nil || c.RHS.Kind != OperandNumber || c.RHS.Source != "1" || c.RHS.Value != "1" {
				t.Errorf("%s %T: condition=%+v", op, value, c)
			}
		}
	}
}

func TestRecoveredSourceValidUnicodeAndOwnership(t *testing.T) {
	query := `T | project ['café']=Column | where ['café'] == "é"`
	for _, value := range allQueryAPIs(query) {
		r := legacyParseResult(t, value)
		if len(r.Errors) != 0 || r.Dataflow == nil || len(r.Conditions) != 1 {
			t.Errorf("%T: errors=%v flow=%v conditions=%+v", value, r.Errors, r.Dataflow, r.Conditions)
			continue
		}
		c := r.Conditions[0]
		if c.Field != "café" || c.RHS == nil || c.RHS.Kind != OperandString || c.RHS.Source != `"é"` || c.RHS.Value != "é" || c.StageID == "" || c.InputScopeID == "" {
			t.Errorf("%T: condition=%+v rhs=%+v", value, c, c.RHS)
		}
	}
	query = `T | project x=1 | where x == 1`
	for _, value := range allQueryAPIs(query) {
		r := legacyParseResult(t, value)
		if len(r.Errors) != 0 || r.Dataflow == nil || len(r.Conditions) != 1 {
			t.Errorf("%T: errors=%v conditions=%+v", value, r.Errors, r.Conditions)
			continue
		}
		c := r.Conditions[0]
		if c.Field != "x" || c.RHS == nil || c.RHS.Kind != OperandNumber || c.RHS.Source != "1" || c.RHS.Value != "1" || c.StageID == "" || c.InputScopeID == "" {
			t.Errorf("%T: condition=%+v", value, c)
		}
	}
}

func TestRecoveredSourceKeywordCompatibility(t *testing.T) {
	for _, tc := range []struct{ query, want string }{
		{`malware found in process`, `malware found in process`},
		{`"project extend"`, `project extend`},
		{`malware found in process // project extend`, `malware found in process`},
	} {
		for _, value := range allQueryAPIs(tc.query) {
			r := legacyParseResult(t, value)
			if len(r.Errors) == 0 || !containsString(r.Errors, portableKeywordExtractionNote) || len(r.Conditions) != 1 || r.Conditions[0].Field != "_keyword_" || r.Conditions[0].Value != tc.want {
				t.Errorf("%T: errors=%v conditions=%+v", value, r.Errors, r.Conditions)
			}
		}
	}
	for _, value := range allQueryAPIs(`malware`) {
		r := legacyParseResult(t, value)
		if len(r.Errors) != 0 || len(r.Conditions) != 0 || len(r.DataSources) != 1 || r.DataSources[0] != "malware" {
			t.Errorf("%T: errors=%v sources=%v conditions=%+v", value, r.Errors, r.DataSources, r.Conditions)
		}
	}
}
