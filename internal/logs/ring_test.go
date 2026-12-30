package logs

import (
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/slogtest"
	"unicode/utf8"
)

func TestRingKeepsLast(t *testing.T) {
	r := NewRing[Entry](3)
	log := slog.New(Handler(r, slog.LevelInfo))
	log.Debug("hidden")
	for i := range 5 {
		log.Info(strconv.Itoa(i))
	}
	got := r.Recent()
	if len(got) != 3 || got[0].Message != "2" || got[2].Message != "4" {
		t.Errorf("%+v", got)
	}
}

func TestRingFields(t *testing.T) {
	r := NewRing[Entry](2)
	log := slog.New(Handler(r, slog.LevelDebug)).With("call_id", "x").WithGroup("g")
	log.Warn("m", "err", errors.New("boom"), slog.Group("", "inline", 1))
	e := r.Recent()[0]
	want := []Field{{"call_id", "x"}, {"g.err", "boom"}, {"g.inline", "1"}}
	if e.Level != slog.LevelWarn || len(e.Fields) != 3 || e.Fields[0] != want[0] || e.Fields[1] != want[1] || e.Fields[2] != want[2] {
		t.Errorf("%+v", e)
	}
}

func TestRingConcurrent(t *testing.T) {
	r := NewRing[Entry](10)
	log := slog.New(Handler(r, slog.LevelInfo))
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 100 {
				log.Info("x")
				_ = r.Recent()
			}
		})
	}
	wg.Wait()
	if len(r.Recent()) != 10 {
		t.Error("not full")
	}
}

// The standard test of slog handlers.
func TestRingSlogtest(t *testing.T) {
	var r *Ring[Entry]
	slogtest.Run(t, func(*testing.T) slog.Handler {
		r = NewRing[Entry](10)
		return Handler(r, slog.LevelDebug)
	}, func(*testing.T) map[string]any {
		e := r.Recent()[0]
		m := map[string]any{slog.LevelKey: e.Level, slog.MessageKey: e.Message}
		if !e.Time.IsZero() {
			m[slog.TimeKey] = e.Time
		}
		for _, f := range e.Fields {
			put(m, f.Key, f.Value)
		}
		return m
	})
}

// put stores "a.b" as m["a"]["b"], the shape slogtest expects.
func put(m map[string]any, key, value string) {
	for i := range len(key) {
		if key[i] == '.' {
			sub, ok := m[key[:i]].(map[string]any)
			if !ok {
				sub = map[string]any{}
				m[key[:i]] = sub
			}
			put(sub, key[i+1:], value)
			return
		}
	}
	m[key] = value
}

func TestClip(t *testing.T) {
	r := NewRing[Entry](1)
	slog.New(Handler(r, slog.LevelInfo)).Info("m", "k", strings.Repeat("é", 1000))
	if v := r.Recent()[0].Fields[0].Value; len(v) != maxText+3 || !utf8.ValidString(v) {
		t.Error(len(v))
	}
	if v := Clip("x" + strings.Repeat("é", 1000)); len(v) != maxText+2 || !utf8.ValidString(v) { // cut inside a character
		t.Error(len(v))
	}
}
