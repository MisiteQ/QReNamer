package api

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"qrenamer/server/internal/engine"
	"qrenamer/server/internal/store"
)

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

func decode(r *http.Request, v any) error {
	return json.NewDecoder(r.Body).Decode(v)
}

// Health is a readiness probe for the lifecycle status script.
func Health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{"ok": true, "service": "qrenamer", "version": "0.1.6"})
}

// ScanRequest asks the server to list a directory and build a rename plan.
type ScanRequest struct {
	Path      string        `json:"path"`
	Paths     []string      `json:"paths"`
	Recursive bool          `json:"recursive"`
	Mask      string        `json:"mask"`
	ExtFilter string        `json:"extFilter"`
	Rules     []engine.Rule `json:"rules"`
}

// Scan lists files under a directory and applies the rule chain to preview.
func Scan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req ScanRequest
	if err := decode(r, &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	// Build the list of source paths (folders or individual files).
	var sources []string
	if len(req.Paths) > 0 {
		sources = req.Paths
	} else if req.Path != "" {
		sources = []string{req.Path}
	}
	if len(sources) == 0 {
		writeJSON(w, map[string]any{"ok": false, "error": "缺少路径"})
		return
	}
	// 不再做白名单限制 —— 完全由 OS 文件系统权限控制
	// 如果路径不可访问，engine.BuildPlan 会返回清晰错误
	plan, err := engine.BuildPlan(sources, req.Recursive, req.ExtFilter, req.Rules)
	if err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"ok": true, "plan": plan, "count": len(plan)})
}

// ExecuteRequest confirms a plan and runs the actual renames.
type ExecuteRequest struct {
	Plan []engine.PlannedFile `json:"plan"`
}

// Preview applies the rule chain without touching disk (alias for scan).
func Preview(w http.ResponseWriter, r *http.Request) {
	Scan(w, r)
}

// Execute performs the renames.
func Execute(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req ExecuteRequest
	if err := decode(r, &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	done, failed, undo := engine.Execute(req.Plan)
	// Persist the undo log so the user can revert the last operation.
	if len(undo) > 0 {
		if b, err := json.MarshalIndent(undo, "", "  "); err == nil {
			_ = store.SaveUndo(b)
		}
	}
	writeJSON(w, map[string]any{"ok": true, "done": done, "failed": failed, "undone": len(undo)})
}

// UndoLast reverses the most recent successful rename operation.
func UndoLast(w http.ResponseWriter, r *http.Request) {
	log, err := store.LoadUndo()
	if err != nil || len(log) == 0 {
		writeJSON(w, map[string]any{"ok": false, "error": "没有可撤销的操作"})
		return
	}
	var entries []engine.UndoEntry
	if err := json.Unmarshal(log, &entries); err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": "撤销日志损坏"})
		return
	}
	reverted, failed := engine.UndoLast(entries)
	// Clear the log once consumed.
	_ = store.ClearUndo()
	writeJSON(w, map[string]any{"ok": true, "reverted": reverted, "failed": failed})
}

// --- presets ---

// PresetsList returns all preset names.
func PresetsList(w http.ResponseWriter, r *http.Request) {
	names, err := store.List()
	if err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"ok": true, "presets": names})
}

// PresetSaveRequest saves a rule chain under a name.
type PresetSaveRequest struct {
	Name  string          `json:"name"`
	Rules json.RawMessage `json:"rules"`
}

// PresetSave writes a preset.
func PresetSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req PresetSaveRequest
	if err := decode(r, &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if req.Name == "" {
		http.Error(w, "name required", http.StatusBadRequest)
		return
	}
	if err := store.Save(req.Name, req.Rules); err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// PresetLoad returns a preset's raw rules.
func PresetLoad(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	if name == "" {
		http.Error(w, "name required", http.StatusBadRequest)
		return
	}
	rules, err := store.Load(name)
	if err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"ok": true, "rules": json.RawMessage(rules)})
}

