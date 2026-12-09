// pulsar_daily.go implements Pulsar Daily's generation pipeline — see
// docs/plans/pulsar-daily.md. Unlike a routine's single firePulse call,
// this assembles N independent mini-generations (Stage A), elects a Top
// Story (Stage B), elaborates it (Stage C), and persists one edition row
// (Stage D). Reuses firePulseRecovered's panic-recovery-per-goroutine
// shape throughout, so one block's failure degrades to "silently
// dropped" rather than sinking the whole run.
package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"polaris/agent"
	"polaris/config"
	"polaris/llm"
	"polaris/prompts"
	"polaris/routing"
	"polaris/store"
	"polaris/tools"
	"polaris/tz"
)

// dailyBlockKind controls how a block's content gets produced.
type dailyBlockKind int

const (
	// dailyBlockDirect calls one existing tool directly (tools.Dispatch),
	// no LLM involved — Weather.
	dailyBlockDirect dailyBlockKind = iota
	// dailyBlockPick is a single no-tools LLM call drawing on the model's
	// own knowledge — Word of the Day, On This Day, Quote.
	dailyBlockPick
	// dailyBlockResearch is a narrow-toolset agent.Run, same "small
	// restricted-toolset agent run" shape wizard.go's interview
	// loop uses — Headlines, Trending, Local, Sports.
	dailyBlockResearch
	// dailyBlockCustom is a user-authored "general purpose" block with no
	// fixed registry entry — same execution path as dailyBlockResearch
	// (the full research toolset), just with the entire task taken
	// verbatim from dailyBlockSpec.CustomTask instead of a fixed template
	// keyed by spec.Key, since there's no fixed key to look one up by.
	dailyBlockCustom
)

type dailyBlockSpec struct {
	Key   string
	Title string
	Kind  dailyBlockKind
	// Watch: true means this block reports on an evolving situation and
	// goes through Stage A's diff-judge, which can legitimately drop it
	// as "unchanged" — see the plan doc's "Empty-day floor". false means
	// it's a fresh pick every day by construction: it always renders and
	// skips the diff-judge call entirely (paying for a comparison whose
	// answer is always "new" has zero decision value).
	Watch bool
	// CustomTask is dailyBlockCustom's entire task text, verbatim — the
	// user's own free-text instructions ARE the task, unlike a fixed
	// registry block's dailyResearchTasks/dailyPickTasks lookup plus an
	// optional appended custom_instructions steer. Empty/unused for every
	// other Kind.
	CustomTask string
}

// dailyBlockRegistry is the v1 block set — see the plan doc's "Default
// block set". Top Story isn't listed here: it's Stage B's elevation of
// whichever Watch block wins the ranking pass, not independently
// generated content a user can toggle on/off (see
// store.PulsarDailyConfig.EnabledBlocks' doc comment).
var dailyBlockRegistry = []dailyBlockSpec{
	{Key: "word_of_day", Title: "Word of the Day", Kind: dailyBlockPick, Watch: false},
	{Key: "weather", Title: "Weather", Kind: dailyBlockDirect, Watch: false},
	// on_this_day was a dailyBlockPick (no tools) until a real bug was found
	// live: a custom instruction asking it to "verify" the historical fact
	// it picks made a knowledge-only call produce a degenerate empty
	// completion, since it has no way to verify anything. Promoted to
	// dailyBlockResearch so it actually can — real web_search + a citation,
	// not an unverified claim presented as fact. Still Watch: false; a
	// different historical event each day is still a fresh pick by
	// construction, not something to diff against yesterday.
	{Key: "on_this_day", Title: "On This Day", Kind: dailyBlockResearch, Watch: false},
	{Key: "quote", Title: "Quote of the Day", Kind: dailyBlockPick, Watch: false},
	{Key: "picture_of_day", Title: "Picture of the Day", Kind: dailyBlockDirect, Watch: false},
	{Key: "headlines", Title: "Top Headlines", Kind: dailyBlockResearch, Watch: true},
	{Key: "trending", Title: "Trending Now", Kind: dailyBlockResearch, Watch: true},
	{Key: "local", Title: "Local", Kind: dailyBlockResearch, Watch: true},
	// Sports sits between Watch and fresh-pick — see the plan doc's
	// "Empty-day floor": real daily data, but "no games today" is a
	// legitimate empty state for this one block specifically, handled by
	// its own generation prompt (dailySportsNoGamesMarker below) rather
	// than the diff-judge.
	{Key: "sports", Title: "Sports", Kind: dailyBlockResearch, Watch: false},
}

func dailyBlockSpecByKey(key string) (dailyBlockSpec, bool) {
	for _, b := range dailyBlockRegistry {
		if b.Key == key {
			return b, true
		}
	}
	return dailyBlockSpec{}, false
}

// dailyMinBlockCount is the floor described in the plan doc's "Empty-day
// floor": below this many rendered blocks, something's actually broken
// (infra outage, config error), not just a quiet news day — the worst
// realistic quiet day still leaves the 5 fresh-pick blocks standing.
const dailyMinBlockCount = 4

// dailySportsNoGamesMarker is the literal token the Sports generation
// prompt is instructed to return verbatim when there's nothing to
// report — checked for exactly, not inferred from short/empty content,
// so a genuinely short but real answer ("Warriors won 110-98") never
// gets mistaken for "nothing happened".
const dailySportsNoGamesMarker = "NO_GAMES_TODAY"

// dailyResearchDisabledTools locks a research block's agent.Run down to
// web_search/web_read/image_search/think, plus code_exec/show/fetch_url/
// view_image when Docker's available (see newDailyToolContext) — a
// different cut than wizard.go's NoResearch (which excludes
// research entirely): a Daily research block needs web_search itself,
// just not the rest of the full chat catalog (dictionary, weather,
// recommendations, memory, ...) that has nothing to do with writing one
// short digest card.
var dailyResearchDisabledTools = map[string]bool{
	"calculator":         true,
	"current_time":       true,
	"nearby_search":      true,
	"youtube_transcript": true,
	"weather":            true,
	"reference_lookup":   true,
	"github_repo":        true,
	"github_activity":    true,
	"dictionary":         true,
	"music":              true,
	"books":              true,
	"movies":             true,
}

var dailyPickTasks = map[string]string{
	"word_of_day": "Pick one interesting, not-too-common English word and write a short Word of the Day " +
		"entry: the word, its definition, and a one-sentence note on its etymology or a memorable example " +
		"of use. Keep it to 2-3 short sentences total — this is one card in a larger digest, not a full essay.",
	"quote": "Share one genuinely interesting quote (with correct attribution) and, in one short sentence, " +
		"why it's worth reading today. Avoid the most overused quotes if a fresher one fits.",
}

// dailyItemsInstruction is appended to every list-shaped block's task
// (headlines, trending, and every custom block — see
// dailyBlockWantsItems) so the model knows to end with
// finalize_daily_items instead of one merged paragraph. This is the only
// place that actually mandates the tool call: unlike the wizard's
// finalize_wizard_prompt (mandated by a dedicated system prompt swapped
// in via tools.Context.Wizard), a Daily research block runs
// under the ordinary chat system prompt, so the task text itself has to
// carry the instruction.
const dailyItemsInstruction = " Call finalize_daily_items with the 3-5 most significant distinct stories as " +
	"separate items, most significant first — don't pad the list with minor stories just to fill it out, " +
	"and don't merge multiple stories into one prose paragraph. Keep each item's summary to 1-2 sentences."

var dailyResearchTasks = map[string]string{
	"headlines": "Give me a short rundown of today's biggest general news headlines — the most significant " +
		"stories, written for someone who wants the gist, not a full briefing." + dailyItemsInstruction,
	"trending": "What's genuinely trending or being talked about today (news, culture, internet, or " +
		"otherwise)?" + dailyItemsInstruction,
	// on_this_day moved here from dailyPickTasks — see the registry entry's
	// doc comment for why a knowledge-only call was the wrong shape for a
	// task that asks the model to verify anything.
	"on_this_day": "Look up and verify one genuinely interesting historical event that happened on today's " +
		"calendar date (any past year) using web_search, then write 2-3 short sentences about it with a " +
		"source link. Prefer something notable over the most overused textbook example if you can.",
	"local": "Give me a short local news/events digest for {{location}} — 2-4 sentences on anything notable " +
		"happening there today.",
	"sports": "Give me a short update on today's notable sports scores/results for these teams/leagues: " +
		"{{teams}}. If there are genuinely no games or results to report today for any of them, reply with " +
		"EXACTLY the single line \"" + dailySportsNoGamesMarker + "\" and nothing else — don't pad with " +
		"unrelated commentary.",
}

