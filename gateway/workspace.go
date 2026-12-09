// workspace.go serves a single thread's code_exec workspace file back
// over HTTP — the piece tools/show.go's tool_result URL points at.
// Nothing served an attachment/workspace file's raw bytes back to the
// browser before this (confirmed directly in the codebase while
// designing show — see docs/plans/show.md), so this is genuinely new
// plumbing, not a rewire of an existing route.
//
// This is a single-operator, no-user-auth deployment (same posture as
// every other /api/* route in this file), so there's no per-user
// ownership check to make beyond the path-traversal defense below —
// but that defense is real, not decorative: thread_id/filename are both
// taken directly from the URL, so a well-formed workspace path is
// enforced the same defensive way tools/view_image.go's
// resolveWorkspaceFilePath already enforces it for the Go tool handler
// side of the same contract.
package gateway

import (
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// maxWorkspaceFileServeBytes bounds how much of a workspace file this
// route ever reads into memory — defense in depth against an
// unexpectedly huge file ending up in a thread's workspace, independent
// of whatever cap the tool that wrote it already enforced (fetch_url's
// own 20MB cap, code_exec's chart output). Generous relative to
// anything a chat-driven artifact should actually be.
const maxWorkspaceFileServeBytes = 20 << 20 // 20MB

func (s *Server) handleGetWorkspaceFile(w http.ResponseWriter, r *http.Request) {
	threadID := r.PathValue("thread_id")
	filename := r.PathValue("filename")
	if threadID == "" || filename == "" {
		http.NotFound(w, r)
		return
	}

	cfg := s.liveConfig()
	if cfg.CodeExec.WorkspaceDir == "" {
		http.NotFound(w, r)
		return
	}

	// rel is checked against root (the real, trusted workspace directory),
	// never against the intermediate `filepath.Join(root, threadID)` —
	// threadID AND filename both come straight from the URL here (unlike
	// tools/view_image.go's resolveWorkspaceFilePath, where ctx.ThreadID is
	// always a server-generated UUID and only the relPath half is
	// attacker-influenced), so validating target against an
	// attacker-built intermediate base checks nothing: base itself could
	// already have escaped root via threadID alone (e.g. thread_id
	// "%2e%2e", which net/http's own ".." path-cleaning does NOT catch —
	// that only collapses a literal ".." segment in the raw request path,
	// not a percent-encoded one that decodes to ".." only after routing
	// matches {thread_id} as a single segment). Confirmed live: GET
	// /api/workspace/%2e%2e/secret.txt served a file one level above the
	// workspace root under the old base-relative check.
	root := cfg.CodeExec.WorkspaceDir
	target := filepath.Join(root, threadID, filename)
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		http.NotFound(w, r)
		return
	}

	f, err := os.Open(target) //nolint:gosec // G703: target is checked to stay under the workspace root just above
	if errors.Is(err, fs.ErrNotExist) {
		// Second tier: a thread inside a Field can also read the field's
		// shared, read-only directory (docs/plans/fields.md) — the same
		// fallback tools/view_image.go's resolveWorkspaceFilePath gives the
		// tool side, so a `show` of a shared file resolves here too. The
		// field id comes from the database, never the URL, and the path is
		// re-checked against the field's own directory (not just the
		// workspace root) since it's a fresh join.
		if fieldPath := s.fieldWorkspacePath(root, threadID, filename); fieldPath != "" {
			f, err = os.Open(fieldPath)
		}
	}
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxWorkspaceFileServeBytes+1))
	if err != nil || len(data) > maxWorkspaceFileServeBytes {
		http.Error(w, "file too large to serve", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", inertContentType(http.DetectContentType(data)))
	// Without nosniff a browser may second-guess the type above and render the bytes as HTML.
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data) //nolint:gosec // G705: Content-Type goes through inertContentType and nosniff is set, so HTML never renders
}

// inertContentType maps the content types a browser would execute or render as a document
// (HTML, and XML which can carry an XHTML/SVG namespace with script) to text/plain. The bytes
// in a workspace come from the open web (fetch_url) or model-written code, and this route is
// served from the app's own origin, so serving them as HTML would be stored XSS against the
// whole /api surface. Everything else, images, audio, PDFs, plain text, passes through.
func inertContentType(sniffed string) string {
	mediaType, _, _ := strings.Cut(sniffed, ";")
	switch strings.TrimSpace(strings.ToLower(mediaType)) {
	case "text/html", "text/xml", "application/xml", "application/xhtml+xml", "image/svg+xml":
		return "text/plain; charset=utf-8"
	}
	return sniffed
}

// fieldWorkspacePath resolves filename inside threadID's field's shared
// directory, or "" when the thread has no field or the path would escape
// that directory. Only ever consulted after the thread's own directory
// missed, so an own file shadows a shared one of the same name.
func (s *Server) fieldWorkspacePath(root, threadID, filename string) string {
	thread, err := s.db.GetThreadRaw(threadID)
	if err != nil || thread.FieldID == nil || *thread.FieldID == "" {
		return ""
	}
	base := filepath.Join(root, *thread.FieldID)
	target := filepath.Join(base, filename)
	rel, err := filepath.Rel(base, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return ""
	}
	return target
}
