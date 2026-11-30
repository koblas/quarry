package cli

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/koblas/quarry/internal/report/document"
	"github.com/koblas/quarry/internal/snapshot"
	"github.com/koblas/quarry/internal/store"
)

// resultDocument is sync's --json stdout shape: the manifest, the store
// result (nil before an import is attempted), what auto-prune did (nil unless the store was built), and every warning.
type resultDocument struct {
	Snapshot snapshot.Info       `json:"snapshot"`
	Schema   snapshot.SchemaInfo `json:"schema"`
	Store    *storeDocument      `json:"store"`
	Pruned   *syncPrunedDocument `json:"pruned"`
	Warnings []string            `json:"warnings"`
}

// syncPrunedDocument is the --json "pruned" object.
type syncPrunedDocument struct {
	Keep    int                    `json:"keep"`
	Deleted []prunedEntryDocument  `json:"deleted"`
	Failed  []pruneFailureDocument `json:"failed"`
}

// storeDocument is the --json "store" object.
type storeDocument struct {
	Path      string                  `json:"path"`
	Built     bool                    `json:"built"`
	Rows      document.Rows           `json:"rows"`
	Balances  balancesDocument        `json:"balances"`
	Splits    splitsDocument          `json:"splits"`
	Shares    sharesDocument          `json:"shares"`
	Transfers transfersDocument       `json:"transfers"`
	Findings  *document.FindingCounts `json:"findings"`
	Rates     *ratesDocument          `json:"rates"`
	Drop      *dropDocument           `json:"drop"`
}

// dropDocument is the --json "store.drop" object: whether the import was compared with the
// previous store, whether a drop was accepted, the tables that fell, and the earliest-date jump (null unless it failed).
type dropDocument struct {
	Compared            bool                  `json:"compared"`
	Accepted            bool                  `json:"accepted"`
	Tables              []tableDropDocument   `json:"tables"`
	EarliestTransaction *earliestDropDocument `json:"earliest_transaction"`
}

// tableDropDocument is one entry of "store.drop.tables".
type tableDropDocument struct {
	Table    string `json:"table"`
	Previous int    `json:"previous"`
	Now      int    `json:"now"`
}

// earliestDropDocument is "store.drop.earliest_transaction"; Now is null when the import has no transactions.
type earliestDropDocument struct {
	Previous string  `json:"previous"`
	Now      *string `json:"now"`
}

// newDropDocument converts d into the --json shape; Tables is never nil.
func newDropDocument(d store.DropCheck) *dropDocument {
	tables := make([]tableDropDocument, len(d.Tables))
	for i, t := range d.Tables {
		tables[i] = tableDropDocument{Table: t.Table, Previous: t.Previous, Now: t.Now}
	}
	doc := dropDocument{Compared: d.Compared, Accepted: d.Accepted, Tables: tables}
	if e := d.Earliest; e != nil {
		earliest := earliestDropDocument{Previous: e.Previous.Format(document.DateLayout)}
		if e.Now != nil {
			now := e.Now.Format(document.DateLayout)
			earliest.Now = &now
		}
		doc.EarliestTransaction = &earliest
	}
	return &doc
}

// ratesDocument is the --json "store.rates" object: the stored span (null when none), how many rates this
// sync fetched, and the reason a fetch fell short (null when it did not).
type ratesDocument struct {
	First      *string `json:"first"`
	Last       *string `json:"last"`
	Added      int     `json:"added"`
	FetchError *string `json:"fetch_error"`
}

// balancesDocument is the --json "store.balances" object.
type balancesDocument struct {
	Checked            int                       `json:"checked"`
	Mismatched         []balanceMismatchDocument `json:"mismatched"`
	NeverReconciled    []accountDocument         `json:"never_reconciled"`
	InvestmentAccounts int                       `json:"investment_accounts"`
}

// accountDocument names one account in "never_reconciled".
type accountDocument struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Currency string `json:"currency"`
	Closed   bool   `json:"closed"`
	Active   bool   `json:"active"`
}

// balanceMismatchDocument is one entry of "store.balances.mismatched".
type balanceMismatchDocument struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Currency      string `json:"currency"`
	Closed        bool   `json:"closed"`
	Active        bool   `json:"active"`
	StatementDate string `json:"statement_date"`
	Quarry        string `json:"quarry"`
	Quicken       string `json:"quicken"`
	Difference    string `json:"difference"`
}

// splitsDocument is the --json "store.splits" object.
type splitsDocument struct {
	Checked    int                     `json:"checked"`
	Mismatched []splitMismatchDocument `json:"mismatched"`
}

