package matrix_test

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestPrintableAndControlBytesAreParsedAsKeys(t *testing.T) {
	ctrl := func(r rune) ui.KeyEvent { return ui.KeyEvent{Key: ui.KeyRune, Rune: r, Mod: ui.ModCtrl} }
	parserExpect(t, []parserCase{
		{"a", []ui.Event{ui.KeyEvent{Key: ui.KeyRune, Rune: 'a'}}},
		{"A", []ui.Event{ui.KeyEvent{Key: ui.KeyRune, Rune: 'A'}}},
		{" ", []ui.Event{ui.KeyEvent{Key: ui.KeySpace, Rune: ' '}}},
		{"hi!", []ui.Event{
			ui.KeyEvent{Key: ui.KeyRune, Rune: 'h'}, ui.KeyEvent{Key: ui.KeyRune, Rune: 'i'}, ui.KeyEvent{Key: ui.KeyRune, Rune: '!'},
		}},
		{"\x00", []ui.Event{ui.KeyEvent{Key: ui.KeySpace, Rune: ' ', Mod: ui.ModCtrl}}},
		{"\r", []ui.Event{ui.KeyEvent{Key: ui.KeyEnter}}},
		{"\n", []ui.Event{ui.KeyEvent{Key: ui.KeyEnter}}},
		{"\t", []ui.Event{ui.KeyEvent{Key: ui.KeyTab}}},
		{"\x7f", []ui.Event{ui.KeyEvent{Key: ui.KeyBackspace}}},
		{"\x08", []ui.Event{ui.KeyEvent{Key: ui.KeyBackspace}}},
		{"\x01", []ui.Event{ctrl('a')}},
		{"\x0b", []ui.Event{ctrl('k')}},
		{"\x1a", []ui.Event{ctrl('z')}},
		{"\x1c", []ui.Event{ctrl('\\')}},
		{"\x1d", []ui.Event{ctrl(']')}},
		{"\x1e", []ui.Event{ctrl('^')}},
		{"\x1f", []ui.Event{ctrl('_')}},
	})
}

func TestUTF8InputIsDecodedIntoRunes(t *testing.T) {
	r := func(c rune) ui.KeyEvent { return ui.KeyEvent{Key: ui.KeyRune, Rune: c} }
	parserExpect(t, []parserCase{
		{"é", []ui.Event{r('é')}},
		{"日本", []ui.Event{r('日'), r('本')}},
		{"👩\u200d💻", []ui.Event{r('👩'), r('\u200d'), r('💻')}},
		{"\xff", []ui.Event{r(utf8.RuneError)}},
		{"\x80x", []ui.Event{r(utf8.RuneError), r('x')}},
		{"\xc3abcd", []ui.Event{r(utf8.RuneError), r('a'), r('b'), r('c'), r('d')}},
		{"\xe6\x97x", []ui.Event{r(utf8.RuneError), r(utf8.RuneError), r('x')}},
	})
}

func TestEscapePrefixedKeysCarryAlt(t *testing.T) {
	esc := ui.KeyEvent{Key: ui.KeyEscape}
	parserExpect(t, []parserCase{
		{"\x1bp", []ui.Event{ui.KeyEvent{Key: ui.KeyRune, Rune: 'p', Mod: ui.ModAlt}}},
		{"\x1bé", []ui.Event{ui.KeyEvent{Key: ui.KeyRune, Rune: 'é', Mod: ui.ModAlt}}},
		{"\x1b ", []ui.Event{ui.KeyEvent{Key: ui.KeySpace, Rune: ' ', Mod: ui.ModAlt}}},
		{"\x1b\r", []ui.Event{ui.KeyEvent{Key: ui.KeyEnter, Mod: ui.ModAlt}}},
		{"\x1b\x7f", []ui.Event{ui.KeyEvent{Key: ui.KeyBackspace, Mod: ui.ModAlt}}},
		{"\x1b\x01", []ui.Event{ui.KeyEvent{Key: ui.KeyRune, Rune: 'a', Mod: ui.ModCtrl | ui.ModAlt}}},
		{"\x1b\x1b[A", []ui.Event{ui.KeyEvent{Key: ui.KeyUp, Mod: ui.ModAlt}}},
		{"\x1b\x1bOD", []ui.Event{ui.KeyEvent{Key: ui.KeyLeft, Mod: ui.ModAlt}}},
		{"\x1b\x1b[5~", []ui.Event{ui.KeyEvent{Key: ui.KeyPageUp, Mod: ui.ModAlt}}},
		{"\x1b\x1b[1;5C", []ui.Event{ui.KeyEvent{Key: ui.KeyRight, Mod: ui.ModAlt | ui.ModCtrl}}},
		{"\x1b\x1bx", []ui.Event{esc, ui.KeyEvent{Key: ui.KeyRune, Rune: 'x', Mod: ui.ModAlt}}},
		{"\x1b\x1b\x1b\x01", []ui.Event{esc, esc, ui.KeyEvent{Key: ui.KeyRune, Rune: 'a', Mod: ui.ModCtrl | ui.ModAlt}}},
		{"\x1b\x1b[200~hi\x1b[201~", []ui.Event{esc, ui.PasteEvent{Text: "hi"}}},
		{"\x1b\x1b[I", []ui.Event{esc}},
	})
}

