package importer

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/koblas/quarry/internal/store"
)

// coreDataEpoch is Core Data's reference date: a v9 TIMESTAMP column stores
// seconds relative to this instant, not the Unix epoch.
var coreDataEpoch = time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)

// coreDataToDate converts a v9 TIMESTAMP value (seconds since
// coreDataEpoch) to its UTC calendar date: quarry's date columns hold no
// time of day.
func coreDataToDate(seconds float64) time.Time {
	t := coreDataEpoch.Add(time.Duration(seconds * float64(time.Second)))
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// transactionIDFormat renders a transactions row's quarry id from its ZTRANSACTION.Z_PK.
const transactionIDFormat = "txn-%d"

// reconcileStatus names a ZRECONCILESTATUS code (NULL is uncleared); false for a code quarry does not map.
func reconcileStatus(code sql.NullInt64) (string, bool) {
	switch {
	case !code.Valid || code.Int64 == 0:
		return "uncleared", true
	case code.Int64 == 1:
		return "cleared", true
	case code.Int64 == 2:
		return "reconciled", true
	}
	return "", false
}

// dateLayout is the refusal subject date format ("2024-03-02").
const dateLayout = "2006-01-02"

// txnRef is what mapSplits needs about an imported transaction, without
// re-reading ZTRANSACTION: its quarry id, date and account name (for
// refusal subjects).
type txnRef struct {
	ID          string
	Date        time.Time
	AccountName string
}

// ZPOSTEDDATE/ZENTEREDDATE are cast to REAL: their declared type is
// TIMESTAMP, and the sqlite3 driver auto-converts a TIMESTAMP column to a
// Unix-epoch time.Time unless the query's own result type says otherwise.
// quarry needs the raw Core Data epoch-seconds value, so REAL is forced.
const transactionsQuery = `
SELECT t.Z_PK, t.ZACCOUNT, CAST(t.ZPOSTEDDATE AS REAL), CAST(t.ZENTEREDDATE AS REAL),
       typeof(t.ZAMOUNT), CAST(t.ZAMOUNT AS TEXT),
       t.ZRECONCILESTATUS, t.ZUSERPAYEE, t.ZNOTE, t.ZCHECKNUMBER,
       COALESCE(t.ZEXCLUDEFROMREPORTS, 0) <> 0
FROM ZTRANSACTION t
WHERE t.Z_ENT = ? AND COALESCE(t.ZDELETIONCOUNT, 0) = 0
ORDER BY COALESCE(t.ZENTEREDDATE, t.ZPOSTEDDATE), t.ZACCOUNT, t.Z_PK
`

// rawTransaction is one ZTRANSACTION row as transactionsQuery reads it, before mapping.
type rawTransaction struct {
	pk              int64
	account         sql.NullInt64
	posted, entered sql.NullFloat64
	amtType         string
	amtText         sql.NullString
	status, payee   sql.NullInt64
	note, cheque    sql.NullString
	excluded        bool
}

// mapTransactions reads every non-deleted transactionEntity row of ZTRANSACTION, skipping one not in an imported
// account; a row whose fields cannot be mapped is added to off and excluded.
func mapTransactions(
	ctx context.Context, src Source, transactionEntity int64,
	accounts map[int64]accountRef, existingPayees map[int64]bool, off *offenders,
) ([]store.Transaction, map[int64]txnRef, error) {
	var rows []store.Transaction
	refs := make(map[int64]txnRef)

	err := src.QueryRows(ctx, transactionsQuery, []any{transactionEntity}, func(scan func(dest ...any) error) error {
		r, err := scanTransaction(scan)
		if err != nil {
			return err
		}
		if !r.account.Valid {
			return nil
		}
		acct, ok := accounts[r.account.Int64] // a deleted, excluded or missing account was never imported
		if !ok {
			return nil
		}
		txn, ok := mapTransaction(r, acct, existingPayees, off)
		if !ok {
			return nil
		}
		rows = append(rows, txn)
		refs[r.pk] = txnRef{ID: txn.ID, Date: txn.Date, AccountName: acct.Name}
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("read transactions: %w", err)
	}
	return rows, refs, nil
}

// scanTransaction reads one transactionsQuery row.
func scanTransaction(scan func(dest ...any) error) (rawTransaction, error) {
	var r rawTransaction
	err := scan(&r.pk, &r.account, &r.posted, &r.entered, &r.amtType, &r.amtText, &r.status, &r.payee, &r.note, &r.cheque, &r.excluded)
	return r, err
}

// mapTransaction maps r, a row of acct, to a transaction, or adds it to off and returns false when a date, amount or
// reconcile status cannot be mapped.
func mapTransaction(r rawTransaction, acct accountRef, existingPayees map[int64]bool, off *offenders) (store.Transaction, bool) {
	date, hasDate := registerDate(r)
	cents, ok := transactionAmount(r, acct, date, hasDate, off)
	if !ok {
		return store.Transaction{}, false
	}
	status, ok := reconcileStatus(r.status)
	if !ok {
		off.add(offender{class: classTransactionStatus, reason: reasonTransactionStatus(date.Format(dateLayout), acct.Name, r.status.Int64), dated: true, date: date, account: acct.Name, sourceID: r.pk})
		return store.Transaction{}, false
	}
	return newTransaction(r, acct, date, cents, status, existingPayees), true
}

// registerDate is r's entered day, else its posted day; false when r has neither.
func registerDate(r rawTransaction) (time.Time, bool) {
	switch {
	case r.entered.Valid:
		return coreDataToDate(r.entered.Float64), true
	case r.posted.Valid:
		return coreDataToDate(r.posted.Float64), true
	}
	return time.Time{}, false
}

// transactionAmount returns r's amount in cents, or adds r to off and returns false when it has no date, or an amount
// that is missing, not a number, beyond the snap tolerance or too large.
func transactionAmount(r rawTransaction, acct accountRef, date time.Time, hasDate bool, off *offenders) (int64, bool) {
	dateStr := date.Format(dateLayout)
	if r.amtType == "null" {
		if !hasDate {
			off.add(offender{class: classMissingValue, reason: reasonTransactionNoDate(acct.Name, r.pk), name: acct.Name, sourceID: r.pk})
			return 0, false
		}
		off.add(offender{class: classMissingValue, reason: reasonTransactionNoAmount(dateStr, acct.Name), dated: true, date: date, account: acct.Name, sourceID: r.pk})
		return 0, false
	}

	cents, fault := parseMoney(r.amtType, r.amtText.String)
	if fault == moneyNotANumber {
		if hasDate {
			off.add(offender{class: classNotANumber, reason: reasonTransactionNotANumber(dateStr, acct.Name), dated: true, date: date, account: acct.Name, sourceID: r.pk})
		} else {
			off.add(offender{class: classNotANumber, reason: reasonTransactionNotANumberNoDate(acct.Name, r.pk), name: acct.Name, sourceID: r.pk})
		}
		return 0, false
	}
	if !hasDate {
		off.add(offender{class: classMissingValue, reason: reasonTransactionNoDate(acct.Name, r.pk), name: acct.Name, sourceID: r.pk})
		return 0, false
	}
	switch fault {
	case moneyPrecision:
		off.add(offender{class: classTransactionPrecision, reason: reasonTransactionPrecision(dateStr, acct.Name, r.amtText.String), dated: true, date: date, account: acct.Name, sourceID: r.pk})
		return 0, false
	case moneyTooLarge:
		off.add(offender{class: classTooLarge, reason: reasonTransactionTooLarge(dateStr, acct.Name, r.amtText.String), dated: true, date: date, account: acct.Name, sourceID: r.pk})
		return 0, false
	case moneyOK, moneyNotANumber: // moneyNotANumber returned above
	}
	return cents, true
}

// newTransaction builds the transaction for r, a row of acct already dated and parsed.
func newTransaction(r rawTransaction, acct accountRef, date time.Time, cents int64, status string, existingPayees map[int64]bool) store.Transaction {
	txn := store.Transaction{
		ID: fmt.Sprintf(transactionIDFormat, r.pk), SourceID: r.pk, AccountID: acct.ID, Date: date,
		Amount: cents, Currency: acct.Currency, Status: status, ExcludedFromReports: r.excluded,
	}
	if r.posted.Valid {
		postedDay := coreDataToDate(r.posted.Float64)
		txn.PostedDate = &postedDay
	}
	if r.payee.Valid && existingPayees[r.payee.Int64] { // a deleted or missing payee stores NULL
		pid := fmt.Sprintf("payee-%d", r.payee.Int64)
		txn.PayeeID = &pid
	}
	if r.note.Valid && r.note.String != "" {
		memo := r.note.String
		txn.Memo = &memo
	}
	if r.cheque.Valid && r.cheque.String != "" {
		num := r.cheque.String
		txn.ChequeNumber = &num
	}
	return txn
}
