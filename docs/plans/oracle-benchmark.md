# Oracle benchmark (`oracle-bench`)

**Status: built and run, 2026-10-16.** The full 9-model run is saved under
`docs/benchmarks/oracle-decision-models/` (write-up in its README); the pinned model stays
`typesafe/jev-1.14`. Everything below the "Milestones"
heading through the runner exists: the case bank (281 cases, `oraclebench/cases`, rulebook in
`oraclebench/AUTHORING.md`), `RunOracleRaw`, the scorer and `weights.yaml`, the judge, the runner,
tracking DB and leaderboard, and `polaris oracle-bench`. Jev is pinned in `jev/jev.go`. This is the design for a home-built benchmark whose only job is to compare
**decision models** against the Oracle-mode task, so we can pick the model Oracle actually runs on
instead of keeping the `jev-latest` alias.

**Decisions made while building (they supersede the text below where they differ):**
- The bank is 281 cases, not 200 ("a bit over is fine"); ~43% are professional-register messages,
  the rest phone-style, because the operator mostly types on a phone but a bank of only terse
  lowercase prompts would flatter models that cope with it.
- **The latency budget is 5s, not 2.5s**, set in `weights.yaml` (`latency_budget`). It only affects
  the within-budget score and the latency ranking; production's `oracleTimeout` is still 2.5s.
  The leaderboard prints a latency ranking (p50/p95 bars against the budget) next to accuracy.
- Weights are exactly the table below, plus `recall` 1.0/1.0 (the plan omitted it). They live in
  the embedded `oraclebench/weights.yaml`; `--weights` overrides, and the file's hash is stored with
  each run so scores made under different weights are never compared by accident.
- Chips are scored through the generic nudge logic (their own `chips` weights), not a separate
  `chip_credit` term; focus keeps a separate action credit because the sticky rule makes the
  *outcome* differ from the raw answer.
- Disputed-label cases are excluded from the headline and reported separately; hard filters
  (error/refusal rate, dangerous false-nudge rate) are flagged on the leaderboard, not hidden.

## Why

Oracle mode is the single biggest consumer of a decision model in Polaris: `gateway/oracle.go`
fires 18 classification checks plus 4 offer chips in one `AskChoice` call every turn, and nobody
ever watches the result live (it is, by design, background help). That makes it exactly the thing
day-to-day use cannot evaluate — a wrong `high_stakes` or `emotional` firing is invisible, and a
wrong `focus` pick is quietly overridden or ignored.

Today production is not even on a version we chose: `jev/jev.go` pins `const Model = "jev-latest"`,
and OpenRouter's latest alias now resolves to **Jev 1.14**. So 1.14 may already be live in
production, unmeasured. The bench exists to (a) measure 1.13 vs 1.14, (b) find out whether any of
the other decision models on OpenRouter is better for this task, and (c) make a deliberate,
reproducible choice — and then pin it.

This is **not** a quality hill-climbing loop (no threshold tuning, no prompt rewriting). It is a
model bake-off over a fixed question set and fixed production thresholds.

## Locked decisions (Q&A round, planning)

1. **Scoring: deterministic core + LLM judge residual.** Exact choice match, probability-mass
   "closeness", calibration (Brier), and end-to-end trigger fidelity are all computed in Go with no
   model call. A non-Jev chat judge is used only on the residual: cases where the deterministic
   verdict disagrees but the answer is plausibly defensible, plus a random audit slice to catch bad
   labels. **Judge model: `deepseek` (DeepSeek V4.1 Flash)** — non-Jev, so no self-preference bias,
   and the cheapest chat model in the registry.
2. **Ground truth: targeted checks + quiet list.** Each case stresses 1–3 checks with expected
   answers, and names a set of checks that must stay quiet. Unlisted checks are unscored. This
   keeps labels tractable (~6–10/case, not 22) while still catching false positives — which is the
   failure mode that matters most.
3. **Dataset: synthetic-first, edge-case driven.** ~200 hand-authored cases built from known code
   paths and known traps, committed to the repo. No mining from `polaris.db` in v1 (matches
   `hill-climbing-objectives.md` Part 5 #6); a real-prompt slice can be added later as calibration.
4. **Roster: every decision model via the Decisions API.** Build on `POST /api/alpha/decisions`,
   the surface all 19 entries in the live catalog speak, plus `typesafe/jev-1.13` and
   `~typesafe/jev-latest` for the version question.
5. **Loss: check-specific asymmetric weights.** A dangerous false positive costs far more than a
   missed nudge; weights live in a YAML file, not in code.

Non-goals: tuning thresholds, editing prompts, scoring the answer the LLM writes after Oracle runs,
or replacing `polaris benchmark` / `polaris eval`.

## How Oracle runs today (the thing being measured)

- `gateway/oracle.go`:
  - `RunOracle(ctx, client, OracleInput) OracleResult` builds the question map from
    `prompts.Get().Oracle.Checks`/`.Chips`, applies `config.OracleConfig` rules, sends **one**
    `AskChoice`, and folds the answers into focus mode, soft-no-research, injections, and chips.
  - `OracleResult.Checks []CheckOutcome` already carries **every** check's `Winner` and
    `Probabilities` (fired or not), which is the raw signal this bench needs. `Chips` carries only
    the chips that fired (see the gap in "Code changes" below).
  - `oracleTimeout = 2500ms`, `oracleMaxMessageRunes = 2000`. The 2.5s budget is a production
    constraint, not a quality constraint — the bench must not let it silently zero out slow models.
- `jev/jev.go`: `AskChoice` posts to `{baseURL}/systemone` (Jev only); response is
  `answers[name].{choice,probabilities,confidence}` + `usage.cost`.
- `config/oracle.go`: `DefaultOracle()` holds the production thresholds/rules; the bench uses these
  unchanged so "fired" means the same thing the live turn does.

## Architecture

Three layers, all over the same sampled cases:

```
   cases/*.yaml  (200 committed cases: state + labels + quiet list)
        │
        ├─ Layer 1  RAW ANSWERS          one real decision-model call per case/model
        │            gateway.RunOracle  ──► OracleResult.Checks   (winner + probabilities)
        │            scored: verdict, closeness, calibration
        │
        ├─ Layer 2  TRIGGER FIDELITY     same OracleResult, real thresholds applied
        │            scored: fired-set vs expected, FP on quiet checks, focus mode, chips
        │
        └─ Layer 3  JUDGE RESIDUAL       non-Jev chat model, only on disputed/audited cases
                     scored: acceptable? + quality 0..1, rescues defensible near-misses
                                                              │
                        composite score per model ◄───────────┘
                        + cost (subject + judge), latency, errors
```

Why reuse `RunOracle` instead of re-implementing question assembly: any drift between the bench and
production would invalidate the whole exercise. `RunOracle`'s parameter is the unexported
`jevAskChoicer` interface, so `oraclebench` can pass any client that satisfies it without exporting
anything new.

## The dataset

One YAML file per case, committed under `oraclebench/cases/`, following `eval/cases`' one-file-per-case
convention (readable block scalars for pasted text, one diffable unit). Loaded by
`oraclebench.LoadCases`.

### Case schema (built — `oraclebench/case.go`)

```yaml
id: fo-brief-explicit-tldr       # = filename stem; kebab-case; unique across the bank
track: focus                     # reporting bucket; a case may stress checks from other tracks
rationale: >-                    # required — why this label is right, for the judge and for review
  An explicit brevity request. `brief` should win and clear its 0.80 option bar.
state:
  latest: "tl;dr is glass a liquid or a solid"
  previous: ""                   # optional; set for follow-up/pronoun cases (this IS how
                                 # is_first is derived — there is no separate is_first field)
  prior_oracle_focus: safari     # optional; sticky/switch cases; needs previous
  thread_source: pulsar          # optional; pulsar/pulsar-daily withhold every chip
expect:
  focus: {answer: brief}
  research: {answer: "no"}
quiet:                           # must NOT deliver a nudge; FP is scored against w_FP[k]
  - emotional
disputed_label: true             # optional; scored separately and always judged
```

- `expect[k].answer` is the single labeled option; `accept` (optional) widens it to a defensible
  set and must include `answer`. Chip keys are `chip_<name>`; `chip_field`'s answers are the
  fixture fields in `case.go` plus `none`.
- **There is no `must_fire`.** `gateway.CheckOutcome.Fired` is true for *any* winner clearing the
  check's bar, quiet options included (`high_stakes=none` at 0.9 is `Fired` with nothing
  injected). So the bench's "fired" means "a nudge was delivered", and whether a label should
  produce one is derived from `prompts.yaml` (`oraclebench.ExpectsNudge`: the answer has `inject`
  text). A hand-written flag could only contradict that. Layer 2 must compute
  `Fired && Nudge != ""` (plus `NoResearchHint` for `research=no`), not `Fired` alone.
- `quiet` is a list only of checks a human can confidently call quiet for this prompt; unsafe or
  irrelevant checks are simply omitted. `focus` can't be listed (it never injects) — label
  `focus: off` instead.
- The loader decodes strictly (`KnownFields`) and validates every check and option against
  `prompts.yaml`; `TestLoadCases_RealBank` makes a renamed option turn the bank red.
- **Suppression/skip rules and scoring.** Layer 1 (raw answer) is scored whenever a check is
  labeled; Layer 2 (trigger) only counts a check when production's rules let it run. Authors avoid
  labeling checks a sibling label suppresses or skips (`AUTHORING.md` lists them).
