// Package halfeven rounds exact rationals to integers, a tie going to the
// even neighbour, so importer and store agree on every rounded unit.
package halfeven

import "math/big"

// Round returns the integer nearest value; a tie goes to the even neighbour and
// a negative value rounds as its magnitude does, mirrored.
func Round(value *big.Rat) *big.Int {
	magnitude := new(big.Rat).Abs(value)
	rounded, remainder := new(big.Int).QuoRem(magnitude.Num(), magnitude.Denom(), new(big.Int))
	switch remainder.Lsh(remainder, 1).Cmp(magnitude.Denom()) {
	case 1:
		rounded.Add(rounded, big.NewInt(1))
	case 0:
		if rounded.Bit(0) == 1 {
			rounded.Add(rounded, big.NewInt(1))
		}
	}
	if value.Sign() < 0 {
		rounded.Neg(rounded)
	}
	return rounded
}
