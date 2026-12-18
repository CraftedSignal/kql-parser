package kql

import "testing"

// Authored roles/spans precede R1 production; no helper output is an oracle.
func TestSearchBindingR1NativeRoles(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		want       []AuthoredSourceSpan
	}{
		{"direct", "Key has_any(IDs)", []AuthoredSourceSpan{{StartByte: 12, EndByte: 15}}},
		{"grouped", "(Key has_any(IDs))", []AuthoredSourceSpan{{StartByte: 13, EndByte: 16}}},
		{"not", "not (Key has_any(IDs))", []AuthoredSourceSpan{{StartByte: 17, EndByte: 20}}},
		{"and-or", "Key has_any(IDs) and (Other has_any(IDs) or Third has_any(IDs))", []AuthoredSourceSpan{{StartByte: 12, EndByte: 15}, {StartByte: 36, EndByte: 39}, {StartByte: 58, EndByte: 61}}},
		{"wrapped-name", "Key has_any(((IDs)))", []AuthoredSourceSpan{{StartByte: 14, EndByte: 17}}},
		{"quoted-name", "Key has_any(['IDs'])", []AuthoredSourceSpan{{StartByte: 12, EndByte: 19}}},
		{"strings", "Key has_any(\"IDs\")", []AuthoredSourceSpan{}},
		{"comment", "Key has_any( /* has_any(IDs) */ IDs)", []AuthoredSourceSpan{{StartByte: 32, EndByte: 35}}},
		{"function", "Other(Key has_any(IDs))", []AuthoredSourceSpan{}},
		{"function-mixed", "Key has_any(IDs) or Other(Key has_any(IDs))", []AuthoredSourceSpan{{StartByte: 12, EndByte: 15}}},
		{"index", "Bag[\nKey has_any(IDs)\n] == \"x\"", []AuthoredSourceSpan{}},
		{"multi", "Key has_any(IDs,\"x\")", []AuthoredSourceSpan{}},
		{"nested-search-owner", `toscalar(T|search Key has_any(IDs)) == "x"`, []AuthoredSourceSpan{}},
		{"nested-other", "Other(Deep(Key has_any(IDs)))", []AuthoredSourceSpan{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			roles := nativeSearchBindingRoles(tc.text, newTestParseBudget(t))
			if len(roles) != len(tc.want) {
				t.Fatalf("direct roles=%v want %v", roles, tc.want)
			}
			for _, span := range tc.want {
				if roles[span] == nil {
					t.Fatalf("missing authored direct span %v", span)
				}
			}
		})
	}
	for _, text := range []string{`Bag[Key has_any(IDs)] == "x"`, `Key has_any(IDs) trailing`, `Key has_any(IDs))`, `Key has_any(`} {
		t.Run(text, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("partial native search predicate accepted")
				}
			}()
			nativeSearchBindingRoles(text, newTestParseBudget(t))
		})
	}
}
