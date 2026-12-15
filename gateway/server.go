// Package gateway exposes the HTTP + WebSocket API the SvelteKit
// frontend talks to: a REST surface for model/thread listing, and a
// single /ws endpoint that drives one agent turn per client message,
// streaming think/tool_call/tool_result/token/done events as they happen.
//
// Handlers live grouped by resource in separate files (models.go,
// settings.go, threads.go, voice_handlers.go, ws.go, turn.go) — this file
// is just the Server type, wiring, and the live-config helper they all
// share.
package gateway

import (
	"compress/gzip"
	"context"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"

	"polaris/brave"
	"polaris/config"
	"polaris/decisions"
	"polaris/embed"
	"polaris/logger"
	"polaris/models"
	"polaris/parallel"
	"polaris/places"
	"polaris/reddit"
	"polaris/search"
	"polaris/store"
	"polaris/tavily"
	"polaris/voice"
)

var log = logger.WithPrefix("gateway")

type Server struct {
	// cfg is the last config.yaml load, refreshed on demand by liveConfig
	// rather than read once at startup — see liveConfig for why.
	cfg     *config.Config
	cfgPath string
	cfgMu   sync.RWMutex

	// version is the build-injected version (main.Version, via -ldflags
	// -X, threaded through from main.go/cmd) — empty for a plain local
	// `go build` with no ldflags, in which case handleVersion falls back
	// to computeVersion's git shell-out (see version.go). A Docker image
	// has no .git directory (see .dockerignore) and no reliable git
	// binary, so that shell-out would just fail there — this is what
	// lets /api/version report something real under Docker instead of
	// silently pinning at "dev" forever, which would break the settings
	// panel's "did the update actually land" reload check.
	version string

	db         *store.Store
	searxng    *search.SearXNGClient
	blocklist  *search.Blocklist
	foursquare *places.FoursquareClient // nil if not configured
	tavily     *tavily.Client           // nil if not configured
	brave      *brave.Client            // nil if not configured
	parallel   *parallel.Client         // nil if not configured
	reddit     *reddit.Client           // never nil — reads through a third-party archive, no credentials involved
	decisions  *decisions.Client        // nil if openrouter.api_key isn't set — disables compare_sources only
	embed      *embed.Client            // nil if no embeddings backend is configured (see config.NewEmbedClient) — disables query-similarity and the semantic index
	embeds     *embedService            // nil whenever embed is — the persisted semantic index (gateway/embedsvc.go)
	stt        *voice.STTClient
	tts        *voice.TTSClient
	mux        *http.ServeMux

	// updateStatus tracks the one self-update that can run at a time —
	// see its doc comment in update.go for why this needs to survive
	// past the single request that triggered it.
	updateStatus updateStatus

	// shuttingDown/activeTurns let cmd/run.go drain in-flight agent turns
	// before the process actually exits on SIGTERM — see BeginShutdown's
	// doc comment for why this matters specifically for the self-update
	// restart path. Both are guarded by turnsMu, not left as a bare
	// atomic, because "check shuttingDown, then Add(1)" (TryStartTurn)
	// must never interleave with BeginShutdown flipping the flag: without
	// a shared lock, a turn could Add(1) after WaitForActiveTurns has
	// already observed the counter at zero and returned — sync.WaitGroup
	// explicitly documents that as a misuse that can panic ("Add ... must
	// happen before Wait").
	turnsMu      sync.Mutex
	shuttingDown bool
	activeTurns  sync.WaitGroup

	// turnSends lets AbortActiveTurns below reach every in-flight turn's
	// WebSocket the instant WaitForActiveTurns gives up on them, instead of
	// those turns just vanishing when this process exits moments later —
	// see AbortActiveTurns' doc comment for why a silent kill here is
	// exactly the "bumped back to an old conversation" symptom TryStartTurn's
	// doc comment describes. Keyed by an opaque handle (not thread ID —
	// a brand-new thread's ID may not be known yet) so registerTurnSend's
	// caller can deregister the exact entry it added, not any entry that
	// happens to share a thread ID.
	sendsMu    sync.Mutex
	turnSends  map[int64]func(ServerEvent)
	nextSendID int64

	// inFlightMu/inFlightThreads track which threads (by client-facing
	// root id, same as ClientMessage.ThreadID/ServerEvent.ThreadID) have
	// a turn actually running right now — see markTurnInFlight's doc
	// comment for why this exists alongside activeTurns/turnSends above
	// rather than being derivable from either of them.
	inFlightMu      sync.Mutex
	inFlightThreads map[string]int

	// compactingMu/compactingThreads track which threads have an
	// auto-compaction summarization call in flight right now — see
	// tryBeginCompaction's doc comment for the race this closes. Same
	// map+single-mutex shape as inFlightThreads above, but keyed by the
	// STORAGE thread id rather than the client-facing root: compaction
	// writes to storageThreadID (a fork's own id on an edit/retry turn —
	// see handleTurn's doc comment), and it's that row the guard needs to
	// protect from two concurrent CompactThread writes.
	compactingMu      sync.Mutex
	compactingThreads map[string]bool

	// wizardMu/wizardSessions hold every in-progress "help me write the
	// prompt" wizard interview's conversation history (see
	// wizard.go) — pure in-memory state, never persisted, matching
	// that feature's "ephemeral" design point literally. Same
	// map+single-mutex shape as inFlightThreads above.
	wizardMu       sync.Mutex
	wizardSessions map[string]*wizardSession

	// dailyGenerationRunning guards every path that can start a Daily
	// generation run — the scheduler's automatic once-a-minute due-check
	// and the manual "Generate now" button both go through
	// startDailyGenerationIfIdle, which CAS-guards this flag. The
	// scheduler alone can't double-fire itself (isDailyDue goes false the
	// instant last_generated_at is set, which happens before Stage A even
	// starts — see runDailyPipeline), and two rapid manual clicks are the
	// same story — but neither of those checks the other's flag on its
	// own, so a manual click landing in the same instant the scheduler's
	// tick decides today's edition is due would otherwise start two
	// concurrent pipelines with nothing to stop it. Also read directly by
	// handleServerBusy, as the third leg of the Docker update watcher's
	// pre-restart wait (deploy/watcher/update.sh) — a Daily run doesn't
	// go through handleTurn/markTurnInFlight, so it needs its own check.
	dailyGenerationRunning atomic.Bool

	// cometGenerationRunning is the same single-flight guard for Comet —
	// both the scheduler's monthly due-check and the manual "Generate now"
	// button go through startCometGenerationIfIdle, which CAS-guards this.
	// Read by handleServerBusy too, so a Docker update watcher waits for an
	// in-flight Comet run rather than recreating the container out from
	// under it (same reason dailyGenerationRunning is).
	cometGenerationRunning atomic.Bool

	// devMode is staticFS == nil (see New's doc comment) — true exactly
	// when `polaris run --dev` is splitting the frontend (vite's own dev
	// server) and backend (this process) across two ports instead of the
	// production single-origin embed. Only consulted by csrfProtect, to
	// trust requests proxied from vite's own known dev origin.
	devMode bool
}

