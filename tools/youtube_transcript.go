// youtube_transcript fetches a YouTube video's caption track and returns
// it as plain text, for research questions that link to a video instead
// of an article. No official API key needed and no OAuth: YouTube's Data
// API v3 caption download endpoint only works for videos you own, so
// (like every other "free youtube transcript" tool) this reads the same
// caption data the watch page itself loads.
//
// This used to do that by hand — fetch the watch page, pull the caption
// track list out of its embedded ytInitialPlayerResponse JSON, then GET
// that track's timedtext endpoint directly with a plain net/http client.
// That stopped working: YouTube now gates the timedtext endpoint behind a
// "PO Token" (proof-of-origin) check for requests that don't look like a
// real browser session, and instead of an error it returns a *valid*
// `200 OK` with `Content-Length: 0` — no signal to react to, just silent
// empty output, which surfaced as a confusing "unexpected end of JSON
// input" error with no indication anything upstream had changed.
// Confirmed live from two unrelated networks (the potato and a laptop on
// a residential connection) that this is a global YouTube change, not an
// IP-reputation problem specific to either host.
//
// Shelling out to yt-dlp instead of hand-rolling the HTTP calls is a
// deliberate dependency tradeoff: yt-dlp is actively maintained against
// exactly this kind of anti-bot change (it rotates through several
// client-impersonation strategies YouTube hasn't closed off yet), where a
// bespoke implementation here would need to be re-fixed by hand every
// time YouTube adjusts its defenses again. This is the first external
// binary dependency anywhere in tools/ — see README's "Docker install"
// and bare-metal setup instructions for how it gets installed on either
// deployment model. checkYtDlpAvailable degrades this to a clear,
// actionable error instead of a crash when it's missing, same pattern as
// the Books tool's Hardcover-token-expiry fallback.
//
// 2026-09: yt-dlp's *default* client impersonation (the plain "web"
// client, i.e. no --extractor-args at all) started tripping YouTube's
// "Sign in to confirm you're not a bot" interstitial on most videos, even
// with a fully current yt-dlp — this is a server-side YouTube policy
// change, not a stale-binary problem, and re-running with a newer yt-dlp
// alone does not fix it. Confirmed live (both against the exact video
// that surfaced this and against unrelated videos): pinning
// --extractor-args "youtube:player_client=web_embedded" — impersonating
// the client an <iframe> embed uses, rather than the regular watch-page
// client — reliably avoids that check today, for both manually-uploaded
// and auto-generated caption tracks. --ignore-no-formats-error is
// required alongside it: yt-dlp's -j/--skip-download still tries to
// resolve a downloadable video format even though nothing here ever
// downloads one, and the web_embedded client only ever exposes
// thumbnail-image "formats", which would otherwise make every single
// call exit non-zero before printing the JSON this needs. The one known
// gap: a video with embedding disabled by its owner (mostly major-label
// music videos) fails this client entirely with "Video unavailable" —
// confirmed live against several such videos that no other
// impersonated client (tried: web, web_safari, web_creator, web_music,
// android, android_vr, ios, mweb, tv, tv_downgraded, tv_simply,
// visionos) recovers caption data for those either, since embedding
// them at all is the thing YouTube is actually blocking, independent of
// the bot check — that's a real, accepted limitation of the
// no-cookies approach this tool uses, not a bug in this fix.
//
// 2026-10: the next real-world failure wasn't a bot check at all — it was
// HTTP 429 on the *subtitle download* (the info call kept working) whenever
// several threads asked for transcripts at once. Reproduced live on the
// potato: four concurrent fetches → two 429s, and the 429 then outlived the
// burst, so even a spaced-out retry seconds later failed on its first
// request, while the same video fetched alone after a pause succeeded. So
// this is a per-IP rate limit with a cooldown tail, not a missing-cookie
// problem, and every failed attempt prolongs it. fetchYouTubeTranscript now
// (1) runs one fetch at a time process-wide, with a minimum gap between
// them, (2) retries a 429 with backoff instead of surfacing it, and (3)
// caches successes briefly so N threads asking about the same video cost one
// fetch. Cookies were deliberately not added: they don't address a rate
// limit, and a logged-in session scraped this way risks the account itself.
//
// The remaining gap — a block that outlasts the retries, or an embed-
// disabled video — is covered by an opt-in provider="tavily" argument (see
// fetchYouTubeTranscriptViaTavily), deliberately *not* an automatic
// fallback: the model has to ask for it, so a paid credit is only ever
// spent on purpose, and never to re-confirm that a video has no captions.
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"polaris/llm"
)