func TestCSIKeySequencesAreParsed(t *testing.T) {
	parserExpect(t, []parserCase{
		{"\x1b[A", []ui.Event{ui.KeyEvent{Key: ui.KeyUp}}},
		{"\x1b[B", []ui.Event{ui.KeyEvent{Key: ui.KeyDown}}},
		{"\x1b[C", []ui.Event{ui.KeyEvent{Key: ui.KeyRight}}},
		{"\x1b[D", []ui.Event{ui.KeyEvent{Key: ui.KeyLeft}}},
		{"\x1b[H", []ui.Event{ui.KeyEvent{Key: ui.KeyHome}}},
		{"\x1b[F", []ui.Event{ui.KeyEvent{Key: ui.KeyEnd}}},
		{"\x1b[Z", []ui.Event{ui.KeyEvent{Key: ui.KeyBackTab, Mod: ui.ModShift}}},
		{"\x1b[P", []ui.Event{ui.KeyEvent{Key: ui.KeyF1}}},
		{"\x1b[Q", []ui.Event{ui.KeyEvent{Key: ui.KeyF2}}},
		{"\x1b[R", []ui.Event{ui.KeyEvent{Key: ui.KeyF3}}},
		{"\x1b[S", []ui.Event{ui.KeyEvent{Key: ui.KeyF4}}},
		{"\x1b[1;2A", []ui.Event{ui.KeyEvent{Key: ui.KeyUp, Mod: ui.ModShift}}},
		{"\x1b[1;3B", []ui.Event{ui.KeyEvent{Key: ui.KeyDown, Mod: ui.ModAlt}}},
		{"\x1b[1;5C", []ui.Event{ui.KeyEvent{Key: ui.KeyRight, Mod: ui.ModCtrl}}},
		{"\x1b[1;9A", []ui.Event{ui.KeyEvent{Key: ui.KeyUp, Mod: ui.ModSuper}}},
		{"\x1b[1;8D", []ui.Event{ui.KeyEvent{Key: ui.KeyLeft, Mod: ui.ModShift | ui.ModAlt | ui.ModCtrl}}},
		{"\x1b[1;5X", []ui.Event{ui.KeyEvent{Key: ui.KeyUnknown, Mod: ui.ModCtrl}}},
		{"\x1b[1~", []ui.Event{ui.KeyEvent{Key: ui.KeyHome}}},
		{"\x1b[2~", []ui.Event{ui.KeyEvent{Key: ui.KeyInsert}}},
		{"\x1b[3~", []ui.Event{ui.KeyEvent{Key: ui.KeyDelete}}},
		{"\x1b[4~", []ui.Event{ui.KeyEvent{Key: ui.KeyEnd}}},
		{"\x1b[5~", []ui.Event{ui.KeyEvent{Key: ui.KeyPageUp}}},
		{"\x1b[6~", []ui.Event{ui.KeyEvent{Key: ui.KeyPageDown}}},
		{"\x1b[7~", []ui.Event{ui.KeyEvent{Key: ui.KeyHome}}},
		{"\x1b[8~", []ui.Event{ui.KeyEvent{Key: ui.KeyEnd}}},
		{"\x1b[11~", []ui.Event{ui.KeyEvent{Key: ui.KeyF1}}},
		{"\x1b[12~", []ui.Event{ui.KeyEvent{Key: ui.KeyF2}}},
		{"\x1b[13~", []ui.Event{ui.KeyEvent{Key: ui.KeyF3}}},
		{"\x1b[14~", []ui.Event{ui.KeyEvent{Key: ui.KeyF4}}},
		{"\x1b[15~", []ui.Event{ui.KeyEvent{Key: ui.KeyF5}}},
		{"\x1b[17~", []ui.Event{ui.KeyEvent{Key: ui.KeyF6}}},
		{"\x1b[18~", []ui.Event{ui.KeyEvent{Key: ui.KeyF7}}},
		{"\x1b[19~", []ui.Event{ui.KeyEvent{Key: ui.KeyF8}}},
		{"\x1b[20~", []ui.Event{ui.KeyEvent{Key: ui.KeyF9}}},
		{"\x1b[21~", []ui.Event{ui.KeyEvent{Key: ui.KeyF10}}},
		{"\x1b[23~", []ui.Event{ui.KeyEvent{Key: ui.KeyF11}}},
		{"\x1b[24~", []ui.Event{ui.KeyEvent{Key: ui.KeyF12}}},
		{"\x1b[3;5~", []ui.Event{ui.KeyEvent{Key: ui.KeyDelete, Mod: ui.ModCtrl}}},
		{"\x1b[99~", []ui.Event{ui.KeyEvent{Key: ui.KeyUnknown}}},
		{"\x1b[27;5;13~", []ui.Event{ui.KeyEvent{Key: ui.KeyEnter, Mod: ui.ModCtrl}}},
		{"\x1b[27;2;9~", []ui.Event{ui.KeyEvent{Key: ui.KeyBackTab, Mod: ui.ModShift}}},
	})
}

func TestLegacyTerminalKeyVariantsAreParsed(t *testing.T) {
	parserExpect(t, []parserCase{
		{"\x1b[[A", []ui.Event{ui.KeyEvent{Key: ui.KeyF1}}},
		{"\x1b[[E", []ui.Event{ui.KeyEvent{Key: ui.KeyF5}}},
		{"\x1b[[Zq", []ui.Event{ui.KeyEvent{Key: ui.KeyUnknown}, ui.KeyEvent{Key: ui.KeyRune, Rune: 'Z'}, ui.KeyEvent{Key: ui.KeyRune, Rune: 'q'}}},
		{"\x1b[a", []ui.Event{ui.KeyEvent{Key: ui.KeyUp, Mod: ui.ModShift}}},
		{"\x1b[b", []ui.Event{ui.KeyEvent{Key: ui.KeyDown, Mod: ui.ModShift}}},
		{"\x1b[c", []ui.Event{ui.KeyEvent{Key: ui.KeyRight, Mod: ui.ModShift}}},
		{"\x1b[d", []ui.Event{ui.KeyEvent{Key: ui.KeyLeft, Mod: ui.ModShift}}},
		{"\x1b[3$", []ui.Event{ui.KeyEvent{Key: ui.KeyDelete, Mod: ui.ModShift}}},
		{"\x1b[5^", []ui.Event{ui.KeyEvent{Key: ui.KeyPageUp, Mod: ui.ModCtrl}}},
		{"\x1b[7@", []ui.Event{ui.KeyEvent{Key: ui.KeyHome, Mod: ui.ModCtrl | ui.ModShift}}},
		{"\x1b[24^", []ui.Event{ui.KeyEvent{Key: ui.KeyF12, Mod: ui.ModCtrl}}},
	})
}

