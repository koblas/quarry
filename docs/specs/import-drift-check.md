# Drop check between imports

<!-- spec-check: v4 -->

## Intent and out of scope

**Primary goal**: a sync never quietly replaces the store with one that has lost a large part of its history. `quarry sync` compares each new import with the store it would replace and refuses a large drop in transactions, splits or accounts, or a large jump in the earliest transaction date, unless the user passes `--accept-drop`. For David and for Claude or the monthly job reading quarry's numbers, so wrong totals never appear without a warning.

**Out of scope**: fixing the data in Quicken; alerts outside the CLI; changes to balance reconciliation (#52); checking categories, payees, tags, split tags, transfers, securities, prices or investment transactions; checking the latest transaction date; a config key for the threshold.

**Excluded paths**: none

**Run**: unattended

**Area**: `components`

**Screens**: none

## Decisions

- D-1 (2026-11-30): `quarry sync` (and `sync --from`) compares the new import's row counts and earliest transaction date with the store it would replace, and refuses a large unexplained drop with exit 1, leaving the store unchanged and the snapshot kept. Large = transactions, splits or accounts falling by more than 10% and at least 50 rows, or the earliest transaction moving more than 30 days later. Increases never fail. `quarry sync --accept-drop` lets one drop through; `--from` rollbacks are gated like any sync. The refusal follows the existing validation-failure shape. First sync passes. Run unattended — confirmed at the kickoff.
- D-2 (2026-11-30): keep the `import_runs.drop_accepted` column product-vision ruled, so an accepted drop leaves a trace — confirmed by the user at scenario approval.
- D-3 (2026-11-30): the approved SCENARIO-01 is split by behaviour into SCENARIO-01 to 04 and the approved SCENARIO-02 becomes SCENARIO-05, with Expect cells unchanged, the first case of each new scenario re-tagged from `edge` to `happy`, and SCENARIO-04 folded into SCENARIO-02 — the sizing pass predicted 8 batches against the limit of 5.

## Scenarios

### SCENARIO-01 — user syncs after Quicken lost a large share of transactions, splits or accounts

Action: `quarry sync`
Size: large
Issue: #226
Acceptance test: `cmd/quarry/run_sync_drop_test.go` `Test_run_sync_refuses_when_transactions_fell_by_more_than_10_percent_since_the_previous_import`

| Case | Kind | Given | Expect |
| --- | --- | --- | --- |
| 01.1 | happy | previous store has 1,000 transactions; new snapshot has 800 | exit 1; stderr `quarry: validation failed: transactions fell by more than 10% since the previous import; … was not changed; each difference is listed on stdout; if that data was removed in Quicken on purpose, run quarry sync --from <id> --accept-drop; otherwise restore it in Quicken and run quarry sync`; stdout `Drop      TOO LARGE since the previous import` with a `  ! transactions` row; store unchanged; snapshot kept |
| 01.2 | empty | no previous store (first sync) | exit 0; stdout `Drop      not checked: no previous store` |
| 01.3 | edge | previous 1,000 transactions, now 900 (exactly 10%, 100 rows) | exit 0; stdout `Drop      none since the previous import` |
| 01.4 | edge | previous 1,000 transactions, now 899 (just over 10%) | exit 1; the `  ! transactions` row reads `fell 101 (10.1%)` |
| 01.5 | edge | previous 400 transactions, now 351 (12.25%, 49 rows) | exit 0; stdout `Drop      none since the previous import` |
| 01.6 | edge | previous 400 transactions, now 350 (12.5%, 50 rows) | exit 1; stderr clause `transactions fell by more than 10% since the previous import` |
| 01.7 | edge | transactions and splits both fall past the threshold | stderr clause `transactions and splits fell by more than 10% since the previous import` |
| 01.8 | edge | categories, payees and tags fall 90%; checked tables unchanged | exit 0; stdout `Drop      none since the previous import` |
| 01.9 | error | the drop and a balance mismatch both fail | exit 1; stderr has both clauses joined with ` and ` and ends with the existing balance tail; the line does not offer `--accept-drop` |
| 01.10 | edge | `sync --from <older snapshot>` past the threshold | exit 1; the same refusal as 01.1 |

### SCENARIO-02 — the earliest transaction moved much later

Action: `quarry sync`
Size: large
Issue: #227
Acceptance test: `cmd/quarry/run_sync_drop_test.go` `Test_run_sync_refuses_when_the_earliest_transaction_moved_more_than_30_days_later`

| Case | Kind | Given | Expect |
| --- | --- | --- | --- |
| 02.1 | happy | earliest transaction moves 31 days later | exit 1; stderr clause `the earliest transaction moved from <previous> to <now>`; stdout row `  ! earliest transaction  previous … now … later by 31 days` |
| 02.2 | edge | earliest transaction moves 30 days later; counts unchanged | exit 0; stdout `Drop      none since the previous import` |
| 02.3 | edge | new import has no transactions; previous had some | exit 1; stderr clause `the import has no transactions, where the previous one started <previous>`; stdout row ends `now none` |
| 02.4 | edge | row counts grow and the earliest date moves earlier | exit 0; stdout `Drop      none since the previous import` |

### SCENARIO-03 — the previous store cannot be read, so the drop check is skipped

Action: `quarry sync`
Size: large
Issue: #228
Acceptance test: `cmd/quarry/run_sync_drop_test.go` `Test_run_sync_skips_the_drop_check_with_a_warning_when_the_previous_store_cannot_be_read`

| Case | Kind | Given | Expect |
| --- | --- | --- | --- |
| 03.1 | happy | previous store cannot be read | exit 0; stdout `Drop      not checked: the previous store could not be read`; stderr `quarry: warning: cannot compare this import with the previous store (<reason>); the drop check was skipped` |

### SCENARIO-04 — `--json` reports the refused drop

Action: `quarry sync --json`
Size: small
Issue: #229
Acceptance test: `cmd/quarry/run_sync_result_test.go` `Test_run_sync_json_reports_a_refused_drop`

| Case | Kind | Given | Expect |
| --- | --- | --- | --- |
| 04.1 | happy | `--json` on a refused drop | `store.built` false; `store.drop` is `{"compared": true, "accepted": false, "tables": [{"table": "transactions", "previous": 1000, "now": 800}], "earliest_transaction": null}` |

### SCENARIO-05 — user lets an expected drop through

Action: `quarry sync --from <id> --accept-drop`
Size: large
Issue: #230
Acceptance test: `cmd/quarry/run_sync_drop_test.go` `Test_run_sync_from_the_refused_snapshot_with_accept_drop_rebuilds_the_store`

| Case | Kind | Given | Expect |
| --- | --- | --- | --- |
| 05.1 | happy | the refused snapshot from 01.1 | exit 0; store rebuilt with 800 transactions; stdout `Drop      ACCEPTED since the previous import (--accept-drop)` with a `  ! transactions` row; the latest `import_runs.drop_accepted` is true |
| 05.2 | empty | `--accept-drop` given and nothing dropped | exit 0; stdout `Drop      none since the previous import`; `drop_accepted` is false |
| 05.3 | edge | the next plain sync after an accepted drop, same data | exit 0; compares against the store 05.1 built; stdout `Drop      none since the previous import` |
| 05.4 | error | `--accept-drop` with a drop and a balance mismatch | exit 1; stderr `validation failed:` with the balance clause and the existing balance tail; store unchanged |
| 05.5 | edge | `--json` with an accepted drop | `store.drop.accepted` true; `store.built` true |

## Links

- Triage brief: posted on #53
- Feature issue: #53
- Product spec: [components → Drop check against the previous import](../product/components.md#drop-check-against-the-previous-import)
- Product decisions: [decisions → Drop check between imports](../product/decisions.md#2026-11-30--drop-check-between-imports-import-drift-check-53)
- Validation requirement: [testing → Testing and validation](../product/testing.md#testing-and-validation)
