package engine

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// PlannedFile is one file queued for renaming.
type PlannedFile struct {
	Dir      string `json:"dir"`
	Original string `json:"original"`
	NewName  string `json:"newName"`
	NewPath  string `json:"newPath"`
	Conflict bool   `json:"conflict"`
	Reason   string `json:"reason,omitempty"`
}

// BuildPlan scans the given source paths (each may be a directory or a single
// file) and applies the rule chain to every file, flagging name conflicts before
// any rename happens. extFilter, when set, keeps only files whose extension is
// in the list (comma-separated, e.g. "jpg,png").
func BuildPlan(sources []string, recursive bool, extFilter string, rules []Rule) ([]PlannedFile, error) {
	var entries []string
	for _, src := range sources {
		info, err := os.Stat(src)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", src, err)
		}
		if info.IsDir() {
			files, err := listFiles(src, recursive)
			if err != nil {
				return nil, fmt.Errorf("%s: %v", src, err)
			}
			entries = append(entries, files...)
		} else {
			entries = append(entries, src)
		}
	}

	wantExt := parseExtFilter(extFilter)

	plan := make([]PlannedFile, 0, len(entries))
	seen := map[string]int{}

	for _, e := range entries {
		dir := filepath.Dir(e)
		orig := filepath.Base(e)
		// Extension filter: skip files that don't match.
		if wantExt != nil {
			ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(orig), "."))
			if !wantExt[ext] {
				continue
			}
		}
		// Pass the file's modtime into the rule chain for Meta rules.
		mtime := fileModTime(e)
		res, _ := applyWithMeta(rules, orig, mtime)

		pf := PlannedFile{
			Dir:      dir,
			Original: orig,
			NewName:  res.NewName,
			NewPath:  filepath.Join(dir, res.NewName),
		}

		// Conflict 1: new name collides with another planned new name.
		if _, dup := seen[pf.NewPath]; dup {
			pf.Conflict = true
			pf.Reason = "与其他文件冲突"
		}
		seen[pf.NewPath]++

		// Conflict 2: new name collides with an existing file on disk.
		// Skip the check when the difference is only case — on case-insensitive
		// filesystems os.Stat would find the original file itself and falsely
		// flag "target exists" for a legitimate case-only rename.
		if pf.NewName != orig && !strings.EqualFold(pf.NewName, orig) {
			if _, err := os.Stat(pf.NewPath); err == nil {
				pf.Conflict = true
				pf.Reason = "目标已存在"
			}
		}
		plan = append(plan, pf)
	}

	sort.SliceStable(plan, func(i, j int) bool { return plan[i].Original < plan[j].Original })
	return plan, nil
}

// Execute performs the planned renames. Skips conflicts and unchanged names.
// Returns the list of successfully renamed NEW paths and the undo log entries
// (old path -> new path) so the caller can persist them for UndoLast.
func Execute(plan []PlannedFile) (done []string, failed []string, undo []UndoEntry) {
	for _, pf := range plan {
		if pf.Conflict || pf.NewName == pf.Original {
			continue
		}
		oldp := filepath.Join(pf.Dir, pf.Original)
		var err error
		if strings.EqualFold(pf.NewName, pf.Original) {
			// Case-only rename on a case-insensitive filesystem: a direct
			// rename often no-ops. Go through a temp name to force it.
			tmp := filepath.Join(pf.Dir, ".qrenamer_tmp_"+pf.Original)
			if e := os.Rename(oldp, tmp); e != nil {
				err = e
			} else if e := os.Rename(tmp, pf.NewPath); e != nil {
				_ = os.Rename(tmp, oldp) // best-effort rollback
				err = e
			}
		} else {
			err = os.Rename(oldp, pf.NewPath)
		}
		if err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", pf.Original, err))
			continue
		}
		done = append(done, pf.NewPath)
		undo = append(undo, UndoEntry{Old: oldp, New: pf.NewPath})
	}
	return done, failed, undo
}

// UndoEntry records one successful rename for later reversal.
type UndoEntry struct {
	Old string `json:"old"`
	New string `json:"new"`
}

// UndoLast reverses the given entries (new path -> old path).
// Entries are applied in reverse order for safety.
func UndoLast(entries []UndoEntry) (reverted []string, failed []string) {
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if _, err := os.Stat(e.New); err != nil {
			failed = append(failed, fmt.Sprintf("%s: 目标不存在", e.New))
			continue
		}
		if err := os.Rename(e.New, e.Old); err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", e.New, err))
			continue
		}
		reverted = append(reverted, e.Old)
	}
	return reverted, failed
}

func listFiles(root string, recursive bool) ([]string, error) {
	var out []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == root || recursive {
				return nil
			}
			return filepath.SkipDir
		}
		out = append(out, path)
		return nil
	})
	return out, err
}

// parseExtFilter turns "jpg,png" into a set of lowercase extensions.
// Returns nil when the filter is empty (meaning: keep all).
func parseExtFilter(s string) map[string]bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	set := map[string]bool{}
	for _, part := range strings.Split(s, ",") {
		ext := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(part, ".")))
		if ext != "" {
			set[ext] = true
		}
	}
	return set
}

// fileModTime returns the modification time of a file path (zero value on error).
func fileModTime(path string) (zero time.Time) {
	info, err := os.Stat(path)
	if err != nil {
		return zero
	}
	return info.ModTime()
}

// applyWithMeta runs the rule chain with the file's modtime available to Meta rules.
func applyWithMeta(rules []Rule, name string, mtime time.Time) (Result, error) {
	// Temporarily inject __mtime into each rule's config so metaInsert can use it.
	for i := range rules {
		if rules[i].Config == nil {
			rules[i].Config = map[string]string{}
		}
		rules[i].Config["__mtime"] = mtime.Format("2006-01-02 15:04:05")
	}
	return Apply(rules, name)
}