// New builds the server. cfgPath is kept around so liveConfig can re-read
// config.yaml on demand; staticFS is the embedded SvelteKit build (see
// web/embed.go) — pass nil to run API/WS-only, which is what local dev
// does while `vite dev` serves the frontend and proxies through instead.
// version is main.Version, or "" if the caller has none to give (tests,
// mainly) — see the Server.version field's doc comment.
func New(cfg *config.Config, cfgPath string, db *store.Store, staticFS fs.FS, version string) *Server {
	blocklist, err := search.LoadBlocklist(cfg.BlockedSourcesFile)
	if err != nil {
		log.Warn("loading source blocklist failed, continuing with no blocked sources", "path", cfg.BlockedSourcesFile, "err", err)
		blocklist = nil
	}

	s := &Server{
		cfg:               cfg,
		cfgPath:           cfgPath,
		version:           version,
		db:                db,
		searxng:           search.NewSearXNGClient(cfg.SearXNG.BaseURL, blocklist).WithDomainRankings(cfg.DomainRankingsFile),
		blocklist:         blocklist,
		foursquare:        places.NewFoursquareClient(cfg.Foursquare.APIKey),
		tavily:            tavily.NewClient(cfg.Tavily.APIKey),
		brave:             brave.NewClient(cfg.Brave.APIKey),
		parallel:          parallel.NewClient(cfg.Parallel.APIKey),
		reddit:            reddit.NewClient(cfg.Reddit.UserAgent, cfg.Reddit.ArchiveURL),
		decisions:         decisions.NewClient(cfg.OpenRouter.BaseURL, cfg.OpenRouter.APIKey),
		embed:             cfg.NewEmbedClient(),
		stt:               voice.NewSTTClient(cfg.OpenRouter.BaseURL, cfg.OpenRouter.APIKey, cfg.Voice.STTModel, cfg.Voice.STTFallbackModel),
		tts:               voice.NewTTSClient(cfg.OpenRouter.BaseURL, cfg.OpenRouter.APIKey, cfg.Voice.TTSModel, cfg.Voice.TTSVoice, cfg.Voice.TTSFormat, cfg.Voice.TTSProvider),
		mux:               http.NewServeMux(),
		turnSends:         make(map[int64]func(ServerEvent)),
		inFlightThreads:   make(map[string]int),
		compactingThreads: make(map[string]bool),
		wizardSessions:    make(map[string]*wizardSession),
		devMode:           staticFS == nil,
	}
	// Constructed after the literal because it needs the embed client the
	// literal just built. Nil whenever that client is nil, so an
	// unconfigured deployment gets no indexer, no cache, and no background
	// sweep at all — see embedService's own doc comment.
	s.embeds = newEmbedService(db, s.embed)
	s.routes(staticFS)
	return s
}

// RunEmbedIndexer runs the semantic index's background sweep until done is
// closed. Delegates so cmd/run.go doesn't have to know about embedService.
func (s *Server) RunEmbedIndexer(done <-chan struct{}) { s.embeds.RunEmbedIndexer(done) }

