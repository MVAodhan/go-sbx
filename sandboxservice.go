package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"go-sbx/internal/sbx"
	"go-sbx/internal/store"
	"go-sbx/internal/terminal"
)

func init() {
	// Register typed events so the binding generator provides a strongly
	// typed JS/TS API for them.
	application.RegisterEvent[DashboardState]("sandboxes:changed")
	application.RegisterEvent[store.Operation]("operation:updated")
}

// KnownAgents are the built-in sbx agents offered by the create dialog
// (verified against sbx v0.55.0).
var KnownAgents = []string{
	"claude", "codex", "copilot", "cursor", "devin",
	"docker-agent", "droid", "kiro", "opencode", "shell",
}

// SandboxView is one merged list row: cached runtime state from sbx plus
// app-side metadata from SQLite.
type SandboxView struct {
	Name        string `json:"name"`
	Agent       string `json:"agent"`
	State       string `json:"state"`
	Workspace   string `json:"workspace"`
	DisplayName string `json:"displayName"`
	Notes       string `json:"notes"`
	Tags        string `json:"tags"`
	Pinned      bool   `json:"pinned"`
	Missing     bool   `json:"missing"`
	LastSeenAt  string `json:"lastSeenAt"`
}

// DashboardState is the full payload the frontend renders: environment health,
// the merged sandbox list, and any live-fetch error for the banner.
type DashboardState struct {
	Health    sbx.Health    `json:"health"`
	Sandboxes []SandboxView `json:"sandboxes"`
	LiveError string        `json:"liveError"`
	FetchedAt string        `json:"fetchedAt"`
}

// SandboxDetail pairs stored metadata with a best-effort live inspect.
type SandboxDetail struct {
	View        SandboxView  `json:"view"`
	Inspect     *sbx.Inspect `json:"inspect"`
	DetailError string       `json:"detailError"`
}

// CreateRequest is the create-dialog payload from the frontend.
type CreateRequest struct {
	Name      string `json:"name"`
	Agent     string `json:"agent"`
	Workspace string `json:"workspace"`
}

// SandboxService orchestrates the sbx CLI and the local store for the frontend.
type SandboxService struct {
	store  *store.Store
	runner *sbx.Runner

	mu       sync.Mutex
	app      *application.App
	lastHash string
}

// NewSandboxService creates the service; bind attaches the running app handle.
func NewSandboxService(st *store.Store, r *sbx.Runner) *SandboxService {
	return &SandboxService{store: st, runner: r}
}

// bind attaches the application handle needed to emit events. Called once by
// main right after the application is constructed. Unexported so Wails does
// not expose it to the frontend.
func (s *SandboxService) bind(app *application.App) {
	s.mu.Lock()
	s.app = app
	s.mu.Unlock()
}

// Dashboard returns the current merged state and publishes it when changed.
// The frontend calls this on mount and via the refresh button.
func (s *SandboxService) Dashboard() (DashboardState, error) {
	state, err := s.refresh(context.Background())
	if err != nil {
		return state, err
	}
	s.publish(state)
	return state, nil
}

// GetSandbox returns one sandbox: stored metadata plus a best-effort live
// inspect. DetailError is non-empty when the live inspect failed.
func (s *SandboxService) GetSandbox(name string) (SandboxDetail, error) {
	rec, err := s.store.Record(name)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return SandboxDetail{}, fmt.Errorf("unknown sandbox %q", name)
		}
		return SandboxDetail{}, err
	}
	detail := SandboxDetail{View: viewFromRecord(rec)}
	ctx, cancel := context.WithTimeout(context.Background(), sbx.DefaultTimeout)
	defer cancel()
	insp, err := s.runner.Inspect(ctx, name)
	if err != nil {
		detail.DetailError = describeError(err)
	} else {
		detail.Inspect = insp
	}
	return detail, nil
}

// Agents returns the built-in agent names offered by the create dialog.
func (s *SandboxService) Agents() []string { return KnownAgents }

// RecentOperations returns the newest lifecycle attempts for the activity feed.
func (s *SandboxService) RecentOperations(limit int) ([]store.Operation, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	return s.store.RecentOperations(limit)
}

// startDirEnv names the environment variable (e.g. exported from .zshrc) that
// seeds the create dialog's workspace field and roots the folder picker.
const startDirEnv = "GOSBX_STARTDIR"

