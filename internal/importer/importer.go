package importer

import (
	"context"
	"fmt"
	"maps"
	"time"

	"github.com/koblas/quarry/internal/store"
)

// Server maps a Quicken v9 snapshot into quarry's schema and writes it
// through a Store.
type Server struct {
	store   Store
	open    SourceOpener
	resolve EntityResolver
}

// Option configures a Server built by NewServer.
type Option func(*Server)

// WithStore sets the Store Import writes the mapped rows into.
func WithStore(s Store) Option {
	return func(srv *Server) { srv.store = s }
}

// WithSourceOpener overrides how Import opens the snapshot path, in place
// of the default read-only SQLite opener.
func WithSourceOpener(open SourceOpener) Option {
	return func(srv *Server) { srv.open = open }
}

// EntityResolver renames a reference table or column name to the numbering of the file being imported, given
// each Z_NAME of the file's Z_PRIMARYKEY and its Z_ENT numbers; ok is false when it cannot.
type EntityResolver func(name string, entities map[string][]int64) (resolved string, ok bool)

// WithEntityResolver sets the EntityResolver Import renames entity-numbered table and column names through;
// unset or nil, every name is read as written.
func WithEntityResolver(resolve EntityResolver) Option {
	return func(srv *Server) {
		if resolve != nil {
			srv.resolve = resolve
		}
	}
}

// NewServer builds a Server from opts, defaulting SourceOpener to a
// read-only SQLite open and the EntityResolver to the identity.
func NewServer(opts ...Option) *Server {
	srv := &Server{open: defaultOpener, resolve: keepName}
	for _, opt := range opts {
		opt(srv)
	}
	return srv
}

// Import maps snap.Path's v9 database into quarry's schema, validates
// the mapped rows, and writes them, with one import_runs row describing
// the build, through the configured Store only once every check passes.
// It returns an *UnmappableError naming the first-ordered class's first
// offender when one or more values cannot be mapped to quarry's schema, or
// store.ErrValidationFailed with Result.Built false, never calling Replace,
// when the balance, split-sum or share-count gate finds a mismatch. A share
// check that cannot run returns its error, also without calling Replace.
func (srv *Server) Import(ctx context.Context, snap store.SnapshotRef) (store.Result, error) {
	startedAt := time.Now().UTC()
	src, err := srv.open(ctx, snap.Path)
	if err != nil {
		return store.Result{}, fmt.Errorf("open %s: %w", snap.Path, err)
	}
	defer func() { _ = src.Close() }()

	m, err := srv.mapSnapshot(ctx, src)
	if err != nil {
		return store.Result{}, err
	}
	checked, err := srv.checkRows(ctx, m)
	if err != nil {
		return store.Result{}, err
	}
	if checked.validation.Failed() {
		return store.Result{Built: false, Counts: checked.counts, Validation: checked.validation}, store.ErrValidationFailed
	}
	return srv.writeStore(ctx, startedAt, snap, checked)
}

// snapshotMapping is the rows mapped from one snapshot so far, with what later mapping steps and the checks need
// beside them.
type snapshotMapping struct {
	src  Source
	ents map[string]int64
	off  *offenders
	rows store.Rows

	statements                                                      map[string]parsedStatement
	accountRefs                                                     map[int64]accountRef
	txnRefs                                                         map[int64]txnRef
	securityRefs                                                    map[int64]store.Security
	existingCategories, uncategorized, existingTags, existingPayees map[int64]bool
	cashRows                                                        []store.Transaction
	links                                                           []transferLink
	hasLot                                                          bool
}

// mapSnapshot maps every entity of src, returning the first refusal before any check runs.
func (srv *Server) mapSnapshot(ctx context.Context, src Source) (*snapshotMapping, error) {
	resolved, err := resolveEntities(ctx, src)
	if err != nil {
		return nil, err
	}
	m := &snapshotMapping{src: src, ents: resolved.ents, off: &offenders{}}
	if err := m.mapCashEntities(ctx); err != nil {
		return nil, err
	}
	if err := m.mapInvestmentEntities(ctx); err != nil {
		return nil, err
	}
	if err := m.mapSplitEntities(ctx, srv.splitTagsQuery(resolved.listed)); err != nil {
		return nil, err
	}
	requireLots(m.hasLot, m.rows.InvestmentTransactions, m.off)
	if err := m.off.firstError(); err != nil {
		return nil, err
	}
	return m, nil
}

