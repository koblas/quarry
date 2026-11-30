package importer

import (
	"context"
	"errors"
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
// unset, every name is read as written.
func WithEntityResolver(resolve EntityResolver) Option {
	return func(srv *Server) { srv.resolve = resolve }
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

// Import maps snap.Path's v9 database into quarry's schema, validates it and,
// only once every check passes, writes it with one import_runs row. It returns an
// *UnmappableError for an unmappable value, or store.ErrValidationFailed (Built false,
// no Replace) on a mismatch; opts.AcceptDrop lets a drop through, nothing else.
func (srv *Server) Import(ctx context.Context, snap store.SnapshotRef, opts store.ImportOptions) (store.Result, error) {
	startedAt := time.Now().UTC()
	src, err := srv.open(ctx, snap.Path)
	if err != nil {
		return store.Result{}, fmt.Errorf("open %s: %w", snap.Path, err)
	}
	defer func() { _ = src.Close() }()

	resolved, err := resolveEntities(ctx, src)
	if err != nil {
		return store.Result{}, err
	}
	entities := resolved.ents

	off := &offenders{}

	accounts, accountRefs, err := mapAccounts(ctx, src, off)
	if err != nil {
		return store.Result{}, err
	}
	statements, err := newestStatements(ctx, src, accountRefs, off)
	if err != nil {
		return store.Result{}, err
	}
	categories, existingCategories, uncategorized, err := mapCategories(ctx, src, entities["CategoryTag"], off)
	if err != nil {
		return store.Result{}, err
	}
	tags, existingTags, err := mapTags(ctx, src, entities["UserTag"])
	if err != nil {
		return store.Result{}, err
	}
	payees, existingPayees, err := mapPayees(ctx, src)
	if err != nil {
		return store.Result{}, err
	}
	investmentEnt, hasInvestment := entities[investmentEntity]
	transactions, txnRefs, err := mapTransactions(
		ctx, src, entities["CashFlowTransaction"], accountRefs, existingPayees, off)
	if err != nil {
		return store.Result{}, err
	}

	securityEnt, hasSecurity := entities[securityEntity]
	securities, securityRefs, err := mapSecurities(ctx, src, securityEnt, hasSecurity, off)
	if err != nil {
		return store.Result{}, err
	}
	quoteEnt, hasQuote := entities[securityQuoteEntity]
	prices, err := mapPrices(ctx, src, quoteEnt, hasQuote, securityRefs, off)
	if err != nil {
		return store.Result{}, err
	}

	positionEnt, hasPosition := entities[positionEntity]
	positions, err := mapPositions(ctx, src, positionEnt, hasPosition, accountRefs)
	if err != nil {
		return store.Result{}, err
	}
	lotEnt, hasLot := entities[lotEntity]
	quickenShares, err := mapLots(ctx, src, lotEnt, hasLot, positions, accountRefs, securityRefs, off)
	if err != nil {
		return store.Result{}, err
	}
	investments, cashRows, cashRefs, err := mapInvestmentTransactions(
		ctx, src, investmentEnt, hasInvestment, accountRefs, positions, securityRefs, off)
	if err != nil {
		return store.Result{}, err
	}
	transactions = append(transactions, cashRows...)
	maps.Copy(txnRefs, cashRefs)

	refs := newCategoryRefs(existingCategories)
	splits, links, splitIDs, err := mapSplits(ctx, src, txnRefs, existingCategories, uncategorized, refs, off)
	if err != nil {
		return store.Result{}, err
	}
	splits, links = addEntrylessSplits(cashRows, splits, links)
	if err := readCategoryRefs(ctx, src, refs); err != nil {
		return store.Result{}, err
	}
	splitTags, err := mapSplitTags(ctx, src, srv.splitTagsQuery(resolved.listed), splitIDs, existingTags)
	if err != nil {
		return store.Result{}, err
	}
	requireLots(hasLot, investments, off)

	if err := off.firstError(); err != nil {
		return store.Result{}, err
	}

	transfers, transferCheck := pairTransfers(splits, links, transactions, accounts)
	if err := checkTransferTotals(transfers, transferCheck); err != nil {
		// uncovered: pairTransfers (transfers.go) has three rows appends (name-form leg, unmatched numeric link, paired legs), each with one OneSided append or one Paired++, so counts equal rows
		return store.Result{}, err
	}

	rows := store.Rows{
		Accounts: accounts, Categories: categories, Payees: payees, Tags: tags,
		Transactions: transactions, Splits: splits, SplitTags: splitTags, Transfers: transfers,
		Securities: securities, Prices: prices, InvestmentTransactions: investments, ReferencedCategoryIDs: refs.ids(),
		QuickenShares: quickenShares,
	}
	counts := store.Counts{
		Accounts: len(accounts), Categories: len(categories), Payees: len(payees), Tags: len(tags),
		Transactions: len(transactions), Splits: len(splits), SplitTags: len(splitTags), Transfers: len(transfers),
		Securities: len(securities), Prices: len(prices), InvestmentTransactions: len(investments),
	}

	validation := validate(rows, statements, transferCheck)
	shares, err := srv.store.CheckShares(ctx, rows)
	if err != nil {
		return store.Result{}, fmt.Errorf("check share counts: %w", err)
	}
	shares.Mismatched = describeShareMismatches(rows, shares.Mismatched)
	validation.Shares = shares
	// A previous store that cannot be read leaves the drop not compared; the build goes on.
	prev, err := srv.store.ReadPrevious(ctx)
	if err == nil {
		validation.Drop = checkDrop(prev, counts, earliestDate(transactions))
		validation.Drop.Accepted = opts.AcceptDrop && (len(validation.Drop.Tables) > 0 || validation.Drop.Earliest != nil)
	} else {
		if fault, ok := errors.AsType[*store.OpenError](err); ok {
			validation.Drop.Fault = fault
		}
	}
	if validation.Failed() {
		return store.Result{Built: false, Counts: counts, Validation: validation}, store.ErrValidationFailed
	}

	rows.ImportRuns = []store.ImportRun{newImportRun(startedAt, snap, counts, validation)}
	replaced, err := srv.store.Replace(ctx, rows)
	if err != nil {
		return store.Result{}, fmt.Errorf("replace store: %w", err)
	}

	return store.Result{
		Path: replaced.Path, Built: true, Counts: counts, Validation: validation, Accounts: accounts,
		Investments:  store.Investments{Securities: securities, Transactions: investments},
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
		DropAccepted:            v.Drop.Accepted,
	}
}