var youtubeTranscriptDef = llm.ToolDef{
	Type: "function",
	Function: llm.ToolFunctionDef{
		Name: "youtube_transcript",
		// Description is populated at call time by Defs()/AllDefs() from
		// tools/descriptions/youtube_transcript.yaml — see tools/catalog.go.
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"url": map[string]interface{}{
					"type":        "string",
					"description": "A YouTube video URL or bare 11-character video ID.",
				},
				"provider": map[string]interface{}{
					"type": "string",
					"enum": []string{"tavily"},
					"description": "Leave unset by default. Set to \"tavily\" ONLY after a default call failed because YouTube blocked or rate-limited the fetch (the error will say so) and the transcript is genuinely needed — it spends a paid, capped Tavily credit " +
						"and also works for videos the default method can't reach at all. Never set it for a video that has no captions.",
				},
			},
			"required": []string{"url"},
		},
	},
}

func init() { Register("youtube_transcript", handleYouTubeTranscript) }

func handleYouTubeTranscript(argsJSON string, ctx *Context, callID string) string {
	var args struct {
		URL      string `json:"url"`
		Provider string `json:"provider"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return emitToolError(ctx, "youtube_transcript", nil, "error: "+err.Error(), callID)
	}
	if args.URL == "" {
		return emitToolError(ctx, "youtube_transcript", map[string]interface{}{"url": args.URL}, "error: url is required", callID)
	}
	if args.Provider != "" && args.Provider != "tavily" {
		return emitToolError(ctx, "youtube_transcript", map[string]interface{}{"url": args.URL, "provider": args.Provider}, `error: unknown provider (only "tavily" is supported; omit provider for the default method)`, callID)
	}

	videoID, err := extractYouTubeID(args.URL)
	if err != nil {
		ctx.Emit("tool_call", map[string]interface{}{"tool": "youtube_transcript", "args": map[string]interface{}{"url": args.URL}, "call_id": callID})
		result := "error: " + err.Error()
		ctx.Emit("tool_result", map[string]interface{}{"tool": "youtube_transcript", "result": result, "call_id": callID})
		return result
	}
	watchURL := youtubeWatchBaseURL + videoID

	ctx.Emit("tool_call", map[string]interface{}{
		"tool":    "youtube_transcript",
		"args":    map[string]interface{}{"url": watchURL},
		"call_id": callID,
	})

	var title, transcript string
	if args.Provider == "tavily" {
		title, transcript, err = fetchYouTubeTranscriptViaTavily(ctx, videoID)
	} else {
		title, transcript, err = fetchYouTubeTranscript(ctx.Ctx, videoID)
	}
	if err != nil {
		log.Warn("youtube_transcript failed", "video_id", videoID, "provider", args.Provider, "err", err)
		result := "error: " + err.Error()
		// Only offer Tavily when the failure could be YouTube blocking us
		// rather than the video genuinely having no transcript — spending a
		// paid credit to confirm "no captions" would be pure waste, and the
		// model reads this text literally, so it must not be nudged there.
		if args.Provider == "" && ctx.Tavily != nil && !errors.Is(err, errNoCaptions) {
			result += ` — this may be YouTube blocking this server, not a missing transcript. If you still need it, call youtube_transcript again with provider="tavily" (spends one paid, capped Tavily credit).`
		}
		ctx.Emit("tool_result", map[string]interface{}{"tool": "youtube_transcript", "result": result, "call_id": callID})
		return result
	}

	log.Info("youtube_transcript", "video_id", videoID, "title", title, "chars", len(transcript))
	ctx.AddCitation(Citation{Title: title, URL: watchURL})
	// A full real transcript, same "worth checking a claim against" bar
	// web_read's own AddEvidence call applies — see its doc comment and
	// reference_lookup.go's matching addition.
	ctx.AddEvidence(watchURL, transcript)
	ctx.Emit("tool_result", map[string]interface{}{
		"tool":      "youtube_transcript",
		"result":    transcript,
		"citations": ctx.CitationsSnapshot(),
		"call_id":   callID,
	})
	return transcript
}

// youtubeWatchBaseURL builds the URL used for the citation this tool
// attaches — not fetched directly anymore (yt-dlp resolves the video
// itself from the bare ID), but kept as the canonical link shown to the
// user, same as before.
const youtubeWatchBaseURL = "https://www.youtube.com/watch?v="

// youtubeIDPattern matches a bare video ID on its own, and is also used to
// validate an ID pulled out of a URL — YouTube IDs are always exactly 11
// URL-safe base64-alphabet characters.
var youtubeIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

// youtubePathIDPattern catches every URL shape that puts the ID directly
// in the path rather than a query param: youtu.be/<id>, /shorts/<id>,
// /embed/<id>, /live/<id>.
var youtubePathIDPattern = regexp.MustCompile(`(?:youtu\.be/|/shorts/|/embed/|/live/)([A-Za-z0-9_-]{11})`)

// extractYouTubeID accepts a full YouTube URL in any of its common forms,
// or a bare 11-character video ID, and returns just the ID.
func extractYouTubeID(input string) (string, error) {
	trimmed := strings.TrimSpace(input)
	if youtubeIDPattern.MatchString(trimmed) {
		return trimmed, nil
	}

	if u, err := url.Parse(trimmed); err == nil {
		if v := u.Query().Get("v"); youtubeIDPattern.MatchString(v) {
			return v, nil
		}
	}

	if m := youtubePathIDPattern.FindStringSubmatch(trimmed); m != nil {
		return m[1], nil
	}

	return "", fmt.Errorf("couldn't find a YouTube video ID in %q", input)
}

// ytDlpPath is a var (not a const) so tests can point it at a stub script
// instead of a real yt-dlp binary — same pattern as youtubeWatchBaseURL
// used to be for an httptest server.
var ytDlpPath = "yt-dlp"

// ytDlpJSRuntime names the JS runtime yt-dlp solves YouTube's "n challenge"
// with. yt-dlp only auto-enables deno, which has no musl build for the
// Alpine image, so node is installed there and must be opted into
// explicitly — without it every call fails with "n challenge solving
// failed" (live, 2026-10). The solver scripts themselves ship in the
// yt-dlp-ejs pip package (the Dockerfile's `yt-dlp[default]`). If node is
// missing (bare-metal dev) yt-dlp just warns and carries on as before.
const ytDlpJSRuntime = "node"

// ytDlpTimeout bounds each of the two yt-dlp invocations below. 60s because
// every call now also spawns node to solve YouTube's n challenge (see
// ytDlpJSRuntime), which on the potato's Cortex-A53 is an estimated few
// seconds of CPU per call on top of a possibly slow network — the old 30s
// predates the solver and left little headroom. Nothing is downloaded
// (--skip-download), so a longer ceiling costs nothing on the happy path.
const ytDlpTimeout = 60 * time.Second

// ytDlpInfo is the subset of `yt-dlp -j`'s dump-json output this needs.
// subtitles is manually-uploaded tracks; automatic_captions is YouTube's
// own ASR output plus, for popular videos, dozens of auto-*translated*
// languages — deliberately not requested in bulk (see pickYtDlpLanguage),
// since downloading every one of those would be slow and mostly useless.
type ytDlpInfo struct {
	Title             string                      `json:"title"`
	Subtitles         map[string][]ytDlpSubFormat `json:"subtitles"`
	AutomaticCaptions map[string][]ytDlpSubFormat `json:"automatic_captions"`
}

type ytDlpSubFormat struct {
	Ext string `json:"ext"`
}

// fetchYouTubeTranscript resolves a video's metadata and caption-track
// listing in one yt-dlp call, picks the best available track the same way
// the old hand-rolled version did (prefer a human-uploaded English track,
// then any English track, then just something — a transcript in the
// video's own language beats no transcript at all), then makes a second,
// narrowly-targeted yt-dlp call to actually fetch just that one track.
func fetchYouTubeTranscript(ctx context.Context, videoID string) (title, transcript string, err error) {
	if err := checkYtDlpAvailable(); err != nil {
		return "", "", err
	}
	if t, tr, ok := ytTranscriptCache.get(videoID); ok {
		return t, tr, nil
	}

	// A one-slot channel rather than a sync.Mutex so a thread whose own
	// turn is cancelled stops waiting instead of queueing behind others.
	select {
	case ytDlpGate <- struct{}{}:
	case <-ctx.Done():
		return "", "", ctx.Err()
	}
	defer func() { <-ytDlpGate }()

	// Re-check now that we hold the gate: another thread asking for this
	// same video while we waited has probably just filled the cache.
	if t, tr, ok := ytTranscriptCache.get(videoID); ok {
		return t, tr, nil
	}

	if wait := ytDlpMinGap - time.Since(ytDlpLastDone); wait > 0 {
		if err := sleepCtx(ctx, wait); err != nil {
			return "", "", err
		}
	}
	defer func() { ytDlpLastDone = time.Now() }()

	for attempt := 0; ; attempt++ {
		title, transcript, err = fetchYouTubeTranscriptOnce(ctx, videoID)
		if err == nil {
			ytTranscriptCache.put(videoID, title, transcript)
			return title, transcript, nil
		}
		if !isYouTubeRateLimited(err) || attempt >= len(ytRateLimitBackoffs) {
			if isYouTubeRateLimited(err) {
				err = fmt.Errorf("YouTube is rate-limiting transcript requests from this server right now (HTTP 429) — retrying later usually works: %w", err)
			}
			return title, "", err
		}
		log.Warn("youtube_transcript rate-limited, backing off", "video_id", videoID, "attempt", attempt+1, "backoff", ytRateLimitBackoffs[attempt])
		if err := sleepCtx(ctx, ytRateLimitBackoffs[attempt]); err != nil {
			return "", "", err
		}
	}
}

// errNoCaptions marks "this video genuinely has no transcript", as opposed
// to "we couldn't get it". handleYouTubeTranscript only offers the Tavily
// provider for the latter.
var errNoCaptions = errors.New("no captions available for this video")

// tavilyTimestampPattern matches the "[m:ss]" / "[h:mm:ss]" prefix Tavily
// puts on every transcript line.
var tavilyTimestampPattern = regexp.MustCompile(`^\[\d+:\d{2}(?::\d{2})?\]\s*`)

// fetchYouTubeTranscriptViaTavily is the explicit, model-requested
// alternative to yt-dlp (provider="tavily") — never reached automatically.
// Live spike (2026-10-04) showed Tavily Extract returns a full timestamped
// transcript for ordinary videos, for embed-disabled label videos yt-dlp
// can't reach at all, and for videos uploaded hours earlier (the view count
// changed between calls, so it's a live fetch, not a stale index) — all at
// `basic` depth, 1 credit, despite its docs never mentioning YouTube. It
// spends from the same tavilyMonthlyCap as web_search/web_read; see that
// constant's doc comment. It skips ytDlpGate on purpose: the gate protects
// against YouTube's per-IP limit, and Tavily's request doesn't come from
// this server's IP.
func fetchYouTubeTranscriptViaTavily(ctx *Context, videoID string) (title, transcript string, err error) {
	if t, tr, ok := ytTranscriptCache.get(videoID); ok {
		return t, tr, nil
	}
	if ctx.Tavily == nil {
		return "", "", fmt.Errorf(`provider "tavily" requires Tavily to be configured on this deployment, which it isn't`)
	}
	if ctx.TavilyUsageThisMonth != nil {
		if used, uErr := ctx.TavilyUsageThisMonth(); uErr != nil {
			log.Warn("youtube_transcript: checking tavily usage failed", "video_id", videoID, "err", uErr)
		} else if used >= tavilyMonthlyCap {
			return "", "", fmt.Errorf("provider \"tavily\" is unavailable right now — Tavily's monthly cap (%d calls) has been reached", tavilyMonthlyCap)
		}
	}

	raw, err := ctx.Tavily.Extract(ctx.Ctx, youtubeWatchBaseURL+videoID, false)
	if err != nil {
		return "", "", fmt.Errorf("fetching transcript via tavily: %w", err)
	}
	// Counted before parsing: the credit is spent whether or not the video
	// turns out to have a transcript.
	if ctx.IncrementTavilyUsage != nil {
		if incErr := ctx.IncrementTavilyUsage(); incErr != nil {
			log.Warn("youtube_transcript: recording tavily usage failed", "video_id", videoID, "err", incErr)
		}
	}

	title, transcript, ok := parseTavilyYouTubeTranscript(raw, videoID)
	if !ok {
		return title, "", errNoCaptions
	}
	ytTranscriptCache.put(videoID, title, transcript)
	return title, transcript, nil
}