// mapCashEntities maps accounts, their newest statements, categories, tags, payees and register transactions.
func (m *snapshotMapping) mapCashEntities(ctx context.Context) error {
	var err error
	if m.rows.Accounts, m.accountRefs, err = mapAccounts(ctx, m.src, m.off); err != nil {
		return err
	}
	if m.statements, err = newestStatements(ctx, m.src, m.accountRefs, m.off); err != nil {
		return err
	}
	if m.rows.Categories, m.existingCategories, m.uncategorized, err = mapCategories(ctx, m.src, m.ents["CategoryTag"], m.off); err != nil {
		return err
	}
	if m.rows.Tags, m.existingTags, err = mapTags(ctx, m.src, m.ents["UserTag"]); err != nil {
		return err
	}
	if m.rows.Payees, m.existingPayees, err = mapPayees(ctx, m.src); err != nil {
		return err
	}
	m.rows.Transactions, m.txnRefs, err = mapTransactions(ctx, m.src, m.ents["CashFlowTransaction"], m.accountRefs, m.existingPayees, m.off)
	return err
}

// mapInvestmentEntities maps securities, prices, lots and investment transactions, adding the investment cash rows
// to the transactions.
func (m *snapshotMapping) mapInvestmentEntities(ctx context.Context) error {
	var err error
	securityEnt, hasSecurity := m.ents[securityEntity]
	if m.rows.Securities, m.securityRefs, err = mapSecurities(ctx, m.src, securityEnt, hasSecurity, m.off); err != nil {
		return err
	}
	quoteEnt, hasQuote := m.ents[securityQuoteEntity]
	if m.rows.Prices, err = mapPrices(ctx, m.src, quoteEnt, hasQuote, m.securityRefs, m.off); err != nil {
		return err
	}
	positionEnt, hasPosition := m.ents[positionEntity]
	positions, err := mapPositions(ctx, m.src, positionEnt, hasPosition, m.accountRefs)
	if err != nil {
		return err
	}
	lotEnt, hasLot := m.ents[lotEntity]
	m.hasLot = hasLot
	if m.rows.QuickenShares, err = mapLots(ctx, m.src, lotEnt, hasLot, positions, m.accountRefs, m.securityRefs, m.off); err != nil {
		return err
	}
	investmentEnt, hasInvestment := m.ents[investmentEntity]
	investments, cashRows, cashRefs, err := mapInvestmentTransactions(
		ctx, m.src, investmentEnt, hasInvestment, m.accountRefs, positions, m.securityRefs, m.off)
	if err != nil {
		return err
	}
	m.rows.InvestmentTransactions, m.cashRows = investments, cashRows
	m.rows.Transactions = append(m.rows.Transactions, cashRows...)
	maps.Copy(m.txnRefs, cashRefs)
	return nil
}

// mapSplitEntities maps the splits of every mapped transaction, the categories referenced anywhere, and the split
// tags read through splitTagsQuery.
func (m *snapshotMapping) mapSplitEntities(ctx context.Context, splitTagsQuery string) error {
	refs := newCategoryRefs(m.existingCategories)
	splits, links, splitIDs, err := mapSplits(ctx, m.src, m.txnRefs, m.existingCategories, m.uncategorized, refs, m.off)
	if err != nil {
		return err
	}
	m.rows.Splits, m.links = addEntrylessSplits(m.cashRows, splits, links)
	if err := readCategoryRefs(ctx, m.src, refs); err != nil {
		return err
	}
	m.rows.ReferencedCategoryIDs = refs.ids()
	m.rows.SplitTags, err = mapSplitTags(ctx, m.src, splitTagsQuery, splitIDs, m.existingTags)
	return err
}

