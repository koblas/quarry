package importer

import (
	"time"

	"github.com/koblas/quarry/internal/store"
)

// minDropRows is the fewest rows a table must lose to count as dropped.
const minDropRows = 50

// maxEarliestShiftDays is the most days the earliest transaction may move later.
const maxEarliestShiftDays = 30

// checkDrop compares a build's counts and earliest transaction date (nil without transactions) with
// the store it would replace. Transactions, splits and accounts each fail when they lose more than a
// tenth of their previous rows and at least minDropRows; the earliest date fails when it moves more
// than maxEarliestShiftDays later. Without a previous store nothing is compared.
func checkDrop(prev store.PreviousImport, now store.Counts, earliestNow *time.Time) store.DropCheck {
	if !prev.Found {
		return store.DropCheck{}
	}
	check := store.DropCheck{Compared: true}
	for _, t := range []store.TableDrop{
		{Table: "transactions", Previous: prev.Transactions, Now: now.Transactions},
		{Table: "splits", Previous: prev.Splits, Now: now.Splits},
		{Table: "accounts", Previous: prev.Accounts, Now: now.Accounts},
	} {
		if lost := t.Previous - t.Now; lost*10 > t.Previous && lost >= minDropRows {
			check.Tables = append(check.Tables, t)
		}
	}
	if prev.Earliest != nil && earliestMovedLater(*prev.Earliest, earliestNow) {
		check.Earliest = &store.EarliestDrop{Previous: *prev.Earliest, Now: earliestNow}
	}
	return check
}

// earliestMovedLater reports whether now is more than maxEarliestShiftDays calendar days after
// previous, or absent.
func earliestMovedLater(previous time.Time, now *time.Time) bool {
	if now == nil {
		return true
	}
	// Truncate to UTC dates first: dividing a Sub by 24h miscounts across a DST change.
	p, n := utcDate(previous), utcDate(*now)
	return n.Sub(p) > maxEarliestShiftDays*24*time.Hour
}

func utcDate(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// earliestDate is the earliest transaction date, nil when there are no transactions.
func earliestDate(transactions []store.Transaction) *time.Time {
	var earliest *time.Time
	for i := range transactions {
		if d := transactions[i].Date; earliest == nil || d.Before(*earliest) {
			earliest = &transactions[i].Date
		}
	}
	return earliest
}