// dailyClient builds the LLM client for one block/stage — writer model for
// prose (Stage A content, Stage C elaboration), architect model for
// judgment calls (Stage A diff-verdicts, Stage B ranking). Same
// construction shape as runWizardTurn's client, minus reasoning: neither
// role here needs extended internal reasoning turned on explicitly (see
// generateSuggestions' doc comment for the opposite case).
func dailyClient(cfg *config.Config, modelID string) *llm.Client {
	modelCfg := cfg.ModelByID(modelID)
	// AllowFallbacks(true) — escape valve for every pinned provider being
	// down at once; see gateway/turn.go's main client construction.
	return llm.NewClient(cfg.OpenRouter.BaseURL, cfg.OpenRouter.APIKey, modelCfg.Model, modelCfg.Temperature, modelCfg.MaxTokens).
		WithProvider(&llm.ProviderRouting{Order: modelCfg.Provider, AllowFallbacks: boolPtr(true)})
}

// appendCustomInstruction folds a user-supplied steering instruction
// (store.PulsarDailyConfig.CustomInstructions) into a block's base task
// text — added after real usage showed the original v1 assumption
// ("sane defaults work, no per-block setting earns its keep besides
// Sports") was wrong: a generic "give me the news" task with no way to
// say what you actually care about isn't useful even with good defaults.
// A blank instruction is a no-op, so every existing block keeps behaving
// exactly as before until someone actually fills one in.
func appendCustomInstruction(task, custom string) string {
	custom = strings.TrimSpace(custom)
	if custom == "" {
		return task
	}
	return task + " The reader specifically wants: " + custom + "."
}

// appendPickHistoryExclusion tells a fresh-pick block every past pick it
// already made — see store.AllDailyBlockContents' doc comment for why
// this exists (a non-Watch block never gets diffed against yesterday by
// design, so nothing else tells the model to vary its pick over time). An
// empty history is a no-op, same shape as appendCustomInstruction.
func appendPickHistoryExclusion(task string, history []string) string {
	if len(history) == 0 {
		return task
	}
	return task + " Already used before — don't repeat any of these: " + strings.Join(history, " | ") + "."
}

// dailyPickHistoryCap bounds how much past-pick history gets loaded and
// folded into a fresh-pick block's task — a safety valve against an
// unbounded prompt after years of daily runs, not a "how far back to
// check" cutoff (see store.AllDailyBlockContents). 500 days is comfortably
// more than enough to kill any realistic repeat.
const dailyPickHistoryCap = 500

// generateDailyPickBlock is a plain one-shot LLM call for a fresh-pick
// block that leans on the model's own knowledge — no tools, no research,
// same "cheap and shallow every day" framing the plan doc's expand-to-
// chat section uses to justify the opposite (deep) behavior on tap.
// history is this block key's past picks — see appendPickHistoryExclusion.
func (s *Server) generateDailyPickBlock(reqCtx context.Context, cfg *config.Config, client *llm.Client, modelID, sessionID, key, customInstruction string, history []string) (string, float64, error) {
	task, ok := dailyPickTasks[key]
	if !ok {
		return "", 0, fmt.Errorf("no pick task defined for block %q", key)
	}
	task = appendCustomInstruction(task, customInstruction)
	task = appendPickHistoryExclusion(task, history)
	res, err := agent.CompleteOneShot(reqCtx, cfg, client, modelID, agent.OneShotOptions{
		SessionID: sessionID,
		UserAgent: "Polaris/" + s.version,
		OnFallback: func(from, to string, err error) {
			log.Warn("pulsar daily: pick block spilled providers", "block", key, "from", from, "to", to, "err", err)
		},
	}, []llm.ChatMessage{
		{Role: "system", Content: prompts.Get().PulsarDaily.PickBlockSystem},
		{Role: "user", Content: task},
	})
	if err != nil {
		return "", 0, err
	}
	s.logOneShotProviderUsage(res, modelID)
	return strings.TrimSpace(res.Text), res.ListCost, nil
}

// dailyResearchTaskFor builds a fixed registry block's task text — the
// template lookup, {{location}}/{{teams}} substitution, and optional
// custom-instruction append that used to live inside
// generateDailyResearchBlock itself, split out so that function can also
// run a dailyBlockCustom block, whose task has none of that (the user's
// own text already IS the whole task).
func dailyResearchTaskFor(key, location, sportsTeams, customInstruction string) (string, error) {
	task, ok := dailyResearchTasks[key]
	if !ok {
		return "", fmt.Errorf("no research task defined for block %q", key)
	}
	task = strings.ReplaceAll(task, "{{location}}", location)
	task = strings.ReplaceAll(task, "{{teams}}", sportsTeams)
	return appendCustomInstruction(task, customInstruction), nil
}

// generateDailyResearchBlock runs one block through a narrow-toolset
// agent.Run — no thread, no streaming, no history, mirror of
// runWizardTurn's shape. task is the fully-built prompt text; see
// dailyResearchTaskFor for the fixed-registry case and dailyBlockSpec.
// CustomTask for the user-authored case. wantsItems offers
// finalize_daily_items — see newDailyToolContext's doc comment. When the
// model calls it, items is the structured story list (and content is a
// flattened prose join of the same, via agent.flattenDailyItems, kept for
// the diff-judge/gist/trace paths); when it doesn't (or wantsItems is
// false), items is nil and content is the model's plain-prose answer,
// exactly as before this existed.
func (s *Server) generateDailyResearchBlock(reqCtx context.Context, cfg *config.Config, writerClient *llm.Client, modelID, sessionID, task, location string, wantsItems bool) (content string, items []store.PulsarDailyBlockItem, chart *tools.ChartSpec, imageURL string, cost float64, err error) {
	agentCtx := s.newDailyToolContext(reqCtx, writerClient, cfg, location, wantsItems, modelID, sessionID)
	result, err := agent.Run(reqCtx, agentCtx, nil, task)
	if err != nil {
		return "", nil, nil, "", 0, err
	}
	if result.DailyItemsFinal != nil {
		items = make([]store.PulsarDailyBlockItem, 0, len(result.DailyItemsFinal.Items))
		for _, it := range result.DailyItemsFinal.Items {
			items = append(items, store.PulsarDailyBlockItem{Title: it.Title, Summary: it.Summary, Source: it.Source, URL: it.URL})
		}
	}
	// imageURL reuses the same field Picture of the Day populates — a
	// code_exec-generated chart shown via `show` is just an image to a
	// Daily block, same as a photo (see ShowSnapshot's doc comment).
	showURL, _ := agentCtx.ShowSnapshot()
	return strings.TrimSpace(result.Answer), items, agentCtx.ChartSnapshot(), showURL, result.CostUSD, nil
}

// generateDailyElaboration is Stage C's deeper pass on the elected Top
// Story block — more research budget, told explicitly what the quick
// version already said so it adds to it instead of repeating it. Capped
// at 3-4 paragraphs deliberately: an earlier, uncapped version of this
// prompt ("more paragraphs, additional context") produced a real,
// observed 17KB Top Story card from a single elected item — this is meant
// to read as one deeper digest card, not a full feature article.
func (s *Server) generateDailyElaboration(reqCtx context.Context, cfg *config.Config, writerClient *llm.Client, modelID, sessionID, title, quickContent, location string) (content string, chart *tools.ChartSpec, imageURL string, cost float64, err error) {
	task := fmt.Sprintf("This is today's lead story for a personal daily digest, titled %q. Here's the "+
		"quick version already written: %s\n\nWrite a deeper but still concise version — 3-4 short "+
		"paragraphs, not a full feature article. Add real additional context or background research (not "+
		"padding), and a pulled quote if one genuinely fits. If code_exec is available and the story has "+
		"genuinely chart-worthy quantitative data, use it to build a matplotlib chart themed to this app "+
		"(see the system prompt's chart-styling guidance) and call show to display it — or use image_search "+
		"and then show one relevant photo instead (search results aren't displayed until you call show). Don't just restate the quick version — add to it, but keep "+
		"it tight.", title, quickContent)

	agentCtx := s.newDailyToolContext(reqCtx, writerClient, cfg, location, false, modelID, sessionID)
	result, err := agent.Run(reqCtx, agentCtx, nil, task)
	if err != nil {
		return "", nil, "", 0, err
	}
	showURL, _ := agentCtx.ShowSnapshot()
	return strings.TrimSpace(result.Answer), agentCtx.ChartSnapshot(), showURL, result.CostUSD, nil
}