func TestSS3KeySequencesAreParsed(t *testing.T) {
	r := func(c rune) ui.KeyEvent { return ui.KeyEvent{Key: ui.KeyRune, Rune: c} }
	altO := ui.KeyEvent{Key: ui.KeyRune, Rune: 'O', Mod: ui.ModAlt}
	parserExpect(t, []parserCase{
		{"\x1bOA", []ui.Event{ui.KeyEvent{Key: ui.KeyUp}}},
		{"\x1bOB", []ui.Event{ui.KeyEvent{Key: ui.KeyDown}}},
		{"\x1bOC", []ui.Event{ui.KeyEvent{Key: ui.KeyRight}}},
		{"\x1bOD", []ui.Event{ui.KeyEvent{Key: ui.KeyLeft}}},
		{"\x1bOH", []ui.Event{ui.KeyEvent{Key: ui.KeyHome}}},
		{"\x1bOF", []ui.Event{ui.KeyEvent{Key: ui.KeyEnd}}},
		{"\x1bOP", []ui.Event{ui.KeyEvent{Key: ui.KeyF1}}},
		{"\x1bOQ", []ui.Event{ui.KeyEvent{Key: ui.KeyF2}}},
		{"\x1bOR", []ui.Event{ui.KeyEvent{Key: ui.KeyF3}}},
		{"\x1bOS", []ui.Event{ui.KeyEvent{Key: ui.KeyF4}}},
		{"\x1bOa", []ui.Event{ui.KeyEvent{Key: ui.KeyUp, Mod: ui.ModCtrl}}},
		{"\x1bOb", []ui.Event{ui.KeyEvent{Key: ui.KeyDown, Mod: ui.ModCtrl}}},
		{"\x1bOc", []ui.Event{ui.KeyEvent{Key: ui.KeyRight, Mod: ui.ModCtrl}}},
		{"\x1bOd", []ui.Event{ui.KeyEvent{Key: ui.KeyLeft, Mod: ui.ModCtrl}}},
		{"\x1bO5P", []ui.Event{ui.KeyEvent{Key: ui.KeyF1, Mod: ui.ModCtrl}}},
		{"\x1bO2S", []ui.Event{ui.KeyEvent{Key: ui.KeyF4, Mod: ui.ModShift}}},
		{"\x1bOM", []ui.Event{ui.KeyEvent{Key: ui.KeyEnter}}},
		{"\x1bOI", []ui.Event{ui.KeyEvent{Key: ui.KeyTab}}},
		{"\x1bOX", []ui.Event{r('=')}},
		{"\x1bOj", []ui.Event{r('*')}},
		{"\x1bOk", []ui.Event{r('+')}},
		{"\x1bOl", []ui.Event{r(',')}},
		{"\x1bOm", []ui.Event{r('-')}},
		{"\x1bOn", []ui.Event{r('.')}},
		{"\x1bOo", []ui.Event{r('/')}},
		{"\x1bOp", []ui.Event{r('0')}},
		{"\x1bOq", []ui.Event{r('1')}},
		{"\x1bOy", []ui.Event{r('9')}},
		{"\x1bOZ", []ui.Event{ui.KeyEvent{Key: ui.KeyUnknown}}},
		{"\x1bO;P", []ui.Event{ui.KeyEvent{Key: ui.KeyUnknown}, r('P')}},
		{"\x1bO5555P", []ui.Event{altO, r('5'), r('5'), r('5'), r('5'), r('P')}},
	})
}

func TestKittyKeyboardSequencesAreParsed(t *testing.T) {
	r := func(c rune) ui.KeyEvent { return ui.KeyEvent{Key: ui.KeyRune, Rune: c} }
	parserExpect(t, []parserCase{
		{"\x1b[97u", []ui.Event{r('a')}},
		{"\x1b[97;5u", []ui.Event{ui.KeyEvent{Key: ui.KeyRune, Rune: 'a', Mod: ui.ModCtrl}}},
		{"\x1b[97;1:2u", []ui.Event{ui.KeyEvent{Key: ui.KeyRune, Rune: 'a', Repeat: true}}},
		{"\x1b[97;1:3u", []ui.Event{ui.KeyEvent{Key: ui.KeyRune, Rune: 'a', Release: true}}},
		{"\x1b[13;5:3u", []ui.Event{ui.KeyEvent{Key: ui.KeyEnter, Mod: ui.ModCtrl, Release: true}}},
		{"\x1b[13;1:2u", []ui.Event{ui.KeyEvent{Key: ui.KeyEnter, Repeat: true}}},
		{"\x1b[9;1u", []ui.Event{ui.KeyEvent{Key: ui.KeyTab}}},
		{"\x1b[9;2u", []ui.Event{ui.KeyEvent{Key: ui.KeyBackTab, Mod: ui.ModShift}}},
		{"\x1b[27u", []ui.Event{ui.KeyEvent{Key: ui.KeyEscape}}},
		{"\x1b[32u", []ui.Event{ui.KeyEvent{Key: ui.KeySpace, Rune: ' '}}},
		{"\x1b[127u", []ui.Event{ui.KeyEvent{Key: ui.KeyBackspace}}},
		{"\x1b[1114111u", []ui.Event{r(utf8.MaxRune)}},
		{"\x1b[;u", nil},
	})
}

func TestKittyKeypadKeysAreParsedAsWhatTheyType(t *testing.T) {
	r := func(c rune) ui.KeyEvent { return ui.KeyEvent{Key: ui.KeyRune, Rune: c} }
	parserExpect(t, []parserCase{
		{"\x1b[57399u", []ui.Event{r('0')}},
		{"\x1b[57408u", []ui.Event{r('9')}},
		{"\x1b[57409u", []ui.Event{r('.')}},
		{"\x1b[57410u", []ui.Event{r('/')}},
		{"\x1b[57411u", []ui.Event{r('*')}},
		{"\x1b[57412u", []ui.Event{r('-')}},
		{"\x1b[57413;5u", []ui.Event{ui.KeyEvent{Key: ui.KeyRune, Rune: '+', Mod: ui.ModCtrl}}},
		{"\x1b[57414u", []ui.Event{ui.KeyEvent{Key: ui.KeyEnter}}},
		{"\x1b[57415u", []ui.Event{r('=')}},
		{"\x1b[57416u", []ui.Event{r(',')}},
		{"\x1b[57417u", []ui.Event{ui.KeyEvent{Key: ui.KeyLeft}}},
		{"\x1b[57418u", []ui.Event{ui.KeyEvent{Key: ui.KeyRight}}},
		{"\x1b[57419;3u", []ui.Event{ui.KeyEvent{Key: ui.KeyUp, Mod: ui.ModAlt}}},
		{"\x1b[57420u", []ui.Event{ui.KeyEvent{Key: ui.KeyDown}}},
		{"\x1b[57421u", []ui.Event{ui.KeyEvent{Key: ui.KeyPageUp}}},
		{"\x1b[57422u", []ui.Event{ui.KeyEvent{Key: ui.KeyPageDown}}},
		{"\x1b[57423u", []ui.Event{ui.KeyEvent{Key: ui.KeyHome}}},
		{"\x1b[57424u", []ui.Event{ui.KeyEvent{Key: ui.KeyEnd}}},
		{"\x1b[57425u", []ui.Event{ui.KeyEvent{Key: ui.KeyInsert}}},
		{"\x1b[57426u", []ui.Event{ui.KeyEvent{Key: ui.KeyDelete}}},
	})
}

