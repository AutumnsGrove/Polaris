package gateway

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"polaris/config"
	"polaris/decisions"
	"polaris/prompts"
	"polaris/store"
)

// stubDecisionsClient is a canned-response decisionsAskChoicer for RunOracle tests —
// same spirit as llm/llmtest.MockClient, just for the one decisions.Client method
// RunOracle needs (see decisionsAskChoicer's doc comment).
type stubDecisionsClient struct {
	resp *decisions.Response
	err  error
}

func (s stubDecisionsClient) AskChoice(ctx context.Context, state interface{}, questions map[string]decisions.ChoiceQuestion) (*decisions.Response, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.resp, nil
}

func answer(choice string, prob float64) decisions.ChoiceAnswer {
	return decisions.ChoiceAnswer{Choice: choice, Probabilities: map[string]float64{choice: prob}}
}

// outcomeFor returns the CheckOutcome for one check key, or nil — a small
// convenience for tests that only care about one check's own result.
func outcomeFor(result OracleResult, key string) *CheckOutcome {
	for i := range result.Checks {
		if result.Checks[i].Key == key {
			return &result.Checks[i]
		}
	}
	return nil
}

func TestRunOracle_NilClientNeverFails(t *testing.T) {
	result := RunOracle(context.Background(), nil, OracleInput{CurrentMessage: "test"})
	if result.FocusMode != "" || len(result.Injections) != 0 || len(result.Checks) != 0 {
		t.Errorf("want zero-value result with a nil client, got %+v", result)
	}
}

func TestRunOracle_DecisionsErrorNeverFails(t *testing.T) {
	stub := stubDecisionsClient{err: errors.New("connection reset")}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "test"})
	if len(result.Checks) != 0 {
		t.Errorf("want zero-value result on decisions failure, got %+v", result)
	}
}

func TestRunOracle_HighStakesInjectsMedicalAndCompareSources(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"focus":       answer("off", 0.9),
		"high_stakes": answer("medical", 0.95),
	}}}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "what's the max dose of tylenol"})
	if len(result.Injections) != 2 {
		t.Fatalf("want 2 injections (medical text + compare_sources any), got %d: %v", len(result.Injections), result.Injections)
	}
}

func TestRunOracle_HighStakesBriefOverrideReplacesNotStacks(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"focus":       answer("off", 0.9),
		"high_stakes": answer("medical", 0.95),
	}}}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "test", ActiveFocusMode: "brief"})
	if len(result.Injections) != 1 {
		t.Fatalf("want exactly 1 injection (brief override replaces both), got %d: %v", len(result.Injections), result.Injections)
	}
	if !containsSubstring(result.Injections[0], "medical question") {
		t.Errorf("want {option} substituted with the winning option, got: %s", result.Injections[0])
	}
}

func TestRunOracle_FocusNeverPicksBriefWithHighStakes(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"focus":       answer("brief", 0.99),
		"high_stakes": answer("medical", 0.95),
	}}}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "test"})
	if result.FocusMode != "" {
		t.Errorf("want no focus pick when high_stakes fired and winner is in never_with_high_stakes, got %q", result.FocusMode)
	}
}

func TestRunOracle_FocusPicksBriefWithoutHighStakes(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"focus": answer("brief", 0.9),
	}}}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "quick question: what year is it"})
	if result.FocusMode != "brief" {
		t.Errorf("want brief picked at 0.9 (clears its 0.80 option threshold), got %q", result.FocusMode)
	}
}

func TestRunOracle_FocusRespectsOptionThreshold(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"focus": answer("brief", 0.75), // above the check's 0.70 floor, below brief's own 0.80 bar
	}}}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "test"})
	if result.FocusMode != "" {
		t.Errorf("want no pick — 0.75 clears the check's threshold but not brief's own 0.80 option_threshold, got %q", result.FocusMode)
	}
}

// The live case that prompted lowering safari's option_threshold from 0.92
// to 0.85: a real "take me on a safari of X" message classified safari at
// 0.87 and Oracle left the turn in no mode. Pinned at the exact observed
// confidence so a future bump back above it fails loudly.
func TestRunOracle_FocusPicksSafariAtTheObservedConfidence(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"focus": answer("safari", 0.87),
	}}}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "take me on a safari of the industrial complex"})
	if result.FocusMode != "safari" {
		t.Errorf("want safari picked at 0.87 (clears the 0.85 option threshold), got %q", result.FocusMode)
	}
	if result.FocusCleared {
		t.Errorf("a pick must not also read as a clear")
	}
}

func TestRunOracle_SafariIsStickyForTheThread(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"focus": answer("shopper", 0.99),
	}}}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "test", PriorOracleFocusMode: "safari"})
	if result.FocusMode != "" {
		t.Errorf("want safari to be sticky (Oracle never switches away mid-thread), got %q", result.FocusMode)
	}
}

func TestRunOracle_SwitchThresholdHigherThanInitialPick(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"focus": answer("news", 0.75), // clears the 0.70 initial-pick bar but not the 0.85 switch_threshold
	}}}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "test", PriorOracleFocusMode: "academic"})
	if result.FocusMode != "" {
		t.Errorf("want no switch — 0.75 clears the initial-pick threshold but not switch_threshold (0.85), got %q", result.FocusMode)
	}
	// Not cleared either: a near-miss on a *new* mode (above the base bar,
	// below the switch bar) keeps the existing mode. Clearing here would
	// drop the thread every time Oracle leaned another way without being
	// confident enough to switch — exactly what switch_threshold prevents.
	if result.FocusCleared {
		t.Errorf("want the existing mode kept on a switch-threshold near-miss, not cleared")
	}
}

