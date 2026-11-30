package importer

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/koblas/quarry/internal/store"
)

const entriesQuery = `
SELECT e.Z_PK, e.ZPARENT, typeof(e.ZAMOUNT), CAST(e.ZAMOUNT AS TEXT), e.ZCATEGORYTAG, e.ZNOTE,
       e.ZQUICKENID, e.ZTRANSFER
FROM ZCASHFLOWTRANSACTIONENTRY e
WHERE COALESCE(e.ZDELETIONCOUNT, 0) = 0
ORDER BY e.ZPARENT, e.Z_PK
`

// mapSplits reads every non-deleted entry into a split of txns (register and investment cash rows); an entry
// under no such transaction is skipped and its category noted in refs, an unreadable amount goes to off.
func mapSplits(
	ctx context.Context, src Source, txns map[int64]txnRef, existingCategories, uncategorized map[int64]bool, refs *categoryRefs, off *offenders,
) ([]store.Split, []transferLink, map[int64]string, error) {
	var rows []store.Split
	var links []transferLink
	ids := make(map[int64]string)

	err := src.QueryRows(ctx, entriesQuery, nil, func(scan func(dest ...any) error) error {
		r, err := scanEntry(scan)
		if err != nil {
			return err
		}
		if !r.parent.Valid {
			refs.add(r.category)
			return nil
		}
		txn, ok := txns[r.parent.Int64]
		if !ok {
			refs.add(r.category)
			return nil
		}
		cents, ok := splitAmount(r, txn, off)
		if !ok {
			return nil
		}
		split := newSplit(r, txn, cents, existingCategories, uncategorized)
		rows = append(rows, split)
		links = append(links, transferLink{quickenID: r.quickenID, link: r.transfer.String}) // links[i] belongs to rows[i]
		ids[r.pk] = split.ID
		return nil
	})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("read splits: %w", err)
	}
	return rows, links, ids, nil
}

// rawEntry is one ZCASHFLOWTRANSACTIONENTRY row as entriesQuery reads it, before mapping.
type rawEntry struct {
	pk                  int64
	parent              sql.NullInt64
	amtType             string
	amtText             sql.NullString
	category, quickenID sql.NullInt64
	note, transfer      sql.NullString
}

// scanEntry reads one entriesQuery row.
func scanEntry(scan func(dest ...any) error) (rawEntry, error) {
	var r rawEntry
	err := scan(&r.pk, &r.parent, &r.amtType, &r.amtText, &r.category, &r.note, &r.quickenID, &r.transfer)
	return r, err
}

// splitAmount returns r's amount in cents, or adds r to off and returns false when it is missing, not a number,
// beyond the snap tolerance or too large.
func splitAmount(r rawEntry, txn txnRef, off *offenders) (int64, bool) {
	dateStr := txn.Date.Format(dateLayout)
	if r.amtType == "null" {
		off.add(offender{class: classMissingValue, reason: reasonSplitNoAmount(dateStr, txn.AccountName), dated: true, date: txn.Date, account: txn.AccountName, sourceID: r.pk})
		return 0, false
	}
	cents, fault := parseMoney(r.amtType, r.amtText.String)
	switch fault {
	case moneyNotANumber:
		off.add(offender{class: classNotANumber, reason: reasonSplitNotANumber(dateStr, txn.AccountName), dated: true, date: txn.Date, account: txn.AccountName, sourceID: r.pk})
		return 0, false
	case moneyPrecision:
		off.add(offender{class: classSplitPrecision, reason: reasonSplitPrecision(dateStr, txn.AccountName, r.amtText.String), dated: true, date: txn.Date, account: txn.AccountName, sourceID: r.pk})
		return 0, false
	case moneyTooLarge:
		off.add(offender{class: classTooLarge, reason: reasonSplitTooLarge(dateStr, txn.AccountName, r.amtText.String), dated: true, date: txn.Date, account: txn.AccountName, sourceID: r.pk})
		return 0, false
	case moneyOK:
	}
	return cents, true
}

// newSplit builds the split of txn for r, its category kept only when it exists and is not the uncategorized one.
func newSplit(r rawEntry, txn txnRef, cents int64, existingCategories, uncategorized map[int64]bool) store.Split {
	split := store.Split{ID: fmt.Sprintf("split-%d", r.pk), SourceID: r.pk, TransactionID: txn.ID, Amount: cents}
	if r.category.Valid && existingCategories[r.category.Int64] && !uncategorized[r.category.Int64] {
		cid := fmt.Sprintf("cat-%d", r.category.Int64)
		split.CategoryID = &cid
	}
	if r.note.Valid && r.note.String != "" {
		memo := r.note.String
		split.Memo = &memo
	}
	return split
}

// entrylessSplitIDFormat is the id of an entry-less investment cash row's split, from its source Z_PK.
const entrylessSplitIDFormat = "split-itxn-%d"

// addEntrylessSplits appends one uncategorised split for each cash row that has none, with a zero link so
// links[i] stays aligned with splits[i]. Its source id is the row's Z_PK negated, so it never equals an entry's.
func addEntrylessSplits(cashRows []store.Transaction, splits []store.Split, links []transferLink) ([]store.Split, []transferLink) {
	covered := make(map[string]bool, len(splits))
	for _, s := range splits {
		covered[s.TransactionID] = true
	}
	for _, cash := range cashRows {
		if covered[cash.ID] {
			continue
		}
		splits = append(splits, store.Split{
			ID: fmt.Sprintf(entrylessSplitIDFormat, cash.SourceID), SourceID: -cash.SourceID, TransactionID: cash.ID, Amount: cash.Amount,
		})
		links = append(links, transferLink{})
	}
	return splits, links
}

// splitTagsQuery builds the query over the CashFlowTransactionEntry-UserTag join table, naming it and its two columns
// as the file numbers them, or all three as Quicken originally wrote them when the EntityResolver cannot rename
// every one (a half-renamed query would name tables and columns no file has).
func (srv *Server) splitTagsQuery(entities map[string][]int64) string {
	const entryColumn, tagColumn, table = "Z_15CASHFLOWTRANSACTIONENTRIES", "Z_76USERTAGS", "Z_15USERTAGS"
	entry, entryOK := srv.resolve(entryColumn, entities)
	tag, tagOK := srv.resolve(tagColumn, entities)
	joined, tableOK := srv.resolve(table, entities)
	if !entryOK || !tagOK || !tableOK {
		entry, tag, joined = entryColumn, tagColumn, table
	}
	return "SELECT " + entry + ", " + tag + " FROM " + joined
}

// mapSplitTags reads split-to-tag links through query, dropping any whose split is not in splitIDs or whose tag
// is not in existingTags.
func mapSplitTags(ctx context.Context, src Source, query string, splitIDs map[int64]string, existingTags map[int64]bool) ([]store.SplitTag, error) {
	var rows []store.SplitTag
	err := src.QueryRows(ctx, query, nil, func(scan func(dest ...any) error) error {
		var entryPK, tagPK sql.NullInt64
		if err := scan(&entryPK, &tagPK); err != nil {
			return err
		}
		if !entryPK.Valid || !tagPK.Valid {
			return nil
		}
		splitID, ok := splitIDs[entryPK.Int64]
		if !ok || !existingTags[tagPK.Int64] {
			return nil
		}
		rows = append(rows, store.SplitTag{SplitID: splitID, TagID: fmt.Sprintf("tag-%d", tagPK.Int64)})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read split tags: %w", err)
	}
	return rows, nil
}