func TestKittyKeyCodesThatAreNotCharactersAreNotTyped(t *testing.T) {
	unknown := ui.KeyEvent{Key: ui.KeyUnknown}
	ctrlUnknown := ui.KeyEvent{Key: ui.KeyUnknown, Mod: ui.ModCtrl}
	parserExpect(t, []parserCase{
		{"\x1b[0u", []ui.Event{unknown}},
		{"\x1b[57363u", []ui.Event{unknown}},
		{"\x1b[57376u", []ui.Event{unknown}},
		{"\x1b[57427u", []ui.Event{unknown}},
		{"\x1b[57428u", []ui.Event{unknown}},
		{"\x1b[57441u", []ui.Event{unknown}},
		{"\x1b[55296u", []ui.Event{unknown}},
		{"\x1b[1114112u", []ui.Event{unknown}},
		{"\x1b[4294967361u", []ui.Event{unknown}},
		{"\x1b[4294967361;5u", []ui.Event{ctrlUnknown}},
		{"\x1b[27;5;4294967361~", []ui.Event{ctrlUnknown}},
		{"\x1b[9223372036854775807u", []ui.Event{unknown}},
		{"\x1b[99999999999999999999u", []ui.Event{unknown}},
		{"\x1b[99999999999999999999;5u", []ui.Event{ctrlUnknown}},
	})
}

func TestCursorPositionReportIsNotF3(t *testing.T) {
	parserExpect(t, []parserCase{
		{"\x1b[R", []ui.Event{ui.KeyEvent{Key: ui.KeyF3}}},
		{"\x1b[1R", []ui.Event{ui.KeyEvent{Key: ui.KeyF3}}},
		{"\x1b[1;5R", []ui.Event{ui.KeyEvent{Key: ui.KeyF3, Mod: ui.ModCtrl}}},
		{"\x1b[1;2R", []ui.Event{ui.KeyEvent{Key: ui.KeyF3, Mod: ui.ModShift}}},
		{"\x1b[24;80R", nil},
		{"\x1b[2;1R", nil},
		{"\x1b[37;5Rx", []ui.Event{ui.KeyEvent{Key: ui.KeyRune, Rune: 'x'}}},
	})
}

func TestTruncatedSequenceDoesNotSwallowFollowingKeys(t *testing.T) {
	up := ui.KeyEvent{Key: ui.KeyUp}
	altBracket := ui.KeyEvent{Key: ui.KeyRune, Rune: '[', Mod: ui.ModAlt}
	parserExpect(t, []parserCase{
		{"\x1b[1;5\x1b[A", []ui.Event{up}},
		{"\x1b[12\x1bOP", []ui.Event{ui.KeyEvent{Key: ui.KeyF1}}},
		{"\x1b[1;2\rx", []ui.Event{ui.KeyEvent{Key: ui.KeyEnter}, ui.KeyEvent{Key: ui.KeyRune, Rune: 'x'}}},
		{"\x1b[5\t", []ui.Event{ui.KeyEvent{Key: ui.KeyTab}}},
		{"\x1b[5\x7f", []ui.Event{ui.KeyEvent{Key: ui.KeyBackspace}}},
		{"\x1b[1;é", []ui.Event{ui.KeyEvent{Key: ui.KeyRune, Rune: 'é'}}},
		{"\x1b[\x1b[A", []ui.Event{altBracket, up}},
		{"\x1b[é", []ui.Event{altBracket, ui.KeyEvent{Key: ui.KeyRune, Rune: 'é'}}},
		{"\x1b[\r", []ui.Event{altBracket, ui.KeyEvent{Key: ui.KeyEnter}}},
		{"\x1b[1;5A\x1b[A", []ui.Event{ui.KeyEvent{Key: ui.KeyUp, Mod: ui.ModCtrl}, up}},
		{"\x1b\x1b[1;5\x1b[A", []ui.Event{ui.KeyEvent{Key: ui.KeyEscape}, up}},
	})
}

func TestOverlongControlSequenceIsDiscardedToItsFinalByte(t *testing.T) {
	overlong := "\x1b[" + strings.Repeat("1;", 70)
	x := ui.KeyEvent{Key: ui.KeyRune, Rune: 'x'}
	parserExpect(t, []parserCase{
		{overlong + "mx", []ui.Event{x}},
		{overlong + strings.Repeat("2;", 500) + "~x", []ui.Event{x}},
		{overlong + "\x1b[A", []ui.Event{ui.KeyEvent{Key: ui.KeyUp}}},
		{overlong + "\rx", []ui.Event{ui.KeyEvent{Key: ui.KeyEnter}, x}},
		{overlong + "éx", []ui.Event{ui.KeyEvent{Key: ui.KeyRune, Rune: 'é'}, x}},
	})
}