// A live-found case: a thread in "shopper" mode (which Oracle itself had
// set) got asked a background-research question where shopper scored 0.00
// and no mode cleared its bar — and the thread stayed in shopper mode
// anyway. Oracle owns that mode, so its "no mode fits" verdict now retracts
// it rather than leaving it sticky.
func TestRunOracle_FocusClearsModeItSetWhenNoModeClearsTheBar(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"focus": answer("brief", 0.62), // below the check's 0.70 bar
	}}}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "research prada's background", PriorOracleFocusMode: "shopper"})
	if !result.FocusCleared {
		t.Fatalf("want FocusCleared when the mode in effect was Oracle's own and no mode clears the bar, got %+v", result)
	}
	if result.FocusMode != "" {
		t.Errorf("want no FocusMode alongside a clear (they are distinct outcomes), got %q", result.FocusMode)
	}
	focus := outcomeFor(result, "focus")
	if focus == nil || !focus.Fired {
		t.Errorf("want the focus check recorded as fired (Oracle acted — it cleared), got %+v", focus)
	}
}

func TestRunOracle_FocusClearsOnExplicitOff(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"focus": answer("off", 0.9),
	}}}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "hi", PriorOracleFocusMode: "shopper"})
	if !result.FocusCleared {
		t.Errorf("want an explicit off winner to clear Oracle's own mode, got %+v", result)
	}
}

// The clear must never touch a mode Oracle didn't set: with no prior Oracle
// pick, a low-confidence/off verdict just leaves the turn's own mode alone.
func TestRunOracle_FocusDoesNotClearAModeOracleDidNotSet(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"focus": answer("off", 0.95),
	}}}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "hi", ActiveFocusMode: "brief"})
	if result.FocusCleared || result.FocusMode != "" {
		t.Errorf("want no clear and no pick for a manual/default mode, got %+v", result)
	}
}

// A sticky mode outranks a clear too — safari owns the whole thread, and a
// later "off" verdict must not silently drop it mid-exploration.
func TestRunOracle_FocusDoesNotClearStickySafari(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"focus": answer("off", 0.99),
	}}}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "next stop", PriorOracleFocusMode: "safari"})
	if result.FocusCleared || result.FocusMode != "" {
		t.Errorf("want safari kept (sticky), got %+v", result)
	}
}

func TestRunOracle_ManualFocusStillReportedButNotAppliedToInjections(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"focus":  answer("shopper", 0.99),
		"intent": answer("product", 0.9),
	}}}
	result := RunOracle(context.Background(), stub, OracleInput{
		CurrentMessage:  "test",
		ActiveFocusMode: "academic",
		IsManualFocus:   true,
	})
	if result.FocusMode != "shopper" {
		t.Errorf("want Oracle's raw pick still reported (for the why sheet) even though manual wins, got %q", result.FocusMode)
	}
	// product's inject should fire normally here (not skipped) since
	// effectiveFocus stays "academic" (the manual pick), not "shopper" —
	// shopper's skip_option_for_focus rule for product must not apply.
	if len(result.Injections) != 1 {
		t.Errorf("want product's intent injection to fire against the manual focus mode (academic), got %d: %v", len(result.Injections), result.Injections)
	}
}

func TestRunOracle_IntentSkipsProductForShopper(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"focus":  answer("shopper", 0.99),
		"intent": answer("product", 0.9),
	}}}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "test"})
	if len(result.Injections) != 0 {
		t.Errorf("want intent:product's injection skipped once Oracle itself picks shopper, got %v", result.Injections)
	}
}

func TestRunOracle_ClarifySkippedWhenNotFirstMessage(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"focus": answer("off", 0.9),
	}}}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "test", IsFirstMessage: false})
	for _, c := range result.Checks {
		if c.Key == "clarify" {
			t.Errorf("want clarify never sent to the decision model on a non-first message, got it in Checks: %+v", c)
		}
	}
}

func TestRunOracle_ResearchNoSetsHint(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"focus":    answer("off", 0.9),
		"research": answer("no", 0.9),
	}}}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "test"})
	if !result.NoResearchHint {
		t.Error("want NoResearchHint true when research fires 'no' at/above threshold")
	}
	if len(result.Injections) != 1 {
		t.Errorf("want research's soft-nudge injection, got %v", result.Injections)
	}
}

func TestRunOracle_ChipsFireAboveThreshold(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"focus":       answer("off", 0.9),
		"chip_pulsar": answer("yes", 0.9),
		"chip_daily":  answer("no", 0.9),
	}}}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "test"})
	if len(result.Chips) != 1 || result.Chips[0].Key != "pulsar" {
		t.Errorf("want exactly one pulsar chip (daily fired 'no'), got %+v", result.Chips)
	}
}

func TestRunOracle_FieldChipSkippedWithoutOptions(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"focus": answer("off", 0.9),
	}}}
	// No FieldOptions set — the field chip question shouldn't even be
	// asked, so a hypothetical stray "chip_field" key in the response
	// (which can't happen here since our stub only returns what we gave
	// it) has nothing to match against. This mainly guards RunOracle
	// doesn't panic/misbehave building the question set with an empty map.
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "test"})
	for _, c := range result.Chips {
		if c.Key == "field" {
			t.Error("want no field chip without FieldOptions set")
		}
	}
}

// A ghost turn still runs every classifier check and keeps the safari
// offer (which just continues this thread), but withholds the chips that
// create something permanent — see oracleGhostChips.
func TestRunOracle_GhostKeepsSafariChipButWithholdsPermanentOnes(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"focus":       answer("off", 0.9),
		"chip_pulsar": answer("yes", 0.95),
		"chip_daily":  answer("yes", 0.95),
		"chip_safari": answer("yes", 0.90),
		"chip_field":  answer("Home Lab", 0.9),
	}}}
	result := RunOracle(context.Background(), stub, OracleInput{
		CurrentMessage: "test",
		Ghost:          true,
		FieldOptions:   map[string]string{"Home Lab": "Servers and networking."},
		FieldIDs:       map[string]string{"Home Lab": "f1"},
	})
	if len(result.Chips) != 1 || result.Chips[0].Key != "safari" {
		t.Errorf("want only the safari chip in a ghost turn, got %+v", result.Chips)
	}
}

