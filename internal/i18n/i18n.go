// Package i18n translates the program's messages (log lines, errors, the
// tray menu) into the language chosen in the window.
//
// The messages stay written in Chinese where they are made; Translate turns a
// finished message into the current language at the point where somebody
// will read it. Every entry of the catalog is a format string as it appears
// in the source, so a message with arguments is recognized by its pattern
// and its arguments, which may be messages themselves (wrapped errors), are
// translated in turn. A message the catalog does not know stays as it is.
package i18n

import (
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
)

// Langs are the supported languages, in the order of the catalog columns.
var Langs = []string{"zh", "ja", "ko", "en", "fr", "de", "ru"}

var lang atomic.Value // string

func init() { lang.Store("zh") }

// Valid reports whether code is a supported language.
func Valid(code string) bool {
	return slices.Contains(Langs, code)
}

// SetLang switches the language; "" or an unknown code picks the system's.
func SetLang(code string) {
	if !Valid(code) {
		code = Detect()
	}
	lang.Store(code)
}

// Lang returns the current language.
func Lang() string { return lang.Load().(string) }

// Detect returns the supported language closest to the system's, or "zh".
func Detect() string {
	for _, l := range systemLangs() {
		l = strings.ToLower(l)
		if i := strings.IndexAny(l, "-_."); i >= 0 {
			l = l[:i]
		}
		if Valid(l) {
			return l
		}
	}
	return "zh"
}

// verbRe matches a fmt verb such as %s, %v, %d, %q, %w.
var verbRe = regexp.MustCompile(`%[-+# 0]*\d*(?:\.\d+)?[vsdqwxXfgt]`)

type entry struct {
	re    *regexp.Regexp
	parts map[string][]string // language -> literal text around the arguments
}

var (
	once    sync.Once
	exact   map[string]map[string]string // messages without arguments
	entries []entry                      // the others, most specific first
)

func build() {
	exact = map[string]map[string]string{}
	type scored struct {
		e   entry
		lit int
	}
	var list []scored
	for _, row := range catalog {
		key := row[0]
		if !verbRe.MatchString(key) {
			m := map[string]string{}
			for i, l := range Langs {
				m[l] = row[i]
			}
			exact[key] = m
			continue
		}
		lits := verbRe.Split(key, -1)
		var b strings.Builder
		b.WriteString(`(?s)^`)
		n := 0
		for i, p := range lits {
			if i > 0 {
				b.WriteString(`(.*?)`)
			}
			b.WriteString(regexp.QuoteMeta(p))
			n += len(p)
		}
		b.WriteString(`$`)
		e := entry{re: regexp.MustCompile(b.String()), parts: map[string][]string{}}
		for i, l := range Langs {
			e.parts[l] = verbRe.Split(row[i], -1)
		}
		list = append(list, scored{e, n})
	}
	// A longer fixed text means a more specific pattern: try those first.
	sort.SliceStable(list, func(i, j int) bool { return list[i].lit > list[j].lit })
	for _, s := range list {
		entries = append(entries, s.e)
	}
}

func hasHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

// Translate returns msg in the current language.
func Translate(msg string) string {
	l := Lang()
	if l == "zh" || !hasHan(msg) {
		return msg
	}
	once.Do(build)
	return translate(msg, l, 0)
}

func translate(msg, l string, depth int) string {
	if depth > 4 || !hasHan(msg) {
		return msg
	}
	if m, ok := exact[msg]; ok {
		return m[l]
	}
	for _, e := range entries {
		g := e.re.FindStringSubmatch(msg)
		if g == nil {
			continue
		}
		parts := e.parts[l]
		var b strings.Builder
		for i, p := range parts {
			if i > 0 {
				b.WriteString(translate(g[i], l, depth+1))
			}
			b.WriteString(p)
		}
		return b.String()
	}
	return msg
}

// TranslateLine translates a log line, keeping its leading timestamp
// ("15:04:05  message").
func TranslateLine(line string) string {
	if i := strings.Index(line, "  "); i > 0 && !hasHan(line[:i]) {
		return line[:i+2] + Translate(line[i+2:])
	}
	return Translate(line)
}
