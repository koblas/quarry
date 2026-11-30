package duckstore_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/koblas/quarry/internal/store"
	"github.com/koblas/quarry/internal/store/duckstore"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func Test_read_previous_finds_nothing_when_no_store_exists(t *testing.T) {
	t.Parallel()
	st := duckstore.New(t.TempDir(), failingOpener(errNoStoreToOpen))

	prev, err := st.ReadPrevious(t.Context())

	require.NoError(t, err)
	assert.Equal(t, store.PreviousImport{}, prev)
}

func Test_read_previous_finds_nothing_when_the_store_vanishes_before_it_is_opened(t *testing.T) {
	t.Parallel()
	st := newBuiltStore(t)
	built, err := st.ReadPrevious(t.Context())
	require.NoError(t, err)
	require.True(t, built.Found)
	require.NoError(t, os.Remove(st.Path()))

	prev, err := st.ReadPrevious(t.Context())

	require.NoError(t, err)
	assert.Equal(t, store.PreviousImport{}, prev)
}

func Test_read_previous_finds_nothing_when_the_store_vanishes_between_the_stat_and_the_open(t *testing.T) {
	t.Parallel()
	st := duckstore.New(t.TempDir(), duckstore.WithOpenReadOnly(func(_ context.Context, path string) (duckstore.ReadDB, error) {
		_ = os.Remove(path)
		return nil, errNoStoreToOpen
	}))
	require.NoError(t, os.WriteFile(st.Path(), []byte("x"), 0o600))

	prev, err := st.ReadPrevious(t.Context())

	require.NoError(t, err)
	assert.Equal(t, store.PreviousImport{}, prev)
}

func Test_read_previous_counts_transactions_splits_and_accounts_closed_ones_included(t *testing.T) {
	t.Parallel()
	rows := minimalRows()
	closed := account("acct-2", 2, "Old", "chequing", "CAD")
	closed.Closed = true
	rows.Accounts = append(rows.Accounts, closed)
	dir := t.TempDir()
	_, err := duckstore.New(dir).Replace(t.Context(), rows)
	require.NoError(t, err)

	prev, err := duckstore.New(dir).ReadPrevious(t.Context())

	require.NoError(t, err)
	earliest := time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC)
	assert.Equal(t, store.PreviousImport{Found: true, Transactions: 1, Splits: 2, Accounts: 2, Earliest: &earliest}, prev)
}

func Test_read_previous_reads_the_earliest_transaction_date(t *testing.T) {
	t.Parallel()
	rows := minimalRows()
	rows.Transactions = append(rows.Transactions, transaction("txn-0", "acct-1", day(2026, time.January, 5), 100))
	dir := t.TempDir()
	_, err := duckstore.New(dir).Replace(t.Context(), rows)
	require.NoError(t, err)

	prev, err := duckstore.New(dir).ReadPrevious(t.Context())

	require.NoError(t, err)
	require.NotNil(t, prev.Earliest)
	assert.True(t, prev.Earliest.Equal(day(2026, time.January, 5)), "earliest %v", prev.Earliest)
}

func Test_read_previous_leaves_the_earliest_date_empty_for_a_store_without_transactions(t *testing.T) {
	t.Parallel()
	rows := minimalRows()
	rows.Transactions, rows.Splits, rows.SplitTags, rows.Transfers = nil, nil, nil, nil
	dir := t.TempDir()
	_, err := duckstore.New(dir).Replace(t.Context(), rows)
	require.NoError(t, err)

	prev, err := duckstore.New(dir).ReadPrevious(t.Context())

	require.NoError(t, err)
	assert.True(t, prev.Found)
	assert.Nil(t, prev.Earliest)
}

func Test_read_previous_closes_the_store_it_opened(t *testing.T) {
	t.Parallel()
	spy := &spyReadDB{}
	st := newBuiltStore(t, spyOpener(spy))

	_, err := st.ReadPrevious(t.Context())

	require.NoError(t, err)
	assert.Equal(t, 1, spy.closes)
}

func Test_read_previous_refuses_a_store_it_cannot_read(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		newStore  func(t *testing.T) *duckstore.Store
		wantFault store.OpenFault
	}{
		{
			name: "a file that is not a database",
			newStore: func(t *testing.T) *duckstore.Store {
				t.Helper()
				dir := t.TempDir()
				require.NoError(t, os.WriteFile(filepath.Join(dir, duckstore.FileName), []byte("text\n"), 0o600))
				return duckstore.New(dir)
			},
			wantFault: store.OpenFaultNotDuckDB,
		},
		{
			name: "a file another program holds open for writing",
			newStore: func(t *testing.T) *duckstore.Store {
				t.Helper()
				return newBuiltStore(t, failingOpener(driverIOError(`IO Error: Could not set lock on file "x.duckdb": `+
					`Conflicting lock is held in /usr/local/bin/quarry (PID 42) by user dave.`)))
			},
			wantFault: store.OpenFaultLocked,
		},
		{
			name: "a store missing a checked table",
			newStore: func(t *testing.T) *duckstore.Store {
				t.Helper()
				return newStoreFile(t, `CREATE TABLE transactions (id BIGINT); CREATE TABLE splits (id BIGINT);`)
			},
			wantFault: store.OpenFaultOther,
		},
		{
			name: "a read that fails after the open",
			newStore: func(t *testing.T) *duckstore.Store {
				t.Helper()
				return newBuiltStore(t, spyOpener(&spyReadDB{queryFault: ioFault("count")}))
			},
			wantFault: store.OpenFaultOther,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			st := c.newStore(t)

			prev, err := st.ReadPrevious(t.Context())

			var openErr *store.OpenError
			require.ErrorAs(t, err, &openErr)
			assert.Equal(t, c.wantFault, openErr.Fault)
			assert.Equal(t, st.Path(), openErr.Path)
			assert.False(t, prev.Found)
		})
	}
}