func TestMouseReportsAreParsed(t *testing.T) {
	parserExpect(t, []parserCase{
		{"\x1b[<0;1;1M", []ui.Event{ui.MouseEvent{X: 0, Y: 0, Button: ui.MouseLeft, Action: ui.MousePress}}},
		{"\x1b[<0;1;1m", []ui.Event{ui.MouseEvent{X: 0, Y: 0, Button: ui.MouseLeft, Action: ui.MouseRelease}}},
		{"\x1b[<0;15;8M", []ui.Event{ui.MouseEvent{X: 14, Y: 7, Button: ui.MouseLeft, Action: ui.MousePress}}},
		{"\x1b[<1;2;2M", []ui.Event{ui.MouseEvent{X: 1, Y: 1, Button: ui.MouseMiddle, Action: ui.MousePress}}},
		{"\x1b[<2;3;3M", []ui.Event{ui.MouseEvent{X: 2, Y: 2, Button: ui.MouseRight, Action: ui.MousePress}}},
		{"\x1b[<3;4;4m", []ui.Event{ui.MouseEvent{X: 3, Y: 3, Button: ui.MouseNone, Action: ui.MouseRelease}}},
		{"\x1b[<32;5;5M", []ui.Event{ui.MouseEvent{X: 4, Y: 4, Button: ui.MouseLeft, Action: ui.MouseDrag}}},
		{"\x1b[<35;6;6M", []ui.Event{ui.MouseEvent{X: 5, Y: 5, Button: ui.MouseNone, Action: ui.MouseMove}}},
		{"\x1b[<64;1;1M", []ui.Event{ui.MouseEvent{Action: ui.MouseWheelUp}}},
		{"\x1b[<65;1;1M", []ui.Event{ui.MouseEvent{Action: ui.MouseWheelDown}}},
		{"\x1b[<66;1;1M", []ui.Event{ui.MouseEvent{Action: ui.MouseWheelLeft}}},
		{"\x1b[<67;1;1M", []ui.Event{ui.MouseEvent{Action: ui.MouseWheelRight}}},
		{"\x1b[<28;1;1M", []ui.Event{ui.MouseEvent{Button: ui.MouseLeft, Action: ui.MousePress, Mod: ui.ModShift | ui.ModAlt | ui.ModCtrl}}},
		{"\x1b[<;1;1M", nil},
		{"\x1b[<0;1M", nil},
		{"\x1b[<192;1;1M", nil},
		{"\x1b[<-1;1;1M", nil},
		{"\x1b[M !!", []ui.Event{ui.MouseEvent{X: 0, Y: 0, Button: ui.MouseLeft, Action: ui.MousePress}}},
		{"\x1b[M#!!", []ui.Event{ui.MouseEvent{X: 0, Y: 0, Button: ui.MouseNone, Action: ui.MouseRelease}}},
		{"\x1b[M@&#", []ui.Event{ui.MouseEvent{X: 5, Y: 2, Button: ui.MouseLeft, Action: ui.MouseDrag}}},
		{"\x1b[M`!!", []ui.Event{ui.MouseEvent{Action: ui.MouseWheelUp}}},
	})
}

func TestExtraMouseButtonsAreNotClicks(t *testing.T) {
	parserExpect(t, []parserCase{
		{"\x1b[<128;5;3M", []ui.Event{ui.MouseEvent{X: 4, Y: 2, Button: ui.MouseButton4, Action: ui.MousePress}}},
		{"\x1b[<128;5;3m", []ui.Event{ui.MouseEvent{X: 4, Y: 2, Button: ui.MouseButton4, Action: ui.MouseRelease}}},
		{"\x1b[<129;5;3M", []ui.Event{ui.MouseEvent{X: 4, Y: 2, Button: ui.MouseButton5, Action: ui.MousePress}}},
		{"\x1b[<161;5;3M", []ui.Event{ui.MouseEvent{X: 4, Y: 2, Button: ui.MouseButton5, Action: ui.MouseDrag}}},
		{"\x1b[<130;5;3M", nil},
		{"\x1b[<131;5;3m", nil},
	})
}

func TestBracketedPasteIsDeliveredAsOneEvent(t *testing.T) {
	parserExpect(t, []parserCase{
		{"\x1b[200~hello world\x1b[201~", []ui.Event{ui.PasteEvent{Text: "hello world"}}},
		{"\x1b[200~\x1b[201~", []ui.Event{ui.PasteEvent{Text: ""}}},
		{"\x1b[200~日本\r\n\t\x1b[201~", []ui.Event{ui.PasteEvent{Text: "日本\r\n\t"}}},
		{"\x1b[200~a\x1b[Ab\x03\x1b\x1b[201~", []ui.Event{ui.PasteEvent{Text: "a\x1b[Ab\x03\x1b"}}},
		{"\x1b[200~hello \x1b[201~wo", []ui.Event{
			ui.PasteEvent{Text: "hello "}, ui.KeyEvent{Key: ui.KeyRune, Rune: 'w'}, ui.KeyEvent{Key: ui.KeyRune, Rune: 'o'},
		}},
	})
}

func TestAmbiguousEscapePrefixResolvesWhenInputPauses(t *testing.T) {
	t.Parallel()
	esc := ui.KeyEvent{Key: ui.KeyEscape}
	alt := func(c rune) ui.KeyEvent { return ui.KeyEvent{Key: ui.KeyRune, Rune: c, Mod: ui.ModAlt} }
	r := func(c rune) ui.KeyEvent { return ui.KeyEvent{Key: ui.KeyRune, Rune: c} }
	for _, tc := range []parserCase{
		{"\x1b", []ui.Event{esc}},
		{"x\x1b", []ui.Event{r('x'), esc}},
		{"\x1b\x1b", []ui.Event{esc, esc}},
		{"\x1b[", []ui.Event{alt('[')}},
		{"\x1b]", []ui.Event{alt(']')}},
		{"\x1bP", []ui.Event{alt('P')}},
		{"\x1b_", []ui.Event{alt('_')}},
		{"\x1bO", []ui.Event{alt('O')}},
		{"\x1bO5", []ui.Event{alt('O'), r('5')}},
		{"\x1b[[", []ui.Event{alt('['), r('[')}},
		{"\x1b[M", []ui.Event{alt('['), r('M')}},
		{"\x1b[M !", []ui.Event{alt('['), r('M'), ui.KeyEvent{Key: ui.KeySpace, Rune: ' '}, r('!')}},
		{"\x1b\x1b[", []ui.Event{esc, alt('[')}},
		{"\x1b\x1bO", []ui.Event{esc, alt('O')}},
		{"\x1b\x1b[M", []ui.Event{esc, alt('['), r('M')}},
	} {
		for _, f := range parserFeeds {
			t.Run(fmt.Sprintf("%q %s", tc.input, f.name), func(t *testing.T) {
				t.Parallel()
				s := parserStartSession(t)
				if got := s.feed(f.split(tc.input), parserEscapeSettle); !slices.Equal(got, tc.want) {
					t.Errorf("%q fed %s, then a pause: got %s, want %s", tc.input, f.name, parserDescribe(got), parserDescribe(tc.want))
				}
			})
		}
	}
}