func (s *Server) Handler() http.Handler { return gzipMiddleware(csrfProtect(s.mux, s.devMode)) }

// viteDevServerOrigin is the fixed host:port vite.config.ts pins the
// frontend dev server to (see that file's own comment on why 45173
// specifically was chosen) — the one other origin a legitimate browser
// request can carry while running `polaris run --dev`, since that's the
// address the developer's browser actually loads the page from while
// vite's own proxy config forwards /api and /ws to this backend on its
// separate port. Only trusted when devMode is true.
const viteDevServerOrigin = "localhost:45173"

// gzipMiddleware compresses every response the client says it can accept
// (Accept-Encoding: gzip — every browser, always), except /ws: a
// websocket upgrade needs the underlying ResponseWriter's Hijacker, which
// gzipResponseWriter doesn't implement, and compression is meaningless
// for a connection that's about to stop being HTTP anyway (the WS
// protocol has its own optional per-message-deflate, unrelated to this).
//
// This matters far more here than in a typical local-network app: single-
// operator, primarily used from a phone over Tailscale (see CLAUDE.md), so
// "the client" is very often a cellular connection relayed through a DERP
// server rather than a fast LAN link. A long thread's full message history
// or Constellation's star list is plain JSON text — gzip typically shrinks
// that 70-85%, which is a bandwidth-bound load turning into a much smaller
// one, not a CPU-bound problem this fixes.
func gzipMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ws" || !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Add("Vary", "Accept-Encoding")
		gz := gzip.NewWriter(w)
		defer gz.Close()
		next.ServeHTTP(&gzipResponseWriter{ResponseWriter: w, gz: gz}, r)
	})
}

// gzipResponseWriter wraps http.ResponseWriter so a handler's normal
// w.Write calls transparently flow through gzip.Writer first. It forwards
// Flush so the two streaming handlers that need it — handleAskStream and
// handleSpeakStream, both of which type-assert w.(http.Flusher) and 500 if
// that fails — keep working under compression instead of buffering their
// whole response and defeating the point of streaming.
type gzipResponseWriter struct {
	http.ResponseWriter
	gz *gzip.Writer
}

func (grw *gzipResponseWriter) Write(b []byte) (int, error) {
	return grw.gz.Write(b)
}

// WriteHeader must drop any Content-Length the handler already set:
// that length describes the uncompressed body, and shipping it alongside
// gzip'd bytes on the wire produces a response the client will truncate
// or hang trying to read past.
func (grw *gzipResponseWriter) WriteHeader(status int) {
	grw.Header().Del("Content-Length")
	grw.ResponseWriter.WriteHeader(status)
}