// parseTavilyYouTubeTranscript pulls the title and transcript out of
// Tavily's rendering of a watch page: the title is the first line, then
// channel/description metadata, then — only if the video has captions — a
// line that is exactly "Transcript" followed by "[m:ss] text" lines.
// Tavily returns the page *without* that section and *without* any error
// when a video has no captions, so absence is the only signal; ok=false
// means exactly that. The last "Transcript" line wins because a description
// can contain the word on its own line, while a cue line never can (it
// always carries a timestamp). Deliberately not stripBoilerplateLines:
// that drops short lines, which would eat short caption cues.
func parseTavilyYouTubeTranscript(raw, fallbackTitle string) (title, transcript string, ok bool) {
	lines := strings.Split(raw, "\n")
	title = fallbackTitle
	for _, l := range lines {
		if l = strings.TrimSpace(l); l != "" {
			title = l
			break
		}
	}

	start := -1
	for i, l := range lines {
		if strings.TrimSpace(l) == "Transcript" {
			start = i
		}
	}
	if start < 0 {
		return title, "", false
	}

	var parts []string
	for _, l := range lines[start+1:] {
		if l = strings.TrimSpace(tavilyTimestampPattern.ReplaceAllString(strings.TrimSpace(l), "")); l != "" {
			parts = append(parts, l)
		}
	}
	if len(parts) == 0 {
		return title, "", false
	}
	return title, collapseWhitespace(strings.Join(parts, " ")), true
}