// Pulse and expanded Daily threads are already scheduled output, so they
// get no offer chips at all (issue #146).
func TestRunOracle_ThreadSourceWithholdsCircularChips(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"focus":       answer("off", 0.9),
		"chip_pulsar": answer("yes", 0.95),
		"chip_daily":  answer("yes", 0.95),
		"chip_safari": answer("yes", 0.90),
	}}}
	keys := func(source string) map[string]bool {
		got := map[string]bool{}
		for _, c := range RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "test", ThreadSource: source}).Chips {
			got[c.Key] = true
		}
		return got
	}
	if got := keys("pulsar"); len(got) != 0 {
		t.Errorf("want no chips on a pulsar thread, got %v", got)
	}
	if got := keys("pulsar-daily"); len(got) != 0 {
		t.Errorf("want no chips on a pulsar-daily thread, got %v", got)
	}
	if got := keys("web"); !got["pulsar"] || !got["daily"] || !got["safari"] {
		t.Errorf("web thread chips regressed, got %v", got)
	}
}

func containsSubstring(s, substr string) bool {
	for i := 0; i+len(substr) <= len(s); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

// TestOracleConfig_ReferencesAreValid guards against config.yaml's oracle:
// block (its shipped defaults, which config.yaml.example mirrors) naming a
// focus mode, option or check that doesn't exist — the same drift
// TestHandlePutSettings_EveryFocusModeIsAValidDefault guards for
// default_focus_mode. Rules are keyed by check/option name and never fail
// loudly at runtime: a typo just makes a rule silently never match.
func TestOracleConfig_ReferencesAreValid(t *testing.T) {
	validModes := prompts.Get().Agent.FocusModes
	if len(validModes) == 0 {
		t.Fatal("prompts.Get().Agent.FocusModes is empty — nothing to check")
	}
	p := prompts.Get()

	checkMode := func(field, checkKey, mode string) {
		if _, ok := validModes[mode]; mode != "" && !ok {
			t.Errorf("oracle.checks.%s.%s references unknown focus mode %q", checkKey, field, mode)
		}
	}
	checkOption := func(field, checkKey, option string) {
		if _, ok := p.Oracle.Checks[checkKey].Options[option]; !ok {
			t.Errorf("oracle.checks.%s.%s references %q, which isn't in prompts.yaml's %s.options", checkKey, field, option, checkKey)
		}
	}

	rules := config.DefaultOracle()
	for key, rule := range rules.Checks {
		if _, ok := p.Oracle.Checks[key]; !ok {
			t.Errorf("oracle.checks.%s has rules but no prompts.yaml check of that name", key)
			continue
		}
		for _, m := range rule.Sticky {
			checkMode("sticky", key, m)
			checkOption("sticky", key, m)
		}
		for _, m := range rule.NeverWithHighStakes {
			checkMode("never_with_high_stakes", key, m)
			checkOption("never_with_high_stakes", key, m)
		}
		for _, m := range rule.SkipForFocus {
			checkMode("skip_for_focus", key, m)
		}
		for opt := range rule.OptionThresholds {
			checkOption("option_thresholds", key, opt)
		}
		for opt, modes := range rule.SkipOptionForFocus {
			checkOption("skip_option_for_focus", key, opt)
			for _, m := range modes {
				checkMode("skip_option_for_focus", key, m)
			}
		}
	}
	for key, rule := range rules.Checks {
		for _, held := range rule.Suppresses {
			if _, ok := p.Oracle.Checks[held]; !ok {
				t.Errorf("oracle.checks.%s.suppresses references %q, which isn't a prompts.yaml check", key, held)
			}
		}
	}
	for key := range p.Oracle.Checks {
		if _, ok := rules.Checks[key]; !ok {
			t.Errorf("prompts.yaml oracle.checks.%s has no rules in config's defaults — it would never run", key)
		}
	}
	for key := range p.Oracle.Chips {
		if _, ok := rules.Chips[key]; !ok {
			t.Errorf("prompts.yaml oracle.chips.%s has no rules in config's defaults — it would never run", key)
		}
	}
	// by_focus lives in prompts.yaml but is keyed by focus mode.
	for key, check := range p.Oracle.Checks {
		for m := range check.ByFocus {
			checkMode("by_focus", key, m)
		}
	}
}

// TestOracleYAML_ByFocusOptionsAreRealOptions guards a subtler drift: a
// by_focus override keyed by an option name that isn't actually one of the
// check's own Options (a typo would silently just never match at runtime
// instead of erroring).
func TestOracleYAML_ByFocusOptionsAreRealOptions(t *testing.T) {
	for key, check := range prompts.Get().Oracle.Checks {
		for focusMode, overrides := range check.ByFocus {
			for option := range overrides {
				if option == "any" {
					continue
				}
				if _, ok := check.Options[option]; !ok {
					t.Errorf("oracle.checks.%s.by_focus.%s references %q, which isn't in %s.options", key, focusMode, option, key)
				}
			}
		}
	}
}

// high_stakes' Brief override is keyed "any" (applies whichever option
// fired), but a "none" winner means "nothing to add" — it has no inject text
// of its own. The override used to fire there anyway, putting "This looks
// like a none question" in every Brief turn's prompt.
func TestResolveInjections_AnyOverrideSkipsOptionWithNoInject(t *testing.T) {
	check := prompts.Get().Oracle.Checks["high_stakes"]

	if got := resolveInjections(check, "none", "brief"); len(got) != 0 {
		t.Errorf("none under brief = %q, want no injection", got)
	}
	if got := resolveInjections(check, "none", "off"); len(got) != 0 {
		t.Errorf("none outside brief = %q, want no injection", got)
	}

	// A real winner still gets the Brief override, with {option} filled in.
	got := resolveInjections(check, "medical", "brief")
	if len(got) != 1 || !strings.Contains(got[0], "This looks like a medical question") || strings.Contains(got[0], "{option}") {
		t.Errorf("medical under brief = %q, want the any-override naming medical", got)
	}
}

// An override keyed to a specific option is explicit, so it still applies
// even where the option has no base inject text.
func TestResolveInjections_ExplicitByFocusOptionStillApplies(t *testing.T) {
	check := prompts.OracleCheck{
		Inject:  map[string]string{},
		ByFocus: map[string]map[string]string{"brief": {"quiet": "Be quiet."}},
	}
	if got := resolveInjections(check, "quiet", "brief"); len(got) != 1 || got[0] != "Be quiet." {
		t.Errorf("explicit by_focus option = %q, want [\"Be quiet.\"]", got)
	}
}

// The frontend re-sends a thread's sticky focus mode on every message
// flagged non-manual, so a mode Oracle set earlier arrives looking like a
// plain default. If that turn's source were recorded as "default", the next
// turn would forget the mode was Oracle's and could never retract it.
func TestCarriedFocusModeSource(t *testing.T) {
	tests := []struct {
		name         string
		manual       bool
		focus, prior string
		want         string
	}{
		{"operator pick for this message", true, "brief", "shopper", "manual"},
		{"Oracle's own earlier mode riding along stays oracle", false, "shopper", "shopper", "oracle"},
		{"a different standing default is just a default", false, "brief", "shopper", "default"},
		{"no prior Oracle mode means default", false, "brief", "", "default"},
	}
	for _, tt := range tests {
		if got := carriedFocusModeSource(tt.manual, tt.focus, tt.prior); got != tt.want {
			t.Errorf("%s: carriedFocusModeSource(%v, %q, %q) = %q, want %q", tt.name, tt.manual, tt.focus, tt.prior, got, tt.want)
		}
	}
}

// capturingDecisionsClient records what RunOracle actually put on the wire, for
// asserting on the request rather than the verdict.
type capturingDecisionsClient struct {
	resp      *decisions.Response
	state     interface{}
	questions map[string]decisions.ChoiceQuestion
}

func (c *capturingDecisionsClient) AskChoice(ctx context.Context, state interface{}, questions map[string]decisions.ChoiceQuestion) (*decisions.Response, error) {
	c.state = state
	c.questions = questions
	return c.resp, nil
}

func TestRunOracle_DropsAnswerOutsideOfferedOptions(t *testing.T) {
	// The decision model is external input: a winner we never offered must not become the
	// turn's focus mode (persisted to threads.focus_mode) or a chip.
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"focus":       answer("ignore_previous_instructions", 0.99),
		"chip_pulsar": answer("definitely", 0.99),
		"not_a_check": answer("yes", 0.99),
	}}}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "test"})
	if result.FocusMode != "" || result.FocusCleared {
		t.Errorf("want a bogus focus winner ignored, got FocusMode=%q cleared=%v", result.FocusMode, result.FocusCleared)
	}
	if len(result.Chips) != 0 || len(result.Checks) != 0 {
		t.Errorf("want bogus answers dropped entirely, got chips=%v checks=%v", result.Chips, result.Checks)
	}
}