func TestCtrlCIsParsedInEveryEncoding(t *testing.T) {
	t.Parallel()
	ctrlC := []ui.Event{ui.KeyEvent{Key: ui.KeyRune, Rune: 'c', Mod: ui.ModCtrl}}
	for _, input := range []string{"\x03", "\x1b[99;5u", "\x1b[27;5;99~"} {
		for _, f := range parserFeeds {
			// Every case gets its own event loop: a second Ctrl+C within 400ms would make it quit.
			t.Run(fmt.Sprintf("%q %s", input, f.name), func(t *testing.T) {
				t.Parallel()
				s := parserStartSession(t)
				if got := s.feed(f.split(input), 0); !slices.Equal(got, ctrlC) {
					t.Errorf("%q fed %s: got %s, want %s", input, f.name, parserDescribe(got), parserDescribe(ctrlC))
				}
			})
		}
	}
}

func TestTerminalResponsesAreNotTypedAsKeys(t *testing.T) {
	x := []ui.Event{ui.KeyEvent{Key: ui.KeyRune, Rune: 'x'}}
	var cases []parserCase
	for _, reply := range []string{
		"\x1b[?2026;2$y",
		"\x1b[?2031;1$y",
		"\x1b[?997;1n",
		"\x1b]11;rgb:f6f6/f8f8/fafa\x1b\\",
		"\x1b]11;rgb:1616/1616/1e1e\x07",
		"\x1b]52;c;ignored\x07",
		"\x1b[?1u",
		"\x1b[6;20;10t",
		"\x1bP>|ghostty 1.1.0\x1b\\",
		"\x1bPother-dcs\x1b\\",
		"\x1b_Gi=31;OK\x1b\\",
		"\x1b_Gi=99;EINVAL:bad\x1b\\",
		"\x1b_Gi=1297612801;ENOENT:gone\x1b\\",
		"\x1b_other-apc\x1b\\",
		"\x1b[?62;1;2;4;6;9;15;22c",
		"\x1b[I",
		"\x1b[O",
		"\x1b[?;u",
		"\x1b[?c",
		"\x1b[?1;$y",
		"\x1b[?3$y",
		"\x1b[?997;9n",
		"\x1b[6;0;0t",
		"\x1b[6;20t",
		"\x1b]11;not-a-color\x07",
		"\x1bP>|\x1b\\",
	} {
		cases = append(cases, parserCase{reply + "x", x})
	}
	parserExpect(t, cases)
}

func TestOverlongStringSequenceIsDiscardedToItsTerminator(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("a", 3*4096+17)
	x := []ui.Event{ui.KeyEvent{Key: ui.KeyRune, Rune: 'x'}}
	for _, tc := range []struct {
		name string
		parserCase
	}{
		{"OSC ended by BEL", parserCase{"\x1b]52;c;" + long + "\x07x", x}},
		{"OSC ended by ST", parserCase{"\x1b]52;c;" + long + "\x1b\\x", x}},
		{"DCS ended by ST", parserCase{"\x1bP>|" + long + "\x1b\\x", x}},
		{"APC ended by ST", parserCase{"\x1b_G" + long + "\x1b\\x", x}},
		{"DCS does not end at BEL", parserCase{"\x1bP" + long + "\x07" + long + "\x1b\\x", x}},
		{"cut off by the next escape sequence", parserCase{"\x1b]52;c;" + long + "\x1b[A", []ui.Event{ui.KeyEvent{Key: ui.KeyUp}}}},
		{"two in a row", parserCase{"\x1b]1;" + long + "\x07\x1b_G" + long + "\x1b\\x", x}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := parserStartSession(t)
			for _, f := range append(parserFeeds, parserChunked(3), parserChunked(1000), parserChunked(4097)) {
				if got := s.feed(f.split(tc.input), 0); !slices.Equal(got, tc.want) {
					t.Errorf("fed %s: got %d events %.200s, want %s", f.name, len(got), parserDescribe(got), parserDescribe(tc.want))
				}
			}
		})
	}
}

func TestDiscardedStringSurvivesAPauseInTheInput(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("a", 3*4096+17)
	s := parserStartSession(t)
	s.live.Input("\x1b]52;c;" + long)
	time.Sleep(parserEscapeSettle)
	want := []ui.Event{ui.KeyEvent{Key: ui.KeyRune, Rune: 'y'}}
	if got := s.feed([]string{long + "\x07y"}, 0); !slices.Equal(got, want) {
		t.Fatalf("an overlong OSC string interrupted by a pause: got %d events %.200s, want %s", len(got), parserDescribe(got), parserDescribe(want))
	}
}

func TestUnterminatedPasteIsHandedOnInBoundedPieces(t *testing.T) {
	t.Parallel()
	s := parserStartSession(t)
	chunk := strings.Repeat("0123456789abcdef", 4096)
	const chunks = 4 * parserMaxPasteChunk / (16 * 4096)
	s.live.Input("\x1b[200~")
	for range chunks {
		s.live.Input(chunk)
	}
	total := chunks * len(chunk)
	s.live.WaitFor(func() bool { return s.rec.pastedBytes() >= total-2*parserMaxPasteChunk }, 0)

	got := s.feed([]string{"tail\x1b[201~x"}, 0)
	if len(got) == 0 || got[len(got)-1] != (ui.KeyEvent{Key: ui.KeyRune, Rune: 'x'}) {
		t.Fatalf("the key typed after the paste did not arrive last: %s", parserDescribe(got))
	}
	var pasted strings.Builder
	for i, ev := range got[:len(got)-1] {
		pe, ok := ev.(ui.PasteEvent)
		if !ok {
			t.Fatalf("event %d inside the paste is %s", i, parserDescribe([]ui.Event{ev}))
		}
		if len(pe.Text) > parserMaxPasteChunk {
			t.Fatalf("paste piece %d is %d bytes, above the %d byte limit", i, len(pe.Text), parserMaxPasteChunk)
		}
		pasted.WriteString(pe.Text)
	}
	if want := strings.Repeat(chunk, chunks) + "tail"; pasted.String() != want {
		t.Fatalf("the paste arrived as %d bytes, want %d bytes ending in \"tail\"", pasted.Len(), len(want))
	}
}