// newDailyToolContext builds the tools.Context one research/elaboration
// block needs — a fresh instance per call (never shared across the
// concurrent goroutines Stage A fires), since tools.Context's Cards/
// Citations accumulate per-instance and each block is its own
// independent mini-generation, not a shared turn. Carries the full
// SearXNG/Brave/Parallel/Tavily + usage-cap wiring web_search needs (see
// CLAUDE.md's "Web search fallback chain" — a new call site that skips
// any of these degrades silently instead of erroring). wantsItems offers
// finalize_daily_items (see tools.Context.PulsarDailyItems) — true only
// for a list-shaped block's own Stage A generation (headlines/trending/
// custom), never for Stage C's elaboration of a single already-chosen
// item, and never for weather/picture's direct tools.Dispatch calls
// (which never construct an agent.Run tool menu at all).
func (s *Server) newDailyToolContext(reqCtx context.Context, client *llm.Client, cfg *config.Config, location string, wantsItems bool, modelID, sessionID string) *tools.Context {
	// Stage A/B/C mini-generations run on the writer/architect
	// models, so they route like turns: registry id for the chain, the
	// edition-scoped session for the Go header.
	ctx := &tools.Context{
		PulsarDailyItems: wantsItems,
		ModelID:          modelID,
		Router: routing.Build(cfg, routing.Options{
			SessionID: func() string { return sessionID },
			UserAgent: "Polaris/" + s.version,
		}),
		// Ctx is normally set by agent.Run itself (see its doc comment on
		// Context.Ctx) — but Weather and Picture of the Day's image_search
		// call tools.Dispatch directly, bypassing agent.Run entirely, so
		// nothing else ever sets this. Without it, their outbound HTTP
		// calls got a nil context.Context and failed with "net/http: nil
		// Context" — a real bug only caught by an actual live generation
		// run, not by any unit test (every existing test mocks the LLM
		// client, never reaches the real HTTP call this broke).
		Ctx:                    reqCtx,
		SearXNG:                s.searxng,
		Blocklist:              s.blocklist,
		Tavily:                 s.tavily,
		Reddit:                 s.reddit,
		TavilyUsageThisMonth:   func() (int, error) { return s.db.GetAPIUsage("tavily") },
		IncrementTavilyUsage:   func() error { _, err := s.db.IncrementAPIUsage("tavily"); return err },
		Brave:                  s.brave,
		BraveUsageThisMonth:    func() (int, error) { return s.db.GetAPIUsage("brave") },
		IncrementBraveUsage:    func() error { _, err := s.db.IncrementAPIUsage("brave"); return err },
		Parallel:               s.parallel,
		ParallelUsageThisMonth: func() (int, error) { return s.db.GetAPIUsage("parallel") },
		IncrementParallelUsage: func() error { _, err := s.db.IncrementAPIUsage("parallel"); return err },
		Embed:                  s.embed,
		DefaultLocation:        location,
		// No live browser session to ask for a GPS fix from — see the
		// plan doc's "Local" note: a scheduled generation always falls
		// straight through ResolveLocation to DefaultLocation.
		RequestLocation: func() (string, bool) { return "", false },
		DisabledTools:   dailyResearchDisabledTools,
		LLM:             client,
		Emit:            func(string, map[string]interface{}) {},
		MaxTurns:        cfg.MaxAgentTurns,
		// ThreadID is a fresh UUID per block, not a real chat thread — a
		// Daily block is one-shot (no later call ever revisits it, unlike
		// a chat thread's workspace persisting turn to turn), but
		// code_exec/show both key their workspace directory and served
		// URL off ThreadID (tools/code_exec.go, tools/show.go), and
		// code_exec's "isn't fully configured" guard rejects an empty
		// one outright. See CodeExecEnabled below for why code_exec is
		// even reachable here at all.
		ThreadID: uuid.NewString(),
	}
	// A zero-value ModelConfig is deliberately not Multimodal, so
	// visionModelFor always lands on cfg.MultimodalModel() — a Daily writer is
	// typically text-only (DeepSeek), same as chat's wireVision fallback.
	// Picture of the Day describes its candidates through this to vet them
	// before picking one. Left nil when no vision model is configured, and
	// that path degrades to a title-only pick rather than failing.
	if describe, ok := s.visionDescriber(cfg, config.ModelConfig{}, sessionID); ok {
		ctx.DescribeImage = describe
	}
	// Same gate gateway/turn.go's main chat path uses — code_exec (and by
	// extension show/fetch_url/view_image, all gated on the same
	// "docker_only" Requires case) let a Daily research/elaboration block
	// generate and display its own matplotlib chart instead of being
	// limited to weather's Tier-1 "range" chart, once the visualize tool
	// (never wired here to begin with) was removed — see issue #44. A
	// pure capability check, not a deployment-mode check — see
	// gateway/turn.go's CodeExecEnabled comment. Any install that hasn't
	// configured the sandbox just doesn't offer these, same as normal chat.
	if cfg.CodeExec.HostWorkspaceDir != "" && cfg.CodeExec.SignalDir != "" {
		ctx.CodeExecEnabled = true
		ctx.CodeExecWorkspaceDir = cfg.CodeExec.WorkspaceDir
		ctx.CodeExecHostWorkspaceDir = cfg.CodeExec.HostWorkspaceDir
		ctx.CodeExecSignalDir = cfg.CodeExec.SignalDir
		ctx.CodeExecMemoryLimitMB = cfg.CodeExec.MemoryLimitMB
		ctx.CodeExecPidsLimit = cfg.CodeExec.PidsLimit
		ctx.CodeExecTimeoutSeconds = cfg.CodeExec.TimeoutSeconds
		ctx.UITheme = ThemeFromStore(s.db)
	}
	return ctx
}

const (
	// dailyPictureMaxQueries bounds how many times Picture of the Day will
	// re-ask the model for a different search when every candidate of the
	// previous one was rejected — each retry costs a query call, up to
	// dailyPictureCandidates description calls, and a pick call, so this
	// stays small. Exhausting it drops the block rather than showing junk.
	dailyPictureMaxQueries = 2
	// dailyPictureCandidates is how many of a search's top hits get
	// described and judged. Search engines' junk (product shots, ads) tends
	// to cluster at the top for generic queries, so a handful gives the
	// judge a real choice without paying to describe the whole result page.
	dailyPictureCandidates = 5
)

// dailyPicturePickToolDef forces the vetting pass to answer via a
// structured tool call — same pattern as dailyVerdictToolDef.
var dailyPicturePickToolDef = llm.ToolDef{
	Type: "function",
	Function: llm.ToolFunctionDef{
		Name: "pick_picture",
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"choice": map[string]interface{}{
					"type": "integer",
					"description": "The number of the best candidate, or 0 if none of them qualify. " +
						"Choosing 0 is correct and expected when the candidates are all junk.",
				},
				"caption": map[string]interface{}{
					"type": "string",
					"description": "Only when choice is not 0: one plain line (under 12 words) saying what " +
						"the photo shows, shown under the image. Write it from the description, not the " +
						"search title, which is often junk.",
				},
				"reasoning": map[string]interface{}{
					"type": "string",
					"description": "One short sentence: why this one, or (for 0) what was wrong with the " +
						"candidates — fed back to the next search so it doesn't repeat the mistake.",
				},
			},
			"required": []string{"choice", "reasoning"},
		},
	},
}

// dailyPictureDescribeInstructions is what each candidate's vision pass is
// asked. The photo-vs-product-shot call is the one that matters: the bug
// this vetting exists for was a leggings catalog photo, which a literal
// "describe this image" would call "a person from behind wearing gray
// leggings" with no hint that it's an ad.
const dailyPictureDescribeInstructions = "In 2-3 sentences: what is literally shown, and what KIND of image " +
	"is it — an original photograph, a product/catalog/advertising shot, a screenshot, an illustration or " +
	"render, a meme, or a stock-site preview? Note composition and colors, and transcribe any visible " +
	"text or watermark."