// ytDlpGate serializes yt-dlp use process-wide — see the package doc
// comment's 2026-10 note. ytDlpLastDone is only touched while holding it.
var (
	ytDlpGate     = make(chan struct{}, 1)
	ytDlpLastDone time.Time
)

// ytDlpMinGap and ytRateLimitBackoffs are vars so tests can zero them out.
// 429s here have a cooldown tail (a spaced retry seconds after a burst still
// failed live), so the backoffs are long relative to a normal HTTP retry.
var (
	ytDlpMinGap         = 2 * time.Second
	ytRateLimitBackoffs = []time.Duration{8 * time.Second, 20 * time.Second}
)

// isYouTubeRateLimited recognizes yt-dlp's surfaced 429, which only arrives
// as free text on stderr ("HTTP Error 429: Too Many Requests").
func isYouTubeRateLimited(err error) bool {
	return err != nil && strings.Contains(err.Error(), "429")
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// ytTranscriptCacheTTL is short on purpose: long enough that concurrent
// threads (or a retry/regenerate) on the same video share one fetch, short
// enough that a video whose captions were just added or fixed isn't stale.
const ytTranscriptCacheTTL = time.Hour

type ytCacheEntry struct {
	title, transcript string
	expires           time.Time
}

type ytCache struct {
	mu sync.Mutex
	m  map[string]ytCacheEntry
}

var ytTranscriptCache = &ytCache{m: map[string]ytCacheEntry{}}

func (c *ytCache) get(id string) (title, transcript string, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, found := c.m[id]
	if !found || time.Now().After(e.expires) {
		delete(c.m, id)
		return "", "", false
	}
	return e.title, e.transcript, true
}

func (c *ytCache) put(id, title, transcript string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[id] = ytCacheEntry{title, transcript, time.Now().Add(ytTranscriptCacheTTL)}
}

func (c *ytCache) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m = map[string]ytCacheEntry{}
}

