package kql

import "testing"

// Kusto.Language 12.4.1 Parse() accepts these typed query-parameter defaults
// without diagnostics. ValidateBatch is a syntax-only API and should agree with
// that parser; semantic type compatibility is intentionally outside this test.
func TestValidateBatchAcceptsKustoQueryParameterDefaultSyntax(t *testing.T) {
	for _, query := range []string{
		`declare query_parameters(p:datetime=date(2022-01-01)); print p`,
		`declare query_parameters(p:timespan=time(1d)); print p`,
		`declare query_parameters(p:int=int()); print p`,
		`declare query_parameters(p:int=int(foo)); print p`,
		`declare query_parameters(p:int=int(1+1)); print p`,
		`declare query_parameters(p:int=int(1,2)); print p`,
		`declare query_parameters(p:int=int([1,2])); print p`,
		`declare query_parameters(p:int=int({"x":1})); print p`,
		`declare query_parameters(p:int=int(- 1)); print p`,
		`declare query_parameters(p:int=int('value')); print p`,
		`declare query_parameters(p:int=int('a(b')); print p`,
		`declare query_parameters(p:int=int('a''b')); print p`,
		`declare query_parameters(p:int=int('a''(b')); print p`,
		`declare query_parameters(p:int=int('a\\'b')); print p`,
		`declare query_parameters(p:dynamic=dynamic(-1)); print p`,
		`declare query_parameters(p:dynamic=dynamic(- 1)); print p`,
		`declare query_parameters(p:dynamic=dynamic( -1.5 )); print p`,
		`declare query_parameters(p:dynamic=dynamic(-0x10)); print p`,
		"declare query_parameters(p:dynamic=dynamic(-\n1)); print p",
		`declare query_parameters(p:long=-1); print p`,
		`declare query_parameters(p:long=+1); print p`,
		`declare query_parameters(p:long=-1.2); print p`,
		`declare query_parameters(p:timespan=-1d); print p`,
		`declare query_parameters(p:timespan=+1d); print p`,
		`declare query_parameters(p:timespan=+1.2m); print p`,
		`declare query_parameters(p:long=-0x10); print p`,
		"declare query_parameters(p:int= // comment\n int(1)); T | where X == 1",
	} {
		t.Run(query, func(t *testing.T) {
			if diagnostics := ValidateBatch(query); len(diagnostics) != 0 {
				t.Fatalf("ValidateBatch rejected Kusto-valid syntax: %v", diagnostics)
			}
		})
	}
}

// Kusto.Language 12.4.1 Parse() rejects spaced top-level signs, nested calls
// inside typed defaults, and unbalanced outer constructor delimiters.
func TestValidateBatchRejectsInvalidKustoQueryParameterDefaultSyntax(t *testing.T) {
	for _, query := range []string{
		`declare query_parameters(p:long=- 1); T | where X == 1`,
		`declare query_parameters(p:long=+ 1); T | where X == 1`,
		`declare query_parameters(p:int=int(foo(1))); print p`,
		`declare query_parameters(p:int=int(1,foo(2))); print p`,
		"declare query_parameters(p:int=int(1\n+2)); print p",
		"declare query_parameters(p:int=int(1 +\n2)); print p",
		"declare query_parameters(p:int=int(1,\n2)); print p",
		"declare query_parameters(p:int=int(\n)); print p",
		"declare query_parameters(p:int=int(1 \n)); print p",
		"declare query_parameters(p:int=int(1 // comment\n)); print p",
		`declare query_parameters(p:int=int('a)b')); print p`,
		`declare query_parameters(p:int=int('a''b)c')); print p`,
		`declare query_parameters(p:int=int (1)); print p`,
		`declare query_parameters(p:long=-true); print p`,
		`declare query_parameters(p:long=-false); print p`,
		`declare query_parameters(p:string=+'abc'); print p`,
		`declare query_parameters(p:datetime=-datetime(2020-01-01)); print p`,
		`declare query_parameters(p:guid=-guid(00000000-0000-0000-0000-000000000000)); print p`,
		`declare query_parameters(p:long=-long(1)); print p`,
		`declare query_parameters(p:real=-real(1)); print p`,
		`declare query_parameters(p:long=-null); print p`,
		`declare query_parameters(p:dynamic=dynamic(+1)); print p`,
		`declare query_parameters(p:dynamic=dynamic(-1d)); print p`,
		`declare query_parameters(p:dynamic=dynamic(-true)); print p`,
		`declare query_parameters(p:dynamic=dynamic(-null)); print p`,
		`declare query_parameters(p:dynamic=dynamic(-datetime(2020-01-01))); print p`,
		`declare query_parameters(p:dynamic=dynamic(-.5)); print p`,
		`declare query_parameters(p:real=-.5); print p`,
		`declare query_parameters(p:int=int(foo); print p`,
		`declare query_parameters(p:int=int(foo))); print p`,
	} {
		t.Run(query, func(t *testing.T) {
			if diagnostics := ValidateBatch(query); len(diagnostics) == 0 {
				t.Fatal("ValidateBatch accepted Kusto-invalid syntax")
			}
		})
	}
}
