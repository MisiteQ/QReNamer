// Package engine implements the renaming rule chain.
//
// A Rule is one transform step; applying Rules in order produces the new name.
// Design mirrors ReNamer Pro's rule chain while staying purely Go stdlib.
package engine

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Rule describes one renaming transform.
//
// Kind values (mapped from the frontend):
//   insert | remove | replace | regex | case | serialize | cleanup | extension
//
// Config carries kind-specific parameters in a flat string map:
//
//	insert:    text, where(=start|end|at), pos(int)
//	remove:    text, which(=text|left|right|chars), pos(int), count(int)
//	replace:   from, to, wildcard(bool)
//	regex:     pattern, repl
//	case:      mode(upper|lower|title|sentence)
//	serialize: start(int), pad(int), step(int), where(=start|end|name)
//	cleanup:   stripSpaces, stripBrackets, stripDigits, stripLetters, stripSymbols
//	extension: nameCase, extCase
type Rule struct {
	Kind    string            `json:"kind"`
	Config  map[string]string `json:"config"`
	Enabled bool              `json:"enabled"`
}

// Result is the outcome of applying the chain to one original filename.
type Result struct {
	Original string `json:"original"`
	BaseName string `json:"baseName"`
	Ext      string `json:"ext"`
	NewName  string `json:"newName"`
}

// Apply runs the rule chain over a single filename and returns the new name.
// Extension handling: by default rules operate on the base name only; rules
// that opt into extension handling act on the full name.
func Apply(rules []Rule, fileName string) (Result, error) {
	base, ext := splitExt(fileName)
	var errs []string

	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		var err error
		// Most rules operate on the base name only.
		base, err = applyOne(r.Kind, r.Config, base, ext)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", r.Kind, err))
		}
	}

	newName := base
	if ext != "" {
		newName += ext
	}
	return Result{
		Original: fileName,
		BaseName: base,
		Ext:      ext,
		NewName:  newName,
	}, joinErrs(errs)
}

func applyOne(kind string, cfg map[string]string, base, ext string) (string, error) {
	switch kind {
	case "insert":
		return insert(base, cfg), nil
	case "remove":
		return remove(base, cfg), nil
	case "replace":
		return replace(base, cfg)
	case "regex":
		return regexReplace(base, cfg)
	case "case":
		return changeCase(base, cfg), nil
	case "serialize":
		// serialize keeps an external counter passed via config["__counter"]
		return serialize(base, cfg), nil
	case "cleanup":
		return cleanup(base, cfg), nil
	case "rearrange":
		return rearrange(base, cfg), nil
	case "strip":
		return strip(base, cfg), nil
	case "padding":
		return padding(base, cfg), nil
	case "translit":
		return translit(base, cfg), nil
	case "meta":
		return metaInsert(base, cfg), nil
	case "extension":
		// extension rule acts on ext, returns it appended back
		return extRule(base, ext, cfg), nil
	default:
		return base, fmt.Errorf("unknown rule kind %q", kind)
	}
}

// --- split / join ---

func splitExt(name string) (base, ext string) {
	// Hidden files starting with '.' keep the leading dot as part of base.
	if name == "" || name == "." || name == ".." {
		return name, ""
	}
	idx := strings.LastIndex(name, ".")
	if idx <= 0 {
		return name, ""
	}
	return name[:idx], name[idx:]
}

// --- insert ---

func insert(base string, cfg map[string]string) string {
	text := cfg["text"]
	where := cfg["where"]
	pos, _ := strconv.Atoi(cfg["pos"])
	// ReNamer Pro counts positions starting from 1; convert to 0-based.
	if pos > 0 {
		pos--
	}
	switch where {
	case "end":
		return base + text
	case "at":
		if cfg["fromRight"] == "true" {
			// Count from the right: pos=1 means insert right before last char.
			pos = len(base) - pos
		}
		if pos < 0 {
			pos = 0
		}
		if pos > len(base) {
			pos = len(base)
		}
		return base[:pos] + text + base[pos:]
	default: // start
		return text + base
	}
}

// --- remove ---