// fetchYouTubeTranscriptOnce is one full info + subtitle attempt, with no
// gating, caching, or retry — those wrap it in fetchYouTubeTranscript.
func fetchYouTubeTranscriptOnce(ctx context.Context, videoID string) (title, transcript string, err error) {
	info, err := fetchYtDlpInfo(ctx, videoID)
	if err != nil {
		return "", "", err
	}

	lang, isAuto, ok := pickYtDlpLanguage(info)
	if !ok {
		return info.Title, "", errNoCaptions
	}

	transcriptBody, err := fetchYtDlpSubtitle(ctx, videoID, lang, isAuto)
	if err != nil {
		return info.Title, "", err
	}

	text, err := parseJSON3Transcript(transcriptBody)
	if err != nil {
		return info.Title, "", err
	}

	return info.Title, collapseWhitespace(text), nil
}

// checkYtDlpAvailable gives a clear, actionable error the first time this
// tool is used on a deployment that never installed yt-dlp, instead of
// exec.CommandContext's raw "executable file not found in $PATH" — which
// says nothing about *why* a video-transcript tool needs an external
// binary at all or what to do about it. See this file's package doc
// comment for why yt-dlp is required in the first place.
func checkYtDlpAvailable() error {
	if _, err := exec.LookPath(ytDlpPath); err != nil {
		return fmt.Errorf("yt-dlp is not installed (or not on PATH) — required for youtube_transcript since YouTube blocks the old direct-fetch approach; see README's setup instructions for installing it on this deployment model")
	}
	return nil
}

