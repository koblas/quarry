# Retro: import-drift-check
<!-- retro-format: v1 -->

## Profile
| Field | Value |
| --- | --- |
| date | 2026-11-30 |
| surface | go |
| security_sensitive | yes |
| scenarios | 5 approved, 4 runs after folds |
| sizes | small 0, large 4 |
| tokens_total_k | 7704 |
| orchestrator_pct | 2 |
| fix_pct | 3.5 |
| gate_rounds | 2 (1 FAIL) |
| fix_passes | checkpoint 0, gate 1 |
| security_sensitive_paths | 3 |
| majors_refuted | n/a |
| evaluation | 4 of 4 pass conditions met |
| other_or_untagged_runs | 3 |

## Cost by stage
| Stage | k | % |
| --- | --- | --- |
| build | 4281 | 55.6 |
| plan | 1491 | 19.4 |
| review | 830 | 10.8 |
| scope | 444 | 5.8 |
| judge | 391 | 5.1 |
| gate-fix | 121 | 1.6 |
| orchestrator | 146 | 1.9 |

## Escapes
| id | found_in | sev | should_catch | class | surface | cost_k | covering_rule | gap |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| E1 | REVIEW-01 | MAJOR | build | untested-guard | go | 135 | briefs/proof.md → Mutation verification | missed |
| E2 | REVIEW-01 | MAJOR | build | contract-mismatch | go | 135 | none | absent |

## Rule candidates
| rc | target | change | addresses | est_saving_k | kind |
| --- | --- | --- | --- | --- | --- |
| untested-or-arm-accept-drop | briefs/proof.md → Mutation verification | none proposed: the `\|\| Earliest != nil` arm had no isolating test because SCENARIO-02, 03 and 05 mutation checks were never run (STATE.md → Open debts); one feature so far | E1 | 0 | watch |
| refusal-tail-vs-product-copy | briefs/build.md → Build cadence | none proposed: the share-mismatch plus table-drop tail contradicted `components.md:817`, and the test locked the wrong tail in; one feature so far | E2 | 0 | watch |

## Notes
- Both escapes were fixed in one gate-fix run (121k) and one confirming round (149k, PASS WITH FOLLOW-UPS). The 270k is split evenly, 135k each.
- E1 and E2 are each in 1 feature, the first retro in the set, so both stay `watch`.
- E1's covering rule existed and was not applied. The developer left mutation checks for 3 scenarios to the reviewer as open debts, and the reviewer's 18/2 mutant run found the survivor. Count this feature toward any later `tooling` threshold for that class.
- E2 had no brief to cite. The only statement of the rule was the product spec, which the developer's test contradicted. covering_rule is `none` because no pipeline brief names it.
- The plan stage was 19% of cost and every scenario ran at the 5-batch limit. D-3 split the scenarios after sizing predicted 8 batches.

## Metrics

