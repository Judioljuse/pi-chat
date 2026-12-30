// Package i18n translates server text. Messages are written in Chinese in the code and that
// Chinese format string is the lookup key: each package adds its English versions with Add from
// an init function (files named i18n_en*.go). Languages are "zh" (the default) and "en".
package i18n

import (
	"errors"
	"fmt"
	"strings"
)

var en = map[string]string{}

// conflicts lists keys added twice with different English (reported by the coverage test).
var conflicts []string

// Add registers English versions, keyed by the Chinese format string. Call it from init only.
// The same key may be added from several files only with the same English.
func Add(m map[string]string) {
	for k, v := range m {
		if old, ok := en[k]; ok && old != v {
			conflicts = append(conflicts, fmt.Sprintf("%q: %q vs %q", k, old, v))
		}
		en[k] = v
	}
}

// Conflicts returns the keys added twice with different English.
func Conflicts() []string { return conflicts }

// English returns the English version of format and whether there is one.
func English(format string) (string, bool) {
	e, ok := en[format]
	return e, ok
}

// Norm returns "zh" or "en" for a language tag (zh, zh-CN, en-US ...), or "" when it is neither.
func Norm(tag string) string {
	tag = strings.ToLower(strings.TrimSpace(tag))
	switch {
	case tag == "zh" || strings.HasPrefix(tag, "zh-") || strings.HasPrefix(tag, "zh_"):
		return "zh"
	case tag == "en" || strings.HasPrefix(tag, "en-") || strings.HasPrefix(tag, "en_"):
		return "en"
	}
	return ""
}

// T formats format in lang; without an English version it stays Chinese.
func T(lang, format string, args ...any) string {
	if lang == "en" {
		if e, ok := en[format]; ok {
			format = e
		}
	}
	if len(args) == 0 && !strings.Contains(format, "%") {
		return format
	}
	return fmt.Sprintf(format, args...)
}

// Err is an error whose text can be shown in either language. Packages outside the server use
// Errorf for errors that reach people (admin page, agents); the server shows them with Text.
type Err struct {
	Format string
	Args   []any
}

func Errorf(format string, args ...any) error { return &Err{Format: format, Args: args} }

func (e *Err) Error() string         { return T("zh", e.Format, e.Args...) }
func (e *Err) In(lang string) string { return T(lang, e.Format, e.Args...) }

// Text is err's message in lang. A translatable error wrapped by fmt.Errorf("...: %w") keeps the
// wrapping text and has its own part translated.
func Text(lang string, err error) string {
	if err == nil {
		return ""
	}
	var e *Err
	if !errors.As(err, &e) || lang == "zh" {
		return err.Error()
	}
	return strings.Replace(err.Error(), e.Error(), e.In(lang), 1)
}

// K marks a Chinese string as a translation key without translating it, for package-level
// tables: store K("…") and show it with T(lang, value) where the language is known.
func K(s string) string { return s }