// fetchYtDlpInfo runs `yt-dlp -j --skip-download` to get a video's title
// and full caption-track listing without downloading anything — a fast,
// simulate-mode-only call (no --no-simulate needed: nothing here writes
// a file). player_client=web_embedded and --ignore-no-formats-error are
// both required to dodge YouTube's bot-check interstitial — see this
// file's package doc comment for why.
func fetchYtDlpInfo(ctx context.Context, videoID string) (*ytDlpInfo, error) {
	runCtx, cancel := context.WithTimeout(ctx, ytDlpTimeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, ytDlpPath, //nolint:gosec // G204: videoID matches youtubeIDPattern (11 chars of [A-Za-z0-9_-]) and follows an https URL prefix
		"--js-runtimes", ytDlpJSRuntime,
		"--extractor-args", "youtube:player_client=web_embedded",
		"--ignore-no-formats-error",
		"--skip-download", "-j", youtubeWatchBaseURL+videoID)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("yt-dlp couldn't fetch this video's info: %s", firstNonEmptyLine(stderr.String(), err.Error()))
	}

	var info ytDlpInfo
	if err := json.Unmarshal(stdout.Bytes(), &info); err != nil {
		return nil, fmt.Errorf("parsing yt-dlp's video info: %w", err)
	}
	return &info, nil
}

// pickYtDlpLanguage mirrors the old pickCaptionTrack's priority order —
// human-uploaded English, then auto-generated English, then just
// whatever's available — but over yt-dlp's subtitles/automatic_captions
// maps instead of YouTube's own caption-track list. Go map iteration
// order is random, so the "just whatever's available" fallback sorts
// language codes first for a deterministic (if arbitrary) pick, rather
// than the old version's YouTube-list-order pick — a difference without
// a meaningful consequence, since neither ordering carries real meaning
// for a non-English fallback.
func pickYtDlpLanguage(info *ytDlpInfo) (lang string, isAuto bool, ok bool) {
	for _, code := range []string{"en", "en-US", "en-GB", "en-orig", "en-US-orig"} {
		if _, found := info.Subtitles[code]; found {
			return code, false, true
		}
	}
	for _, code := range []string{"en", "en-US", "en-GB", "en-orig", "en-US-orig"} {
		if _, found := info.AutomaticCaptions[code]; found {
			return code, true, true
		}
	}
	if lang, ok := firstSortedKey(info.Subtitles); ok {
		return lang, false, true
	}
	if lang, ok := firstSortedKey(info.AutomaticCaptions); ok {
		return lang, true, true
	}
	return "", false, false
}