| Scenario | Size | Plan size | Cadence | Dev runs | Checkpoint mutants (killed/survived/invalid) | Checkpoint findings (B/M/m/n) | Checkpoint fix pass |
| --- | --- | --- | --- | --- | --- | --- | --- |
| SCENARIO-01 | large | 5 batches (at the limit of 5), behaviour in 1 package (internal/impor… | test-first | 3 | n/a | off | no |
| SCENARIO-02 | large | 5 batches (at the limit), behaviour in internal/importer plus the sam… | test-first | 3 | n/a | off | no |
| SCENARIO-03 | large | 3 batches | code-first | 3 | n/a | off | no |
| SCENARIO-05 | large | 5 batches (at the limit), behaviour in internal/importer + the layers… | test-first | 3 | n/a | off | no |

### Final gate
| Round | Reviewers run | Findings (B/M/m/n) | Mutants (killed/survived/invalid, secs) | Verdict |
| --- | --- | --- | --- | --- |
| 1 | correctness-reviewer, pipeline:test-reviewer; 3 security-sensitive paths (hunt is manual); full gates run by the runner: go test, golangci-lint | 0/2/7/1 | 18/2/0, 106s | FAIL |
| 2 | correctness-reviewer, pipeline:test-reviewer; 1 security-sensitive path (hunt is manual); full gates run by the runner: go test, golangci-lint | 0/0/1/0 | 1/0/0, 22s | PASS WITH FOLLOW-UPS |

### Tokens
Ledger for `import-drift-check` across 15 project dir(s). Cost-weighted tokens (input=1, cache read=0.1, cache write 5m=1.25, 1h=2.0, output=5.0).

- **Total:** 7,704k weighted — subagents 7,557k, orchestrator 146k (2%)
- **Dollars:** $19.65 at list price — subagents $19.24, orchestrator $0.41 (2%)
- **Agent time:** 1h50m — each run's first to last response, parallel runs each counted; orchestrator 36m is its spawn window, waits included
- **Advisor:** 2 consultation(s) by architect, product-vision, $0.82 (4% of dollars) — the advisor server tool, billed on the advisor model; included above
- Orchestrator window: each spawning session, first to last spawn of this feature; turns outside it are not counted
- Runs: 29 — untagged (kind guessed): 2; kind `other` or no unit: 1
- Raw tokens: input 138k, cache_write_5m 165k, cache_write_1h 1,588k, cache_read 25,635k, output 324k

#### By agent

| Agent | Runs | Model(s) | Weighted | Dollars | Agent time |
| --- | --- | --- | --- | --- | --- |
| developer | 13 | claude-sonnet-5-5 | 4,401k | $8.80 | 51m |
| architect | 5 | claude-opus-5-5 | 1,491k | $5.17 | 12m |
| correctness-reviewer | 2 | claude-opus-5-5 | 474k | $1.63 | 4m |
| product-vision | 1 | claude-opus-5-5 | 444k | $1.55 | 5m |
| judge | 6 | claude-opus-5-5, claude-sonnet-5-5 | 391k | $1.38 | 1m |
| test-reviewer | 2 | claude-sonnet-5-5 | 355k | $0.71 | 1m |
| orchestrator | 1 | claude-opus-5-5 | 146k | $0.41 | 36m |

#### By run kind

| Kind | Runs | Model(s) | Weighted | Dollars | Agent time |
| --- | --- | --- | --- | --- | --- |
| build | 12 | claude-sonnet-5-5 | 4,281k | $8.56 | 50m |
| plan | 5 | claude-opus-5-5 | 1,491k | $5.17 | 12m |
| review | 4 | claude-opus-5-5, claude-sonnet-5-5 | 830k | $2.34 | 5m |
| scope | 1 | claude-opus-5-5 | 444k | $1.55 | 5m |
| judge | 6 | claude-opus-5-5, claude-sonnet-5-5 | 391k | $1.38 | 1m |
| orchestrator | 1 | claude-opus-5-5 | 146k | $0.41 | 36m |
| gate-fix | 1 | claude-sonnet-5-5 | 121k | $0.24 | 1m |

#### By unit

| Unit | Runs | Model(s) | Weighted | Dollars | Agent time | Token share | Dollar share |
| --- | --- | --- | --- | --- | --- | --- | --- |
| SCENARIO-01 | 5 | claude-opus-5-5, claude-sonnet-5-5 | 1,879k | $4.37 | 20m | 24% | 22% |
| SCENARIO-05 | 5 | claude-opus-5-5, claude-sonnet-5-5 | 1,513k | $3.54 | 15m | 20% | 18% |
| SCENARIO-02 | 5 | claude-opus-5-5, claude-sonnet-5-5 | 1,317k | $3.11 | 13m | 17% | 16% |
| SCENARIO-03 | 5 | claude-opus-5-5, claude-sonnet-5-5 | 957k | $2.38 | 11m | 12% | 12% |
| REVIEW-01 | 5 | claude-opus-5-5, claude-sonnet-5-5 | 943k | $2.61 | 5m | 12% | 13% |
| feature | 1 | claude-opus-5-5 | 444k | $1.55 | 5m | 6% | 8% |
| ? | 1 | claude-opus-5-5 | 355k | $1.28 | 4m | 5% | 7% |
| REVIEW-02 | 2 | claude-opus-5-5, claude-sonnet-5-5 | 149k | $0.41 | 1m | 2% | 2% |
| orchestrator | 1 | claude-opus-5-5 | 146k | $0.41 | 36m | 2% | 2% |

**Implementer runs:** 13 — median 312k, p90 508k, max 864k weighted

### Evaluation
4 of 4 pass conditions met, as written before the build.

| Metric | Pass when | Was | Result |
| --- | --- | --- | --- |
| gate_rounds | <= 2 | 2 | pass |
| dev_runs_max | <= 8 | 3 | pass |
| stops | <= 1 | 1 | pass |
| cost_per_scenario_usd | <= 5 | 4.91 | pass |
