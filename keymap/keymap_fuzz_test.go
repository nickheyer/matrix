package keymap_test

import (
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/term"
)

func FuzzParseSequenceAndMatcher(f *testing.F) {
	seeds := []struct {
		spec string
		key  uint16
		r    rune
		mod  uint8
	}{
		{"ctrl+k", uint16(term.KeyRune), 'k', uint8(term.ModCtrl)},
		{"Ctrl+K", uint16(term.KeyRune), 'K', uint8(term.ModCtrl)},
		{"Alt+Ctrl+K", uint16(term.KeyRune), 'k', uint8(term.ModCtrl | term.ModAlt)},
		{"g g", uint16(term.KeyRune), 'g', 0},
		{"G", uint16(term.KeyRune), 'G', 0},
		{"shift+g", uint16(term.KeyRune), 'g', uint8(term.ModShift)},
		{"ctrl+x ctrl+s", uint16(term.KeyRune), 'x', uint8(term.ModCtrl)},
		{"ctrl+shift+D", uint16(term.KeyRune), 'D', uint8(term.ModCtrl | term.ModShift)},
		{"backtab", uint16(term.KeyBackTab), 0, 0},
		{"ctrl+backtab", uint16(term.KeyTab), 0, uint8(term.ModCtrl | term.ModShift)},
		{"+", uint16(term.KeyRune), '+', 0},
		{"ctrl++", uint16(term.KeyRune), '+', uint8(term.ModCtrl)},
		{"++", uint16(term.KeyRune), '+', 0},
		{"esc", uint16(term.KeyEscape), 0, 0},
		{"pgup", uint16(term.KeyPageUp), 0, 0},
		{"pgdn", uint16(term.KeyPageDown), 0, 0},
		{"f12", uint16(term.KeyF12), 0, 0},
		{"alt+Ω", uint16(term.KeyRune), 'Ω', uint8(term.ModAlt)},
		{"", uint16(term.KeyUnknown), 0, 0},
		{"ctrl+", uint16(term.KeySpace), ' ', 0},
		{"bad+key", uint16(term.KeyEnter), 0, uint8(term.ModSuper)},
	}
	for _, s := range seeds {
		f.Add(s.spec, s.key, s.r, s.mod)
	}

	f.Fuzz(func(t *testing.T, spec string, key uint16, r rune, mod uint8) {
		seq, err := keymap.ParseSequence(spec)
		if err == nil {
			if len(seq) == 0 {
				t.Fatalf("ParseSequence(%q) returned empty sequence with nil error", spec)
			}
			canon := seq.Canonical()
			disp := seq.Display()
			if canon == "" || disp == "" {
				t.Fatalf("ParseSequence(%q) produced empty Canonical=%q or Display=%q", spec, canon, disp)
			}

			// Canonical round-trip invariant.
			seq2, err2 := keymap.ParseSequence(canon)
			if err2 != nil {
				t.Fatalf("ParseSequence(Canonical(%q) = %q) failed: %v", spec, canon, err2)
			}
			if !seq2.Equal(seq) || seq2.Canonical() != canon || seq2.Display() != disp {
				t.Fatalf("canonical round-trip mismatch for %q: seq1=(%q,%q) seq2=(%q,%q)",
					spec, canon, disp, seq2.Canonical(), seq2.Display())
			}
			if !seq.HasPrefix(seq) || !seq.HasPrefix(seq[:1]) {
				t.Fatalf("HasPrefix reflexive/prefix invariant violated for %q", spec)
			}

			// Registry + Matcher stability.
			reg, errReg := keymap.New(keymap.Binding{
				ID:   "fuzz-bind",
				Keys: []string{spec},
				Mode: keymap.ModeNormal,
			})
			if errReg != nil {
				t.Fatalf("keymap.New failed for valid sequence %q: %v", spec, errReg)
			}
			fc := matrix.NewFakeClock(time.Unix(0, 0))
			m := keymap.NewMatcher(reg, fc, 500*time.Millisecond)
			ctx := keymap.EvalContext{Mode: keymap.ModeNormal}

			ev := term.KeyEvent{
				Key:  term.Key(key % 32),
				Rune: r,
				Mod:  term.ModMask(mod & 0x0f),
			}
			_ = m.Dispatch(ev, ctx)
			_ = m.Pending()
			fc.Advance(600 * time.Millisecond)
			if m.Pending() != "" {
				t.Fatalf("Matcher pending did not clear after timeout advance for %q", spec)
			}
			m.Reset()
		}

		// StrokeFromEvent stability and Matches reflexivity.
		ev := term.KeyEvent{
			Key:  term.Key(key % 32),
			Rune: r,
			Mod:  term.ModMask(mod & 0x0f),
		}
		st := keymap.StrokeFromEvent(ev)
		if !st.Matches(ev) {
			t.Fatalf("StrokeFromEvent(%+v).Matches(ev) = false (canon=%q)", ev, st.Canonical)
		}
	})
}