// PresetDelete removes a preset.
func PresetDelete(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	if name == "" {
		http.Error(w, "name required", http.StatusBadRequest)
		return
	}
	if err := store.Delete(name); err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// --- analyze ---

// AnalyzeRequest asks for a pattern suggestion from existing filenames.
type AnalyzeRequest struct {
	Path string `json:"path"`
}

// Analyze inspects a folder of filenames and returns a guessed pattern
// (positions that vary across files, e.g. a trailing number).
func Analyze(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req AnalyzeRequest
	if err := decode(r, &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !isBrowseAllowed(req.Path) {
		writeJSON(w, map[string]any{"ok": false, "error": "只能在存储卷目录下操作（/vol1、/vol2、/fs 等）"})
		return
	}
	pattern, err := engine.AnalyzePattern(req.Path)
	if err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"ok": true, "pattern": pattern})
}

// drainBody avoids leaving request bodies unread.
func drainBody(r *http.Request) {
	if r.Body != nil {
		_, _ = io.Copy(io.Discard, r.Body)
		_ = r.Body.Close()
	}
}

// --- browse (folder picker) ---

// BrowseEntry is one row in the folder browser.
type BrowseEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Dir  bool   `json:"dir"`
}

// isBrowseAllowed checks whether a path is within a user-configured allowed
// folder. If the allowed list is empty, all paths are allowed (first-run mode
// until the user picks something). This prevents browsing system roots like
// /, /app, /etc, or phantom volumes the user never chose.
func isBrowseAllowed(dir string) bool {
	return store.IsPathAllowed(dir)
}

// AllowedFolders handles GET /api/allowed-folders: list user-configured folders.
func AllowedFolders(w http.ResponseWriter, r *http.Request) {
	folders, err := store.LoadAllowedFolders()
	if err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"ok": true, "folders": folders})
}

// SaveAllowedFolders handles POST /api/allowed-folders: overwrite the list.
type SaveAllowedReq struct {
	Folders []string `json:"folders"`
}

func SaveAllowedFolders(w http.ResponseWriter, r *http.Request) {
	var req SaveAllowedReq
	if err := decode(r, &req); err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	// Deduplicate and normalize
	seen := map[string]bool{}
	clean := []string{}
	for _, f := range req.Folders {
		f = strings.TrimSpace(f)
		if f == "" || seen[f] {
			continue
		}
		seen[f] = true
		clean = append(clean, f)
	}
	if err := store.SaveAllowedFolders(clean); err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"ok": true, "folders": clean})
}

// Browse lists a directory's subfolders (and optionally files) for the picker.
// Query: path (absolute), showFiles (default false).
func Browse(w http.ResponseWriter, r *http.Request) {
	dir := r.URL.Query().Get("path")
	if dir == "" {
		dir = "/vol1"
	}
	showFiles := r.URL.Query().Get("showFiles") == "true"

	// Enforce path whitelist: only allow browsing storage volumes.
	if !isBrowseAllowed(dir) {
		writeJSON(w, map[string]any{"ok": false, "error": "该路径不在允许访问的列表中"})
		return
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		// Provide a user-friendly error message.
		if os.IsNotExist(err) {
			writeJSON(w, map[string]any{"ok": false, "error": "路径不存在：" + dir})
			return
		}
		if os.IsPermission(err) {
			writeJSON(w, map[string]any{"ok": false, "error": "没有访问权限：" + dir + "（请在 fnOS 应用设置→可访问文件 中授权，或联系管理员 chmod）"})
			return
		}
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	var out []BrowseEntry
	for _, e := range entries {
		// Skip hidden entries to reduce noise.
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		isDir := e.IsDir()
		if !isDir && !showFiles {
			continue
		}
		out = append(out, BrowseEntry{
			Name: e.Name(),
			Path: filepath.Join(dir, e.Name()),
			Dir:  isDir,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		// Folders first, then alphabetical.
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})

	// Parent entry for navigation (unless at root).
	parent := ""
	if p := filepath.Dir(dir); p != dir {
		parent = p
	}
	writeJSON(w, map[string]any{
		"ok":      true,
		"current": dir,
		"parent":  parent,
		"entries": out,
	})
}
