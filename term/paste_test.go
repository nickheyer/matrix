package term

import (
	"math/rand"
	"strings"
	"testing"
	"unicode/utf8"
)

// A bracketed paste has no size limit of its own: the terminal - or, over SSH and the web
// transport, any remote peer - decides how much arrives before the closing marker, or whether
// one arrives at all. The parser must hand a huge paste on in pieces instead of holding all of
// it: its own memory stays bounded no matter how much is sent.
func TestUnterminatedPasteDoesNotAccumulateWithoutBound(t *testing.T) {
	var p InputParser
	if evs := p.Feed([]byte("\x1b[200~"), false); len(evs) != 0 {
		t.Fatalf("unexpected events %v", evs)
	}
	chunk := []byte(strings.Repeat("0123456789abcdef", 4096)) // 64 KiB
	total, delivered := 0, 0
	for i := 0; i < 512; i++ { // 32 MiB, never terminated
		for _, ev := range p.Feed(chunk, false) {
			pe, ok := ev.(PasteEvent)
			if !ok {
				t.Fatalf("unexpected event %T inside a paste", ev)
			}
			delivered += len(pe.Text)
		}
		total += len(chunk)
		if held := p.pasteBuf.Len() + len(p.buf); held > 2*maxPasteChunk {
			t.Fatalf("after %d bytes of an unterminated paste the parser holds %d bytes", total, held)
		}
	}
	if delivered < total-2*maxPasteChunk {
		t.Fatalf("only %d of %d pasted bytes were handed on", delivered, total)
	}
	// The end of the paste still ends it, and typing works again.
	evs := p.Feed([]byte("tail\x1b[201~x"), false)
	if len(evs) < 2 {
		t.Fatalf("after the closing marker: %d events, want the last piece(s) and a key", len(evs))
	}
	var rest strings.Builder
	for _, ev := range evs[:len(evs)-1] {
		pe, ok := ev.(PasteEvent)
		if !ok {
			t.Fatalf("unexpected event %T before the end of the paste", ev)
		}
		rest.WriteString(pe.Text)
	}
	if delivered+rest.Len() != total+len("tail") || !strings.HasSuffix(rest.String(), "tail") {
		t.Fatalf("paste delivered %d bytes in total, want %d, ending in \"tail\"", delivered+rest.Len(), total+len("tail"))
	}
	if ke, ok := evs[len(evs)-1].(KeyEvent); !ok || ke.Rune != 'x' {
		t.Fatalf("key after paste = %#v", evs[len(evs)-1])
	}
	if p.pasteBuf.Cap() > 64<<10 {
		t.Fatalf("the parser keeps a %d byte buffer after the paste ended", p.pasteBuf.Cap())
	}
}

// Pieces of a split paste join back to exactly what was pasted, never cut a UTF-8 sequence in
// two, and never separate a CR from its LF (a consumer that normalizes line endings per event
// would turn that into two line breaks).
func TestSplitPastePiecesAreSeamless(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	alphabet := []string{"a", "b", " ", "\r\n", "\r\n", "é", "日本", "👩‍💻", "\n", "\t", "x\r\ny"}
	for round := 0; round < 6; round++ {
		var sb strings.Builder
		for sb.Len() < 3*maxPasteChunk+rng.Intn(4096) {
			sb.WriteString(alphabet[rng.Intn(len(alphabet))])
		}
		want := sb.String()
		stream := []byte("\x1b[200~" + want + "\x1b[201~")

		var p InputParser
		var pieces []string
		for len(stream) > 0 {
			n := 1 + rng.Intn(70000)
			if n > len(stream) {
				n = len(stream)
			}
			for _, ev := range p.Feed(stream[:n], false) {
				pe, ok := ev.(PasteEvent)
				if !ok {
					t.Fatalf("unexpected event %T", ev)
				}
				pieces = append(pieces, pe.Text)
			}
			stream = stream[n:]
		}
		if got := strings.Join(pieces, ""); got != want {
			t.Fatalf("round %d: pieces join to %d bytes, want %d (content differs)", round, len(got), len(want))
		}
		if len(pieces) < 3 {
			t.Fatalf("round %d: a %d byte paste came as %d piece(s)", round, len(want), len(pieces))
		}
		for i, piece := range pieces {
			if !utf8.ValidString(piece) {
				t.Fatalf("round %d: piece %d is not valid UTF-8 (a character was cut in two)", round, i)
			}
			if len(piece) > maxPasteChunk {
				t.Fatalf("round %d: piece %d is %d bytes, above the %d limit", round, i, len(piece), maxPasteChunk)
			}
			if i+1 < len(pieces) && strings.HasSuffix(piece, "\r") && strings.HasPrefix(pieces[i+1], "\n") {
				t.Fatalf("round %d: CR LF split between pieces %d and %d", round, i, i+1)
			}
		}
	}
}

// An ordinary paste is still one event.
func TestOrdinaryPasteIsOneEvent(t *testing.T) {
	text := strings.Repeat("line of pasted text\r\n", 2000) // 42 KiB
	evs := feedAll("\x1b[200~" + text + "\x1b[201~")
	if len(evs) != 1 {
		t.Fatalf("%d events for one ordinary paste", len(evs))
	}
	if pe := evs[0].(PasteEvent); pe.Text != text {
		t.Fatalf("paste text changed (%d bytes, want %d)", len(pe.Text), len(text))
	}
}
