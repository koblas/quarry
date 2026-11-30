package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/koblas/quarry/internal/quicken/v9/v9fixture"
	"github.com/koblas/quarry/internal/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dropBundle is a Quicken file of one active account holding n unreconciled
// one-split transactions.
func dropBundle(t *testing.T, home string, n int) v9fixture.Bundle {
	t.Helper()
	posted := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	b := v9fixture.NewBuilder()
	account := b.Account(v9fixture.AccountRow{Name: "Chequing", Type: "CHECKING", Currency: "CAD", Active: true})
	for range n {
		pk := b.Transaction(v9fixture.TransactionRow{Account: account, Amount: "1.00", PostedDate: &posted})
		b.Entry(v9fixture.EntryRow{Parent: pk, Amount: "1.00"})
	}
	return b.WriteBundle(t, filepath.Join(home, "Documents"))
}

func Test_run_sync_refuses_when_transactions_fell_by_more_than_10_percent_since_the_previous_import(t *testing.T) {
	t.Parallel()
	home := newTestHome(t)
	storePath := storePathUnder(home)
	// 1,000 transactions, 800 of them split, so only the transaction count falls.
	txns := make([]chargeTxn, 0, 1000)
	for i := range 1000 {
		tx := chargeTxn{id: strconv.Itoa(i), account: "acct-1", currency: "CAD", day: day(2026, time.March, 1)}
		if i < 800 {
			tx.splits = []chargeSplit{{cents: 100}}
		}
		txns = append(txns, tx)
	}
	replaceStore(t, home, chargeRows([]store.Account{chequingAccount("acct-1", 1)}, txns...))
	before, err := os.ReadFile(storePath)
	require.NoError(t, err)
	bundle := dropBundle(t, home, 800)

	exitCode, stdout, stderr := runCaptureIn(context.Background(), home, []string{"sync", "--quicken", bundle.Dir})

	assert.Equal(t, 1, exitCode)
	snapshotPath := onlyFileWithSuffix(t, filepath.Join(home, "Library", "Application Support", "quarry", "snapshots"), ".sqlite")
	assert.Contains(t, stdout.String(), fmt.Sprintf("%-10s%s\n", "Drop", "TOO LARGE since the previous import"))
	assert.Contains(t, stdout.String(), "  ! transactions  previous 1,000  now 800  fell 200 (20.0%)\n")
	assert.Equal(t,
		"quarry: validation failed: transactions fell by more than 10% since the previous import; "+
			abbreviated(t, storePath, home)+" was not changed; each difference is listed on stdout; "+
			"if that data was removed in Quicken on purpose, run quarry sync --from "+snapshotID(snapshotPath)+
			" --accept-drop; otherwise restore it in Quicken and run quarry sync\n",
		stderr.String())
	after, err := os.ReadFile(storePath)
	require.NoError(t, err)
	assert.Equal(t, before, after)
}

// previousStoreOf seeds home's store with n transactions, of which the first split of them carry one split each.
func previousStoreOf(t *testing.T, home string, n, split int) {
	t.Helper()
	txns := make([]chargeTxn, 0, n)
	for i := range n {
		tx := chargeTxn{id: strconv.Itoa(i), account: "acct-1", currency: "CAD", day: day(2026, time.March, 1)}
		if i < split {
			tx.splits = []chargeSplit{{cents: 100}}
		}
		txns = append(txns, tx)
	}
	replaceStore(t, home, chargeRows([]store.Account{chequingAccount("acct-1", 1)}, txns...))
}

// dropBundleOn is dropBundle with every transaction posted on posted.
func dropBundleOn(t *testing.T, home string, n int, posted time.Time) v9fixture.Bundle {
	t.Helper()
	b := v9fixture.NewBuilder()
	account := b.Account(v9fixture.AccountRow{Name: "Chequing", Type: "CHECKING", Currency: "CAD", Active: true})
	for range n {
		pk := b.Transaction(v9fixture.TransactionRow{Account: account, Amount: "1.00", PostedDate: &posted})
		b.Entry(v9fixture.EntryRow{Parent: pk, Amount: "1.00"})
	}
	return b.WriteBundle(t, filepath.Join(home, "Documents"))
}