// StartDirInfo reports the configured workspace default and, when it cannot
// be used, why — surfaced in the create dialog and logged at startup so a
// misconfigured or missing GOSBX_STARTDIR is never a silent surprise.
type StartDirInfo struct {
	Path string `json:"path"` // resolved directory, "" when unusable
	Note string `json:"note"` // "" when usable or unset; otherwise why it was ignored
}

// StartDirInfo resolves GOSBX_STARTDIR for the UI.
func (s *SandboxService) StartDirInfo() StartDirInfo {
	raw := strings.TrimSpace(os.Getenv(startDirEnv))
	if raw == "" {
		return StartDirInfo{}
	}
	if p := defaultStartDir(); p != "" {
		return StartDirInfo{Path: p}
	}
	return StartDirInfo{
		Note: fmt.Sprintf("GOSBX_STARTDIR=%q ignored — must name an existing absolute directory", raw),
	}
}

func defaultStartDir() string {
	p := strings.TrimSpace(os.Getenv(startDirEnv))
	if p == "" {
		return ""
	}
	// Expand a leading ~ so quoted values like "~/dev" still work.
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		if p == "~" {
			p = home
		} else {
			p = filepath.Join(home, p[2:])
		}
	}
	if !filepath.IsAbs(p) {
		return ""
	}
	info, err := os.Stat(p)
	if err != nil || !info.IsDir() {
		return ""
	}
	return p
}

// PickDirectory shows the native folder picker and returns the chosen path,
// or "" when the user cancels.
func (s *SandboxService) PickDirectory() (string, error) {
	s.mu.Lock()
	app := s.app
	s.mu.Unlock()
	if app == nil {
		return "", fmt.Errorf("application not ready")
	}
	dlg := app.Dialog.OpenFile().
		CanChooseFiles(false).
		CanChooseDirectories(true)
	dir := defaultStartDir()
	if dir == "" {
		// Root the picker somewhere predictable instead of letting macOS
		// reopen its remembered last location (confusing during testing).
		if home, err := os.UserHomeDir(); err == nil {
			dir = home
		}
	}
	if dir != "" {
		dlg.SetDirectory(dir)
	}
	path, err := dlg.PromptForSingleSelection()
	if err != nil {
		return "", fmt.Errorf("directory picker: %w", err)
	}
	return path, nil // "" means cancelled
}

// OpenTerminal opens a system terminal window attached to an existing sandbox.
func (s *SandboxService) OpenTerminal(name string) error {
	if !validSandboxName(name) {
		return fmt.Errorf("invalid sandbox name %q", name)
	}
	return terminal.OpenInTerminal(context.Background(), sbx.AttachCommand(name))
}

// CreateSandbox validates the request synchronously, records a running
// operation, and performs the create asynchronously. The returned operation
// reflects initial state; completion arrives via "operation:updated".
func (s *SandboxService) CreateSandbox(req CreateRequest) (store.Operation, error) {
	if err := validateCreateRequest(req); err != nil {
		return store.Operation{}, err
	}
	opID, err := s.store.StartOperation(req.Name, "create")
	if err != nil {
		return store.Operation{}, err
	}
	go s.runCreate(opID, req)
	return s.store.Operation(opID)
}

// sandboxNameRe enforces sbx naming rules: 2–63 chars, letters/numbers/
// hyphens/periods, each dot-separated part starting and ending alphanumeric.
var sandboxNameRe = regexp.MustCompile(
	`^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)*$`,
)

func validSandboxName(name string) bool {
	if len(name) < 2 || len(name) > 63 || name == "default" {
		return false
	}
	return sandboxNameRe.MatchString(name)
}

func validateCreateRequest(req CreateRequest) error {
	if !validSandboxName(req.Name) {
		return fmt.Errorf("invalid sandbox name %q: use 2-63 letters, numbers, hyphens or periods; each dot-separated part must start and end with a letter or number; 'default' is reserved", req.Name)
	}
	known := false
	for _, a := range KnownAgents {
		if a == req.Agent {
			known = true
			break
		}
	}
	if !known {
		return fmt.Errorf("unknown agent %q; known agents: %s", req.Agent, strings.Join(KnownAgents, ", "))
	}
	if req.Workspace != "" {
		if !filepath.IsAbs(req.Workspace) {
			return fmt.Errorf("workspace %q must be an absolute path", req.Workspace)
		}
		info, err := os.Stat(req.Workspace)
		if err != nil || !info.IsDir() {
			return fmt.Errorf("workspace %q is not an existing directory", req.Workspace)
		}
	}
	return nil
}

