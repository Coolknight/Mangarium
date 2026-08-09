// Package api exposes Mangarium's HTTP API: browsing the library
// filesystem, queuing organize tasks, and polling/cancelling them. It's
// mounted alongside the embedded frontend by internal/server.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Coolknight/Mangarium/internal/auth"
	"github.com/Coolknight/Mangarium/internal/model"
	"github.com/Coolknight/Mangarium/internal/parser"
	"github.com/Coolknight/Mangarium/internal/providers"
	"github.com/Coolknight/Mangarium/internal/scanner"
	"github.com/Coolknight/Mangarium/internal/task"
)

// Handler serves Mangarium's REST API under /api/.
type Handler struct {
	tasks       *task.Manager
	providers   *providers.Registry
	auth        *auth.Auth
	libraryRoot string
	version     string
}

// New builds an API handler. libraryRoot is the only directory tree the
// browse/organize endpoints are allowed to touch — normally the volume a
// user mounts their manga library into inside the container (e.g.
// /library), configured via the MANGARIUM_LIBRARY_ROOT env var. version is
// surfaced via /api/health and /api/config so it's possible to confirm
// exactly which build is running instead of inferring it from behavior.
// authSvc gates every route below except health/auth-status/login/logout -
// see its own doc comment for when it's actually enforced.
func New(tasks *task.Manager, reg *providers.Registry, authSvc *auth.Auth, libraryRoot, version string) *Handler {
	root, err := filepath.Abs(libraryRoot)
	if err != nil {
		root = libraryRoot
	}
	return &Handler{tasks: tasks, providers: reg, auth: authSvc, libraryRoot: filepath.Clean(root), version: version}
}

// Register mounts every API route on mux. Health, auth-status, login, and
// logout are always reachable without a session - everything else requires
// one whenever auth.Auth.Enabled() is true.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/health", h.handleHealth)
	mux.HandleFunc("GET /api/auth-status", h.handleAuthStatus)
	mux.HandleFunc("POST /api/login", h.handleLogin)
	mux.HandleFunc("POST /api/logout", h.handleLogout)

	mux.HandleFunc("GET /api/config", h.requireAuth(h.handleGetConfig))
	mux.HandleFunc("GET /api/browse", h.requireAuth(h.handleBrowse))
	mux.HandleFunc("GET /api/search", h.requireAuth(h.handleSearch))
	mux.HandleFunc("POST /api/tag", h.requireAuth(h.handleTagFolder))
	mux.HandleFunc("POST /api/untag", h.requireAuth(h.handleUntagFolder))

	mux.HandleFunc("POST /api/tasks", h.requireAuth(h.handleCreateTasks))
	mux.HandleFunc("GET /api/tasks", h.requireAuth(h.handleListTasks))
	mux.HandleFunc("DELETE /api/tasks", h.requireAuth(h.handleClearFinishedTasks))
	mux.HandleFunc("GET /api/tasks/{id}", h.requireAuth(h.handleGetTask))
	mux.HandleFunc("DELETE /api/tasks/{id}", h.requireAuth(h.handleDeleteTask))
	mux.HandleFunc("GET /api/tasks/{id}/logs", h.requireAuth(h.handleGetTaskLogs))
	mux.HandleFunc("POST /api/tasks/{id}/cancel", h.requireAuth(h.handleCancelTask))
}

// requireAuth rejects the request with 401 unless auth.Auth says it's
// carrying a valid session (or auth is disabled entirely, in which case
// every request passes through unchanged).
func (h *Handler) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.auth.IsAuthenticated(r) {
			writeError(w, http.StatusUnauthorized, errors.New("authentication required"))
			return
		}
		next(w, r)
	}
}

func (h *Handler) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{
		"authEnabled":   h.auth.Enabled(),
		"authenticated": h.auth.IsAuthenticated(r),
	})
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (h *Handler) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("invalid request body: %w", err))
		return
	}
	if !h.auth.CheckCredentials(req.Username, req.Password) {
		// A fixed delay on failed attempts only - a real login never
		// waits on this, so it costs nothing for legitimate use while
		// still slowing down naive brute-force guessing.
		time.Sleep(400 * time.Millisecond)
		writeError(w, http.StatusUnauthorized, errors.New("invalid username or password"))
		return
	}
	h.auth.SetSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *Handler) handleLogout(w http.ResponseWriter, r *http.Request) {
	h.auth.ClearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *Handler) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": h.version})
}