// generateDailyPictureBlock picks a short image-search query via the
// writer model, dispatches image_search directly (tools.Dispatch, same
// direct-call path Weather uses), then vets the top candidates by actually
// looking at them: each is described by a vision model (the writer is
// usually text-only, so the description is what lets it "see") and the
// writer picks the best qualifying one, or none. A "none" re-searches with
// the rejected queries fed back, up to dailyPictureMaxQueries; if nothing
// ever qualifies the block errors, which Stage D drops from the edition —
// a missing picture beats a wrong one. This replaced a take-the-top-hit
// version that put a leggings ad in the Picture of the Day for a
// "SPACE PHOTOS / drone nature shots" instruction.
//
// image_search's own return string is a summary sentence, not the image
// data (see tools/image_search.go's finishImageSearch), so URLs come from
// the candidate cards it records in ctx.ImageCandidates.
func (s *Server) generateDailyPictureBlock(reqCtx context.Context, cfg *config.Config, writerClient *llm.Client, modelID, sessionID string, ctx *tools.Context, customInstruction string) (content, imageURL string, cost float64, err error) {
	var rejected []string
	for attempt := 0; attempt < dailyPictureMaxQueries; attempt++ {
		query, queryCost, err := s.dailyPictureQuery(reqCtx, cfg, writerClient, modelID, sessionID, customInstruction, rejected)
		cost += queryCost
		if err != nil {
			return "", "", cost, err
		}

		// attach_gallery false: nothing is shown until the pick below, and
		// the candidates are read straight off the pool.
		before := len(ctx.ImageCandidatesSnapshot())
		argsJSON, _ := json.Marshal(map[string]interface{}{"query": query, "attach_gallery": false})
		result := tools.Dispatch("image_search", string(argsJSON), ctx, "pulsar-daily-image-search")
		if strings.HasPrefix(result, "error:") || strings.HasPrefix(result, "image search is degraded") {
			// An outage isn't something a different query fixes.
			return "", "", cost, fmt.Errorf("picture_of_day: %s", result)
		}

		// The pool accumulates across attempts (numbering stays stable), so
		// only this attempt's additions are candidates.
		var candidates []tools.Card
		for _, c := range ctx.ImageCandidatesSnapshot()[before:] {
			if c.Kind == "image" && c.ImageURL != "" {
				candidates = append(candidates, c)
			}
			if len(candidates) == dailyPictureCandidates {
				break
			}
		}
		if len(candidates) == 0 {
			rejected = append(rejected, fmt.Sprintf("%q (returned no images)", query))
			continue
		}

		pick, pickCost, err := s.dailyPictureVet(reqCtx, cfg, writerClient, modelID, sessionID, ctx, customInstruction, candidates)
		cost += pickCost
		if err != nil {
			return "", "", cost, err
		}
		if pick.index < 0 {
			log.Info("pulsar daily: picture_of_day rejected every candidate", "query", query, "reason", pick.reasoning)
			rejected = append(rejected, fmt.Sprintf("%q (%s)", query, pick.reasoning))
			continue
		}
		chosen := candidates[pick.index]
		caption := pick.caption
		if caption == "" {
			caption = chosen.Title
		}
		if caption == "" {
			caption = query
		}
		log.Info("pulsar daily: picture_of_day chosen", "query", query, "caption", caption, "reason", pick.reasoning)
		return caption, chosen.ImageURL, cost, nil
	}
	return "", "", cost, fmt.Errorf("picture_of_day: no candidate passed vetting after %d queries: %s",
		dailyPictureMaxQueries, strings.Join(rejected, "; "))
}

// dailyPictureQuery asks the writer for an image-search query. rejected
// lists earlier queries from this same generation that produced nothing
// usable (with why), so a retry tries a different angle instead of the
// same search again.
func (s *Server) dailyPictureQuery(reqCtx context.Context, cfg *config.Config, writerClient *llm.Client, modelID, sessionID, customInstruction string, rejected []string) (string, float64, error) {
	task := "Give me a search query for an interesting, visually striking photo to feature as today's " +
		"\"Picture of the Day\" — nature, space, art, architecture, wildlife, or similar. Vary it day to " +
		"day rather than defaulting to the same subject."
	task = appendCustomInstruction(task, customInstruction)
	if len(rejected) > 0 {
		task += " These searches already failed — every result was rejected (reason in parentheses), so " +
			"take a clearly different angle, and phrase it so it can only match real photographs, not " +
			"products or ads: " + strings.Join(rejected, "; ") + "."
	}
	res, err := agent.CompleteOneShot(reqCtx, cfg, writerClient, modelID, agent.OneShotOptions{
		SessionID: sessionID,
		UserAgent: "Polaris/" + s.version,
		OnFallback: func(from, to string, err error) {
			log.Warn("pulsar daily: picture query spilled providers", "from", from, "to", to, "err", err)
		},
	}, []llm.ChatMessage{
		{Role: "system", Content: "Reply with ONLY a short (3-6 word) image search query, nothing else."},
		{Role: "user", Content: task},
	})
	if err != nil {
		return "", 0, err
	}
	s.logOneShotProviderUsage(res, modelID)
	query := strings.Trim(strings.TrimSpace(res.Text), "\"")
	if query == "" {
		return "", res.ListCost, fmt.Errorf("picture_of_day: model returned an empty search query")
	}
	return query, res.ListCost, nil
}

type dailyPicturePick struct {
	index     int // into the candidates slice; -1 = none qualified
	caption   string
	reasoning string
}

// dailyPictureVet describes each candidate (in parallel — each is an
// independent fetch + vision call) and has the writer pick the best or
// reject all. A candidate whose image can't be fetched or described is
// left out of the judge's list rather than offered blind, and the vision
// model being unconfigured entirely degrades to judging on title + domain
// alone (weaker, but still a judge — a wrong pick is the failure to avoid,
// not a missing description). Anything unparseable from the judge counts
// as a rejection, never as "take the first one".
func (s *Server) dailyPictureVet(reqCtx context.Context, cfg *config.Config, writerClient *llm.Client, modelID, sessionID string, ctx *tools.Context, customInstruction string, candidates []tools.Card) (dailyPicturePick, float64, error) {
	reject := func(why string) dailyPicturePick { return dailyPicturePick{index: -1, reasoning: why} }

	type described struct {
		text string
		cost float64
		ok   bool
	}
	results := make([]described, len(candidates))
	canSee := ctx.DescribeImage != nil
	if !canSee {
		log.Warn("pulsar daily: picture_of_day has no vision model configured, vetting on titles alone")
	} else {
		var wg sync.WaitGroup
		for i, c := range candidates {
			wg.Add(1)
			go func(i int, c tools.Card) {
				defer wg.Done()
				text, cost, err := tools.DescribeImageURL(ctx, c.ImageURL, dailyPictureDescribeInstructions)
				if err != nil {
					log.Warn("pulsar daily: picture_of_day couldn't describe a candidate", "url", c.ImageURL, "err", err)
				}
				results[i] = described{text: strings.TrimSpace(text), cost: cost, ok: err == nil && strings.TrimSpace(text) != ""}
			}(i, c)
		}
		wg.Wait()
	}

	var cost float64
	var b strings.Builder
	var offered []int // candidate index behind each 1-based number the judge sees
	for i, c := range candidates {
		cost += results[i].cost
		if canSee && !results[i].ok {
			continue
		}
		offered = append(offered, i)
		fmt.Fprintf(&b, "%d. title: %q (from %s)\n", len(offered), c.Title, c.Subtitle)
		if canSee {
			fmt.Fprintf(&b, "   what it actually looks like: %s\n", results[i].text)
		}
	}
	if len(offered) == 0 {
		return reject("none of the candidates could be fetched and described"), cost, nil
	}

	wish := "interesting, visually striking photography"
	if w := strings.TrimSpace(customInstruction); w != "" {
		wish = w
	}
	res, err := agent.CompleteOneShot(reqCtx, cfg, writerClient, modelID, agent.OneShotOptions{
		SessionID: sessionID,
		UserAgent: "Polaris/" + s.version,
		Tools:     []llm.ToolDef{dailyPicturePickToolDef},
		OnFallback: func(from, to string, err error) {
			log.Warn("pulsar daily: picture vetting spilled providers", "from", from, "to", to, "err", err)
		},
	}, []llm.ChatMessage{
		{Role: "system", Content: "You choose today's \"Picture of the Day\" for a daily newspaper. Call " +
			"pick_picture. A candidate qualifies only if it is a real, striking photograph or artwork that " +
			"fits what the reader asked for. Reject product or catalog shots, advertisements, screenshots, " +
			"logos, memes, stock-site watermarked previews, and anything off-brief — search results are " +
			"full of these, and choosing none is a good answer. Trust the description of what an image " +
			"actually looks like over its search title."},
		{Role: "user", Content: "The reader wants: " + wish + "\n\nCandidates:\n" + b.String()},
	})
	if err != nil {
		return dailyPicturePick{}, cost, err
	}
	s.logOneShotProviderUsage(res, modelID)
	cost += res.ListCost
	if len(res.ToolCalls) == 0 {
		return reject("the judge didn't call pick_picture"), cost, nil
	}
	var args struct {
		Choice    int    `json:"choice"`
		Caption   string `json:"caption"`
		Reasoning string `json:"reasoning"`
	}
	if err := json.Unmarshal([]byte(res.ToolCalls[0].Function.Arguments), &args); err != nil {
		return reject("the judge's pick_picture arguments were unparseable"), cost, nil
	}
	if args.Choice < 1 || args.Choice > len(offered) {
		return reject(strings.TrimSpace(args.Reasoning)), cost, nil
	}
	return dailyPicturePick{
		index:     offered[args.Choice-1],
		caption:   strings.TrimSpace(args.Caption),
		reasoning: strings.TrimSpace(args.Reasoning),
	}, cost, nil
}