// runCreate performs the async create: sbx create → optional terminal spawn →
// finish operation → immediate reconcile. Runs in its own goroutine.
func (s *SandboxService) runCreate(opID int64, req CreateRequest) {
	ctx, cancel := context.WithTimeout(context.Background(), sbx.CreateTimeout+time.Minute)
	defer cancel()

	err := s.runner.Create(ctx, sbx.CreateRequest{
		Name:      req.Name,
		Agent:     req.Agent,
		Workspace: req.Workspace,
	})
	status, detail := "succeeded", ""
	if err != nil {
		status, detail = "failed", describeError(err)
	} else if s.terminalEnabled() {
		if terr := terminal.OpenInTerminal(ctx, sbx.AttachCommand(req.Name)); terr != nil {
			status = "succeeded"
			detail = "sandbox created, but the terminal did not open: " + terr.Error() +
				` — use "Open terminal" in the detail panel`
		}
	}
	s.finishOperation(opID, status, detail)
}

// startTimeout caps the in-process start half of StartSandbox (VM boot).
const startTimeout = 2 * time.Minute

// StartSandbox restarts a stopped sandbox in-process (so failures are tracked),
// then opens a terminal window attached to it.
func (s *SandboxService) StartSandbox(name string) (store.Operation, error) {
	if !validSandboxName(name) {
		return store.Operation{}, fmt.Errorf("invalid sandbox name %q", name)
	}
	opID, err := s.store.StartOperation(name, "start")
	if err != nil {
		return store.Operation{}, err
	}
	go s.runStart(opID, name)
	return s.store.Operation(opID)
}

func (s *SandboxService) runStart(opID int64, name string) {
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()

	err := s.runner.StartDetached(ctx, name)
	status, detail := "succeeded", ""
	if err != nil {
		status, detail = "failed", describeError(err)
	} else if terr := terminal.OpenInTerminal(context.Background(), sbx.AttachCommand(name)); terr != nil {
		detail = "sandbox started, but the terminal did not open: " + terr.Error() +
			` — use "Open terminal" in the detail panel`
	}
	s.finishOperation(opID, status, detail)
}

// StopSandbox stops a running sandbox without removing it.
func (s *SandboxService) StopSandbox(name string) (store.Operation, error) {
	if !validSandboxName(name) {
		return store.Operation{}, fmt.Errorf("invalid sandbox name %q", name)
	}
	opID, err := s.store.StartOperation(name, "stop")
	if err != nil {
		return store.Operation{}, err
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), sbx.DefaultTimeout)
		defer cancel()
		status, detail := "succeeded", ""
		if err := s.runner.Stop(ctx, name); err != nil {
			status, detail = "failed", describeError(err)
		}
		s.finishOperation(opID, status, detail)
	}()
	return s.store.Operation(opID)
}

// RemoveSandbox permanently deletes a sandbox. The UI must obtain explicit
// typed-name confirmation before calling this; force skips only the CLI's own
// prompt.
func (s *SandboxService) RemoveSandbox(name string) (store.Operation, error) {
	if !validSandboxName(name) {
		return store.Operation{}, fmt.Errorf("invalid sandbox name %q", name)
	}
	opID, err := s.store.StartOperation(name, "remove")
	if err != nil {
		return store.Operation{}, err
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), sbx.DefaultTimeout)
		defer cancel()
		status, detail := "succeeded", ""
		if err := s.runner.Remove(ctx, name, true); err != nil {
			status, detail = "failed", describeError(err)
		}
		s.finishOperation(opID, status, detail)
	}()
	return s.store.Operation(opID)
}

// CreateWorkspaceDir creates a new directory under parent and returns its
// absolute path. name must be a single path component (no separators); the
// caller (UI) decides what to do with the result.
func (s *SandboxService) CreateWorkspaceDir(parent, name string) (string, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return "", fmt.Errorf("invalid folder name %q", name)
	}
	if !filepath.IsAbs(parent) {
		return "", fmt.Errorf("parent %q must be an absolute path", parent)
	}
	info, err := os.Stat(parent)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("parent %q is not an existing directory", parent)
	}
	target := filepath.Join(parent, name)
	if _, err := os.Stat(target); err == nil {
		return "", fmt.Errorf("%q already exists", target)
	}
	if err := os.Mkdir(target, 0o755); err != nil {
		return "", fmt.Errorf("create directory: %w", err)
	}
	return target, nil
}

