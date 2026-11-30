package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/koblas/quarry/internal/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func Test_IsInvestmentAccount(t *testing.T) {
	cases := []struct {
		name        string
		accountType string
		want        bool
	}{
		{name: "brokerage is an investment account", accountType: "brokerage", want: true},
		{name: "retirement is an investment account", accountType: "retirement", want: true},
		{name: "chequing is not", accountType: "chequing", want: false},
		{name: "an empty type is not", accountType: "", want: false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, store.IsInvestmentAccount(c.accountType))
		})
	}
}

func Test_actions_are_the_thirteen_investment_transaction_actions(t *testing.T) {
	want := []string{
		"add_shares", "buy", "capital_gain_long", "capital_gain_short", "dividend", "interest",
		"margin_interest", "misc_expense", "misc_income", "reinvest_dividend", "remove_shares", "sell", "split",
	}

	got := store.Actions()

	assert.Equal(t, want, got)
	for _, action := range []string{
		store.ActionAddShares, store.ActionBuy, store.ActionCapitalGainLong, store.ActionCapitalGainShort,
		store.ActionDividend, store.ActionInterest, store.ActionMarginInterest, store.ActionMiscExpense,
		store.ActionMiscIncome, store.ActionReinvestDividend, store.ActionRemoveShares, store.ActionSell,
		store.ActionSplit,
	} {
		assert.Contains(t, got, action)
	}
}

func Test_actions_returns_a_fresh_slice(t *testing.T) {
	first := store.Actions()
	first[0] = "changed"

	assert.Equal(t, "add_shares", store.Actions()[0])
}

func Test_query_column_numeric(t *testing.T) {
	cases := []struct {
		name     string
		typeName string
		want     bool
	}{
		{name: "TINYINT", typeName: "TINYINT", want: true},
		{name: "SMALLINT", typeName: "SMALLINT", want: true},
		{name: "INTEGER", typeName: "INTEGER", want: true},
		{name: "BIGINT", typeName: "BIGINT", want: true},
		{name: "HUGEINT", typeName: "HUGEINT", want: true},
		{name: "BIGNUM", typeName: "BIGNUM", want: true},
		{name: "UTINYINT", typeName: "UTINYINT", want: true},
		{name: "USMALLINT", typeName: "USMALLINT", want: true},
		{name: "UINTEGER", typeName: "UINTEGER", want: true},
		{name: "UBIGINT", typeName: "UBIGINT", want: true},
		{name: "UHUGEINT", typeName: "UHUGEINT", want: true},
		{name: "FLOAT", typeName: "FLOAT", want: true},
		{name: "DOUBLE", typeName: "DOUBLE", want: true},
		{name: "DECIMAL", typeName: "DECIMAL(18,2)", want: true},
		{name: "a LIST of integers is not", typeName: "INTEGER[]", want: false},
		{name: "an ARRAY of integers is not", typeName: "INTEGER[2]", want: false},
		{name: "a LIST of DECIMALs is not", typeName: "DECIMAL(4,1)[]", want: false},
		{name: "VARCHAR is not", typeName: "VARCHAR", want: false},
		{name: "a STRUCT of an integer is not", typeName: `STRUCT("a" INTEGER)`, want: false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, store.QueryColumn{Type: c.typeName}.Numeric())
		})
	}
}

func Test_unprintable_value_error_names_the_column_and_its_type(t *testing.T) {
	err := &store.UnprintableValueError{Column: "doc", Type: "JSON"}

	assert.EqualError(t, err, `cannot print column "doc" of type JSON`)
}

func Test_query_error_reads_as_its_reason(t *testing.T) {
	err := &store.QueryError{Reason: "Binder Error: Referenced column \"x\" not found in FROM clause!"}

	assert.EqualError(t, err, "Binder Error: Referenced column \"x\" not found in FROM clause!")
}

var errDriverInterrupt = errors.New("interrupt error: interrupted")

func Test_InterruptedBy_reads_as_Interrupted_and_unwraps_to_the_context_error(t *testing.T) {
	cases := []struct {
		name  string
		end   func(t *testing.T) context.Context
		cause error
		other error
	}{
		{name: "a cancelled context", end: cancelledContext, cause: context.Canceled, other: context.DeadlineExceeded},
		{name: "an expired deadline", end: expiredContext, cause: context.DeadlineExceeded, other: context.Canceled},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := store.InterruptedBy(c.end(t), errDriverInterrupt)

			assert.Equal(t, store.Interrupted(errDriverInterrupt).Error(), err.Error())
			require.ErrorIs(t, err, store.ErrQueryInterrupted)
			require.ErrorIs(t, err, errDriverInterrupt)
			require.ErrorIs(t, err, c.cause)
			require.NotErrorIs(t, err, c.other)
		})
	}
}

func cancelledContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	return ctx
}

func expiredContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithDeadline(t.Context(), time.Unix(0, 0))
	t.Cleanup(cancel)
	return ctx
}

func Test_SpendingGroups_lists_every_grouping_in_by_order(t *testing.T) {
	groups := store.SpendingGroups()

	assert.Equal(t, []store.SpendingGroup{store.SpendByCategory, store.SpendByPayee, store.SpendByTag, store.SpendByMonth}, groups)
}

