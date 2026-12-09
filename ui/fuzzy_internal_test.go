package ui

import "testing"

// fuzzyScore matches characters, not bytes.
func TestFuzzyScoreMatchesCodePoints(t *testing.T) {
	// "é" is C3 A9; "ñ©" is C3 B1 C2 A9: both bytes of the needle occur, in order, in a
	// haystack that does not contain the character.
	if _, ok := fuzzyScore("ñ©", "é"); ok {
		t.Fatalf("fuzzyScore matched é in ñ© by its bytes")
	}
	if _, ok := fuzzyScore("ここ", "こ㒁"); ok {
		t.Fatalf("fuzzyScore matched a needle whose second character is not in the haystack")
	}
	for _, tc := range []struct{ hay, needle string }{
		{"café au lait", "cél"},
		{"日本語のテキスト", "日テ"},
		{"naïve résumé", "ïé"},
		{"plain ascii", "pai"},
		{"👨‍👩‍👧 family", "👨f"},
	} {
		if _, ok := fuzzyScore(tc.hay, tc.needle); !ok {
			t.Errorf("fuzzyScore(%q, %q) did not match a subsequence of characters", tc.hay, tc.needle)
		}
	}
	// The score counts characters: the same match scores the same in any script.
	a, _ := fuzzyScore("abc", "b")
	b, _ := fuzzyScore("日本語", "本")
	if a != b {
		t.Errorf("substring score depends on the encoding: %d for ASCII, %d for CJK", a, b)
	}
	a, _ = fuzzyScore("a-b-c", "abc")
	b, _ = fuzzyScore("日-本-語", "日本語")
	if a != b {
		t.Errorf("subsequence score depends on the encoding: %d for ASCII, %d for CJK", a, b)
	}
	// Consecutive characters beat scattered ones; a substring beats both.
	run, _ := fuzzyScore("xabyc", "abc")
	scattered, _ := fuzzyScore("xaybyc", "abc")
	sub, _ := fuzzyScore("xabcy", "abc")
	if !(sub > run && run > scattered) {
		t.Errorf("ranking: substring %d, run %d, scattered %d", sub, run, scattered)
	}
}
