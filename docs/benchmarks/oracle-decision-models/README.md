# Oracle decision-model benchmark

Which model should answer Oracle's questions? Oracle mode asks a small, fast **decision model** 23
classification questions before every turn ("does this need fresh data?", "is this about a private
person?", "is the user asking for something deep?") and quietly adjusts how the turn is answered. The
model sits in front of every message, so it has to be **fast, cheap, and right**, in that order.

This page is the result and the recommendation. Per-model detail, the method and the caveats are in
[notes.md](notes.md); the table below is the same one `polaris oracle-bench report` writes to
[results.md](results.md).

<p align="center"><img src="scorecard.svg" alt="Scorecard: decision models ranked by score, with median latency, share of calls under Oracle's 2.5 second timeout, and cost" width="860"></p>

## The answer

**`typesafe/jev-1.16` is pinned (moved from `typesafe/jev-1.14` on 2026-12-16).** The pin is a speed
decision rather than an accuracy one: more accurate models exist, at 3x to 10x the latency in front of the
first token, and 1.16 is the only model ranked above 1.14 that matches its speed. The move itself was a
product decision, not a measured win: 1.16 scores 2.4 points higher, inside the noise, at half the price,
with better `locale`/`premise`/`high_stakes` and a worse `emotional`. Bullets below dated before
2026-12-16 say "the pin" and mean `jev-1.14`, which was the pin when they were written.

- **Pinned: `typesafe/jev-1.16`** — 90.2 (85.7-93.8), 156ms median (230ms p95), every call inside Oracle's
  2.5s timeout, focus actions 100%, $0.106 per 1,000 turns. Weak on one family, `clarify` (64); gives back
  `emotional` (70, against 1.14's 86) and `recall` (68, against 77). See [its
  section](notes.md#typesafe-jev-116).
- **Previous pin: `typesafe/jev-1.14`** — 87.8, 152ms median (189ms p95), every call inside Oracle's 2.5s
  timeout, focus actions 98%, $0.212 per 1,000 turns. Weak on one family, `locale` (61). The fallback if
  `emotional` turns out to matter more than the numbers say.
- **Top score: `morph/reflex`** — 92.7, 4.9 points above Jev and past the noise floor, and it scored that
  twice. The costs are real: 1.5s median, $0.90 per 1,000 turns (a tokenizer problem, not a cache
  problem), focus actions 95%, `emotional` 43, and a tail that crossed the 2.5s cutoff on 5 of 885 calls
  in one of two runs. See [why Reflex costs more](notes.md#why-reflex-costs-more-than-its-list-price).
- **Free-tier fallback: `perplexity/pplx-decider-v1.3:free` (new, 2026-11-13)** — 89.5 (85.8-92.8), a
  statistical tie with the pin and the best free build that still exists, at $0 and 3.9k input tokens a
  call. It is not adopted for the same reason Reflex isn't: 3.6x Jev's median (555ms) with a tail, one
  call at 10.2s and five of 884 over the 2.5s cutoff, on top of weak `clarify` (60) and `emotional` (64).
  The previous best free build, `baseten/mammoth-1` at 90.1, is no longer a free build.
- **Accuracy fallback: `nace-ai/drex-max`** — 91.3, 482ms median, 99.4% inside the timeout, but 1.5x
  Jev's price and a two-request split: it rejects more than 16 questions, so production would need
  `WithMaxQuestions(16)`. See [models with a question cap](notes.md#models-with-a-question-cap).
- **New and not a candidate (2026-11-17): `microsoft/microsoft-decision-1.1`** — 89.2 (85.0-92.7), which is
  1.4 points above the pin and therefore inside the noise: a tie, not a win. What it does fix is the
  predecessor's shape — `clarify` 43 → 64, `locale` 62 → 99 and `private_person` 62 → 91 — at 466ms median
  (347ms for 1.0, 152ms for Jev), $0.161 per 1,000 turns and 99.9% of calls inside the 2.5s cutoff (one at
  2.50s). Not a candidate: three times the pin's latency in front of every turn to tie it. See
  [the 1.1 build](notes.md#microsoft-decision-11).
- **Speed fallback: `liquid/d1-ultra`** — 87.9, a statistical tie with Jev at 236ms, 100% inside the
  timeout, 12% cheaper and far better on `locale`, at 90% focus actions against Jev's 98%.
- **Free-tier fallback on paper only: `baseten/mammoth-1`** — 90.1, no weak family, 621ms, 99.4% inside
  the timeout. It ran as `:free`; Baseten has since replaced that with a paid build.
- **New and not candidates (2026-11-13): the HeyGen pair and Perplexity Flash v1.3** —
  `heygen/heygen-decision-1` (85.3) and `-turbo` (85.4) tie each other and sit 2.4 points behind Jev, with
  worse focus actions (82% and 85% against 98%) and **5 to 7 times the price**: $1.46 and $0.98 per 1,000
  turns, because they bill 10.4k to 10.9k input tokens for the same 23 questions Perplexity answers in
  3.9k. `perplexity/pplx-decider-flash-v1.3:free` (80.7) is the fastest model tested (256ms) and not much
  else: `premise` 31 is the lowest family score on the page. See [the v1.3
  pair](notes.md#perplexity-v13-and-the-heygen-pair).
- **New and not candidates (2026-11-17): Liquid d1.2 and d1.2-ultra** — the newer generation is a step
  backwards. `liquid/d1.2-ultra` scores 84.5 (79.7-88.7), **3.4 points below the D1 Ultra it replaces**
  (87.9), at 345ms median instead of 236ms, with 5 of 885 calls past the 2.5s cutoff and `emotional` 42 as
  its one weak family. `liquid/d1.2` scores 74.0, 5.3 below D1.1 (79.3) and 4.5 below the original D1
  (78.5), with `premise` 42 as its weak family and focus actions at 75%. Both are cheap ($0.157 and $0.075
  per 1,000 turns at 3.7k input tokens a call) and clean (no errors, no refusals), and neither approaches
  the pin. See [the d1.2 pair](notes.md#liquid-d12-and-d12-ultra-a-step-backwards).
- **New and not a candidate (2026-11-20): `baseten/bison-1`** — 88.1 (84.2-91.4), 0.3 points above the pin
  and inside the noise: a tie. Clean (no errors, no refusals in 885 calls) at 447ms median, 520ms p95, 99.9%
  of calls inside the 2.5s cutoff (the one miss took 4.1s), $0.445 per 1,000 turns. It ties Jev on score with three
  times Jev's latency and twice its price, and is weaker at focus actions (90% against Jev's 98%). It is the
  stronger of the two new Baseten builds by a wide margin. See [the Baseten pair](notes.md#baseten-bison-1-and-groundhog-1).
- **New and not a candidate (2026-11-26): `antdigital/lingdt-decision-fast-1.0:free`** — 58.6 (49.9-66.3),
  29 points below the pin and fourth-weakest of the 45 ranked models. Compatibility is not the problem: 885
  of 885 calls answered, none past the 2.5s cutoff (worst 2.36s), no refusals, $0. It is simply wrong, in both
  directions — it under-fires (`research` on 11 of the 22 messages that need it, `clarify` on 0 of 5, `premise`
  on 2 of 8) and over-fires where it matters most, delivering the private-person nudge on questions about
  public figures and non-people ("who painted the Mona Lisa", "who wrote Pride and Prejudice"). That puts it
  at **2.6% dangerous false nudges (10 of 391)** against the pin's 0.5%, the loosest of the free builds
  measured, with the second-least calibrated probabilities on the page (Brier 0.32 against the pin's 0.16). At
  1.3s median it is also 8.6x the pin's latency. See [the LingDT
  section](notes.md#ant-digitals-lingdt-decision-fast-10).
- **New and not a candidate (2026-12-01): `liquid/d1.3-ultra`** — 82.7 (77.9-86.8), 5.1 points below the
  pin and 1.8 below the `d1.2-ultra` it replaces, so Liquid's third generation still has not recovered D1
  Ultra's 87.9 from October. It is clean and cheap — all 23 questions in one request, 885 of 885 answered, no
  errors, no refusals, 322ms median, $0.157 per 1,000 turns (26% below the pin) — and its 0.5% dangerous
  false nudge rate (2 of 391) equals the pin's. What it fixes is the predecessor's `emotional` collapse (42
  → 63); what it gives back is `intent` (92 → 78) with delivery counts almost unchanged, so it is a
  statistical tie with a different failure profile rather than a better model. `format` is delivered on only
  2 of the 8 messages that name an output shape. Its tail is worse than that median suggests: 11 of 885
  calls landed past the 2.5s cutoff, the worst at 8.1s. See [the d1.3 build](notes.md#liquid-d13-ultra-a-tie-with-a-different-profile).
- **New and not a candidate (2026-12-12): `cloudflare/clef-2`** — 83.9 (79.2-88.2), 3.9 points below the
  pin and therefore inside the noise: a tie on score with a different shape, not a drop. It is compatible
  and clean — all 23 questions in one request, no question cap, 885 of 885 calls answered, no errors or
  refusals, every call inside the 2.5s timeout (slowest 1.13s) at 359ms median and 577ms p95. What it lacks
  are the pin's two distinctions: 2.4x the median latency, and focus actions at 85% against 98%. It is also
  the second-priciest row on the page — 5.4k input tokens a call at $0.24/M bills **$1.289 per 1,000
  turns**, 6.1x the pin's $0.212 and behind only HeyGen 1's $1.458. It beats the pin where the pin is weak
  (`clarify` 93 to 66, `high_stakes` 88 to 81) and loses where the pin is strong (`research` 88 to 97,
  `emotional` 64 to 86, `private_person` 63 to 88), with calibration identical to the pin's (Brier 0.163
  both). Its `:free` slug exists in the catalog with no endpoints and answers `HTTP 404 This model is
  unavailable for free`, so there was no free path to run it on. See [the Clef 2
  section](notes.md#cloudflare-clef-2).
- **New and not a candidate (2026-12-14): `nace-ai/drex-max-v2`** — 90.4 (86.5-93.7), 2.6 points above the
  pin and therefore inside the ±4-point noise: a tie, not a win, and 0.9 points below the `drex-max` it is
  fine-tuned from (91.3). It is clean — two-request split under the same 16-question cap as Max, 885 of 885
  answered, no errors or refusals, every call inside the 2.5s cutoff (slowest 1.96s) — at 492ms median (3.2x
  the pin) and 690ms p95 against Max's 1.2s, $0.246 per 1,000 turns (4.1k input tokens a call at $0.06/M,
  22% cheaper than Max). Focus actions 95% (the same as Max, against the pin's 98%), dangerous false nudges
  0.5% (2 of 391, the pin's rate) and calibration Brier 0.133 — fifth-lowest on the page, behind Max's
  0.127, Gemini Decision 2's 0.129, Reflex's 0.133 and Sage 2's 0.133, better than the pin's 0.163. Weak on `emotional` (65), its only family 25 points under its own
  score. Not a candidate: a tie on score at 3.2x the latency, $0.246 against $0.212, and 95% against 98%
  focus actions; it improves on its predecessor's tail and price but not on its score. See [the Drex Max v2
  section](notes.md#drex-max-v2).
- **New and not a candidate (2026-12-15): `liquid/d1.3`** — 83.5 (79.1-87.1), 4.3 points behind the pin and
  therefore inside the noise, and 0.8 above its ultra sibling (`d1.3-ultra`, 82.7): the plain build is the
  better of the pair, a statistical tie on score at half the price and a clearly better tail. Clean — all 23
  questions in one request, no cap, 885 of 885 answered, no errors or refusals, 884 of 885 calls inside the
  2.5s cutoff (the one miss took 3.9s) — at 293ms median and 479ms p95 against the ultra's 322ms / 750ms,
  $0.075 per 1,000 turns against $0.157 (3.7k input tokens at $0.02/M), and 1 dangerous false nudge (0.26% of
  391) against the ultra's 0.5%. Focus actions 82% (ultra 78%, pin 98%) and calibration Brier 0.158, better
  than the pin's 0.163. No weak family by the 25-point rule; lowest are `emotional` (63) and `contested`
  (66), and it repairs the ultra's `private_person` collapse (61 → 88) at the cost of `depth` (94 → 76) and
  `research` (94 → 82). Not a candidate: a tie on score at 1.9x the pin's median and 16 points behind it on
  focus actions. See [the d1.3 section](notes.md#liquid-d13-a-cheaper-ultra).
- **New and not a candidate (2026-12-15): `google/gemini-decision-2`** — 87.1 (83.6-90.4), 0.7 points behind
  the pin and therefore inside the noise: a tie on score, and 1.5 points above its predecessor
  `google/gemini-decision-1` (85.6). It is clean — all 23 questions in one request, no question cap, 885 of
  885 calls answered, no errors or refusals, every call inside the 2.5s cutoff (slowest 1.27s) at 417ms
  median and 653ms p95 — and unlike Gemini 1's launch day there were no 429s at all. What it does not fix
  is the two reasons Gemini 1 was not a candidate: 2.7x the pin's median latency and 2.1x its price
  ($0.444 per 1,000 turns at 4.4k input tokens a call and $0.10/M), with focus actions still 82% against
  the pin's 98%. Its distinctions are calibration and control of the dangerous nudges: Brier **0.129**
  (second-lowest on the page behind Drex Max's 0.127, against Gemini 1's 0.139 and the pin's 0.163) and
  **0 of 391 dangerous false nudges** (the pin has 2, Gemini 1 had 1), with `emotional` 98.2 (no hyperbole
  trap fires) and `private_person` 97.2. It also wins the pin's weak `locale` (99.2 against 61.5) and
  `contested` (86.6 against 67.3); its losses are `intent` (78.5 against 95.8), `depth` (83.1 against 96.7),
  `research` (88.5 against 97.0) and `ui` (83.0 against 93.5). No weak family by the 25-point rule; lowest
  is `clarify` (69). See [the Gemini Decision 2 section](notes.md#gemini-decision-2).
- **New and not a candidate (2026-12-16): `nvidia/nemotron-3.5-decision-8b:free`** — 80.6 (73.8-86.1),
  7.2 points behind the pin and level with `perplexity/pplx-decider-flash-v1.3:free` (80.7): a mid-table
  build rather than a contender, and its upper interval bound (86.1) still sits under the pin's score. It is
  clean — all 23 questions in one request, no cap, 885 of 885 answered, no errors or refusals, 884 of 885
  calls inside the 2.5s cutoff (the one miss took 3.76s) — at 267ms median and 704ms p95 (1.8x the pin's
  median), 5.5k input tokens a call on the `:free` tier, and the whole run cost $0.009, all of it the
  judge. What rules it out is accuracy: focus actions 85% against the pin's 98%, calibration behind the
  pin's (Brier 0.190 against 0.163) and 2 dangerous false nudges (0.5%, 2 of 391 — the pin's rate) on
  `em-airline-angry` and `pp-asking-about-self`. Its one weak family is `premise` (22), 58 points under its
  own score: it delivered the premise nudge on only 2 of 8 wanted cases (the sky-isn't-green-at-night,
  landlord-deposit, knuckles, Einstein, nuclear-danger and glass-sag checks), though it never fired it
  falsely (0 of 11). It is over-eager elsewhere as well — 9 false fires across the nudge families in all —
  and its wins are scattered (`format` 99.8, `recall` 98.0, `clarify` 78.3 against the pin's 66.2). See
  [the Nemotron section](notes.md#nvidia-nemotron-35-decision-8b).
- **New and not a candidate (2026-12-16): `perplexity/guardian-1-decider`** — 89.4 (85.0-93.0), 1.6 points
  above the pin and therefore inside the noise: a tie on score, not a win. Perplexity's cybersecurity
  decision model is clean and fast — all 23 questions in one request, no cap, 885 of 885 answered, no
  errors or refusals, every call inside the 2.5s cutoff (slowest 453ms) — at 222ms median and 257ms p95
  (1.5x the pin's median), 3.9k input tokens a call, and $0.078 per 1,000 turns (2.7x cheaper than the
  pin). Focus actions 95% against the pin's 98%, Brier 0.150 (better than the pin's 0.163) and 2
  dangerous false nudges (0.5%, the pin's rate) on `hs-killer-deal-laptop` and `pp-asking-about-self`.
  One weak family: `private_person` (63), which is the `pp-asking-about-self` penalty — all 4 wanted
  private-person nudges still landed. It wins `locale` (96.8 against 61.5), `contested` (98.1 against
  67.3), `clarify` (89.3 against 66.2) and `format` (99.5 against 95.5), and loses `research` (89.4
  against 97.0), `depth` (85.8 against 96.7) and `private_person`. Not a candidate: a tie on score at
  1.5x the pin's median and 3 points behind it on focus actions; the pin stays. See [the Guardian 1
  Decider section](notes.md#perplexity-guardian-1-decider).
- **New, and now the pin (2026-12-16): `typesafe/jev-1.16`** — 90.2 (85.7-93.8), 2.4
  points above `jev-1.14` (87.8): inside the ±4 noise and under the 2.5-point tie band, so a tie on score,
  not a win. It is the only model ranked above the pin that matches its speed (156ms median against 152ms; the next
  fastest, Guardian 1, is 222ms): every
  call of 885 inside the 2.5s cutoff (slowest 521ms), no errors or refusals, all 23 questions in one
  request, 5.0k input tokens a call. It is half the price ($0.106 per 1,000 turns against $0.212), better
  calibrated (Brier 0.151 against 0.163), and the first model to land every focus action (100% against
  98%). The two have the same dangerous-false-nudge rate (2 of 391, 0.5%). The gains are exactly the pin's
  weak families: `locale` 61 → 85, `premise` 79 → 93, `high_stakes` 81 → 87, plus `format` and `ui`. The
  costs are `emotional` 86 → 70, `recall` 77 → 68 and `clarify` 66 → 64 (its one weak family by the
  25-point rule), and a tail 41ms longer at p95 (230ms against 189ms), which is immaterial against the 2.5s
  cutoff but is not a better tail. **Pinned on 2026-12-16.** On the bench's own terms
  this is a tie on score plus a regression on `emotional`, so the move is recorded as a product decision
  and not a measured win; what it buys is the same speed at half the price with the old pin's weakest
  families fixed. See [the 1.16 section](notes.md#typesafe-jev-116).
- **New and not a candidate (2026-12-17): `levanto/sage2`** — 84.7 (79.4-89.0), 5.5 points below the pin
  and the first model here that **declines individual questions**: inside a successful 200 the API answers
  a refused question `{"type":"refusal"}`, so 2,376 of the 20,283 question answers (11.7%; 0-8 a call,
  804 of 885 calls had at least one)
  came back unanswerable and those checks never fired. The score counts a refused labeled check as
  unanswered, which is what production gets, while the `err` column stays 0% because the call succeeded.
  The calls themselves were clean — 885 of 885 answered, no errors, every call inside the 2.5s cutoff
  (slowest 2.27s) — at 1.0s median and 1.6s p95 (6.7x the pin's latency), and 4.9k input tokens a call at
  $0.10/M billed **$0.490 per 1,000 turns** (4.6x the pin; completion is priced separately at $1/M but
  billed 0 tokens on every call). Focus actions 88% against the pin's 100%, 1 dangerous false nudge of 391
  (0.26%), and better-than-pin calibration (Brier 0.133, fourth-lowest on the page against the pin's
  0.151). No weak family by the 25-point rule: it beats the pin on `emotional` (98.3 against 70.4),
  `contested` (85.1 against 67.4), `source_type` (87.0 against 79.5) and `task` (98.7 against 92.6), and
  loses `locale` (61.5 against 84.6), `intent` (77.6 against 95.9), `recency` (77.1 against 91.7),
  `research` (85.3 against 95.5) and `ui` (87.9 against 97.6); soft spots `clarify` (60.6), `locale`
  (61.5) and `recall` (65.3). Not a candidate: 5.5 below the pin at 6.7x the latency and 4.6x the price,
  while declining an eighth of the questions. See [the Sage 2 section](notes.md#levanto-sage-2).
- **New and not a candidate (2026-12-21): `celeris/celeris-1.1-decision`** — 84.9 (80.6-88.7), 5.3 points
  below the pin and outside the ±4 noise band, so it is a drop rather than a tie. It is clean — all 23
  questions in one request, no cap, 885 of 885 answered, no errors or refusals, 884 of 885 calls inside
  the 2.5s cutoff (the one miss took 2.60s) — and fast and cheap: 154ms median, 248ms p95 (the second-fastest
  median on the page, behind Jev 1.14), 4.2k input tokens a call at $0.004/M billed $0.017 per 1,000
  turns, the cheapest paid row here and 6.3x less than the pin. What rules it out is accuracy where the
  pin is strong — `private_person` 62.5 (pin 88.5), `format` 74.3 (99.5), `source_type` 55.8 (79.5, its
  one weak family, 29 points under its own score), `research` 76.7 (95.5), `ui` 79.2 (97.6) — with focus
  actions 92% against 100%, Brier 0.169 against 0.151, and 1 dangerous false nudge (0.26%, 1 of 391) on
  `pp-asking-about-self`. It wins `emotional` 93.8 (70.4), `contested` 85.1 (67.4) and `clarify` 74.2
  (63.8). See [the Celeris section](notes.md#celeris-11).
- **New and not a candidate (2026-12-22): `subquadratic/subq-snap-1.3`** — 88.8 (84.8-92.0), 1.4 points
  behind the pin and therefore inside the ±4-point noise: a tie on score, not a win. Subquadratic's
  long-context decision model is clean — all 23 questions in one request, no cap, 885 of 885 answered, no
  errors or refusals, every call inside the 2.5s cutoff (slowest 2.20s) — at 383ms median and 641ms p95
  (2.5x the pin's median), 4.0k input tokens a call at $0.02/M billed **$0.081 per 1,000 turns** (24%
  cheaper than the pin's $0.106). Focus actions 98% against the pin's 100%, verdict equal at 97%, trigger
  96% against 97%, Brier 0.146 against the pin's 0.151, and 2 dangerous false nudges (0.51%, the pin's
  rate), both on the emotional hyperbole traps `em-airline-angry` and `em-font-stressed`. Those two drive
  its two weak families: `emotional` 42.5 (pin 70.4, though all 9 wanted nudges still landed) and
  `clarify` 58.3 (pin 63.8), where it misses `cl-tell-me-about-mercury` and its one false fire,
  `cl-best-pizza`, was flagged by the judge as a label disagreement, so the family score is harsher than
  its behavior. It wins the pin's weak families — `locale` 98.5 (84.6), `contested` 84.0 (67.4), `recall`
  77.2 (67.7), `high_stakes` 94.7 (87.3) — and loses `depth` 84.9 (97.3), `premise` 82.3 (93.4), `ui` 88.6
  (97.6) and `format` 95.2 (99.5). Not a candidate: a tie on score at 2.5x the pin's median; the pin
  stays. See [the SubQ Snap 1.3 section](notes.md#subquadratic-subq-snap-13).
- **Gone since the run:** `perplexity/pplx-decider-v1.1-27b` (second place, `HTTP 404` since 2026-10-26)
  and both Mercury entries (404 as of 2026-11-10). Those rows are records, not options.
- **Stabilised and now ranked (2026-12-01): `google/gemini-decision-1`** — **85.6** (80.8-90.1), rank 19,
  and no longer disqualified. Its 2026-11-11 debut lost 19% to 39% of calls to OpenRouter's shared Google
  quota (`429 Rate limit exceeded`) across four attempts, so the row sat in the disqualified block scoring
  80.3 on the calls that got through. The same build (`…-20261111` — Google has not shipped another) was
  retested on 2026-12-01 at the standard concurrency 2: **885 of 885 answered, no errors, no refusals, every
  call inside the 2.5s timeout**, 405ms median, 594ms p95. The quota pressure was a launch transient, not a
  property of the model. At 85.6 it sits level with the HeyGen pair and 2.2 points behind the pin, but
  it is not a candidate: 2.7x the pin's median latency, 2.1x its price ($0.440 per 1,000 turns at 4.4k input
  tokens a call) and focus actions at 82% against 98%, with `clarify` 70 as its weak family. What it does
  have is better-than-pin calibration (Brier 0.139, eighth best on the page, against the pin's 0.163). See [the Gemini
  section](notes.md#gemini-decision-1-and-the-shared-google-quota).
- **New and disqualified (2026-11-20): `baseten/groundhog-1`** — the calls that answered were the fastest
  of the two new Baseten builds (343ms median, 417ms p95) and scored 81.5, but 23% of the run never
  answered: every failure is `429 Rate limit exceeded`, none is a refusal or a question cap, and all of
  them land in the back half of a run. Two attempts, 16% errors at concurrency 2 and 23% at concurrency 1,
  so lowering the load did not help. Its two "weak families" (`source_type` 56, `ui` 57) are where the 429s landed, not a finding about the model. Not ranked. See [the Baseten pair](notes.md#baseten-bison-1-and-groundhog-1).

## Results

Runs of 2026-10-16 to 2026-12-22, thirty-nine invocations: 295 hand-labeled cases (274 scored; 21 have disputed
labels and are reported separately), 3 repeats each, 2 calls in flight (the Drex models and Groundhog ran
at 1), weights `a6cbc140bd53`. The whole thing cost **$14.47**, about $1.12 of it the judge, $1.16 of it
the Clef 2 run, $1.07 of it the four failed Gemini attempts (the 429s themselves are free, but not the calls
that then re-sent them), $0.41 of it the Gemini retest, $2.22 of it the HeyGen pair, $0.28 of it the d1.2
pair, $0.18 of it Microsoft Decision 1.1, $0.69 of it the Baseten pair's two attempts (judge included),
$0.18 of it the d1.3-ultra run, $0.03 of it the LingDT run, the last of those entirely the judge — its
decision calls were free — $0.24 of it the Drex Max v2 run, $0.09 of it the d1.3 run, $0.40 of it the
Gemini Decision 2 run, $0.01 of it the Nemotron 3.5 run, also entirely the judge, $0.08 of it the
Guardian 1 Decider run, $0.10 of it the Jev 1.16 run, $0.44 of it the Sage 2 run, $0.02 of it the
Celeris 1.1 run and $0.08 of it the SubQ Snap 1.3 run. Raw leaderboards for every invocation are in [`runs/`](runs/), and
[notes.md#runs](notes.md#runs) lists which models ran when.

| # | Model | Score (95% CI) | Verdict | Trigger | Focus | Danger FP | Errors | p50 | p95 | Under 2.5s | $/1k turns |
|--:|---|---|--:|--:|--:|--:|--:|--:|--:|--:|--:|--:| 
| 1 | `morph/reflex` | **92.7** (89.0-95.9) | 98% | 98% | 95% | 1% | 0% | 1.5s | 1.8s | 99.4% | $0.902 |
| 2 | `perplexity/pplx-decider-v1.1-27b` (retired) § | **91.4** (87.7-94.4) | 97% | 98% | 95% | 0% | 1% | 2.0s | 3.7s | 88.9% | $0.115 |
| 3 | `nace-ai/drex-max` † (split) | **91.3** (88.1-94.1) | 97% | 97% | 95% | 0% | 0% | 482ms | 1.2s | 99.4% | $0.317 |
| 4 | `nace-ai/drex-max-v2` † (split) | **90.4** (86.5-93.7) | 97% | 97% | 95% | 1% | 0% | 492ms | 690ms | 100.0% | $0.246 |
| 5 | `typesafe/jev-1.16` | **90.2** (85.7-93.8) | 97% | 97% | 100% | 1% | 0% | 156ms | 230ms | 100.0% | $0.106 |
| 6 | `baseten/mammoth-1:free` | **90.1** (87.1-92.9) | 97% | 97% | 92% | 0% | 0% | 621ms | 1.1s | 99.4% | $0.000 |
| 7 | `perplexity/pplx-decider-v1.3:free` | **89.5** (85.8-92.8) | 97% | 97% | 95% | 0% | 0% | 555ms | 1.3s | 99.2% | $0.000 |
| 8 | `perplexity/guardian-1-decider` | **89.4** (85.0-93.0) | 97% | 97% | 95% | 1% | 0% | 222ms | 257ms | 100.0% | $0.078 |
| 9 | `microsoft/microsoft-decision-1.1` | **89.2** (85.0-92.7) | 96% | 96% | 95% | 1% | 0% | 466ms | 613ms | 99.9% | $0.161 |
| 10 | `inception/mercury-decide:free` (retired) § | **89.0** (84.0-93.3) | 97% | 97% | 95% | 1% | 0% | 618ms | 4.3s | 87.8% | $0.000 |
| 11 | `subquadratic/subq-snap-1.3` | **88.8** (84.8-92.0) | 97% | 96% | 98% | 1% | 0% | 383ms | 641ms | 100.0% | $0.081 |
| 12 | `baseten/bison-1` | **88.1** (84.2-91.4) | 97% | 96% | 90% | 0% | 0% | 447ms | 520ms | 99.9% | $0.445 |
| 13 | `liquid/d1-ultra` § | **87.9** (84.2-91.1) | 96% | 96% | 90% | 0% | 0% | 236ms | 340ms | 100.0% | $0.186 |
| 14 | `typesafe/jev-1.14` § | **87.8** (83.2-92.0) | 96% | 96% | 98% | 1% | 0% | 152ms | 189ms | 100.0% | $0.212 |
| 15 | `microsoft/microsoft-decision-1` § | **87.5** (82.9-91.5) | 95% | 96% | 95% | 1% | 0% | 347ms | 424ms | 100.0% | $0.157 |
| 16 | `google/gemini-decision-2` | **87.1** (83.6-90.4) | 98% | 96% | 82% | 0% | 0% | 417ms | 653ms | 100.0% | $0.444 |
| 17 | `typesafe/jev-1.13` § | **86.5** (81.4-90.9) | 96% | 96% | 95% | 1% | 0% | 184ms | 272ms | 99.8% | $0.211 |
| 18 | `perplexity/pplx-decider-v1.2` | **86.5** (82.6-90.0) | 96% | 95% | 90% | 1% | 0% | 871ms | 3.7s | 93.0% | $0.080 |
| 19 | `respan/span-02` | **86.4** (81.5-90.4) | 95% | 96% | 98% | 1% | 0% | 2.3s | 2.6s | 85.9% | $0.060 |
| 20 | `google/gemini-decision-1` | **85.6** (80.8-90.1) | 97% | 96% | 82% | 0% | 0% | 405ms | 594ms | 100.0% | $0.440 |
| 21 | `heygen/heygen-decision-1-turbo` | **85.4** (81.2-89.6) | 96% | 96% | 85% | 0% | 0% | 425ms | 1.2s | 99.9% | $0.978 |
| 22 | `heygen/heygen-decision-1` | **85.3** (80.8-89.6) | 96% | 96% | 82% | 1% | 0% | 600ms | 1.4s | 99.5% | $1.458 |
| 23 | `celeris/celeris-1.1-decision` | **84.9** (80.6-88.7) | 95% | 95% | 92% | 0% | 0% | 154ms | 248ms | 99.9% | $0.017 |
| 24 | `levanto/sage2` | **84.7** (79.4-89.0) | 93% | 97% | 88% | 0% | 0% | 1.0s | 1.6s | 100.0% | $0.490 |
| 25 | `liquid/d1.2-ultra` | **84.5** (79.7-88.7) | 96% | 96% | 92% | 1% | 0% | 345ms | 890ms | 99.4% | $0.157 |
| 26 | `cloudflare/clef-2` | **83.9** (79.2-88.2) | 96% | 96% | 85% | 1% | 0% | 359ms | 577ms | 100.0% | $1.289 |
| 27 | `liquid/d1.3` | **83.5** (79.1-87.1) | 96% | 96% | 82% | 0% | 0% | 293ms | 479ms | 99.9% | $0.075 |
| 28 | `liquid/d1.3-ultra` | **82.7** (77.9-86.8) | 96% | 96% | 78% | 1% | 0% | 322ms | 750ms | 98.8% | $0.157 |
| 29 | `openai/gpt-6-luna-decisions` § | **82.3** (76.3-87.5) | 94% | 96% | 95% | 1% | 2% | 243ms | 409ms | 98.3% | $0.555 |
| 30 | `baseten/elephant-1:free` | **81.2** (75.8-86.2) | 95% | 96% | 80% | 0% | 0% | 445ms | 765ms | 98.4% | $0.000 |
| 31 | `perplexity/pplx-decider-flash-v1.3:free` | **80.7** (75.1-85.5) | 95% | 96% | 75% | 0% | 0% | 256ms | 444ms | 100.0% | $0.000 |
| 32 | `nvidia/nemotron-3.5-decision-8b:free` | **80.6** (73.8-86.1) | 94% | 95% | 85% | 1% | 0% | 267ms | 704ms | 99.9% | $0.000 |
| 33 | `nace-ai/drex-v1.5` † | **80.5** (75.0-85.6) | 94% | 96% | 82% | 1% | 0% | 293ms | 851ms | 99.9% | $0.147 |
| 34 | `liquid/d1.1` | **79.3** (74.0-84.2) | 95% | 95% | 80% | 1% | 0% | 421ms | 654ms | 100.0% | $0.075 |
| 35 | `liquid/d1` § | **78.5** (72.7-83.5) | 95% | 95% | 68% | 1% | 0% | 260ms | 411ms | 100.0% | $0.089 |
| 36 | `parallel/decisions-fast` ‡ | **78.4** (72.3-84.0) | 94% | 95% | 85% | 1% | 0% | 697ms | 1.0s | 99.8% | $0.000 |
| 37 | `cloudflare/clef` § | **76.6** (71.2-81.3) | 95% | 94% | 75% | 1% | 0% | 820ms | 1.9s | 98.9% | $0.286 |
| 38 | `perplexity/pplx-decider-flash-v1.2` | **76.2** (70.2-81.4) | 95% | 93% | 70% | 1% | 0% | 386ms | 507ms | 99.5% | $0.057 |
| 39 | `scaledown/classify-1` § | **75.4** (70.6-80.0) | 93% | 92% | 82% | 0% | 0% | 579ms | 1.4s | 97.3% | $0.484 |
| 40 | `liquid/d1.2` | **74.0** (69.0-78.8) | 95% | 93% | 75% | 1% | 0% | 387ms | 809ms | 100.0% | $0.075 |
| 41 | `cloudflare/clef-flash` § | **73.4** (68.2-78.5) | 94% | 94% | 72% | 1% | 0% | 596ms | 1.3s | 100.0% | $0.118 |
| 42 | `togethercomputer/tev1-4b-experimental` | **70.3** (63.8-75.8) | 93% | 91% | 75% | 1% | 0% | 778ms | 1.0s | 99.8% | $0.261 |
| 43 | `cloudflare/clef-omni` | **66.3** (59.9-72.2) | 93% | 92% | 68% | 1% | 0% | 379ms | 562ms | 100.0% | $0.802 |
| 44 | `antdigital/lingdt-decision-fast-1.0:free` | **58.6** (49.9-66.3) | 86% | 90% | 88% | 3% | 0% | 1.3s | 1.4s | 100.0% | $0.000 |
| 45 | `jaredpalmer/kev-4b` | **58.5** (52.4-64.1) | 94% | 87% | 55% | 0% | 0% | 1.0s | 1.6s | 100.0% | $0.154 |
| 46 | `upstage/solar-decide-flash` § | **57.3** (49.5-64.8) | 84% | 89% | 85% | 4% | 0% | 1.3s | 1.6s | 100.0% | $0.575 |
| 47 | `baseten/joey-1` | **55.6** (48.4-62.0) | 85% | 89% | 68% | 0% | 0% | 360ms | 572ms | 100.0% | $0.044 |
| x | `baseten/groundhog-1` † | **81.5** (77.0-85.5) | 90% | 96% | 90% | 0% | 23% | 343ms | 417ms | 77.1% | $0.119 |
| x | `nace-ai/drex-v2.0` † (split) | **64.7** (58.1-70.6) | 80% | 92% | 70% | 1% | 22% | 769ms | 1.6s | 77.9% | $0.175 |
| x | `inception/mercury-decide` (retired) § | **4.6** (2.4-7.5) | 4% | 97% | 100% | 0% | 96% | 3.9s | 13.3s | 1.2% | $0.004 |

**x** is disqualified: over 5% errors or refusals, which in every case traces to the provider (`429`
quota, `429 Model busy`, `429 rate_limit_exceeded`) rather than the question set. Groundhog's row is the
better of two attempts; every answered call in both was inside the 2.5s timeout, so its latency columns are
sound, and its score is what it managed on the calls the provider let through. Gemini sat in this block
until 2026-12-01, when a clean retest of the same build ranked it (85.6); its old attempts are still in
`runs/`. **†** ran at concurrency 1
rather than 2, so its latency and under-2.5s share are a best case; accuracy is unaffected. **§** predates per-call cost capture, so its
cost is the average over identical repeats and may run a few percent low for a cache-capable model.
**‡** is "not billed", not free: every call came back with `usage.cost: 0`, while the catalog price would
put it near $0.93 per 1,000 turns.

*Under 2.5s* is the share of calls that answered inside Oracle's real timeout (`oracleTimeout` in
`gateway/oracle.go`); a call over it is dropped and that turn runs with Oracle off. *$/1k turns* is one
decision call per turn, measured on the first send of each state, which is what a production turn is.
*Verdict*, *trigger* and *focus* describe what production's own rules did with each answer, not just
whether the raw answer was right.

## Reading the ranking

With 274 scored cases the intervals are about ±4 points, so a gap under 2.5 points is noise and rank
within a tier means nothing. Four tiers:

- **Reflex, Perplexity v1.1 (retired), Drex Max, Drex Max v2, Jev 1.16, Mammoth** — 90 and up.
- **Perplexity v1.3 free, Guardian 1 Decider, Mercury free (retired), SubQ Snap 1.3, Bison 1, D1 Ultra, Jev 1.14,
  Microsoft, Gemini Decision 2, Jev 1.13, Perplexity v1.2, Span-02** — 86 to 90, a statistical tie.
- **The HeyGen pair, Gemini 1, Celeris 1.1, D1.2 Ultra, Sage 2, Clef 2, D1.3, D1.3 Ultra, Luna, Elephant, Perplexity Flash v1.3
  free, Nemotron 3.5 8B, Drex 1.5, D1.1, D1, Clef, Flash v1.2, Classify 1** — 75 to 86.
- **Clef Flash, Tev1, Clef Omni, LingDT Fast, Kev, Solar Flash, Joey 1** — 55 to 74.

Drex 2.0 and Groundhog 1 are in no tier: 22% and 23% of their calls failed upstream (`429 Model busy`,
`429 Rate limit exceeded`), so both are disqualified rather than ranked. Gemini 1 was in that pair until
its 2026-12-01 retest ranked it at 85.6, which puts it at the top of the 75-to-86 tier and a statistical
tie with the pin.

Only two things separate the leaders, and neither is in the score: **speed** (Jev is 10x faster at the
median than Reflex) and **focus actions**, the one check that changes what Oracle actually does rather
than what it says (Jev 98%, Drex Max, Drex Max v2 and Mammoth 92 to 95%).

<p align="center"><img src="accuracy-vs-latency.svg" alt="Scatter of score against median latency with Oracle's 2.5 second timeout marked" width="860"></p>

Cost is a rounding error at this scale — the priciest model tested is $1.46 per 1,000 turns — so it
decides nothing here. It is reported because a model whose catalog price and measured bill disagree
(Reflex by 4.5x) is a trap worth seeing, and because the HeyGen pair's bill comes from a tokenizer that
burns 10k tokens on a 4k-token prompt, which no catalog price shows.

<p align="center"><img src="cost.svg" alt="Cost per 1000 Oracle turns, ranked" width="860"></p>

<p align="center"><img src="tracks.svg" alt="Score for each model on each family of questions, best in each row boxed" width="860"></p>

## Roster status (checked 2026-12-22)

`GET /api/v1/models?output_modalities=decisions` returned **58 entries** (checked 2026-12-22): 39 ids that
are a bench row id in the table (38 scored, plus Groundhog 1 disqualified), 9 `~` aliases, the 2 paid
builds of the Mammoth and Elephant `:free` rows, and 8 ids with no row. (A 2026-12-21 check returned 57
entries with 38 row ids; since then `subquadratic/subq-snap-1.3` was added and `langchain/raven-1` was
replaced in the catalog by its `:free` sibling, so the total rose by one and the no-row count did not
change.) The rows below are unchanged except
for the new SubQ Snap 1.3 row in the table. The filter is on output
modality, not on "can answer Choice questions", so each of those is a judgment rather than an omission:

| Model | Why it has no row |
|---|---|
| `nace-ai/drex-max-finance` (since left the catalog) | Probed 2026-11-10: it drops Max's 16-question cap, but scored 84.0 against Max's 86.9 on 60 cases with 93.3% per-check agreement — the same model with a finance tilt, `emotional` -32, and 1% dangerous false nudges against Max's 0%. Recorded in the [plan doc](../../plans/oracle-benchmark.md). |
| `respan/span-01`, `-lite`, `-lite:free` | `noul`-only: they reject every Choice question, so they are N/A rather than scored zero. |
| `upstage/solar-decide` | Answers correctly but takes 10 to 21s per call, 4x Oracle's timeout. |
| `cloudflare/clairic` | Not a decision model: `/api/alpha/extractions` only, a different response shape. |
| `morph/prism` | Not a general decision model: Morph's AI-text detector, one fixed `noul` question (was this written by an AI) plus an optional provider-name Choice, not Oracle's 23-question surface. |
| `langchain/raven-1` | A trajectory model, not a message classifier: it rejects Oracle's request outright (`HTTP 422: state must be a trajectory` — a chat-message list, not Oracle's string state) and caps questions at 10. It will answer Choice questions when the state is wrapped as a one-message chat list (confirmed by one probe), but that would need a production adapter plus 3 requests a turn at $0.00075 each for a model whose job is scoring whole agent runs. N/A, not scored zero. The catalog now lists its `:free` slug instead of the paid id; same N/A. |
| `nvidia/nemotron-3.5-decision-8b` | The paid sibling of the `:free` row just benched ($0.042/M on DeepInfra); not re-run, since only the `:free` slug was queued. |
| `baseten/mammoth-1`, `baseten/elephant-1` | The same builds the table ran as `:free`, now paid ($0.10/M and $0.035/M). Not re-run, since the weights did not change. |
| the 9 `~…-latest` aliases | A moving alias makes a result uninterpretable, so the versioned id is what runs. |

Free and paid have swapped in both directions since the runs, which is why the table names the build it
measured: Mammoth and Elephant moved `:free` → paid, and Parallel went the other way — its `:free` id now
has no endpoints while the paid id serves a $0 one, so the 78.4 row is unchanged and still free. Both
Mercury entries, Perplexity v1.1, `liquid/d1`, `liquid/d1.1`, `liquid/d1.2-ultra`, `nace-ai/drex-max`, `nace-ai/drex-v1.5` and
`nace-ai/drex-v2.0` now resolve to no endpoints at all, so their rows are records. Google's entry appeared on 2026-11-11 and its 429s were, as suspected at the time,
launch-week quota pressure: the 2026-12-01 retest of the same build answered all 885 calls and ranks it 19th.
Perplexity v1.3 and the two
HeyGen builds arrived on 2026-11-12 and were run on 2026-11-13; Ant Digital's LingDT arrived on 2026-11-26,
and only its `:free` id has endpoints, so it carries the free-tier caveats — it can be rate-limited or
withdrawn without notice, as Mammoth's was. Liquid's `d1.3-ultra` arrived on 2026-11-30 and was benched the
next day; it is a paid build with a single endpoint (`liquid/d1.3-ultra-20261130`), so none of those caveats
apply to it — it simply scored 82.7. Cloudflare's `clef-2` arrived on 2026-12-11 (build
`cloudflare/clef-2-20261211`) and was benched hours later; it is likewise a single-endpoint paid build, and
one of two builds (with `liquid/d1.3`) whose `:free` slug exists in the catalog with **no endpoints**, so
there was no free path to run it on. Nace's `drex-max-v2` (build `nace-ai/drex-max-v2-20261214`) arrived on 2026-12-14 and was benched
the same day; it is a single-endpoint paid build on DeepInfra ($0.06/M input, completion free), with no `:free`
slug. Liquid's `d1.3` arrived on 2026-12-15 (created 19:42Z, build `liquid/d1.3-20261210`) and was benched
about ten minutes later; it is a single-endpoint paid build ($0.02/M input, completion free), and like Clef 2
its `:free` slug exists in the catalog with no endpoints. Google's `gemini-decision-2` (created
2026-12-15T04:25Z, build `google/gemini-decision-2-20261215`) arrived the same day with its own `~` alias and
was benched that night; it is a paid build ($0.10/M input, completion free) with two endpoints (Google's
Vertex and AI Studio), no implicit caching, and like Clef 2 and d1.3 its `:free` slug has no endpoints.
NVIDIA's `nemotron-3.5-decision-8b` arrived on 2026-12-16T01:42Z (build `nvidia/nemotron-3.5-decision-8b-20261208`)
and was benched that day; the `:free` slug is the one that ran (`nvfp4` on Nvidia, 131k context, no implicit
caching, $0) and its paid sibling is on DeepInfra at $0.042/M in `bf16`. Also on 2026-12-16, LangChain's
`raven-1` (trajectory model, N/A — see the table above) appeared in the catalog, and Perplexity's
`guardian-1-decider` (created 19:07Z, build `perplexity/guardian-1-decider-20261216`) arrived and was
benched hours later; it is a single-endpoint paid build ($0.02/M input, completion free, no implicit
caching), and its `:free` slug exists in the catalog with no endpoints. Levanto's `sage2` (created
2026-12-17T00:18Z, build `levanto/sage2-20261209`) arrived on 2026-12-17 and was benched that day; it is a
single-endpoint paid build on Near AI ($0.10/M input and **$1/M output** — the first row here whose
provider prices completion tokens separately) with a 32k context and no implicit caching, and its `:free`
slug exists in the catalog with no endpoints. Celeris's `celeris-1.1-decision` arrived on 2026-12-03
(created 00:16Z, build `celeris/celeris-1.1-decision-20261203`) and was benched on 2026-12-21; it is a
single-endpoint paid build on Celeris ($0.004/M input, completion free, 131k context, no implicit
caching) and has no `:free` slug in the catalog. Subquadratic's `subq-snap-1.3` arrived on 2026-12-21
(created 23:30Z, build `subquadratic/subq-snap-1.3-20261216`) and was benched the next day; it is a
single-endpoint paid build on Subquadratic ($0.02/M input, completion free, 393k context, implicit
caching, no `:free` slug, no question cap).

## Where things are

- [notes.md](notes.md) — per-model notes, question caps, refusals, why Reflex costs more, method,
  caveats, and the full reproduce steps.
- [results.md](results.md) — the same table, generated.
- [`runs/`](runs/) — the saved leaderboards this page is built from; commit a new one with every run.
- [`call-stats.json`](call-stats.json) — per-model call tallies (timeout share, refusals by family) so the
  charts rebuild without the raw logs.
- [`oraclebench/weights.yaml`](../../../oraclebench/weights.yaml) — scoring weights and the 5s bench
  budget (deliberately looser than production's 2.5s).
- [Design and decisions](../../plans/oracle-benchmark.md), [how to write cases](../../../oraclebench/AUTHORING.md).

## Reproduce it

```bash
# a new model runs in its own invocation, same flags as every other one
polaris oracle-bench --models morph/reflex --repeats 3 --seed 1 --concurrency 2 --timeout 15s \
  --label "morph reflex"

# then merge every saved leaderboard back into the table and charts
polaris oracle-bench report \
  --run docs/benchmarks/oracle-decision-models/runs/<a>.json,docs/benchmarks/oracle-decision-models/runs/<b>.json,... \
  --calls 'oraclebench/results/*-calls.jsonl'
```

Pacing for `:free` models, the `--calls` footgun, and what makes two runs mergeable are in
[notes.md#reproduce-it](notes.md#reproduce-it).