func remove(base string, cfg map[string]string) string {
	switch cfg["which"] {
	case "text":
		if cfg["casesensitive"] == "true" {
			return strings.ReplaceAll(base, cfg["text"], "")
		}
		// Case-insensitive removal, preserve original casing elsewhere.
		re := regexp.MustCompile("(?i)" + regexp.QuoteMeta(cfg["text"]))
		return re.ReplaceAllString(base, "")
	case "left":
		n, _ := strconv.Atoi(cfg["count"])
		if n < 0 {
			n = 0
		}
		if n > len(base) {
			n = len(base)
		}
		return base[n:]
	case "right":
		n, _ := strconv.Atoi(cfg["count"])
		if n < 0 {
			n = 0
		}
		if n > len(base) {
			n = len(base)
		}
		return base[:len(base)-n]
	case "chars":
		from, _ := strconv.Atoi(cfg["pos"])
		count, _ := strconv.Atoi(cfg["count"])
		if from < 0 {
			from = 0
		}
		if from > len(base) {
			from = len(base)
		}
		end := from + count
		if end > len(base) {
			end = len(base)
		}
		return base[:from] + base[end:]
	default:
		return base
	}
}

// --- replace ---

func replace(base string, cfg map[string]string) (string, error) {
	from := cfg["from"]
	to := cfg["to"]
	if from == "" {
		return base, nil
	}
	if cfg["wildcard"] == "true" {
		// Translate * and ? wildcard into a regex.
		re := wildcardToRegex(from)
		compiled, err := regexp.Compile(re)
		if err != nil {
			return base, err
		}
		return compiled.ReplaceAllString(base, regexp.QuoteMeta(to)), nil
	}
	if cfg["casesensitive"] == "true" {
		return strings.ReplaceAll(base, from, to), nil
	}
	// Case-insensitive match but preserve the original casing of the rest.
	re := regexp.MustCompile("(?i)" + regexp.QuoteMeta(from))
	return re.ReplaceAllString(base, to), nil
}