func TestSplitPastePiecesAreSeamless(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(7))
	alphabet := []string{"a", "b", " ", "\r\n", "\r\n", "é", "日本", "👩\u200d💻", "\n", "\t", "x\r\ny"}
	s := parserStartSession(t)
	for round := range 3 {
		var sb strings.Builder
		for sb.Len() < 3*parserMaxPasteChunk+rng.Intn(4096) {
			sb.WriteString(alphabet[rng.Intn(len(alphabet))])
		}
		want := sb.String()
		stream := "\x1b[200~" + want + "\x1b[201~"
		var reads []string
		for len(stream) > 0 {
			n := min(1+rng.Intn(70000), len(stream))
			reads = append(reads, stream[:n])
			stream = stream[n:]
		}

		var pieces []string
		for i, ev := range s.feed(reads, 0) {
			pe, ok := ev.(ui.PasteEvent)
			if !ok {
				t.Fatalf("round %d: event %d is %s, want only paste pieces", round, i, parserDescribe([]ui.Event{ev}))
			}
			pieces = append(pieces, pe.Text)
		}
		if got := strings.Join(pieces, ""); got != want {
			t.Fatalf("round %d: the pieces join to %d bytes, want the %d pasted bytes", round, len(got), len(want))
		}
		for i, piece := range pieces {
			if !utf8.ValidString(piece) {
				t.Fatalf("round %d: piece %d is not valid UTF-8 (a character was cut in two)", round, i)
			}
			if len(piece) > parserMaxPasteChunk {
				t.Fatalf("round %d: piece %d is %d bytes, above the %d byte limit", round, i, len(piece), parserMaxPasteChunk)
			}
			if i+1 < len(pieces) && strings.HasSuffix(piece, "\r") && strings.HasPrefix(pieces[i+1], "\n") {
				t.Fatalf("round %d: a CR LF line break was split between pieces %d and %d", round, i, i+1)
			}
		}
	}
}

func FuzzInputChunkingDoesNotChangeEvents(f *testing.F) {
	for _, seed := range []string{
		"hello world",
		"\x1b", "\x1b[", "\x1bO", "\x1b]", "\x1bP", "\x1b_", "\x1b\x1b",
		"\x1b[A\x1b[1;5C\x1b[24~",
		"\x1b[107;5u\x1b[9;2:2u\x1b[97;1:3u",
		"\x1b[<0;15;8M\x1b[<64;1;1M\x1b[<35;10;20m",
		"\x1b[200~hello \x1b[201~world",
		"\x1b[?2026;2$y\x1b[?997;1n\x1b[6;20;10t\x1b[?1u",
		"\x1b]11;rgb:1a1a/1b1b/2626\x07\x1b]11;#ffffff\x1b\\",
		"\x1bP>|kitty(0.35.2)\x1b\\\x1b_Gi=31;OK\x1b\\",
		"\x1b[?62;1;4;22c",
		"e\u0301 世界 🚀",
		"\x00\x01\x08\x09\x0d\x7f\xff\x1bx",
		"\x1b\x1b[", "\x1b\x1bO", "\x1b\x1b[A", "\x1b\x1b[1;5", "\x1b\x1b[[", "\x1b\x1b[M !",
		"\x1b[[", "\x1b[[A", "\x1b[[Z", "\x1b[M", "\x1b[M !!", "\x1b[M\x1b\x1b\x1b", "\x1b[M\x00\x00\x00",
		"\x1bO5", "\x1bO55", "\x1bO555", "\x1bO5555P", "\x1bO5P", "\x1bO;P",
		"\x1b[3$", "\x1b[3$x", "\x1b[?3$y", "\x1b[27;5;13~", "\x1b[57414u", "\x1b[<128;1;1M",
		"\x1b\x1b[200~x\x1b[201~", "\x1c\x1d\x1e\x1f",
		"\x03\x03", "a\x03b\x03c", "\x1b[99;5u\x03",
	} {
		f.Add(seed, uint8(1))
		f.Add(seed, uint8(len(seed)/2))
	}
	f.Fuzz(func(t *testing.T, data string, split uint8) {
		if strings.ContainsRune(data, parserSentinel) {
			t.Skip("the input contains the key that marks its end")
		}
		// A bracketed paste end marker closes whatever the input left open (a paste, a string, a
		// partial sequence), so the sentinel typed after it is always read as a key.
		input := data + "\x1b[201~"
		cut := int(split) % (len(input) + 1)
		feeds := [][]string{{input}, {input[:cut], input[cut:]}}
		if len(input) <= 64 {
			feeds = append(feeds, parserBytes(input))
		}
		sessions := make([]*parserSession, len(feeds))
		for i, reads := range feeds {
			sessions[i] = parserStartSession(t)
			sessions[i].send(reads, 0)
		}
		whole, wholeQuit := sessions[0].settle()
		for i, s := range sessions[1:] {
			got, quit := s.settle()
			if quit != wholeQuit {
				t.Fatalf("%q fed as %q: the event loop quit=%v, fed whole quit=%v", data, feeds[i+1], quit, wholeQuit)
			}
			if !quit && !slices.Equal(parserWithoutPointerMotion(got), parserWithoutPointerMotion(whole)) {
				t.Fatalf("%q fed as %q:\n got %s\nwant %s (fed whole)", data, feeds[i+1], parserDescribe(got), parserDescribe(whole))
			}
		}
	})
}

// parserSentinel is the key typed after every input to learn that the event loop has handled it.
const parserSentinel = '\uE000'

type parserCase struct {
	input string
	want  []ui.Event
}

type parserFeed struct {
	name  string
	split func(input string) []string
}

var parserFeeds = []parserFeed{
	{"whole", func(input string) []string { return []string{input} }},
	{"one byte per read", parserBytes},
}

func parserBytes(input string) []string {
	reads := make([]string, len(input))
	for i := range len(input) {
		reads[i] = input[i : i+1]
	}
	return reads
}

func parserChunked(n int) parserFeed {
	return parserFeed{fmt.Sprintf("in reads of %d bytes", n), func(input string) []string {
		var reads []string
		for len(input) > 0 {
			k := min(n, len(input))
			reads = append(reads, input[:k])
			input = input[k:]
		}
		return reads
	}}
}

// parserExpect feeds every case to one event loop, whole and then one byte per read, and compares
// the events the focused element receives with the expected ones.
func parserExpect(t *testing.T, cases []parserCase) {
	t.Helper()
	s := parserStartSession(t)
	for _, tc := range cases {
		for _, f := range parserFeeds {
			if got := s.feed(f.split(tc.input), 0); !slices.Equal(got, tc.want) {
				t.Errorf("%q fed %s: got %s, want %s", tc.input, f.name, parserDescribe(got), parserDescribe(tc.want))
			}
		}
	}
}

