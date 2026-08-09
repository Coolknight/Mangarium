package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Coolknight/Mangarium/internal/auth"
	"github.com/Coolknight/Mangarium/internal/model"
	"github.com/Coolknight/Mangarium/internal/providers"
	"github.com/Coolknight/Mangarium/internal/scanner"
	"github.com/Coolknight/Mangarium/internal/store"
	"github.com/Coolknight/Mangarium/internal/task"
)

func newTestHandler(t *testing.T) (*http.ServeMux, string) {
	t.Helper()
	return newTestHandlerWithAuth(t, auth.New("", "", nil))
}

func newTestHandlerWithAuth(t *testing.T, authSvc *auth.Auth) (*http.ServeMux, string) {
	t.Helper()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "Dragon Ball {AniList-223}"), 0o755)
	os.MkdirAll(filepath.Join(root, "Naruto"), 0o755)

	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	reg := providers.NewRegistry(nil)
	mgr := task.NewManager(st, reg, 1)
	mux := http.NewServeMux()
	New(mgr, reg, authSvc, root, "test").Register(mux)
	return mux, root
}

func doJSON(t *testing.T, mux *http.ServeMux, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(data)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestHandleBrowseListsRoot(t *testing.T) {
	mux, _ := newTestHandler(t)
	rec := doJSON(t, mux, http.MethodGet, "/api/browse", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Entries []struct {
			Name     string `json:"name"`
			IsTagged bool   `json:"isTagged"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Entries) != 2 {
		t.Fatalf("got %d entries, want 2", len(resp.Entries))
	}
	foundTagged := false
	for _, e := range resp.Entries {
		if e.Name == "Dragon Ball {AniList-223}" && e.IsTagged {
			foundTagged = true
		}
	}
	if !foundTagged {
		t.Error("expected the AniList-tagged folder to be marked isTagged")
	}
}

func TestHandleBrowseRejectsPathTraversal(t *testing.T) {
	mux, _ := newTestHandler(t)
	rec := doJSON(t, mux, http.MethodGet, "/api/browse?path=../../../../etc", nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400 for a path-traversal attempt; body = %s", rec.Code, rec.Body.String())
	}
}

func TestCreateListGetCancelTaskFlow(t *testing.T) {
	mux, root := newTestHandler(t)
	seriesPath := filepath.Join(root, "Naruto")

	rec := doJSON(t, mux, http.MethodPost, "/api/tasks", createTasksRequest{FolderPaths: []string{seriesPath}})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var createResp struct {
		Tasks []model.Task `json:"tasks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &createResp); err != nil {
		t.Fatal(err)
	}
	if len(createResp.Tasks) != 1 {
		t.Fatalf("got %d tasks, want 1", len(createResp.Tasks))
	}
	id := createResp.Tasks[0].ID

	rec = doJSON(t, mux, http.MethodGet, "/api/tasks", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d", rec.Code)
	}

	rec = doJSON(t, mux, http.MethodGet, "/api/tasks/"+id, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, mux, http.MethodGet, "/api/tasks/does-not-exist", nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("get missing task status = %d, want 404", rec.Code)
	}

	rec = doJSON(t, mux, http.MethodPost, "/api/tasks/"+id+"/cancel", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var cancelled model.Task
	if err := json.Unmarshal(rec.Body.Bytes(), &cancelled); err != nil {
		t.Fatal(err)
	}
	if cancelled.Status != model.TaskCancelled {
		t.Errorf("status after cancel = %q, want cancelled (task was still pending)", cancelled.Status)
	}

	// The task is now cancelled (finished) - deleting it should succeed.
	rec = doJSON(t, mux, http.MethodDelete, "/api/tasks/"+id, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, mux, http.MethodGet, "/api/tasks/"+id, nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("get after delete status = %d, want 404", rec.Code)
	}
}

func TestDeleteTaskRejectsActiveTask(t *testing.T) {
	mux, root := newTestHandler(t)
	seriesPath := filepath.Join(root, "Naruto")

	rec := doJSON(t, mux, http.MethodPost, "/api/tasks", createTasksRequest{FolderPaths: []string{seriesPath}})
	var createResp struct {
		Tasks []model.Task `json:"tasks"`
	}
	json.Unmarshal(rec.Body.Bytes(), &createResp)
	id := createResp.Tasks[0].ID

	// The task manager in this test isn't started, so it stays pending -
	// deleting an unfinished task must be rejected.
	rec = doJSON(t, mux, http.MethodDelete, "/api/tasks/"+id, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("delete pending task status = %d, want 400, body = %s", rec.Code, rec.Body.String())
	}
}

func TestClearFinishedTasksLeavesActiveTasksAlone(t *testing.T) {
	mux, root := newTestHandler(t)

	rec := doJSON(t, mux, http.MethodPost, "/api/tasks", createTasksRequest{FolderPaths: []string{
		filepath.Join(root, "Naruto"),
		filepath.Join(root, "Dragon Ball {AniList-223}"),
	}})
	var createResp struct {
		Tasks []model.Task `json:"tasks"`
	}
	json.Unmarshal(rec.Body.Bytes(), &createResp)
	pendingID, toCancelID := createResp.Tasks[0].ID, createResp.Tasks[1].ID

	rec = doJSON(t, mux, http.MethodPost, "/api/tasks/"+toCancelID+"/cancel", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, mux, http.MethodDelete, "/api/tasks", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("clear finished status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var clearResp struct {
		Deleted int64 `json:"deleted"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &clearResp); err != nil {
		t.Fatal(err)
	}
	if clearResp.Deleted != 1 {
		t.Errorf("deleted = %d, want 1 (only the cancelled task)", clearResp.Deleted)
	}

	if rec := doJSON(t, mux, http.MethodGet, "/api/tasks/"+pendingID, nil); rec.Code != http.StatusOK {
		t.Errorf("pending task should have survived clear-finished, get status = %d", rec.Code)
	}
	if rec := doJSON(t, mux, http.MethodGet, "/api/tasks/"+toCancelID, nil); rec.Code != http.StatusNotFound {
		t.Errorf("cancelled task should have been removed, get status = %d, want 404", rec.Code)
	}
}

func TestCreateTasksRejectsPathOutsideRoot(t *testing.T) {
	mux, _ := newTestHandler(t)
	rec := doJSON(t, mux, http.MethodPost, "/api/tasks", createTasksRequest{FolderPaths: []string{"/etc/passwd"}})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

// fakeSearchProvider lets TestSearch exercise the /api/search route without
// hitting a real provider API.
type fakeSearchProvider struct {
	name    model.ProviderName
	results []model.SearchResult
}

func (f *fakeSearchProvider) Name() model.ProviderName { return f.name }
func (f *fakeSearchProvider) FetchSeries(ctx context.Context, id string) (*model.SeriesMetadata, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeSearchProvider) Search(ctx context.Context, query string) ([]model.SearchResult, error) {
	if query != "Wistoria" {
		return nil, fmt.Errorf("unexpected query %q", query)
	}
	return f.results, nil
}

func TestSearch(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	reg := providers.NewRegistry(nil)
	reg.Register(&fakeSearchProvider{
		name: model.ProviderAniList,
		results: []model.SearchResult{
			{Ref: model.SeriesRef{Provider: model.ProviderAniList, ID: "125116"}, Title: "Wistoria: Wand and Sword", Year: 2020},
		},
	})
	mgr := task.NewManager(st, reg, 1)
	mux := http.NewServeMux()
	New(mgr, reg, auth.New("", "", nil), root, "test").Register(mux)

	rec := doJSON(t, mux, http.MethodGet, "/api/search?provider=AniList&query=Wistoria", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Results []model.SearchResult `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Results) != 1 || resp.Results[0].Title != "Wistoria: Wand and Sword" {
		t.Errorf("results = %+v", resp.Results)
	}
}

func TestSearchRejectsEmptyQuery(t *testing.T) {
	mux, _ := newTestHandler(t)
	rec := doJSON(t, mux, http.MethodGet, "/api/search?provider=AniList&query=", nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400 for an empty query", rec.Code)
	}
}

func TestSearchRejectsUnknownProvider(t *testing.T) {
	mux, _ := newTestHandler(t)
	rec := doJSON(t, mux, http.MethodGet, "/api/search?provider=GoogleBooks&query=Wistoria", nil)
	if rec.Code != http.StatusBadGateway && rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want an error status for an unknown provider", rec.Code)
	}
}

func TestTagFolder(t *testing.T) {
	mux, root := newTestHandler(t)
	untagged := filepath.Join(root, "Naruto")

	rec := doJSON(t, mux, http.MethodPost, "/api/tag", tagFolderRequest{Path: untagged, Provider: "AniList", ID: "30013"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Path string          `json:"path"`
		Name string          `json:"name"`
		Ref  model.SeriesRef `json:"ref"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	wantPath := filepath.Join(root, "Naruto {AniList-30013}")
	if resp.Path != wantPath {
		t.Errorf("path = %q, want %q", resp.Path, wantPath)
	}
	if resp.Ref.Provider != model.ProviderAniList || resp.Ref.ID != "30013" {
		t.Errorf("ref = %+v", resp.Ref)
	}
	if _, err := os.Stat(wantPath); err != nil {
		t.Errorf("renamed folder should exist on disk: %v", err)
	}
	if _, err := os.Stat(untagged); !os.IsNotExist(err) {
		t.Errorf("old untagged path should no longer exist, stat err = %v", err)
	}
}

func TestTagFolderRejectsAlreadyTaggedFolder(t *testing.T) {
	mux, root := newTestHandler(t)
	tagged := filepath.Join(root, "Dragon Ball {AniList-223}")

	rec := doJSON(t, mux, http.MethodPost, "/api/tag", tagFolderRequest{Path: tagged, Provider: "MangaDex", ID: "abc"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s, want 400 for an already-tagged folder", rec.Code, rec.Body.String())
	}
}

func TestTagFolderRejectsUnknownProviderAndEmptyID(t *testing.T) {
	mux, root := newTestHandler(t)
	untagged := filepath.Join(root, "Naruto")

	rec := doJSON(t, mux, http.MethodPost, "/api/tag", tagFolderRequest{Path: untagged, Provider: "GoogleBooks", ID: "1"})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("unknown provider status = %d, want 400", rec.Code)
	}

	rec = doJSON(t, mux, http.MethodPost, "/api/tag", tagFolderRequest{Path: untagged, Provider: "AniList", ID: ""})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("empty id status = %d, want 400", rec.Code)
	}
}

func TestTagFolderRejectsPathOutsideRoot(t *testing.T) {
	mux, _ := newTestHandler(t)
	rec := doJSON(t, mux, http.MethodPost, "/api/tag", tagFolderRequest{Path: "/etc", Provider: "AniList", ID: "1"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestUntagFolder(t *testing.T) {
	mux, root := newTestHandler(t)
	tagged := filepath.Join(root, "Dragon Ball {AniList-223}")

	rec := doJSON(t, mux, http.MethodPost, "/api/untag", untagFolderRequest{Path: tagged})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Path string `json:"path"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	wantPath := filepath.Join(root, "Dragon Ball")
	if resp.Path != wantPath || resp.Name != "Dragon Ball" {
		t.Errorf("resp = %+v, want path=%q name=%q", resp, wantPath, "Dragon Ball")
	}
	if _, err := os.Stat(wantPath); err != nil {
		t.Errorf("untagged folder should exist on disk: %v", err)
	}
	if _, err := os.Stat(tagged); !os.IsNotExist(err) {
		t.Errorf("old tagged path should no longer exist, stat err = %v", err)
	}
}

func TestUntagFolderRejectsUntaggedFolder(t *testing.T) {
	mux, root := newTestHandler(t)
	untagged := filepath.Join(root, "Naruto")

	rec := doJSON(t, mux, http.MethodPost, "/api/untag", untagFolderRequest{Path: untagged})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s, want 400 for an already-untagged folder", rec.Code, rec.Body.String())
	}
}

func TestUntagFolderRejectsPathOutsideRoot(t *testing.T) {
	mux, _ := newTestHandler(t)
	rec := doJSON(t, mux, http.MethodPost, "/api/untag", untagFolderRequest{Path: "/etc"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestHandleBrowseReportsIsOrganized(t *testing.T) {
	root := t.TempDir()
	seriesDir := filepath.Join(root, "Dragon Ball {AniList-223}")
	os.MkdirAll(seriesDir, 0o755)
	os.WriteFile(filepath.Join(seriesDir, "Chapter 001.cbz"), []byte("x"), 0o644)
	os.MkdirAll(filepath.Join(root, "Naruto"), 0o755)

	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	sig, err := scanner.ComputeFolderSignature(seriesDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveOrganizedSignature(seriesDir, sig); err != nil {
		t.Fatal(err)
	}

	reg := providers.NewRegistry(nil)
	mgr := task.NewManager(st, reg, 1)
	mux := http.NewServeMux()
	New(mgr, reg, auth.New("", "", nil), root, "test").Register(mux)

	rec := doJSON(t, mux, http.MethodGet, "/api/browse", nil)
	var resp struct {
		Entries []struct {
			Name        string `json:"name"`
			IsOrganized bool   `json:"isOrganized"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}

	seen := map[string]bool{}
	for _, e := range resp.Entries {
		seen[e.Name] = true
		switch e.Name {
		case "Dragon Ball {AniList-223}":
			if !e.IsOrganized {
				t.Error("expected the folder with a matching recorded signature to be reported as organized")
			}
		case "Naruto":
			if e.IsOrganized {
				t.Error("expected a never-organized folder to not be reported as organized")
			}
		}
	}
	if !seen["Dragon Ball {AniList-223}"] || !seen["Naruto"] {
		t.Fatalf("expected both test folders in the response, got: %+v", resp.Entries)
	}
}

func TestUntagFolderConflict(t *testing.T) {
	mux, root := newTestHandler(t)
	tagged := filepath.Join(root, "Dragon Ball {AniList-223}")
	// A folder already sitting at the name the untag would produce.
	os.MkdirAll(filepath.Join(root, "Dragon Ball"), 0o755)

	rec := doJSON(t, mux, http.MethodPost, "/api/untag", untagFolderRequest{Path: tagged})
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, body = %s, want 409", rec.Code, rec.Body.String())
	}
}

func TestHealthAndConfig(t *testing.T) {
	mux, root := newTestHandler(t)

	rec := doJSON(t, mux, http.MethodGet, "/api/health", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("health status = %d", rec.Code)
	}
	var health map[string]string
	json.Unmarshal(rec.Body.Bytes(), &health)
	if health["version"] != "test" {
		t.Errorf("health version = %q, want %q", health["version"], "test")
	}

	rec = doJSON(t, mux, http.MethodGet, "/api/config", nil)
	var cfg struct {
		LibraryRoot string   `json:"libraryRoot"`
		Version     string   `json:"version"`
		Providers   []string `json:"providers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &cfg); err != nil {
		t.Fatal(err)
	}
	absRoot, _ := filepath.Abs(root)
	if cfg.LibraryRoot != absRoot {
		t.Errorf("libraryRoot = %q, want %q", cfg.LibraryRoot, absRoot)
	}
	if cfg.Version != "test" {
		t.Errorf("config version = %q, want %q", cfg.Version, "test")
	}
	wantProviders := []string{"AniList", "MangaDex", "MangaUpdates"}
	if len(cfg.Providers) != len(wantProviders) {
		t.Fatalf("providers = %v, want %v (ComicVine/Metron need credentials this test doesn't configure)", cfg.Providers, wantProviders)
	}
	for i, p := range wantProviders {
		if cfg.Providers[i] != p {
			t.Errorf("providers[%d] = %q, want %q", i, cfg.Providers[i], p)
		}
	}
}

func TestAuthStatusDisabled(t *testing.T) {
	mux, _ := newTestHandler(t)
	rec := doJSON(t, mux, http.MethodGet, "/api/auth-status", nil)
	var status map[string]bool
	json.Unmarshal(rec.Body.Bytes(), &status)
	if status["authEnabled"] {
		t.Error("authEnabled should be false with no credentials configured")
	}
	if !status["authenticated"] {
		t.Error("authenticated should be true when auth is disabled")
	}
}

func TestProtectedRoutesAccessibleWhenAuthDisabled(t *testing.T) {
	mux, _ := newTestHandler(t)
	rec := doJSON(t, mux, http.MethodGet, "/api/browse", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 with auth disabled", rec.Code)
	}
}

func TestProtectedRoutesRequireAuthWhenEnabled(t *testing.T) {
	mux, _ := newTestHandlerWithAuth(t, auth.New("admin", "hunter2", []byte("test-secret-32-bytes-long-abcdef")))

	rec := doJSON(t, mux, http.MethodGet, "/api/browse", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 without a session", rec.Code)
	}

	// Unprotected routes still work without a session.
	rec = doJSON(t, mux, http.MethodGet, "/api/health", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("health status = %d, want 200 even with auth enabled", rec.Code)
	}
}

func TestLoginLogoutFlow(t *testing.T) {
	mux, _ := newTestHandlerWithAuth(t, auth.New("admin", "hunter2", []byte("test-secret-32-bytes-long-abcdef")))

	rec := doJSON(t, mux, http.MethodPost, "/api/login", loginRequest{Username: "admin", Password: "wrong"})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("login with wrong password status = %d, want 401", rec.Code)
	}

	rec = doJSON(t, mux, http.MethodPost, "/api/login", loginRequest{Username: "admin", Password: "hunter2"})
	if rec.Code != http.StatusOK {
		t.Fatalf("login status = %d, body = %s, want 200", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("expected a session cookie, got %+v", cookies)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/browse", nil)
	req.AddCookie(cookies[0])
	authedRec := httptest.NewRecorder()
	mux.ServeHTTP(authedRec, req)
	if authedRec.Code != http.StatusOK {
		t.Fatalf("authenticated browse status = %d, want 200", authedRec.Code)
	}

	logoutRec := doJSON(t, mux, http.MethodPost, "/api/logout", nil)
	if logoutRec.Code != http.StatusOK {
		t.Fatalf("logout status = %d, want 200", logoutRec.Code)
	}
}
