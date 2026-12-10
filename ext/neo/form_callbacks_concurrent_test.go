package neo_test

import (
	"sync/atomic"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/neo"
	"github.com/nickheyer/matrix/matrixtest"
)

// FormHandle.Submit and Reset may run on another goroutine while the Form re-renders with new
// OnSubmit/OnReset callbacks; the handle hands the callbacks over without a data race.
func TestFormHandleCallbacksSwapWhileSubmitting(t *testing.T) {
	const rounds = 200
	var form *neo.FormHandle
	var bump func(func(int) int)
	var submits, resets atomic.Int32
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		n, b := matrix.UseStateFunc(c, 0)
		bump = b
		// New closures with every render, as callbacks written inline are.
		return neo.Form(neo.FormProps{
			OnSubmit: func(neo.FormSnapshot) { submits.Add(1); _ = n },
			OnReset:  func() { resets.Add(1); _ = n },
		}, matrix.FC0(func(c *matrix.Ctx) matrix.Node {
			form = neo.UseForm(c)
			return matrix.Text("fields")
		}))
	}, 20, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	f := form
	if f == nil {
		t.Fatal("no form handle")
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for range rounds {
			f.Submit()
			f.Reset()
		}
	}()
	for range rounds {
		bump(func(v int) int { return v + 1 })
		h.Flush()
	}
	<-done
	h.Flush()
	if submits.Load() != rounds || resets.Load() != rounds {
		t.Fatalf("OnSubmit ran %d times and OnReset %d times, want %d each", submits.Load(), resets.Load(), rounds)
	}
}