func (grw *gzipResponseWriter) Flush() {
	grw.gz.Flush()
	if f, ok := grw.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// csrfProtect rejects a cross-origin state-changing request by comparing
// the browser-supplied Origin header against the request's own Host.
// Polaris has no login page and nothing resembling a CSRF token to check
// instead — the whole deployment model assumes only the operator's own
// devices can reach it at all (Tailscale-only, see CLAUDE.md) — but that
// assumption breaks the moment the operator's own browser, which DOES
// have tailnet access, loads a page an attacker controls. Every mutating
// route below (PUT /api/settings, POST /api/update, POST /api/restart,
// DELETE /api/threads/{id}, the Pulsar routes, ...) accepts a JSON body
// via a plain http.HandlerFunc that never inspects Content-Type before
// decoding, which makes it reachable as a cross-origin browser "simple
// request" (no preflight) — the hostile page never needs to read the
// response, just fire the request, so a naive CORS allowlist wouldn't
// have stopped it either.
//
// A request with no Origin header is let through unchanged: this is a
// same-origin-browser check, not authentication, and non-browser callers
// (cmd/docker_client.go's HTTP client, curl, a future automation script)
// never send one.
//
// devMode narrowly trusts viteDevServerOrigin on top of the normal
// Origin==Host check — production's single-origin embed never needs this
// and must keep rejecting any other mismatch outright. Without it, every
// mutating route 403s under `polaris run --dev` + `pnpm run dev`: the
// browser's true Origin is vite's port, but this backend's own Host is
// whatever port it actually listens on, which the Origin==Host check
// (correctly, for production) treats as cross-origin. A real gap found
// live testing issue #71's multi-attachment upload — POST /api/upload
// silently 403ing looked identical to the attachment vanishing client-side.
func csrfProtect(next http.Handler, devMode bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if origin := r.Header.Get("Origin"); origin != "" {
				u, err := url.Parse(origin)
				trusted := err == nil && (u.Host == r.Host || (devMode && u.Host == viteDevServerOrigin))
				if !trusted {
					http.Error(w, "cross-origin request rejected", http.StatusForbidden)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// TryStartTurn registers a new turn goroutine with the server's shutdown
// tracking, returning false if a shutdown is already underway (see
// BeginShutdown) — the caller (handleWS) must not start the turn at all
// in that case. On true, the caller must call FinishTurn exactly once
// when the turn goroutine returns.
//
// This exists because handleTurn's goroutine deliberately runs on a
// context derived from context.Background(), not the request/connection
// that started it (see ws.go's turnCtx comment) — a dropped WebSocket was
// never meant to interrupt an in-flight turn, and neither should a
// self-update's restart. Without this, `systemctl restart` (see
// procmgr/systemd.go) sends SIGTERM and the Go runtime's default
// disposition kills the process immediately, mid-DB-write, for whatever
// turn happens to be running at that instant. store.CreateThread/
// AddMessage are bare, non-transactional Execs — a kill between "mint a
// new thread id" and "the INSERT actually committing" leaves the thread
// simply not existing, so the next request (a reconnect fetching that
// thread, or a sidebar reload) legitimately falls back to whatever was
// the previous newest thread — indistinguishable from "the app bumped me
// back to an old conversation."
//
// The check-then-Add happens under turnsMu, not as two separate steps on
// a bare atomic, specifically so it can never interleave with
// BeginShutdown/WaitForActiveTurns — see turnsMu's doc comment on the
// struct field for the WaitGroup misuse that would otherwise risk.
func (s *Server) TryStartTurn() bool {
	s.turnsMu.Lock()
	defer s.turnsMu.Unlock()
	if s.shuttingDown {
		return false
	}
	s.activeTurns.Add(1)
	return true
}

// FinishTurn marks one turn (started via a successful TryStartTurn) as
// done — always call via defer right after a successful TryStartTurn.
func (s *Server) FinishTurn() {
	s.activeTurns.Done()
}

// BeginShutdown marks the server as shutting down: TryStartTurn starts
// rejecting brand-new turns from this point on, so nothing new gets
// started that's only going to be killed mid-flight moments later. It
// does NOT touch turns already running — those are exactly what
// WaitForActiveTurns below waits on.
func (s *Server) BeginShutdown() {
	s.turnsMu.Lock()
	s.shuttingDown = true
	s.turnsMu.Unlock()
}

// WaitForActiveTurns blocks until every turn goroutine started before
// BeginShutdown finishes, or ctx is done — whichever comes first. A
// bounded wait, not an unconditional one: a deep-research turn can
// legitimately run for minutes, and the point of a self-update restart is
// to actually happen, not to be held hostage by whichever turn happened
// to be in flight. The caller (cmd/run.go) picks the bound and just
// proceeds to exit either way once this returns — a turn still running
// past the deadline gets killed exactly as it would have without any of
// this, just less often in practice. Safe to call only after
// BeginShutdown, per turnsMu's ordering guarantee above.
func (s *Server) WaitForActiveTurns(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		s.activeTurns.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// registerTurnSend records a turn's WebSocket send func so AbortActiveTurns
// can reach it if WaitForActiveTurns gives up before it finishes. Call
// right after a successful TryStartTurn, alongside it (not inside
// handleTurn itself) so the registration window exactly matches the
// activeTurns tracking window. Returns a handle for unregisterTurnSend.
func (s *Server) registerTurnSend(send func(ServerEvent)) int64 {
	s.sendsMu.Lock()
	defer s.sendsMu.Unlock()
	id := s.nextSendID
	s.nextSendID++
	s.turnSends[id] = send
	return id
}

// unregisterTurnSend removes a turn's send func once it finishes on its
// own — always call via defer right after registerTurnSend, mirroring
// FinishTurn. Without this, a long-lived server would leak one map entry
// per turn ever started.
func (s *Server) unregisterTurnSend(id int64) {
	s.sendsMu.Lock()
	defer s.sendsMu.Unlock()
	delete(s.turnSends, id)
}

// markTurnInFlight/clearTurnInFlight/IsTurnInFlight exist for one specific
// gap none of activeTurns/turnSends/registerTurnSend above can fill: a
// pulse (Pulsar routine firing — see pulsar_scheduler.go's firePulse) runs
// handleTurn with no live WebSocket or HTTP client ever attached to it, so
// the frontend's existing "did this turn finish" heuristic — a bare user
// message with no reply, and this client's own appState.busyOnCurrentThread
// false (see ChatView.svelte's lastTurnInterrupted) — can't tell a pulse
// that's still genuinely running from one that crashed or got killed
// mid-turn. Both look identical from a fetched thread's messages alone.
// handleGetThread exposes IsTurnInFlight's answer so the frontend can show
// "in progress" instead of a false "didn't finish, retry?" — the latter is
// actively dangerous here, not just misleading: retrying would fork/resend
// while the original scheduler-fired turn might still be writing to the
// same thread.
//
// A ref count, not a bool: two turns are never expected to run
// concurrently against the same client-facing thread id in practice, but a
// bool here would let a second (even if unexpected) turn's completion
// clear the flag out from under the first one still running. Keyed by
// threadID (the client-facing root — see ClientMessage.ThreadID/
// ServerEvent.ThreadID), the same id handleGetThread's own id param
// addresses, not storageThreadID (which differs from it on an edit/retry
// fork — see handleTurn's doc comment).
func (s *Server) markTurnInFlight(threadID string) {
	s.inFlightMu.Lock()
	defer s.inFlightMu.Unlock()
	s.inFlightThreads[threadID]++
}

func (s *Server) clearTurnInFlight(threadID string) {
	s.inFlightMu.Lock()
	defer s.inFlightMu.Unlock()
	if s.inFlightThreads[threadID] <= 1 {
		delete(s.inFlightThreads, threadID)
	} else {
		s.inFlightThreads[threadID]--
	}
}

// IsTurnInFlight reports whether threadID has a turn actively running
// right now, per markTurnInFlight's doc comment.
func (s *Server) IsTurnInFlight(threadID string) bool {
	s.inFlightMu.Lock()
	defer s.inFlightMu.Unlock()
	return s.inFlightThreads[threadID] > 0
}

// HasInFlightTurns reports whether ANY turn is running right now, across
// every thread — chat, ask, or pulse alike, since markTurnInFlight covers
// handleTurn's every caller (see its own doc comment). Backs
// handleServerBusy's pre-restart wait: a self-update recreating the
// container mid-turn kills that turn's goroutine outright (--force-recreate
// doesn't drain connections), same failure mode handleConstellationBusy
// already existed to prevent for a shooting-star run — see issue #57,
// which explicitly left "should an in-flight chat turn factor in here too"
// as an open question this answers.
func (s *Server) HasInFlightTurns() bool {
	s.inFlightMu.Lock()
	defer s.inFlightMu.Unlock()
	return len(s.inFlightThreads) > 0
}

// tryBeginCompaction claims threadID's compaction slot, returning false if
// one is already running for it. endCompaction releases the claim.
//
// Compaction is detached from the turn that triggers it (see handleTurn's
// compaction block), which introduces a race the old synchronous version
// could not have: two turns arriving close together on a thread that has
// just crossed the threshold each see ContextTokens >= the limit and each
// fire their own summarization call. Two concurrent CompactThread writes
// would interleave, and — worse — the second one summarizes a history the
// first has already begun replacing, so it can summarize a summary and
// store a through_id that no longer lines up with what it actually read.
// The claim makes the second turn's attempt a no-op, which is the same
// benign one-turn lag as a compaction that simply hadn't finished yet: the
// thread still compacts, just on the next turn that crosses the threshold
// instead of twice at once.
//
// Deliberately in-memory, not a threads column: this guards a single
// process's live goroutines, and a claim that outlived the process (a
// crash mid-compaction) would wedge the thread permanently if it were
// persisted. A restarted process simply has no compaction running, which
// is the truth.
func (s *Server) tryBeginCompaction(threadID string) bool {
	s.compactingMu.Lock()
	defer s.compactingMu.Unlock()
	if s.compactingThreads[threadID] {
		return false
	}
	s.compactingThreads[threadID] = true
	return true
}

func (s *Server) endCompaction(threadID string) {
	s.compactingMu.Lock()
	defer s.compactingMu.Unlock()
	delete(s.compactingThreads, threadID)
}

// AbortActiveTurns tells every turn still registered (i.e. still running
// after WaitForActiveTurns' deadline expired) that it's being cut off,
// before cmd/run.go actually exits the process. Without this, a turn that
// legitimately outran the drain deadline — the common case for a
// multi-step research thread doing several sequential web_search/web_read
// calls, confirmed live: a synthetic turn was cut off mid-tool-call after
// exactly shutdownGrace's ~25s budget — just stops dead with a bare TCP
// close. The frontend never receives a 'done' or 'error' for it, so
// AppState.busy never clears normally and the thread this turn belonged to
// never gets adopted as currentThreadId (see state.svelte.ts's 'done'
// handler) — from the user's seat, they typed a new message, watched it
// stream for a while, and then the app is just back on whatever thread was
// open before, with no explanation. Sending an explicit error here turns
// that into a normal, visible failure the user can see and retry, same as
// any other dropped turn.
func (s *Server) AbortActiveTurns(message string) {
	s.sendsMu.Lock()
	sends := make([]func(ServerEvent), 0, len(s.turnSends))
	for _, send := range s.turnSends {
		sends = append(sends, send)
	}
	s.sendsMu.Unlock()
	for _, send := range sends {
		// ThreadID intentionally left empty: a still-forming brand-new
		// thread's real ID may not be known to the client's pendingThreadId
		// yet, and handleEvent's routing gate only filters on a *non-empty*
		// thread_id (see state.svelte.ts), so an empty one reaches whichever
		// turn is currently pending regardless of which thread it's for.
		send(ServerEvent{Type: "error", Message: message})
	}
}

func (s *Server) routes(staticFS fs.FS) {
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.HandleFunc("GET /api/version", s.handleVersion)
	s.mux.HandleFunc("GET /api/models", s.handleModels)
	s.mux.HandleFunc("GET /api/threads", s.handleListThreads)
	s.mux.HandleFunc("GET /api/threads/search", s.handleSearchThreads)
	s.mux.HandleFunc("GET /api/threads/{id}", s.handleGetThread)
	s.mux.HandleFunc("PATCH /api/threads/{id}", s.handleUpdateThread)
	s.mux.HandleFunc("POST /api/threads/{id}/regenerate-title", s.handleRegenerateTitle)
	s.mux.HandleFunc("POST /api/threads/{id}/variant", s.handleSwapVariant)
	s.mux.HandleFunc("POST /api/threads/{id}/promote", s.handlePromoteThread)
	s.mux.HandleFunc("PUT /api/threads/{id}/field", s.handleSetThreadField)
	s.mux.HandleFunc("GET /api/fields", s.handleListFields)
	s.mux.HandleFunc("POST /api/fields", s.handleCreateField)
	s.mux.HandleFunc("GET /api/fields/{id}", s.handleGetField)
	s.mux.HandleFunc("PATCH /api/fields/{id}", s.handleUpdateField)
	s.mux.HandleFunc("DELETE /api/fields/{id}", s.handleDeleteField)
	s.mux.HandleFunc("GET /api/fields/{id}/memories", s.handleListFieldMemories)
	s.mux.HandleFunc("POST /api/fields/{id}/memories/chat", s.handleFieldMemoryChat)
	s.mux.HandleFunc("POST /api/fields/{id}/memories/import", s.handleImportFieldMemories)
	s.mux.HandleFunc("GET /api/fields/{id}/memories/export", s.handleExportFieldMemories)
	s.mux.HandleFunc("PATCH /api/fields/{id}/memories/{name}", s.handleUpdateFieldMemory)
	s.mux.HandleFunc("DELETE /api/fields/{id}/memories/{name}", s.handleDeleteFieldMemory)
	s.mux.HandleFunc("POST /api/fields/{id}/files", s.handleUploadFieldFile)
	s.mux.HandleFunc("DELETE /api/fields/{id}/files/{filename}", s.handleDeleteFieldFile)
	s.mux.HandleFunc("DELETE /api/threads/{id}", s.handleDeleteThread)
	s.mux.HandleFunc("GET /api/threads/{id}/events", s.handleThreadEvents)
	s.mux.HandleFunc("GET /api/threads/{id}/export", s.handleThreadExport)
	s.mux.HandleFunc("GET /api/events", s.handleRecentEvents)
	s.mux.HandleFunc("GET /api/stats", s.handleStats)
	s.mux.HandleFunc("POST /api/transcribe", s.handleTranscribe)
	s.mux.HandleFunc("POST /api/upload", s.handleUpload)
	s.mux.HandleFunc("POST /api/speak", s.handleSpeak)
	s.mux.HandleFunc("POST /api/speak/stream", s.handleSpeakStream)
	s.mux.HandleFunc("GET /api/settings", s.handleGetSettings)
	s.mux.HandleFunc("PUT /api/settings", s.handlePutSettings)
	s.mux.HandleFunc("POST /api/update", s.handleUpdate)
	s.mux.HandleFunc("POST /api/restart", s.handleRestart)
	s.mux.HandleFunc("GET /api/update/status", s.handleUpdateStatus)
	s.mux.HandleFunc("POST /api/ask", s.handleAsk)
	s.mux.HandleFunc("POST /api/ask/stream", s.handleAskStream)
	s.mux.HandleFunc("GET /api/search", s.handleSearch)
	s.mux.HandleFunc("GET /api/search-history", s.handleListSearchHistory)
	s.mux.HandleFunc("PATCH /api/search-history/{id}", s.handleUpdateSearchHistory)
	s.mux.HandleFunc("PUT /api/domain-rankings", s.handleSetDomainRanking)
	s.mux.HandleFunc("POST /api/debug-log", s.handleDebugLog)
	s.mux.HandleFunc("GET /api/backup", s.handleListBackups)
	s.mux.HandleFunc("POST /api/backup", s.handleCreateBackup)
	s.mux.HandleFunc("GET /api/memories", s.handleListMemories)
	s.mux.HandleFunc("PATCH /api/memories/{name}", s.handleUpdateMemory)
	s.mux.HandleFunc("DELETE /api/memories/{name}", s.handleDeleteMemory)
	s.mux.HandleFunc("POST /api/memories/chat", s.handleMemoryChat)
	s.mux.HandleFunc("GET /api/memories/export-prompt", s.handleMemoryExportPrompt)
	s.mux.HandleFunc("POST /api/memories/import", s.handleMemoryImport)
	s.mux.HandleFunc("GET /api/memories/export", s.handleExportMemories)
	s.mux.HandleFunc("GET /api/pulsar/routines", s.handleListPulsarRoutines)
	s.mux.HandleFunc("POST /api/pulsar/routines", s.handleCreatePulsarRoutine)
	s.mux.HandleFunc("PATCH /api/pulsar/routines/{id}", s.handleUpdatePulsarRoutine)
	s.mux.HandleFunc("POST /api/pulsar/routines/{id}/archive", s.handleArchivePulsarRoutine)
	s.mux.HandleFunc("POST /api/pulsar/routines/{id}/unarchive", s.handleUnarchivePulsarRoutine)
	s.mux.HandleFunc("DELETE /api/pulsar/routines/{id}", s.handleDeletePulsarRoutine)
	s.mux.HandleFunc("GET /api/pulsar/routines/{id}/pulses", s.handleListPulsarPulses)
	s.mux.HandleFunc("GET /api/pulsar/unread", s.handlePulsarUnreadCounts)
	s.mux.HandleFunc("GET /api/pulsar/alerts", s.handlePulsarAlertCounts)
	s.mux.HandleFunc("GET /api/pulsar/stats", s.handleGetPulsarStats)
	s.mux.HandleFunc("POST /api/pulsar/suggest", s.handleSuggestPulsarPrompt)
	s.mux.HandleFunc("POST /api/wizard/start", s.handleWizardStart)
	s.mux.HandleFunc("POST /api/wizard/turn", s.handleWizardTurn)
	s.mux.HandleFunc("GET /api/pulsar/daily/config", s.handleGetDailyConfig)
	s.mux.HandleFunc("PUT /api/pulsar/daily/config", s.handleUpdateDailyConfig)
	s.mux.HandleFunc("GET /api/pulsar/daily/editions/{date}", s.handleGetDailyEdition)
	s.mux.HandleFunc("GET /api/pulsar/daily/editions/{date}/previous", s.handleGetPreviousDailyEdition)
	s.mux.HandleFunc("GET /api/pulsar/daily/editions/{date}/next", s.handleGetNextDailyEdition)
	s.mux.HandleFunc("GET /api/pulsar/daily/editions/{date}/trace", s.handleGetDailyTrace)
	s.mux.HandleFunc("POST /api/pulsar/daily/generate", s.handleGenerateDailyNow)
	s.mux.HandleFunc("POST /api/pulsar/daily/expand", s.handleExpandDailyBlock)
	s.mux.HandleFunc("GET /api/constellation/config", s.handleGetConstellationConfig)
	s.mux.HandleFunc("PUT /api/constellation/config", s.handleUpdateConstellationConfig)
	s.mux.HandleFunc("GET /api/constellation/stats", s.handleGetConstellationStats)
	s.mux.HandleFunc("GET /api/busy", s.handleServerBusy)
	s.mux.HandleFunc("GET /api/constellation/stars", s.handleListConstellationStars)
	s.mux.HandleFunc("GET /api/constellation/stars/search", s.handleSearchConstellationStars)
	s.mux.HandleFunc("GET /api/constellation/stars/{id}", s.handleGetConstellationStar)
	s.mux.HandleFunc("PATCH /api/constellation/stars/{id}", s.handlePatchConstellationStar)
	s.mux.HandleFunc("POST /api/constellation/stars/{id}/restore", s.handleRestoreConstellationStar)
	s.mux.HandleFunc("POST /api/constellation/stars/{id}/review", s.handleReviewConstellationStar)
	s.mux.HandleFunc("POST /api/constellation/stars/{id}/edit", s.handleEditConstellationStar)
	s.mux.HandleFunc("GET /api/constellation/stars/{id}/versions", s.handleGetConstellationStarVersions)
	s.mux.HandleFunc("POST /api/constellation/stars/{id}/revert", s.handleRevertConstellationStar)
	s.mux.HandleFunc("GET /api/constellation/digest", s.handleGetConstellationDigest)
	s.mux.HandleFunc("GET /api/constellation/week", s.handleGetConstellationWeek)
	s.mux.HandleFunc("GET /api/constellation/weaver-threads", s.handleListWeaverThreads)
	s.mux.HandleFunc("GET /api/constellation/map", s.handleGetConstellationMap)
	s.mux.HandleFunc("POST /api/constellation/backfill", s.handleConstellationBackfill)
	s.mux.HandleFunc("GET /api/embeddings/status", s.handleEmbeddingsStatus)
	s.mux.HandleFunc("GET /api/providers/status", s.handleProvidersStatus)
	s.mux.HandleFunc("POST /api/embeddings/backfill", s.handleEmbeddingsBackfill)
	s.mux.HandleFunc("POST /api/embeddings/reindex", s.handleEmbeddingsReindex)
	s.mux.HandleFunc("GET /api/comet/config", s.handleGetCometConfig)
	s.mux.HandleFunc("PUT /api/comet/config", s.handleUpdateCometConfig)
	s.mux.HandleFunc("GET /api/comet/periods", s.handleListCometPeriods)
	s.mux.HandleFunc("GET /api/comet/editions/{period}", s.handleGetCometEdition)
	s.mux.HandleFunc("POST /api/comet/classify", s.handleCometClassify)
	s.mux.HandleFunc("POST /api/comet/backfill", s.handleCometBackfill)
	s.mux.HandleFunc("POST /api/comet/generate", s.handleGenerateCometNow)
	s.mux.HandleFunc("GET /api/workspace/{thread_id}/{filename}", s.handleGetWorkspaceFile)
	s.mux.HandleFunc("GET /ws", s.handleWS)

	if staticFS != nil {
		s.mux.Handle("/", spaHandler(staticFS))
	}
}

// liveConfig re-reads config.yaml from disk before returning it, so
// day-to-day edits — raising context_window_tokens, tuning model
// settings — take effect on the very next request instead of requiring
// a restart. The file is a few KB of YAML, so re-parsing it per request
// is cheap relative to the LLM call every one of these handlers is
// either serving or about to kick off.
//
// Fields that construct long-lived clients at startup (OpenRouter creds
// baked into s.searxng/s.foursquare/s.stt/s.tts, the listen address) are
// NOT picked up by this — those clients would need to be rebuilt, which
// is what a restart is for. Everything else (model overrides,
// default_model, context_window_tokens, max_agent_turns,
// default_location, service label) is read fresh via this on every
// request that needs it.
//
// Falls back to the last good config if the file is momentarily
// unreadable or invalid, rather than failing the request outright.
func (s *Server) liveConfig() *config.Config {
	if fresh, err := config.Load(s.cfgPath, models.Registry); err != nil {
		log.Warn("config reload failed, using last known config", "err", err)
		// Not thread-scoped — a bad edit to config.yaml affects every
		// thread going forward, so it belongs in the global event log
		// rather than attached to whichever request happened to trigger it.
		s.db.LogEvent("", "error", "config", "config reload failed, using last known config", map[string]interface{}{"err": err.Error()}, "")
	} else {
		s.cfgMu.Lock()
		s.cfg = fresh
		s.cfgMu.Unlock()
	}
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.cfg
}

// effectiveDefaultModel is the settings-panel override if one's been set,
// otherwise cfg's default_model. Settings panel changes take effect
// immediately (no restart); config.yaml is the factory default.
func (s *Server) effectiveDefaultModel(cfg *config.Config) string {
	if v, err := s.db.GetSetting("default_model"); err == nil && v != "" {
		return v
	}
	return cfg.DefaultModel
}

// spaHandler serves the embedded static build, falling back to
// index.html for any path that isn't a real file — adapter-static's
// SPA mode expects the server to do this for client-side routing.
//
// Explicit Cache-Control matters more than usual here: after a
// self-update rebuilds and restarts the binary, the browser has no way
// to know the server-side files changed unless told. Vite/SvelteKit's
// build hashes every filename under _app/immutable/ from its content, so
// those are safe to cache forever — a changed file gets a new URL,
// never the same one with different bytes. Everything else (index.html
// above all, since it's what points at the current hashes) must never
// be cached at all, or a stale index.html keeps requesting
// long-since-deleted hashed asset files after an update. Without this,
// browsers fall back to heuristic caching — Safari in particular caches
// aggressively enough that only a hard-refresh (impossible on mobile)
// would ever see a new build.
func spaHandler(staticFS fs.FS) http.Handler {
	// Neither Go's built-in table nor alpine's (absent) /etc/mime.types knows
	// .webmanifest, so FileServer would sniff it as text/plain. Browsers
	// tolerate that, but the manifest has a registered type; say it.
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
	fileServer := http.FileServer(http.FS(staticFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if path == "/" {
			path = "/index.html"
		}

		if _, err := fs.Stat(staticFS, path[1:]); err != nil {
			// A path under /_app/ is a build artifact (content-hashed immutable
			// assets, version.json, ...), never a client route — so there's no
			// SPA fallback for it. adapter-static falls back to index.html for
			// client-side routing only (/t/<id>, /), but a *missing asset*
			// means this URL belonged to an older build this binary no longer
			// ships, which serving index.html there would silently paper over:
			// a stale pre-self-update client (an old index.html + its cached
			// hashed files, or a browser holding an old session) would fetch an
			// HTML document at a .js/.json path and keep running old code
			// instead of failing and reloading onto the current build. A real
			// 404 makes that imported file fail loudly, so the next full load
			// naturally pulls the current index.html + current hashes.
			if strings.HasPrefix(path, "/_app/") {
				w.Header().Set("Cache-Control", "no-store")
				http.NotFound(w, r)
				return
			}
			serveIndexHTML(w, staticFS)
			return
		}

		if strings.HasPrefix(path, "/_app/immutable/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		}
		fileServer.ServeHTTP(w, r)
	})
}

// serveIndexHTML writes build/index.html's bytes directly rather than
// routing through http.FileServer with a rewritten path. FileServer treats
// any request whose URL.Path ends in "/index.html" as needing a canonical
// redirect that strips the suffix (Location: "./", so /index.html and /
// never both serve identical content as two separate URLs) — for the
// original request's path itself, not the rewritten one, so the browser
// resolves that redirect against wherever it actually navigated (e.g.
// "/t/<uuid>" → "/t/"). That's still not a real file, so this same
// fallback branch fires again, and again: an infinite redirect loop the
// browser eventually gives up on ("too many redirects"). Every client
// route besides "/" hits this fallback, so it has to avoid FileServer's
// redirect behavior entirely rather than just work around it once.
func serveIndexHTML(w http.ResponseWriter, staticFS fs.FS) {
	f, err := staticFS.Open("index.html")
	if err != nil {
		http.Error(w, "index.html not found", http.StatusInternalServerError)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.Copy(w, f)
}