func (h *Handler) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"libraryRoot": h.libraryRoot,
		"version":     h.version,
		// Only the providers actually registered - AniList/MangaDex/
		// MangaUpdates always are; ComicVine/Metron only if their
		// credentials were configured - so the frontend never offers a
		// provider that would just fail on every request.
		"providers": h.providers.Names(),
	})
}

// resolvePath maps a client-supplied path (normally one Mangarium itself
// returned from a previous /api/browse call) to an absolute path, and
// rejects anything that would escape libraryRoot — the library root is a
// Docker volume mount, but this guards against a path-traversal payload
// ("../../etc") reaching the host filesystem regardless.
func (h *Handler) resolvePath(userPath string) (string, error) {
	if userPath == "" {
		return h.libraryRoot, nil
	}
	clean := filepath.Clean(userPath)
	if !filepath.IsAbs(clean) {
		clean = filepath.Join(h.libraryRoot, clean)
	}
	rel, err := filepath.Rel(h.libraryRoot, clean)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q is outside the library root %q", userPath, h.libraryRoot)
	}
	return clean, nil
}

func (h *Handler) handleBrowse(w http.ResponseWriter, r *http.Request) {
	target, err := h.resolvePath(r.URL.Query().Get("path"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	entries, err := scanner.ListDir(target)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	for i := range entries {
		if entries[i].IsDir {
			entries[i].IsOrganized = h.tasks.IsOrganized(entries[i].Path)
		}
	}

	var parent string
	if target != h.libraryRoot {
		parent = filepath.Dir(target)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":    target,
		"parent":  parent,
		"root":    h.libraryRoot,
		"entries": entries,
	})
}

// handleSearch looks up series by title on the given provider, for the
// "search and pick" tagging flow in the Library UI.
func (h *Handler) handleSearch(w http.ResponseWriter, r *http.Request) {
	providerName := model.ProviderName(r.URL.Query().Get("provider"))
	query := strings.TrimSpace(r.URL.Query().Get("query"))
	if query == "" {
		writeError(w, http.StatusBadRequest, errors.New("query must not be empty"))
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	results, err := h.providers.Search(ctx, providerName, query)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

type tagFolderRequest struct {
	Path     string `json:"path"`
	Provider string `json:"provider"`
	ID       string `json:"id"`
}

// handleTagFolder appends a "{Provider-ID}" tag to an untagged folder's
// name so it can be identified on the next organize run. It only renames
// the folder - it doesn't fetch metadata or touch any files inside it,
// since the point is just to mark which series this is; the actual
// metadata lookup happens later, when the folder is organized.
func (h *Handler) handleTagFolder(w http.ResponseWriter, r *http.Request) {
	var req tagFolderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("invalid request body: %w", err))
		return
	}

	provider := model.ProviderName(req.Provider)
	if _, err := h.providers.Get(provider); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("unknown provider %q", req.Provider))
		return
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		writeError(w, http.StatusBadRequest, errors.New("id must not be empty"))
		return
	}

	resolved, err := h.resolvePath(req.Path)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	info, err := os.Stat(resolved)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if !info.IsDir() {
		writeError(w, http.StatusBadRequest, fmt.Errorf("%q is not a directory", req.Path))
		return
	}

	if existingRef, _ := parser.ParseFolderTag(info.Name()); existingRef != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("folder already tagged %s-%s", existingRef.Provider, existingRef.ID))
		return
	}

	ref := model.SeriesRef{Provider: provider, ID: id}
	newName := strings.TrimSpace(info.Name()) + " " + parser.FormatFolderTag(ref)
	newPath := filepath.Join(filepath.Dir(resolved), newName)

	if _, err := os.Stat(newPath); err == nil {
		writeError(w, http.StatusConflict, fmt.Errorf("a folder named %q already exists", newName))
		return
	}
	if err := os.Rename(resolved, newPath); err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Errorf("rename: %w", err))
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"path": newPath,
		"name": newName,
		"ref":  ref,
	})
}