// dailyVerdictToolDef forces Stage A's diff-judge to answer via a
// structured tool call instead of parseable prose — same pattern as
// tools/finalize_wizard_prompt.go, applied to a judgment call instead of
// a user-facing turn-ending action.
var dailyVerdictToolDef = llm.ToolDef{
	Type: "function",
	Function: llm.ToolFunctionDef{
		Name: "record_verdict",
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"verdict": map[string]interface{}{
					"type": "string",
					"enum": []string{"unchanged", "notable", "normal"},
					"description": "unchanged: today's content says nothing meaningfully new vs yesterday's " +
						"— drop this block from today's edition. notable: today's content is a genuinely " +
						"significant development, a candidate for today's Top Story. normal: today's " +
						"content is real and worth showing, but not standout enough to compete for Top Story.",
				},
				"gist": map[string]interface{}{
					"type": "string",
					"description": "One short sentence summarizing today's content — used only to compare " +
						"this block against others when electing a Top Story, never shown verbatim.",
				},
				"reasoning": map[string]interface{}{
					"type": "string",
					"description": "One short sentence explaining *why* you picked this verdict — e.g. what " +
						"specifically changed, or what specifically didn't. Recorded for later review, never " +
						"shown to the end user.",
				},
			},
			"required": []string{"verdict", "gist", "reasoning"},
		},
	},
}

type dailyVerdict struct {
	Verdict   string
	Gist      string
	Reasoning string
}

// dailyDiffJudge hands the architect model yesterday's and today's full
// block content (not summarized — see the plan doc's Stage A reasoning
// on why a lossy summary would weaken a pairwise wording comparison) and
// returns a structured verdict.
func (s *Server) dailyDiffJudge(reqCtx context.Context, cfg *config.Config, client *llm.Client, modelID, sessionID, title, yesterday, today string) (dailyVerdict, float64, error) {
	messages := []llm.ChatMessage{
		{Role: "system", Content: fmt.Sprintf(prompts.Get().PulsarDaily.DiffJudgeSystem, title)},
		{Role: "user", Content: "Yesterday:\n" + yesterday + "\n\nToday:\n" + today},
	}
	res, err := agent.CompleteOneShot(reqCtx, cfg, client, modelID, agent.OneShotOptions{
		SessionID: sessionID,
		UserAgent: "Polaris/" + s.version,
		Tools:     []llm.ToolDef{dailyVerdictToolDef},
		OnFallback: func(from, to string, err error) {
			log.Warn("pulsar daily: diff-judge spilled providers", "block", title, "from", from, "to", to, "err", err)
		},
	}, messages)
	if err != nil {
		return dailyVerdict{}, 0, err
	}
	s.logOneShotProviderUsage(res, modelID)
	verdict, err := parseDailyVerdict(title, res)
	return verdict, res.ListCost, err
}

// parseDailyVerdict falls back to "normal" (never drops a block outright)
// when the model answers in plain prose instead of calling the mandated
// tool — same "helpful degradation over hard failure" instinct as
// wizardResponse.Answer's fallback for the wizard's own model
// occasionally skipping its required tool call. An unrecognized verdict
// string gets the same treatment. Both coercions are logged (title
// identifies which block) rather than swallowed silently — a model that
// starts consistently skipping the tool call or returning a bogus verdict
// would otherwise be invisible in logs, since every caller's own error
// paths only cover a hard failure, not this kind of quiet degradation.
func parseDailyVerdict(title string, res *agent.OneShotResult) (dailyVerdict, error) {
	if len(res.ToolCalls) == 0 {
		log.Warn("pulsar daily: diff-judge answered in plain prose instead of calling record_verdict — defaulting to normal", "block", title)
		return dailyVerdict{Verdict: "normal", Gist: strings.TrimSpace(res.Text)}, nil
	}
	var args struct {
		Verdict   string `json:"verdict"`
		Gist      string `json:"gist"`
		Reasoning string `json:"reasoning"`
	}
	if err := json.Unmarshal([]byte(res.ToolCalls[0].Function.Arguments), &args); err != nil {
		return dailyVerdict{}, err
	}
	if args.Verdict != "unchanged" && args.Verdict != "notable" && args.Verdict != "normal" {
		log.Warn("pulsar daily: diff-judge returned an unrecognized verdict — defaulting to normal", "block", title, "verdict", args.Verdict)
		args.Verdict = "normal"
	}
	return dailyVerdict{Verdict: args.Verdict, Gist: strings.TrimSpace(args.Gist), Reasoning: strings.TrimSpace(args.Reasoning)}, nil
}

type dailyRankCandidate struct {
	Key   string
	Title string
	Gist  string
}

// dailyElectTopStory is Stage B's ranking pass — given only a one-line
// gist per candidate (not full text, see the plan doc's reasoning on why
// a cross-block comparison wants a cleaner substrate than a pairwise
// diff-judge call does), returns which candidate's key is today's lead.
// Only ever called with at least one candidate (see runDailyPipeline);
// falls back to the first candidate if the model names a key outside the
// given list, rather than electing nothing.
func (s *Server) dailyElectTopStory(reqCtx context.Context, cfg *config.Config, client *llm.Client, modelID, sessionID string, candidates []dailyRankCandidate) (string, string, float64, error) {
	var b strings.Builder
	for _, c := range candidates {
		fmt.Fprintf(&b, "- %s (%s): %s\n", c.Key, c.Title, c.Gist)
	}
	toolDef := llm.ToolDef{
		Type: "function",
		Function: llm.ToolFunctionDef{
			Name: "elect_top_story",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"winner_key": map[string]interface{}{
						"type": "string",
						"description": "The key of whichever candidate is today's single biggest/most " +
							"significant story — must be exactly one of the keys listed.",
					},
					"reasoning": map[string]interface{}{
						"type": "string",
						"description": "One short sentence explaining why this candidate beat the others. " +
							"Recorded for later review, never shown to the end user.",
					},
				},
				"required": []string{"winner_key", "reasoning"},
			},
		},
	}
	messages := []llm.ChatMessage{
		{Role: "system", Content: prompts.Get().PulsarDaily.TopStoryElectorSystem},
		{Role: "user", Content: b.String()},
	}
	res, err := agent.CompleteOneShot(reqCtx, cfg, client, modelID, agent.OneShotOptions{
		SessionID: sessionID,
		UserAgent: "Polaris/" + s.version,
		Tools:     []llm.ToolDef{toolDef},
		OnFallback: func(from, to string, err error) {
			log.Warn("pulsar daily: top-story ranking spilled providers", "from", from, "to", to, "err", err)
		},
	}, messages)
	if err != nil {
		return "", "", 0, err
	}
	s.logOneShotProviderUsage(res, modelID)
	if len(res.ToolCalls) == 0 {
		log.Warn("pulsar daily: top-story ranking answered in plain prose instead of calling elect_top_story — defaulting to the first candidate", "fallback_key", candidates[0].Key)
		return candidates[0].Key, "", res.ListCost, nil
	}
	var args struct {
		WinnerKey string `json:"winner_key"`
		Reasoning string `json:"reasoning"`
	}
	if err := json.Unmarshal([]byte(res.ToolCalls[0].Function.Arguments), &args); err != nil {
		log.Warn("pulsar daily: top-story ranking returned unparseable tool-call arguments — defaulting to the first candidate", "err", err, "fallback_key", candidates[0].Key)
		return candidates[0].Key, "", res.ListCost, nil
	}
	for _, c := range candidates {
		if c.Key == args.WinnerKey {
			return args.WinnerKey, strings.TrimSpace(args.Reasoning), res.ListCost, nil
		}
	}
	log.Warn("pulsar daily: top-story ranking named a winner_key outside the candidate list — defaulting to the first candidate", "winner_key", args.WinnerKey, "fallback_key", candidates[0].Key)
	return candidates[0].Key, "", res.ListCost, nil
}