// previousStoreFrom is previousStoreOf with every transaction dated on.
func previousStoreFrom(t *testing.T, home string, n, split int, on time.Time) {
	t.Helper()
	txns := make([]chargeTxn, 0, n)
	for i := range n {
		tx := chargeTxn{id: strconv.Itoa(i), account: "acct-1", currency: "CAD", day: on}
		if i < split {
			tx.splits = []chargeSplit{{cents: 100}}
		}
		txns = append(txns, tx)
	}
	replaceStore(t, home, chargeRows([]store.Account{chequingAccount("acct-1", 1)}, txns...))
}

func Test_run_sync_refuses_when_the_earliest_transaction_moved_more_than_30_days_later(t *testing.T) {
	t.Parallel()
	home := newTestHome(t)
	storePath := storePathUnder(home)
	// Counts are unchanged, so only the earliest date fails.
	previousStoreFrom(t, home, 60, 60, day(2026, time.March, 1))
	before, err := os.ReadFile(storePath)
	require.NoError(t, err)
	bundle := dropBundleOn(t, home, 60, day(2026, time.April, 1))

	exitCode, stdout, stderr := runCaptureIn(context.Background(), home, []string{"sync", "--quicken", bundle.Dir})

	assert.Equal(t, 1, exitCode)
	snapshotPath := onlyFileWithSuffix(t, filepath.Join(home, "Library", "Application Support", "quarry", "snapshots"), ".sqlite")
	assert.Contains(t, stdout.String(), fmt.Sprintf("%-10s%s\n", "Drop", "TOO LARGE since the previous import"))
	assert.Contains(t, stdout.String(), "  ! earliest transaction  previous 2026-03-01  now 2026-04-01  later by 31 days\n")
	assert.Equal(t,
		"quarry: validation failed: the earliest transaction moved from 2026-03-01 to 2026-04-01; "+
			abbreviated(t, storePath, home)+" was not changed; each difference is listed on stdout; "+
			"if that data was removed in Quicken on purpose, run quarry sync --from "+snapshotID(snapshotPath)+
			" --accept-drop; otherwise restore it in Quicken and run quarry sync\n",
		stderr.String())
	after, err := os.ReadFile(storePath)
	require.NoError(t, err)
	assert.Equal(t, before, after)
}

func Test_run_sync_passes_when_the_earliest_transaction_moved_30_days_later(t *testing.T) {
	t.Parallel()
	home := newTestHome(t)
	previousStoreFrom(t, home, 60, 60, day(2026, time.March, 1))
	bundle := dropBundleOn(t, home, 60, day(2026, time.March, 31))

	exitCode, stdout, stderr := runCaptureIn(context.Background(), home, []string{"sync", "--quicken", bundle.Dir})

	require.Equal(t, 0, exitCode, stderr.String())
	assert.Contains(t, stdout.String(), "Drop      none since the previous import\n")
}

func Test_run_sync_refuses_an_import_with_no_transactions_where_the_previous_had_some(t *testing.T) {
	t.Parallel()
	home := newTestHome(t)
	storePath := storePathUnder(home)
	// Under 50 transactions, so the counts alone would not fail.
	previousStoreFrom(t, home, 10, 10, day(2026, time.March, 1))
	before, err := os.ReadFile(storePath)
	require.NoError(t, err)
	bundle := dropBundleOn(t, home, 0, day(2026, time.March, 1))

	exitCode, stdout, stderr := runCaptureIn(context.Background(), home, []string{"sync", "--quicken", bundle.Dir})

	assert.Equal(t, 1, exitCode)
	assert.Contains(t, stdout.String(), "  ! earliest transaction  previous 2026-03-01  now none\n")
	assert.Contains(t, stderr.String(), "the import has no transactions, where the previous one started 2026-03-01")
	after, err := os.ReadFile(storePath)
	require.NoError(t, err)
	assert.Equal(t, before, after)
}

func Test_run_sync_passes_when_rows_grow_and_the_earliest_date_moves_earlier(t *testing.T) {
	t.Parallel()
	home := newTestHome(t)
	previousStoreFrom(t, home, 60, 60, day(2026, time.March, 1))
	bundle := dropBundleOn(t, home, 80, day(2026, time.February, 1))

	exitCode, stdout, stderr := runCaptureIn(context.Background(), home, []string{"sync", "--quicken", bundle.Dir})

	require.Equal(t, 0, exitCode, stderr.String())
	assert.Contains(t, stdout.String(), "Drop      none since the previous import\n")
}

