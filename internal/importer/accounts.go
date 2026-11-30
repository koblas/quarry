package importer

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/koblas/quarry/internal/store"
)

// accountTypeMap maps ZACCOUNT.ZTYPENAME to accounts.type. Any other
// ZTYPENAME is unmappable (classAccountType).
var accountTypeMap = map[string]string{
	"CHECKING":                   "chequing",
	"SAVINGS":                    "savings",
	"CREDITCARD":                 "credit_card",
	"ASSET":                      "asset",
	"LIABILITY":                  "liability",
	"HOMEEQUITY":                 "home_equity",
	"BROKERAGENORMAL":            store.AccountTypeBrokerage,
	"BROKERAGEOTHER":             store.AccountTypeBrokerage,
	"DEFERREDCOMPRETIREMENT401K": store.AccountTypeRetirement,
	"RETIREMENTIRA":              store.AccountTypeRetirement,
}

// validCurrencies are the only currencies quarry supports.
var validCurrencies = map[string]bool{"CAD": true, "USD": true}

// accountRef is what later mapping steps need about an account without
// re-reading ZACCOUNT: its quarry id, name (for refusal subjects), currency (a
// transaction's currency comes from its account) and type (the balance
// gate's investment-account exclusion).
type accountRef struct {
	ID       string
	Name     string
	Currency string
	Type     string
}

// accountsQuery reads NULL ZUSEDINREPORTS as in reports and NULL ZSIMPLEINVESTING as linked tracking off.
const accountsQuery = `
SELECT a.Z_PK, a.ZNAME, a.ZTYPENAME, a.ZCURRENCY, fi.ZNAME,
       COALESCE(a.ZCLOSED, 0), COALESCE(a.ZACTIVE, 0), COALESCE(a.ZDELETIONCOUNT, 0),
       COALESCE(a.ZUSEDINREPORTS, 1) <> 0, COALESCE(a.ZSIMPLEINVESTING, 0) <> 0
FROM ZACCOUNT a
LEFT JOIN ZFINANCIALINSTITUTION fi ON a.ZFINANCIALINSTITUTION = fi.Z_PK
ORDER BY a.ZNAME, a.Z_PK
`

// rawAccount is one ZACCOUNT row as accountsQuery reads it, before mapping.
type rawAccount struct {
	pk                               int64
	name, typ, currency, institution sql.NullString
	closed, active                   bool
	deletionCount                    int
	usedInReports, linkedTracking    bool
}

// mapAccounts reads every non-deleted ZACCOUNT row; a row whose fields cannot be mapped is added to off and
// excluded from the returned rows and refs.
func mapAccounts(ctx context.Context, src Source, off *offenders) ([]store.Account, map[int64]accountRef, error) {
	var rows []store.Account
	refs := make(map[int64]accountRef)

	err := src.QueryRows(ctx, accountsQuery, nil, func(scan func(dest ...any) error) error {
		r, err := scanAccount(scan)
		if err != nil {
			return err
		}
		if r.deletionCount != 0 { // a deleted account is never validated or counted
			return nil
		}
		acct, ok := mapAccount(r, off)
		if !ok {
			return nil
		}
		rows = append(rows, acct)
		refs[r.pk] = accountRef{ID: acct.ID, Name: acct.Name, Currency: acct.Currency, Type: acct.Type}
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("read accounts: %w", err)
	}
	return rows, refs, nil
}

// scanAccount reads one accountsQuery row.
func scanAccount(scan func(dest ...any) error) (rawAccount, error) {
	var r rawAccount
	err := scan(&r.pk, &r.name, &r.typ, &r.currency, &r.institution, &r.closed, &r.active, &r.deletionCount, &r.usedInReports, &r.linkedTracking)
	return r, err
}

// mapAccount maps r to an account, or adds it to off and returns false when it has no name, type or currency, an
// unmapped type or an unsupported currency.
func mapAccount(r rawAccount, off *offenders) (store.Account, bool) {
	if !r.name.Valid || r.name.String == "" {
		off.add(offender{class: classMissingValue, reason: reasonAccountNoName(r.pk), name: fmt.Sprintf("(source id %d)", r.pk), sourceID: r.pk})
		return store.Account{}, false
	}
	name := r.name.String
	if !r.typ.Valid || r.typ.String == "" {
		off.add(offender{class: classMissingValue, reason: reasonAccountNoType(name), name: name, sourceID: r.pk})
		return store.Account{}, false
	}
	if !r.currency.Valid || r.currency.String == "" {
		off.add(offender{class: classMissingValue, reason: reasonAccountNoCurrency(name), name: name, sourceID: r.pk})
		return store.Account{}, false
	}
	quarryType, ok := accountTypeMap[r.typ.String]
	if !ok {
		off.add(offender{class: classAccountType, reason: reasonAccountType(name, r.typ.String), name: name, sourceID: r.pk})
		return store.Account{}, false
	}
	if !validCurrencies[r.currency.String] {
		off.add(offender{class: classCurrency, reason: reasonAccountCurrency(name, r.currency.String), name: name, sourceID: r.pk})
		return store.Account{}, false
	}

	acct := store.Account{
		ID: fmt.Sprintf("acct-%d", r.pk), SourceID: r.pk, Name: name, Type: quarryType, Currency: r.currency.String,
		Closed: r.closed, Active: r.active, NotInReports: !r.usedInReports, LinkedTracking: r.linkedTracking,
	}
	if r.institution.Valid {
		inst := r.institution.String
		acct.Institution = &inst
	}
	return acct, true
}