// isDailyDue mirrors isRoutineDue but for the Daily singleton, which only
// ever has one schedule shape (daily, at time_of_day) — see the plan
// doc's "Storage is deliberately not routine-shaped". CreatedAt is the
// same "never generated yet" baseline pulsar_routines.CreatedAt is for a
// routine that's never fired — see that field's doc comment for the bug
// this avoids (an immediate fire on save if today's time-of-day already
// passed).
func isDailyDue(c *store.PulsarDailyConfig, now time.Time) bool {
	if !c.Enabled {
		return false
	}
	hour, minute, ok := parseTimeOfDay(c.TimeOfDay)
	if !ok {
		return false
	}
	scheduled := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, now.Location())
	if scheduled.After(now) {
		scheduled = scheduled.AddDate(0, 0, -1)
	}
	baseline := c.CreatedAt
	if c.LastGeneratedAt != nil {
		baseline = *c.LastGeneratedAt
	}
	return baseline.Before(scheduled)
}

// runDailyPipelineRecovered wraps runDailyPipeline with the same panic
// recovery and shutdown-drain registration firePulseRecovered/firePulse
// use — this runs in its own goroutine outside any call stack net/http
// recovers, and a pipeline running during a restart's drain window is
// otherwise invisible to WaitForActiveTurns.
func (s *Server) runDailyPipelineRecovered() {
	if !s.TryStartTurn() {
		log.Warn("skipping pulsar daily run — server is restarting")
		return
	}
	defer s.FinishTurn()
	defer func() {
		if rec := recover(); rec != nil {
			log.Error("panic running pulsar daily pipeline", "panic", rec)
		}
	}()
	s.runDailyPipeline(context.Background())
}

// startDailyGenerationIfIdle starts a Daily generation run unless one is
// already in flight, returning false (a no-op) in that case. This is the
// one place either trigger for a Daily run — the scheduler's own
// once-a-minute due-check and handleGenerateDailyNow's manual "Generate
// now" button — is allowed to actually start runDailyPipelineRecovered,
// sharing dailyGenerationRunning's CAS between them. Without a single
// shared guard, a manual click landing in the same instant the scheduler
// decides today's edition is due would start two concurrent
// runDailyPipeline runs: doubled LLM spend, and two runs racing to
// UpsertDailyEdition/UpsertDailyBlockTrace (both last-write-wins, keyed
// by date) for the same date, producing an edition whose blocks don't
// consistently reflect either run alone.
func (s *Server) startDailyGenerationIfIdle() bool {
	if !s.dailyGenerationRunning.CompareAndSwap(false, true) {
		return false
	}
	go func() {
		defer s.dailyGenerationRunning.Store(false)
		s.runDailyPipelineRecovered()
	}()
	return true
}

// dailyBlockSem bounds how many Stage A blocks generate concurrently at
// once, shared across every call to runDailyPipeline (a package-level
// var, not local to it, the same reasoning pulsar_scheduler.go's
// pulsarRoutineSem gives for its own cap). The registry's fixed block set
// is small, but store.PulsarDailyConfig.CustomBlocks lets a user add an
// arbitrary number of "general purpose" blocks, and nothing else caps how
// many concurrent agent.Run/LLM calls one edition's Stage A can produce.
var dailyBlockSem = make(chan struct{}, 4)

