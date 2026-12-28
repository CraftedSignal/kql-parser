package kql

import "strconv"

const maxDurationTicks = uint64(1<<63 - 1)

// exactDurationTicks converts one already-recognized native duration token to
// exact 100ns ticks. Unsupported or inexact spellings intentionally have no
// projection; the source operand remains authoritative.
func exactDurationTicks(token string, budget *parseBudget) string {
	if budget == nil {
		return ""
	}
	budget.reserveWork(len(token))

	var rate uint64
	var numericEnd int
	switch {
	case hasSuffix(token, "microsecond"):
		rate, numericEnd = 10, len(token)-len("microsecond")
	case hasSuffix(token, "tick"):
		rate, numericEnd = 1, len(token)-len("tick")
	case hasSuffix(token, "ticks"):
		// The lexer accepts this plural token; this lane only normalizes "tick".
		return ""
	case hasSuffix(token, "ms"):
		rate, numericEnd = 10_000, len(token)-2
	case hasSuffix(token, "d"):
		rate, numericEnd = 864_000_000_000, len(token)-1
	case hasSuffix(token, "h"):
		rate, numericEnd = 36_000_000_000, len(token)-1
	case hasSuffix(token, "m"):
		rate, numericEnd = 600_000_000, len(token)-1
	case hasSuffix(token, "s"):
		rate, numericEnd = 10_000_000, len(token)-1
	default:
		return ""
	}
	if numericEnd == 0 {
		return ""
	}

	decimal := false
	whole := uint64(0)
	fractionStart := numericEnd
	digitsBefore, digitsAfter := 0, 0
	for i := 0; i < numericEnd; i++ {
		c := token[i]
		switch {
		case c >= '0' && c <= '9':
			if decimal {
				digitsAfter++
			} else {
				digitsBefore++
				digit := uint64(c - '0')
				if whole > (maxDurationTicks/rate-digit)/10 {
					return ""
				}
				whole = whole*10 + digit
			}
		case c == '.' && !decimal:
			decimal = true
			fractionStart = i + 1
		default:
			return ""
		}
	}
	if digitsBefore == 0 || decimal && digitsAfter == 0 {
		return ""
	}
	if whole > maxDurationTicks/rate {
		return ""
	}
	ticks := whole * rate

	if decimal {
		// Grade-school multiplication by the fixed unit rate keeps only a
		// machine-word carry. The low decimal digits must all be zero for an
		// exact integral tick value.
		carry := uint64(0)
		lowNonZero := false
		for i := numericEnd - 1; i >= fractionStart; i-- {
			product := uint64(token[i]-'0')*rate + carry
			if product%10 != 0 {
				lowNonZero = true
			}
			carry = product / 10
		}
		if lowNonZero || carry > maxDurationTicks-ticks {
			return ""
		}
		ticks += carry
	}

	budget.step()
	return strconv.FormatUint(ticks, 10)
}

func hasSuffix(value, suffix string) bool {
	return len(value) >= len(suffix) && value[len(value)-len(suffix):] == suffix
}