func Test_SpendingGroup_names_each_grouping_by_its_flag_word(t *testing.T) {
	cases := []struct {
		name  string
		group store.SpendingGroup
		want  string
	}{
		{name: "category", group: store.SpendByCategory, want: "category"},
		{name: "payee", group: store.SpendByPayee, want: "payee"},
		{name: "tag", group: store.SpendByTag, want: "tag"},
		{name: "month", group: store.SpendByMonth, want: "month"},
		{name: "past the last grouping", group: store.SpendingGroup(4), want: ""},
		{name: "below the first grouping", group: store.SpendingGroup(-1), want: ""},
	}

	for _, c := range cases {
		t.Run(c.name+" is the word", func(t *testing.T) {
			assert.Equal(t, c.want, c.group.String())
		})
	}
}

func Test_CashFlowPeriods_lists_every_period_in_by_order(t *testing.T) {
	periods := store.CashFlowPeriods()

	assert.Equal(t, []store.CashFlowPeriod{store.CashFlowByMonth, store.CashFlowByYear}, periods)
}

func Test_CashFlowPeriod_names_each_period_by_its_flag_word(t *testing.T) {
	cases := []struct {
		name   string
		period store.CashFlowPeriod
		want   string
	}{
		{name: "month", period: store.CashFlowByMonth, want: "month"},
		{name: "year", period: store.CashFlowByYear, want: "year"},
		{name: "past the last period", period: store.CashFlowPeriod(2), want: ""},
		{name: "below the first period", period: store.CashFlowPeriod(-1), want: ""},
	}

	for _, c := range cases {
		t.Run(c.name+" is the word", func(t *testing.T) {
			assert.Equal(t, c.want, c.period.String())
		})
	}
}

func Test_ParseSpendingGroup_reads_each_flag_word_back_and_reports_a_miss(t *testing.T) {
	for _, group := range store.SpendingGroups() {
		t.Run(group.String()+" is read back", func(t *testing.T) {
			got, ok := store.ParseSpendingGroup(group.String())

			assert.True(t, ok)
			assert.Equal(t, group, got)
		})
	}

	for _, name := range []string{"", "week", "Category", "category "} {
		t.Run("a miss on "+name, func(t *testing.T) {
			got, ok := store.ParseSpendingGroup(name)

			assert.False(t, ok)
			assert.Equal(t, store.SpendingGroup(0), got)
		})
	}
}

func Test_ParseCashFlowPeriod_reads_each_flag_word_back_and_reports_a_miss(t *testing.T) {
	for _, period := range store.CashFlowPeriods() {
		t.Run(period.String()+" is read back", func(t *testing.T) {
			got, ok := store.ParseCashFlowPeriod(period.String())

			assert.True(t, ok)
			assert.Equal(t, period, got)
		})
	}

	for _, name := range []string{"", "week", "Month", "year "} {
		t.Run("a miss on "+name, func(t *testing.T) {
			got, ok := store.ParseCashFlowPeriod(name)

			assert.False(t, ok)
			assert.Equal(t, store.CashFlowPeriod(0), got)
		})
	}
}

func Test_Validation_fails_when_a_share_count_differs(t *testing.T) {
	v := store.Validation{Shares: store.ShareCheck{Checked: 1, Mismatched: []store.ShareMismatch{{AccountID: "acct-1", SecurityID: "sec-1", Quarry: 1, Quicken: 2}}}}

	assert.True(t, v.Failed())
}

func Test_Validation_fails_when_any_one_check_alone_found_a_mismatch(t *testing.T) {
	cases := map[string]store.Validation{
		"balance": {Balances: store.BalanceCheck{Mismatched: []store.BalanceMismatch{{ID: "a"}}}},
		"split":   {Splits: store.SplitCheck{Mismatched: []store.SplitMismatch{{ID: "t"}}}},
		"drop":    {Drop: store.DropCheck{Compared: true, Tables: []store.TableDrop{{Table: "transactions"}}}},
	}
	for name, v := range cases {
		t.Run(name, func(t *testing.T) {
			assert.True(t, v.Failed())
		})
	}
}

func Test_Validation_Failed_skips_only_an_accepted_drop(t *testing.T) {
	tables := []store.TableDrop{{Table: "transactions", Previous: 1000, Now: 800}}
	earliest := &store.EarliestDrop{Previous: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)}
	balance := store.BalanceCheck{Mismatched: []store.BalanceMismatch{{ID: "a"}}}
	split := store.SplitCheck{Mismatched: []store.SplitMismatch{{ID: "t"}}}
	share := store.ShareCheck{Mismatched: []store.ShareMismatch{{AccountID: "a"}}}
	cases := []struct {
		name string
		v    store.Validation
		want bool
	}{
		{"drop alone", store.Validation{Drop: store.DropCheck{Tables: tables}}, true},
		{"earliest alone", store.Validation{Drop: store.DropCheck{Earliest: earliest}}, true},
		{"accepted drop", store.Validation{Drop: store.DropCheck{Tables: tables, Earliest: earliest, Accepted: true}}, false},
		{"accepted drop with balance", store.Validation{Balances: balance, Drop: store.DropCheck{Tables: tables, Accepted: true}}, true},
		{"accepted drop with split", store.Validation{Splits: split, Drop: store.DropCheck{Tables: tables, Accepted: true}}, true},
		{"accepted drop with share", store.Validation{Shares: share, Drop: store.DropCheck{Tables: tables, Accepted: true}}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, c.v.Failed())
		})
	}
}

func Test_Validation_passes_when_every_share_count_matches(t *testing.T) {
	v := store.Validation{Shares: store.ShareCheck{Checked: 2}}

	assert.False(t, v.Failed())
}