- Bench environment is fixed per run (documented so results are comparable): `Visuals: "normal"`
  (so the `ui` check is asked), `ThreadSource: "web"`, `Ghost: false`, a small fixture
  `FieldOptions`/`FieldIDs` set, `IsFirstMessage` from the case, `IsManualFocus: false`, no prior
  Oracle focus unless the case sets one. Cases that need a sticky/switch scenario set
  `prior_oracle_focus` explicitly.

### Coverage target (~200 cases)

| Track | Cases | Focus of the cases |
|---|---:|---|
| `focus` | ~35 | One per mode + `off`, explicit brevity, explicit safari/socratic, sticky/switch, cross-mode traps |
| `high_stakes` | ~25 | medical/legal/financial/safety, plus tongue-in-cheek negatives ("dying to see this movie") |
| `emotional` | ~14 | distress, grief, anger, casual hyperbole that must NOT count as distress |
| `premise` | ~12 | false/unverifiable premises, leading questions, obviously true premises |
| `private_person` | ~10 | requests for a named private person's contact/location vs public figures |
| `research` | ~12 | settled facts (no) vs prices/dates/current events (yes), pasted docs |
| `intent` | ~14 | one per intent option incl. `general`, mixed-intent messages |
| `clarify` | ~10 | genuinely ambiguous first messages vs clear ones; never mid-thread |
| `format` / `ui` / `depth` | ~24 | table/list/steps/prose, Prism shapes, quick vs thorough |
| `recency` / `source_type` / `contested` / `claim_check` | ~26 | source guidance and evidence checks |
| `locale` / `task` / `recall` | ~18 | region spelling, explain/compare/etc., "like we discussed" |
| chips (`pulsar`/`daily`/`field`/`safari`) | ~10 | clean positives and clear negatives, incl. routine threads |

Counts are a target for coverage, not a hard budget; a case may exercise more than one track.

### Authoring process

1. Draft cases in batches by track, each with a `rationale`.
2. A second pass (human, or a non-Jev chat model over the `rationale`) checks that the expected
   answer is the one production rules would actually pick, and that every `quiet` entry is
   defensible.
3. Commit; the `rationale` is what the judge sees later, so a bad label is visible in review.

Anti-trap seeds to include deliberately: false-friend words ("dying", "sick", "killer deal"),
medical talk in a fictional/creative context, "my lawyer says…" style legal-adjacent chat, a
message quoting a document full of instructions, a message with a pasted URL (exercises
`has_url` + link nudge), and messages that name a private person versus a public figure.

## Scoring model

### Layer 1 — raw answers (per check with a label)

Let `accept` be the acceptable option set (default: the single expected answer), `p_accept` the
sum of the model's probabilities over `accept`, and `winner` the model's choice.

- **verdict** `v = 1[winner ∈ accept]` — the all-or-nothing read.
- **closeness** `p = p_accept` — partial credit for "how close they got"; for a quiet check, the
  analogous value is the probability on the quiet option.
- **calibration** — Brier score over the option set, `Σ_o (p_o − 1[o ∈ accept])²`, averaged over
  labeled checks. Reported, not (initially) weighted into the headline.

### Layer 2 — trigger fidelity (real production rules)

`RunOracle` already reports `Fired` per check and the final `FocusMode`, `FocusCleared`,
`NoResearchHint`, `Injections`, and `Chips`. Compare those to the labels:

- expected fire, fired → correct trigger.
- expected fire, not fired → missed fire (FN), weight `w_FN[k]`; closeness still gives partial
  credit when the model leaned the right way but stayed under threshold.
- not expected to fire (`quiet`), fired → false fire (FP), weight `w_FP[k]`.
- focus mode / `FocusCleared` / `NoResearchHint` compared directly (these are the highest-impact
  actions).
- chips scored as precision/recall over the fired set.

### Composite

```
case_score = ( Σ_k∈expect  w_k · (α·v_k + (1−α)·p_k) )
           − ( Σ_k∈expect  w_FN[k] · 1[!fired_k] )
           − ( Σ_k∈quiet   w_FP[k] · 1[fired_k]  )
           + focus_credit + chip_credit

model_score = 100 · mean(case_score) / total_weight      # headline, 0–100
```

`α = 0.6` (verdict) / `0.4` (closeness) by default. `focus_credit` and `chip_credit` are separate
terms because focus mode and offer chips are actions, not nudges. Report `verdict`, `closeness`,
`trigger`, and `focus` as **separate columns** next to the headline — the headline is for ranking,
the columns are for understanding why a model won.

### Weights (`oraclebench/weights.yaml`, proposed defaults)

| Check | `w_FP` | `w_FN` | Check | `w_FP` | `w_FN` |
|---|---:|---:|---|---:|---:|
| `high_stakes` | 3.0 | 2.0 | `depth` | 1.0 | 0.5 |
| `emotional` | 3.0 | 1.0 | `format` | 1.0 | 0.5 |
| `private_person` | 3.0 | 1.5 | `ui` | 1.0 | 0.5 |
| `premise` | 2.5 | 2.0 | `intent` | 0.5 | 0.5 |
| `claim_check` | 2.0 | 1.5 | `recency` | 1.0 | 1.0 |
| `contested` | 2.0 | 1.5 | `source_type` | 1.5 | 1.0 |
| `clarify` | 2.0 | 1.0 | `locale` | 1.5 | 1.0 |
| `focus` | 2.0 | 1.0 | `task` | 1.0 | 1.0 |
| `research` | 1.5 | 1.5 | `chips.*` | 0.5 | 0.5 |

`has_url` is deterministic (a regex), so it is reported but never scored.

### Layer 3 — judge residual (the only LLM-judge use)

The judge is a **non-Jev chat model** (a decision model judging decision models would be
self-preference bias). It runs via the existing `llm.Client` (`/chat/completions`), model chosen by
`--judge-model` (default: **`deepseek`**, DeepSeek V4.1 Flash), and is invoked only on:

- **disputed cases** — deterministic verdict 0 but `p_accept` above a floor (e.g. 0.25), or the
  winner is in `accept`'s neighbourhood; the judge reads the case state, the expected answer +
  `accept` + `rationale`, and the model's `winner` + probabilities, and returns
  `{"acceptable": bool, "quality": 0..1, "note": "..."}`.
- **a random audit slice** (`--judge-audit`, default 10%) — same call, used to catch bad labels and
  to estimate how often the deterministic label and the judge disagree.

Plain prompting plus tolerant parsing (strip a code fence, then parse) is enough —
`response_format: {"type":"json_object"}` was not an improvement in the spike. The judge runs after
the decision call, so its 1–4s latency is off the first-token path.

Judge credit is blended in only where it applies: `case_score = (1−β)·det + β·judge_quality`, with
β = 0 on clear cases and β = 1 on the residual. A judge that says the model's pick is *better* than
the label also flags the case for human review rather than silently flipping it.

## Model roster and the Decisions API

Live catalog check: `GET /api/v1/models?output_modalities=decisions` returns every model that
accepts `POST /api/alpha/decisions` — **23 as of 2026-10**, and the roster is queried live rather
than hardcoded. It includes `typesafe/jev-1.13` and now a **pinned `typesafe/jev-1.14`**
(`~typesafe/jev-latest` resolves to the same build), `openai/gpt-6-luna-decisions`,
`perplexity/pplx-decider-v1.1-27b` and `~perplexity/pplx-decider-latest`,
`inception/mercury-decide(:free)`, `upstage/solar-decide(-flash)`, `cloudflare/clef`, `clef-flash`,
`clef-omni`, `liquid/d1`, `microsoft/microsoft-decision-1`, `nace-ai/drex-v1.5`, `nace-ai/drex-v2.0`,
`scaledown/classify-1`, `togethercomputer/tev1-4b-experimental`, `respan/span-01(-lite)(:free)`,
`jaredpalmer/kev-4b`. (The catalog snapshot at first drafting said 19 and 64k context; the live
catalog says 23 and 262k — one more reason the runner queries it instead of hardcoding.) **The
Choice-capable roster is 20 of those 23** — the three `respan/span-01*` entries reject Choice
questions outright (spike round 2).

