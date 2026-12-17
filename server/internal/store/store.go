// Package store persists presets (rule chains) as JSON files in a data dir.
package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Preset is a named rule chain.
type Preset struct {
	Name  string `json:"name"`
	Rules []byte `json:"rules"` // raw JSON of []engine.Rule
}

func dataDir() string {
	if v := os.Getenv("QRENAMER_DATA"); v != "" {
		return v
	}
	return "./data"
}

// List returns all preset names sorted alphabetically.
func List() ([]string, error) {
	entries, err := os.ReadDir(dataDir())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		names = append(names, e.Name()[:len(e.Name())-5])
	}
	sort.Strings(names)
	return names, nil
}

// Save writes a preset (overwrites if exists).
func Save(name string, rules []byte) error {
	dir := dataDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	p := Preset{Name: name, Rules: rules}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, name+".json"), b, 0o644)
}

// Load returns the raw rules JSON of a preset.
func Load(name string) ([]byte, error) {
	b, err := os.ReadFile(filepath.Join(dataDir(), name+".json"))
	if err != nil {
		return nil, err
	}
	var p Preset
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, err
	}
	return p.Rules, nil
}

// Delete removes a preset.
func Delete(name string) error {
	return os.Remove(filepath.Join(dataDir(), name+".json"))
}

// --- undo log (single slot, overwritten each execute) ---

const undoFileName = "undo.log.json"

// SaveUndo overwrites the undo log with the given entries JSON.
func SaveUndo(b []byte) error {
	dir := dataDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, undoFileName), b, 0o644)
}

// LoadUndo reads the undo log.
func LoadUndo() ([]byte, error) {
	return os.ReadFile(filepath.Join(dataDir(), undoFileName))
}

// ClearUndo removes the undo log.
func ClearUndo() error {
	err := os.Remove(filepath.Join(dataDir(), undoFileName))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// --- allowed folders (user-configured access whitelist + fnOS-injected paths) ---

const allowedFileName = "allowed_folders.json"

// allowedFoldersCacheTTL controls how long the live-probe result is reused.
// The probe touches many mount points; running it on every /api/allowed-folders
// request (the frontend calls this every time the browse modal opens) can take
// seconds and blocks the goroutine if any mount hangs. Cache the result.
const allowedFoldersCacheTTL = 5 * time.Minute

var (
	allowedCacheMu  sync.Mutex
	allowedCacheVal []string
	allowedCacheAt  time.Time
)

// invalidateAllowedCache drops the cached probe result. Called when the user
// saves a new folder list, so the next read reflects immediately.
func invalidateAllowedCache() {
	allowedCacheMu.Lock()
	allowedCacheVal = nil
	allowedCacheAt = time.Time{}
	allowedCacheMu.Unlock()
}

// LoadAllowedFolders returns ONLY the folders the user explicitly added in
// the app UI (saved to allowed_folders.json).
//
// We deliberately do NOT auto-scan the filesystem or read env vars:
//   - fnOS does NOT inject granted paths via env vars (verified: empty)
//   - os.Open scanning lists "default-accessible" dirs, which is NOT the
//     same as what the user granted in fnOS 系统设置 → 可访问文件
//
// The quick-access list is exactly what the user chose to add. Permission
// enforcement is done by the OS ACL when the user actually browses/renames.
func LoadAllowedFolders() ([]string, error) {
	// Fast path: return cached result if still fresh.
	allowedCacheMu.Lock()
	if allowedCacheVal != nil && time.Since(allowedCacheAt) < allowedFoldersCacheTTL {
		cp := make([]string, len(allowedCacheVal))
		copy(cp, allowedCacheVal)
		allowedCacheMu.Unlock()
		return cp, nil
	}
	allowedCacheMu.Unlock()

	seen := map[string]bool{}
	var out []string

	add := func(p string) {
		p = filepath.Clean(strings.TrimSpace(p))
		if p == "" || p == "/" || p == "." || seen[p] {
			return
		}
		seen[p] = true
		out = append(out, p)
	}

	// Only source: what the user saved via the app UI.
	if b, err := os.ReadFile(filepath.Join(dataDir(), allowedFileName)); err == nil {
		var folders []string
		if err := json.Unmarshal(b, &folders); err == nil {
			for _, p := range folders {
				add(p)
			}
		}
	}

	// Cache the result.
	allowedCacheMu.Lock()
	allowedCacheVal = make([]string, len(out))
	copy(allowedCacheVal, out)
	allowedCacheAt = time.Now()
	allowedCacheMu.Unlock()

	return out, nil
}

// IsPathAllowed reports whether `p` is within (or exactly equal to) one of the
// user-configured allowed folders. Used by the browse API to enforce a
// whitelist: users can only navigate inside folders they explicitly added.
//
// When the allowed list is EMPTY (first-run, user hasn't added anything yet):
// we restrict to /vol* paths only (NAS data volumes) — this prevents browsing
// system dirs like /etc, /app, /root, /var while still letting the user
// discover their shares via the path input box. Once the user adds a folder,
// the whitelist tightens to only what they chose.
func IsPathAllowed(p string) bool {
	folders, err := LoadAllowedFolders()
	if err == nil && len(folders) > 0 {
		// Whitelist active: only allow added folders and their descendants.
		clean := filepath.Clean(p)
		for _, f := range folders {
			f = filepath.Clean(f)
			if clean == f {
				return true
			}
			if strings.HasPrefix(clean, f+string(filepath.Separator)) {
				return true
			}
		}
		return false
	}

	// No whitelist configured yet — restrict to NAS data volumes only.
	// /vol1, /vol2, ... /vol10 are fnOS data volumes; /etc, /app, /root,
	// /var, /usr etc. are system dirs and must be blocked.
	clean := filepath.Clean(p)
	if clean == "/" {
		return false
	}
	return strings.HasPrefix(clean, "/vol")
}

// splitList splits a delimiter-separated string (; or :) into trimmed non-empty items.
func splitList(s string) []string {
	var items []string
	cur := ""
	for _, r := range s {
		if r == ';' || r == ':' || r == ',' || r == '\n' {
			if cur != "" {
				items = append(items, cur)
				cur = ""
			}
			continue
		}
		cur += string(r)
	}
	if cur != "" {
		items = append(items, cur)
	}
	return items
}

// SaveAllowedFolders persists the allowed folders list.
func SaveAllowedFolders(folders []string) error {
	dir := dataDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(folders, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, allowedFileName), b, 0o644); err != nil {
		return err
	}
	// Drop the cache so the next read picks up the new list immediately.
	invalidateAllowedCache()
	return nil
}
