package duckstore

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/koblas/quarry/internal/store"
)

// previousCountsQuery counts the three tables a drop check compares and finds the earliest transaction date.
const previousCountsQuery = `SELECT
	(SELECT count(*) FROM transactions), (SELECT count(*) FROM splits), (SELECT count(*) FROM accounts),
	(SELECT min(date) FROM transactions)`

// reasonPreviousIncomplete names a previous store missing a table the drop check counts.
const reasonPreviousIncomplete = "its transactions, splits or accounts table is incomplete"

// ReadPrevious reports the row counts of the live store that a build would replace.
// An absent store is not found; an unreadable one fails with *store.OpenError.
func (s *Store) ReadPrevious(ctx context.Context) (store.PreviousImport, error) {
	path := s.Path()
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return store.PreviousImport{}, nil
	}
	db, err := s.openReadOnly(ctx, path)
	if err != nil {
		fault := openFault(path, err)
		if fault.Fault == store.OpenFaultMissing {
			return store.PreviousImport{}, nil
		}
		return store.PreviousImport{}, fault
	}
	defer func() { _ = db.Close() }()

	prev := store.PreviousImport{Found: true}
	err = db.QueryRows(ctx, previousCountsQuery, nil, func(scan func(dest ...any) error) error {
		// min(date) is NULL for a store without transactions.
		return scan(&prev.Transactions, &prev.Splits, &prev.Accounts, &prev.Earliest)
	})
	if err != nil {
		return store.PreviousImport{}, &store.OpenError{
			Fault: store.OpenFaultOther, Path: path, Reason: reasonPreviousIncomplete,
			Err: fmt.Errorf("count previous rows: %w", err),
		}
	}
	return prev, nil
}