// UpdateSandboxMetadata persists app-side fields (display name, notes, tags,
// pin) for a sandbox; the dashboard converges via the normal reconcile loop.
func (s *SandboxService) UpdateSandboxMetadata(name, displayName, notes, tags string, pinned bool) error {
	if !validSandboxName(name) {
		return fmt.Errorf("invalid sandbox name %q", name)
	}
	if err := s.store.SetMetadata(name, displayName, notes, tags, pinned); err != nil {
		return err
	}
	s.syncNow()
	return nil
}

// finishOperation closes out an operation row, emits the update, and refreshes
// the dashboard so the UI converges immediately.
func (s *SandboxService) finishOperation(opID int64, status, detail string) {
	if ferr := s.store.FinishOperation(opID, status, detail); ferr != nil {
		log.Printf("go-sbx: finish operation %d: %v", opID, ferr)
	}
	if op, oerr := s.store.Operation(opID); oerr == nil {
		s.emitOperation(op)
	}
	s.syncNow()
}

// terminalEnabled reports whether creates should open a terminal window
// (setting open_terminal_on_create; default on).
func (s *SandboxService) terminalEnabled() bool {
	v, err := s.store.Setting("open_terminal_on_create", "")
	if err != nil {
		return true
	}
	return v != "false"
}

func (s *SandboxService) emitOperation(op store.Operation) {
	s.mu.Lock()
	app := s.app
	s.mu.Unlock()
	if app != nil {
		s.app.Event.Emit("operation:updated", op)
	}
}

// syncNow performs one refresh cycle and publishes when changed, ignoring
// errors (they surface via LiveError on the next Dashboard call).
func (s *SandboxService) syncNow() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if state, err := s.refresh(ctx); err == nil {
		s.publish(state)
	}
}

// startReconcileLoop polls on the configured interval and emits
// "sandboxes:changed" whenever the merged view changes. Unexported so Wails
// does not expose it to the frontend; main starts it once at launch.
func (s *SandboxService) startReconcileLoop() {
	interval := 5 * time.Second
	if v, err := s.store.Setting("poll_interval_seconds", ""); err == nil && v != "" {
		if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
			interval = time.Duration(secs) * time.Second
		}
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for range ticker.C {
			s.syncNow()
		}
	}()
}

// refresh performs one live fetch + reconcile cycle. Live failures are
// reported inside the state (LiveError) rather than as Go errors, so the UI
// can keep showing cached data alongside the banner.
func (s *SandboxService) refresh(ctx context.Context) (DashboardState, error) {
	state := DashboardState{FetchedAt: time.Now().UTC().Format(time.RFC3339)}
	state.Health = s.runner.Health(ctx)

	live, err := s.runner.List(ctx)
	switch {
	case err != nil:
		state.LiveError = describeError(err)
	default:
		infos := make([]store.RuntimeInfo, 0, len(live))
		for _, sb := range live {
			infos = append(infos, store.RuntimeInfo{
				Name:      sb.Name,
				Agent:     sb.Agent,
				Workspace: sb.Workspace,
				State:     sb.Status,
			})
		}
		if err := s.store.Reconcile(infos); err != nil {
			state.LiveError = "database reconcile failed: " + err.Error()
		}
	}

	records, err := s.store.Records()
	if err != nil {
		return state, err
	}
	state.Sandboxes = make([]SandboxView, 0, len(records))
	for _, rec := range records {
		state.Sandboxes = append(state.Sandboxes, viewFromRecord(rec))
	}
	return state, nil
}

// publish emits "sandboxes:changed" only when the serialized state differs
// from the last emitted one, so idle polls stay silent.
func (s *SandboxService) publish(state DashboardState) {
	raw, err := json.Marshal(state)
	if err != nil {
		return
	}
	sum := sha256.Sum256(raw)
	hash := hex.EncodeToString(sum[:])

	s.mu.Lock()
	defer s.mu.Unlock()
	if hash == s.lastHash {
		return
	}
	s.lastHash = hash
	if s.app != nil {
		s.app.Event.Emit("sandboxes:changed", state)
	}
}

func viewFromRecord(r store.Record) SandboxView {
	return SandboxView{
		Name:        r.Name,
		Agent:       r.Agent,
		State:       r.LastKnownState,
		Workspace:   r.Workspace,
		DisplayName: r.DisplayName,
		Notes:       r.Notes,
		Tags:        r.Tags,
		Pinned:      r.Pinned,
		Missing:     r.LastKnownState == "missing",
		LastSeenAt:  r.LastSeenAt,
	}
}

func describeError(err error) string {
	var e *sbx.Error
	if errors.As(err, &e) {
		return e.Error()
	}
	return err.Error()
}
