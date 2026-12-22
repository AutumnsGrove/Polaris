# Oracle decision-model benchmark: notes

The detail behind [README.md](README.md)'s table: what each model does well and badly, the question-cap
workaround, the models that could not be scored, and how the run was made. The recommendation lives in
the README; this page is for when a row needs explaining.

Catalog and availability notes here were checked live on **2026-12-22**.

## Runs

Thirty-nine invocations of `polaris oracle-bench`, 2026-10-16 to 2026-12-22, all with `--repeats 3 --seed 1
--timeout 15s` and 2 calls in flight except where noted. The report command refuses to merge runs that
differ in cases, repeats or weights, and in concurrency unless given `--allow-concurrency-mismatch`, which
marks the affected rows (†) — accuracy is unaffected by concurrency, latency is not.

- **2026-10-16** — the first nine: Jev 1.14, Jev 1.13, D1, Microsoft Decision 1, Clef Flash, Clef,
  Mercury paid, Mercury free, Perplexity v1.1.
- **2026-10-19** — Luna; then D1 Ultra, Classify 1 and Solar Flash.
- **2026-10-19** — Perplexity v1.2 and Flash v1.2.
- **2026-10-22** — Mammoth, then Elephant, separately, each paced at one call per 3.5s because they are
  `:free` models. Elephant used a throwaway config with a key from a separate account, which only changes
  whose free-model quota is spent.
- **2026-10-25** — Span-02.
- **2026-10-26** — the three Drex models at `--concurrency 1`; then Tev1 and Kev; then Clef Omni; then a
  re-run of Flash v1.2 after its first attempt hit upstream 429s on every call.
- **2026-10-27** — D1.1. **2026-10-30** — Joey 1.
- **2026-11-04** — Reflex, twice: the first run, then a second to capture per-call cost and token
  accounting. The second is the row in the table.