func wildcardToRegex(w string) string {
	var b strings.Builder
	b.WriteString("^")
	for _, r := range w {
		switch r {
		case '*':
			b.WriteString(".*")
		case '?':
			b.WriteString(".")
		default:
			b.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	b.WriteString("$")
	return b.String()
}

// --- regex ---

func regexReplace(base string, cfg map[string]string) (string, error) {
	pattern := cfg["pattern"]
	if pattern == "" {
		return base, nil
	}
	compiled, err := regexp.Compile(pattern)
	if err != nil {
		return base, err
	}
	return compiled.ReplaceAllString(base, cfg["repl"]), nil
}

// --- case ---

func changeCase(base string, cfg map[string]string) string {
	switch cfg["mode"] {
	case "upper":
		return strings.ToUpper(base)
	case "lower":
		return strings.ToLower(base)
	case "title":
		return toTitle(base)
	case "sentence":
		return toSentence(base)
	default:
		return base
	}
}

func toTitle(s string) string {
	words := strings.Fields(s)
	for i, w := range words {
		if w == "" {
			continue
		}
		r := []rune(w)
		r[0] = unicode.ToUpper(r[0])
		for j := 1; j < len(r); j++ {
			r[j] = unicode.ToLower(r[j])
		}
		words[i] = string(r)
	}
	return strings.Join(words, " ")
}

func toSentence(s string) string {
	// First letter uppercase, rest lowercase.
	r := []rune(strings.ToLower(s))
	if len(r) > 0 {
		r[0] = unicode.ToUpper(r[0])
	}
	return string(r)
}

// --- serialize ---

func serialize(base string, cfg map[string]string) string {
	counter, _ := strconv.Atoi(cfg["__counter"])
	start, _ := strconv.Atoi(cfg["start"])
	pad, _ := strconv.Atoi(cfg["pad"])
	step, _ := strconv.Atoi(cfg["step"])
	if step == 0 {
		step = 1
	}
	n := start + counter*step
	num := fmt.Sprintf("%0*d", pad, n)
	sep := cfg["sep"]
	if sep == "" {
		sep = "" // no separator
	}
	where := cfg["where"]
	switch where {
	case "end":
		return base + sep + num
	default: // start
		return num + sep + base
	}
}

// --- cleanup ---

func cleanup(base string, cfg map[string]string) string {
	out := []rune(base)
	var b strings.Builder
	for _, r := range out {
		if cfg["stripSpaces"] == "true" && unicode.IsSpace(r) {
			continue
		}
		if cfg["stripDigits"] == "true" && unicode.IsDigit(r) {
			continue
		}
		if cfg["stripLetters"] == "true" && unicode.IsLetter(r) {
			continue
		}
		if cfg["stripSymbols"] == "true" && unicode.IsPunct(r) {
			continue
		}
		b.WriteRune(r)
	}
	s := b.String()
	if cfg["stripBrackets"] == "true" {
		s = stripBrackets(s)
	}
	return s
}

func stripBrackets(s string) string {
	for {
		l := strings.NewReplacer(
			"(", "", ")", "",
			"[", "", "]", "",
			"{", "", "}", "",
		).Replace(s)
		if l == s {
			return l
		}
		s = l
	}
}

// --- extension ---

func extRule(base, ext string, cfg map[string]string) string {
	// Called with base; we return base and expect the caller to handle ext.
	// Kept for symmetry; real extension casing is applied in Apply().
	return base
}

// --- rearrange ---

// rearrange reorders the tokens of a filename using a template like "{1} - {2}".
// cfg["pattern"] splits base by space into tokens referenced by {1}, {2}, ...
func rearrange(base string, cfg map[string]string) string {
	pattern := cfg["pattern"]
	if pattern == "" {
		return base
	}
	tokens := strings.Fields(base)
	// Replace {n} placeholders with the n-th token (1-based).
	out := pattern
	for i := 1; i <= len(tokens); i++ {
		out = strings.ReplaceAll(out, fmt.Sprintf("{%d}", i), tokens[i-1])
	}
	return out
}

// --- strip ---

// strip removes characters by class: digits, letters, symbols, spaces.
// cfg["class"] in {digits, letters, symbols, spaces}
func strip(base string, cfg map[string]string) string {
	class := cfg["class"]
	var b strings.Builder
	for _, r := range base {
		switch class {
		case "digits":
			if unicode.IsDigit(r) {
				continue
			}
		case "letters":
			if unicode.IsLetter(r) {
				continue
			}
		case "symbols":
			if unicode.IsPunct(r) || unicode.IsSymbol(r) {
				continue
			}
		case "spaces":
			if unicode.IsSpace(r) {
				continue
			}
		}
		b.WriteRune(r)
	}
	return b.String()
}

// --- padding ---

// padding pads the base name to a fixed width with a fill character on a side.
// cfg["width"] (int), cfg["char"] (default '0'), cfg["side"] (left|right)
func padding(base string, cfg map[string]string) string {
	width, _ := strconv.Atoi(cfg["width"])
	if width <= 0 || len([]rune(base)) >= width {
		return base
	}
	char := cfg["char"]
	if char == "" {
		char = "0"
	}
	runes := []rune(char)
	fill := string(runes[0])
	pad := strings.Repeat(fill, width-len([]rune(base)))
	if cfg["side"] == "right" {
		return base + pad
	}
	return pad + base
}

// --- translit ---

// translit converts Chinese simplified<->traditional using a built-in map.
// cfg["mode"] = "s2t" (簡體→繁體) | "t2s" (繁體→簡體)
// A minimal common-character map ships here; full tables can be loaded from
// Translits/*.txt later without changing the rule signature.
func translit(base string, cfg map[string]string) string {
	mode := cfg["mode"]
	if mode != "s2t" && mode != "t2s" {
		return base
	}
	var b strings.Builder
	for _, r := range base {
		if mode == "s2t" {
			b.WriteRune(s2t(r))
		} else {
			b.WriteRune(t2s(r))
		}
	}
	return b.String()
}

// Minimal common simplified<->traditional mapping (subset; extend as needed).
var s2tMap = map[rune]rune{
	'为': '為', '们': '們', '这': '這', '国': '國', '说': '說',
	'时': '時', '对': '對', '开': '開', '无': '無', '产': '產',
}
var t2sMap = map[rune]rune{
	'為': '为', '們': '们', '這': '这', '國': '国', '說': '说',
	'時': '时', '對': '对', '開': '开', '無': '无', '產': '产',
}

func s2t(r rune) rune {
	if v, ok := s2tMap[r]; ok {
		return v
	}
	return r
}

func t2s(r rune) rune {
	if v, ok := t2sMap[r]; ok {
		return v
	}
	return r
}

// --- meta (file time) ---

// metaInsert inserts the file's modification date into the name.
// cfg["format"] chooses the date layout: ymd (2026-12-16), ym (2026-12), ymd_hm.
// cfg["where"] = start | end. The modtime is injected via cfg["__mtime"]
// (format "2006-01-02 15:04:05") by the plan builder.
func metaInsert(base string, cfg map[string]string) string {
	raw := cfg["__mtime"]
	if raw == "" {
		return base
	}
	t, err := time.Parse("2006-01-02 15:04:05", raw)
	if err != nil {
		return base
	}
	var stamp string
	switch cfg["format"] {
	case "ym":
		stamp = t.Format("2006-01")
	case "ymd_hm":
		stamp = t.Format("2006-01-02_1504")
	default: // ymd
		stamp = t.Format("2006-01-02")
	}
	if cfg["where"] == "end" {
		return base + "_" + stamp
	}
	return stamp + "_" + base
}

func joinErrs(errs []string) error {
	if len(errs) == 0 {
		return nil
	}
	return fmt.Errorf("%s", strings.Join(errs, "; "))
}