// sharesDocument is the --json "store.shares" object.
type sharesDocument struct {
	Checked    int                     `json:"checked"`
	Mismatched []shareMismatchDocument `json:"mismatched"`
}

// shareMismatchDocument is one entry of "store.shares.mismatched"; share
// counts are strings with exactly six decimals.
type shareMismatchDocument struct {
	AccountID  string  `json:"account_id"`
	Account    string  `json:"account"`
	Currency   string  `json:"currency"`
	Closed     bool    `json:"closed"`
	Active     bool    `json:"active"`
	SecurityID string  `json:"security_id"`
	Security   string  `json:"security"`
	Ticker     *string `json:"ticker"`
	Quarry     string  `json:"quarry"`
	Quicken    string  `json:"quicken"`
	Difference string  `json:"difference"`
}

// splitMismatchDocument is one entry of "store.splits.mismatched".
type splitMismatchDocument struct {
	ID          string  `json:"id"`
	Date        string  `json:"date"`
	Account     string  `json:"account"`
	Currency    string  `json:"currency"`
	Payee       *string `json:"payee"`
	Amount      string  `json:"amount"`
	SplitsTotal string  `json:"splits_total"`
}

// transfersDocument is the --json "store.transfers" object.
type transfersDocument struct {
	Paired        int                `json:"paired"`
	CrossCurrency int                `json:"cross_currency"`
	OneSided      []oneSidedDocument `json:"one_sided"`
}

// oneSidedDocument is one entry of "store.transfers.one_sided".
type oneSidedDocument struct {
	ID             string  `json:"id"`
	Date           string  `json:"date"`
	Account        string  `json:"account"`
	Currency       string  `json:"currency"`
	Payee          *string `json:"payee"`
	Amount         string  `json:"amount"`
	OtherAccount   *string `json:"other_account"`
	OtherAccountID *string `json:"other_account_id"`
}

// renderJSON renders outcome as sync's --json document: 2-space indented
// JSON with a trailing newline, matching Manifest.Encode's formatting. Its
// warnings are configWarnings, then the outcome's own with absolute paths.
func renderJSON(outcome snapshot.Outcome, configWarnings []string) ([]byte, error) {
	warnings := append([]string{}, configWarnings...)
	doc := resultDocument{
		Snapshot: outcome.Manifest.Snapshot,
		Schema:   outcome.Manifest.Schema,
		Store:    newStoreDocument(outcome.Store),
		Pruned:   newSyncPrunedDocument(outcome.Pruned),
		Warnings: append(warnings, outcome.WarningsAbsolute()...),
	}
	return marshalDocument(doc)
}

// marshalDocument encodes doc as every --json document is written: 2-space
// indented JSON with a trailing newline.
func marshalDocument(doc any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		// uncovered: the document builders produce only strings, bools, ints, pointers, slices, finite floats
		// (savings_rate_pct: BIGINT tenths/10.0 or NULL, sole source duckstore cashFlowQuery; change_pct, times: int64 tenths/10.0)
		// and the cell values document.NewSQL produces
		return nil, fmt.Errorf("encode document: %w", err) // uncovered: see the reason above
	}
	return buf.Bytes(), nil
}

// newStoreDocument converts result into the --json store document, nil when the
// import was never attempted (a schema mismatch); findings and rates are null unless built.
func newStoreDocument(result *store.Result) *storeDocument {
	if result == nil {
		return nil
	}
	return &storeDocument{
		Path:      result.Path,
		Built:     result.Built,
		Rows:      document.NewRows(result.Counts),
		Balances:  newBalancesDocument(result.Validation.Balances),
		Splits:    newSplitsDocument(result.Validation.Splits),
		Shares:    newSharesDocument(result.Validation.Shares),
		Transfers: newTransfersDocument(result.Validation.Transfers),
		Findings:  newFindingsDocument(result),
		Rates:     newRatesDocument(result),
		Drop:      newDropDocument(result.Validation.Drop),
	}
}

// newRatesDocument converts result's rates summary into the --json shape, nil when no build was reached.
func newRatesDocument(result *store.Result) *ratesDocument {
	if !result.Built {
		return nil
	}
	rates := result.Rates
	doc := ratesDocument{Added: rates.Added}
	if !rates.First.IsZero() {
		first, last := rates.First.Format(document.DateLayout), rates.Last.Format(document.DateLayout)
		doc.First, doc.Last = &first, &last
	}
	if rates.FetchError != "" {
		doc.FetchError = &rates.FetchError
	}
	return &doc
}

// newFindingsDocument converts result's finding counts into the --json shape, nil when no build was reached.
func newFindingsDocument(result *store.Result) *document.FindingCounts {
	if !result.Built {
		return nil
	}
	doc := document.NewFindingCounts(result.Findings)
	return &doc
}