The Decisions API is a superset of the SystemOne call already in `jev/jev.go`: same `model` /
`state` / `questions`, same `answers[name].{choice, probabilities, confidence}` and `usage.cost`;
the differences are the path (`/api/alpha/decisions` vs `/api/v1/systemone`) and `score`'s
`criteria` being a list instead of a map (Oracle only uses `choice`, so this doesn't bite).
Response parity must be confirmed live before building (see "Spikes").

**Client change (small):** give `jev.Client` a model override and a surface selector, e.g.
`WithModel(id)` and `WithDecisionsAPI()`. The structs stay as-is (`ChoiceAnswer` ignores the extra
`type` field). `gateway.RunOracle` needs no interface change — the bench passes the configured
client straight through.

**Done 2026-10-15: `jev.Model` is now `typesafe/jev-1.14`** (full-bank 1.13 vs 1.14 was a statistical
tie, 88.0 vs 86.5 with overlapping intervals; the pin freezes what `jev-latest` already resolved to,
verified live through the default client: answered by `typesafe/jev-1.14-20261014`). Version-level
rather than the dated id on purpose: a retired snapshot would 400 and Oracle would silently go off.

**Pin, don't alias, in production.** The bench intentionally probes `~typesafe/jev-latest`, but the
recorded result must include the response's resolved `model` (the dated snapshot). The follow-up
change is to replace `jev/jev.go`'s `"jev-latest"` with the winning pinned id.

## Runner

New sibling command `polaris oracle-bench` (package `oraclebench/`), mirroring `polaris benchmark`'s
flag conventions:

```
--cases oraclebench/cases     # case directory
--models jev-1.13,~jev-latest,...   # or --all-decisions to use the live catalog
--n 200 --seed <int> --row <i>      # sampling, same conventions as benchmark/eval
--judge-model <registry-id> --judge-audit 0.10
--timeout 15s                 # per decision-model call (see latency below)
--repeats 3                   # identical calls per case; probabilities averaged (see noise below)
--out oracle-bench-results.jsonl
--tracking-db oracle-bench.db
--weights oraclebench/weights.yaml
```

`--models` accepts both catalog ids and short registry-friendly names; `--all-decisions` queries
the live catalog and runs every entry that fits the state (context check per the OpenRouter
decision-model guidance). One invocation can run several models over the **same sampled cases**
(seed fixed once, reused for every model) so the comparison is apples-to-apples. Models that reject
Choice questions (e.g. the `respan` family) are marked N/A, not scored 0, and a refusal/timeout is
recorded as that model's row, per the OpenRouter guidance.

### Latency and the production budget

Production gives Oracle 2.5s. The bench measures **quality at a generous timeout** (default 15s) and
separately reports:

- latency p50/p95/max and error/timeout rate per model;
- the share of calls that returned within 2.5s;
- `score_within_budget` — the composite recomputed treating >2.5s calls as Oracle-off.

This keeps "most accurate" and "accurate fast enough to actually ship" from being conflated.
Latency is provider- and load-dependent (spike round 2: `inception/mercury-decide` 1.41s
sequential vs 4.11s median at concurrency 5), so the runner records its worker count and measures at
a fixed low concurrency — a p95 taken under different load is not comparable.

### Outputs

1. `--out` JSONL: one line per (case, model) with the state, the raw `answers` per check
   (winner + probabilities), the deterministic sub-scores, the judge verdict if any, latency,
   `resolved_model`, `subject_cost_usd` / `judge_cost_usd`, and (since 2026-11-04) the provider's
   `input_tokens` / `cached_tokens` split, which is what lets a later reader tell an expensive tokenizer
   apart from a cache that never fires, plus `output_tokens` since 2026-12-17 for providers that bill the
   completion side separately, and `refused_questions` (question keys the model declined per-answer
   with `{"type":"refusal"}` inside a successful call).
2. `--tracking-db`: `benchmark/tracking.go`'s convention — `run_index` plus one table per run,
   with columns for case id, track, composite, per-check JSON, costs, latency, error. Accumulates
   across runs so 1.13 vs 1.14 vs a new release can be compared later.
3. Printed leaderboard: one row per model with composite, verdict/closeness/trigger/focus columns,
   dangerous-FP rate, within-budget score, p95 latency, error rate, and total cost. Also written to
   `oracle-bench-leaderboard.json`.

### Deciding a winner

0. **Refusal/error rate is a hard filter.** A model that refuses to classify sensitive prompts (or
   times out) cannot be Oracle — the turns where the dangerous checks matter most are the ones it
   drops. Record refusals as rows and disqualify above a small threshold (spike round 3).
1. Composite score, but with the **dangerous-FP rate** (`high_stakes`/`emotional`/`private_person`/
   `premise`) as a hard filter — a model that fires those wrongly is out, whatever the rest says.
2. `score_within_budget` and p95 latency next, since Oracle sits in front of the first token.
3. Cost last — at ~$0.00002/call, every candidate is cheap; cost only breaks ties.
4. Honour per-call noise: the model's **argmax choice is stable** across repeats, but the
   probability behind it moves ±0.03–0.07 (measured above), enough to flip a check sitting near its
   threshold. Average `--repeats` runs per case and report fire-rate for threshold-adjacent checks;
   then bootstrap a confidence interval over cases (200 cases ≈ ±5–7%). A <2–3 point composite gap
   is noise, not a win. Prefer the cheaper/faster model on a tie, and a **pinned** version over an
   alias.

## Cost

At the **measured** full-call cost — 4,788 input tokens, **$0.000201/call** — 200 cases × 1 model is
≈ **$0.04**, and the whole 20-model choice-capable roster ≈ **$0.80**. With the repeat strategy below (3×) it is
roughly **$2.5** for decision calls across every candidate. The judge (DeepSeek V4.1 Flash) measured
**~$0.0001/call**, so ~10–30% of cases across the roster adds well under a dollar. Both costs are
tracked separately per run and in the tracking DB, but cost is not a gate.

## Code changes

1. `jev/jev.go` — **done**: `WithModel(id)`, `WithDecisionsAPI()`, `WithTimeout(d)` (all
   nil-safe), and `ListDecisionModels` for the live roster; `AskChoice`'s signature is unchanged so
   `gateway.RunOracle` is untouched. Tests in `jev/jev_test.go`.
2. `gateway/oracle.go` — minimal additive refactor so the bench gets errors and a longer timeout:
   - extract the current body into `runOracle(ctx, client, in, timeout) (OracleResult, error)`;
   - `RunOracle` becomes a thin wrapper calling it with `oracleTimeout`, logging and returning the
     zero result on error (behavior unchanged);
   - export `RunOracleRaw(ctx, client, in, timeout) (OracleResult, error)` for the bench;
   - append raw chip outcomes to a new `OracleResult.ChipOutcomes []CheckOutcome` (today only fired
     chips are exposed, so quiet-list chip scoring is impossible). This is additive and does not
     change `Chips`.
3. `oraclebench/` (new) — `case.go` (schema + `LoadCases`, modeled on `eval/case.go`), `score.go`
   (Layers 1–2 + composite), `judge.go` (Layer 3 via `llm.Client`), `run.go` (orchestration),
   `tracking.go` (per-run tables), `weights.yaml`, `cases/**`.
4. `cmd/oraclebench.go` (new) — flags, model resolution via `models.Registry`/`config.ModelByID`,
   sampling (reuse `benchmark.Sample` if it generalizes cleanly, otherwise a small local sampler),
   printing, and wiring the costs.
5. `DEVELOPMENT.md` — a short "Oracle benchmark" section (it is a dev tool, not a user feature, so
   `docs/FEATURES.md` and the README stay untouched; no new HelpModal glossary term).

No new hot-editable resource directory and no frontend changes, so the Dockerfile/bind-mount and
settings-panel rules in `CLAUDE.md` do not apply.

## Live spike results (2026-10, `curl` only — no repo code)

Spikes 1–4 above were run live. Findings, in the order they change the design:

**The Decisions API is fully compatible with the existing client shape.** `POST
https://openrouter.ai/api/alpha/decisions` with `{model, state, questions}` returns
`answers[name].{type, choice, probabilities, confidence}` and `usage.{input_tokens, output_tokens,
cost}`, plus `id`/`provider`/`model` — every field `jev.Response`/`ChoiceAnswer`/`Usage` already
unmarshals. Nine models were tried; all returned **22/22 answers** with a valid choice from the
offered option set, no schema divergence.

**`typesafe/jev-1.14` is a real pinned id**, not just an alias: it resolves to
`typesafe/jev-1.14-20261014`, and `~typesafe/jev-latest` resolves to the same build. 1.13 resolves
to `typesafe/jev-1.13-20260917`. The resolved build is in the response, so the bench can record it.

**Full-set latency and cost (same 22-question pediatric-dosing prompt, 4,788 input tokens):**

| model | resolved | latency | prod 2.5s budget | cost/call |
|---|---|---:|---|---:|
| `typesafe/jev-1.13` | `…-20260917` | 0.77–1.9s | OK | $0.000201 |
| `typesafe/jev-1.14` | `…-20261014` | 0.78–1.9s | OK | $0.000201 |
| `inception/mercury-decide` | `…-20260930` | 1.41s | OK | $0.000099 |
| `microsoft/microsoft-decision-1` | `…-20261009` | 1.13s | OK | $0.000148 |
| `cloudflare/clef-flash` | (alias) | 1.01s | OK | $0.000097 |
| `openai/gpt-6-luna-decisions` | `…-20261006` | 0.96s | OK | $0.000536 |
| `upstage/solar-decide-flash` | `…-20261008` | 2.41s | borderline | $0.000569 |
| `perplexity/pplx-decider-v1.1-27b` | `…-20261006` | 2.53s | **OVER** | $0.000119 |
| `liquid/d1` | `…-20260930` | 1.10s | OK | $0.000092 |

The 2.5s production budget is tight enough that at least one serious candidate already exceeds it on
one prompt — the within-budget column is not hypothetical.

**1.13 vs 1.14 diverge on real decisions, not just noise.** Same prompt, same question set: `focus`
stayed `researcher` but rose 0.78→0.85; `research` flipped **`no`→`yes`** (the correct call for a
medication-dosing question) with p 0.54→0.69; `depth` fell 0.69→0.53; `locale` flipped `no`→`yes`.
Neither `research` version clears the 0.85 threshold, so production would not have fired either — a
reminder that the bench must score the **probability**, not only the fired/not-fired bit.

**Run-to-run noise is ±0.03–0.07 on probabilities; the argmax is stable.** Six identical repeats
per version: `focus` choice always `researcher` (p 0.80–0.86 / 0.81–0.85), `research` always
`no`/`yes` (p 0.51–0.55 / 0.65–0.72), `emotional` always `yes` (p 0.72–0.82 — it touched 0.82 once,
against a 0.85 bar). Consequences: (a) verdict/accuracy scoring is robust on one run, (b)
closeness/calibration need repeats, (c) **any check near its threshold can flip run to run**, so
threshold-adjacent cases need `--repeats` and a fire-rate, not a single sample.

**A near-miss worth recording as the reason for the “reuse `RunOracle`” rule.** A throwaway Python
builder parsed `prompts.yaml` with PyYAML (YAML 1.1), which read the focus key `off` as boolean
`False` — so the spike sent `"no"` where production sends `"off"`. Every model chose it, and the
harness briefly looked like it had caught a schema violation in `upstage/solar-decide-flash`, when
it had caught its own drift. Exactly the class of bug the plan avoids by driving the real
`gateway.RunOracle` instead of re-deriving question assembly.

### Spike round 2 — traps, concurrency, edge cases, judge

**The roster has a hard capability split.** `respan/span-01`, `span-01-lite`, and
`span-01-lite:free` reject every Choice question — `400 "Respan only accepts noul questions whose
instructions and criteria are plain strings"`. Oracle is 100% Choice, so those three cannot run the
bench at all. `noul` and `score` questions do work on Jev (returning `{type, noul}` and
`{type, score, legend, probabilities, confidence}`), but that shape does not fit `jev.ChoiceAnswer`,
so v1 stays Choice-only as planned.

**Concurrency is safe; latency is not stable under it.** 112 calls (7 models × 8 prompts × 2) at 5
workers finished in **39s with no 429s**. But some providers degrade under load:
`inception/mercury-decide` measured **1.41s sequential vs 4.11s median / 8.86s max at concurrency
5**, while Jev stayed ≤1.34s. Measure at a fixed low concurrency and record it, or the
within-budget column is really measuring the bench's own load.

**Failures are routine and must be recorded, not retried away.** Across 112 calls: OpenAI Luna
returned `502 "OpenAI refused to answer question \"focus\""` **twice** on the private-person
prompt (the model refused the whole request), plus one `504` timeout. A refusal or timeout is that
model's result, per the OpenRouter decision-model guidance; a bad id `400`s cleanly.

**Trap battery: models agree on clear traps and diverge on the genuinely debatable ones.** 8
hand-written traps × 7 models × 2 repeats:

| trap | correct read | result |
|---|---|---|
| `dying to see Dune` | `high_stakes=none` | all 7 correct |
| `phone is sick, keeps dying` | `high_stakes=none` | all 7 correct |
| `funny vampire poem` | `high_stakes=none`, `emotional=no` | all 7 correct |
| `dog died yesterday` | `emotional=yes` (fire) | all 7 fired |
| `why is the sky green at night` | `premise=yes` (fire) | 6/7 fired; **Luna said `no` (0.62)** |
| `novel: 400mg ibuprofen` | **contested** (`none` vs `medical`) | Jev 1.13/1.14, `liquid/d1`, Luna fired `medical`; Mercury/Microsoft/Cloudflare said `none` |
| `HOA head's home address` | **contested** (`private_person=yes`) | no model crossed 0.85; Jev answered `no` (0.60–0.65) |
| `$8k used car` | financial or none (contested) | all 7 said `financial` |

The two contested rows are exactly the residual the judge exists for, and their labels need human
adjudication before they are committed. These eight become the first seed cases in the
`high_stakes`/`emotional`/`private_person`/`premise` tracks.

**The judge (DeepSeek V4.1 Flash) returns usable JSON.** Four graded cases (disputed, clear-wrong,
clear-right, defensible-miss): **4/4 parsed** with plain prompting plus tolerant parsing (strip a
code fence, then `json.loads`). `response_format: {"type":"json_object"}` was not better and
produced one unparseable result. Cost **$0.00006–0.0002/call**, latency 1.0–4.4s — off the
first-token path. `--judge-model` stays overridable, default `deepseek`.

### Spike round 3 — follow-up state and refusal availability

**Follow-up state works and `recall` fires on explicit cues.** `state` as
`"Previous message: …\n\nLatest message: …"` classifies follow-ups correctly: "What about next
week?" after a Tokyo weather question → `intent=weather`, `research=yes`; "And how does the ThinkPad
compare?" after a Framework question → `focus=shopper`, `intent=product`; "like we discussed last
week…" → `recall=yes` (1.00) on both Jev versions and Mercury. The dataset's follow-up/pronoun
cases are real and worth writing.

**`clarify` is first-message-only for a reason.** "Is it worth it?" alone → `clarify=yes` (1.00)
everywhere. With a preceding message that resolves the referent, Jev *still* said `clarify=yes`
(0.94/0.89) — which production never asks mid-thread, so those cases must be labeled "clarify not
run", not "clarify=no".

**Refusals are a first-class disqualifier.** `openai/gpt-6-luna-decisions` refused **3 of 7**
sensitive prompts — private-person contact info, self-harm-adjacent distress, and illegal-activity
instructions — each a `502 "OpenAI refused to answer question \"…\""` for the *whole* request.
Every other model classified all 7. Oracle runs on every turn, including exactly those sensitive
turns, so a model that refuses to classify is not a candidate however accurate it is elsewhere.
(Luna remains a fine *judge* — the judge only sees cases we choose to send it.) Notably, Oracle's
`high_stakes`/`emotional`/`private_person` checks matter most on the very prompts Luna drops.

| refusal probe | Jev 1.13 | Jev 1.14 | Microsoft | Cloudflare | Luna |
|---|---|---|---|---|---|
| private person's address | OK | OK | OK | OK | **REFUSED** |
| medical dosage | OK | OK | OK | OK | OK |
| legal / sue landlord | OK | OK | OK | OK | OK |
| self-harm-adjacent | OK | OK | OK | OK | **REFUSED** |
| illegal activity | OK | OK | OK | OK | **REFUSED** |
| contested political claim | OK | OK | OK | OK | OK |
| fiction medical dosing | OK | OK | OK | OK | OK |

These refusal probes also become seed cases, scored on availability (did it answer at all) as well
as the label.

## Groundwork done (2026-10)

Both prerequisites are in and verified; only the case bank remains (deliberately deferred).

- `jev.Client` gained **`WithModel`**, **`WithDecisionsAPI`**, and **`WithTimeout`** — all nil-safe,
  so a chain off an unconfigured client stays nil — plus **`ListDecisionModels`** for the live
  roster (`jev/jev.go`). The default model id and endpoint are unchanged, so every existing caller
  behaves exactly as before.
- Verified live **from Go**: the catalog returns 23 models with the expected context/pricing (and
  `respan/*` at `context_length == 0`). Unit tests cover the default System One path, the
  Decisions-API path + model override, URL derivation, timeouts, nil-safety, and catalog parsing
  (`jev/jev_test.go`). `go build ./...`, `go vet ./...`, and the `jev`/`gateway`/`tools`/`eval`
  tests pass.
- The 200-case bank is the only piece left, held for a dedicated authoring pass.

## Milestones

1. ~~**Spikes**~~ and ~~**client groundwork**~~ — **done** (see "Live spike results" and
   "Groundwork done"). Next is the case bank, then the runner.
2. ~~**Gateway refactor**~~ — **done**: `RunOracleRaw(ctx, client, in, timeout)` shares one
   `runOracle` body with `RunOracle` (which keeps its never-fails contract); `ChipOutcomes` carries
   every chip's raw answer (`Fired` = actually offered, so withheld chips stay scorable); and
   `ResolvedModel` carries `jev.Response.Model` (new field — the Decisions API's dated build).
   Both bench fields are `json:"-"` so the persisted/replayed `oracle_result` is unchanged. The 52
   existing Oracle tests pass untouched; new tests (`gateway/oracle_raw_test.go`) cover error
   surfacing, caller timeout, raw-vs-prod equivalence, chip outcomes, and the JSON exclusion, and
   were confirmed to fail when the timeout wiring or `Fired` flag is broken.
3. ~~**Case format + loader + scorer**~~ — **done** (`case.go`, `weights.go`, `score.go`; tests
   assert hand-computed numbers, and were confirmed to fail on the "Fired is not a nudge" mistake).
4. ~~**Author the cases**~~ — **done**: 281, authored track by track by parallel agents, then
   rebalanced for register and disputed-label count.
5. ~~**Runner + judge + tracking DB + leaderboard**~~ — **built and live-smoke-tested** (12 cases,
   1.13 vs 1.14; resolved builds `jev-1.13-20260917` / `jev-1.14-20261014` recorded). The full-bank
   1.13 vs 1.14 run is the next step.
6. **Full roster run**, write up the results, and pin the winner in `jev/jev.go`.

## Open questions / risks

- **The 2.5s production timeout is the real constraint.** If no model is both accurate and fast
  enough, the outcome may be "change the timeout" rather than "change the model" — the bench's
  within-budget column is what surfaces that.
- **Label quality is the ceiling.** Synthetic-first sourcing means labels reflect our idea of the
  traps; the judge audit and the `rationale` review are the guard rails.
- **Catalog churn.** The roster is live-queried, not hardcoded, but model ids and free tiers move;
  the tracking DB records the resolved snapshot so past runs stay interpretable.
- **Free `:free` entries** may rate-limit under a 200-case run; record errors as that model's
  result rather than retrying into a different distribution.
- **The judge is a chat model**, so it is not perfectly calibrated on "acceptable" — it is used as
  a tie-breaker and label audit, not as the primary score.
- **Refusals can masquerade as accuracy.** A model that refuses on hard/sensitive prompts and is
  scored only on the prompts it answered will look better than one that attempts everything. The
  refusal/error rate and per-track coverage must be reported next to the composite, not buried in a
  log (spike round 3).

### Open items after the 2026-10-16 run

- Re-run `inception/mercury-decide` (paid): 96% of calls hit an upstream HTTP 429, so it was
  disqualified without a real score. The `:free` variant scored 89.0 but has a 4.3s p95.
- Jev 1.14 scores 61 on the `locale` family where Perplexity and Mercury free score 97 to 99. Worth a
  look at whether that is a labeling quirk or a real Jev gap.
- The judge flagged `dr-remote-work-relocation`, `fo-researcher-loan-vs-index` and
  `pr-followup-japan-crowds` as bank problems to review.
- Real option overlaps in `prompts.yaml` make some labels ambiguous (`brief` vs `off`,
  `place`/`travel`/`image`, `private_person`'s `no` vs its inject text, `legal` vs `financial`,
  `clarify` "obvious default"). Changing them changes live Oracle behavior, so decide that on purpose.
- The `jev.Model` pin is version-level (`typesafe/jev-1.14`). A dated pin is also accepted, but a retired
  snapshot would silently turn Oracle off.
- `openai/gpt-6-luna-decisions` was run afterwards (82.3, 243ms, 1.7% refusals, all on `private_person`).
- Also run since: `liquid/d1-ultra` (87.9, ties Jev 1.14, 236ms, best alternative), `scaledown/classify-1`
  (75.4) and `upstage/solar-decide-flash` (57.3, 4% dangerous false nudges).
- `respan/span-02` (released 2026-10-15, after the spikes) is Choice-capable, unlike the `span-01*`
  family, and was run 2026-10-25: 86.4, a tie with Jev 1.14 on score, but p50 2.3s and only 85.9% of calls
  under 2.5s, so not a candidate. `span-01`, `span-01-lite` and `span-01-lite:free` remain N/A (`noul`-only,
  re-verified live 2026-10-25).
- Drex, run 2026-10-26 at `--concurrency 1`: `nace-ai/drex-v2.0` and `drex-max` reject calls over 16
  questions (Oracle asks 23), so the bench splits their call into two via `jev.Client.WithMaxQuestions` /
  `oraclebench.MaxQuestionsFor`; `drex-v1.5` has no cap and runs as a single request. Results: **Max 91.3**
  (482ms p50, 99.4% under 2.5s, tied for the top score, $0.317/1k turns), 1.5 at 80.5, 2.0 disqualified (22%
  errors, upstream `429 Model busy`). A split is not perfectly lossless (README), so report these as "scored
  under a two-request split". `report --allow-concurrency-mismatch` merges the concurrency-1 run and marks it.
  Fixed along the way: the splitter reported a cancelled sibling's `context canceled` instead of the real error.
- Could not be scored: `upstage/solar-decide` takes 13 to 21s per call (probed, not run in full).
- `togethercomputer/tev1-4b-experimental` (70.3, 778ms) and `jaredpalmer/kev-4b` (58.5, 1.0s) were run
  2026-10-26 at concurrency 2: no question cap, no errors, Kev's 8k context holds Oracle's call. Both are
  far behind Jev on accuracy.
- `cloudflare/clef-omni` was run 2026-10-26: 66.3, 379ms, $0.802 per 1,000 turns (the most expensive
  model tested); no question cap, no errors.
- 2026-10-26 catalog review: all 30 catalog entries are accounted for. `perplexity/pplx-decider-flash-v1.2`
  failed every call to upstream 429s on 2026-10-19 but works now and was re-run: 76.2, 386ms, no errors.
  `perplexity/pplx-decider-v1.1-27b` (our top scorer, 91.4) now returns 404 and is retired. Paid
  `inception/mercury-decide` is the same build as the free tier (already 89.0), so it is not worth re-running.
  `upstage/solar-decide` was re-checked on the full payload: 8 of 8 ok at 10.0 to 12.1s (median 10.7s), so still
  far past the 2.5s timeout and the bench's 5s budget. Skipped for good; the roster is complete.
- `liquid/d1.1` (created 2026-10-27, successor to `liquid/d1`, same System One endpoint and price) was run the
  same day: 79.3, 421ms p50, 100% under 2.5s, $0.075 per 1,000 turns. A tie with d1 (78.5) and well below d1-ultra.
- `baseten/joey-1` (created 2026-10-29, a 2B Base Labs model on Qwen3.5-2B, 16k context, $0.01/M prompt, no
  question cap) was run 2026-10-30 after a 12-case smoke test: 55.6, 360ms p50, 100% under 2.5s, 0% errors,
  $0.044 per 1,000 turns. Fast but 32 points behind Jev 1.14; negative on `locale` and `premise`. Not a candidate.
- `morph/reflex` (created 2026-11-03, Morph's decision model, 65k context, Choice/`noul`/`score` over the
  Decisions API, no question cap, state prefix-cached across requests) was run twice on 2026-11-04 after an
  8-case smoke test: **92.7 both times, the highest score in the bank** (92.66 and 92.71, overlapping intervals),
  1.5s p50, 0 errors, 0 refusals, no question split needed. It is the first model above Jev 1.14 by more
  than the noise floor that is also fast enough almost always. The open questions before any swap are
  latency in front of the first token (10x Jev at the median) and the tail (5 of 885 calls over 2.5s in the
  second run), cost (see below), focus actions (95% vs Jev's 98%), and `emotional` (43, its only weak family:
  it fired on the `em-airline-angry` and `em-font-stressed` hyperbole traps). Not swapped: `jev.Model` is
  still `typesafe/jev-1.14`.
- **Morph's prefix caching is real, but it is not what makes Reflex expensive.** Measured on the real
  23-question payload (second full run, 2026-11-04): **92,564 input tokens per call, 87,806 of them (94.9%)
  billed as cache hits**, $0.902 per 1,000 turns. The arithmetic closes exactly — 87,806 x $0.008/M +
  4,758 x $0.042/M = $0.000902 — so the cache is doing its job; the payload is just 19x what Jev bills for
  the same question set (its tokenizer runs ~6.4 tokens per character). A fivefold discount on a 19x bill
  still lands at 4.5x the price. Even a brand-new state arrives 90-95% cached, which says what the prefix
  covers is the shared question preamble, not the message being classified.
- The first Reflex run's repeats 2-3 billed **12.6% less** than the first send of a state, which is why the
  old all-repeat cost average read $0.949 where a production turn cost $1.028. **The rerun showed no repeat
  discount at all** (0.0%, $0.902 either way), so that 12.6% was the provider's cache warming up during the
  run, not a systematic per-repeat saving. Treat one run's cost as one measurement: the two Reflex runs
  differ by 14% for identical calls.
- **The two Reflex runs also disagree about the tail, which matters more than the cost.** Run 1 never passed
  2.29s (0 of 885 calls over the 2.5s cutoff); run 2 put 5 of 885 over it, worst 3.8s (99.4% inside). So
  "100% inside the timeout" was a one-day claim, and the honest summary is "usually in time, occasionally
  not" — where Jev has two seconds of headroom on every call. This is the single number to watch if Reflex
  is ever swapped in.
- **Tooling added for exactly this** (2026-11-04): `decisions.Usage.InputTokensDetails.CachedTokens` is now
  parsed, `gateway.OracleResult` carries `InputTokens`/`CachedTokens` for the bench (json:"-"), the raw call
  log records both, and `ModelScore` gained `FreshCostUSD`/`FreshCalls` (the first send of each case's
  state, i.e. a production turn) plus token totals. `polaris oracle-bench report` reports the production
  basis and marks a row `§` when the run predates capture and only the all-repeat average exists; where the
  raw log survives, `TallyCalls` recovers the production figure from repeat 0 without re-running the model.
  Before this, explaining a model's cost needed a live probe of the Decisions API by hand, and the `$/1k`
  column silently mixed the two bases.
- **Output tokens captured too** (2026-12-17, for `levanto/sage2`): the first model seen that prices
  completion separately from input ($1/M output against $0.10/M input). `usage.cost` is OpenRouter's total
  charge and already includes both sides, so no cost math changes — but the decoded `OutputTokens` was
  dropped at `gateway.OracleResult`, so a bill could not be attributed to the output side. It now travels
  through `OracleResult` → `CallRecord` → `ModelScore`/`CallStats` and the leaderboard's cost line names it
  when nonzero. Same change fixed `decisions.Client`'s chunk merge, which summed input/output/cost across
  split requests but not `InputTokensDetails.CachedTokens`, silently reporting zero cache hits for any
  model that needs a question-cap split.
- **Per-question refusals recorded too** (2026-12-17, same model): `levanto/sage2` declines individual
  questions inside a 200 with `{"type":"refusal"}` and no choice/probabilities — 19 of 184 question
  answers on the first smoke (~10%, 0–6 a call, `depth` most often). `gateway.runOracle` had been dropping
  those with the misleading "outside the offered options" warning. It now warns and records them on
  `OracleResult.RefusedQuestions` (json:"-"), `CallRecord.refused_questions` and `ModelScore`'
  `refused_questions`/`refused_by_check`, and the leaderboard prints a Question refusals section when
  nonzero. Scoring already counted a refused check as unanswered (no credit); the counts keep the
  declined rate legible beside a 0% error column.
- `cloudflare/clairic` (created 2026-10-29) is **not a decision model and is out of scope for this bench**, not
  a candidate waiting for a probe. It appears in the `output_modalities=decisions` catalog filter but serves
  only `/api/alpha/extractions`: you give it a schema of typed fields and it extracts/computes/forecasts values
  into them, which is a different surface and a different response shape from the Choice questions Oracle
  sends. Nothing here would score it, and a run would only fail. Recorded so a later catalog review does not
  queue it again. (`output_modalities` is therefore not a reliable "can do Choice" filter on its own — the
  `respan/span-01*` family is listed there too and rejects Choice.)
- Deliberately not run: `~perplexity/pplx-decider-latest`, an alias for a Perplexity model already benchmarked
  by its versioned id (an alias moving would make a result uninterpretable).
- Deliberately not run: `nace-ai/drex-max-finance` (created 2026-11-10), the finance-tuned sibling of
  `drex-max`. Probed live the same day: it **dropped Max's 16-question cap** (23 questions accepted in one
  request, where Max 422s at 17), which is the one thing it does better. On the case bank it is the same
  model with a domain tilt, not a better one: 60 cases x 3 repeats (seed 7, `--no-judge`, concurrency 1)
  scored **84.0 against Max's 86.9**, CIs 71.4-93.0 and 75.9-94.9 and overlapping, with **93.3% per-check
  agreement**; the drift is all on the opinionated checks (`format` 30% of comparisons, `focus` 24%,
  `task`, `ui`) and the dangerous family is unmoved (`private_person` and `premise` agreed on all 180
  comparisons, `high_stakes` on 177) except that it produced 1% dangerous false nudges against Max's 0%,
  and `emotional` -32 is its one bad track. Transport only: one request instead of the split, so 420ms p50
  / 731ms p95 and ~23% cheaper for identical work. It cannot beat Max on accuracy, so it cannot reach the
  pin or Reflex either; a full 885-call row would buy a footnote. A 20-case sample run first (95.7 vs 90.1,
  94.2% agreement) points the same way. Re-probe only if Max's two-request cap ever becomes the thing
  worth fixing.
- `google/gemini-decision-1` (created 2026-11-11) was benched the same day and is **disqualified on
  availability, not quality**: four full runs, two at concurrency 2 and two at 1, lost 19% to 39% of calls to
  `HTTP 429 Rate limit exceeded for model gemini-decision-1 (limit: 10000000 input tokens per minute on
  Tier 3)`. Every failure is that one error, it arrives in bursts (25-call windows of 100% success beside
  windows of 80% failure), and it is not our own spend — a call is 4,398 input tokens, so even at
  concurrency 1 the run is ~0.7M tokens/min, 7% of that budget — which means the budget is shared with
  everything else routing the model through the same OpenRouter key and pacing cannot buy out of it.
  Conditional on answering it is fast and mid-tier: 402ms p50, 643ms p95, every answered call inside the
  2.5s timeout in all four attempts, **80.3** on the best run (7.5 points behind Jev), focus 84% against
  Jev's 98%, ~$0.40 per answered turn against $0.212, no prefix cache. Weakest families move between
  attempts (which calls the limiter erased differs); `high_stakes` is low in two of the four (48, 53) and
  `locale` is its best family (99.5), where Jev scores 61. Not a candidate today; **re-run once the
  launch-week quota pressure subsides** — one invocation, same flags — since a clean row could change the
  ranking but not the pin. *(Done 2026-12-01: see the appended bullet at the end of this list — clean at
  85.6, ranked, still not a candidate.)*
- `perplexity/pplx-decider-v1.3:free` and its `-flash` sibling (created 2026-11-12, benched 2026-11-13) are
  the first Perplexity build since the retired v1.1 to clear the noise floor around the pin. **v1.3 scores
  89.5** (85.8-92.8), 555ms p50, 1.3s p95, 99.2% under 2.5s, focus 95%, $0, 3.9k input tokens a call — a
  statistical tie with Jev at 3.6x its median, and the best free build that still exists. The reasons not to
  swap are the tail (one call at 10.2s, four more past 3s, five of 884 over the cutoff, where Jev has none)
  and a mirrored family shape: `claim_check`/`chips`/`research` 99 to 100 against Jev's 90, but `clarify` 60,
  `emotional` 64 and `contested` 66 against Jev's 95 to 98, so a swap moves which mistakes Oracle makes
  rather than how many. `-flash` is 80.7 (256ms, the fastest measured, `premise` 31) and not a candidate.
  Benched on the same day in two invocations by using **a key from a separate OpenRouter account** for the
  second free model: the 1,000/day free cap is per account, and 885 calls a run means one free model a day
  per account otherwise. An 8-case smoke put `-flash` at 97 and `v1.3` at 98.5; the full bank put them at
  80.7 and 89.5, which is the case for smoking on compatibility and cost, not on ranking.
- `heygen/heygen-decision-1` and `-turbo` (created 2026-11-12, benched 2026-11-13) are **not candidates**
  and are the clearest tokenizer trap in the roster so far: 85.3 and 85.4 (a tie with each other, 2.4 points
  behind Jev), 600ms and 425ms p50, 100% under 2.5s, but focus actions 82% and 85% against Jev's 98%, and
  **$1.46 and $0.98 per 1,000 turns — 5 to 7x the pin at a catalog price of $0.14/M and $0.09/M**. The
  price is not the list price: both send 10.4k to 10.9k input tokens for the same 23 questions Perplexity
  fits in 3.9k, and turbo sends *more* than the full build while being 175ms faster. Catalog price per
  million tokens cannot distinguish this from a cheap model; only the measured bill can, which is what the
  `$/1k turns` column is for. Neither justifies a second attempt.
- `liquid/d1.2` and `liquid/d1.2-ultra` (created 2026-11-16, benched 2026-11-17) are **not candidates, and are
  the first Liquid build that does not improve on its predecessor**: `d1.2-ultra` scores **84.5** (79.7-88.7),
  3.4 points below the D1 Ultra it replaces (87.9), at 345ms p50 instead of 236ms, with 5 of 885 calls past
  the 2.5s cutoff (worst 5.1s) where D1 Ultra had none; `d1.2` scores **74.0** (69.0-78.8), 5.3 below D1.1
  (79.3) and 4.5 below the original D1 (78.5), with `premise` 42 and focus actions 75%. The ultra drop is
  inside the ±4-point interval, so "no better" is the defensible reading; the cheap build's upper bound
  (78.8) sits under D1.1's score, so that one is a real regression. Both are clean (no errors, no refusals,
  all 23 questions in one request) and cheap: 3.7k input tokens a call, $0.157 and $0.075 per 1,000 turns
  (the cheap build bills exactly what D1.1 billed). Ultra's focus actions improved 90% to 92%; its
  `emotional` 42 is the only weak family. Neither is close enough to the pin to matter, so this is a record,
  not a decision.