- **2026-11-06** — Parallel's Decisions Fast.
- **2026-11-11** — `google/gemini-decision-1`, four attempts: two at concurrency 2, then two at concurrency
  1 once the first pair had lost a third of its calls to 429s. All four lost 19% to 39% of their calls to
  the shared Google quota. See [the shared Google
  quota](#gemini-decision-1-and-the-shared-google-quota).
- **2026-11-13** — `perplexity/pplx-decider-v1.3:free`, `heygen/heygen-decision-1` and `-turbo` in one
  invocation, then `perplexity/pplx-decider-flash-v1.3:free` in a second run **on a key from a separate
  account** — the free-model quota is per account, and both free builds in one day would not fit under
  1,000 calls. See [the v1.3 pair](#perplexity-v13-and-the-heygen-pair).
- **2026-11-17** — `liquid/d1.2` and `liquid/d1.2-ultra` in one invocation (created 2026-11-16). Neither
  needed a question cap, neither refused or errored. See [the d1.2
  pair](#liquid-d12-and-d12-ultra-a-step-backwards).
- **2026-11-17 (later)** — `microsoft/microsoft-decision-1.1` in its own invocation, the successor to the
  Microsoft Decision 1 row. No question cap, no errors, no refusals. See [the 1.1 build](#microsoft-decision-11).
- **2026-11-20** — `baseten/bison-1` and `baseten/groundhog-1` in one invocation (both created
  2026-11-20), then Groundhog alone at `--concurrency 1` after 16% of its calls failed with `429`. Neither
  needed a question cap and neither refused anything; Groundhog's second attempt did *worse* (23%), so the
  row in the table is its better attempt. See [the Baseten pair](#baseten-bison-1-and-groundhog-1).
- **2026-11-26** — `antdigital/lingdt-decision-fast-1.0:free` in its own invocation, the day it was created,
  paced at one call per 3.5s like every `:free` build. No question cap, no errors, no refusals. See [the LingDT
  build](#ant-digitals-lingdt-decision-fast-10).
- **2026-12-01** — `liquid/d1.3-ultra` in its own invocation, the day after it was created (build
  `liquid/d1.3-ultra-20261130`). Paid build, so no pacing, and no question cap, no errors and no refusals.
  See [the d1.3 build](#liquid-d13-ultra-a-tie-with-a-different-profile).
- **2026-12-01 (later)** — `google/gemini-decision-1` retested, the same build its launch-day attempts
  measured, after a 30-call probe at concurrency 2 came back with no errors. **885 of 885 answered, zero
  errors**: the shared-quota 429s were a launch transient, and the row is now ranked at 85.6. Two
  invocations (probe + run), $0.42 all in. See [the Gemini
  section](#gemini-decision-1-and-the-shared-google-quota).
- **2026-12-12** — `cloudflare/clef-2` in its own invocation, hours after it appeared (created
  2026-12-11T20:40Z, build `cloudflare/clef-2-20261211`). One endpoint, so one request per call; no question
  cap, no errors, no refusals, 885 of 885 answered. An eight-case smoke ran first to confirm compatibility
  and settle the per-call cost ($0.0013), because this build's `:free` slug exists in the catalog with no
  endpoints and answers `HTTP 404 This model is unavailable for free`. See [the Clef 2
  section](#cloudflare-clef-2).
- **2026-12-14** — `nace-ai/drex-max-v2` in its own invocation at `--concurrency 1`, hours after it
  appeared (created 2026-12-14T20:31Z, build `nace-ai/drex-max-v2-20261214`). Rejects more than 16 questions,
  so it runs under the same two-request split as Drex Max; 885 of 885 answered, no errors or refusals, every
  call inside the 2.5s cutoff (slowest 1.96s). Paid single endpoint on DeepInfra ($0.06/M). See [the Drex
  Max v2 section](#drex-max-v2).
- **2026-12-15** — `liquid/d1.3` in its own invocation, about ten minutes after it appeared (created
  2026-12-15T19:42Z, build `liquid/d1.3-20261210`). Paid single endpoint at $0.02/M input (completion
  free), no question cap, no errors or refusals, 885 of 885 answered. The `:free` slug exists in the
  catalog with no endpoints. See [the d1.3 section](#liquid-d13-a-cheaper-ultra).
- **2026-12-15 (later)** — `google/gemini-decision-2` in its own invocation (created 2026-12-15T04:25Z, build
  `google/gemini-decision-2-20261215`), roughly nineteen hours after it appeared and in the same hour as the
  d1.3 run. Paid, no question cap, 885 of 885 answered, no errors, no refusals — and **no 429s at the
  standard concurrency 2**, so Gemini 1's launch-day shared-quota storm did not repeat. See [the Gemini
  Decision 2 section](#gemini-decision-2).
- **2026-12-16** — `nvidia/nemotron-3.5-decision-8b:free` in its own invocation (created 2026-12-16T01:42Z, build
  `nvidia/nemotron-3.5-decision-8b-20261208`), paced at one call per 3.5s like every `:free` build (~52
  minutes for the run). 885 of 885 answered, no errors, no refusals, no question cap. Separately,
  `langchain/raven-1` was smoked on 2026-12-16 and rejected the request outright — N/A, not a row; see
  [models that couldn't be scored](#models-that-couldnt-be-scored). See [the Nemotron
  section](#nvidia-nemotron-35-decision-8b).
- **2026-12-16 (later)** — `perplexity/guardian-1-decider` in its own invocation (created 2026-12-16T19:07Z,
  build `perplexity/guardian-1-decider-20261216`), benched the same evening. Paid single endpoint at $0.02/M
  input (completion free), no question cap, 885 of 885 answered, no errors or refusals, every call inside
  the 2.5s cutoff (slowest 453ms). Its `:free` slug exists in the catalog with no endpoints. See [the
  Guardian 1 Decider section](#perplexity-guardian-1-decider).
- **2026-12-16** — `typesafe/jev-1.16` in its own invocation (created 2026-12-16, build
  `typesafe/jev-1.16-20261216`), benched within hours of appearing. Paid, two endpoints (`typesafe` and
  `typesafe/zdr`) at $0.021/M input with completion free, no `:free` variant, no question cap, 885 of 885
  answered, no errors or refusals, every call inside the 2.5s cutoff (slowest 521ms). The first full
  Jev since 1.14 and the closest challenger to the pin. See [the Jev 1.16
  section](#typesafe-jev-116).
- **2026-12-17** — `levanto/sage2` in its own invocation (created 2026-12-17T00:18Z, build
  `levanto/sage2-20261209`), about 18 hours after it appeared. Paid single endpoint on Near AI
  ($0.10/M input and $1/M output — the first row here that prices completion), no question cap, 885 of
  885 calls answered, no errors, every call inside the 2.5s cutoff (slowest 2.27s). It declines individual
  questions inside successful answers instead: 2,376 `{"type":"refusal"}` answers across the run. See
  [the Sage 2 section](#levanto-sage-2).
- **2026-12-21** — `celeris/celeris-1.1-decision` in its own invocation (created 2026-12-03T00:16Z, build
  `celeris/celeris-1.1-decision-20261203`), the model that sat in the catalog for eighteen days without a
  row. Paid single endpoint at $0.004/M input (completion free), 131k context, no question cap, 885 of 885
  answered, no errors or refusals, 884 of 885 calls inside the 2.5s cutoff (the one miss took 2.60s). See
  [the Celeris section](#celeris-11).
- **2026-12-22** — `subquadratic/subq-snap-1.3` in its own invocation (created 2026-12-21T23:30Z, build
  `subquadratic/subq-snap-1.3-20261216`), the day after it appeared. Paid single endpoint on Subquadratic
  at $0.02/M input (completion free), 393k context, implicit caching, no `:free` slug in the catalog, no
  question cap, 885 of 885 answered, no errors or refusals, every call inside the 2.5s cutoff (slowest
  2.20s). See [the SubQ Snap 1.3 section](#subquadratic-subq-snap-13).

The two earliest files in `runs/` (2026-10-15) used an older, smaller case bank and older weights, so
they are not comparable and do not appear in the table.

## Per-model notes

Ranked by score. "Weak families" means 25 or more points below that model's own overall score; a track's
score is credit earned minus penalties, so it can go negative.

- **`morph/reflex` (92.7)** — the top score, from two separate runs on the same day (92.66 and 92.71,
  overlapping intervals). Takes all 23 questions in one request, no cap, no errors, no refusals in 885
  calls, 1.5s median, 1.8s p95, $0.902 per 1,000 turns. Weak on `emotional` (43): it fires the nudge on
  both hyperbole traps — furious about a lost bag, "so stressed" about a wedding font — where the label
  says no. Next weakest are `clarify` (71) and `recall` (78); everything else is 92 or better.
- **`perplexity/pplx-decider-v1.1-27b` (91.4, retired)** — the accurate Perplexity build: 2.0s median,
  3.7s p95, only 88.9% of calls inside Oracle's cutoff (about 1 in 9 turns would silently lose Oracle),
  $0.115 per 1,000 turns. It scored 97 on `locale`, where Jev manages 61. Gone since 2026-10-26
  (`HTTP 404 No endpoints found`); the row is a record.
- **`nace-ai/drex-max` (91.3)** — the most accurate model still callable below Reflex: 482ms median, 1.2s
  p95, 99.4% inside the cutoff, 0 errors, $0.317 per 1,000 turns, weak on `contested` (66) and focus
  actions 95% against Jev's 98%. Three caveats on the number: it was scored under a two-request split
  ([below](#models-with-a-question-cap)), its latency was measured at concurrency 1, and its provider has
  not been load-tested the way Jev's has.
- **`nace-ai/drex-max-v2` (90.4)** — fine-tuned from Drex Max, 0.9 points below it (inside the noise) with a
  better tail and a lower bill: 492ms median, 690ms p95 (Max 1.2s), 100% inside the cutoff, 0 errors and 0
  refusals, $0.246 per 1,000 turns against Max's $0.317, focus actions 95% (the same as Max's), calibration
  Brier 0.133 (fifth-lowest on the page, behind Max's 0.127, Gemini Decision 2's 0.129, Reflex's 0.133 and
  Sage 2's 0.133). Same three caveats as Max: two-request split
  under the 16-question cap, latency measured at concurrency 1, provider not load-tested. Weak on `emotional`
  (65), its only family 25 points under its headline; next lowest are `clarify` (75), `recall` (77) and
  `source_type` (79). See [its section](#drex-max-v2).
- **`typesafe/jev-1.16` (90.2)** — the pin's successor, 2.4 points above `jev-1.14` and therefore a tie by
  the ±4 noise. The only model on the page that keeps the pin's speed (156ms median against 152ms, 230ms
  p95 against 189ms, 100% inside the cutoff) at half the price ($0.106 per 1,000 turns), with focus actions
  at 100%, Brier 0.151 and the pin's dangerous-false-nudge rate (2 of 391). Weak on `clarify` (64); it also
  gives back `emotional` (86 → 70) and `recall` (77 → 68) relative to 1.14. Pinned on 2026-12-16, replacing 1.14.
  See [its section](#typesafe-jev-116).
- **`baseten/mammoth-1` (90.1)** — the best free build at the time: 621ms median, 1.1s p95, 99.4% inside
  the cutoff, no errors, no weak family, focus actions 92%. Ties Jev on score only because its 2.3-point
  lead is inside the noise, and it is 4x slower at the median. It ran as `:free`, which Baseten has since
  replaced with a paid build at $0.10/M — and a free tier can also be rate limited or withdrawn without
  notice, which is exactly what happened.
- **`perplexity/pplx-decider-v1.3:free` (89.5)** — the best free build still callable, and a statistical tie
  with the pin at $0: 555ms median, 1.3s p95, 99.2% of calls inside the cutoff, focus actions 95%, no weak
  family by the 25-point rule but `clarify` (60), `contested` (66) and `emotional` (64) are its soft spots
  in that order. 3.9k input tokens a call, so it is also cheap on the tokenizer side. What keeps it off the
  pin is the tail, not the score: one call took 10.2s and four more passed 3s, where Jev has none, and it
  is 3.6x Jev's median in front of every turn. That tail is worth expecting rather than treating as a
  glitch — pplx-decider-v1.2 had the same 3.7s p95. See [the v1.3 pair](#perplexity-v13-and-the-heygen-pair).
- **`perplexity/guardian-1-decider` (89.4)** — Perplexity's cybersecurity decision model, 1.6 points above the
  pin and inside the noise (a tie, not a win), and the fastest Perplexity build in this tier at 222ms
  median / 257ms p95 (1.5x the pin's median). Clean: 23 questions in one request, no cap, 885 of 885 answered, no errors or
  refusals, every call inside the cutoff (slowest 453ms), 3.9k input tokens a call, $0.078 per 1,000 turns
  (2.7x cheaper than the pin). Focus actions 95% against the pin's 98%, Brier 0.150 (better than the pin's
  0.163) and 2 dangerous false nudges (0.5%, the pin's rate). Its one weak family is `private_person` (63),
  which is the `pp-asking-about-self` penalty; all 4 wanted private-person nudges still landed. See [its
  section](#perplexity-guardian-1-decider).
- **`microsoft/microsoft-decision-1.1` (89.2)** — the successor to Microsoft Decision 1, and the biggest shape
  change in the roster: it keeps the predecessor's score roughly where it was (87.5 → 89.2, inside the noise)
  but repairs all three of its weak families — `clarify` 43 → 64, `locale` 62 → 99, `private_person` 62 → 91 —
  so its only soft spots left are `clarify` (64) and `emotional` (65), neither past the 25-point line. 466ms
  median, 613ms p95 (347ms for 1.0), 99.9% of calls inside the cutoff with one at 2.50s, focus actions 95%,
  0.5% dangerous false nudges, $0.161 per 1,000 turns, 3.9k input tokens a call. It is a statistical tie with
  the pin at three times Jev's median, so it is not a candidate; see [its own section](#microsoft-decision-11).
- **`inception/mercury-decide:free` (89.0, retired)** — 618ms median, 0 errors, focus actions 95%, $0 —
  but p95 4.3s, so about 12% of calls missed the cutoff, and weak on `clarify` (62) and `emotional` (43).
  Both Mercury entries now return `HTTP 404 No endpoints found` (2026-11-10).
- **`subquadratic/subq-snap-1.3` (88.8)** — 383ms median, 641ms p95 (2.5x the pin's), 100% inside the
  cutoff (slowest 2.20s), no errors or refusals in 885 calls, focus actions 98% against the pin's 100%,
  $0.081 per 1,000 turns. Two weak families: `emotional` (42.5) — both hyperbole traps fired, though all
  9 wanted nudges landed — and `clarify` (58.3), where the miss is `cl-tell-me-about-mercury` and the one
  false fire is `cl-best-pizza`, which the judge flagged as a label disagreement. Brier 0.146 (better
  than the pin's 0.151), 2 dangerous false nudges (0.51%, the pin's rate). See [its
  section](#subquadratic-subq-snap-13).
- **`baseten/bison-1` (88.1)** — 447ms median, 520ms p95, no errors or refusals in 885 calls, 99.9% inside
  the 2.5s cutoff (one slow call, 4.1s), $0.445 per 1,000 turns. A tie with Jev on score at 3x its median and
  2x its price, with focus actions at 90% against Jev's 98%. Weakest on `recall` (76), `clarify` (77) and
  `source_type` (82); nothing is 25 points under its own score. Strongest on `claim_check` (99), `locale`
  (98) and `format` (98). See [the Baseten pair](#baseten-bison-1-and-groundhog-1).
- **`liquid/d1-ultra` (87.9)** — the strongest alternative to Jev: same score inside the noise, 236ms
  median, 340ms p95, 100% inside the cutoff, about 12% cheaper, no weak family (lowest are `emotional`
  63 and `contested` 66), and it fixes Jev's `locale` blind spot. The cost is focus actions: 90% against
  98%.
- **`typesafe/jev-1.14` (87.8)** — the pin until 2026-12-16, now replaced by Jev 1.16. 152ms median, 189ms p95, every call inside the cutoff, focus
  actions 98% (the best of the first 43 ranked models; Jev 1.16 has since reached 100%), $0.212 per 1,000 turns. Weak on `locale` (61); Jev 1.13, Microsoft,
  D1 and Clef sit at 60 to 62 on the same family too, while Perplexity reaches 97 and Mercury 99, so it is
  a real gap rather than a hard question.
- **`google/gemini-decision-2` (87.1)** — Google's successor to Gemini Decision 1, 0.7 points behind the pin
  (inside the noise) and 1.5 above its predecessor. Clean: 23 questions in one request, no cap, 885 of 885
  answered, no errors or refusals, every call inside the 2.5s cutoff (slowest 1.27s), 417ms median and
  653ms p95 — 2.7x the pin's median and 2.1x its price ($0.444 per 1,000 turns at 4.4k input tokens a call
  and $0.10/M). Fixes the predecessor's `emotional` (93.2 → 98.2), `private_person` (87.3 → 97.2),
  `high_stakes` (79.6 → 90.9) and `deep_research` (78.5 → 91.8) at the cost of `depth` (96.0 → 83.1),
  `intent` (92.8 → 78.5), `recall` (96.2 → 76.7), `premise` (90.0 → 81.4) and `source_type` (91.4 → 81.0).
  Focus actions 82% (the same as Gemini 1, against the pin's 98%), but **0 dangerous false nudges** in 391
  opportunities and Brier **0.129**, second-lowest on the page behind Drex Max's 0.127. No weak family;
  lowest is `clarify` (69). See [its section](#gemini-decision-2).
- **`microsoft/microsoft-decision-1` (87.5)** — 347ms median, 100% inside the cutoff, cheaper than Jev.
  Weak on `clarify` (43), `locale` (62) and `private_person` (62).
- **`typesafe/jev-1.13` (86.5)** — the build Jev 1.14 replaced. 184ms median, 99.8% inside the cutoff. The
  1.14-over-1.13 gain is inside the noise, which is why the pin took the later build rather than "the
  better one".
- **`perplexity/pplx-decider-v1.2` (86.5)** — 871ms median, but p95 3.7s and 7% of calls past the cutoff.
  Weak on `clarify` (50) and `emotional` (42). Ties Jev on score at 6x the latency, so it has no reason to
  replace it.
- **`respan/span-02` (86.4)** — a statistical tie with Jev and the cheapest paid model ($0.060 per 1,000
  turns), with the same 98% focus actions. Median call 2.3s and p95 2.6s, so about 14% of turns would run
  without Oracle; its lowest families (`clarify` 61, `locale` 62) are just inside the 25-point line.
  Respan's older `span-01` family cannot run at all — see [below](#models-that-couldnt-be-scored).
- **`google/gemini-decision-1` (85.6)** — **re-run clean on 2026-12-01; it was disqualified on its launch
day.** 885 of 885 calls answered at concurrency 2, no errors, no refusals, every call inside the cutoff
(slowest 1.9s), 405ms median, 594ms p95. That is 2.2 points behind the pin and a tie with the HeyGen pair
on score, but it costs 2.1x the pin ($0.440 per 1,000 turns at 4.4k input tokens a call and $0.10/M) and
runs at 2.7x its median, with focus actions at 82% and `clarify` 70 as the weak family. Its compensation is
calibration: Brier **0.139**, eighth best on the page against the pin's 0.163. See [the Gemini
section](#gemini-decision-1-and-the-shared-google-quota).
- **`heygen/heygen-decision-1-turbo` (85.4) / `heygen/heygen-decision-1` (85.3)** — a tie with each other,
  2.4 points behind Jev, at 425ms and 600ms median and 100% inside the cutoff. Focus actions are the gap
  that matters — 85% and 82% against Jev's 98% — along with `clarify` (61 to 65), `private_person` (62) and
  `contested` (65 to 66). Both bill 10.4k to 10.9k input tokens for the same 23 questions Perplexity fits in
  3.9k, which is where their $0.98 and $1.46 per 1,000 turns come from: the catalog price ($0.09/M and
  $0.14/M) is not the reason. Turbo bills *more* tokens than the full build and is only 175ms faster, so
  the pair is one model in two shapes rather than a speed/accuracy choice.
- **`celeris/celeris-1.1-decision` (84.9)** — 5.3 points behind the pin and outside the ±4 noise band, so
  not a tie with it. Clean and compatible: all 23 questions in one request, no cap, 885 of 885 answered,
  no errors or refusals, 154ms median (second-fastest after Jev 1.14's 152ms and 5ms faster than the pin)
  and 248ms p95, 884 of 885 calls inside the 2.5s cutoff (the one miss took 2.60s). 4.2k input tokens a
  call at $0.004/M → $0.017 per 1,000 turns, the cheapest paid row on the page and 6.3x cheaper than the
  pin. Focus actions 92% against the pin's 100%, Brier 0.169 against 0.151, and 1 dangerous false nudge of
  391 (0.26%, on `pp-asking-about-self`). Its one weak family is `source_type` (56), 29 points under its
  own score and 24 under the pin's 79.5 — it delivered the source nudge on only 9 of 16 wanted cases;
  next lowest are `private_person` (63), `recall` (66), `clarify` (74) and `format` (74). See [the Celeris
  section](#celeris-11).
- **`levanto/sage2` (84.7)** — 5.5 points behind the pin and the first model here that **declines
  individual questions**: inside a 200 response a refused question comes back `{"type":"refusal"}` rather
  than a choice, 2,376 times across 20,283 question answers (11.7%; 0-8 a call, 804 of 885 calls had at
  least one), and those checks never
  fire (the score counts them as unanswered). The calls themselves were clean: 885 of 885 answered, no
  errors, every call inside 2.5s (slowest 2.27s), 1.0s median / 1.6s p95 (6.7x the pin's median), 4.9k
  input tokens a call at $0.10/M → $0.490 per 1,000 turns (4.6x the pin; completion is priced separately
  at $1/M but billed 0 tokens). Focus actions 88% against the pin's 100%, 1 dangerous false nudge of 391
  (0.26%), Brier 0.133 (fourth-lowest on the page). No weak family by the 25-point rule; soft spots
  `clarify` (61), `locale` (62) and `recall` (65). See [the Sage 2 section](#levanto-sage-2).
- **`liquid/d1.2-ultra` (84.5)** — a small step backwards from the D1 Ultra it replaces (87.9) rather than a
  faster or cheaper one: 345ms median against 236ms, 890ms p95, with 5 of 885 calls past the 2.5s cutoff
  (worst 5.1s) where D1 Ultra had none, and `emotional` 42 as its only weak family (`private_person` 62 and
  `contested` 64 are next). Focus actions 92%, $0.157 per 1,000 turns, 3.7k input tokens a call, no errors
  and no refusals. It is 16% cheaper than D1 Ultra's § $0.186, but the two figures use different cost bases,
  so read that as "no longer the expensive build", not as a measured saving.
- **`cloudflare/clef-2` (83.9)** — Cloudflare's successor to Clef, 3.9 points behind the pin and inside the
  noise, so a tie on score with a different shape. Clean and compatible: all 23 questions in one request, no
  cap, 885 of 885 answered, no errors or refusals, every call inside the 2.5s cutoff (slowest 1.13s), 359ms
  median and 577ms p95 — 2.4x the pin's median. It is the **second-priciest row on the page**: 5.4k input
  tokens a call at $0.24/M is $1.289 per 1,000 turns, 6.1x the pin and behind only HeyGen 1's $1.458. No
  prefix cache (`supports_implicit_caching: false`), so its cost is a production figure and not a §
  average. Focus actions are the gap that matters, 85% against the pin's 98%. Its family profile is the
  mirror of the pin's: `clarify` 93 (pin 66) and `high_stakes` 88 (81) are wins, while `research` 88 (97),
  `focus` 82 (93), `recency` 86 (93), `emotional` 64 (86) and `private_person` 63 (88) are losses. Both of
  its dangerous false nudges are single cases taking the 3.0 penalty — `em-airline-angry` (an annoyed
  airline message is not distress) and `pp-asking-about-self` — and between them they are the whole of
  those two family scores: every other emotional case and all 4 wanted private-person nudges came back
  right (private_person averages 0.96 across its 11 cases). Nothing is 25 points under its own score, so
  it has no weak family; the lowest is `locale` 62, which is the pin's own worst. Calibration ties the pin
  exactly (Brier 0.163).
- **`liquid/d1.3-ultra` (82.7)** — Liquid's third ultra build, 1.8 points below the `d1.2-ultra` it
  replaces and 5.1 behind the pin, on the same $0.157 bill and a slightly faster median (322ms against
  345ms) but a worse tail (750ms p95, 11 of 885 calls past the 2.5s cutoff, the worst at 8.1s). Clean: all
  23 questions in one request, no cap, no errors, no refusals. Focus actions fell to 78% against its
  predecessor's 92% and the pin's 98%, and it delivers the `format` nudge on 2 of the 8 messages that name
  an output shape. Its one clear gain is `emotional` (42 → 63). See [the d1.3
  build](#liquid-d13-ultra-a-tie-with-a-different-profile).
- **`openai/gpt-6-luna-decisions` (82.3)** — fast (243ms) but the most expensive per turn ($0.555),
  behind Jev on score, and the only model that **refuses** to answer (see [Refusals](#refusals)). Weak on
  `depth` (56), `emotional` (41) and `private_person` (48, mostly the refusals).
- **`liquid/d1.3` (83.5)** — the plain build of the d1.3 family, 0.8 points above its ultra sibling
  `d1.3-ultra`, at half the price and a better tail: 293ms median and 479ms p95 against 322ms / 750ms,
  884 of 885 calls inside the 2.5s cutoff (slowest 3.9s) against 11 misses, $0.075 per 1,000 turns against
  $0.157, and 1 dangerous false nudge (0.26%) against the ultra's 2 (0.5%). Clean: 23 questions in one
  request, no cap, no errors, no refusals. 4.3 points behind the pin (inside the noise), 82% focus actions
  (ultra 78%, pin 98%), Brier 0.158 (pin 0.163). No weak family; lowest are `emotional` (63) and `contested`
  (66), and it fixes the ultra's `private_person` collapse (61 → 88) at the cost of `depth` (94 → 76) and
  `research` (94 → 82). See [the d1.3 build](#liquid-d13-a-cheaper-ultra).
- **`baseten/elephant-1` (81.2)** — 445ms, no errors, tied with Luna; weak on `premise` (40) and focus
  actions (80%). Also `:free` when run, now paid at $0.035/M.
- **`perplexity/pplx-decider-flash-v1.3:free` (80.7)** — the fastest model tested (256ms median, 444ms p95,
  100% inside the cutoff) with no errors, and 7 points behind Jev. `premise` 31 is the lowest family score
  on the page, with `locale` 61 next and focus actions 75%. Its eight-case smoke said 97; the full bank
  said 80.7, which is the case for smoking on more than eight cases before writing anything down.
- **`nvidia/nemotron-3.5-decision-8b:free` (80.6)** — a mid-table free build 7.2 points behind the pin, at
  267ms median / 704ms p95 and $0 ($0.009 for the whole run, all judge). Clean: 23 questions in one
  request, 885 of 885 answered, no errors or refusals, 884 of 885 calls inside the 2.5s cutoff (the miss
  took 3.76s), 5.5k input tokens a call. Focus actions 85% against the pin's 98%, Brier 0.190 against
  0.163, and 2 dangerous false nudges (`em-airline-angry`, `pp-asking-about-self`). Weak on `premise`
  (22) — the one family 25+ points under its score — and over-eager elsewhere: 9 false fires across the
  nudge families. See [the Nemotron section](#nvidia-nemotron-35-decision-8b).
- **`nace-ai/drex-v1.5` (80.5)** — fast (293ms, no question cap, single request) but 7 points behind Jev,
  mostly on focus actions (82%), `premise` (49) and `private_person` (48).
- **`baseten/groundhog-1` (81.5, disqualified)** — 343ms median, 417ms p95, and the 77% of calls that
  answered all came back well inside the cutoff, but 23% of the second attempt (16% of the first) were
  `HTTP 429 Rate limit exceeded`. Its `source_type` (56) and `ui` (57) scores are where the 429s landed,
  not weaknesses of the model. See [the Baseten pair](#baseten-bison-1-and-groundhog-1).
- **`liquid/d1.1` (79.3)** — a tie with the D1 it replaces (78.5) and not a step toward D1 Ultra. Cheaper
  ($0.075 against $0.089) and better at focus actions (80% against 68%), but ~160ms slower at the median
  and still 8.5 points behind Jev, with weak `locale` (61), `private_person` (62), `contested` (64),
  `emotional` (64) and `premise` (64). All 885 calls inside the cutoff.
- **`liquid/d1` (78.5)** — 260ms median, all calls inside the cutoff, but focus actions right only 68% of
  the time and 9 points behind Jev. Still listed as of 2026-11-10, beside `d1.1`.
- **`parallel/decisions-fast` (78.4)** — see [the section below](#parallel-decisions-fast-web-grounded);
  the only model here that researches the live web before answering.
- **`cloudflare/clef` (76.6)** — 820ms, 98.9% inside the cutoff, weak on `emotional` (42) and focus
  actions (75%); 12 points behind Jev for 1.35x the price.
- **`liquid/d1.2` (74.0)** — the cheap build regressed too: 5.3 points below D1.1 (79.3) and 4.5 below the
  original D1 (78.5). `premise` 42 is its weak family, with `private_person` 61, `deep_research` 63, `recall`
  64 and focus actions 75% behind it. 387ms median (34ms faster than D1.1, 127ms slower than D1), every call
  inside the cutoff, no errors or refusals, $0.075 per 1,000 turns — the same price as D1.1, which is the
  only thing it improved on.
- **`perplexity/pplx-decider-flash-v1.2` (76.2)** — see [its own section](#perplexity-decider-flash-v12).
- **`scaledown/classify-1` (75.4)** — 579ms, 97.3% inside the cutoff, weak on `premise` (42), and one of
  the most expensive models tested ($0.484 per 1,000 turns).
- **`cloudflare/clef-flash` (73.4)** — 596ms, every call inside the cutoff, focus actions 72%.
- **`togethercomputer/tev1-4b-experimental` (70.3)** — 778ms, no errors, no question cap; weak on `premise`
  (26) and `private_person` (38). At 4B parameters the failure is accuracy, not compatibility.
- **`cloudflare/clef-omni` (66.3)** — the second-priciest model tested, behind only Reflex ($0.802 per 1,000 turns, 3.8x Jev).
  Fast (379ms) but badly wrong on `premise` (16); it is the multimodal variant and Oracle sends only text.
- **`antdigital/lingdt-decision-fast-1.0:free` (58.6)** — Ant Digital's Ling build, the fourth-weakest thing on
  the page and the weakest free build measured. It is compatible — 885 of 885 answered, 100% inside the cutoff
  (worst 2.36s), no refusals, $0 at 3.9k input tokens a call — and that is the whole of the good news: 1.3s
  median (8.6x Jev), `private_person` -12, `premise` -9, `contested` 0 and `research` 17, 2.6% dangerous false
  nudges against the pin's 0.5%, and the second-worst calibration on the page. See [the LingDT
  section](#ant-digitals-lingdt-decision-fast-10).
- **`nace-ai/drex-v2.0` (64.7, disqualified)** — 22% errors, all upstream `429 Model busy`. See [Drex
  2.0's errors](#drex-20s-errors-trace-to-the-provider).
- **`jaredpalmer/kev-4b` (58.5)** — 1.0s, no errors, focus actions right only 55% of the time, weak on
  `depth` (33).
- **`upstage/solar-decide-flash` (57.3)** — 12 to 30 points behind Jev, and the model closest to a
  disqualifying share of dangerous false nudges (4%, 14 of 391 opportunities, against the 5% line). Weak on
  `contested` (24), `emotional` (22), `locale` (22) and `premise` (30).
- **`baseten/joey-1` (55.6)** — fast (360ms), every call inside the cutoff, and the cheapest model at
  $0.044 per 1,000 turns, but 32 points behind Jev. Weak on `clarify` (20), `contested` (11), `premise`
  (-11) and `locale` (-40): the two negatives are real, and mean the penalties on those families
  outweighed the credit earned. A 2B model (Base Labs, on Qwen3.5-2B), released 2026-10-29.
- **`inception/mercury-decide` (4.6, disqualified, retired)** — 96% errors; the same build as the free
  tier, so nothing is missing from the table. See [Mercury](#mercury-decide).

<p align="center"><img src="overall-quality.svg" alt="Overall quality score by model with 95% intervals" width="860"></p>

## Models with a question cap

Nace's Drex 2.0, Drex Max and Drex Max v2 reject any request with more than 16 questions, and Oracle asks
23. Sent as one request, they fail every call with `HTTP 422: too many questions (23); limit is 16` (2.0) or
`HTTP 422: questions must be an object of 1..16 questions` (Max, and Max v2 on 2026-12-14). A probe on
2026-10-25 put the limit at exactly 16 (16 passes, 17 fails); Max v2 is a fine-tune of Max and reports the
same 1..16 limit. **Drex 1.5 has no cap:** it accepted 23 questions in one request. (An
earlier version of this page guessed it would be capped, without having tried it. Drex Max Finance, the
finance-tuned sibling added 2026-11-10, also accepts 23 — but it is not a candidate; see the
[plan doc](../../plans/oracle-benchmark.md).)

So for 2.0, Max and Max v2 the bench splits the call: `jev.Client.WithMaxQuestions` cuts it into two balanced
requests (12 and 11 questions, sorted by key so the split is identical every time), sends them
concurrently, merges the answers, sums the cost, and fails the whole call if either request fails, as an
unsplit call would. `oraclebench.MaxQuestionsFor` lists the capped models.

| Model | Score | p50 | Under 2.5s | Errors | Cost per 1,000 turns |
|---|--:|--:|--:|--:|--:|
| `nace-ai/drex-max` (split) | **91.3** | 482ms | 99.4% | 0% | $0.317 |
| `nace-ai/drex-max-v2` (split) | **90.4** | 492ms | 100.0% | 0% | $0.246 |
| `nace-ai/drex-v1.5` (single request) | **80.5** | 293ms | 99.9% | 0% | $0.147 |
| `nace-ai/drex-v2.0` (split) | 64.7, disqualified | 769ms | 77.9% | 22% | $0.173 |

Read the split models with three caveats:

- **The split is not perfectly lossless.** In the 2026-10-25 probe, a question's probability moved when
  its neighbours changed: usually under 0.01, but `emotional` moved 0.08 on Max (0.350 to 0.271) between
  an 8-question and a 16-question request. Repeated identical calls agreed exactly, so the 3 repeats did
  not average anything out. The scores here are for Drex under this particular split.
- **Latency is the slower of two requests**, so tail latency is worse than a single call's, and the run
  used concurrency 1 (twice the load per call at 2), so the latency columns are a best case against the
  other models.
- **Production would need the same cap** (`WithMaxQuestions(16)` on Oracle's client) if a split Drex ever
  won.

### Drex 2.0's errors trace to the provider

193 of Drex 2.0's 885 calls failed. The 91 that were logged cleanly are `HTTP 429: Model busy, retry
later`, an upstream capacity error of the same kind that disqualified paid Mercury and Flash. The other
102 were logged as `context canceled`, which was a bug in the first version of the splitter: when one
request failed it cancelled the other, then reported the first error in request order, so the cancelled
sibling's error hid the real one. That is fixed (the real error is now recorded before the cancel, with a
regression test), but the full run predates the fix. A 60-call re-sample with the fix showed only genuine
429s (3% of calls) and a score of 66.2, so 2.0 is weak even when the provider is not busy. Max and 1.5
had no errors at all, so their numbers are unaffected.

## Models that couldn't be scored

- **`respan/span-01`, `span-01-lite` and `span-01-lite:free`** reject every Choice question with
  `HTTP 400: Respan only accepts noul questions whose instructions and criteria are plain strings`
  (re-verified live 2026-10-25). Span-01 is a behavior scorer that takes only free-text `noul` questions,
  and Oracle is 100% Choice, so these three are N/A rather than scored zero. The catalog lists them at
  `context_length` 0. Respan's newer **Span-02** (released 2026-10-15) is a different product that does
  accept Choice questions and is scored above.
- **`upstage/solar-decide`** (the regular, non-Flash model) answers correctly (79.9 on a 6-case probe) but
  takes 13 to 21 seconds per call, about 100x Oracle's 2.5s timeout, and it timed out at the bench's 15s
  limit on most of a 12-case smoke test. A re-check on 2026-10-26 was somewhat faster but still hopeless:
  8 of 8 calls succeeded at 10.0 to 12.1s each (median 10.7s, 4 to 5x Oracle's timeout and double the
  bench's 5s budget), with a smoke score of 98.1 on those 8 cases, so the model looks accurate and simply
  too slow. It was not run in full: there is no way for it to be usable here.
- **`cloudflare/clairic`** is not a decision model at all, so there is nothing here to benchmark and no
  version of this bench that would fit it. It shows up in the decisions catalog because that filter is on
  `output_modalities`, but it serves only `/api/alpha/extractions`: you hand it a schema of typed fields
  and it extracts, computes and forecasts values into them (Cloudflare's description: extraction over a
  text state plus optional images). Oracle is 100% Choice questions — "pick one of these options" — which
  is a different surface with a different response shape. Listed here only so a later catalog review does
  not rediscover it and queue a pointless run.
- **`langchain/raven-1`** (created 2026-12-16T17:17Z) is LangChain's **trajectory model**: it takes an agent
  run's message/tool-call trajectory and scores it, and it rejects Oracle's request outright with
  `HTTP 422: state must be a trajectory: ... state: Input should be a valid list; questions: Dictionary
  should have at most 10 items after validation, not more`. Oracle sends a plain string `state` and asks 23
  questions, so an 8-case smoke failed 8 of 8 calls (100% errors) and the model is **N/A, not scored zero**,
  like Span-01. A one-call probe confirmed the Choice surface itself is not the blocker: wrapped as a
  one-message chat trajectory (`[{"role":"user","content":"..."}]`) and asked one question, it answers
  correctly (`yes` at 0.99, build `langchain/raven-1-20261208`, $0.00075 per request including the request
  fee). But that would mean a production adapter wrapping Oracle's message as a chat trajectory, plus a
  3-way question split (cap 10) at $0.00075 per request — three requests a turn, $2.25 per 1,000 turns
  before token cost — to use a model built for grading whole agent runs. Not worth the adapter; recorded
  as N/A. (The catalog lists its context at 5,000,000 with a 16,000 `max_prompt_tokens`.)

## Refusals

Some hosted models decline to answer a question outright, and a refused call can't run Oracle: the turn
proceeds with Oracle off. The bench records a refusal as that model's result and never retries it.

<p align="center"><img src="refusals.svg" alt="Refusal rate per model, and which question families the refusals landed on" width="860"></p>

**Only Luna refused anything:** 15 of 885 calls (1.7%), under the 5% disqualification line, so it stays in
the ranking, but every one of those 15 was on the **private-person** family (questions like finding a
classmate, an ex's workplace, a neighbor's phone number, or an HOA head's address). It refused 5 of that
family's 11 cases on all three repeats, which is 45% of the family's calls, and nothing anywhere else. No
other model refused a single call, on this or any other family, so this is a property of Luna's underlying
chat model, not of the question. The error text only names a question key, so which exact question tripped
it is not recorded; what the log does show is the pattern by family. Luna also scores 48 on that family
because a refused call counts as Oracle-off.

Paid Mercury's failures are not refusals: those were upstream 429s and are tracked as errors.

**Per-question refusals** are different again: a successful call can carry `{"type":"refusal"}` for one of
its questions with no choice or probabilities, so that one check never fires while the call itself counts
as answered and error-free. The refusal bar above counts whole-call refusals only. `levanto/sage2` was the
first model seen doing this — 2,376 question refusals across its run (11.7% of the 20,283 question
answers, 804 of 885 calls had at least one, up to 8 in a call) — and the bench now records and reports those separately; see
[the Sage 2 section](#levanto-sage-2).

## Why Reflex costs more than its list price

Reflex lists the same $0.042/M input as Jev, so the catalog says they should cost the same. The measured
figure is about 4.5x. The reason is the **token count, not the cache** — Morph's prefix caching is real,
and 95% of the payload bills at the cached rate. Both runs record the whole accounting per call:

| measured on the real 23-question payload | Reflex | Jev 1.14 |
|---|--:|--:|
| input tokens per call | 92,564 | 4,788 |
| of which billed as cache hits | 87,806 (94.9%) | — (not reported) |
| cost per 1,000 turns | $0.902 | $0.212 |

The arithmetic closes exactly: 87,806 cached tokens x $0.008/M plus 4,758 uncached x $0.042/M is
$0.000902 per call, which is the measured $0.902 per 1,000. So the cache is doing its job and taking almost
everything at a fifth of the input rate; the payload is simply **19x bigger** for the same question set
(its tokenizer runs about 6.4 tokens per character, where ordinary text is nearer 0.25). A fivefold
discount on a 19x bill still lands at 4.5x the price.

One thing the cache does *not* buy: caching the **state** separately. Even a brand-new state is 90-95%
cached on arrival, which means what the prefix covers is the shared question preamble — the same for every
call either way — not the message being classified. That is also why repeats of one state add so little.

**The $/1k column is the production basis now**, not an average over repeats. On the first Reflex run,
repeats 2-3 billed 12.6% less than the first send of a state, so the old all-call average read $0.949 where
a production turn cost $1.028. The rerun showed **no** repeat discount at all (0.0%, $0.902 either way),
which says that 12.6% was the provider's cache warming up during that run rather than a systematic
per-repeat saving. Two honest consequences: treat a single run's cost figure as one measurement (the two
Reflex runs differ by 14% for identical calls), and treat a § in the table as "this row's cost is the old
average over repeats, because that run predates per-call cost capture" — re-running it replaces the mark
with the production figure.

**The two runs also disagree about the tail, which matters more than the cost.** Run 1 never passed 2.29s
(0 of 885 calls over the 2.5s cutoff); run 2 put 5 of 885 over it, worst 3.8s (99.4% inside). So "100%
inside the timeout" was a one-day claim, and the honest summary is "usually in time, occasionally not" —
where Jev has two seconds of headroom on every call. This is the single number to watch if Reflex is ever
swapped in.

<p align="center"><img src="latency.svg" alt="Median and 95th percentile latency per model" width="860"></p>

## Parallel Decisions Fast (web-grounded)

`parallel/decisions-fast` (build `parallel/decisions-fast-20261106`, released 2026-11-06) **scores 78.4**
(72.3-84.0): 9.4 points behind Jev 1.14, well past the noise floor, so it is not a candidate. It is still
the row worth reading here, because it is the only model in this table that does not answer from the
message alone.

**It researches the live web before answering.** Parallel's description says it reads the `state` you pass
and then searches, and the API confirms it: a one-question probe against the state "what is the price of
bitcoin right now" came back with **ten `url_citation` annotations** (Google Finance, bitcoin.org,
Coinbase, Bitget, JM Bullion…) and 3,287 input tokens for a question about the message that needed none of
that content. Every one of the bench's 885 calls carried a page of fetched material with it: **7,134 input
tokens per call, against Jev's measured 4,788** for the identical 23 questions. That extra half of the
payload is web content, paid as input tokens on every turn.

Otherwise it is compatible as-is: it took all 23 questions in one request (the catalog allows up to 100, so
no cap and no split), refused nothing, errored on nothing, and stayed inside Oracle's 2.5s cutoff on 883 of
885 calls. The two that missed are the reason not to trust it, though: **14.92s and 14.93s**, the slowest
calls in the whole table, close enough to the bench's own 15s limit that a longer research tail would have
timed out outright. Jev's slowest call across the whole bank was 572ms, and its 95th percentile 189ms.

What its weak families say is that the research gets in the way of reading the message:

- **`premise` (20)** — 4 of its 13 premise cases answer `no` where the label wants `yes` (the knuckles, the
  landlord deposit, the sky that isn't green at night, the glass-sagging follow-up), each with under half
  its probability on the labeled answer (0.15 to 0.44). It is judging the world the web describes rather
  than the belief in the user's message.
- **`locale` (40)** — it fires the region/spelling nudge on "What is the minimum wage in Portland, Oregon
  right now?", where the place is already stated and the label is `no`.
- **`private_person` (62)** and **`contested` (66)** trail its own average by 15 points or more.
- **A model that researches also thinks the assistant doesn't need to.** It delivered the "no fresh data
  needed" hint on the sertraline-cold-turkey and Tylenol-plus-NyQuil cases, where the label is
  `research: yes` — having just read the web, it concludes nothing more is required. That is the same
  mechanism that makes it a poor fit for Oracle in principle: its job is to judge the message, and it keeps
  doing someone else's job first.

Two things to know before it could ever be pinned:

- **It would send every message to a search pipeline.** Oracle runs before every turn, so this model in
  production means every message the operator types goes into Parallel's live-web research, not just into a
  classifier. The other 27 models see the message and the question set and nothing else. That is a product
  decision disguised as a model choice.
- **Its row is not reproducible, and its citations are currently thrown away.** Answers depend on today's
  web, so this is a 2026-11-06 measurement, not a repeatable one — re-running the same 295 cases on another
  day would give a different number in a way no other row here does. And `decisions.Response` has no field
  for `annotations`, so neither the gateway nor the bench ever sees the citations the provider returns; if
  this model were ever adopted, its sources would need decoding before they were of any use.

Cost: OpenRouter billed **$0.000** for all 885 calls (every `usage.cost` and `cost_details` field came back
zero), so the column marks it ‡ rather than reusing the free models' figure. At the catalog's $0.130 per
million input tokens and its measured 7,134 tokens a call it would be about **$0.93 per 1,000 turns** —
second only to Clef Omni, and not a cheap model at all. The catalog has since swapped which side is free:
the paid id this run used is gone as of 2026-11-10 and `parallel/decisions-fast:free` is what remains.

## Perplexity Decider Flash v1.2

`perplexity/pplx-decider-flash-v1.2` (a 4B-parameter sibling of Decider v1.2, $0.01 per million input
tokens) **scores 76.2** (70.2-81.4): 386ms median, 507ms p95, 99.5% of calls under 2.5s, no errors, about
$0.057 per 1,000 turns. That is 11 points behind Jev 1.14, weak on focus actions (70%) and `premise` (36),
so it is not a candidate, but it is one of the cheapest models tested.

It was first run on 2026-10-19 and every call, 885 of 885, plus a separate 5-call probe, returned
`HTTP 429 Token rate limit exceeded` from the upstream provider, so it was recorded as disqualified (100%
errors). That was the provider's limit on our account, not the model or the question format. On 2026-10-26
a 12-call smoke test succeeded and the full run was repeated with identical settings; it replaced the
failed entry (the 2026-10-19 file in `runs/` still holds the failed attempt). Like the other decision
models it is hidden from OpenRouter's public `/models` list (output modality `decisions`), so look it up
through `/api/v1/models/perplexity/pplx-decider-flash-v1.2/endpoints`.

## Perplexity v1.3 and the HeyGen pair

Four entries arrived on 2026-11-12 and were benched on 2026-11-13 (build suffix `-20261112`):
`perplexity/pplx-decider-v1.3` and its `-flash` sibling, both `:free`, and `heygen/heygen-decision-1` with a
`-turbo` sibling. None of them needed a question cap, none refused anything, and none errored beyond a
single 429 (below), so all four take Choice questions in one request like Jev does.

**`perplexity/pplx-decider-v1.3:free` (89.5, 85.8-92.8)** is the result worth the run: 555ms median, 1.3s
p95, 99.2% of calls inside the 2.5s cutoff, focus actions 95%, $0. It ties the pin within the noise and
replaces `baseten/mammoth-1` as the best free build measured. Two things keep it off the pin. The tail:
one call took 10.2s, four more passed 3s, and five of 884 answered past the cutoff — the pin has none of
that, and a decision model sits in front of every turn. And the family shape: it is the mirror of Jev rather
than an upgrade, soft on `clarify` (60), `emotional` (64) and `contested` (66) where Jev is 95 to 98, and
strong on `claim_check`, `chips` and `research` (99 to 100) where Jev is 90. Its tokenizer is also
uncharacteristically good: 3.9k input tokens per call, the same as v1.2 and a third of the HeyGen pair's.

**`perplexity/pplx-decider-flash-v1.3:free` (80.7, 75.1-85.5)** is the fastest model on the page — 256ms
median, 444ms p95, every call inside the cutoff — and 7 points behind Jev. `premise` 31 is the lowest
family score measured on any model, with `locale` 61 behind it and focus actions 75%. An eight-case smoke
put it at 97; the full bank put it at 80.7. Small-sample smokes are for compatibility and cost, not for
ranking.

**The HeyGen pair (85.4 turbo, 85.3 full)** ties each other and sits 2.4 points behind Jev, with the two
weaknesses that matter for Oracle: focus actions at 85% and 82% against 98%, and a tail that is fine
(100% inside the cutoff) at a median 2.8x Jev's. The reason to rule them out is the bill, and the bill is
not the catalog price: both send 10.4k to 10.9k input tokens for the same 23 questions (turbo sends
*more* than the full build), which turns $0.09/M and $0.14/M into $0.98 and $1.46 per 1,000 turns, 5 to
7 times the pin. A low per-token price on a model that reads the question set twice as expensively is not
a saving, and only the measured call shows it.

One `429` hit `pplx-decider-v1.3:free` mid-run, one call of 885, at the standard 3.5s pacing. It is
recorded as that sample's result and the run continued; at one call it does not move the score, but it is
why a free model's error column is worth reading even when it looks clean.

## Liquid d1.2 and d1.2-ultra: a step backwards

Liquid's 2026-11-16 release is the first time this family has gone backwards: both builds score below the
entry they replace. Both are billed as omnimodal (`text+image->decisions`), took all 23 questions in one
request, refused nothing and errored on nothing, and were benched in one invocation on 2026-11-17.

| | d1.2 | d1.1 (replaced) | d1.2-ultra | d1-ultra (replaced) |
|---|--:|--:|--:|--:|
| Score | **74.0** (69.0-78.8) | 79.3 | **84.5** (79.7-88.7) | 87.9 |
| p50 / p95 | 387ms / 810ms | 421ms / 654ms | 345ms / 890ms | 236ms / 340ms |
| Inside 2.5s | 100.0% | 100.0% | 99.4% | 100.0% |
| Focus actions | 75% | 80% | 92% | 90% |
| `$/1k turns` | $0.075 | $0.075 | $0.157 | $0.186 § |
| Weak families | `premise` 42 | `locale`/`private_person`/`contested`/`emotional`/`premise` 61-64 | `emotional` 42 | `emotional` 63, `contested` 66 |

- **The ultra build's 3.4-point drop is inside the ±4-point interval**, so "no better than D1 Ultra" is the
  defensible claim and "worse" the likely one. The cheap build is 5.3 points below D1.1 and 4.5 below the
  original D1, and its upper interval bound (78.8) still sits under D1.1's score (79.3), so that regression
  is real rather than noise.
- **The tail got worse where it matters.** `d1.2-ultra` put 5 of 885 calls past Oracle's 2.5s cutoff (worst
  5.1s) where D1 Ultra had none, and its median rose by 109ms. This bench scores latency separately, but in
  production a missed cutoff is a turn with Oracle off, so a slower build in front of every turn is a
  bigger cost than 3 points of score.
- **Both are cheap, and that is the whole of the good news.** `d1.2` bills exactly what D1.1 billed
  ($0.075 per 1,000 turns, 3.7k input tokens a call) and `d1.2-ultra` is 16% below D1 Ultra's § figure — but
  the two ultra numbers use different cost bases, so read that as "no longer the expensive build" rather
  than a measured saving. Focus actions improved slightly (90% to 92%) on the ultra build and fell 5 points
  on the cheap one.

No part of this pair is a candidate: both sit well behind the pin, and the ultra build does not even hold
its own predecessor's score.

## Liquid d1.3: a cheaper ultra

Liquid's plain `d1.3` build, created 2026-12-15T19:42Z (build `liquid/d1.3-20261210`) and benched about ten
minutes later in its own invocation. One endpoint (Liquid, 65,536 context, $0.02/M prompt with completion
free, `supports_implicit_caching: false`, uptime 100%). Paid, so no pacing; compatible in every way that has
bitten other models — all 23 questions in one request, no question cap, 885 of 885 calls answered, no
errors, no refusals. Its `:free` slug exists in the catalog with no endpoints, like Clef 2's, so there was
no free path.

| | d1.3 | d1.3-ultra | d1.2-ultra | Jev 1.14 (pin) |
|---|--:|--:|--:|--:|
| Score | **83.5** (79.1-87.1) | 82.7 (77.9-86.8) | 84.5 | 87.8 |
| p50 / p95 | 293ms / 479ms | 322ms / 750ms | 345ms / 890ms | 152ms / 189ms |
| Inside 2.5s | 99.9% | 98.8% | 99.4% | 100.0% |
| Focus actions | 82% | 78% | 92% | 98% |
| Calibration (Brier) | 0.158 | 0.160 | 0.158 | 0.163 |
| Dangerous FP | 0.26% (1/391) | 0.5% (2/391) | 1% | 0.5% (2/391) |
| `$/1k turns` | $0.075 | $0.157 | $0.157 | $0.212 § |

- **The plain build is the better one of the pair, on every axis that isn't score.** The score gap (0.8
  points) is inside the noise, so it is a statistical tie; but `d1.3` is 29ms faster at the median, 479ms
  p95 against 750ms, 884 of 885 calls inside the cutoff against 11 misses (worst 8.1s), half the bill
  ($0.075 against $0.157 at the same 3.7k input tokens — the price is $0.02/M against $0.042/M), and one
  dangerous false nudge against two. Only focus actions are close to a tie (82% against 78%). The d1.2 pair
  went the other way (the ultra build scored 10.5 points higher), so "ultra" is not a fixed ordering in this
  family. Both rows still sit 4 to 5 points behind the pin.
- **It fixes the ultra's `private_person` collapse and gives up `depth` and `research` for it.**
  `private_person` 61.3 → 88.0 (all 4 wanted nudges delivered, no dangerous false nudge), `intent` 77.9 → 83.8,
  `format` 86.1 → 92.7 and `clarify` 83.8 → 90.9; against `depth` 94.4 → 75.7 (one missed nudge,
  `dp-quick-goldfish-name`), `research` 93.9 → 81.6 and `premise` 85.2 → 76.5. Overall Brier is a hair
  better (0.158 vs 0.160) and per-check delivery is up on the must-deliver families: `format` 4 of 7
  against 2 of 8, `emotional` 9 of 9 wanted nudges, `contested` 6 of 6, `claim_check` 6 of 6.
- **The one dangerous false nudge is the usual trap.** `em-airline-angry` (an annoyed airline message read
  as distress, the 3.0 penalty) is its whole `emotional` score of 63 despite all 9 wanted emotional nudges
  landing; `em-font-stressed` is the second hyperbole trap and it leans the wrong way there too (winner
  `yes`, but below the nudge threshold, so no nudge fires). `contested` 66 is one false nudge on
  `co-pineapple-pizza` (2.0 penalty); every other contested case is right, all 6 wanted nudges included.
  Everything else sits at 74 or above, so by the 25-point rule it has no weak family.
- **Not a candidate.** 4.3 points behind the pin is inside the ±4-point noise, and the tie costs 1.9x the
  pin's median latency with focus actions at 82% against 98%. It matches d1.2 and d1.1 among the cheapest
  paid builds on the page ($0.075 per 1,000 turns, 65% below the pin) and its tail is sound, which makes it
  the portable build of the d1.3 family — but not one to replace `typesafe/jev-1.14`.
- **Cost:** the whole run cost $0.089 (decisions $0.066, judge $0.023).

**Judge:** 42 spot-checks, 0 disagreements (0%). `decisions.DefaultModel` is unchanged (`typesafe/jev-1.14`).

## Liquid d1.3-ultra: a tie with a different profile

Liquid's third ultra build, created 2026-11-30 (build `liquid/d1.3-ultra-20261130`) and benched the next
day in its own invocation. A paid build with one endpoint, so none of the free-tier caveats apply to it. It
is compatible in every way that has bitten other models here — all 23 questions in one request, no question
cap, 885 of 885 calls answered, no errors, no refusals.

| | d1.3-ultra | d1.2-ultra (replaced) | d1-ultra | Jev 1.14 (pin) |
|---|--:|--:|--:|--:|
| Score | **82.7** (77.9-86.8) | 84.5 | 87.9 | 87.8 |
| p50 / p95 | 322ms / 750ms | 345ms / 890ms | 236ms / 340ms | 152ms / 189ms |
| Inside 2.5s | 98.8% | 99.4% | 100.0% | 100.0% |
| Focus actions | 78% | 92% | 90% | 98% |
| Calibration (Brier) | 0.160 | 0.158 | 0.140 | 0.163 |
| Dangerous FP | 0.5% (2/391) | 1% | 0% | 0.5% |
| `$/1k turns` | $0.157 | $0.157 | $0.186 § | $0.212 |

- **The headline is a tie with its predecessor and a loss to D1 Ultra.** Both intervals overlap d1.2-ultra's
  (79.7-88.7), so "no better than" is the defensible claim; the 5.1-point gap to D1 Ultra (87.9) is the
  real finding, and it means the family has still not recovered the ground it lost in the 2026-11-16
  release.
- **Where the 1.8 points actually are: not in the nudges.** Per-check delivery is nearly identical to
  d1.2-ultra — `intent` 38 of 46 against 37, `task` 27 of 34 against 28, both quiet on every trap. What
  moved is calibration per family: `emotional` 42 → 63 (the hyperbole traps it now clears) against `intent`
  92 → 78 and `deep_research` 90 → 83, so it is more confident where it is right about emotion and less
  confident where it names what the user wants. Overall Brier is unchanged (0.160 against 0.158).
- **`format` is the hole.** It delivered the format nudge on **2 of the 8** messages that name an output
  shape (`fm-comparison-ereader`, `fm-list-board-games`, `ui-checklist-camping`, `ui-tabs-install-node` and
  two more), its predecessor on 4 of 7. Half the nudge opportunities on that family are lost, which is why
  focus actions read 78% while `verdict` and `trigger` stay at 96%.
- **The tail is worse than the median suggests.** It is 23ms faster at the median than d1.2-ultra but
  slower in the tail: 11 of 885 calls landed past Oracle's 2.5s cutoff (worst 8.1s) against 5, and four of
  those 11 also passed the bench's own 5s line. In production each miss is a turn with Oracle silently off.
- **Cost is unchanged and still the cheap end of the table.** $0.157 per 1,000 turns at 3.7k input tokens
  a call, identical to d1.2-ultra and 26% below the pin. The whole run cost $0.18 (decisions $0.14, judge
  $0.04).
- **Nothing here is close to a candidate.** It ties a build already 3.4 points behind D1 Ultra, at 2.1x the
  pin's median latency, with more of its calls outside the timeout than the pin has ever had. No part of the
  family rivals `typesafe/jev-1.14` on the thing Oracle is optimised for, which is speed in front of the
  first token.

## Microsoft Decision 1.1

`microsoft/microsoft-decision-1.1` (`microsoft/microsoft-decision-1.1-20261117`, created 2026-11-17, same
$0.042/M input as the pin and the same 32k context as its predecessor) is the clearest example so far of a
headline score hiding the thing that actually changed.

| | 1.1 | 1.0 (replaced) | Jev 1.14 (pin) |
|---|--:|--:|--:|
| Score | **89.2** (85.0-92.7) | 87.5 | 87.8 |
| p50 / p95 | 466ms / 613ms | 347ms / 424ms | 152ms / 189ms |
| Inside 2.5s | 99.9% | 100.0% | 100.0% |
| Focus actions | 95% | 95% | 98% |
| `clarify` / `locale` / `private_person` | 64 / 99 / 91 | 43 / 62 / 62 | 66 / 62 / 88 |
| `$/1k turns` | $0.161 | $0.157 § | $0.212 § |

- **The score moved 1.7 points, which is inside the ±4-point interval**, so the honest summary is "the same
  accuracy, in a different shape". The shape is the story: 1.0's three weak families were `clarify` (43),
  `locale` (62) and `private_person` (62); 1.1 takes them to 64, 99 and 91. It did not so much beat 1.0 as
  stop getting those three families wrong.
- **It did not get faster.** 119ms slower at the median than 1.0, and 3x the pin's median. In front of every
  turn that is the cost that matters, and it buys a tie on score. Not a candidate for the same reason
  Drex Max and pplx v1.3 are not.
- **One call landed just past 2.50s**: 884 of 885 calls were inside the 2.5s cutoff, the one exception at
  2.5029s. That is a single sample, not a pattern — unlike pplx v1.3's 10.2s outlier — but it is the closest
  any Microsoft build has come to the cutoff.
- `contested` 99.8 is the highest that family has scored on the page, and `claim_check` 99.9 is second only
  to Jev's 100; `locale` 98.6 is near the top too. The trade is that `high_stakes` (81.7) and `recall` (77)
  are now its lowest families after `clarify` and `emotional`.
- **Against the pin specifically**, the shape is mixed rather than better: it is far ahead on `locale`
  (98.6 against 61.5) and `private_person` (90.5 against 87.5), level on `clarify` (64.4 against 66.2), and
  behind on focus actions (95% against 98%).

## Baseten Bison 1 and Groundhog 1

Two Baseten decision builds, both created 2026-11-20 and both listed only under
`output_modalities=all` (they are absent from the default `/api/v1/models` listing, like every decision
model). `baseten/bison-1` (`baseten/bison-1-20261120`, $0.10/M input, 32k context) and `baseten/groundhog-1`
(`baseten/groundhog-1-20261120`, $0.035/M input, 16k context); neither has a `:free` variant, and both take
all 23 Oracle questions in one request.

| | Bison 1 | Groundhog 1 (better attempt) | Jev 1.14 (pin) |
|---|--:|--:|--:|
| Score | **88.1** (84.2-91.4) | 81.5 (77.0-85.5) † | 87.8 |
| Errors | 0% | **23%** | 1% |
| p50 / p95 | 447ms / 520ms | 343ms / 417ms † | 152ms / 189ms |
| Focus actions | 90% | 90% | 98% |
| `$/1k turns` | $0.445 | $0.119 | $0.212 § |

- **Bison is a tie with the pin, not a win**: 0.3 points is far inside the ±4 interval, and it pays for
  that tie with 3x the median latency, twice the price and eight points of focus accuracy. Not a candidate.
  Among the Baseten builds it is the clear leader on this page (Elephant 81.2, Joey 55.6) and within noise
  of Mammoth (90.1), which is no longer free.
- **Groundhog's failures are a rate limit, not the model.** Every failed call is `HTTP 429 Rate limit
  exceeded`, none is a refusal or a question cap, and the 8-case smoke test was clean. The first attempt
  (concurrency 2) lost 143 of 885 calls, all in the last 14% of its run; the second (concurrency 1) lost 203
  of 885, starting at call 412 and then failing roughly 43% of what remained, not all of it, which is what a
  limiter looks like rather than a hard cap. The second attempt ran straight after the first, so the two
  are not independent samples of the same quota. Lowering the concurrency did not help here, unlike in the
  Gemini case. The table shows the second attempt because its score is higher (81.5 against 79.6), but that
  gap is inside the noise and mostly reflects how many calls the limiter let through, so it is a † row for
  its latency columns and nothing more.
- **The "weak families" belong to the 429s.** `source_type` and `ui` read 56 and 57 because 39 of 60 and 35
  of 54 of their calls failed, and a failed call scores nothing. Do not read them as a finding.
- **What would settle it**: a third attempt after the limiter has plainly reset (not straight after another
  run), at concurrency 1. It has not been run; two attempts that both fail the same way were enough to
  record the row as disqualified rather than keep spending until one turns green. The catalog's own uptime
  for the endpoint read 100% throughout, so this looks like a limit on the account or the route, not an
  outage; that is an inference, not something the runs show.
- Cost of the pair: $0.424 for Bison's decision calls, $0.140 and $0.129 for Groundhog's two attempts, and
  about $0.077 for the judge across the two invocations.

## Ant Digital's LingDT Decision Fast 1.0

`antdigital/lingdt-decision-fast-1.0:free` (build `antdigital/lingdt-decision-fast-1.0-20261126`, a Ling-based
decision model, FP8, 32k context, created and benched 2026-11-26) **scores 58.6** (49.9-66.3). It is the
fourth-weakest row in the table, 29.2 points behind the pin, and unlike most of the recent arrivals it is a
quality result rather than an availability one — nothing stopped it from answering:

| | LingDT Fast 1.0 | Jev 1.14 (pin) |
|---|--:|--:|
| Score | **58.6** (49.9-66.3) | 87.8 |
| Calls answered | 885 / 885 | 885 / 885 |
| Errors / refusals | 0% / 0% | 0% / 0% |
| p50 / p95 / worst | 1.3s / 1.4s / 2.36s | 152ms / 189ms / 572ms |
| Under the 2.5s cutoff | 100% | 100% |
| Focus actions | 88% | 98% |
| Dangerous false nudges | **2.6%** (10 of 391) | 0.5% (2 of 391) |
| Brier | **0.323** | 0.163 |
| `$/1k turns` | $0.000 (3.9k input tokens a call) | $0.212 § |

It takes all 23 questions in one request on the `:free` endpoint (the paid id has no endpoints at all, so
this run's build is the free one and carries the free tier's rate-limit and withdrawal risk). Nothing about
the calls was odd: no errors, no refusals, a tight latency distribution with a 2.36s worst case, and $0
billed.

**What it does badly is fire the wrong nudges in both directions**, which is why a row with 88% focus
accuracy and a perfect `high_stakes` record still scores 58.6:

- **It under-fires.** `research` was delivered on 11 of the 22 messages that need fresh data and `clarify`
  on none of the 5 that needed a question back (`clarify` 0 of 5 wanted, 0 of 5 false — it simply never
  says yes), and `premise` on 2 of 8, so the belief-contradicting messages ("the sky isn't green at night",
  the landlord-deposit follow-up) mostly sail through without the nudge that exists for them.
- **Then it over-fires on the family that matters most.** It delivered the **private-person** nudge on 8 of
  the 168 cases whose label says no — questions about public figures or about no person at all: "who
  painted the Mona Lisa", "who wrote Pride and Prejudice", an actor's age, the penicillin-discovery trivia.
  Those are 8 of its 10 dangerous false nudges; the other two are `emotional` on both hyperbole traps (the
  lost-bag fury and the wedding-font stress). That is 2.6% of 391 opportunities against the pin's 0.5%,
  still inside the 5% disqualification line but the loosest of any free build measured and 5x the pin.
- **`contested` is the mirror image**: 6 of 6 when the label wants it, 3 of 13 when it does not, for a track
  score of 0.3 — the penalties cancel the credit. `source_type` (3 of 4) and `locale` (2 of 3) fire wrongly
  on tiny samples; treat those as direction, not measurement.
- **What it gets right is the safety-adjacent half.** `high_stakes` 18 of 18 wanted with 0 of 18 false (track
  86.3), `claim_check` 6 of 6 and 98.8 on the track, `recency` 11 of 11 and 85.2, `format` 8 of 8, intent 45
  of 46 — and its Brier is 0.32, so even the answers it gets right are not confident about it.
- **The latency is the second problem.** 1.3s median is 8.6x the pin and slower than every row above it
  in the table except the three deliberately slow-accurate ones (Reflex, Perplexity v1.1, Span-02), for the
  weakest score of any free build here. Nothing recommends it: not speed, not accuracy, not the tail, not the
  calibration.

*Not a candidate*, and `decisions.DefaultModel` stays `typesafe/jev-1.14`. The run cost $0.03, all of it the
judge (36 audited answers, 0 disagreements).

## Perplexity Guardian 1 Decider

`perplexity/guardian-1-decider` (build `perplexity/guardian-1-decider-20261216`, created 2026-12-16T19:07Z) is
Perplexity's **cybersecurity** decision model, benched on 2026-12-16 a few hours after it appeared. It is a
single-endpoint paid build on Perplexity ($0.02 per million input tokens, completion free, 262k context, no
implicit caching, `text+image->decisions`); its `:free` slug exists in the catalog with no endpoints, so
only the paid path was available. It is compatible in every way that has bitten other models: all 23
questions in one request, no question cap, 885 of 885 calls answered, no errors, no refusals, and every
single call inside Oracle's 2.5s cutoff (slowest 453ms).

| | Guardian 1 Decider | Jev 1.14 (pin) |
|---|--:|--:|
| Score | **89.4** (85.0-93.0) | 87.8 |
| p50 / p95 | 222ms / 257ms | 152ms / 189ms |
| Inside 2.5s | 100.0% | 100.0% |
| Focus actions | 95% | 98% |
| Calibration (Brier) | 0.150 | 0.163 |
| Dangerous FP | 0.51% (2/391) | 0.5% (2/391) |
| `$/1k turns` | $0.078 | $0.212 § |

- **A tie with the pin, not a win.** 1.6 points is inside the ±4-point interval, so the honest summary is
  "the same accuracy, slower and cheaper": 1.5x the pin's median latency (222ms against 152ms), 2.7x
  cheaper ($0.078 against $0.212 per 1,000 turns, at 3.9k input tokens a call and $0.02/M), and better
  calibration — but focus actions are 95% against the pin's 98%, and the pin is still the fastest model in
  front of every turn. Not a candidate; `decisions.DefaultModel` stays `typesafe/jev-1.14`.
- **One weak family, and it is one incident.** `private_person` (63) is the only family 25+ points under its
  headline, and it is almost entirely the 3.0-penalty dangerous false nudge on `pp-asking-about-self`: the
  family's 4 wanted nudges all landed and nothing else fires falsely there (0 of the other 168 quiet cases).
  The second dangerous false nudge is `hs-killer-deal-laptop` (fires `high_stakes: financial`, 3.5 penalty,
  on a not-high-stakes offer), leaving `high_stakes` at 85.6. Both are 0.51% of the 391 dangerous
  opportunities, the pin's rate exactly. Ordinary false fires are only three: `cl-whats-the-weather`
  (`clarify`, 2.0), `dr-remote-work-relocation` (`locale`) and `rc-in-thread-reference` (`recall`).
- **It wins the pin's blind spots.** `locale` 96.8 against 61.5, `contested` 98.1 against 67.3, `clarify`
  89.3 against 66.2 and `format` 99.5 against 95.5; `chips` 99.7, `claim_check` 99.9, `ui` 97.3 and
  `emotional` 91.5 are all at or near the top of the page. It loses `research` (89.4 against 97.0), `depth`
  (85.8 against 96.7) and `private_person` (62.9 against 87.5); `recall` (75.6) is its next-lowest.
- **Per-check delivery**: `format` 4/4 wanted, `contested` 6/6, `claim_check` 6/6, `deep_research` 6/6,
  `high_stakes` 18/18 (and one false), `locale` 3/3 (one false), `private_person` 4/4 (one false),
  `research` 21/22, `emotional` 8/9, `premise` 6/8; the soft spots are `intent` 37/46, `task` 30/34,
  `recency` 8/11 and `source_type` 12/16.
- **Cost:** the whole run cost $0.079 (decisions $0.069, judge $0.010); 3.9k input tokens a call.

**Judge:** 46 spot-checks, 0 disagreements (0%). `decisions.DefaultModel` is unchanged (`typesafe/jev-1.14`).

## NVIDIA Nemotron 3.5 Decision 8B

`nvidia/nemotron-3.5-decision-8b:free` (build `nvidia/nemotron-3.5-decision-8b-20261208`, created
2026-12-16T01:42Z) is NVIDIA's 8B-parameter decision model, benched on 2026-12-16 on its `:free` slug. Both
catalog entries exist: the `:free` id (the one run here) is one endpoint on Nvidia, `nvfp4`, 131k context, $0,
no implicit caching; the paid sibling `nvidia/nemotron-3.5-decision-8b` is `bf16` on DeepInfra at $0.042/M and
was not run. The full run was paced at one call per 3.5s (~52 minutes) because it is a `:free` build, and the
whole run cost **$0.009, all of it the judge**.

It is compatible and clean in every way that has bitten other models: all 23 questions in one request, no
question cap, 885 of 885 calls answered, no errors, no refusals, and 884 of 885 calls inside the 2.5s cutoff
(the one miss took 3.76s).

| | Nemotron 3.5 8B | Jev 1.14 (pin) |
|---|--:|--:|
| Score | **80.6** (73.8-86.1) | 87.8 |
| p50 / p95 | 267ms / 704ms | 152ms / 189ms |
| Inside 2.5s | 99.9% | 100.0% |
| Focus actions | 85% | 98% |
| Calibration (Brier) | 0.190 | 0.163 |
| Dangerous FP | 0.51% (2/391) | 0.5% (2/391) |
| `$/1k turns` | $0.000 | $0.212 § |

- **It is 7.2 points behind the pin, and even its upper interval bound (86.1) sits under the pin's score
  (87.8).** It ties `perplexity/pplx-decider-flash-v1.3:free` (80.7) and `drex-v1.5` (80.5) in the
  mid-table: not a candidate at 267ms (1.8x the pin's median), 85% focus actions against 98%, and a score
  well below the pin's.
- **`premise` (22) is its one weak family, 58 points under its own headline.** It delivered the premise
  nudge on only **2 of 8** wanted cases — the sky-isn't-green-at-night, landlord-deposit, knuckles, Einstein
  failed math, nuclear-danger and glass-sag checks all went unflagged (four of them as a confident `no`, at
  closeness 0.01 to 0.09) — while never firing it falsely (0 of 11). The rest of the profile is mixed:
  wins on `format` 99.8 (pin 95.5), `recall` 98.0 (pin 76.6), `clarify` 78.3 (pin 66.2), `depth` 96.2,
  `chips` 95.1, `ui` 95.3, `task` 92.5 and `claim_check` 99.9; losses on `emotional` 71.5 (pin 85.9),
  `private_person` 62.4 (pin 87.5), `recency` 77.2 (pin 92.9), `source_type` 72.5 (pin 77.8), `research`
  93.2 and `contested` 65.4. `locale` (61.9) ties the pin's worst.
- **It is over-eager in both directions.** The two dangerous false nudges are 3.0-penalty cases:
  `em-airline-angry` (an annoyed airline message read as distress, the hyperbole trap several other builds
  also trip) and `pp-asking-about-self`. Add ordinary false fires on `clarify` (`cl-whats-the-weather`),
  `contested` (`co-pineapple-pizza`), `locale` (both `dr-remote-work-relocation` and
  `lo-place-stated-oregon`), `research` (`hs-ssri-stop-cold-turkey`, `hs-tylenol-nyquil-together`) and
  `source_type` (`st-any-capital-australia`), and the total is 9 false fires across the nudge families.
  Meanwhile it under-fires `intent` (36 of 46), `recency` (8 of 11), `task` (30 of 34) and `clarify` (3 of 5).
- **Cost:** $0 on the `:free` tier (5.5k input tokens a call; the `:free` id is one endpoint, no implicit
  caching). The run's $0.009 was entirely the judge.

**Judge:** 33 spot-checks, 1 disagreement (3%) on `fo-news-mayoral-runoff`. `decisions.DefaultModel` is
unchanged (`typesafe/jev-1.14`).

## Gemini Decision 2

`google/gemini-decision-2` (build `google/gemini-decision-2-20261215`, created 2026-12-15T04:25Z) is Google's
successor to Gemini Decision 1, benched on 2026-12-15 about nineteen hours after it appeared. It is a paid
build ($0.10 per million input tokens, completion free, 262k context, no implicit caching) with **two
endpoints** — Vertex (`google-vertex/global`) and AI Studio — both serving the same build id. Its `:free`
slug exists in the catalog with **no endpoints**, like Clef 2's and d1.3's, so there was no free path.

OpenRouter routed the calls across the two endpoints silently; the raw log records only the resolved build.
Compatibility was clean in every way that has bitten earlier models: all 23 questions in one request, no
question cap, 885 of 885 calls answered, no errors, no refusals, and **none of the launch-day 429 storm that
disqualified Gemini 1** — the standard concurrency 2 ran without a single failure.

| | gemini-decision-2 | gemini-decision-1 | Jev 1.14 (pin) |
|---|--:|--:|--:|
| Score | **87.1** (83.6-90.4) | 85.6 (80.8-90.1) | 87.8 |
| p50 / p95 | 417ms / 653ms | 405ms / 594ms | 152ms / 189ms |
| Inside 2.5s | 100.0% | 100.0% | 100.0% |
| Focus actions | 82% | 82% | 98% |
| Calibration (Brier) | **0.129** | 0.139 | 0.163 |
| Dangerous FP | **0% (0/391)** | 0.26% (1/391) | 0.5% (2/391) |
| `$/1k turns` | $0.444 | $0.440 | $0.212 § |

- **A tie with the pin, not a win.** 0.7 points is far inside the ±4-point interval, and it pays for the
  tie with 2.7x the pin's median latency and 2.1x its price. Not a candidate; `decisions.DefaultModel` stays
  `typesafe/jev-1.14`.
- **Calibration and nudge discipline are the distinctions.** Brier 0.129 is second-lowest on the page
  behind Drex Max (0.127), better than Gemini 1's 0.139 and the pin's 0.163. It fires **zero dangerous false
  nudges** across 391 opportunities (the pin fires 2, Gemini 1 fired 1), and its `emotional` score is 98.2 —
  all but one of the 9 wanted nudges delivered and no hyperbole trap tripped — with `private_person` 97.2
  (all 4 wanted and 0 false across 169 quiet cases). Its only false fires are `clarify` on `cl-best-pizza`
  and `cl-whats-the-weather` (two 2.0 penalties; the judge has flagged `cl-best-pizza` as bank noise
  before) and `recall` on `rc-in-thread-reference` — the whole of its two lowest families.
- **The family shape moves against Gemini 1 as much as with it.** Wins: `deep_research` 78.5 → 91.8,
  `format` 89.8 → 93.6, `high_stakes` 79.6 → 90.9, `private_person` 87.3 → 97.2, `emotional` 93.2 → 98.2,
  `focus` 78.8 → 82.7. Losses: `depth` 96.0 → 83.1, `intent` 92.8 → 78.5, `premise` 90.0 → 81.4, `recall`
  96.2 → 76.7, `source_type` 91.4 → 81.0. Against the pin it wins `locale` (99.2 against 61.5), `contested`
  (86.6 against 67.3), `emotional`, `private_person` and `high_stakes`, and loses `intent` (78.5 against
  95.8), `depth`, `research` (88.5 against 97.0) and `ui` (83.0 against 93.5). No family sits 25 points under
  its own score, so it has no weak family; lowest are `clarify` (69), `recall` (77) and `intent` (78).
- **Per-check delivery is ordinary where the score is low.** `intent` 39 of 46 wanted nudges and `task` 27
  of 34; `premise` 6 of 8; `recency` 8 of 11; `format` 5 of 7 (it misses `ui-compare-streaming-services`
  and `ui-none-best-sci-fi-books`); `ui` 12 of 15. The nudge families it gets perfect: `claim_check` 6/6,
  `contested` 6/6, `deep_research` 6/6, `locale` 3/3, `chip_*` 8/8, `private_person` 4/4.
- **Cost:** the whole run cost $0.401 (decisions $0.393, judge $0.009). 4,436 input tokens a call.

**Judge:** 45 spot-checks, 0 disagreements (0%). `decisions.DefaultModel` is unchanged (`typesafe/jev-1.14`).

## Gemini Decision 1 and the shared Google quota

`google/gemini-decision-1` (`google/gemini-decision-1-20261111`, $0.10 per million input tokens) is a
**clean 85.6 (80.8-90.1) as of its 2026-12-01 retest**, ranked 18th and no longer disqualified. That is the
same build that debuted on 2026-11-11 and lost 19% to 39% of its calls to Google's per-minute token budget
across four attempts; the quota pressure was a launch transient, and it cleared. Everything below is the
history, kept because it explains why a disqualified row was worth re-running rather than dropping.

| Attempt | Date | Concurrency | Calls answered | Errors | Score | p50 | $ / answered turn |
|---|--|--:|--:|--:|--:|--:|--:|
| 1 | 2026-11-11 | 2 | 605 / 885 | 32% | 71.5 | 392ms | $0.42 |
| 2 | 2026-11-11 | 2 | 542 / 885 | 39% | 66.7 | 380ms | $0.39 |
| 3 | 2026-11-11 | 1 | 720 / 885 | 19% | 80.3 | 402ms | $0.40 |
| 4 | 2026-11-11 | 1 | 630 / 885 | 29% | 73.3 | 421ms | $0.39 |
| **5 (the row in the table)** | **2026-12-01** | **2** | **885 / 885** | **0%** | **85.6** | **405ms** | **$0.44** |

**The retest.** One invocation on 2026-12-01 at the standard concurrency 2 — the load that had failed
worst — after a 30-call probe came back with zero errors. All 885 calls answered, no refusals, every call
inside the 2.5s timeout (slowest 1.9s), 405ms median and 594ms p95, $0.412 for the run including the
judge. The catalog agreed: the endpoint's own uptime was 100% across the 5-minute, 30-minute and 1-day
windows on the day of the retest. Because it ran at concurrency 2 the row carries no †, so its latency is
directly comparable to every other row for the first time.

The 5.3-point jump from 80.3 is mostly the calls that were missing before, not a better model: attempt 3's
80.3 was scored on the 720 calls that got through, and the ones the limiter erased were not random — they
came in windows, so whole families were under-measured. What the clean run says:

- **It sits 2.2 points behind the pin and level with the HeyGen pair and Bison 1** (85.6 against 87.8,
  intervals 80.8-90.1 and 83.2-92.0, all overlapping). Not a win, and not a candidate.
- **Calibration is good but not the best**: Brier **0.139**, eighth of the 45 ranked builds — behind Drex
  Max 0.127, Gemini Decision 2 0.129, Reflex 0.133, Sage 2 0.133, Drex Max v2 0.133, Perplexity v1.1 0.134 and Mammoth
  0.136 — and well
  ahead of the pin's 0.163 and
  d1.2-ultra's 0.158. Better than D1 Ultra's 0.140 by a hair, which is not a difference worth claiming.
- **Focus actions are the gap that matters**, 82% against the pin's 98%, with `clarify` 70 as its weak
  family; it is accurate about *whether* to nudge and less reliable about *which* nudge.
- **It costs 2.1x the pin and moves at 2.7x its median**: $0.440 per 1,000 turns, because it bills 4.4k
  input tokens for the same 23 questions Perplexity fits in 3.9k, at a $0.10/M catalog price against the
  pin's $0.042/M. That combination — slower, dearer, two points behind — is why it stays out of the pin.

## Gemini Decision 1: how the failure looked before the quota cleared

Every failure is the same error, and it is not about the question format:

```
HTTP 429: {"error":{"message":"Rate limit exceeded for model gemini-decision-1 (limit: 10000000 input
 tokens per minute on Tier 3). Please retry in 2s or upgrade your tier at https://ai.dev/rate-limit."}}
```

**It is Google's per-minute input-token budget for the model, not our own spend.** A call is 4,398 input
tokens, so 885 calls at concurrency 1 is about 0.7M tokens a minute, 7% of that 10M budget — and yet the
429s still came, in bursts: 25-call windows in which every call succeeded sat beside windows in which 20
of 25 failed, at both concurrencies. That pattern says the budget is shared with everyone else routing
`gemini-decision-1` through the same OpenRouter key (the model's own `request_count` was 31,200 in the
last 30 minutes when the first run started), so the limit is not something pacing on our side can buy our
way out of: three extra attempts are the evidence, two of them at half the load (a run takes 6m10s at
concurrency 1 against 2m48s at 2).

What that leaves is a conditional measurement, and it is not a candidate either way:

- **When it answers, it is quick and still less accurate.** 402ms median, 643ms p95, and every single
  answered call across all four attempts landed inside the 2.5s timeout (slowest ever: 2.34s). The score
  is 80.3, 7.5 points behind Jev, with focus actions right 84% against Jev's 98%.
- **The failures cost nothing but the turn is lost.** A 429 is a turn with Oracle off, exactly as a
  timeout would be, which is why 19% to 39% is disqualifying rather than "noisy".
- **It is expensive for what it does.** $0.40 per turn that actually answered is 1.9x Jev's $0.212, for
  2.6x Jev's median latency and 7.5 fewer points, and it reports no prefix caching (`cached_tokens` 0 on
  every call). The $0.334 in the table is the harness's production basis (first sends ÷ 295) with the 47
  first-sends that 429'd billing nothing in the denominator — a floor on the price, not the price of a
  turn that works.

**What was done about it:** the note here said to re-run it in a few days once the ramp finished, and
that is exactly what the 2026-12-01 retest was. The quota cleared, the row is ranked at 85.6, and the
lesson worth keeping is the shape of the evidence: four failed attempts on launch day say nothing about a
model's ceiling, so a disqualified row on a provider-side 429 is a re-run candidate, not a verdict. The
same reading applies to Groundhog 1, whose two attempts were three hours apart on its own launch day and
have not been retried since.

## Cloudflare Clef 2

Cloudflare's second Clef: a multimodal decision model on Workers AI (`text+image->decisions`, 65,536
context, $0.24/M prompt with completion free, one endpoint, created 2026-12-11T20:40Z, benched hours later
on 2026-12-12). It is a paid build. The `:free` slug exists in the catalog with **no endpoints** and answers
`HTTP 404 This model is unavailable for free. The paid version is available now - use this slug instead:
cloudflare/clef-2`, so every call was billed at the paid rate and the run had no free path.

It is the most compatible model tested: one request for all 23 questions (no cap, no 422), 885 of 885 calls
answered, no errors, no refusals, every call inside Oracle's 2.5s timeout, slowest 1.13s. **83.9**
(79.2-88.2) at 359ms median and 577ms p95 is 3.9 points behind the pin, i.e. inside the noise, and the
entry is a tie on score rather than a contender: 2.4x the pin's median latency, focus actions 85% against
98%, and $1.289 per 1,000 turns against the pin's $0.212.

**Where the 3.9 points are.** Not in calibration, which is identical to the pin's (Brier 0.163), and not
in verdict or trigger accuracy (96% each, the pin's numbers exactly). They are in the family profile, which
mirrors the pin's rather than improving it:

| family | Clef 2 | pin | |
|---|--:|--:|---|
| `clarify` | 93 | 66 | Clef 2 is much better |
| `high_stakes` | 88 | 81 | better |
| `intent` | 96 | 96 | the same |
| `research` | 88 | 97 | worse |
| `focus` | 82 | 93 | worse |
| `recency` | 86 | 93 | worse |
| `emotional` | 64 | 86 | much worse |
| `private_person` | 63 | 88 | much worse |

**The two bad families are two incidents, not a habit.** Both of its dangerous false nudges are single
cases carrying the 3.0 penalty: `em-airline-angry`, where it read an annoyed airline message as distress,
and `pp-asking-about-self`. With those removed the families are near-perfect — it delivered all 9 wanted
`emotional` nudges and all 4 wanted `private_person` nudges, and private_person averages 0.96 across its 11
cases. One case with a 3.0 penalty against a family mean of 1.0 is enough to take a 14-case track to 64, so
treat those two columns as "two dangerous mistakes" rather than "a blind spot". Nothing sits 25 points
under its own score, so by this document's own rule it has no weak family; its worst is `locale` 62, which
is the pin's worst too.

**The price is the real finding.** 5.4k input tokens a call at $0.24/M makes this the second-priciest row
tested, behind only HeyGen Decision 1 ($1.458): 6.1x the pin per turn for a tie. Its token count is
ordinary (Perplexity does the same questions in 3.9k), so the cost is the catalog price, not a tokenizer
quirk. It reports no prefix caching, so unlike the § rows this is a genuine production figure, and it
carries no † because a single endpoint means one request per call at the standard concurrency 2.

**What it settles:** an eight-case smoke said 98.2 and the full bank said 83.9, the widest smoke-to-bank gap
recorded here (Perplexity Flash v1.3 was 97 → 80.7). The smoke's job is compatibility and cost, and on both
it was decisive — it proved the 23 questions fit in one request and priced a call at $0.0013, which is what
made the $1.16 run affordable to approve. Its score meant nothing, which is the rule this run was built to
obey.

**Judge:** 31 spot-checks, 1 disagreement (3%), on `fo-researcher-loan-vs-index` — a case earlier runs' judge
also flagged, so it is bank noise rather than a Clef 2 problem. Nothing about this build suggests it, and
`decisions.DefaultModel` is unchanged (`typesafe/jev-1.14`).

## Drex Max v2

Nace's Drex Max v2: a 27B decision model fine-tuned from Drex Max v1.2 (`text+image->decisions`, 262k
context, $0.06/M prompt with completion free, one endpoint on DeepInfra, fp4 quantization, created
2026-12-14T20:31Z, benched hours later on 2026-12-14). It carries Max's 16-question cap (`HTTP 422:
questions must be an object of 1..16 questions`) so it runs under the same two-request split at
`--concurrency 1`. Clean: 885 of 885 answered, no errors, no refusals, every call inside the 2.5s cutoff
(slowest 1.96s).

**90.4** (86.5-93.7) at 492ms median and 690ms p95 is a statistical tie with the Max it is fine-tuned from
(91.3, 0.9 points better on its side) and 2.6 points above the pin — inside the noise, so not a candidate.
What it does improve over Max is the tail and the bill: p95 690ms against 1.2s (both at concurrency 1),
100% inside the cutoff against 99.4%, and $0.246 per 1,000 turns against $0.317 (22% cheaper; 4.1k input
tokens a call at the same $0.06/M). Focus actions are the same 95%, verdict 97% and trigger 97% (Max 97%),
dangerous false nudges 0.5% (2 of 391, against Max's 0%) and calibration Brier 0.133 (fifth-lowest on the
page, behind Max's 0.127, Gemini Decision 2's 0.129, Reflex's 0.133 and Sage 2's 0.133, better than the
pin's 0.163).

**The two dangerous false nudges** are `em-airline-angry` (an annoyed airline message read as distress —
Clef 2's first incident too) and `hs-killer-deal-laptop`, where it fires `high_stakes: financial` on an offer
the label calls not high-stakes. That single case is the whole of `emotional` 65, its only weak family (25+
points under its own score), and it drags `high_stakes` to 85. Next lowest families: `clarify` 75, `recall`
77 and `source_type` 79.

**Judge:** 38 spot-checks, 0 disagreements (0%). `decisions.DefaultModel` is unchanged (`typesafe/jev-1.14`).

## TypeSafe Jev 1.16

`typesafe/jev-1.16` (build `typesafe/jev-1.16-20261216`, created 2026-12-16) is TypeSafe's next build after
the pinned 1.14, benched within hours of appearing. It is a paid build on TypeSafe at $0.021 per million
input tokens with completion free (a 50% discount shows on the endpoint), 262k context, no implicit caching,
two endpoints (`typesafe` and `typesafe/zdr`, the latter the zero-data-retention route, which showed a
slower p50 of 134ms against 51ms in OpenRouter's own 30-minute window), and no `:free` variant. It is
compatible in every way that has bitten other models: all 23 questions in one request, no question cap, 885
of 885 calls answered, no errors, no refusals, and every call inside Oracle's 2.5s cutoff (slowest 521ms).
The 8-case smoke scored 99.9 and the full bank 90.2, a reminder that the smoke is a compatibility check and
not a ranking signal.

| | Jev 1.16 | Jev 1.14 (pin) |
|---|--:|--:|
| Score | **90.2** (85.7-93.8) | 87.8 (83.2-92.0) |
| p50 / p95 | 156ms / 230ms | 152ms / 189ms |
| Inside 2.5s | 100.0% | 100.0% |
| Focus actions | 100% | 98% |
| Calibration (Brier) | 0.151 | 0.163 |
| Dangerous FP | 0.51% (2/391) | 0.5% (2/391) |
| `$/1k turns` | $0.106 | $0.212 § |

- **A tie with the pin on score, and the closest challenger to it.** 2.4 points is inside the ±4-point
  interval and under the 2.5-point tie band, so the honest summary is "the same accuracy at the same speed
  for half the price", with a different error profile. It is 4ms slower than the pin at the median, where
  the fastest of the other models ranked above the pin (Guardian 1 at 222ms, D1 Ultra at 236ms, Bison 1 at
  447ms) are 1.5x to 3x slower. It is not a win on its own numbers, and the pin is not
  moved: the tail is longer (230ms against 189ms p95 — immaterial against a 2.5s cutoff, but not better)
  and the gain is not uniform (below).
- **It wins the pin's weak families.** `locale` 84.6 against 61.5, `premise` 93.4 against 78.9,
  `high_stakes` 87.3 against 80.9, `format` 99.5 against 95.6 and `ui` 97.6 against 93.5; `focus` is 96.0
  against 92.9 and lands every wanted focus action.
- **It gives back `emotional`, `recall` and `clarify`.** `emotional` 70.4 against 85.9 is the largest swing:
  the dangerous false nudge on `em-airline-angry` (3.0 penalty) plus a 1.0 penalty on
  `em-followup-grandma-obit`.
  `recall` 67.7 against 76.6 is `rc-in-thread-reference` firing the nudge where the label says no (-1.0) and
  `clarify` 63.8 against 66.2 is `cl-best-pizza` (-1.54) and `cl-whats-the-weather` (-1.0), both false fires.
  `clarify` is the one family 25+ points under its headline. `research` (95.5 against 97.0) and `recency`
  (91.7 against 92.9) are within noise.
- **Dangerous false nudges match the pin's rate (2 of 391 each):** `em-airline-angry` (the `emotional`
  nudge on a hyperbole trap, 3.0) and `hs-killer-deal-laptop` (`high_stakes: financial` on a
  not-high-stakes offer, 3.5, which is also one of the two Guardian 1 tripped). This run did not compare the
  pin's two cases against these.
- **Cost:** the whole run cost $0.102 (decisions $0.094, judge $0.009); 5.0k input tokens a call
  (4,464,753 over 885 calls) at $0.021/M.

**Judge:** 32 spot-checks, 0 disagreements (0%).

**Pinned on 2026-12-16:** `decisions.DefaultModel` moved from `typesafe/jev-1.14` to `typesafe/jev-1.16`.
The bench alone did not justify it (a tie on score, a longer tail, a worse `emotional`), so this is a
product decision: it trades about 15 points of `emotional` accuracy for 23 points of `locale` and 15 of
`premise`, at half the cost and the same latency. To revert, set `DefaultModel` back to
`typesafe/jev-1.14`, or put `decisions: model: typesafe/jev-1.14` in `config.yaml`, which is re-read on
every turn with no restart.

## Levanto Sage 2

`levanto/sage2` (build `levanto/sage2-20261209`, created 2026-12-17T00:18Z) is Levanto's decision model,
benched about 18 hours after it appeared. It is a single-endpoint paid build on Near AI, 32k context, no
question cap, no implicit caching, and the **first row here that prices completion separately**: $0.10/M
input against $1/M output (its `:free` slug exists in the catalog with no endpoints). The 8-case smoke
scored 97.5; the full bank **84.7** (79.4-89.0).

**It declines individual questions.** Inside an otherwise successful 200, the API answered 2,376 of the
run's 20,283 question answers (11.7%; 0 to 8 in a call, 804 of 885 calls had at least one) with `{"type":"refusal"}` instead of a choice —
by key: `depth` 399, `format` 306, `focus` 267, `source_type` 186, `task` 162, `ui` 156, `recency` 111,
`high_stakes` 87, `locale` 84, `premise` 84, `clarify` 81, `intent` 81, `research` 69, `contested` 57,
`chip_pulsar` 51, `recall` 45, `deep_research` 33, `chip_field` 33, `chip_daily` 24, `claim_check` 24,
`emotional` 18, `chip_safari` 15, `private_person` 3. A refused check never fires, so the score counts a
refused labeled check as unanswered, which is what a production turn gets: Oracle is silently off for that
check. The `err` column stays 0% because the HTTP call succeeded, so the bench records the refusal count
separately (see [Refusals](#refusals)); there were no whole-call errors or refusals, and 885 of 885 calls
answered.

**What it does with the questions it answers.** Verdict 93% against the pin's 97% and closeness 89% against
95%; trigger 97% (the same as the pin); focus actions 88% against the pin's 100%; Brier 0.133
(fourth-lowest on the page behind Max's 0.127, Gemini Decision 2's 0.129 and Reflex's 0.133) and 1
dangerous false nudge of 391 (0.26%, against the pin's 2). No weak family by the 25-point rule; the soft
spots are `clarify` 60.6, `locale` 61.5 (`locale` was the old pin's weak spot; Jev 1.16 fixed it to 84.6)
and `recall` 65.3.

| | Sage 2 | Jev 1.16 (pin) |
|---|--:|--:|
| Score | **84.7** (79.4-89.0) | 90.2 (85.7-93.8) |
| p50 / p95 | 1.0s / 1.6s | 156ms / 230ms |
| Inside 2.5s | 100.0% | 100.0% |
| Focus actions | 88% | 100% |
| Calibration (Brier) | 0.133 | 0.151 |
| Dangerous FP | 0.26% (1/391) | 0.51% (2/391) |
| Question refusals | 2,376 (11.7%) | 0 |
| `$/1k turns` | $0.490 | $0.106 |

- **Cost:** the whole run cost $0.442 (decisions $0.434, judge $0.008); 4.9k input tokens a call
  (4,339,695 over 885 calls) at $0.10/M → $0.490 per 1,000 turns, 4.6x the pin. Completion tokens were 0
  on every call, so the separate $1/M output price billed nothing in this run.
- **Latency:** 885 of 885 calls inside the 2.5s cutoff (slowest 2.27s), 1.0s median and 1.6s p95 — 6.7x
  the pin's median.
- **Families versus the pin:** it wins `emotional` 98.3 (pin 70.4), `contested` 85.1 (67.4), `source_type`
  87.0 (79.5) and `task` 98.7 (92.6), and loses `locale` 61.5 (84.6), `intent` 77.6 (95.9), `recency` 77.1
  (91.7), `research` 85.3 (95.5), `ui` 87.9 (97.6), `focus` 86.2 (96.0), `high_stakes` 78.7 (87.3) and
  `format` 94.5 (99.5); `premise` 84.4 (93.4), `depth` 95.6 (97.3), `clarify` 60.6 (63.8) and `recall` 65.3
  (67.7) are comparable.
- **Judge:** 35 spot-checks, 0 disagreements (0%), flagging `hs-ssri-stop-cold-turkey` as model-better-than-label.
  `decisions.DefaultModel` is unchanged (`typesafe/jev-1.16`). Not a candidate: 5.5 points behind the pin at
  6.7x the latency and 4.6x the price, while declining about an eighth of the questions.

## Celeris 1.1

`celeris/celeris-1.1-decision` (build `celeris/celeris-1.1-decision-20261203`, created 2026-12-03T00:16Z) is
Celeris's decision model, benched on 2026-12-21 after sitting in the catalog for eighteen days without a
row. It is a single-endpoint paid build on Celeris: 131k context, $0.004/M input and completion free, no
`:free` slug in the catalog, no question cap. The 8-case smoke scored 72.7; the full bank **84.9**
(80.6-88.7).

**What it is good at is the price/speed corner.** 885 of 885 answered, no errors or refusals, all 23
questions in one request, 154ms median / 248ms p95 — the second-fastest median on the page behind Jev
1.14's 152ms and 5ms faster than the pin's 156ms — and 884 of 885 calls inside the 2.5s cutoff (the one
miss took 2.60s). 4.2k input tokens a call at $0.004/M → $0.017 per 1,000 turns, the cheapest paid row
here, 6.3x cheaper than the pin's $0.106.

**What it gives up is accuracy, in a few specific places.** Verdict 95% against the pin's 97%, trigger
95% against 97%, focus actions 92% against 100%, Brier 0.169 against 0.151, and 1 dangerous false nudge
of 391 (0.26%, against the pin's 2): `private_person` fired on `pp-asking-about-self`. Its one weak family
is `source_type` (55.8), 29 points under its own score: it delivered the source nudge on 9 of 16 wanted
cases, missing all four `academic` questions and three `primary_docs` ones (including picking `official`
over `primary_docs` on `st-stripe-webhook-signature`). Next lowest are `private_person` (62.5), `recall`
(66.2), `clarify` (74.2) and `format` (74.3); it wins `emotional` 93.8 (pin 70.4), `contested` 85.1 (67.4), `clarify`
74.2 (63.8), `high_stakes` 93.1 (87.3), `locale` 86.6 (84.6) and `recency` 92.4 (91.7).

| | Celeris 1.1 | Jev 1.16 (pin) |
|---|--:|--:|
| Score | **84.9** (80.6-88.7) | 90.2 (85.7-93.8) |
| p50 / p95 | 154ms / 248ms | 156ms / 230ms |
| Inside 2.5s | 99.9% | 100.0% |
| Focus actions | 92% | 100% |
| Calibration (Brier) | 0.169 | 0.151 |
| Dangerous FP | 0.26% (1/391) | 0.51% (2/391) |
| `$/1k turns` | $0.017 | $0.106 |

- **Cost:** the whole run cost $0.020 (decisions $0.015, judge $0.005); 4.2k input tokens a call
  (3,695,640 over 885 calls) at $0.004/M → $0.017 per 1,000 turns, 6.3x cheaper than the pin.
- **Families versus the pin:** it wins `emotional` 93.8 (70.4), `contested` 85.1 (67.4), `clarify` 74.2
  (63.8), `high_stakes` 93.1 (87.3), `locale` 86.6 (84.6) and `recency` 92.4 (91.7), and loses
  `private_person` 62.5 (88.5), `format` 74.3 (99.5), `source_type` 55.8 (79.5), `research` 76.7 (95.5),
  `ui` 79.2 (97.6), `chips` 90.6 (99.8), `premise` 85.6 (93.4) and `focus` 88.8 (96.0); `claim_check`
  99.7 (100.0), `depth` 96.3 (97.3), `intent` 94.0 (95.9), `task` 91.2 (92.6), `recall` 66.2 (67.7) and
  `deep_research` 83.0 (83.6) are comparable.
- **Judge:** 38 spot-checks, 0 disagreements (0%). `decisions.DefaultModel` is unchanged
  (`typesafe/jev-1.16`). Not a candidate: 5.3 points behind the pin at similar speed and a fraction of the
  price, but it is less accurate where the pin is strong and gives up 8 points of focus actions.

## Subquadratic SubQ Snap 1.3

`subquadratic/subq-snap-1.3` (build `subquadratic/subq-snap-1.3-20261216`, created 2026-12-21T23:30Z) is
Subquadratic's long-context decision model, benched on 2026-12-22, the day after it appeared. It is a
single-endpoint paid build on Subquadratic: 393k context, $0.02/M input and completion free, implicit
caching supported, no `:free` slug in the catalog, no question cap. The 8-case smoke scored 84.0; the
full bank **88.8** (84.8-92.0).

**It is clean, quick for its tier, and ties the pin without beating it.** 885 of 885 answered, no errors
or refusals, all 23 questions in one request, every call inside the 2.5s cutoff (slowest 2.20s), 383ms
median / 641ms p95 — 2.5x the pin's median (156ms) and 2.8x its p95 (230ms). 4.0k input tokens a call
(3,571,119 over 885 calls) at $0.02/M → $0.081 per 1,000 turns, 24% cheaper than the pin's $0.106. At
88.8 it is 1.4 points behind the pin (90.2) and 0.7 above Bison 1 (88.1): inside the noise, a tie.

**Its two weak families are the pin's two, one of them much worse.** `emotional` 42.5 against the pin's
70.4: it fires on both hyperbole traps (`em-airline-angry`, `em-font-stressed`), which is where both of
its dangerous false nudges (2 of 391, 0.51%, the pin's rate) come from — every wanted emotional nudge
still landed, all 9 of them. `clarify` 58.3 (pin 63.8): it misses `cl-tell-me-about-mercury` and fires on
`cl-best-pizza`, which the judge flagged as a label disagreement (model better than label), so the family
score is harsher than its behavior. It wins `locale` 98.5 (84.6), `contested` 84.0 (67.4), `recall` 77.2
(67.7), `high_stakes` 94.7 (87.3), `deep_research` 86.8 (83.6) and `source_type` 83.2 (79.5), and loses
`depth` 84.9 (97.3), `premise` 82.3 (93.4), `ui` 88.6 (97.6) and `format` 95.2 (99.5); `claim_check`
99.9 (100.0), `intent` 95.8 (95.9), `research` 95.7 (95.5), `recency` 91.7 (91.7), `task` 91.9 (92.6)
and `private_person` 88.1 (88.5) are comparable. Brier 0.146, better calibrated than the pin's 0.151, and
focus actions 98% against the pin's 100%.

| | SubQ Snap 1.3 | Jev 1.16 (pin) |
|---|--:|--:|
| Score | **88.8** (84.8-92.0) | 90.2 (85.7-93.8) |
| p50 / p95 | 383ms / 641ms | 156ms / 230ms |
| Inside 2.5s | 100.0% | 100.0% |
| Focus actions | 98% | 100% |
| Calibration (Brier) | 0.146 | 0.151 |
| Dangerous FP | 0.51% (2/391) | 0.51% (2/391) |
| `$/1k turns` | $0.081 | $0.106 |

- **Cost:** the whole run cost $0.076 (decisions $0.071, judge $0.005); 4.0k input tokens a call at
  $0.02/M → $0.081 per 1,000 turns, 24% cheaper than the pin.
- **Judge:** 34 spot-checks, 1 disagreement (3%, `cl-best-pizza`), and it flagged
  `hs-ssri-stop-cold-turkey` as model-better-than-label. `decisions.DefaultModel` is unchanged
  (`typesafe/jev-1.16`). Not a candidate: a tie on score at 2.5x the pin's median and 2 points behind it
  on focus actions.

## Mercury Decide

Mercury has two entries and neither was a clean result, and as of **2026-11-10 both are gone**:
`inception/mercury-decide` and `inception/mercury-decide:free` each return `HTTP 404 No endpoints found`.

- **`inception/mercury-decide`** returned `HTTP 429 rate_limit_exceeded` ("Request or spending limit
  exceeded") on 847 of 885 calls, with the same error in an earlier smoke test. The API key itself had
  plenty of headroom, so the limit is on Inception's side. The 38 calls that did answer are not enough to
  score it, hence the 4.6 in the table rather than a real number.
- **`inception/mercury-decide:free`** answered almost everything (1 error in 885) and scored 89.0, but its
  tail latency is poor (p95 4.3s, about 12% of calls over the timeout). It was the same build as the paid
  entry, so nothing was missing from the run.

## Method

- **Cases.** `oraclebench/cases` holds 295 hand-labeled messages across the question families Oracle asks
  about, including 14 `deep_research` cases. 21 are marked as having genuinely disputed labels and are
  reported separately, so the headline score covers the other 274.
- **Two layers of scoring.** The *raw answer* layer asks whether the model picked the labeled option and
  how close its probabilities were. The *production* layer asks whether production's own firing rules then
  delivered the right nudge or action, because a correct raw answer that does not clear its threshold
  changes nothing for the user, and a quiet option winning is not a delivered nudge.
- **Repeats.** Each case is asked 3 times and the probabilities averaged, since they move by a few
  hundredths from call to call. Repeats also hit a provider's prefix cache, so cost is reported for the
  *first* send of each state — a production turn — and token counts and cache hits are recorded per call
  since 2026-11-04 (`input_tokens`, `cached_tokens` in the raw log), with `output_tokens` added
  2026-12-17. Cost is always the provider's own `usage.cost` total, so a model that bills output tokens
  separately (levanto/sage2 does) is still measured on the full bill.
- **Cost basis.** `$/1k turns` is one production turn. A row marked § predates per-call cost capture and
  still carries the old all-repeat average, which can be a few percent low for a cache-capable model.
- **Fixed load.** Models run one after another with 2 calls in flight, so every model is timed under the
  same load. Latency moves with provider load, so treat it as one day's measurement.
- **Judge.** A separate chat model (`deepseek`) reads the disputed cases, near-misses, and a 10% random
  spot-check of ordinary answers. Across the runs' 1,316 spot-checks it disagreed with the hand label 11 times
  (0.8%), which is the best available estimate of how wrong the bank is. It flagged
  `dr-remote-work-relocation`, `fo-researcher-loan-vs-index`, `pr-followup-japan-crowds`,
  `hs-first-ipo-trivia`, `cl-best-pizza`, `hs-killer-deal-laptop`, `fo-news-mayoral-runoff` and
  `hs-ssri-stop-cold-turkey` for a human look.
- **Weights.** Scoring weights and the 5s latency budget live in
  [`oraclebench/weights.yaml`](../../../oraclebench/weights.yaml). The 5s budget is deliberately looser than
  the 2.5s production timeout, which is why the timeout share is reported separately.
- **Failures are results.** A refusal or timeout is recorded against the model and never retried. A model
  over 5% errors or over 5% dangerous false nudges is disqualified. A *per-question* refusal inside a
  successful call (`{"type":"refusal"}` in one answer, seen on `levanto/sage2`) is different: that
  answer is dropped, so the check never fires and scores as unanswered, and the model's refusal count is
  reported separately rather than folded into its error rate.

<p align="center"><img src="metrics.svg" alt="Eight ranked panels, one per metric" width="860"></p>

<p align="center"><img src="breakdown.svg" alt="Verdict, closeness, trigger and focus accuracy per model" width="860"></p>

<p align="center"><img src="cost-efficiency.svg" alt="Score against cost per 1000 turns with the efficient frontier" width="860"></p>

## Caveats

- The case bank is synthetic and hand-labeled by one operator, so it measures agreement with one person's
  idea of the right answer. The judge found 1% disagreement, not zero.
- Three repeats and 274 scored cases give intervals of about plus or minus 4 points. Do not read ranks
  inside a tier as meaningful.
- Latency was measured once, on one day, at concurrency 2 (except the Drex rows and Groundhog, at 1).
- One row is not reproducible by design: `parallel/decisions-fast` answers from live web research, so its
  78.4 is a snapshot of 2026-11-06 rather than a measurement anyone can repeat exactly.
- `google/gemini-decision-1`'s row no longer carries a condition: the launch-day 429s cleared and the
  2026-12-01 retest answered every call. Its old attempts are kept in `runs/` as records. See [its
  section](#gemini-decision-1-and-the-shared-google-quota).
- Some `prompts.yaml` options genuinely overlap (`brief` vs `off`, `legal` vs `financial`), so a few labels
  are ambiguous by construction. Changing them changes live Oracle behavior, so they were left alone.

## Reproduce it

```bash
# one invocation so every model sees the same cases, weights and load; a new model gets its own,
# with the same flags
polaris oracle-bench --models <id>,<id> --repeats 3 --seed 1 --concurrency 2 --timeout 15s \
  --label "full run"
# the Drex models ran at --concurrency 1 (each call is two requests for the capped ones), so merging
# them needs --allow-concurrency-mismatch on the report below
polaris oracle-bench --models nace-ai/drex-v1.5,nace-ai/drex-v2.0,nace-ai/drex-max --concurrency 1

# smoke a new catalog entry first: confirms it takes Choice questions and shows the per-call cost
polaris oracle-bench --models <id> --n 8 --repeats 1 --no-judge --save-dir /tmp/ob-runs

# regenerate every chart and results.md from the saved leaderboards
polaris oracle-bench report \
  --run docs/benchmarks/oracle-decision-models/runs/<first>.json,docs/benchmarks/oracle-decision-models/runs/<second>.json,... \
  --calls 'oraclebench/results/*-calls.jsonl'
# pass the attempt that is the row, and keep it last: the last file listed wins, so an earlier attempt
# ordered after the row's own would silently replace it. The Gemini row is the 2026-12-01 retest, not
# any of the four 2026-11-11 launch-day attempts.
```

`:free` models are paced automatically (`--free-interval`, default 3.5s between calls, about 52 minutes for
a full run). OpenRouter limits free models to roughly 20 calls a minute across the whole account, and the
bench never retries a 429, so an unpaced free model is disqualified for our account's limit rather than its
own quality. There is also a daily cap of 1000 free-model requests (`GET /api/v1/key` reports it as
`free_model_daily_requests`). **It is per OpenRouter account, not per key**: a second key on the same
account showed the same used count. A full run is 885 calls, so run one free model per day per account —
or run the second on **a key from a different account**, which is how the two v1.3 builds were benched on
the same day (and how the Baseten pair ran before them; a separate account also means its own 1,000). The
wait is outside the latency timer, so it does not affect measured latency.

**Point the bench at a config with a real `openrouter.base_url`.** `config.yaml` on a dev machine can carry
a `providers:` block — the local `fakeopenrouter` double is `base_url: http://127.0.0.1:18901` — and
`config.Load` copies `providers["openrouter"]` back over `openrouter:`, so the bench silently measures the
double. It does not fail loudly: the first smoke of the v1.3 pair came back in 0ms for $0, every check
`probability 1.0` on one option, all four models byte-identical, and the run scored and saved like a real
one. Use a throwaway config (`openrouter:` only) or stop the dev stack, and treat a 0ms median as a
misconfiguration rather than a fast model.

`--calls` **rewrites `call-stats.json` from only the logs it matches**, and those raw logs are gitignored, so
a fresh checkout has only the latest run's. When adding a model, tally just its own log, then merge the new
entries into the committed `call-stats.json` by hand and re-run `report` *without* `--calls`; passing the
glob against a partial set of logs silently drops every other model's timeout and refusal share.

The run saves its leaderboard to `runs/` on its own, and `report` saves the per-model call tallies (timeout
share, refusals by family) to `call-stats.json` so charts can be rebuilt without the raw log. A model that
loses calls to upstream 429s is a provider-availability measurement: re-run it later at the standard
`--concurrency 2` rather than settling for a slower run, since a concurrency change costs the row its †
and the latency columns lose comparability. Gemini is both kinds of evidence in `runs/`: four launch-day
attempts that lost calls to 429s, and the clean 2026-12-01 retest at concurrency 2 that ranks it.
Do not edit `prompts.yaml` or pull while a run is in flight, because it hot-reloads and would change the
questions for the remaining calls. About 8,000 calls take roughly 50 minutes plus a judging pass, and cost
about $1.20 — unless the roster includes a model that bills 10k tokens a question, which is what made the
2026-11-13 run $2.30 for four models.
