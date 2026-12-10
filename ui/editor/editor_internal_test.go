package editor

import "testing"

// verifyRBInvariants checks all 5 Red-Black Tree axioms plus exact subtree byte & LF aggregates.
func verifyRBInvariants(t *testing.T, pt *PieceTable) {
	t.Helper()
	if pt.sentinel.color != rbBlack {
		t.Fatalf("sentinel must be black")
	}
	if pt.root == pt.sentinel {
		if pt.totalBytes != 0 || pt.totalLF != 0 {
			t.Fatalf("empty tree has non-zero totals: bytes=%d lf=%d", pt.totalBytes, pt.totalLF)
		}
		return
	}
	if pt.root.color != rbBlack {
		t.Fatalf("root must be black")
	}
	if pt.root.parent != pt.sentinel {
		t.Fatalf("root.parent must be sentinel")
	}

	var check func(n *rbNode) (bytes, lf, blackHeight int)
	check = func(n *rbNode) (int, int, int) {
		if n == pt.sentinel {
			return 0, 0, 1
		}
		if n.piece.length <= 0 {
			t.Fatalf("zero/negative piece length: %+v", n.piece)
		}
		if n.left != pt.sentinel && n.left.parent != n {
			t.Fatalf("broken left parent pointer")
		}
		if n.right != pt.sentinel && n.right.parent != n {
			t.Fatalf("broken right parent pointer")
		}
		if n.color == rbRed && (n.left.color == rbRed || n.right.color == rbRed) {
			t.Fatalf("red-red violation in RB tree")
		}
		lb, llf, lbh := check(n.left)
		rb, rlf, rbh := check(n.right)
		if lbh != rbh {
			t.Fatalf("black-height mismatch: left=%d right=%d", lbh, rbh)
		}
		if n.leftBytes != lb || n.leftLF != llf {
			t.Fatalf("subtree aggregate mismatch: got (%d,%d), want (%d,%d)", n.leftBytes, n.leftLF, lb, llf)
		}
		wantLF := pt.buffers[n.piece.bufIdx].countLF(n.piece.start, n.piece.start+n.piece.length)
		if n.piece.lfCount != wantLF {
			t.Fatalf("piece lfCount mismatch: got %d, want %d", n.piece.lfCount, wantLF)
		}
		bh := lbh
		if n.color == rbBlack {
			bh++
		}
		return lb + n.piece.length + rb, llf + n.piece.lfCount + rlf, bh
	}

	totB, totLF, _ := check(pt.root)
	if totB != pt.totalBytes || totLF != pt.totalLF {
		t.Fatalf("root totals mismatch: tree=(%d,%d) cached=(%d,%d)", totB, totLF, pt.totalBytes, pt.totalLF)
	}
}
