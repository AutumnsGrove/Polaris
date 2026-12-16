package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// wsReadLimit bounds a single incoming WebSocket frame. ClientMessage is
// always small text (a chat message plus a few scalar fields — see
// protocol.go; attachments are uploaded separately over REST and
// referenced by ID, never inlined here), so this is generous headroom,
// not a tight fit — it exists only to stop an oversized frame from a
// misbehaving or hostile client from pressuring memory on the Le Potato
// SBC, which gorilla/websocket's unset-by-default limit does nothing to
// prevent.
const wsReadLimit = 1 << 20 // 1 MiB

var upgrader = websocket.Upgrader{
	// This is a same-origin check, not authentication — it doesn't
	// replace the Tailscale-only network boundary, it closes the gap in
	// it. Without this, any page loaded in the operator's own browser
	// (which does have tailnet access) could open a cross-site WebSocket
	// here (CSWSH) and drive full agent turns on the operator's behalf —
	// worse than a blind CSRF POST, since the attacker's own page
	// receives every streamed event, so it can read chat output and
	// burn the operator's OpenRouter/Brave/Parallel budget. A request
	// with no Origin header (a non-browser client, or a same-origin
	// proxy that strips it) is let through — there's nothing to compare
	// against, and this check exists to stop a *browser* acting
	// cross-origin, not to gate non-browser access.
	CheckOrigin: func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		if origin == "" {
			return true
		}
		u, err := url.Parse(origin)
		return err == nil && u.Host == r.Host
	},
}