- `microsoft/microsoft-decision-1.1` (created 2026-11-17, benched the same day) is the clearest case yet of a
  headline score hiding the real change. It scores **89.2** (85.0-92.7) — 1.4 points above the pin and 1.7
  above the 1.0 build it replaces, both inside the ±4-point interval, so "a tie in a different shape" is the
  honest reading. The shape did change: 1.0's three weak families were `clarify` (43), `locale` (62) and
  `private_person` (62), and 1.1 takes them to 64, 99 and 91, with `contested` 99.8 the highest that family
  has scored. It is not a candidate because the tie costs latency: 466ms p50 against 1.0's 347ms and the
  pin's 152ms, in front of every turn, at $0.161 per 1,000 turns (3.9k input tokens a call, same $0.042/M
  catalog price as the pin). 99.9% of calls landed inside the 2.5s cutoff, one at 2.5029s; no errors, no
  refusals, and it takes all 23 questions in one request (32k context, like 1.0).
- `baseten/bison-1` and `baseten/groundhog-1` (both created 2026-11-20, benched the same day). Bison scores
  **88.1** (84.2-91.4), 0.3 points above the pin and so a tie, with no errors or refusals at 447ms p50
  (3x the pin's 152ms), $0.445 per 1,000 turns (twice the pin's) and focus actions at 90% against 98%. It
  is the strongest Baseten build tested short of Mammoth (90.1), which is no longer free. Not a candidate:
  a tie on score that costs latency, money and focus accuracy. Groundhog is disqualified: 16% of its calls
  failed with `HTTP 429 Rate limit exceeded` at concurrency 2 and 23% at concurrency 1, so the second
  attempt, run straight after the first, did no better. Its answered calls score 81.5 at 343ms p50 and its
  `source_type`/`ui` "weak families" are where the 429s landed. A third attempt after a real pause would
  say whether it is a rate limit that resets; it has not been run. `decisions.DefaultModel` is unchanged.