// checkedRows is a mapping's rows with transfers paired, their counts and the validation the store write depends on.
type checkedRows struct {
	rows       store.Rows
	counts     store.Counts
	validation store.Validation
}

// checkRows pairs m's transfers and runs the balance, split-sum, transfer and share-count checks on its rows.
func (srv *Server) checkRows(ctx context.Context, m *snapshotMapping) (checkedRows, error) {
	rows := m.rows
	transfers, transferCheck := pairTransfers(rows.Splits, m.links, rows.Transactions, rows.Accounts)
	if err := checkTransferTotals(transfers, transferCheck); err != nil {
		// uncovered: pairTransfers (transfers.go) has three rows appends (name-form leg, unmatched numeric link, paired legs), each with one OneSided append or one Paired++, so counts equal rows
		return checkedRows{}, err
	}
	rows.Transfers = transfers

	validation := validate(rows, m.statements, transferCheck)
	shares, err := srv.store.CheckShares(ctx, rows)
	if err != nil {
		return checkedRows{}, fmt.Errorf("check share counts: %w", err)
	}
	shares.Mismatched = describeShareMismatches(rows, shares.Mismatched)
	validation.Shares = shares
	return checkedRows{rows: rows, counts: countRows(rows), validation: validation}, nil
}

// countRows counts each kind of row the import run records.
func countRows(rows store.Rows) store.Counts {
	return store.Counts{
		Accounts: len(rows.Accounts), Categories: len(rows.Categories), Payees: len(rows.Payees), Tags: len(rows.Tags),
		Transactions: len(rows.Transactions), Splits: len(rows.Splits), SplitTags: len(rows.SplitTags), Transfers: len(rows.Transfers),
		Securities: len(rows.Securities), Prices: len(rows.Prices), InvestmentTransactions: len(rows.InvestmentTransactions),
	}
}

// writeStore replaces the store with checked's rows and one import run describing the build.
func (srv *Server) writeStore(ctx context.Context, startedAt time.Time, snap store.SnapshotRef, checked checkedRows) (store.Result, error) {
	rows := checked.rows
	rows.ImportRuns = []store.ImportRun{newImportRun(startedAt, snap, checked.counts, checked.validation)}
	replaced, err := srv.store.Replace(ctx, rows)
	if err != nil {
		return store.Result{}, fmt.Errorf("replace store: %w", err)
	}

	return store.Result{
		Path: replaced.Path, Built: true, Counts: checked.counts, Validation: checked.validation, Accounts: rows.Accounts,
		Investments:  store.Investments{Securities: rows.Securities, Transactions: rows.InvestmentTransactions},
		HistoryFault: replaced.HistoryFault, Findings: replaced.Findings, FindingStates: replaced.FindingStates, FindingsCarried: replaced.FindingsCarried,
		FindingsFault: replaced.FindingsFault, StoreUnreadable: replaced.StoreUnreadable, Rates: replaced.Rates,
		RatesFault: replaced.RatesFault,
	}, nil
}

// newImportRun describes a build that passed validation, stamping its
// finish time now, before the store is written; the store assigns its ID.
func newImportRun(startedAt time.Time, snap store.SnapshotRef, counts store.Counts, v store.Validation) store.ImportRun {
	return store.ImportRun{
		StartedAt: startedAt, FinishedAt: time.Now().UTC(), Snapshot: snap, Counts: counts,
		BalancesChecked: v.Balances.Checked, BalancesMismatched: len(v.Balances.Mismatched),
		SplitsMismatched: len(v.Splits.Mismatched), TransfersOneSided: len(v.Transfers.OneSided),
		SharesChecked:           v.Shares.Checked,
		BalancesNeverReconciled: len(v.Balances.NeverReconciled),
		InvestmentAccounts:      v.Balances.InvestmentAccounts,
		TransfersPaired:         v.Transfers.Paired,
		TransfersCrossCurrency:  v.Transfers.CrossCurrency,
	}
}
