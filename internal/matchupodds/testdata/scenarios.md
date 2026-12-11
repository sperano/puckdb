# Matchup scenarios: Home vs Away

- League 465.l.5621 (season 2026), week 10, 2026-12-07 to 2026-12-09 (imported)
- Clock 2026-12-09T16:00:00Z; forecast cutoff 2026-12-09
- Week-to-date totals through 2026-12-08
- 4 draws, seed 1; the same request gives the same numbers

**Baseline, Home**: win 0.0%, tie 0.0%, loss 100.0%; matchup points 0.0% (± 0.0 pts); expected categories won 0.25, lost 5.50.

## Baseline categories

| Category | Home now | Away now | Win | Tie | Loss | In play |
|---|---:|---:|---:|---:|---:|---|
| G | 4 | 5 | 25.0% | 25.0% | 50.0% | yes |
| PIM | 0 | 6 | 0.0% | 0.0% | 100.0% | no |
| W | 1 | 1 | 0.0% | 0.0% | 100.0% | no |
| GA (lower wins) | 2 | 5 | 0.0% | 0.0% | 100.0% | no |
| GAA (lower wins) | 2.00 | 2.50 | 0.0% | 0.0% | 100.0% | no |
| SV% | 0.933 | 0.909 | 0.0% | 0.0% | 100.0% | no |

## Goalie appearances (minimum 2)

- Home: 1 so far, 1.0 expected by the week's end (P10-P90 1-1), below the minimum in 100.0% of draws
- Away: 2 so far, 2.0 expected by the week's end (P10-P90 2-2), below the minimum in 0.0% of draws

## Lineups for the rest of the week

Home (roster of 2026-12-09):

- 2026-12-09: Home Skater, Yahoo player 8009

Away (roster of 2026-12-09):

- 2026-12-09: no start

## Scenario 1: sit the skater

Moves:

- bench Home Skater on 2026-12-09

**Verdict: no_clear_change.** Matchup points 0.0% → 0.0% (+0.0 ± 0.0 pts); win 0.0% → 0.0% (+0.0 ± 0.0 pts), tie 0.0% → 0.0% (+0.0 ± 0.0 pts), loss 100.0% → 100.0% (+0.0 ± 0.0 pts); expected categories won 0.25 → 0.00 (-0.25 ± 0.25, noise); the matchup result changes in 0.0% of draws.

| Category | Win | Loss | Points change |
|---|---:|---:|---:|
| G | 25.0% → 0.0% | 50.0% → 100.0% | -37.5 ± 23.9 pts, noise |
| PIM | 0.0% → 0.0% | 100.0% → 100.0% | +0.0 ± 0.0 pts |
| W | 0.0% → 0.0% | 100.0% → 100.0% | +0.0 ± 0.0 pts |
| GA (lower wins) | 0.0% → 0.0% | 100.0% → 100.0% | +0.0 ± 0.0 pts |
| GAA (lower wins) | 0.0% → 0.0% | 100.0% → 100.0% | +0.0 ± 0.0 pts |
| SV% | 0.0% → 0.0% | 100.0% → 100.0% | +0.0 ± 0.0 pts |

Goalie appearances of Home: 1.0 expected (baseline 1.0), below the minimum in 100.0% of draws (baseline 100.0%).

Notes:

- Home Skater stays in the lineup on 2026-12-09: locked in a starting seat by a game already started

Lineups of Home:

- 2026-12-09: Yahoo player 8009

## Scenario 2: scenario 2

Moves:

- add Yahoo player 77, drop Home Skater from 2026-12-09

Not simulated:

- Yahoo player 77 is not an unrostered player of the league's pool on its latest imported roster day

## Coverage

- Forecast: 40 players (38 from the projection, 2 from their position's cohort, 1 sparse), 400 games played before the cutoff, 1 left in the window
- Home: 2 starts left, 1 without a forecast
- Away: 0 starts left, 0 without a forecast

## Warnings

- `unforecast_starts`: Home has 1 start(s) the forecast cannot play, counted as nothing: Yahoo player 8009 2026-12-09

## Interpretation

- every scenario plays the baseline's draws: a change is the moves' effect on the same simulated games, not different luck
- ± is the Monte Carlo standard error of the paired change; a change within 2 of them is marked `noise` and could vanish with more draws
- the standard error leaves out the forecast's own error: a change under 1 percentage point is marked `negligible` and never called better or worse, and every probability is an estimate whose calibration was checked on few weeks
- the verdict reads the change of matchup points: P(win) plus half P(tie)

## Rule issues

- missing max_adds: not stated

## Assumptions

- week-to-date totals are rebuilt from the imported daily rosters (players in a starting slot) and final NHL box scores, not read from Yahoo's scoreboard
- today's games are all forecast, even one already started or over; the forecast's cutoff is the start of today
- the rest of the week is played with the latest imported roster: no add, drop or pending claim; each day's lineup seats the players with a game by forecast value, keeping players locked by a started game
- a start counts the player's simulated line in his club's game; a skater who does not dress and a goalie who does not start add nothing, and a goalie appearance is a start (relief appearances are not forecast)
- ratio categories are ratios of the week's summed components and two teams tie when Yahoo's displayed values are equal (SV% to 3 decimals, GAA to 2)
- a team below the goalie minimum cannot win a goalie category: the other team takes it, and when both are below it is a tie
- a ratio a team has no denominator for loses to a defined one; two undefined ratios tie
- an added player joins the bench on his first day (by default the day a waiver claim made now processes: the pool does not tell free agents from players on waivers), and his drop leaves that day
- a benched player sits on the listed days unless a started game already locked him in; a forced start seats the player ahead of everyone when he has a playable game, a playing status and a free eligible seat; every other choice of the lineups is set by forecast value as in the baseline
- a forced goalie start counts only in the draws where his NHL club starts him
- the opponent plays the baseline's lineups in every scenario

