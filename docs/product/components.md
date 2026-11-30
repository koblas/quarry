# quarry — Components and requirements

Part of the quarry product spec; index in [README.md](README.md).

## Components and requirements

### Sync: backup snapshot and import

- `quarry sync` finds the `.quicken` package (configured path, or the single bundle in `~/Documents`), checks that Quicken is open, and copies `<file>.quicken/data` with SQLite's online backup API, read-only, to a timestamped snapshot. Quicken encrypts the database when closed, so a closed file is reported, not read.
- It rejects a snapshot with no accounts, runs SQLite's integrity check, records the hash, and keeps the snapshot read-only.
- It then rebuilds the store from that snapshot in one transaction; a failed build leaves the previous store untouched. `quarry sync --from <snapshot>` rebuilds from an existing snapshot without touching Quicken.
- Snapshots are capped by count: `snapshots.keep` in config, default 12, minimum 1. After a sync swaps in the new store, the oldest snapshots beyond the cap are deleted. The snapshot the current store was built from is never deleted, and a failed sync deletes nothing.
- A rejected snapshot (no accounts, failed integrity check) is deleted at once and never counts toward the cap. `import_runs` keeps one row per successful build, carried across rebuilds, so the hash of every snapshot a store was built from outlives the snapshot. A snapshot that was never built into a store keeps its hash only in its manifest, which is deleted with it.
- Each sync writes a new store file and swaps it in atomically; the previous `quarry.duckdb` is deleted after the swap, so only one store exists at a time. Scheduled jobs need no extra step: every successful sync prunes.
- `quarry snapshots` lists snapshots and `quarry snapshots prune` applies the cap by hand (see CLI).
- Validation runs on every build (see Testing). It fails the sync if balances don't reconcile, or if the import dropped a large share of the previous import's data without `--accept-drop` (see [Drop check](#drop-check-against-the-previous-import)). <!-- from: import-drift-check -->
- Mapping from Quicken Classic v9's Core Data tables (`Z`-prefixed entities; dates as seconds since 2001-01-01), seeded from dweekly's schema reference, lives in one versioned package, with a detected-schema fingerprint recorded in `import_runs`.
- Data-quality detection runs after validation and refreshes `findings`, marking earlier findings fixed when they no longer appear.
- Sync also refreshes `fx_rates` from the Bank of Canada: it fetches only the dates missing since the last stored rate (the first sync back-fills from the earliest transaction date, using the Bank's legacy noon-rate series for dates before its current daily series begins). The request carries only the currency series and date range, never user data. This runs on `sync --from <snapshot>` too.
- A failed rate fetch does not fail the sync: the Quicken data is still correct, so the new store is swapped in, a one-line warning goes to stderr (and `warnings` in `--json`), and FX coverage is recorded in `import_runs`. Conversions for dates past the last stored rate use the latest prior rate, and `quarry status` shows how far rate coverage lags.
- Target: a full sync of all history, closed accounts included, in under 60 seconds.

#### Drop check against the previous import
<!-- from: import-drift-check -->

Intent: a sync never quietly replaces a store with one that has lost a large part of its history. Quicken can lose data (a restored old backup, a damaged file, the wrong `.quicken` picked up); the user must see the loss and say it was expected before quarry throws the old store away. Ordinary month-to-month edits never trip it. <!-- from: import-drift-check -->

**Business rules** <!-- from: import-drift-check -->

- Every build, `sync` and `sync --from <snapshot>` alike (both go through `importVerified`, `internal/snapshot/import.go:171` and `internal/snapshot/from.go:68`), compares the new import with the store it would replace (`quarry.duckdb` as it is when the sync starts), before the swap. Rolling back with `--from <older snapshot>` is gated like any other sync. <!-- from: import-drift-check -->
- **Checked tables** are `transactions`, `splits` and `accounts` (closed accounts included). A checked table fails when its row count falls by **more than 10% of the previous count and by at least 50 rows** — both conditions, decided on whole row counts (`(previous − now) × 10 > previous` and `previous − now ≥ 50`), never on the rounded percent printed. Categories, payees and tags are not checked, since cleanup in Quicken shrinks them on purpose; split tags, transfers, securities, prices and investment transactions are not checked either. <!-- from: import-drift-check -->
- **Date range** fails when the earliest transaction date (the start of the range `quarry status` shows, `min(date)` over `transactions`, `internal/store/duckstore/status.go:26`) moves **more than 30 days later** than the previous store's, or when the new import has no transactions and the previous store had some. A previous store with no transactions skips the date-range part. The latest date is not checked. <!-- from: import-drift-check -->
- **Increases never fail**: more rows, an earlier first transaction, or a later last one always pass. <!-- from: import-drift-check -->
- **The previous side is read live** from the previous store's own tables (`count(*)` of the three tables, `min(date)` of `transactions`), not from its `import_runs` row, so an older-format `import_runs` (which already raises the history warning) does not stop the check. No store-format change is needed for the comparison. <!-- from: import-drift-check -->
- **No previous store** (first sync): the check passes and says so on stdout. <!-- from: import-drift-check -->
- **Previous store that cannot be opened or read** (the store-unreadable case, or one missing any of the three tables): the check is skipped, the sync goes on, stdout says it was not checked and stderr carries a warning (copy below). It is not a refusal: the store being replaced is the broken one, and this sync is the user's way out of it; the new import's own validation still runs. <!-- from: import-drift-check -->
- **A failed drop check is a validation failure.** It joins the balance, split and share checks in one `validation failed:` refusal: the store is not built or swapped (`internal/importer/importer.go:178-180` returns before `Replace`), `quarry.duckdb` is unchanged, the committed snapshot is kept, nothing is pruned, no `import_runs` row is written, exit `1`. <!-- from: import-drift-check -->
- **`--accept-drop`** lets the drop check through for that one sync: the drop is still reported on stdout, but it does not fail the build. It skips nothing else — a balance, split or share failure still fails the sync. There is no config key and nothing is remembered: the next sync compares against the store this one built. A scheduled job that never passes the flag can never accept a drop. Given when nothing dropped, it has no effect and prints nothing extra. <!-- from: import-drift-check -->
- **An accepted drop is recorded** in the `import_runs` row that build writes, as a new nullable column `drop_accepted BOOLEAN`: `true` when `--accept-drop` let a drop through, `false` on every other new row, `NULL` on rows written before this column existed (read through the optional-column path, `internal/store/duckstore/history.go`). `quarry status` and MCP `sync_status` do not show it; `quarry sql` can. <!-- from: import-drift-check -->
- The MCP server never runs `sync`, so the check has no MCP surface. <!-- from: import-drift-check -->

**Surface** <!-- from: import-drift-check -->

- Flag on `quarry sync`, bool, no placeholder. `--help` line: <!-- from: import-drift-check -->
  `--accept-drop   build the store even though transactions, splits or accounts fell by more than 10%, or the earliest transaction moved more than 30 days later, since the previous import; for one sync after removing data in Quicken on purpose` <!-- from: import-drift-check -->
- `docs/reference/cli.md`, `quarry sync` flag table, new row: `| --accept-drop | Build the store even if transactions, splits or accounts fell by more than 10% (and at least 50 rows), or the earliest transaction moved more than 30 days later, since the previous import. Applies to this sync only; use it once you know the data was removed in Quicken on purpose. Without it, such a sync fails and leaves the store unchanged. |` <!-- from: import-drift-check -->
- `--json`: the `store` document gains `drop` after `rows`, `null` whenever `store` is (no build reached): <!-- from: import-drift-check -->
  `"drop": {"compared": true, "accepted": false, "tables": [{"table": "transactions", "previous": 12345, "now": 10001}], "earliest_transaction": {"previous": "2001-03-04", "now": "2005-06-01"}}` <!-- from: import-drift-check -->
  - `compared`: `false` for a first sync or a skipped check, then `tables` is `[]` and `earliest_transaction` is `null`. <!-- from: import-drift-check -->
  - `tables`: only the tables that fell past the threshold, in the order `transactions`, `splits`, `accounts`; `[]` (never `null`) when none did. `previous` and `now` are integers. <!-- from: import-drift-check -->
  - `earliest_transaction`: `null` unless the date range failed; `now` is `null` when the new import has no transactions. Dates `YYYY-MM-DD`. <!-- from: import-drift-check -->
  - `accepted`: `true` only when `--accept-drop` was given and `tables` or `earliest_transaction` is non-empty. <!-- from: import-drift-check -->
  - `built` is `false` on a refused drop, as for every validation failure; the skip warning appears in `warnings[]`. <!-- from: import-drift-check -->

**Copy** <!-- from: import-drift-check -->

stdout, text mode: one `Drop` line right after the `Rows` line, in both the built-store block and the failed-build block, label padded like the others (`%-10s`). Exactly one variant per sync: <!-- from: import-drift-check -->

| Case | `Drop` line |
| --- | --- |
| Compared, nothing past the threshold (with or without `--accept-drop`) | `Drop      none since the previous import` |
| First sync, no previous store | `Drop      not checked: no previous store` |
| Previous store could not be read | `Drop      not checked: the previous store could not be read` |
| Failed, refused | `Drop      TOO LARGE since the previous import` then its rows |
| Failed, let through by `--accept-drop` | `Drop      ACCEPTED since the previous import (--accept-drop)` then its rows | <!-- from: import-drift-check -->

Rows under `TOO LARGE` / `ACCEPTED`, one per failed table in the order `transactions`, `splits`, `accounts`, then the date row; prefix `  ! `, labels padded to the widest label plus two, each number column right-aligned to its widest value, as the balance rows are; counts through `humanize.Thousands`: <!-- from: import-drift-check -->

```
  ! transactions          previous 12,345  now 10,001  fell 2,344 (19.0%)
  ! splits                previous 15,000  now 12,000  fell 3,000 (20.0%)
  ! earliest transaction  previous 2001-03-04  now 2005-06-01  later by 1,550 days
  ! earliest transaction  previous 2001-03-04  now none
```

The percent is the fall over the previous count, rounded **up** to one decimal place, so a failing row never reads `10.0%`. Days are calendar days between the two dates. The last row is the variant for a new import with no transactions. <!-- from: import-drift-check -->

stderr, refusal (exit `1`), one line. The drop adds clauses to the existing `validation failed:` line, after any balance, split and share clauses, joined with ` and ` as those are: <!-- from: import-drift-check -->

- Tables clause: `<tables> fell by more than 10% since the previous import`, where `<tables>` is the failed tables in fixed order (`transactions`; `transactions and splits`; `transactions, splits and accounts`). <!-- from: import-drift-check -->
- Date clause: `the earliest transaction moved from <previous> to <now>`; with no transactions now: `the import has no transactions, where the previous one started <previous>`. <!-- from: import-drift-check -->
- Tail when only drop clauses failed: `if that data was removed in Quicken on purpose, run quarry sync --from <id> --accept-drop; otherwise restore it in Quicken and run quarry sync`. `<id>` is the kept snapshot's id, so accepting rebuilds from exactly the snapshot that was checked, without Quicken open. <!-- from: import-drift-check -->
- Tail when a balance, split or share clause also failed: the tail those clauses get today (`validationFailedRefusal`, `internal/snapshot/import.go`), unchanged; `--accept-drop` is not offered, since it cannot get that sync through. The drop rows are still on stdout. <!-- from: import-drift-check -->
- With `--accept-drop`, the drop clauses are left out of the line; a sync with no other failure succeeds. <!-- from: import-drift-check -->

Literal examples (store path abbreviated with `~`, as today): <!-- from: import-drift-check -->

- `quarry: validation failed: transactions and splits fell by more than 10% since the previous import; ~/Library/Application Support/quarry/quarry.duckdb was not changed; each difference is listed on stdout; if that data was removed in Quicken on purpose, run quarry sync --from 20261130T101500Z --accept-drop; otherwise restore it in Quicken and run quarry sync` <!-- from: import-drift-check -->
- `quarry: validation failed: transactions fell by more than 10% since the previous import and the earliest transaction moved from 2001-03-04 to 2005-06-01; ~/Library/Application Support/quarry/quarry.duckdb was not changed; each difference is listed on stdout; if that data was removed in Quicken on purpose, run quarry sync --from 20261130T101500Z --accept-drop; otherwise restore it in Quicken and run quarry sync` <!-- from: import-drift-check -->
- `quarry: validation failed: 1 of 12 accounts does not match Quicken's last reconciled balance and transactions fell by more than 10% since the previous import; ~/Library/Application Support/quarry/quarry.duckdb was not changed; each difference is listed on stdout; fix them in Quicken and run quarry sync, or run quarry sync --from 20261130T101500Z after updating quarry` <!-- from: import-drift-check -->

stderr, skipped check (exit unchanged, `0` on an otherwise good sync), printed after the carry warnings and in `warnings[]`; `<reason>` is the same `UnreadableReason` text the carry warnings use: <!-- from: import-drift-check -->

- `quarry: warning: cannot compare this import with the previous store (<reason>); the drop check was skipped` <!-- from: import-drift-check -->

It prints beside the existing combined carry warning when the whole store was unreadable; the carry warnings' own copy does not change. <!-- from: import-drift-check -->

**Changes to existing surfaces** <!-- from: import-drift-check -->

- `docs/product/testing.md` validation line: rewritten, mark removed. <!-- from: import-drift-check -->
- This file: the "fails the sync if balances don't reconcile" bullet and the exit-code `1` row now name the drop. <!-- from: import-drift-check -->
- `plugin/skills/quarry/SKILL.md` refusal table (the "Sync refused" row): add "large drop since the previous import" to its causes, and the rule in the skill section below. <!-- from: import-drift-check -->
- Success and failed-build text output gain the `Drop` line after `Rows`; tests that pin the whole block change. <!-- from: import-drift-check -->

Screen states: n/a — quarry has no UI; the per-case output table above is the state table. <!-- from: import-drift-check -->

### CLI

Every command supports `--json` for machine consumers and a readable table by default.

| Command | Purpose |
| --- | --- |
| `quarry sync` | Backup snapshot from the open Quicken file + build + validate + detect findings + refresh Bank of Canada exchange rates; `--from <snapshot>` to rebuild from an existing one; `--accept-drop` to let one expected large drop since the previous import through | <!-- from: import-drift-check -->
| `quarry snapshots` | List snapshots: ID, taken at, size, and which one the store was built from. `prune` deletes all but the newest `--keep N` (default `snapshots.keep`), never the store's own; `--dry-run` to preview |
| `quarry status` | Last sync, row counts, validation results, staleness, FX rate coverage |
| `quarry accounts` | Accounts with current balances, closed ones on request |
| `quarry holdings` | Securities held in each investment account on one day (`--as-of`, default today) with share count, latest price and its date, and value; `--account` to narrow, cash in investment accounts not included |
| `quarry spend` | Spending by category / payee / tag / month, with `--since`, `--until`, `--account` |
| `quarry cashflow` | Income, expense, savings rate by period |
| `quarry networth` | Net worth on one day (`--as-of`, default today) or at each month end (`--since`/`--until`), by account type and currency |
| `quarry recurring` | Detected recurring charges, start date, price changes |
| `quarry anomalies` | Unusually large transactions (duplicates are `findings`) |
| `quarry summary` | One month (default last month): freshness, findings counts, unusually large charges, recurring charges new in it, net worth at its end and the change; read-only, for a monthly job after sync |
| `quarry search` | Find transactions by payee, memo, amount, date, account or category; transfers and report-excluded transactions included and flagged |
| `quarry acb` | Adjusted cost base per security and realized capital gains by tax year, in CAD |
| `quarry findings` | The cleanup worklist to apply in Quicken; `--csv` to export; ignore a finding by listing its id under `findings.ignore` in the config file |
| `quarry sql` | Read-only SQL against the store |
| `quarry mcp` | Start the MCP server (stdio) |

Every reporting command takes `--currency CAD|USD|native` (default from config, CAD out of the box); `native` lists each account's own currency separately.

`quarry findings` was named `cleanup` in earlier drafts; it was renamed so the worklist can't be mistaken for deleting old data. `quarry snapshots prune` with nothing to delete exits `0`; `--keep 0` is a usage error (exit `2`).

**Exit codes** are a contract scripts and scheduled jobs branch on, the same for every command:

| Code | Meaning |
| --- | --- |
| `0` | Success, including success with warnings (for example a failed exchange-rate refresh) |
| `1` | Failure: reconciliation or validation failed (a large drop since the previous import included), Quicken closed, snapshot rejected, unknown schema fingerprint, not found, query error | <!-- from: import-drift-check -->
| `2` | Usage error: unknown command, bad flag or argument |

Data goes to stdout; diagnostics and errors go to stderr as one line naming what failed and what to do next.

### MCP server

A thin wrapper over the core library, launched by the Claude desktop app as a local stdio server.

| Tool | Purpose |
| --- | --- |
| `describe_schema` | Tables, views, columns, category tree, account list, data date range |
| `query` | Read-only SQL with a row cap (default 500) and timeout |
| `spending`, `cash_flow`, `net_worth` | Correct, transfer-aware aggregates with period, filter and `currency` (`CAD`, `USD` or `native`) parameters; an absent `currency` uses the config default, as the CLI does |
| `recurring_charges`, `anomalies` | The same detections the CLI uses |
| `acb` | Adjusted cost base and realized gains by security and tax year (CAD) |
| `search_transactions` | Find transactions by payee, memo, amount, date, account or category; transfers and report-excluded transactions included and flagged |
| `holdings` | Securities held on one day (as_of, default today) with share count, latest price and its date, and value, with accounts and currency parameters; cash in investment accounts not included |
| `monthly_summary` | One month (month, default last month): freshness, findings counts, unusually large charges, recurring charges new in it, and net worth at its end beside the month before with the change; the document `quarry summary --json` prints |
| `sync_status` | Freshness of the data, last validation result |

- `query` is the escape hatch for questions no tool anticipates; the named tools exist so common questions don't depend on Claude re-deriving transfer rules in SQL.
- The schema description includes the conventions (sign, transfers, currency) so ad-hoc SQL gets them right.
- A `data_quality` tool returns the open findings, so Claude can help work through the cleanup list.
- The server never runs `sync` and never prunes snapshots; data freshness is reported, not changed.

### Claude skill

`quarry` ships a Claude skill as the primary way Claude uses the data, with the MCP server for clients that can't load skills; this follows dweekly's finding that the skill is the better default path.

- **`SKILL.md`**: when to use it, checking freshness with `quarry status` first, the conventions (sign, transfers, CAD reporting, cross-currency transfers), and the rule that every number comes from `quarry` output or SQL, never estimation.
- **`references/`**: `schema.md` for `quarry`'s own tables and views (generated from the store, so it can't drift; it lists tables, views and conventions only, never accounts or categories), plus `spending.md`, `cash-flow.md`, `recurring-and-anomalies.md`, `search.md`, `findings.md` (walking David through the findings worklist) and `monthly-summary.md` (the launchd job that runs sync and summary each month), with `.sql` recipes where no command answers the question; `net-worth.md` and `investments.md` arrive with Phase 4.
- The skill calls `quarry … --json` and `quarry sql`; it contains no Quicken schema knowledge, so a Quicken change never breaks it.
- When `quarry sync` refuses a large drop, the skill quotes the refusal line, says the previous data is unchanged, and never runs `--accept-drop` on its own: only after the user says the data was removed in Quicken on purpose, and then as the refusal's own `quarry sync --from <id> --accept-drop`. <!-- from: import-drift-check -->
- Packaged as a Claude Code plugin that bundles the skill and the MCP server config (in `plugin.json`), in `plugin/`, listed by `.claude-plugin/marketplace.json` at the repo root, adapted from dweekly's plugin layout.

### Data-quality feedback to Quicken

`quarry` never writes to Quicken; instead each import produces a cleanup worklist David applies in Quicken, and the next import confirms which items are fixed.

| Finding | Suggested fix in Quicken |
| --- | --- |
| Uncategorized or `Uncategorized`-category splits | Recategorize; list grouped by payee so one rule fixes many |
| Payee variants of one merchant (`AMZN MKTP CA*2K4`, `Amazon.ca`) | Rename to one payee and add a renaming rule |
| Same payee split across several categories without a pattern | Pick one category, or confirm the split is intended |
| Transfer booked as income or expense (`unlinked-transfer`), or a one-sided transfer | Convert to a transfer between the two accounts |
| Likely duplicates (same account, amount, date within 3 days), unless both are reconciled | Delete one, or mark as not a duplicate |
| Near-duplicate categories (`similar-categories`) or unused categories (`unused-category`) | Merge the near-duplicates; for an unused category, check that no scheduled transaction or budget uses it, then delete it |

- Each item names the exact transactions (date, account, payee, amount) so they can be found in Quicken's register.
- Safety rule for `unused-category`: a category counts as used when it, or any subcategory, is referenced anywhere `quarry` can see a reference: an imported split in any account (closed and excluded included), an investment or scheduled-transaction entry the importer counts but does not import, a budget line, a loan split or loan interest category, or a memorized-payee rule. Hidden categories, anything under a hidden category, and a category with a hidden subcategory are never reported. Where `quarry` cannot see a reference, the fix text tells the user to check first and then delete in Quicken; `quarry` never deletes anything.
- Findings have a status: open, fixed (gone on re-import), or ignored (id listed in `findings.ignore`; remove it to list the finding again).

### Reporting currency and ACB

Every report can be produced in CAD or USD; when reporting in CAD, `quarry` also computes adjusted cost base (ACB) and realized capital gains the way the CRA defines them.

**Reporting currency**

- Amounts stay stored in each account's native currency; conversion happens only in the views.
- Each amount converts at the Bank of Canada rate for its transaction date (the latest prior business day on weekends and holidays, via an ASOF join); balances and holdings convert at the rate on the valuation date.
- Cross-currency transfers between own accounts keep both legs, so they never show up as a gain, loss or expense.
- CAD is the default (config `reporting.currency` overrides it); `--currency USD` (CLI) or `currency: "USD"` (MCP) switches any report, and `native` lists each account's own currency without converting.

**ACB (CAD reporting only)**

- Computed per security, pooled across all of David's non-registered accounts, since identical shares held in different accounts share one ACB.
- Registered accounts (RRSP, RRIF, TFSA, RESP, FHSA) are excluded; an account-classification setting marks each account, because Quicken's account types don't say which are registered. The skill asks for the classification in session the first time ACB is requested, and unclassified investment accounts appear as findings.
- Buys add cost plus commissions; sells remove a pro-rata share of ACB and produce a realized gain or loss; reinvested dividends add to ACB; splits and consolidations change units, not ACB.
- USD purchases and sales convert to CAD at the rate on each trade date, as the CRA requires, so ACB is correct even when the report is otherwise in USD.
- Return of capital and reinvested (phantom) distributions reduce or increase ACB but come from T3 slips, not Quicken; `quarry` accepts them as a small manual adjustments file per security and year.
- Possible superficial losses (a loss with the same security bought within 30 days before or after) are marked in `acb` with a warning, not a finding, and not adjusted automatically. Positions whose history starts without a purchase (a transfer-in or opening balance) are flagged as findings, since their ACB can't be derived from Quicken alone.
- Output is a per-security ACB history and a realized-gains summary per tax year, as a worksheet to support tax filing and review with an accountant, not a filing.