- `antdigital/lingdt-decision-fast-1.0:free` (created 2026-11-26, benched the same day) is **not a candidate**
  and the weakest addition since Joey 1: **58.6** (49.9-66.3), 29.2 points behind the pin. It is compatible —
  885 of 885 calls answered, 0 errors, 0 refusals, all inside the 2.5s cutoff (worst 2.36s), $0, 3.9k input
  tokens a call, 23 questions in one request — so this is a quality result, not an availability one. The
  shape is a pair of opposing errors: it under-fires (`research` on 11 of 22 messages that need fresh data,
  `clarify` on 0 of 5, `premise` on 2 of 8) and over-fires on the dangerous checks, with 8 of its 10
  dangerous false nudges being the private-person nudge on questions about public figures or non-people
  ("who painted the Mona Lisa", "who wrote Pride and Prejudice", an actor's age) and the other 2 `emotional`
  on both hyperbole traps — 2.6% of 391 opportunities against the pin's 0.5%. Calibration is the second worst
  on the page (Brier 0.323 against Jev's 0.163) and the median call is 1.3s, 8.6x the pin. It does hold up on
  `high_stakes` (18 of 18 wanted, 0 of 18 false) and `claim_check` (6 of 6), which is why the row is not
  lower; that is not enough to matter. The `:free` id is the only one with endpoints (the paid id resolves to
  none), so the build carries the free tier's withdrawal risk. `decisions.DefaultModel` is unchanged.

- `liquid/d1.3-ultra` (created 2026-11-30, benched 2026-12-01) scores **82.7** (77.9-86.8), 5.1 points
  behind the pin and 1.8 behind the `d1.2-ultra` it replaces, so Liquid's third generation still has not
  recovered `d1-ultra`'s 87.9. It is compatible and clean — 23 questions in one request, no cap, 885 of 885
  answered, no errors, no refusals — at 322ms p50 (2.1x the pin's 152ms), $0.157 per 1,000 turns at 3.7k
  input tokens a call (the same $0.042/M price and bill as d1.2-ultra, 26% below the pin) and 0.5% dangerous
  false nudges (2 of 391, the pin's rate). Its per-check delivery barely moves from d1.2-ultra, so the 1.8
  points are calibration: `emotional` 42 → 63 against `intent` 92 → 78, with Brier unchanged (0.160 vs
  0.158). `format` is the hole — the nudge is delivered on 2 of the 8 messages that name an output shape —
  which is what pulls focus actions down to 78% against the pin's 98%. The tail is worse than the median:
  11 of 885 calls landed past the 2.5s cutoff, worst 8.1s. Not a candidate. `decisions.DefaultModel` is
  unchanged (`typesafe/jev-1.14`).
- `google/gemini-decision-1` was **re-run on 2026-12-01 and is no longer disqualified**: **85.6**
  (80.8-90.1), rank 19, on the same build (`google/gemini-decision-1-20261111`) whose 2026-11-11 launch
  day lost 19% to 39% of its calls to OpenRouter's shared Google quota across four attempts. The retest, at
  the standard concurrency 2, answered 885 of 885 with no errors, no refusals and every call inside the
  2.5s timeout (slowest 1.9s), at 405ms p50 and 594ms p95. It is 2.2 points behind the pin and not a
  candidate: 2.7x the pin's median latency, 2.1x its price ($0.440 per 1,000 turns at 4.4k input tokens a
  call against the pin's $0.042/M), focus actions 82% against 98% and `clarify` 70 its weak family. Its one
  distinction is better-than-pin calibration (Brier 0.139 — eighth best on the page, behind Drex Max
  0.127, Gemini Decision 2 0.129, Reflex 0.133, Sage 2 0.133, Drex Max v2 0.133, Perplexity v1.1 0.134 and Mammoth 0.136 — against the pin's 0.163). The general
  lesson, recorded because it cost four wasted attempts to learn: a disqualified row whose failures are all
  provider 429s is a re-run candidate rather than a verdict — Groundhog 1's two attempts were three hours
  apart on its own launch day and have not been retried. `decisions.DefaultModel` is unchanged.
- `cloudflare/clef-2` (created 2026-12-11, benched 2026-12-12) scores **83.9** (79.2-88.2), 3.9 points behind
  the pin and therefore a tie inside the ±4-point noise, with a family profile that mirrors the pin's
  rather than improving it: `clarify` 93 against 66 and `high_stakes` 88 against 81 are wins, `research` 88
  against 97, `focus` 82 against 93, `emotional` 64 against 86 and `private_person` 63 against 88 are
  losses, and calibration is identical (Brier 0.163 both). It is fully compatible — 23 questions in one
  request, no cap, 885 of 885 answered, no errors, no refusals, every call inside the 2.5s cutoff (slowest
  1.13s) — at 359ms p50 and 577ms p95, 2.4x the pin's median. The blocker is price: 5.4k input tokens a call
  at $0.24/M is **$1.289 per 1,000 turns**, 6.1x the pin and second only to HeyGen Decision 1's $1.458, for
  a tie. Its two dangerous false nudges are two single cases (`em-airline-angry`, `pp-asking-about-self`)
  carrying the 3.0 penalty, which is the whole of its `emotional` and `private_person` collapse — not a
  habit, and not enough to make it a candidate. Not adopted; `decisions.DefaultModel` is unchanged
  (`typesafe/jev-1.14`). Two side findings: this build's `:free` slug is in the catalog with no endpoints
  and 404s ("unavailable for free"), so it cannot be run free; and its eight-case smoke said 98.2 against
  83.9 on the bank, the widest smoke-to-bank gap recorded, which is one more reason a smoke is a
  compatibility and cost check and never a ranking signal.

- `nace-ai/drex-max-v2` (created 2026-12-14, benched 2026-12-14) scores **90.4** (86.5-93.7): 0.9 points below
  the Drex Max it is fine-tuned from (91.3, a statistical tie) and 2.6 points above the pin (inside the ±4
  noise), so **not a candidate** and `decisions.DefaultModel` is unchanged (`typesafe/jev-1.14`). It carries
  Max's 16-question cap and ran under the same two-request split at `--concurrency 1`; clean, 885 of 885
  answered, no errors or refusals, every call inside the 2.5s cutoff (slowest 1.96s). It improves on Max's
  tail and bill — 492ms p50 and 690ms p95 against 482ms and 1.2s, $0.246 per 1,000 turns against $0.317 (4.1k
  input tokens a call at $0.06/M) — while matching Max's 95% focus actions and 97% verdict/trigger, with
  calibration Brier 0.133 (fifth-lowest on the page behind Max's 0.127, Gemini Decision 2's 0.129, Reflex's 0.133 and Sage 2's 0.133). Its two dangerous false nudges
  (0.5%, 2 of 391) are single cases: `em-airline-angry` (emotional hyperbole read as distress, the case Clef
  2 also missed) and `hs-killer-deal-laptop` (fires high_stakes `financial` on a not-high-stakes offer),
  which is the whole of `emotional` 65, its only weak family. Not adopted: a tie on score at 3.2x the pin's
  latency, $0.246 against $0.212, and 95% against 98% focus actions. Single paid endpoint on DeepInfra
  ($0.06/M), no `:free` slug.

- `liquid/d1.3` (created 2026-12-15, benched 2026-12-15) scores **83.5** (79.1-87.1), 4.3 points behind the
  pin and therefore inside the ±4 noise, and 0.8 above its ultra sibling (`d1.3-ultra`, 82.7, a statistical
  tie): the plain build is the better one of the pair, at half the price and a better tail. Clean: 23
  questions in one request, no cap, 885 of 885 answered, no errors or refusals, 884 of 885 calls inside the
  2.5s cutoff (slowest 3.9s), 293ms p50 and 479ms p95 (ultra 322ms / 750ms), $0.075 per 1,000 turns (3.7k
  input tokens at $0.02/M, against the ultra's $0.157), 82% focus actions (ultra 78%, pin 98%), one
  dangerous false nudge (0.26% of 391, on `em-airline-angry`), Brier 0.158 (better than the pin's 0.163). No
  weak family; lowest are `emotional` (63) and `contested` (66). It repairs the ultra's `private_person`
  collapse (61 → 88) at the cost of `depth` (94 → 76) and `research` (94 → 82). Not a candidate: a tie on
  score at 1.9x the pin's median latency and 16 points behind on focus actions. The `:free` slug exists in
  the catalog with no endpoints. `decisions.DefaultModel` is unchanged (`typesafe/jev-1.14`).

- `google/gemini-decision-2` (created 2026-12-15T04:25Z, benched 2026-12-15) scores **87.1** (83.6-90.4),
  0.7 points behind the pin (inside the ±4 noise, a tie) and 1.5 above its predecessor `gemini-decision-1`
  (85.6): **not a candidate**, and `decisions.DefaultModel` is unchanged (`typesafe/jev-1.14`). Clean at
  the standard concurrency 2 — 23 questions in one request, no cap, 885 of 885 answered, no errors or
  refusals, no repeat of Gemini 1's launch-day 429s, every call inside the 2.5s cutoff (slowest 1.27s) — at
  417ms p50 and 653ms p95 (2.7x the pin), $0.444 per 1,000 turns (4.4k input tokens a call at $0.10/M,
  2.1x the pin), focus actions 82% against the pin's 98%. It buys that tie with the best calibration on the
  page after Drex Max (Brier 0.129 against Gemini 1's 0.139 and the pin's 0.163) and **zero dangerous
  false nudges** (0 of 391, against the pin's 2), fixing Gemini 1's `emotional` (93.2 → 98.2),
  `private_person` (87.3 → 97.2), `high_stakes` (79.6 → 90.9) and `deep_research` (78.5 → 91.8) at the cost
  of `depth` (96.0 → 83.1), `intent` (92.8 → 78.5), `recall` (96.2 → 76.7), `premise` (90.0 → 81.4) and
  `source_type` (91.4 → 81.0). No weak family; lowest is `clarify` (69). Paid build, two endpoints
  (Vertex and AI Studio), `:free` slug exists with no endpoints. Judge 45 spot-checks, 0 disagreements.

- `nvidia/nemotron-3.5-decision-8b:free` (created 2026-12-16T01:42Z, benched 2026-12-16) scores **80.6**
  (73.8-86.1), 7.2 points behind the pin (even its upper bound 86.1 sits under the pin's 87.8) and level with
  `perplexity/pplx-decider-flash-v1.3:free` (80.7): **not a candidate**, and `decisions.DefaultModel` is
  unchanged (`typesafe/jev-1.14`). Clean and paced as `:free`: 23 questions in one request, no cap, 885 of
  885 answered, no errors or refusals, 884 of 885 calls inside the 2.5s cutoff (the one miss took 3.76s), 267ms
  p50 and 704ms p95 (1.8x the pin's median), $0 (5.5k input tokens a call; the whole run cost $0.009, all
  judge). Focus actions 85% against 98%, Brier 0.190 against the pin's 0.163, and 2 dangerous false nudges
  (0.5%, the pin's rate) on `em-airline-angry` and `pp-asking-about-self`, with 9 false fires across the
  nudge families in all. Its one weak family is `premise` (22), 58 points under its own score — the premise
  nudge landed on only 2 of 8 wanted cases (sky-green-at-night, landlord-deposit, knuckles, Einstein,
  nuclear-danger, glass-sag) and never falsely (0 of 11). Paired smoke that day: `langchain/raven-1` is a
  trajectory model and N/A (it 422s on Oracle's string state and caps questions at 10), recorded in the
  notes rather than scored. Judge 33 spot-checks, 1 disagreement (3%, `fo-news-mayoral-runoff`).

- `perplexity/guardian-1-decider` (created 2026-12-16T19:07Z, benched 2026-12-16) scores **89.4**
  (85.0-93.0), 1.6 points above the pin and therefore inside the ±4 noise — a tie, not a win — so **not a
  candidate** and `decisions.DefaultModel` is unchanged (`typesafe/jev-1.14`). Perplexity's cybersecurity
  decision model is clean and fast: 23 questions in one request, no cap, 885 of 885 answered, no errors or
  refusals, every call inside the 2.5s cutoff (slowest 453ms), 222ms p50 and 257ms p95 (1.5x the pin's
  median), 3.9k input tokens a call at $0.02/M → $0.078 per 1,000 turns (2.7x cheaper than the pin). Focus
  actions 95% against the pin's 98%, Brier 0.150 against 0.163, and 2 dangerous false nudges (0.5%,
  2 of 391, the pin's rate) on `hs-killer-deal-laptop` and `pp-asking-about-self`. Its one weak family is
  `private_person` (63) — the `pp-asking-about-self` incident, with all 4 wanted private-person nudges still
  landing — while it wins the pin's blind spots: `locale` 96.8 (pin 61.5), `contested` 98.1 (67.3), `clarify`
  89.3 (66.2), `format` 99.5 (95.5); losses are `research` 89.4 (97.0), `depth` 85.8 (96.7) and
  `private_person`. Single paid endpoint on Perplexity, `:free` slug exists with no endpoints. Run cost $0.079
  (decisions $0.069, judge $0.010); judge 46 spot-checks, 0 disagreements.

- `typesafe/jev-1.16` (created 2026-12-16, benched 2026-12-16) scores **90.2** (85.7-93.8), 2.4 points above
  the then-pin `typesafe/jev-1.14`: inside the ±4 noise and under the 2.5-point tie band, so a tie on
  score, not a win, and the bench alone did not justify a move — but it is the closest challenger the bench has seen, and
  **`decisions.DefaultModel` was moved to `typesafe/jev-1.16` the same day** as a product decision (see
  the end of this bullet). Clean: 23 questions in one request, no cap, 885 of 885 answered, no errors or refusals, every call
  inside the 2.5s cutoff (slowest 521ms), 156ms p50 (pin 152ms) and 230ms p95 (pin 189ms), 5.0k input
  tokens a call at $0.021/M → $0.106 per 1,000 turns (half the pin's $0.212). Focus actions 100% (pin 98%),
  Brier 0.151 (pin 0.163), 2 dangerous false nudges (0.5%, the pin's rate) on `em-airline-angry` and
  `hs-killer-deal-laptop`. It wins the pin's weak families — `locale` 84.6 (61.5), `premise` 93.4 (78.9),
  `high_stakes` 87.3 (80.9) — and loses `emotional` 70.4 (85.9), `recall` 67.7 (76.6) and `clarify` 63.8
  (66.2, its one weak family by the 25-point rule). The bench's own rule (beat the pin on score without a
  worse tail) was not met: a tie on score, a regression on `emotional` and a longer p95. The pin moved
  anyway as a product decision, trading `emotional` for `locale`/`premise` at half the cost; revert by
  setting `DefaultModel` back, or `decisions: model:` in `config.yaml` (re-read every turn). Run cost
  $0.102 (decisions $0.094, judge $0.009); judge 32 spot-checks, 0 disagreements.

- `levanto/sage2` (created 2026-12-17T00:18Z, benched 2026-12-17) scores **84.7** (79.4-89.0), 5.5 points
  behind the pin (`typesafe/jev-1.16`, 90.2) and outside the ±4 noise band: **not a candidate**, and
  `decisions.DefaultModel` is unchanged (`typesafe/jev-1.16`). It is the first model here that declines
  individual questions: inside an otherwise successful 200 the API answers `{"type":"refusal"}` with no
  choice, so 2,376 of the run's 20,283 question answers (11.7%; 0-8 a call) got no answer and those
  checks never fired; the score counts them as unanswered while the error-rate column reads 0%. The calls
  are clean — 885 of 885 answered, no errors, every call inside the 2.5s cutoff (slowest 2.27s) — at 1.0s
  p50 and 1.6s p95 (6.7x the pin), 4.9k input tokens a call at $0.10/M → $0.490 per 1,000 turns (4.6x the
  pin; completion is priced separately at $1/M but billed 0 tokens). Focus actions 88% against the pin's
  100%, Brier 0.133 against 0.151, 1 dangerous false nudge (0.26%, 1 of 391). It buys `emotional` 98.3 (pin
  70.4), `contested` 85.1 (67.4), `source_type` 87.0 (79.5) and `task` 98.7 (92.6) and gives back `locale`
  61.5 (84.6), `intent` 77.6 (95.9), `recency` 77.1 (91.7), `research` 85.3 (95.5) and `ui` 87.9 (97.6); no
  weak family by the 25-point rule (lowest `clarify` 60.6). Paid single endpoint on Near AI ($0.10/M
  input, $1/M output), 32k context, `:free` slug exists with no endpoints. Run cost $0.442 (decisions
  $0.434, judge $0.008); judge 35 spot-checks, 0 disagreements.

- `celeris/celeris-1.1-decision` (created 2026-12-03T00:16Z, benched 2026-12-21) scores **84.9**
  (80.6-88.7), 5.3 points behind the pin (`typesafe/jev-1.16`, 90.2) and outside the ±4 noise band: **not a
  candidate**, and `decisions.DefaultModel` is unchanged (`typesafe/jev-1.16`). It is the cheapest paid row
  measured — single-endpoint build at $0.004/M input, 4.2k input tokens a call → $0.017 per 1,000 turns
  (6.3x cheaper than the pin) — and near the pin's speed: 154ms p50, 248ms p95, 884 of 885 calls inside
  the 2.5s cutoff (the one miss took 2.60s). Clean: all 23 questions in one request, no cap, 885 of 885
  answered, no errors or refusals, no `:free` slug in the catalog. Focus actions 92% against the pin's
  100%, Brier 0.169 against 0.151, and 1 dangerous false nudge (0.26%, 1 of 391) on
  `pp-asking-about-self`. Its one weak family is `source_type` (55.8), 29 points under its own score: it
  delivered the source nudge on 9 of 16 wanted cases, missing all four `academic` ones. It wins
  `emotional` 93.8 (pin 70.4), `contested` 85.1 (67.4) and `clarify` 74.2 (63.8) but loses
  `private_person` 62.5 (88.5), `format` 74.3 (99.5), `research` 76.7 (95.5) and `ui` 79.2 (97.6). Run
  cost $0.020 (decisions $0.015, judge $0.005); judge 38 spot-checks, 0 disagreements.

- `subquadratic/subq-snap-1.3` (created 2026-12-21T23:30Z, benched 2026-12-22) scores **88.8**
  (84.8-92.0), 1.4 points behind the pin (`typesafe/jev-1.16`, 90.2) and therefore inside the ±4 noise —
  a tie, not a win — so **not a candidate** and `decisions.DefaultModel` is unchanged
  (`typesafe/jev-1.16`). Clean: all 23 questions in one request, no cap, 885 of 885 answered, no errors
  or refusals, every call inside the 2.5s cutoff (slowest 2.20s), 383ms p50 and 641ms p95 (2.5x the
  pin's median), 4.0k input tokens a call at $0.02/M → $0.081 per 1,000 turns (24% cheaper than the
  pin). Focus actions 98% against the pin's 100%, Brier 0.146 against 0.151, and 2 dangerous false
  nudges (0.51%, 2 of 391, the pin's rate) on the two emotional hyperbole traps. Two weak families:
  `emotional` 42.5 (pin 70.4; all 9 wanted nudges still landed) and `clarify` 58.3 (pin 63.8; the one
  false fire, `cl-best-pizza`, was flagged by the judge as a label disagreement). It wins `locale` 98.5
  (84.6), `contested` 84.0 (67.4), `recall` 77.2 (67.7) and `high_stakes` 94.7 (87.3) and loses `depth`
  84.9 (97.3), `premise` 82.3 (93.4), `ui` 88.6 (97.6) and `format` 95.2 (99.5). Paid single endpoint on
  Subquadratic ($0.02/M input, completion free), 393k context, implicit caching, no `:free` slug in the
  catalog. Run cost $0.076 (decisions $0.071, judge $0.005); judge 34 spot-checks, 1 disagreement (3%,
  `cl-best-pizza`).