// parserSession is a running event loop whose only element fills the screen, holds the focus, and
// records every key, mouse, and paste event it receives.
type parserSession struct {
	t    testing.TB
	live *utils.Live
	rec  *parserRecorder
}

type parserRecorder struct {
	mu        sync.Mutex
	events    []ui.Event
	sentinel  chan struct{}
	mounted   chan struct{}
	unmounted chan struct{}
}

// parserStartSession starts a session and waits until its element is mounted, so that input
// which makes the event loop quit always finds an element to unmount.
func parserStartSession(t testing.TB) *parserSession {
	t.Helper()
	rec := &parserRecorder{sentinel: make(chan struct{}, 1), mounted: make(chan struct{}), unmounted: make(chan struct{})}
	recorder := ui.Component0(func(c *ui.Ctx) ui.Node {
		ui.UseFocus(c, ui.FocusOpts{ID: "recorder", AutoFocus: true})
		ui.UseEffect(c, func() ui.Cleanup {
			close(rec.mounted)
			return func() { close(rec.unmounted) }
		}, ui.OnMount)
		onKey := func(ev *ui.KeyEvent) {
			ev.PreventDefault()
			if ev.Key == ui.KeyRune && ev.Rune == parserSentinel && ev.Mod == 0 {
				rec.sentinel <- struct{}{}
				return
			}
			rec.record(ui.KeyEvent{Key: ev.Key, Rune: ev.Rune, Mod: ev.Mod, Repeat: ev.Repeat, Release: ev.Release})
		}
		onMouse := func(ev *ui.MouseEvent) {
			rec.record(ui.MouseEvent{X: ev.X, Y: ev.Y, Button: ev.Button, Action: ev.Action, Mod: ev.Mod})
		}
		return ui.Box(ui.Props{
			ID:          "recorder",
			Focusable:   true,
			Style:       ui.Style{Width: ui.Pct(100), Height: ui.Pct(100)},
			OnKeyDown:   onKey,
			OnKeyUp:     onKey,
			OnMouseDown: onMouse,
			OnMouseUp:   onMouse,
			OnMouseMove: onMouse,
			OnWheel:     onMouse,
			OnPaste:     func(ev *ui.PasteEvent) { rec.record(ui.PasteEvent{Text: ev.Text}) },
		})
	})
	s := &parserSession{t: t, live: utils.Run(t, recorder()), rec: rec}
	select {
	case <-rec.mounted:
	case <-time.After(5 * time.Second):
		t.Fatal("the session's element was never mounted")
	}
	return s
}

func (r *parserRecorder) record(ev ui.Event) {
	r.mu.Lock()
	r.events = append(r.events, ev)
	r.mu.Unlock()
}

func (r *parserRecorder) take() []ui.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	evs := r.events
	r.events = nil
	return evs
}

func (r *parserRecorder) pastedBytes() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, ev := range r.events {
		if pe, ok := ev.(ui.PasteEvent); ok {
			n += len(pe.Text)
		}
	}
	return n
}

// feed delivers each read to the terminal, waits for settle (for cases that depend on the
// event loop resolving an escape prefix after a pause), and returns the events the input produced.
func (s *parserSession) feed(reads []string, settle time.Duration) []ui.Event {
	s.t.Helper()
	s.send(reads, settle)
	evs, quit := s.settle()
	if quit {
		s.t.Fatalf("the event loop quit while handling %q", reads)
	}
	return evs
}

func (s *parserSession) send(reads []string, settle time.Duration) {
	for _, r := range reads {
		s.live.Input(r)
	}
	time.Sleep(settle)
	s.live.Input(string(parserSentinel))
}

// settle waits until the sentinel arrives or the event loop quits, and returns the events
// recorded before it. A double Ctrl+C makes the loop quit without handing on the second one, so
// when a Ctrl+C was delivered the loop may still be on its way out: it is given a second to unmount.
func (s *parserSession) settle() (evs []ui.Event, quit bool) {
	s.t.Helper()
	select {
	case <-s.rec.sentinel:
	case <-s.rec.unmounted:
		return s.rec.take(), true
	case <-time.After(5 * time.Second):
		s.t.Fatalf("the key typed after the input was never delivered")
	}
	evs = s.rec.take()
	if slices.ContainsFunc(evs, func(ev ui.Event) bool { k, ok := ev.(ui.KeyEvent); return ok && k.Matches("ctrl+c") }) {
		select {
		case <-s.rec.unmounted:
			return evs, true
		case <-time.After(time.Second):
		}
	}
	return evs, false
}

// parserWithoutPointerMotion drops mouse moves and drags: consecutive ones coalesce in the event queue
// when the loop falls behind, so how many of them arrive depends on timing, not on the input.
func parserWithoutPointerMotion(evs []ui.Event) []ui.Event {
	return slices.DeleteFunc(slices.Clone(evs), func(ev ui.Event) bool {
		me, ok := ev.(ui.MouseEvent)
		return ok && (me.Action == ui.MouseMove || me.Action == ui.MouseDrag)
	})
}

func parserDescribe(evs []ui.Event) string {
	parts := make([]string, len(evs))
	for i, ev := range evs {
		switch e := ev.(type) {
		case ui.KeyEvent:
			parts[i] = fmt.Sprintf("key %q{Key:%d Rune:%q Mod:%d", e.String(), e.Key, e.Rune, e.Mod)
			if e.Repeat {
				parts[i] += " Repeat"
			}
			if e.Release {
				parts[i] += " Release"
			}
			parts[i] += "}"
		case ui.MouseEvent:
			parts[i] = fmt.Sprintf("mouse{X:%d Y:%d Button:%d Action:%d Mod:%d}", e.X, e.Y, e.Button, e.Action, e.Mod)
		case ui.PasteEvent:
			if len(e.Text) > 40 {
				parts[i] = fmt.Sprintf("paste of %d bytes", len(e.Text))
			} else {
				parts[i] = fmt.Sprintf("paste %q", e.Text)
			}
		}
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// parserMaxPasteChunk is maxPasteChunk in parser.go: a bracketed paste larger than this is handed
// on in pieces of at most this many bytes.
const parserMaxPasteChunk = 1 << 20

// parserEscapeSettle is several times the 25ms after which the event loop decides that a pending
// escape prefix (a lone ESC, "ESC [", ...) is complete because no more input followed it.
const parserEscapeSettle = 150 * time.Millisecond
