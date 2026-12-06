# Strategy lab report: batch 7 "lab"

- Status: incomplete; created 2026-12-06T10:00:00Z
- Spec: v1 1:abc (API build api1)
- Result worker builds: w1
- Reference arm "a", reference variant "default"; report version 1

## Historical memory leakage

Retrospective replay: results ran over seasons that began on or before 2026-12-06 (the batch's creation). An LLM arm's model may have been trained on those seasons' outcomes (breakouts, injuries, final standings), so its results can reflect remembered seasons rather than strategy. They are descriptive only and support no causal claim of a gain; use the prospective protocol for that.

| Arm | Kind | Provider/model | Retrospective runs | Prospective runs | Retrospective seasons |
| --- | --- | --- | --- | --- | --- |
| a | deterministic_policy | baseline/best-available | 5 | 0 | 20232024 |
| b | llm | anthropic/claude-opus-4-8 | 5 | 0 | 20232024 |

## Runs

6 planned, 5 results. By status: complete 5, failed 1.

Excluded from every statistic below:

| Run | Season | Seed | Rotation | Variant | Attempts | Reason | Last error |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 5 | 20232024 | 3 | 0 | research | 1 | failed | boom |

## Outcomes (final roto points)

| Variant | Arm | Runs | Mean | SD | 95% CI | Mean rank | Wins |
| --- | --- | --- | --- | --- | --- | --- | --- |
| default | a | 3 | 12.33 | 1.53 | [8.54, 16.13] | 1.00 | 3.00 |
| default | b | 3 | 7.67 | 1.53 | [3.87, 11.46] | 2.00 | 0.00 |
| research | a | 2 | 9.50 | 0.71 | [3.15, 15.85] | 1.75 | 0.50 |
| research | b | 2 | 10.50 | 0.71 | [4.15, 16.85] | 1.25 | 1.50 |

## Arm contrasts against "a" (paired within each pool)

| Variant | Arm | Pairs | Mean difference | SD | 95% CI |
| --- | --- | --- | --- | --- | --- |
| default | b | 3 | -4.67 | 3.06 | [-12.26, 2.92] |
| research | b | 2 | 1.00 | 1.41 | [-11.71, 13.71] |

## Variant ablations (paired by season, seed and draft rotation)

### research against default (research tool ablation)

researchTools: false → true

| Arm | Pairs | Mean difference | SD | 95% CI |
| --- | --- | --- | --- | --- |
| a | 2 | -3.50 | 2.12 | [-22.56, 15.56] |
| b | 2 | 3.50 | 2.12 | [-15.56, 22.56] |

## Inference cost

- Spent $3.2500 of the $10.0000 budget: $2.5000 on results, $0.7500 on excluded attempts (at least: 2 excluded turns have no known cost).

| Variant | Arm | Provider/model | Runs | Turns | Errored | Skipped | Unknown-cost turns | Known cost | Cost per run | 95% CI | Input/output tokens | Mean latency (ms) |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| default | a | baseline/best-available | 3 | 30 | 0 | 0 | 0 | $0.0000 | $0.0000 | [$0.0000, $0.0000] | 0/0 | 0 |
| default | b | anthropic/claude-opus-4-8 | 3 | 31 | 0 | 0 | 1 | $1.2000 | ≥ $0.4000 | [$0.1516, $0.6484] | 3100/310 | 1000 |
| research | a | baseline/best-available | 2 | 20 | 0 | 0 | 0 | $0.0000 | $0.0000 | [$0.0000, $0.0000] | 0/0 | 0 |
| research | b | anthropic/claude-opus-4-8 | 2 | 23 | 1 | 0 | 0 | $1.3000 | $0.6500 | [$0.0147, $1.2853] | 2300/230 | 1000 |

## Tool usage

| Variant | Arm | Runs | Calls | Calls per run | Accepted | Research calls |
| --- | --- | --- | --- | --- | --- | --- |
| default | a | 3 | 0 | 0.00 | 0 | 0 |
| default | b | 3 | 4 | 1.33 | 3 | 0 |
| research | a | 2 | 0 | 0.00 | 0 | 0 |
| research | b | 2 | 6 | 3.00 | 6 | 4 |

| Variant | Arm | Tool | Research | Calls | Outcomes |
| --- | --- | --- | --- | --- | --- |
| default | b | add_player | no | 4 | accepted 3, validation_rejected 1 |
| research | b | add_player | no | 2 | accepted 2 |
| research | b | search_player | yes | 4 | accepted 4 |

## Prospective evaluation protocol

1. Freeze the spec before the evaluation window starts: record its hash (this batch: 1:abc, spec v1), the puckdb build, every arm's provider and exact model version, the seeds and the reference arm and variant, somewhere timestamped outside puckdb (the wiki history).
2. Pre-register the primary metric: the paired final roto points difference of each arm against the reference arm, and of each variant against the reference variant, with the t-based 95% interval this report computes (report version 1); everything else is secondary.
3. Evaluate only season windows whose first simulated day comes after the freeze and after every LLM arm's model release, so no model can have seen their outcomes.
4. Once the window's data is imported, create the batch with exactly the frozen spec (same hash) and report it with the freeze time as the registration time; every result must read prospective.
5. Report every run: failed, cancelled, paused and budget-skipped runs and their spend stay listed; no run is rerun or dropped after seeing its outcome beyond the spec's attempts per run.
6. Read a gain as causal only when its interval excludes zero on prospective results; retrospective batches only motivate hypotheses.

## Assumptions

- Results are the complete runs whose pool has final standings; every other run, and every attempt that is not a run's result, is listed apart with its spend.
- Final roto points are those of each pool's last standings day (the season window, capped by maxSeasonDays when set).
- Intervals are t-based 95% intervals that treat runs as independent. Runs of one season share its player outcomes and the arms of one pool compete in one zero-sum roto table, so the intervals are optimistic. Arm contrasts are paired within a pool; ablations within season, seed and draft rotation.
- LLM sampling is not seeded: rerunning the batch reproduces baseline arms exactly, not LLM arms.
- Costs are the turns' recorded costs. A turn's cost is unknown when it called a model that recorded none (Ollama's local compute, an unpriced model, a claude-code run reporting no cost); costs with unknown turns are lower bounds.
- Ranks: 1 = first, tied arms sharing the mean of their ranks; wins sum shares of first place (1/k for a k-way tie).

