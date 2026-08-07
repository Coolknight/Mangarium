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
	libraryRoot string
	version     string
}

// New builds an API handler. libraryRoot is the only directory tree the
// browse/organize endpoints are allowed to touch — normally the volume a
// user mounts their manga library into inside the container (e.g.
// /library), configured via the MANGARIUM_LIBRARY_ROOT env var. version is
// surfaced via /api/health and /api/config so it's possible to confirm
// exactly which build is running instead of inferring it from behavior.
func New(tasks *task.Manager, reg *providers.Registry, libraryRoot, version string) *Handler {
	root, err := filepath.Abs(libraryRoot)
	if err != nil {
		root = libraryRoot
	}
	return &Handler{tasks: tasks, providers: reg, libraryRoot: filepath.Clean(root), version: version}
}

// Register mounts every API route on mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/health", h.handleHealth)
	mux.HandleFunc("GET /api/config", h.handleGetConfig)
	mux.HandleFunc("GET /api/browse", h.handleBrowse)
	mux.HandleFunc("GET /api/search", h.handleSearch)
	mux.HandleFunc("POST /api/tag", h.handleTagFolder)

	mux.HandleFunc("POST /api/tasks", h.handleCreateTasks)
	mux.HandleFunc("GET /api/tasks", h.handleListTasks)
	mux.HandleFunc("GET /api/tasks/{id}", h.handleGetTask)
	mux.HandleFunc("GET /api/tasks/{id}/logs", h.handleGetTaskLogs)
	mux.HandleFunc("POST /api/tasks/{id}/cancel", h.handleCancelTask)
}

func (h *Handler) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": h.version})
}

func (h *Handler) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"libraryRoot": h.libraryRoot, "version": h.version})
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
	switch provider {
	case model.ProviderAniList, model.ProviderMangaDex, model.ProviderMangaUpdates:
	default:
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