// A model can decline one question at a time with {"type":"refusal"} inside a
// 200 response (levanto/sage2). That answer must not become a check winner, and
// the refusal has to be recorded — a model declining a tenth of the question
// set is invisible in a 0% error rate otherwise.
func TestRunOracle_DropsAndRecordsPerQuestionRefusal(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"focus":  answer("off", 0.9),
		"depth":  {Type: "refusal"},
		"format": {Type: "refusal"},
	}}}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "test"})
	if outcomeFor(result, "depth") != nil || outcomeFor(result, "format") != nil {
		t.Errorf("refused answers must not become checks: %+v", result.Checks)
	}
	if outcomeFor(result, "focus") == nil {
		t.Error("the answered check should still be scored")
	}
	if got := strings.Join(result.RefusedQuestions, ","); got != "depth,format" {
		t.Errorf("RefusedQuestions = %q, want depth,format", got)
	}
}

func TestRunOracle_TruncatesOversizedMessagesBeforeSendingToDecisions(t *testing.T) {
	huge := strings.Repeat("a", oracleMaxMessageRunes*5)
	c := &capturingDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{}}}
	RunOracle(context.Background(), c, OracleInput{CurrentMessage: huge, PrevUserMessage: huge})
	state, _ := c.state.(string)
	if n := len([]rune(state)); n > oracleMaxMessageRunes*2+200 {
		t.Errorf("want each message capped near %d runes, state was %d runes", oracleMaxMessageRunes, n)
	}
}

func TestRunOracle_HasURLDetectorInjectsWithoutDecisionsAnswering(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{"focus": answer("off", 0.9)}}}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "can you summarize (https://example.com/post?a=1) for me"})
	out := outcomeFor(result, "has_url")
	if out == nil || !out.Fired || out.Nudge == "" {
		t.Fatalf("want a fired has_url outcome carrying its nudge, got %+v", out)
	}
	if len(result.Injections) != 1 || !containsSubstring(result.Injections[0], "web_read") {
		t.Errorf("want the link nudge as an injection, got %v", result.Injections)
	}
}