// runDailyPipeline runs Stage A-D once — see the plan doc's "Generation
// pipeline" for the full staged design. Meant to be called from the
// scheduler when isDailyDue reports true; also safe to call for a manual
// re-trigger (UpsertDailyEdition overwrites rather than duplicates).
func (s *Server) runDailyPipeline(reqCtx context.Context) {
	cfg := s.liveConfig()
	cfgRow, err := s.db.GetDailyConfig()
	if err != nil {
		log.Warn("pulsar daily: loading config failed, skipping run", "err", err)
		return
	}

	// Recorded before generating, not after — same reasoning as
	// firePulse's identical ordering (see SetPulsarRoutineLastRun's doc
	// comment): a real, observed race without this. Stage A-D can take
	// several minutes (a handful of web_search-backed agent.Run calls),
	// comfortably longer than the scheduler's once-a-minute tick — every
	// tick that lands before Stage D finishes re-evaluates isDailyDue
	// against a still-nil last_generated_at and fires a second concurrent
	// pipeline for the same day. Setting this first closes that window,
	// at the cost of the same accepted tradeoff pulses already make: a
	// crash mid-generation loses that day's run rather than retrying it.
	if err := s.db.SetDailyLastGenerated(time.Now().UTC().Format("2006-01-02 15:04:05")); err != nil {
		log.Warn("pulsar daily: recording last_generated_at failed, skipping this run", "err", err)
		return
	}

	// Date in the operator's zone: at 7pm Eastern it is already tomorrow in UTC.
	today := tz.Now().Format("2006-01-02")
	location := cfg.DefaultLocation

	writerClient := dailyClient(cfg, cfgRow.WriterModel)
	architectClient := dailyClient(cfg, cfgRow.ArchitectModel)
	writerModelID := cfg.ModelByID(cfgRow.WriterModel).ID
	architectModelID := cfg.ModelByID(cfgRow.ArchitectModel).ID
	// Edition-scoped session for the Go header: every block, ranking,
	// and elaboration call in this generation shares one conversation.
	sessionID := "pulsar-daily-" + today

	enabled := map[string]bool{}
	for _, k := range cfgRow.EnabledBlocks {
		enabled[k] = true
	}

	// blockSpecs is dailyBlockRegistry plus one dailyBlockCustom spec per
	// user-authored block — see store.PulsarDailyConfig.CustomBlocks' doc
	// comment for why a custom block has no separate enabled_blocks entry
	// (existing in the list already means "run it"). Always Watch: true —
	// a "general purpose" block behaves like the closest fixed analogue
	// (Headlines/Trending/Local), diffable and eligible for Top Story,
	// not a fixed daily pick. This is also the mechanism for anyone
	// wanting a topic-specific vertical (tech, business, a hobby, ...) —
	// a fixed "Tech & Science" registry entry existed here in v1 but was
	// removed as too narrow/one-user-specific once custom blocks made it
	// redundant: add a custom block with the topic in its instructions
	// instead of a code-level special case.
	blockSpecs := make([]dailyBlockSpec, 0, len(dailyBlockRegistry)+len(cfgRow.CustomBlocks))
	blockSpecs = append(blockSpecs, dailyBlockRegistry...)
	for _, cb := range cfgRow.CustomBlocks {
		blockSpecs = append(blockSpecs, dailyBlockSpec{
			Key: cb.Key, Title: cb.Title, Kind: dailyBlockCustom, Watch: true, CustomTask: cb.Instructions,
		})
	}

	// First-ever day (or a gap since the last real edition — see
	// LatestDailyEdition's doc comment) has no "yesterday" to diff
	// against: every Watch block's verdict defaults to "notable" rather
	// than the diff-judge call being skipped or erroring, per the plan
	// doc's "First-ever day" note.
	yesterday, err := s.db.LatestDailyEdition(today)
	hasYesterday := err == nil
	if err != nil && !errors.Is(err, store.ErrDailyEditionNotFound) {
		log.Warn("pulsar daily: loading yesterday's edition failed, treating as first-ever day", "err", err)
	}
	yesterdayByKey := map[string]store.PulsarDailyBlock{}
	if hasYesterday {
		for _, b := range yesterday.Blocks {
			yesterdayByKey[b.Key] = b
		}
	}

	// Stage A — every enabled block fires as its own goroutine, so one
	// slow research block (a real web_search call, 10-30s) doesn't delay
	// every other block's generation. Barrier is the WaitGroup below —
	// the one point parallelism has to stop, since Stage B's ranking
	// needs every surviving candidate at once.
	type stageAResult struct {
		spec     dailyBlockSpec
		content  string
		gist     string
		verdict  string // "" for a non-Watch block: always renders, no verdict.
		imageURL string
		costUSD  float64
		chart    *tools.ChartSpec
		// items is non-empty only for a list-shaped block (headlines/
		// trending/custom) whose agent.Run called finalize_daily_items —
		// see dailyBlockWantsItems.
		items []store.PulsarDailyBlockItem
	}
	results := make([]*stageAResult, len(blockSpecs))
	var wg sync.WaitGroup
	for i, spec := range blockSpecs {
		// A custom block's presence in the list already means "enabled" —
		// only a fixed registry block is gated on the enabled_blocks
		// checkbox list.
		if spec.Kind != dailyBlockCustom && !enabled[spec.Key] {
			continue
		}
		wg.Add(1)
		go func(i int, spec dailyBlockSpec) {
			// dailyBlockSem bounds how many blocks actually generate at
			// once — the fixed registry set is small, but a user can add
			// an arbitrary number of custom blocks, and nothing else caps
			// how many concurrent agent.Run/LLM calls one edition's Stage A
			// can produce. Acquired inside the goroutine, not before the
			// `go` statement above, so every block is still queued
			// immediately and its wg.Add(1)/Done() pair always matches
			// regardless of how long it waits for a free slot.
			dailyBlockSem <- struct{}{}
			defer func() { <-dailyBlockSem }()
			defer wg.Done()
			defer func() {
				if rec := recover(); rec != nil {
					log.Error("panic generating pulsar daily block", "block", spec.Key, "panic", rec)
				}
			}()
			r := s.generateOneDailyBlock(reqCtx, today, cfg, writerClient, architectClient, writerModelID, architectModelID, sessionID, spec, location, cfgRow.WeatherLocation, cfgRow.SportsTeams, cfgRow.CustomInstructions, yesterdayByKey, hasYesterday)
			if r != nil {
				results[i] = &stageAResult{spec: spec, content: r.content, gist: r.gist, verdict: r.verdict, imageURL: r.imageURL, costUSD: r.costUSD, chart: r.chart, items: r.items}
			}
		}(i, spec)
	}
	wg.Wait()

	// totalCost accumulates every LLM call across every stage — Stage A's
	// block generation and diff-judge calls (already summed into each
	// stageAResult.costUSD), Stage B's ranking call, and Stage C's
	// elaboration — into what the frontend shows as this edition's real
	// cost. See store.PulsarDailyEdition.CostUSD.
	var totalCost float64
	for _, r := range results {
		if r != nil {
			totalCost += r.costUSD
		}
	}

	// Stage B — elect a Top Story from whichever Watch blocks came back
	// "notable". No fallback if none did (see the plan doc's "Resolved:
	// no Top Story fallback") — the page just leads with whichever
	// fresh-pick block falls first in the masonry flow.
	var candidates []dailyRankCandidate
	for _, r := range results {
		if r != nil && r.verdict == "notable" {
			candidates = append(candidates, dailyRankCandidate{Key: r.spec.Key, Title: r.spec.Title, Gist: r.gist})
		}
	}
	topStoryKey := ""
	topStoryReasoning := ""
	if len(candidates) > 0 {
		key, reasoning, rankCost, err := s.dailyElectTopStory(reqCtx, cfg, architectClient, architectModelID, sessionID, candidates)
		totalCost += rankCost
		if err != nil {
			log.Warn("pulsar daily: stage B ranking failed, no top story today", "err", err)
		} else {
			topStoryKey = key
			topStoryReasoning = reasoning
		}
	}

	// Stage C — the elected block alone gets a deeper elaboration pass.
	var topStory *store.PulsarDailyBlock
	var blocks []store.PulsarDailyBlock
	for _, r := range results {
		if r == nil || r.verdict == "unchanged" {
			continue // dropped — either a genuinely quiet Watch block, or a hard generation failure (see generateOneDailyBlock).
		}
		var chartJSON json.RawMessage
		if r.chart != nil {
			if b, err := json.Marshal(r.chart); err != nil {
				log.Warn("pulsar daily: encoding block chart failed, dropping it", "block", r.spec.Key, "err", err)
			} else {
				chartJSON = b
			}
		}
		if r.spec.Key == topStoryKey {
			// A list-shaped block (headlines/trending/custom) has no
			// single "the story" to deepen — Stage C elaborates whichever
			// item the model itself ordered first (see
			// finalize_daily_items.yaml's "most significant first"), not
			// the whole digest. Elaborating a multi-item digest wholesale
			// was the actual root cause of the "massive Top Story" bug:
			// this instruction is written for a single narrative, so
			// applying it to a list just made every item in the list
			// longer.
			elabTitle, elabQuick := r.spec.Title, r.content
			if len(r.items) > 0 {
				elabTitle, elabQuick = r.items[0].Title, r.items[0].Summary
			}
			elaborated, elabChart, elabImageURL, elabCost, err := s.generateDailyElaboration(reqCtx, cfg, writerClient, writerModelID, sessionID, elabTitle, elabQuick, location)
			totalCost += elabCost
			content := elabQuick
			topStoryImageURL := r.imageURL
			if err != nil {
				log.Warn("pulsar daily: stage C elaboration failed, using the quick version", "block", r.spec.Key, "err", err)
			} else {
				content = elaborated
				// Stage C's own code_exec/show call (if any) supersedes
				// whatever Stage A produced — the elaboration is the deeper,
				// later pass on the same story, so its chart/image is the
				// more considered one when both exist.
				if elabChart != nil {
					chartJSON = nil
					if b, err := json.Marshal(elabChart); err != nil {
						log.Warn("pulsar daily: encoding top story elaboration chart failed, dropping it", "block", r.spec.Key, "err", err)
					} else {
						chartJSON = b
					}
				}
				if elabImageURL != "" {
					topStoryImageURL = elabImageURL
				}
			}
			// topStoryBlockKey is a fixed literal, not r.spec.Key, only
			// when this block is itemized — see below, where the same
			// block also gets its own regular card in `blocks` under its
			// real key. Two entries sharing one Key would collide in the
			// frontend's keyed masonry list (`{#each ... (block.key)}`)
			// and in tomorrow's yesterdayByKey lookup. A non-itemized
			// winner keeps exactly today's behavior: one entry, its own
			// real key, nothing separate to duplicate.
			topStoryBlockKey := r.spec.Key
			if len(r.items) > 0 {
				topStoryBlockKey = "top_story"
			}
			topStory = &store.PulsarDailyBlock{Key: topStoryBlockKey, Title: elabTitle, Content: content, Gist: r.gist, IsTopStory: true, Chart: chartJSON, ImageURL: topStoryImageURL}
			if err := s.db.UpdateDailyBlockTraceOutcome(today, r.spec.Key, true, true, topStoryReasoning, content, elabCost); err != nil {
				log.Warn("pulsar daily: recording top story trace outcome failed", "block", r.spec.Key, "err", err)
			}
			// Front-page tease, section still has it — the parent block's
			// own card renders normally with every item intact (including
			// the one just promoted above), same as any other day it
			// didn't win Top Story. Skipped for a non-itemized winner:
			// its whole content just became the Top Story, nothing left
			// to show separately.
			if len(r.items) > 0 {
				blocks = append(blocks, store.PulsarDailyBlock{Key: r.spec.Key, Title: r.spec.Title, Content: r.content, Gist: r.gist, ImageURL: r.imageURL, Chart: chartJSON, Items: r.items})
			}
			continue
		}
		blocks = append(blocks, store.PulsarDailyBlock{Key: r.spec.Key, Title: r.spec.Title, Content: r.content, Gist: r.gist, ImageURL: r.imageURL, Chart: chartJSON, Items: r.items})
		if err := s.db.UpdateDailyBlockTraceOutcome(today, r.spec.Key, true, false, "", "", 0); err != nil {
			log.Warn("pulsar daily: recording block trace outcome failed", "block", r.spec.Key, "err", err)
		}
	}

	// Stage D — assemble (Top Story first, if any) and persist.
	var edition []store.PulsarDailyBlock
	if topStory != nil {
		edition = append(edition, *topStory)
	}
	edition = append(edition, blocks...)

	if len(edition) < dailyMinBlockCount {
		log.Warn("pulsar daily: only got blocks below the minimum floor, showing a degraded notice instead", "got", len(edition), "min", dailyMinBlockCount)
		edition = []store.PulsarDailyBlock{{
			Key:     "notice",
			Title:   "Today's edition is running light",
			Content: "Something went wrong generating most of today's blocks — check the server logs. This isn't a quiet news day, it's an actual failure.",
		}}
	}

	if err := s.db.UpsertDailyEdition(today, edition, totalCost); err != nil {
		log.Warn("pulsar daily: persisting edition failed", "err", err)
		return
	}
	log.Info("pulsar daily: edition generated", "date", today, "blocks", len(edition), "top_story", topStoryKey != "", "cost_usd", totalCost)
}

