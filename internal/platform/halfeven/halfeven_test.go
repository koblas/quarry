package halfeven_test

import (
	"math/big"
	"testing"

	"github.com/koblas/quarry/internal/platform/halfeven"
	"github.com/stretchr/testify/assert"
)

func Test_Round(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		value *big.Rat
		want  int64
	}{
		{name: "integer is unchanged", value: big.NewRat(7, 1), want: 7},
		{name: "zero", value: big.NewRat(0, 1), want: 0},
		{name: "below half rounds down", value: big.NewRat(24, 10), want: 2},
		{name: "above half rounds up", value: big.NewRat(26, 10), want: 3},
		{name: "tie after an even integer stays", value: big.NewRat(5, 2), want: 2},
		{name: "tie after an odd integer goes up", value: big.NewRat(7, 2), want: 4},
		{name: "tie at one half goes to zero", value: big.NewRat(1, 2), want: 0},
		{name: "negative tie goes to the even neighbour down", value: big.NewRat(-5, 2), want: -2},
		{name: "negative tie goes to the even neighbour up", value: big.NewRat(-7, 2), want: -4},
		{name: "negative non-tie", value: big.NewRat(-26, 10), want: -3},
		{name: "negative integer", value: big.NewRat(-9, 1), want: -9},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			got := halfeven.Round(c.value)

			assert.Equal(t, c.want, got.Int64())
		})
	}
}

func Test_Round_leaves_its_argument_unchanged(t *testing.T) {
	t.Parallel()
	value := big.NewRat(-7, 2)

	halfeven.Round(value)

	assert.Equal(t, "-7/2", value.String())
}
