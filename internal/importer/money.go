package importer

import (
	"math/big"
	"strconv"
	"strings"
)

// moneyFault classifies a money column's text that parseMoney cannot map
// to quarry's int64-cents representation.
type moneyFault int

const (
	moneyOK moneyFault = iota
	moneyPrecision
	moneyTooLarge
	moneyNotANumber
)

// dollarBound is the DECIMAL(18,2)-safe bound (exclusive) on whole dollars: cents = dollars*100 must fit 18 unscaled digits.
const dollarBound = 10_000_000_000_000_000 // 1e16

// realIntBound is the bound (exclusive) on a REAL's integer part: above it SQLite
// can render a 2-decimal REAL with float noise, so its cents cannot be trusted.
const realIntBound = 1_000_000_000 // 1e9

// snapToleranceInverse is 1 over the dollar tolerance within which a REAL is float residue of its cent.
const snapToleranceInverse = 1_000_000 // tolerance 1e-6

var (
	realIntBoundRat = big.NewRat(realIntBound, 1)
	hundred         = big.NewRat(100, 1)
	half            = big.NewRat(1, 2)
	snapTolerance   = big.NewRat(100, snapToleranceInverse)
)

// parseMoney returns the cents of one non-NULL money column from its
// typeof() and text, exactly. A REAL within the snap tolerance of a cent is that cent.
func parseMoney(typ, text string) (int64, moneyFault) {
	switch typ {
	case "integer":
		return parseIntegerMoney(text)
	case "real":
		return parseRealMoney(text)
	default:
		return 0, moneyNotANumber
	}
}

// parseIntegerMoney reads an integer-stored money column: text is whole
// dollars with no fractional part, so cents is always dollars*100.
func parseIntegerMoney(text string) (int64, moneyFault) {
	dollars, err := strconv.ParseInt(text, 10, 64)
	if err != nil || dollars >= dollarBound || dollars <= -dollarBound {
		return 0, moneyTooLarge
	}
	return dollars * 100, moneyOK
}

// parseRealMoney reads a real-stored money column's text as SQLite renders a
// REAL: an optional "-", digits, and an optional "." with digits, or exponent form.
func parseRealMoney(text string) (int64, moneyFault) {
	unsigned := strings.TrimPrefix(text, "-")
	cents, fault := realCents(unsigned)
	if fault != moneyOK {
		return 0, fault
	}
	if unsigned != text {
		cents = -cents
	}
	return cents, moneyOK
}

// realCents returns the cents of an unsigned REAL text: exact for at most 2
// decimals, snapped to the nearest cent when the text is float residue of it.
func realCents(unsigned string) (int64, moneyFault) {
	text, fault := parseRealText(unsigned)
	if fault != moneyOK {
		return 0, fault
	}
	if text.hasExponent {
		return snappedCents(unsigned)
	}
	return plainRealCents(text, unsigned)
}

// realText is a REAL's unsigned text split at its decimal point.
type realText struct {
	intPart, fracPart string
	hasExponent       bool
}

// parseRealText checks the grammar of an unsigned REAL text, refusing infinity
// and any non-negative exponent as too large and malformed text as not a number.
func parseRealText(unsigned string) (realText, moneyFault) {
	if unsigned == "Inf" {
		return realText{}, moneyTooLarge
	}
	mantissa, hasExponent := unsigned, false
	if i := strings.IndexAny(unsigned, "eE"); i >= 0 {
		var exponent string
		mantissa, exponent, hasExponent = unsigned[:i], unsigned[i+1:], true
		if !strings.HasPrefix(exponent, "-") {
			return realText{}, moneyTooLarge
		}
		if exponent = exponent[1:]; exponent == "" || !allDigits(exponent) {
			return realText{}, moneyNotANumber
		}
	}
	intPart, fracPart, hasDot := strings.Cut(mantissa, ".")
	if intPart == "" || !allDigits(intPart) || !allDigits(fracPart) || (hasDot && fracPart == "") {
		return realText{}, moneyNotANumber
	}
	return realText{intPart: intPart, fracPart: fracPart, hasExponent: hasExponent}, moneyOK
}

// plainRealCents reads the cents of an exponent-free REAL text, snapping only
// when it carries more than 2 decimals.
func plainRealCents(text realText, unsigned string) (int64, moneyFault) {
	intVal, err := strconv.ParseInt(text.intPart, 10, 64)
	if err != nil || intVal >= realIntBound {
		return 0, moneyTooLarge
	}
	if len(text.fracPart) > 2 {
		return snappedCents(unsigned)
	}
	cents := intVal * 100
	if len(text.fracPart) >= 1 {
		cents += int64(text.fracPart[0]-'0') * 10
	}
	if len(text.fracPart) == 2 {
		cents += int64(text.fracPart[1] - '0')
	}
	return cents, moneyOK
}

// snappedCents snaps the unsigned decimal text to its cent, refusing a value
// at the REAL bound or beyond the snap tolerance.
func snappedCents(unsigned string) (int64, moneyFault) {
	dollars, ok := new(big.Rat).SetString(unsigned)
	if !ok {
		// After the grammar guards only a negative exponent beyond big.Rat's
		// range fails: a value below the tolerance.
		return 0, moneyOK
	}
	if dollars.Cmp(realIntBoundRat) >= 0 {
		return 0, moneyTooLarge
	}
	cents, withinTolerance := nearestCent(dollars)
	switch {
	case !withinTolerance:
		return 0, moneyPrecision
	case cents >= realIntBound*100:
		return 0, moneyTooLarge
	}
	return cents, moneyOK
}

// nearestCent returns the whole cents nearest dollars (below realIntBound) and
// whether dollars lies within the snap tolerance of them, compared exactly.
func nearestCent(dollars *big.Rat) (int64, bool) {
	scaled := new(big.Rat).Mul(dollars, hundred)
	nearest := new(big.Rat).Add(scaled, half)
	cents := new(big.Int).Quo(nearest.Num(), nearest.Denom())
	distance := new(big.Rat).Sub(scaled, new(big.Rat).SetInt(cents))
	within := distance.Abs(distance).Cmp(snapTolerance) <= 0
	return cents.Int64(), within
}

// allDigits reports whether s holds only ASCII digits; "" does.
func allDigits(s string) bool {
	return strings.Trim(s, "0123456789") == ""
}