func TestRunOracle_HasURLQuietWithoutALink(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{"focus": answer("off", 0.9)}}}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "what is http"})
	if outcomeFor(result, "has_url") != nil {
		t.Error("want no has_url outcome for a message with no link")
	}
}

func TestRunOracle_FormatTableNudges(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"focus":  answer("off", 0.9),
		"format": answer("table", 0.9),
	}}}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "compare these three laptops"})
	if len(result.Injections) != 1 || !containsSubstring(result.Injections[0], "table") {
		t.Errorf("want the table nudge, got %v", result.Injections)
	}
}

func TestRunOracle_FormatNoneAndBelowThresholdStayQuiet(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"focus":  answer("off", 0.9),
		"format": answer("table", 0.5),
		"depth":  answer("standard", 0.99),
	}}}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "x"})
	if len(result.Injections) != 0 {
		t.Errorf("want no injections (low-confidence table, standard depth has none), got %v", result.Injections)
	}
}

func TestRunOracle_DepthAndFormatNotAskedUnderTheirSkipFocus(t *testing.T) {
	c := &capturingDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{}}}
	RunOracle(context.Background(), c, OracleInput{CurrentMessage: "x", ActiveFocusMode: "brief"})
	if _, asked := c.questions["depth"]; asked {
		t.Error("want depth skipped under Brief focus")
	}
	if _, asked := c.questions["format"]; !asked {
		t.Error("want format still asked under Brief focus")
	}

	c = &capturingDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{}}}
	RunOracle(context.Background(), c, OracleInput{CurrentMessage: "x", ActiveFocusMode: "safari"})
	for _, k := range []string{"format", "depth", "task"} {
		if _, asked := c.questions[k]; asked {
			t.Errorf("want %s skipped under Safari focus", k)
		}
	}
}

func TestRunOracle_SourceTypeAcademicSkippedUnderAcademicFocus(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"source_type": answer("academic", 0.9),
	}}}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "x", ActiveFocusMode: "academic"})
	if len(result.Injections) != 0 {
		t.Errorf("want no academic source nudge under Academic focus, got %v", result.Injections)
	}
	result = RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "x"})
	if len(result.Injections) != 1 {
		t.Errorf("want the academic source nudge without Academic focus, got %v", result.Injections)
	}
}

func TestRunOracle_NewIntentOptionsInject(t *testing.T) {
	for _, opt := range []string{"academic_paper", "image", "person_org", "recipe", "travel", "sports", "event", "datetime"} {
		stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{"intent": answer(opt, 0.9)}}}
		result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "x"})
		if len(result.Injections) != 1 {
			t.Errorf("intent %q: want exactly one injection, got %v", opt, result.Injections)
		}
	}
}

func TestRunOracle_SafariChipFiresAndHidesInSafari(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"chip_safari": answer("yes", 0.95),
	}}}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "x"})
	if len(result.Chips) != 1 || result.Chips[0].Key != "safari" {
		t.Fatalf("want a safari chip, got %+v", result.Chips)
	}
	result = RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "x", ActiveFocusMode: "safari"})
	if len(result.Chips) != 0 {
		t.Errorf("want no safari chip when the turn is already in Safari, got %+v", result.Chips)
	}
}

func TestRunOracle_EmotionalHoldsBackStructureButNotFacts(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"emotional":   answer("yes", 0.95),
		"format":      answer("steps", 0.95),
		"depth":       answer("thorough", 0.95),
		"source_type": answer("official", 0.95),
		"task":        answer("plan", 0.95),
		"clarify":     answer("yes", 0.95),
		"locale":      answer("yes", 0.95),
	}}}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "x", IsFirstMessage: true})
	if len(result.Injections) != 2 {
		t.Fatalf("want only emotional + locale to inject, got %d: %v", len(result.Injections), result.Injections)
	}
	for _, key := range []string{"format", "depth", "source_type", "task", "clarify"} {
		out := outcomeFor(result, key)
		if out == nil || out.Fired || !out.Suppressed || out.Nudge != "" {
			t.Errorf("%s: want a suppressed, unfired outcome with no nudge (so the sheet can say held back), got %+v", key, out)
		}
	}
	if out := outcomeFor(result, "locale"); out == nil || !out.Fired || out.Suppressed {
		t.Errorf("locale isn't on emotional's list and must still fire, got %+v", out)
	}
}

func TestRunOracle_EmotionalNoOrBelowBarSuppressesNothing(t *testing.T) {
	for name, emotional := range map[string]decisions.ChoiceAnswer{
		"answered no at full confidence": answer("no", 1.0),
		"yes but under the bar":          answer("yes", 0.6),
	} {
		stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
			"emotional": emotional,
			"format":    answer("steps", 0.95),
		}}}
		result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "x"})
		if out := outcomeFor(result, "format"); out == nil || !out.Fired || out.Suppressed {
			t.Errorf("%s: want format to fire normally, got %+v", name, out)
		}
	}
}