type dailyGeneratedBlock struct {
	content  string
	gist     string
	verdict  string
	imageURL string
	// diffReasoning is the diff-judge's own explanation for its verdict —
	// recorded to pulsar_daily_trace, never shown to the end user.
	diffReasoning string
	// chart carries weather's structured forecast (setWeatherChart) through
	// to the frontend so the Daily card can render the same rich strip a
	// normal chat turn's weather tool gets, instead of the plain-prose
	// fallback direct-dispatch blocks otherwise get stuck with.
	chart *tools.ChartSpec
	// costUSD accumulates every LLM call this block's generation made —
	// its own content-generation call plus (for a Watch block) the
	// diff-judge call — so runDailyPipeline can sum a real total for the
	// whole edition. Direct tool dispatches (Weather) and image_search
	// itself cost nothing here; only the LLM calls do.
	costUSD float64
	// items is non-empty only for a list-shaped block whose agent.Run
	// called finalize_daily_items — see dailyBlockWantsItems.
	items []store.PulsarDailyBlockItem
}

// dailyBlockWantsItems reports whether a block's generation should offer
// finalize_daily_items — true for every block that's structurally a list
// of distinct stories (headlines, trending, and any user-authored custom
// block), false for a single-place/single-team narrative (local, sports)
// or anything that isn't a research/custom block at all. This is the one
// place that decision lives; a new list-shaped registry block only needs
// adding here, not touched at every call site.
func dailyBlockWantsItems(spec dailyBlockSpec) bool {
	if spec.Kind == dailyBlockCustom {
		return true
	}
	return spec.Key == "headlines" || spec.Key == "trending"
}

// dailyBlockLocation picks which location a dailyBlockDirect block's tool
// context gets — every block except Weather uses the shared location
// (config.yaml's default_location); Weather alone can override it via
// store.PulsarDailyConfig.WeatherLocation, since it's the one block with
// no LLM-authored task text for CustomInstructions' "append a steering
// sentence" mechanism to attach to. Empty weatherLocation means "no
// override configured", not "explicitly use empty" — same fallback shape
// tools.Context.ResolveLocation already uses everywhere else.
func dailyBlockLocation(blockKey, location, weatherLocation string) string {
	if blockKey == "weather" && weatherLocation != "" {
		return weatherLocation
	}
	return location
}

// generateOneDailyBlock produces one block's content and, for a Watch
// block, its diff-judge verdict — the single unit of work each Stage A
// goroutine runs. Returns nil on a hard generation failure, which
// runDailyPipeline's Stage D treats identically to an "unchanged"
// verdict (see the plan doc: "unchanged verdicts and hard generation
// failures both drop out here — same bucket, since both mean 'nothing
// to show'").
func (s *Server) generateOneDailyBlock(reqCtx context.Context, today string, cfg *config.Config, writerClient, architectClient *llm.Client, writerModelID, architectModelID, sessionID string, spec dailyBlockSpec, location, weatherLocation, sportsTeams string, customInstructions map[string]string, yesterdayByKey map[string]store.PulsarDailyBlock, hasYesterday bool) *dailyGeneratedBlock {
	var content string
	var imageURL string
	var cost float64
	var err error
	var chart *tools.ChartSpec
	var items []store.PulsarDailyBlockItem
	custom := customInstructions[spec.Key]

	switch spec.Kind {
	case dailyBlockDirect:
		if spec.Key == "picture_of_day" {
			ctx := s.newDailyToolContext(reqCtx, writerClient, cfg, location, false, writerModelID, sessionID)
			content, imageURL, cost, err = s.generateDailyPictureBlock(reqCtx, cfg, writerClient, writerModelID, sessionID, ctx, custom)
		} else {
			ctx := s.newDailyToolContext(reqCtx, writerClient, cfg, dailyBlockLocation(spec.Key, location, weatherLocation), false, writerModelID, sessionID)
			// Weather asks for a full week, not handleWeather's normal
			// 3-day chat default — a Daily edition is read once a day, not
			// mid-conversation, so the wider range chart is worth more here
			// than it would be as a chat reply. 7 is also Open-Meteo's own
			// forecast_days cap (see weather.go's ForecastDays validation).
			dispatchArgs := "{}"
			if spec.Key == "weather" {
				dispatchArgs = `{"forecast_days":7}`
			}
			content = tools.Dispatch(spec.Key, dispatchArgs, ctx, "pulsar-daily-"+spec.Key)
			if strings.HasPrefix(content, "error:") {
				err = fmt.Errorf("%s", content)
			}
			chart = ctx.ChartSnapshot()
			if spec.Key == "weather" && chart != nil {
				content = tools.TrimWeatherForecastSection(content)
			}
		}
	case dailyBlockPick:
		history, historyErr := s.db.AllDailyBlockContents(spec.Key, dailyPickHistoryCap)
		if historyErr != nil {
			log.Warn("pulsar daily: loading pick history failed, proceeding without it", "block", spec.Key, "err", historyErr)
		}
		content, cost, err = s.generateDailyPickBlock(reqCtx, cfg, writerClient, writerModelID, sessionID, spec.Key, custom, history)
	case dailyBlockResearch:
		var task string
		task, err = dailyResearchTaskFor(spec.Key, location, sportsTeams, custom)
		if err == nil {
			content, items, chart, imageURL, cost, err = s.generateDailyResearchBlock(reqCtx, cfg, writerClient, writerModelID, sessionID, task, location, dailyBlockWantsItems(spec))
		}
	case dailyBlockCustom:
		content, items, chart, imageURL, cost, err = s.generateDailyResearchBlock(reqCtx, cfg, writerClient, writerModelID, sessionID, spec.CustomTask+dailyItemsInstruction, location, dailyBlockWantsItems(spec))
	}

	// traceErr carries a hard-failure's error text into the trace row
	// below even when this function returns nil — previously that detail
	// only ever existed in the log.Warn line a few lines down, gone the
	// moment the log rotated. writeTrace is called from every return
	// point in this function so a dropped/failed block still leaves a
	// real, queryable record (see pulsar_daily_trace's schema comment).
	writeTrace := func(g *dailyGeneratedBlock, traceErr string) {
		t := store.PulsarDailyBlockTrace{
			EditionDate:   today,
			BlockKey:      spec.Key,
			Title:         spec.Title,
			StageAContent: content,
			Error:         traceErr,
			CostUSD:       cost,
		}
		if g != nil {
			t.Verdict = g.verdict
			t.Gist = g.gist
			t.DiffReasoning = g.diffReasoning
			t.CostUSD = g.costUSD
		}
		if err := s.db.UpsertDailyBlockTrace(t); err != nil {
			log.Warn("pulsar daily: recording block trace failed", "block", spec.Key, "err", err)
		}
	}

	if err != nil {
		log.Warn("pulsar daily: block generation failed", "block", spec.Key, "err", err)
		writeTrace(nil, err.Error())
		return nil
	}
	if spec.Key == "sports" && strings.TrimSpace(content) == dailySportsNoGamesMarker {
		writeTrace(nil, "") // legitimate empty state, not a failure — see spec's Watch doc comment.
		return nil
	}

	if !spec.Watch {
		g := &dailyGeneratedBlock{content: content, imageURL: imageURL, costUSD: cost, chart: chart, items: items}
		writeTrace(g, "")
		return g
	}

	yesterdayBlock, ok := yesterdayByKey[spec.Key]
	if !hasYesterday || !ok {
		// No prior content to diff against — treat as notable rather
		// than skipping the diff-judge call silently, per the plan
		// doc's "First-ever day" note.
		g := &dailyGeneratedBlock{content: content, gist: content, verdict: "notable", costUSD: cost, chart: chart, imageURL: imageURL, items: items}
		writeTrace(g, "")
		return g
	}

	verdict, verdictCost, err := s.dailyDiffJudge(reqCtx, cfg, architectClient, architectModelID, sessionID, spec.Title, yesterdayBlock.Content, content)
	if err != nil {
		log.Warn("pulsar daily: diff-judge failed, treating block as normal", "block", spec.Key, "err", err)
		g := &dailyGeneratedBlock{content: content, gist: content, verdict: "normal", costUSD: cost, chart: chart, imageURL: imageURL, items: items}
		writeTrace(g, "")
		return g
	}
	g := &dailyGeneratedBlock{
		content:       content,
		gist:          verdict.Gist,
		verdict:       verdict.Verdict,
		diffReasoning: verdict.Reasoning,
		costUSD:       cost + verdictCost,
		chart:         chart,
		imageURL:      imageURL,
		items:         items,
	}
	writeTrace(g, "")
	return g
}