type untagFolderRequest struct {
	Path string `json:"path"`
}

// handleUntagFolder strips a "{Provider-ID}" tag off a folder's name,
// undoing handleTagFolder (or an organize run's own rename) without
// needing shell/OS access. Only renames the folder - nothing inside it,
// and nothing already-organized (file names, ComicInfo.xml) is touched.
func (h *Handler) handleUntagFolder(w http.ResponseWriter, r *http.Request) {
	var req untagFolderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("invalid request body: %w", err))
		return
	}

	resolved, err := h.resolvePath(req.Path)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	info, err := os.Stat(resolved)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if !info.IsDir() {
		writeError(w, http.StatusBadRequest, fmt.Errorf("%q is not a directory", req.Path))
		return
	}

	ref, cleanName := parser.ParseFolderTag(info.Name())
	if ref == nil {
		writeError(w, http.StatusBadRequest, errors.New("folder is not tagged"))
		return
	}
	if cleanName == "" {
		writeError(w, http.StatusBadRequest, errors.New("folder name is only a tag - nothing would be left to rename it to"))
		return
	}

	newPath := filepath.Join(filepath.Dir(resolved), cleanName)
	if newPath != resolved {
		if _, err := os.Stat(newPath); err == nil {
			writeError(w, http.StatusConflict, fmt.Errorf("a folder named %q already exists", cleanName))
			return
		}
		if err := os.Rename(resolved, newPath); err != nil {
			writeError(w, http.StatusInternalServerError, fmt.Errorf("rename: %w", err))
			return
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"path": newPath,
		"name": cleanName,
	})
}

type createTasksRequest struct {
	FolderPaths []string `json:"folderPaths"`
}

func (h *Handler) handleCreateTasks(w http.ResponseWriter, r *http.Request) {
	var req createTasksRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("invalid request body: %w", err))
		return
	}
	if len(req.FolderPaths) == 0 {
		writeError(w, http.StatusBadRequest, errors.New("folderPaths must not be empty"))
		return
	}

	type failure struct {
		Path  string `json:"path"`
		Error string `json:"error"`
	}
	// Non-nil even when empty: encoding/json marshals a nil slice as
	// `null`, and the frontend does tasks.length / failures.length right
	// after this call - a `null` field would throw instead of reading 0.
	created := []any{}
	failures := []failure{}

	for _, p := range req.FolderPaths {
		resolved, err := h.resolvePath(p)
		if err != nil {
			failures = append(failures, failure{Path: p, Error: err.Error()})
			continue
		}
		t, err := h.tasks.Enqueue(resolved)
		if err != nil {
			failures = append(failures, failure{Path: p, Error: err.Error()})
			continue
		}
		created = append(created, t)
	}

	status := http.StatusCreated
	if len(created) == 0 {
		status = http.StatusBadRequest
	}
	writeJSON(w, status, map[string]any{"tasks": created, "failures": failures})
}

func (h *Handler) handleListTasks(w http.ResponseWriter, r *http.Request) {
	tasks, err := h.tasks.List()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": tasks})
}

func (h *Handler) handleGetTask(w http.ResponseWriter, r *http.Request) {
	t, err := h.tasks.Get(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if t == nil {
		writeError(w, http.StatusNotFound, fmt.Errorf("task %q not found", r.PathValue("id")))
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (h *Handler) handleGetTaskLogs(w http.ResponseWriter, r *http.Request) {
	logs, err := h.tasks.Logs(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": logs})
}

func (h *Handler) handleCancelTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.tasks.Cancel(id); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	t, err := h.tasks.Get(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

// handleDeleteTask removes a single finished task and its log. Cancel it
// first if it's still pending/running/cancelling - Delete rejects that so
// a row can't disappear out from under a worker still writing progress to it.
func (h *Handler) handleDeleteTask(w http.ResponseWriter, r *http.Request) {
	if err := h.tasks.Delete(r.PathValue("id")); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleClearFinishedTasks bulk-removes every task that isn't still
// pending/running/cancelling, for the task list's "Clear finished" button.
func (h *Handler) handleClearFinishedTasks(w http.ResponseWriter, r *http.Request) {
	n, err := h.tasks.DeleteFinished()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"deleted": n})
}