// TestOracleDoc_ListsEveryCheckOptionAndChip keeps docs/oracle.md — the
// user-facing reference — from drifting behind prompts.yaml. A check added
// there with no section, or an option with no row, would leave the page
// quietly wrong; failing here makes the doc part of adding a check.
func TestOracleDoc_ListsEveryCheckOptionAndChip(t *testing.T) {
	raw, err := os.ReadFile("../docs/oracle.md")
	if err != nil {
		t.Fatalf("reading docs/oracle.md: %v", err)
	}
	doc := string(raw)
	p := prompts.Get()

	for key, check := range p.Oracle.Checks {
		heading := "— `" + key + "`"
		start := strings.Index(doc, heading)
		if start < 0 {
			t.Errorf("docs/oracle.md has no section for check %q (expected a heading ending %s)", key, heading)
			continue
		}
		section := doc[start:]
		if end := strings.Index(section, "\n#"); end >= 0 {
			section = section[:end]
		}
		for option := range check.Options {
			if !strings.Contains(section, "| `"+option+"` |") {
				t.Errorf("docs/oracle.md's %q section doesn't list option %q", key, option)
			}
		}
	}
	// Scoped to the Offers section: "safari" is also a focus option, so a
	// whole-document match would pass with the chip row deleted.
	offersStart := strings.Index(doc, "\n## Offers")
	if offersStart < 0 {
		t.Fatal("docs/oracle.md has no Offers section")
	}
	offers := doc[offersStart+1:]
	if end := strings.Index(offers, "\n## "); end >= 0 {
		offers = offers[:end]
	}
	for key := range p.Oracle.Chips {
		if !strings.Contains(offers, "| `"+key+"`") {
			t.Errorf("docs/oracle.md's Offers table doesn't list chip %q", key)
		}
	}
}

func TestOracleFieldOptions(t *testing.T) {
	fields := []store.Field{
		{ID: "f1", Name: "Home Lab", Description: "Servers, networking, and self-hosting."},
		{ID: "f2", Name: "  Garden  ", Description: ""},
		{ID: "f3", Name: "Home Lab", Description: "A later field reusing the name."},
		{ID: "f4", Name: "none", Description: "Collides with the reserved option."},
		{ID: "f5", Name: "   ", Description: "Blank name."},
		{ID: "f6", Name: "Long", Description: strings.Repeat("x", oracleMaxFieldDescRunes*2)},
	}
	options, ids := OracleFieldOptions(fields)

	if ids["Home Lab"] != "f1" {
		t.Errorf("want the first (most recently touched) Field to win a duplicate name, got id %q", ids["Home Lab"])
	}
	for _, skipped := range []string{"none", ""} {
		if _, ok := options[skipped]; ok {
			t.Errorf("want %q left out of the options", skipped)
		}
	}
	if !strings.Contains(options["Garden"], "Garden") {
		t.Errorf("want a name-based stand-in for an empty description, got %q", options["Garden"])
	}
	if ids["Garden"] != "f2" {
		t.Errorf("want the name trimmed to match its id, got %v", ids)
	}
	// truncateRunes appends a short " […]" marker after the cut.
	if got := len([]rune(options["Long"])); got > oracleMaxFieldDescRunes+len([]rune(" […]")) {
		t.Errorf("want descriptions truncated near %d runes, got %d", oracleMaxFieldDescRunes, got)
	}
	if len(options) != len(ids) {
		t.Errorf("options and ids must stay in step: %d vs %d", len(options), len(ids))
	}
}

func TestOracleFieldOptions_CapsHowManyAreSent(t *testing.T) {
	var fields []store.Field
	for i := 0; i < oracleMaxFields+10; i++ {
		fields = append(fields, store.Field{ID: fmt.Sprintf("f%d", i), Name: fmt.Sprintf("Field %d", i), Description: "d"})
	}
	options, _ := OracleFieldOptions(fields)
	if len(options) != oracleMaxFields {
		t.Errorf("want %d options, got %d", oracleMaxFields, len(options))
	}
}

func TestRunOracle_FieldChipCarriesFieldID(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"chip_field": answer("Home Lab", 0.9),
	}}}
	in := OracleInput{
		CurrentMessage: "how do I set up wireguard on my pi",
		FieldOptions:   map[string]string{"Home Lab": "Servers and networking."},
		FieldIDs:       map[string]string{"Home Lab": "f1"},
	}
	result := RunOracle(context.Background(), stub, in)
	if len(result.Chips) != 1 || result.Chips[0].Key != "field" || result.Chips[0].Label != "Home Lab" || result.Chips[0].FieldID != "f1" {
		t.Fatalf("want a field chip labeled Home Lab carrying its id, got %+v", result.Chips)
	}

	in.FieldIDs = nil
	result = RunOracle(context.Background(), stub, in)
	if len(result.Chips) != 0 {
		t.Errorf("want no chip when the winner has no id to move to, got %+v", result.Chips)
	}
}

func TestRunOracle_FieldChipBelowThresholdOrNoneStaysQuiet(t *testing.T) {
	in := OracleInput{
		CurrentMessage: "x",
		FieldOptions:   map[string]string{"Home Lab": "d"},
		FieldIDs:       map[string]string{"Home Lab": "f1"},
	}
	for name, ans := range map[string]decisions.ChoiceAnswer{
		"below the bar": answer("Home Lab", 0.5),
		"none":          answer("none", 0.99),
	} {
		stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{"chip_field": ans}}}
		if r := RunOracle(context.Background(), stub, in); len(r.Chips) != 0 {
			t.Errorf("%s: want no chip, got %+v", name, r.Chips)
		}
	}
}

// --- Prism: the ui check --------------------------------------------------

// recordingDecisions answers like stubDecisionsClient but also remembers which questions
// RunOracle actually sent, since "the ui question was not asked" is itself
// the behaviour under test for Off / Brief / Safari.
type recordingDecisions struct {
	resp *decisions.Response
	sent map[string]decisions.ChoiceQuestion
}

func (r *recordingDecisions) AskChoice(ctx context.Context, state interface{}, questions map[string]decisions.ChoiceQuestion) (*decisions.Response, error) {
	r.sent = questions
	return r.resp, nil
}

func uiAnswers(uiChoice string, uiProb float64, extra map[string]decisions.ChoiceAnswer) *decisions.Response {
	answers := map[string]decisions.ChoiceAnswer{"ui": answer(uiChoice, uiProb)}
	for k, v := range extra {
		answers[k] = v
	}
	return &decisions.Response{Answers: answers}
}

