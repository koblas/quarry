package importer

import (
	"testing"
	"time"

	"github.com/koblas/quarry/internal/store"
	"github.com/stretchr/testify/assert"
)

func Test_check_drop(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		prev store.PreviousImport
		now  store.Counts
		want []store.TableDrop
	}{
		{name: "exactly 10% passes", prev: store.PreviousImport{Found: true, Transactions: 1000}, now: store.Counts{Transactions: 900}},
		{
			name: "past 10% fails", prev: store.PreviousImport{Found: true, Transactions: 1000}, now: store.Counts{Transactions: 899},
			want: []store.TableDrop{{Table: "transactions", Previous: 1000, Now: 899}},
		},
		{name: "49 rows lost of 400 passes the floor", prev: store.PreviousImport{Found: true, Transactions: 400}, now: store.Counts{Transactions: 351}},
		{
			name: "50 rows lost of 400 fails", prev: store.PreviousImport{Found: true, Transactions: 400}, now: store.Counts{Transactions: 350},
			want: []store.TableDrop{{Table: "transactions", Previous: 400, Now: 350}},
		},
		{
			name: "splits alone", prev: store.PreviousImport{Found: true, Splits: 1000}, now: store.Counts{Splits: 500},
			want: []store.TableDrop{{Table: "splits", Previous: 1000, Now: 500}},
		},
		{
			name: "accounts alone", prev: store.PreviousImport{Found: true, Accounts: 1000}, now: store.Counts{Accounts: 500},
			want: []store.TableDrop{{Table: "accounts", Previous: 1000, Now: 500}},
		},
		{
			name: "all three in table order",
			prev: store.PreviousImport{Found: true, Transactions: 1000, Splits: 1000, Accounts: 1000},
			now:  store.Counts{},
			want: []store.TableDrop{
				{Table: "transactions", Previous: 1000}, {Table: "splits", Previous: 1000}, {Table: "accounts", Previous: 1000},
			},
		},
		{name: "increase passes", prev: store.PreviousImport{Found: true, Transactions: 1000}, now: store.Counts{Transactions: 2000}},
		{name: "previous zero passes", prev: store.PreviousImport{Found: true}, now: store.Counts{}},
		{
			name: "categories payees and tags are not checked",
			prev: store.PreviousImport{Found: true}, now: store.Counts{},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			got := checkDrop(c.prev, c.now, nil)

			assert.True(t, got.Compared)
			assert.Equal(t, c.want, got.Tables)
		})
	}
}

func Test_check_drop_compares_nothing_without_a_previous_store(t *testing.T) {
	t.Parallel()
	earliest := day(2026, 3, 1)

	got := checkDrop(store.PreviousImport{Transactions: 1000, Earliest: &earliest}, store.Counts{}, nil)

	assert.Equal(t, store.DropCheck{}, got)
}

func day(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func Test_check_drop_earliest_date(t *testing.T) {
	t.Parallel()
	prevDate := day(2026, 3, 1)
	later30, later31, earlier := day(2026, 3, 31), day(2026, 4, 1), day(2026, 2, 1)
	// 20:00 on 31 March at UTC-8 is 1 April in UTC: 31 days, though the local date says 30.
	zone := time.FixedZone("west", -8*3600)
	sameDayLocal := time.Date(2026, 3, 31, 20, 0, 0, 0, zone)
	cases := []struct {
		name string
		prev store.PreviousImport
		now  store.Counts
		date *time.Time
		want *store.EarliestDrop
	}{
		{name: "30 days later passes", prev: store.PreviousImport{Found: true, Earliest: &prevDate}, date: &later30},
		{
			name: "31 days later fails", prev: store.PreviousImport{Found: true, Earliest: &prevDate}, date: &later31,
			want: &store.EarliestDrop{Previous: prevDate, Now: &later31},
		},
		{name: "earlier passes", prev: store.PreviousImport{Found: true, Earliest: &prevDate}, date: &earlier},
		{
			name: "no transactions now fails", prev: store.PreviousImport{Found: true, Earliest: &prevDate},
			want: &store.EarliestDrop{Previous: prevDate},
		},
		{name: "previous without transactions skips", prev: store.PreviousImport{Found: true}},
		{
			name: "counts grow and the date moves earlier passes",
			prev: store.PreviousImport{Found: true, Transactions: 100, Earliest: &prevDate},
			now:  store.Counts{Transactions: 500}, date: &earlier,
		},
		{
			name: "compares UTC dates", prev: store.PreviousImport{Found: true, Earliest: &prevDate}, date: &sameDayLocal,
			want: &store.EarliestDrop{Previous: prevDate, Now: &sameDayLocal},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			got := checkDrop(c.prev, c.now, c.date)

			assert.Equal(t, c.want, got.Earliest)
		})
	}
}

func Test_earliest_date_is_the_minimum_transaction_date(t *testing.T) {
	t.Parallel()
	txns := []store.Transaction{{Date: day(2026, 5, 1)}, {Date: day(2026, 3, 1)}, {Date: day(2026, 4, 1)}}

	got := earliestDate(txns)

	assert.Equal(t, day(2026, 3, 1), *got)
	assert.Nil(t, earliestDate(nil))
}
