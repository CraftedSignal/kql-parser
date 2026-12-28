package kql

import (
	"embed"
	"encoding/json"
	"fmt"
	"math/big"
	"reflect"
	"strings"
	"testing"
)

//go:embed testdata/native_relative_duration_expectations.json
var nativeRelativeDurationExpectations embed.FS

type nativeRelativeDurationCase struct {
	ID           string `json:"id"`
	Query        string `json:"query"`
	Fact         bool   `json:"fact"`
	Source       string `json:"source"`
	Kind         string `json:"kind"`
	Type         string `json:"type"`
	Ticks        string `json:"ticks"`
	RootOperator string `json:"root_operator"`
}

type nativeRelativeDurationArithmeticCase struct {
	Decimal        string `json:"decimal"`
	Unit           string `json:"unit"`
	Ticks          string `json:"ticks"`
	PublicEligible bool   `json:"public_eligible"`
	PublicQuery    string `json:"public_query"`
}

type nativeRelativeDurationFixture struct {
	Cases           []nativeRelativeDurationCase           `json:"cases"`
	ArithmeticCases []nativeRelativeDurationArithmeticCase `json:"arithmetic_cases"`
}

func readNativeRelativeDurationFixture(t *testing.T) nativeRelativeDurationFixture {
	t.Helper()
	data, err := nativeRelativeDurationExpectations.ReadFile("testdata/native_relative_duration_expectations.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture nativeRelativeDurationFixture
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	return fixture
}

func TestNativeRelativeDurationPublicOracle(t *testing.T) {
	fixture := readNativeRelativeDurationFixture(t)
	for _, tc := range fixture.Cases {
		t.Run(tc.ID, func(t *testing.T) {
			result := ExtractConditions(tc.Query)
			if tc.Fact {
				if len(result.Errors) != 0 || result.ExpressionIncomplete {
					t.Fatalf("valid direct relative-time control lost completeness: errors=%v incomplete=%v", result.Errors, result.ExpressionIncomplete)
				}
			}
			fact := firstScalarPredicate(result)
			if !tc.Fact {
				if fact != nil && fact.RelativeTime != nil {
					t.Fatalf("unexpected relative-time fact: %+v", fact.RelativeTime)
				}
				return
			}
			if fact == nil || fact.RelativeTime == nil {
				t.Fatalf("missing relative-time fact; scalar=%+v errors=%v", fact, result.Errors)
			}
			got := fact.RelativeTime
			if string(got.Form) == "" || got.Field != "TimeGenerated" {
				t.Errorf("legacy fact identity changed: %+v", got)
			}
			if got.Duration.Source != tc.Source || string(got.Duration.Kind) != tc.Kind || got.Duration.Type != tc.Type {
				t.Errorf("legacy duration changed: source=%q kind=%q type=%q; want source=%q kind=%q type=%q", got.Duration.Source, got.Duration.Kind, got.Duration.Type, tc.Source, tc.Kind, tc.Type)
			}
			encoded, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			var actual map[string]any
			if err := json.Unmarshal(encoded, &actual); err != nil {
				t.Fatal(err)
			}
			if mismatch := nativeRelativeDurationTickMismatch(actual, tc.Ticks); mismatch != "" {
				t.Errorf("%s", mismatch)
			}
			if tc.RootOperator != "" && (result.Expression == nil || string(result.Expression.Operator) != tc.RootOperator) {
				t.Errorf("Boolean ownership = %v, want root %q", result.Expression, tc.RootOperator)
			}
		})
	}
}

func nativeRelativeDurationTickMismatch(fact map[string]any, want string) string {
	got, present := fact["duration_ticks"]
	if want == "" {
		if present {
			return fmt.Sprintf("unexpected normalized duration_ticks = %#v; want absent", got)
		}
		return ""
	}
	if !present || got != want {
		return fmt.Sprintf("duration_ticks = %#v (present=%t), want canonical %q", got, present, want)
	}
	return ""
}

func TestNativeRelativeDurationArithmeticOracle(t *testing.T) {
	fixture := readNativeRelativeDurationFixture(t)
	rates := map[string]int64{
		"d": 864000000000, "h": 36000000000, "m": 600000000,
		"s": 10000000, "ms": 10000, "microsecond": 10, "tick": 1,
	}
	max := new(big.Int).SetInt64(9223372036854775807)
	for _, tc := range fixture.ArithmeticCases {
		t.Run(tc.Decimal+tc.Unit, func(t *testing.T) {
			want, ok := nativeDurationTicksIndependent(tc.Decimal, rates[tc.Unit], max)
			if tc.Ticks == "" {
				if ok {
					t.Fatalf("independent arithmetic accepted %s%s as %s ticks", tc.Decimal, tc.Unit, want)
				}
				return
			}
			if !ok || want != tc.Ticks {
				t.Fatalf("fixture expectation %s%s = %q disagrees with independent arithmetic %q (in-domain=%t)", tc.Decimal, tc.Unit, tc.Ticks, want, ok)
			}
			if tc.PublicEligible {
				if tc.PublicQuery == "" {
					t.Fatal("public-eligible arithmetic case has no public query")
				}
				result := ExtractConditions(tc.PublicQuery)
				fact := firstScalarPredicate(result)
				if fact == nil || fact.RelativeTime == nil {
					t.Fatalf("public query did not retain relative-time fact: %q", tc.PublicQuery)
				}
				encoded, err := json.Marshal(fact.RelativeTime)
				if err != nil {
					t.Fatal(err)
				}
				var actual map[string]any
				if err := json.Unmarshal(encoded, &actual); err != nil {
					t.Fatal(err)
				}
				if mismatch := nativeRelativeDurationTickMismatch(actual, want); mismatch != "" {
					t.Errorf("public query %q: independent arithmetic expects %s ticks: %s", tc.PublicQuery, want, mismatch)
				}
			}
		})
	}
}

func TestNativeRelativeDurationCloneEqualityIncludesTicks(t *testing.T) {
	result := ExtractConditions(`T | where TimeGenerated > ago(1h)`)
	scalar := firstScalarPredicate(result)
	if scalar == nil || scalar.RelativeTime == nil {
		t.Fatal("missing relative-time scalar")
	}
	clone := cloneScalarPredicate(scalar)
	if !equalScalarPredicate(scalar, clone, nil) {
		t.Fatal("semantic clone is not initially equal to its source")
	}
	originalTicks := reflect.ValueOf(scalar).Elem().FieldByName("RelativeTime").Elem().FieldByName("DurationTicks")
	if !originalTicks.IsValid() {
		t.Fatal("RelativeTimePredicate is missing DurationTicks")
	}
	cloneTicks := reflect.ValueOf(clone).Elem().FieldByName("RelativeTime").Elem().FieldByName("DurationTicks")
	if !cloneTicks.IsValid() || !cloneTicks.CanSet() {
		t.Fatal("clone RelativeTimePredicate is missing mutable DurationTicks")
	}
	if originalTicks.String() != "36000000000" || cloneTicks.String() != originalTicks.String() {
		t.Fatalf("clone/source DurationTicks = %q/%q, want both %q", cloneTicks.String(), originalTicks.String(), "36000000000")
	}
	cloneTicks.SetString("1")
	if got := originalTicks.String(); got != "36000000000" {
		t.Fatalf("mutating clone changed original DurationTicks to %q", got)
	}
	if equalScalarPredicate(scalar, clone, nil) {
		t.Fatal("scalar equality ignored changed DurationTicks")
	}
}

// This test-only fixed-point oracle does not call parser normalization code.
// It forms decimal numerator/denominator values, multiplies the integer unit
// rate, then requires exact division and the design's bounded tick domain.
func nativeDurationTicksIndependent(decimal string, rate int64, max *big.Int) (string, bool) {
	parts := strings.Split(decimal, ".")
	if len(parts) > 2 || len(parts) == 0 || parts[0] == "" {
		return "", false
	}
	digits := parts[0]
	denominator := big.NewInt(1)
	if len(parts) == 2 {
		if parts[1] == "" {
			return "", false
		}
		digits += parts[1]
		for range parts[1] {
			denominator.Mul(denominator, big.NewInt(10))
		}
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	numerator, ok := new(big.Int).SetString(digits, 10)
	if !ok || rate <= 0 {
		return "", false
	}
	numerator.Mul(numerator, big.NewInt(rate))
	quotient, remainder := new(big.Int), new(big.Int)
	quotient.QuoRem(numerator, denominator, remainder)
	if remainder.Sign() != 0 || quotient.Cmp(max) > 0 {
		return "", false
	}
	return quotient.String(), true
}

func TestNativeRelativeDurationOracleRejectsReturnedValueMutation(t *testing.T) {
	fixture := readNativeRelativeDurationFixture(t)
	var selected *nativeRelativeDurationCase
	for i := range fixture.Cases {
		if fixture.Cases[i].Ticks != "" {
			selected = &fixture.Cases[i]
			break
		}
	}
	if selected == nil {
		t.Fatal("fixture has no normalized positive case")
	}
	result := ExtractConditions(selected.Query)
	fact := firstScalarPredicate(result)
	if fact == nil || fact.RelativeTime == nil {
		t.Fatal("fixture case did not produce its expected legacy fact")
	}
	encoded, err := json.Marshal(fact.RelativeTime)
	if err != nil {
		t.Fatal(err)
	}
	var mutated map[string]any
	if err := json.Unmarshal(encoded, &mutated); err != nil {
		t.Fatal(err)
	}
	mutated["duration_ticks"] = "deliberately-corrupted"
	if mismatch := nativeRelativeDurationTickMismatch(mutated, selected.Ticks); mismatch == "" {
		t.Fatalf("oracle accepted deliberate returned-value mutation for %s", selected.ID)
	}
}