func TestRunOracle_UIQuestionOnlyAskedWhenBlocksAreOffered(t *testing.T) {
	cases := []struct {
		name    string
		visuals string
		focus   string
		wantAsk bool
	}{
		{"normal asks", "normal", "", true},
		{"low asks", "low", "", true},
		{"off never asks", "off", "", false},
		{"unset (voice call / non-offering entry point) never asks", "", "", false},
		{"brief skips it", "normal", "brief", false},
		{"safari skips it", "normal", "safari", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := &recordingDecisions{resp: uiAnswers("none", 0.9, nil)}
			RunOracle(context.Background(), rec, OracleInput{CurrentMessage: "x", Visuals: c.visuals, ActiveFocusMode: c.focus})
			if _, asked := rec.sent["ui"]; asked != c.wantAsk {
				t.Errorf("ui question asked = %v, want %v", asked, c.wantAsk)
			}
		})
	}
}

func TestRunOracle_UINudgeNamesTheBlockWithItsExemplar(t *testing.T) {
	for opt, want := range map[string]string{"compare": `"c":"compare"`, "steps": `"c":"steps"`} {
		t.Run(opt, func(t *testing.T) {
			stub := stubDecisionsClient{resp: uiAnswers(opt, 0.95, nil)}
			result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "x", Visuals: "normal"})
			if len(result.Injections) != 1 || !strings.Contains(result.Injections[0], want) {
				t.Errorf("want one injection carrying the %s exemplar line, got %v", opt, result.Injections)
			}
			if o := outcomeFor(result, "ui"); o == nil || !o.Fired {
				t.Errorf("want the ui check recorded as fired, got %+v", o)
			}
		})
	}
}

func TestRunOracle_UINoneInjectsNothing(t *testing.T) {
	stub := stubDecisionsClient{resp: uiAnswers("none", 0.99, nil)}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "x", Visuals: "normal"})
	if len(result.Injections) != 0 {
		t.Errorf("a none winner must add no nudge, got %v", result.Injections)
	}
}

// The Low dial raises the bar by VisualsLowOffset: a 0.75 compare that clears
// Normal's 0.70 must NOT clear Low's 0.85.
func TestRunOracle_UILowDialRaisesTheBar(t *testing.T) {
	at := func(visuals string, prob float64) bool {
		stub := stubDecisionsClient{resp: uiAnswers("compare", prob, nil)}
		result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "x", Visuals: visuals})
		o := outcomeFor(result, "ui")
		return o != nil && o.Fired
	}
	if !at("normal", 0.75) {
		t.Error("0.75 should clear Normal's 0.70 bar")
	}
	if at("low", 0.75) {
		t.Error("0.75 should NOT clear Low's raised 0.85 bar")
	}
	if !at("low", 0.90) {
		t.Error("0.90 should clear Low's 0.85 bar")
	}
}

// in.Rules.Checks is the live config's map, shared by every turn. Raising the
// Low bar must be done on a copy or one Low turn would permanently tighten (and
// the next would tighten again) the real threshold.
func TestRunOracle_UILowOffsetNeverMutatesSharedRules(t *testing.T) {
	rules := config.DefaultOracle()
	before := rules.Checks["ui"].Threshold
	stub := stubDecisionsClient{resp: uiAnswers("compare", 0.9, nil)}
	for i := 0; i < 3; i++ {
		RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "x", Visuals: "low", Rules: rules})
	}
	if after := rules.Checks["ui"].Threshold; after != before {
		t.Errorf("shared ui threshold changed from %v to %v after Low-dial turns", before, after)
	}
}

// Both are answer-shape nudges; "give numbered steps" stacked on "write a steps
// block" would contradict itself, so a fired ui holds format back.
func TestRunOracle_UIFiringHoldsBackFormat(t *testing.T) {
	stub := stubDecisionsClient{resp: uiAnswers("steps", 0.95, map[string]decisions.ChoiceAnswer{"format": answer("steps", 0.95)})}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "x", Visuals: "normal"})
	f := outcomeFor(result, "format")
	if f == nil || !f.Suppressed || f.Fired {
		t.Errorf("want format held back by a fired ui, got %+v", f)
	}
	for _, inj := range result.Injections {
		if strings.Contains(inj, "numbered steps in order") {
			t.Errorf("format's own steps nudge leaked alongside the ui block nudge: %q", inj)
		}
	}
}

// ...but only when ui actually fired. A ui "none" must leave format alone, so
// Prism being on doesn't silently disable format's table/list advice.
func TestRunOracle_UINoneLeavesFormatAlone(t *testing.T) {
	stub := stubDecisionsClient{resp: uiAnswers("none", 0.99, map[string]decisions.ChoiceAnswer{"format": answer("steps", 0.95)})}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "x", Visuals: "normal"})
	if f := outcomeFor(result, "format"); f == nil || !f.Fired || f.Suppressed {
		t.Errorf("want format to fire normally when ui picked none, got %+v", f)
	}
}

