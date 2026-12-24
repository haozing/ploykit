package logx

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

type Options struct {
	Level  string
	Writer io.Writer

	Format string

	ReplaceAttr func(groups []string, a slog.Attr) slog.Attr

	// WrapHandler, when set, receives the fully built format handler and
	// returns the handler the logger should actually use. It is the
	// interception point for observability capture layers such as
	// logring.Wrap; stdout format and level semantics stay with the
	// wrapped handler.
	WrapHandler func(slog.Handler) slog.Handler
}

func New(opt Options) *slog.Logger {
	w := opt.Writer
	if w == nil {
		w = os.Stdout
	}
	level := slog.LevelInfo
	if opt.Level != "" {
		var err error
		level, err = parseLevel(opt.Level)
		if err != nil {
			panic("logx: invalid level " + opt.Level + ": " + err.Error())
		}
	}
	format, err := parseFormat(opt.Format)
	if err != nil {
		panic("logx: invalid format " + opt.Format + ": " + err.Error())
	}
	replace := chainAttrHooks(opt.ReplaceAttr, utcTimeAttr)
	var base slog.Handler
	switch format {
	case "json":
		base = slog.NewJSONHandler(w, &slog.HandlerOptions{
			Level:       level,
			ReplaceAttr: replace,
		})
	case "tint":
		base = &tintHandler{w: w, level: level, replaceAttr: replace}
	case "text":
		base = slog.NewTextHandler(w, &slog.HandlerOptions{
			Level:       level,
			ReplaceAttr: replace,
		})
	case "", "auto":
		if wantColor(w) {
			base = &tintHandler{w: w, level: level, replaceAttr: replace}
		} else {
			base = slog.NewTextHandler(w, &slog.HandlerOptions{
				Level:       level,
				ReplaceAttr: replace,
			})
		}
	default:
		panic("logx: invalid format " + opt.Format + " (tint|text|json)")
	}
	if opt.WrapHandler != nil {
		base = opt.WrapHandler(base)
	}
	return slog.New(base)
}

func utcTimeAttr(_ []string, a slog.Attr) slog.Attr {
	if a.Key == slog.TimeKey {
		if t, ok := a.Value.Any().(time.Time); ok {
			a.Value = slog.StringValue(t.UTC().Format(time.RFC3339Nano))
		}
	}
	return a
}

func chainAttrHooks(user, builtin func([]string, slog.Attr) slog.Attr) func([]string, slog.Attr) slog.Attr {
	if user == nil {
		return builtin
	}
	return func(groups []string, a slog.Attr) slog.Attr {
		return builtin(groups, user(groups, a))
	}
}

func Component(l *slog.Logger, name string) *slog.Logger {
	return l.With(slog.String("component", name))
}

func parseLevel(s string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug, nil
	case "info", "":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	}
	return 0, fmt.Errorf("unknown level %q (debug|info|warn|error)", s)
}

func parseFormat(s string) (string, error) {
	f := strings.ToLower(strings.TrimSpace(s))
	switch f {
	case "", "auto", "tint", "text", "json":
		return f, nil
	}
	return "", fmt.Errorf("unknown format %q (tint|text|json)", s)
}

func isTTY(w io.Writer) bool {
	f, ok := w.(interface{ Stat() (os.FileInfo, error) })
	if !ok {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

func wantColor(w io.Writer) bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	if os.Getenv("TERM") == "dumb" {
		return false
	}
	return isTTY(w)
}

const (
	ansiReset = "\x1b[0m"
	ansiDim   = "\x1b[2m"
)

func levelColor(l slog.Level) string {
	switch {
	case l < slog.LevelInfo:
		return "\x1b[35m"
	case l < slog.LevelWarn:
		return "\x1b[34m"
	case l < slog.LevelError:
		return "\x1b[33m"
	default:
		return "\x1b[31m"
	}
}

type tintHandler struct {
	w     io.Writer
	level slog.Level

	replaceAttr func([]string, slog.Attr) slog.Attr

	mu sync.Mutex

	groups []string
	prefix []string
}

func (h *tintHandler) Enabled(_ context.Context, l slog.Level) bool { return l >= h.level }

func (h *tintHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	var b strings.Builder
	wrote := false

	if !r.Time.IsZero() {
		a := h.replaceBuiltin(slog.Time(slog.TimeKey, r.Time.Round(0)))
		if !a.Equal(slog.Attr{}) {
			b.WriteString(ansiDim)
			b.WriteString(tintQuoteValue(tintTimeString(a.Value)))
			b.WriteString(ansiReset)
			wrote = true
		}
	}

	a := h.replaceBuiltin(slog.Any(slog.LevelKey, r.Level))
	if !a.Equal(slog.Attr{}) {
		if wrote {
			b.WriteByte(' ')
		}
		lvl := r.Level
		if v, ok := a.Value.Any().(slog.Level); ok {
			lvl = v
		}
		b.WriteString(levelColor(lvl))
		b.WriteString(tintQuoteValue(tintLevelString(a.Value, lvl)))
		b.WriteString(ansiReset)
		wrote = true
	}

	a = h.replaceBuiltin(slog.String(slog.MessageKey, r.Message))
	if !a.Equal(slog.Attr{}) {
		if wrote {
			b.WriteByte(' ')
		}
		b.WriteString(tintQuoteMessage(tintValueString(a.Value)))
	}

	for _, kv := range h.prefix {
		b.WriteByte(' ')
		b.WriteString(kv)
	}
	r.Attrs(func(a slog.Attr) bool {
		h.appendAttr(&b, a)
		return true
	})
	b.WriteByte('\n')
	_, err := io.WriteString(h.w, b.String())
	return err
}

// replaceBuiltin resolves a built-in record attr (time/level/msg) and runs it
// through the configured ReplaceAttr chain with no active groups, mirroring
// slog's built-in handler contract.
func (h *tintHandler) replaceBuiltin(a slog.Attr) slog.Attr {
	a.Value = a.Value.Resolve()
	if h.replaceAttr != nil {
		a = h.replaceAttr(nil, a)
		a.Value = a.Value.Resolve()
	}
	return a
}

func tintTimeString(v slog.Value) string {
	switch v.Kind() {
	case slog.KindTime:
		return v.Time().UTC().Format(time.RFC3339Nano)
	case slog.KindAny:
		if t, ok := v.Any().(time.Time); ok {
			return t.UTC().Format(time.RFC3339Nano)
		}
	}
	return tintValueString(v)
}

func tintLevelString(v slog.Value, fallback slog.Level) string {
	if v.Kind() == slog.KindAny {
		if l, ok := v.Any().(slog.Level); ok {
			return l.String()
		}
	}
	if s := tintValueString(v); s != "" {
		return s
	}
	return fallback.String()
}

func tintValueString(v slog.Value) string {
	v = v.Resolve()
	return v.String()
}

func (h *tintHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}

	clone := &tintHandler{
		w:           h.w,
		level:       h.level,
		replaceAttr: h.replaceAttr,
		groups:      h.groups,
		prefix:      make([]string, len(h.prefix), len(h.prefix)+len(attrs)),
	}
	copy(clone.prefix, h.prefix)
	for _, a := range attrs {
		var b strings.Builder
		if clone.appendAttr(&b, a) {
			clone.prefix = append(clone.prefix, strings.TrimPrefix(b.String(), " "))
		}
	}
	return clone
}