func firstSortedKey(m map[string][]ytDlpSubFormat) (string, bool) {
	if len(m) == 0 {
		return "", false
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys[0], true
}

// fetchYtDlpSubtitle downloads exactly one caption track to a temp file
// and returns its raw json3 body. A second yt-dlp invocation (rather than
// asking for the subtitle in the same call as fetchYtDlpInfo above) keeps
// the common case cheap: most videos have far more automatic_captions
// entries (every YouTube auto-translate language, easily 100+) than
// anyone would ever want downloaded, so this always requests exactly the
// one language pickYtDlpLanguage already chose instead of "all".
func fetchYtDlpSubtitle(ctx context.Context, videoID, lang string, isAuto bool) (string, error) {
	tmpDir, err := os.MkdirTemp("", "polaris-yt-transcript-*")
	if err != nil {
		return "", fmt.Errorf("creating temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	runCtx, cancel := context.WithTimeout(ctx, ytDlpTimeout)
	defer cancel()

	args := []string{
		// Same player_client/--ignore-no-formats-error pair as
		// fetchYtDlpInfo above, and required for the same reason — see
		// this file's package doc comment.
		"--js-runtimes", ytDlpJSRuntime,
		"--extractor-args", "youtube:player_client=web_embedded",
		"--ignore-no-formats-error",
		"--skip-download",
		// --no-simulate: --print's own presence elsewhere in this codebase's
		// yt-dlp invocations is unrelated here, but --skip-download alone
		// still implies simulate mode for the subtitle writers specifically
		// — confirmed live, omitting this flag silently logs "Downloading
		// subtitles: ..." and exits 0 without ever writing the file.
		"--no-simulate",
		"--sub-langs", lang,
		"--sub-format", "json3",
		"-o", filepath.Join(tmpDir, "%(id)s"),
	}
	if isAuto {
		args = append(args, "--write-auto-sub")
	} else {
		args = append(args, "--write-subs")
	}
	args = append(args, youtubeWatchBaseURL+videoID)

	cmd := exec.CommandContext(runCtx, ytDlpPath, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("yt-dlp couldn't fetch the transcript: %s", firstNonEmptyLine(stderr.String(), err.Error()))
	}

	matches, err := filepath.Glob(filepath.Join(tmpDir, "*.json3"))
	if err != nil || len(matches) == 0 {
		return "", fmt.Errorf("yt-dlp reported success but wrote no subtitle file")
	}
	data, err := os.ReadFile(matches[0])
	if err != nil {
		return "", fmt.Errorf("reading transcript file: %w", err)
	}
	return string(data), nil
}

// firstNonEmptyLine pulls the last non-empty line out of yt-dlp's stderr
// (its actual "ERROR: ..." line, if any — everything before it is usually
// debug/warning noise) to surface as this tool's own error, falling back
// to fallback when stderr had nothing useful.
func firstNonEmptyLine(stderrOutput, fallback string) string {
	lines := strings.Split(strings.TrimSpace(stderrOutput), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line != "" {
			return line
		}
	}
	return fallback
}

// json3Transcript is the shape of YouTube's timedtext endpoint when
// requested with &fmt=json3 — much simpler to parse than the default XML
// response. Events with no Segs are non-text cue points (e.g. position
// markers) and are simply skipped.
type json3Transcript struct {
	Events []struct {
		Segs []struct {
			UTF8 string `json:"utf8"`
		} `json:"segs"`
	} `json:"events"`
}

func parseJSON3Transcript(body string) (string, error) {
	var t json3Transcript
	if err := json.Unmarshal([]byte(body), &t); err != nil {
		return "", fmt.Errorf("parsing transcript: %w", err)
	}
	var sb strings.Builder
	for _, evt := range t.Events {
		for _, seg := range evt.Segs {
			sb.WriteString(seg.UTF8)
		}
	}
	if sb.Len() == 0 {
		return "", fmt.Errorf("transcript track was empty: %w", errNoCaptions)
	}
	return sb.String(), nil
}