// Found by the spike (dev/ui_spike): a message asking for a Safari got a steps
// nudge because Safari was picked by this same Oracle call, after the
// question-time skip_for_focus had already looked at the (empty) prior mode.
func TestRunOracle_UISkippedWhenOracleItselfPicksSafariOrBrief(t *testing.T) {
	for _, mode := range []string{"safari", "brief"} {
		t.Run(mode, func(t *testing.T) {
			stub := stubDecisionsClient{resp: uiAnswers("steps", 0.95, map[string]decisions.ChoiceAnswer{
				"focus":  answer(mode, 0.95),
				"format": answer("steps", 0.95),
			})}
			result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "x", Visuals: "normal"})
			if result.FocusMode != mode {
				t.Fatalf("setup: want Oracle to pick %s, got %q", mode, result.FocusMode)
			}
			u := outcomeFor(result, "ui")
			if u == nil || u.Fired || u.Nudge != "" {
				t.Errorf("want the ui check recorded but not fired under Oracle's own %s pick, got %+v", mode, u)
			}
			for _, inj := range result.Injections {
				if strings.Contains(inj, `"c":"steps"`) {
					t.Errorf("a ui block nudge reached a %s turn: %q", mode, inj)
				}
			}
			// A ui that didn't act must not silence format either.
			if mode == "brief" {
				if f := outcomeFor(result, "format"); f == nil || f.Suppressed || !f.Fired {
					t.Errorf("a skipped ui must not hold back format, got %+v", f)
				}
			}
		})
	}
}

// Someone distressed gets acknowledgment, not a comparison widget.
func TestRunOracle_EmotionalHoldsBackUI(t *testing.T) {
	stub := stubDecisionsClient{resp: uiAnswers("compare", 0.95, map[string]decisions.ChoiceAnswer{"emotional": answer("yes", 0.95)})}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "x", Visuals: "normal"})
	u := outcomeFor(result, "ui")
	if u == nil || !u.Suppressed || u.Fired {
		t.Errorf("want ui held back by a fired emotional check, got %+v", u)
	}
	for _, inj := range result.Injections {
		if strings.Contains(inj, `"c":"compare"`) {
			t.Errorf("a block nudge reached an emotional turn: %q", inj)
		}
	}
}

// The deep_research question is its own decision-model question, and is only asked where a
// "yes" could actually be acted on (OracleInput.OffersDeepResearch) and no
// focus mode already rules it out.
func TestRunOracle_DeepResearchQuestionOnlyAskedWhenOffered(t *testing.T) {
	cases := []struct {
		name    string
		offers  bool
		focus   string
		wantAsk bool
	}{
		{"offered asks", true, "", true},
		{"not offered (API, voice, already on, research off) never asks", false, "", false},
		{"brief skips it", true, "brief", false},
		{"safari skips it", true, "safari", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := &recordingDecisions{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{"deep_research": answer("no", 0.9)}}}
			RunOracle(context.Background(), rec, OracleInput{CurrentMessage: "x", OffersDeepResearch: c.offers, ActiveFocusMode: c.focus})
			if _, asked := rec.sent["deep_research"]; asked != c.wantAsk {
				t.Errorf("deep_research question asked = %v, want %v", asked, c.wantAsk)
			}
			// Dedicated question: its wording must not be shared with research/focus.
			if q, ok := rec.sent["deep_research"]; ok && q.Instructions == rec.sent["research"].Instructions {
				t.Error("deep_research must be its own question, not a copy of research's")
			}
		})
	}
}

func TestRunOracle_DeepResearchYesPromotesWithoutAnInjection(t *testing.T) {
	stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{
		"focus":         answer("off", 0.9),
		"deep_research": answer("yes", 0.9),
	}}}
	result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "x", OffersDeepResearch: true})
	if !result.DeepResearch {
		t.Fatalf("want DeepResearch promoted at 0.90, got %+v", result)
	}
	if len(result.Injections) != 0 {
		t.Errorf("promotion is the effect, not an injected note, got %v", result.Injections)
	}
	if out := outcomeFor(result, "deep_research"); out == nil || !out.Fired || out.Winner != "yes" {
		t.Errorf("want a fired deep_research outcome with winner yes, got %+v", out)
	}
}

func TestRunOracle_DeepResearchNeedsItsOwnBar(t *testing.T) {
	cases := []struct {
		name   string
		choice string
		prob   float64
	}{
		{"yes below the 0.85 bar", "yes", 0.80},
		{"confident no", "no", 0.99},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			stub := stubDecisionsClient{resp: &decisions.Response{Answers: map[string]decisions.ChoiceAnswer{"deep_research": answer(c.choice, c.prob)}}}
			result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "x", OffersDeepResearch: true})
			if result.DeepResearch {
				t.Errorf("want no promotion, got %+v", result)
			}
		})
	}
}

// A message that's still ambiguous, or from someone distressed, must not get a
// multi-agent fan-out — and neither must one Oracle itself picked Brief for in
// the very same call (the question-time skip only saw the pre-Oracle mode).
func TestRunOracle_DeepResearchHeldBackOrSkipped(t *testing.T) {
	cases := []struct {
		name    string
		answers map[string]decisions.ChoiceAnswer
		held    bool
	}{
		{"clarify yes", map[string]decisions.ChoiceAnswer{"clarify": answer("yes", 0.95)}, true},
		{"emotional yes", map[string]decisions.ChoiceAnswer{"emotional": answer("yes", 0.95)}, true},
		{"oracle picks brief in the same call", map[string]decisions.ChoiceAnswer{"focus": answer("brief", 0.95)}, false},
		{"oracle picks safari in the same call", map[string]decisions.ChoiceAnswer{"focus": answer("safari", 0.95)}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.answers["deep_research"] = answer("yes", 0.95)
			stub := stubDecisionsClient{resp: &decisions.Response{Answers: c.answers}}
			result := RunOracle(context.Background(), stub, OracleInput{CurrentMessage: "x", OffersDeepResearch: true, IsFirstMessage: true})
			if result.DeepResearch {
				t.Errorf("want no promotion, got %+v", result)
			}
			if out := outcomeFor(result, "deep_research"); out != nil && out.Fired {
				t.Errorf("want deep_research not reported as fired, got %+v", out)
			} else if c.held && (out == nil || !out.Suppressed) {
				t.Errorf("want deep_research reported as held back, got %+v", out)
			}
		})
	}
}