func (h *tintHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	groups := make([]string, len(h.groups), len(h.groups)+1)
	copy(groups, h.groups)
	prefix := make([]string, len(h.prefix))
	copy(prefix, h.prefix)
	return &tintHandler{
		w:           h.w,
		level:       h.level,
		replaceAttr: h.replaceAttr,
		groups:      append(groups, name),
		prefix:      prefix,
	}
}

// appendAttr resolves (and applies ReplaceAttr to) one attr, then writes it in
// tint form. Groups nest into dotted keys; a group with an empty key inlines
// its children at the current depth. It reports whether anything was written.
func (h *tintHandler) appendAttr(b *strings.Builder, a slog.Attr) bool {
	a.Value = a.Value.Resolve()
	if a.Value.Kind() != slog.KindGroup && h.replaceAttr != nil {
		a = h.replaceAttr(h.groups, a)
		a.Value = a.Value.Resolve()
	}
	if a.Equal(slog.Attr{}) {
		return false
	}
	if a.Value.Kind() == slog.KindGroup {
		attrs := a.Value.Group()
		if len(attrs) == 0 {
			return false
		}
		groups := h.groups
		if a.Key != "" {
			groups = make([]string, len(h.groups), len(h.groups)+1)
			copy(groups, h.groups)
			groups = append(groups, a.Key)
		}
		sub := &tintHandler{groups: groups, replaceAttr: h.replaceAttr}
		wrote := false
		for _, ga := range attrs {
			if sub.appendAttr(b, ga) {
				wrote = true
			}
		}
		return wrote
	}
	key := a.Key
	if len(h.groups) > 0 {
		key = strings.Join(h.groups, ".") + "." + key
	}
	b.WriteByte(' ')
	b.WriteString(ansiDim)
	b.WriteString(tintQuoteValue(key))
	b.WriteString(ansiReset)
	b.WriteByte('=')
	b.WriteString(tintQuoteValue(a.Value.String()))
	return true
}

// tintNeedsQuoting mirrors slog.TextHandler's value quoting rule: quote empty
// strings, values containing spaces/"="/quotes/control characters/non-printing
// runes. Existing k=v bare-token output stays unchanged.
func tintNeedsQuoting(s string) bool {
	if s == "" {
		return true
	}
	for i := 0; i < len(s); {
		b := s[i]
		if b < utf8.RuneSelf {
			if b != '\\' && (b == ' ' || b == '=' || b < 0x20 || b == '"' || b == 0x7f) {
				return true
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError || unicode.IsSpace(r) || !unicode.IsPrint(r) {
			return true
		}
		i += size
	}
	return false
}

func tintQuoteValue(s string) string {
	if tintNeedsQuoting(s) {
		return strconv.Quote(s)
	}
	return s
}

// tintNeedsMessageQuoting keeps ordinary message prose (including spaces)
// readable while quoting anything that would break the one-record-one-line
// invariant or inject terminal control sequences.
func tintNeedsMessageQuoting(s string) bool {
	for _, r := range s {
		if r == utf8.RuneError || !unicode.IsPrint(r) {
			return true
		}
	}
	return false
}

func tintQuoteMessage(s string) string {
	if tintNeedsMessageQuoting(s) {
		return strconv.Quote(s)
	}
	return s
}