// newSyncPrunedDocument converts p into the --json pruned object, nil when auto-prune did not run; its lists are never nil.
func newSyncPrunedDocument(p *snapshot.Pruned) *syncPrunedDocument {
	if p == nil {
		return nil
	}
	return &syncPrunedDocument{Keep: p.Keep, Deleted: newPrunedEntryDocuments(p.Deleted), Failed: newPruneFailureDocuments(p.Failed)}
}

// newBalancesDocument converts bc into the --json shape; its lists are
// always non-nil, even when empty.
func newBalancesDocument(bc store.BalanceCheck) balancesDocument {
	return balancesDocument{
		Checked:            bc.Checked,
		Mismatched:         newBalanceMismatchDocuments(bc.Mismatched),
		NeverReconciled:    newAccountDocuments(bc.NeverReconciled),
		InvestmentAccounts: bc.InvestmentAccounts,
	}
}

// newAccountDocuments converts accounts into the --json "never_reconciled" shape.
func newAccountDocuments(accounts []store.Account) []accountDocument {
	out := make([]accountDocument, len(accounts))
	for i, a := range accounts {
		out[i] = accountDocument{ID: a.ID, Name: a.Name, Currency: a.Currency, Closed: a.Closed, Active: a.Active}
	}
	return out
}

// newBalanceMismatchDocuments converts mismatches into the --json shape.
func newBalanceMismatchDocuments(mismatches []store.BalanceMismatch) []balanceMismatchDocument {
	out := make([]balanceMismatchDocument, len(mismatches))
	for i, m := range mismatches {
		out[i] = balanceMismatchDocument{
			ID: m.ID, Name: m.Name, Currency: m.Currency, Closed: m.Closed, Active: m.Active,
			StatementDate: m.StatementDate.Format(document.DateLayout),
			Quarry:        document.Money(m.Quarry),
			Quicken:       document.Money(m.Quicken),
			Difference:    document.Money(m.Difference),
		}
	}
	return out
}

// newSplitsDocument converts sc into the --json shape; Mismatched is
// always non-nil, even when empty.
func newSplitsDocument(sc store.SplitCheck) splitsDocument {
	return splitsDocument{Checked: sc.Checked, Mismatched: newSplitMismatchDocuments(sc.Mismatched)}
}

// newSplitMismatchDocuments converts mismatches into the --json shape.
func newSplitMismatchDocuments(mismatches []store.SplitMismatch) []splitMismatchDocument {
	out := make([]splitMismatchDocument, len(mismatches))
	for i, m := range mismatches {
		out[i] = splitMismatchDocument{
			ID: m.ID, Date: m.Date.Format(document.DateLayout), Account: m.Account, Currency: m.Currency,
			Payee: document.NullString(m.Payee), Amount: document.Money(m.Amount), SplitsTotal: document.Money(m.SplitsTotal),
		}
	}
	return out
}

// newSharesDocument converts sc into the --json shape; Mismatched is
// always non-nil, even when empty.
func newSharesDocument(sc store.ShareCheck) sharesDocument {
	out := make([]shareMismatchDocument, len(sc.Mismatched))
	for i, m := range sc.Mismatched {
		out[i] = shareMismatchDocument{
			AccountID: m.AccountID, Account: m.Account, Currency: m.Currency, Closed: m.Closed, Active: m.Active,
			SecurityID: m.SecurityID, Security: m.Security, Ticker: m.Ticker,
			Quarry: document.Shares(m.Quarry), Quicken: document.Shares(m.Quicken), Difference: document.Shares(m.Difference),
		}
	}
	return sharesDocument{Checked: sc.Checked, Mismatched: out}
}

// newTransfersDocument converts tc into the --json shape; OneSided is
// always non-nil, even when empty.
func newTransfersDocument(tc store.TransferCheck) transfersDocument {
	return transfersDocument{Paired: tc.Paired, CrossCurrency: tc.CrossCurrency, OneSided: newOneSidedDocuments(tc.OneSided)}
}

// newOneSidedDocuments converts legs into the --json shape.
func newOneSidedDocuments(legs []store.OneSidedTransfer) []oneSidedDocument {
	out := make([]oneSidedDocument, len(legs))
	for i, leg := range legs {
		out[i] = oneSidedDocument{
			ID: leg.ID, Date: leg.Date.Format(document.DateLayout), Account: leg.Account, Currency: leg.Currency,
			Payee: document.NullString(leg.Payee), Amount: document.Money(leg.Amount),
			OtherAccount: leg.OtherAccount, OtherAccountID: leg.OtherAccountID,
		}
	}
	return out
}
