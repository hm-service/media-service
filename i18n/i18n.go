// Package i18n renders user-facing copy from the embedded language files.
package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"strconv"
	"strings"
)

// Language is one of the supported response languages.
type Language string

const (
	Chinese Language = "zh-cn"
	English Language = "en-us"

	Default = English

	langExt = ".lang"
)

// languageCandidate is one Accept-Language match for a supported language.
type languageCandidate struct {
	quality     float64
	specificity int
	order       int
}

//go:embed *.lang
var langFiles embed.FS

// messages maps a file-name language tag to its message table.
var messages = load(langFiles)

// load reads every embedded language file at startup. A broken embedded file is a
// build defect, so fail immediately rather than serving raw keys.
func load(files fs.FS) map[Language]map[string]string {
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		panic(fmt.Sprintf("read embedded language files: %v", err))
	}

	loaded := make(map[Language]map[string]string, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, langExt) {
			continue
		}

		raw, err := fs.ReadFile(files, name)
		if err != nil {
			panic(fmt.Sprintf("read %s: %v", name, err))
		}

		var table map[string]string
		if err := json.Unmarshal(raw, &table); err != nil {
			panic(fmt.Sprintf("parse %s: %v", name, err))
		}

		loaded[Language(strings.TrimSuffix(name, langExt))] = table
	}

	for _, required := range []Language{Chinese, English} {
		if _, ok := loaded[required]; !ok {
			panic(fmt.Sprintf("missing embedded language file: %s%s", required, langExt))
		}
	}

	return loaded
}

// T renders one message, replacing {0}, {1}, ... with args. Missing keys are
// returned as-is so an omitted translation is immediately visible.
func T(lang Language, key string, args ...any) string {
	text, ok := messages[lang][key]
	if !ok {
		return key
	}

	for index, arg := range args {
		text = strings.ReplaceAll(text, "{"+strconv.Itoa(index)+"}", fmt.Sprint(arg))
	}

	return text
}

// Parse normalizes a single language tag to a supported response language.
func Parse(value string) (Language, bool) {
	base, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(value)), "-")

	switch base {
	case "zh":
		return Chinese, true
	case "en":
		return English, true
	default:
		return "", false
	}
}

// Negotiate picks a language from Accept-Language. For each supported language
// the most specific matching range determines its quality (a more specific
// q=0 rejects the range even if a wildcard has a higher q). The accepted
// language with the highest quality wins; English is the fallback.
func Negotiate(header string) Language {
	supported := []Language{English, Chinese}
	var matches [2]languageCandidate
	var found [2]bool

	for order, part := range strings.Split(header, ",") {
		tag, quality, ok := splitQuality(part)
		if !ok {
			continue
		}
		for i, lang := range supported {
			specificity, ok := languageMatch(tag, lang)
			if !ok {
				continue
			}
			candidate := languageCandidate{quality: quality, specificity: specificity, order: order}
			if !found[i] || moreSpecific(candidate, matches[i]) {
				matches[i] = candidate
				found[i] = true
			}
		}
	}

	best := -1
	for i, m := range matches {
		if !found[i] || m.quality <= 0 {
			continue
		}
		if best == -1 || preferredLanguage(m, matches[best]) {
			best = i
		}
	}
	if best == -1 {
		return Default
	}
	return supported[best]
}

// moreSpecific reports whether a beats b for the same supported language.
// Specificity comes first: an explicit q=0 range overrides a higher-q wildcard.
func moreSpecific(a, b languageCandidate) bool {
	if a.specificity != b.specificity {
		return a.specificity > b.specificity
	}
	if a.quality != b.quality {
		return a.quality > b.quality
	}
	return a.order < b.order
}

func preferredLanguage(a, b languageCandidate) bool {
	if a.quality != b.quality {
		return a.quality > b.quality
	}
	if a.specificity != b.specificity {
		return a.specificity > b.specificity
	}
	return a.order < b.order
}

// languageMatch reports whether an Accept-Language range matches lang and how
// specific it is: wildcard < primary-language variant < primary < exact.
func languageMatch(tag string, lang Language) (int, bool) {
	tag = strings.ToLower(tag)
	if tag == "*" {
		return 0, true
	}
	if strings.Contains(tag, "*") {
		return 0, false
	}
	canonical := string(lang)
	if tag == canonical {
		return 3, true
	}
	base, _, _ := strings.Cut(canonical, "-")
	if tag == base {
		return 2, true
	}
	primary, _, _ := strings.Cut(tag, "-")
	if primary == base {
		return 1, true
	}
	return 0, false
}

// splitQuality splits a language range from its q-value. A q=0 range is valid;
// it rejects the matched languages.
func splitQuality(part string) (string, float64, bool) {
	fields := strings.Split(part, ";")
	tag := strings.TrimSpace(fields[0])
	quality := 1.0

	for _, param := range fields[1:] {
		key, value, found := strings.Cut(strings.TrimSpace(param), "=")
		if !found || !strings.EqualFold(strings.TrimSpace(key), "q") {
			continue
		}
		parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err != nil || parsed < 0 || parsed > 1 {
			return "", 0, false
		}
		quality = parsed
	}

	if tag == "" {
		return "", 0, false
	}
	return tag, quality, true
}