// pongWait/pingPeriod implement a standard gorilla/websocket keepalive:
// without a read deadline, a half-open connection (the client's machine
// sleeps or loses network without sending a clean close frame) never
// produces a ReadJSON error, so the per-connection goroutine — and the
// read loop below — blocks forever. Sending a ping well before the
// deadline expires, and resetting the deadline on every pong, means a
// genuinely alive-but-quiet connection stays open while a truly dead one
// gets noticed and cleaned up within pongWait.
const (
	pongWait   = 60 * time.Second
	pingPeriod = (pongWait * 9) / 10
)

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Warn("websocket upgrade failed", "err", err)
		s.db.LogEvent("", "warn", "ws", "websocket upgrade failed", map[string]interface{}{"err": err.Error()}, "")
		return
	}
	defer conn.Close()
	conn.SetReadLimit(wsReadLimit)

	// gorilla/websocket connections aren't safe for concurrent writes;
	// emit() is called synchronously from the agent loop on this same
	// goroutine, so a mutex is defensive but cheap insurance against
	// future concurrent use (e.g. a heartbeat goroutine).
	var writeMu sync.Mutex
	send := func(evt ServerEvent) {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = conn.WriteJSON(evt)
	}

	// A failed SetReadDeadline means the connection is already dead; the read loop's next
	// ReadMessage returns that error, which is where it's handled.
	_ = conn.SetReadDeadline(time.Now().Add(pongWait))
	conn.SetPongHandler(func(string) error {
		_ = conn.SetReadDeadline(time.Now().Add(pongWait))
		return nil
	})

	// pingDone stops the keepalive goroutine below when this connection's
	// read loop returns — otherwise every closed connection would leak
	// one goroutine ticking forever.
	pingDone := make(chan struct{})
	defer close(pingDone)
	go func() {
		ticker := time.NewTicker(pingPeriod)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				writeMu.Lock()
				err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(10*time.Second))
				writeMu.Unlock()
				if err != nil {
					return // connection's already going away; ReadJSON below will notice
				}
			case <-pingDone:
				return
			}
		}
	}()

	// cancelSlot wraps a turn's cancel func behind a pointer so the
	// "clear the slot when this turn finishes" step below can check
	// pointer identity — plain context.CancelFunc values aren't
	// comparable in Go, and without this check, turn A finishing after
	// turn B has already started (a "stop" cancelled A, but its goroutine
	// hadn't reached this cleanup yet when B's ReadJSON returned) could
	// null out B's still-in-flight cancel func, silently breaking "stop"
	// for B. Only one turn runs at a time per connection (the frontend
	// disables the composer while busy), so a single slot is enough — it
	// just needs to be the RIGHT turn's slot being cleared.
	type cancelSlot struct{ cancel context.CancelFunc }
	var cancelMu sync.Mutex
	var current *cancelSlot

	// One broker per connection, reused across every turn sent on it —
	// see location_broker.go. A turn that never calls RequestLocation
	// just never touches it.
	var locationBroker connLocationBroker

	// ghostThreadIDs collects every still-ghost thread id seen on this
	// connection — real, server-resolved thread ids now (a ghost thread is
	// a fully real row from its first turn, see store.go's ghost schema
	// comment), not the client-minted ones the old design used. Fed by
	// noteGhostThread, which handleTurn calls once it has resolved this
	// turn's ghost status (covers both a brand-new ghost thread's creation
	// turn and every continuation turn, de-duped by id). Feeds two
	// separate cleanups below: the code_exec/attachment workspace
	// directory purge (a filesystem resource, not a store.Store row,
	// so it needs its own cleanup regardless of what happens to the row),
	// and the new DB delete-sweep for any thread that's still ghost (i.e.
	// was never promoted) when this connection goes away. Only ever
	// mutated from this loop's own goroutine, read only after the read
	// loop below has already returned, so no locking is needed for the
	// slice itself.
	var ghostThreadIDs []string
	noteGhostThread := func(threadID string) {
		for _, id := range ghostThreadIDs {
			if id == threadID {
				return
			}
		}
		ghostThreadIDs = append(ghostThreadIDs, threadID)
	}

	// connWG tracks every goroutine this connection's turns spawn that can
	// still be writing to the database after handleTurn itself returns —
	// the top-level turn goroutine below, plus every detached compaction/
	// suggestions/verification enrichment handleTurn spawns via
	// trackBackground. The disconnect-sweep defer below Waits on this
	// before deleting an abandoned ghost thread, so a still-running write
	// can never race a delete out from under it (or resurrect a row
	// moments after it's gone). Tracking is unconditional — every turn on
	// this connection, not just ghost ones — since a continuation turn's
	// ghost status isn't known until partway through handleTurn runs;
	// gating the tracking itself on ghost-ness would be circular. Cost is
	// negligible: this file's own existing invariant is at most one
	// top-level turn in flight per connection, so Wait() returns instantly
	// whenever nothing's outstanding.
	var connWG sync.WaitGroup
	trackBackground := func(fn func()) {
		connWG.Add(1)
		go func() {
			defer connWG.Done()
			fn()
		}()
	}

	// Wait out every in-flight write for this connection's ghost threads,
	// then — for each one still actually tagged ghost (i.e. never
	// promoted; GetThreadRaw is re-checked here rather than trusting
	// ghostThreadIDs' membership alone, since a promote could have landed
	// after the id was first noted) — hard-delete the row and purge its
	// code_exec/attachment workspace directory (a filesystem resource,
	// not a store.Store row, so it needs its own cleanup independent of
	// the DB delete). Checking ghost status before doing either is what
	// keeps a promoted thread's workspace directory (still live/in-use)
	// from being deleted out from under it — the DB delete alone is
	// already race-safe via DeleteThreadPermanently's `ghost = 1`
	// condition, but os.RemoveAll has no such guard of its own.
	defer func() {
		if len(ghostThreadIDs) == 0 {
			return
		}
		connWG.Wait()
		workspaceDir := s.liveConfig().CodeExec.WorkspaceDir
		for _, id := range ghostThreadIDs {
			thread, err := s.db.GetThreadRaw(id)
			if err != nil || !thread.Ghost {
				continue // promoted (or already gone) — leave it alone entirely
			}
			if err := s.db.DeleteThreadPermanently(id); err != nil {
				log.Warn("failed to delete abandoned ghost thread", "thread", id, "err", err)
			}
			if workspaceDir == "" {
				continue
			}
			if err := os.RemoveAll(filepath.Join(workspaceDir, id)); err != nil {
				log.Warn("failed to clean up ghost thread workspace directory", "thread", id, "err", err)
			}
		}
	}()

	for {
		var msg ClientMessage
		if err := conn.ReadJSON(&msg); err != nil {
			var closeErr *websocket.CloseError
			if !errors.As(err, &closeErr) {
				// A clean close (browser tab closed, navigated away) always
				// comes back as *websocket.CloseError — anything else is a
				// real protocol violation (garbage frame, JSON that doesn't
				// match ClientMessage) or a read timeout from a half-open
				// connection, worth a trace since it's either a client bug
				// or someone probing the endpoint.
				log.Warn("websocket read failed", "err", err)
				s.db.LogEvent("", "warn", "ws", "websocket read failed", map[string]interface{}{"err": err.Error()}, "")
			}
			// Deliberately NOT cancelling `current` here. A dropped
			// connection is not the same as the user hitting Stop — a
			// backgrounded mobile tab or a brief network blip closes the
			// socket the same way a deliberate close does, and used to
			// silently truncate the in-flight turn mid-tool-call, still
			// persisting a "done" answer with whatever partial content had
			// streamed so far. handleTurn's turnCtx is already derived from
			// context.Background(), not this connection's lifetime, so it's
			// safe to just let the goroutine keep running unattended — it
			// persists straight to the DB (see handleTurn/logTurnEvent) and
			// a later reconnect resyncs from there (see AppState's
			// resyncAfterReconnect). Only an explicit "stop" message, below,
			// should ever call current.cancel().
			return // client disconnected or sent garbage
		}

		// App-level heartbeat, distinct from the gorilla-level ping/pong
		// keepalive above: that one is transport-only (the browser answers it
		// internally and no JS ever sees it) and fires every 54s, far too slow
		// to read as a pulse. The frontend pings every 2s instead and draws one
		// beat in the sidebar's connection trace per pong (see ws.ts's
		// HEARTBEAT_MS and Sidebar.svelte's .trace) — so what's on screen is a
		// measurement of this socket rather than an animation that would keep
		// looping even if the connection had silently stopped answering.
		//
		// Must be handled here, before TryStartTurn below: a "ping" carries no
		// Content and would otherwise be taken for a turn.
		if msg.Type == "ping" {
			send(ServerEvent{Type: "pong"})
			continue
		}

		if msg.Type == "stop" {
			cancelMu.Lock()
			if current != nil {
				current.cancel()
			}
			cancelMu.Unlock()
			continue
		}

		if msg.Type == "location_response" {
			locationBroker.deliver(msg.UserLocation)
			continue
		}

		// Reject new turns once a self-update restart is underway (see
		// Server.TryStartTurn/BeginShutdown's doc comments) — starting one
		// now would just mean it gets killed mid-flight moments later when
		// the process actually exits. The client sees a normal error and
		// can retry once its reconnect lands on the new binary.
		if !s.TryStartTurn() {
			log.Info("rejected a new turn during shutdown", "thread", msg.ThreadID)
			send(ServerEvent{Type: "error", ThreadID: msg.ThreadID, Message: "the server is restarting — please retry in a few seconds"})
			continue
		}

		// Only one turn runs at a time per connection — the frontend
		// enforces this by disabling the composer while busy (see
		// AppState.busy in state.svelte.ts), but that's a client-side
		// courtesy, not a guarantee: a double-submit race, a buggy/stale
		// client, or anything else that gets two "message" frames onto the
		// wire before the first turn finishes would otherwise spawn a
		// second handleTurn goroutine here and silently overwrite `current`
		// with its cancel func — orphaning the first turn's "stop"
		// capability with no way to cancel it anymore. Reject outright
		// instead of accepting a race the rest of this file was never
		// built to handle two of at once.
		cancelMu.Lock()
		if current != nil {
			cancelMu.Unlock()
			s.FinishTurn() // matches the TryStartTurn above — this turn never actually starts
			log.Warn("rejected a new turn while one was already in flight on this connection", "thread", msg.ThreadID)
			s.db.LogEvent(msg.ThreadID, "warn", "ws", "rejected concurrent turn on the same connection", nil, "")
			send(ServerEvent{Type: "error", ThreadID: msg.ThreadID, Message: "a response is already in progress on this connection — please wait for it to finish"})
			continue
		}
		turnCtx, cancel := context.WithCancel(context.Background())
		slot := &cancelSlot{cancel: cancel}
		current = slot
		cancelMu.Unlock()

		// requestLocation lets handleTurn ask this specific browser for a
		// live GPS fix mid-turn, keyed to whatever thread ID that turn
		// actually resolves (a brand-new thread's ID isn't known yet at
		// this point — msg.ThreadID is empty — so handleTurn passes its
		// own resolved threadID through at call time rather than this
		// closure capturing the wrong one).
		requestLocation := func(waitCtx context.Context, threadID string) (string, bool) {
			return locationBroker.request(waitCtx, send, threadID)
		}

		sendID := s.registerTurnSend(send)

		connWG.Add(1)
		go func(ctx context.Context, cancel context.CancelFunc, msg ClientMessage) {
			defer connWG.Done()
			defer cancel()
			defer s.FinishTurn()
			defer s.unregisterTurnSend(sendID)
			// Must be a defer, not plain code after handleTurn below — a
			// panic there (recovered just below, so the process survives)
			// would otherwise skip straight past this cleanup, leaving
			// `current` permanently non-nil and wedging every future turn
			// on this connection behind the "already in progress" check
			// above for good, with no way to clear it short of reconnecting.
			defer func() {
				cancelMu.Lock()
				if current == slot {
					current = nil
				}
				cancelMu.Unlock()
			}()
			// net/http recovers a panic in a handler running synchronously
			// under ServeHTTP, but this goroutine runs outside that call
			// stack — an unrecovered panic here (a bug three tool calls
			// deep, say) would otherwise crash the entire process, taking
			// down every other in-flight thread with it. Turn it into a
			// normal error event instead: the user sees a failed turn, not
			// a dead server.
			defer func() {
				if r := recover(); r != nil {
					log.Error("panic in turn goroutine", "thread", msg.ThreadID, "panic", r)
					s.db.LogEvent(msg.ThreadID, "error", "turn", "panic during turn", map[string]interface{}{"panic": fmt.Sprint(r)}, "")
					send(ServerEvent{Type: "error", ThreadID: msg.ThreadID, Message: "internal error — please retry"})
				}
			}()
			// Release this connection's "turn in flight" slot as the "done"
			// frame goes out, not afterwards in this goroutine's deferred
			// cleanup: "done" is what tells the client input is re-enabled
			// (protocol.go's "done" doc comment), so a client that sends its
			// next message the instant it reads "done" must be accepted.
			// Clearing only after handleTurn returned left a window — the
			// post-"done" spawns and defers — in which that next message was
			// rejected as "a response is already in progress"; it raced in CI
			// on TestWebSocket_FieldMemoryModes, whose turn helper sends the
			// next message the moment it reads "done". Cleared under writeMu
			// before the frame is written so a new turn's events can never
			// overtake this turn's "done" on the wire.
			turnSend := func(evt ServerEvent) {
				if evt.Type != "done" {
					send(evt)
					return
				}
				writeMu.Lock()
				defer writeMu.Unlock()
				cancelMu.Lock()
				if current == slot {
					current = nil
				}
				cancelMu.Unlock()
				_ = conn.WriteJSON(evt)
			}
			msg.OffersVisuals = true
			s.handleTurn(ctx, msg, turnSend, requestLocation, trackBackground, noteGhostThread)
		}(turnCtx, cancel, msg)
	}
}