func Test_run_sync_from_an_older_snapshot_refuses_the_same_drop(t *testing.T) {
	t.Parallel()
	home := newTestHome(t)
	storePath := storePathUnder(home)
	previousStoreOf(t, home, 1000, 800)
	bundle := dropBundle(t, home, 800)
	firstCode, _, _ := runCaptureIn(context.Background(), home, []string{"sync", "--quicken", bundle.Dir})
	require.Equal(t, 1, firstCode)
	id := soleSnapshotIDUnder(t, home)
	before, err := os.ReadFile(storePath)
	require.NoError(t, err)

	exitCode, stdout, stderr := runSyncFrom(t, home, id)

	assert.Equal(t, 1, exitCode)
	assert.Contains(t, stdout, "Drop      TOO LARGE since the previous import\n")
	assert.Contains(t, stderr, "validation failed: transactions fell by more than 10% since the previous import; ")
	assert.Contains(t, stderr, "run quarry sync --from "+id+" --accept-drop")
	after, err := os.ReadFile(storePath)
	require.NoError(t, err)
	assert.Equal(t, before, after)
}

func Test_run_sync_says_the_drop_was_not_checked_on_a_first_sync(t *testing.T) {
	t.Parallel()
	home := newTestHome(t)
	bundle := dropBundle(t, home, 3)

	exitCode, stdout, stderr := runCaptureIn(context.Background(), home, []string{"sync", "--quicken", bundle.Dir})

	require.Equal(t, 0, exitCode, stderr.String())
	assert.Contains(t, stdout.String(), "Drop      not checked: no previous store\n")
}

func Test_run_sync_skips_the_drop_check_with_a_warning_when_the_previous_store_cannot_be_read(t *testing.T) {
	t.Parallel()
	home := newTestHome(t)
	syncBundleIn(t, home, writeNamedAccountBundle(t, filepath.Join(home, "DocumentsA"), "Savings"))
	require.NoError(t, os.WriteFile(storePathUnder(home), []byte("this is not a database"), 0o600))
	bundle := dropBundle(t, home, 3)

	exitCode, stdout, stderr := runCaptureIn(context.Background(), home, []string{"sync", "--quicken", bundle.Dir})

	require.Equal(t, 0, exitCode, stderr.String())
	assert.Contains(t, stdout.String(), fmt.Sprintf("%-10s%s\n", "Drop", "not checked: the previous store could not be read"))
	assert.Equal(t,
		"quarry: warning: "+combinedCarryWarning+"\n"+
			"quarry: warning: cannot compare this import with the previous store (the file is not a DuckDB database); the drop check was skipped\n",
		stderr.String())
}

func Test_run_sync_from_the_refused_snapshot_with_accept_drop_rebuilds_the_store(t *testing.T) {
	t.Parallel()
	home := newTestHome(t)
	previousStoreOf(t, home, 1000, 800)
	bundle := dropBundle(t, home, 800)
	firstCode, _, _ := runCaptureIn(context.Background(), home, []string{"sync", "--quicken", bundle.Dir})
	require.Equal(t, 1, firstCode)
	id := soleSnapshotIDUnder(t, home)

	exitCode, stdout, stderr := runCaptureIn(context.Background(), home, []string{"sync", "--from", id, "--accept-drop"})

	require.Equal(t, 0, exitCode, stderr.String())
	assert.Contains(t, stdout.String(), fmt.Sprintf("%-10s%s\n", "Drop", "ACCEPTED since the previous import (--accept-drop)"))
	assert.Contains(t, stdout.String(), "  ! transactions  previous 1,000  now 800  fell 200 (20.0%)\n")
	assert.Equal(t, []string{"800"}, storeTextRows(t, home, "SELECT CAST(count(*) AS VARCHAR) FROM transactions"))
	assert.Equal(t, []string{"true"},
		storeTextRows(t, home, "SELECT CAST(drop_accepted AS VARCHAR) FROM import_runs ORDER BY started_at DESC LIMIT 1"))
}

func Test_run_sync_passes_a_drop_of_exactly_10_percent(t *testing.T) {
	t.Parallel()
	home := newTestHome(t)
	previousStoreOf(t, home, 1000, 900)
	bundle := dropBundle(t, home, 900)

	exitCode, stdout, stderr := runCaptureIn(context.Background(), home, []string{"sync", "--quicken", bundle.Dir})

	require.Equal(t, 0, exitCode, stderr.String())
	assert.Contains(t, stdout.String(), "Drop      none since the previous import\n")
}
