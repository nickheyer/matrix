// Package bridge connects the public matrix and devtools packages and the internal test harness
// to the internal runtime without exposing internal types in public signatures.
package bridge

import (
	"github.com/nickheyer/matrix/internal/fiber"
	"github.com/nickheyer/matrix/internal/layout"
	"github.com/nickheyer/matrix/internal/runtime"
)

// UnwrapEngine extracts the underlying internal Engine from a *matrix.Engine.
var UnwrapEngine func(eng any) *runtime.Engine

// WrapEngine wraps an internal Engine in a *matrix.Engine.
var WrapEngine func(raw *runtime.Engine) any

// FiberTreeSnapshot returns the internal fiber snapshot for eng.
func FiberTreeSnapshot(eng any) *fiber.FiberSnapshot {
	if raw := UnwrapEngine(eng); raw != nil {
		return raw.FiberTreeSnapshot()
	}
	return nil
}

// VisitHostNodes visits all mounted host layout nodes of eng.
func VisitHostNodes(eng any, fn func(*layout.Node) bool) bool {
	if raw := UnwrapEngine(eng); raw != nil {
		return raw.VisitHostNodes(fn)
	}
	return false
}
