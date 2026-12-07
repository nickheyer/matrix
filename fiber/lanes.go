package fiber

import (
	"math/bits"
	"time"
)

// Lanes is a 32-bit priority bitmask modeled directly on React's ReactFiberLane.js.
// Lower bit index = higher priority.
type Lanes uint32

const (
	NoLanes             Lanes = 0
	SyncLane            Lanes = 1 << 0 // Urgent discrete user input (keypress, click, focus)
	InputContinuousLane Lanes = 1 << 1 // Continuous pointer gestures (drag, hover, wheel)
	DefaultLane         Lanes = 1 << 2 // Standard async updates, timers, channel streams
	TransitionLane1     Lanes = 1 << 3 // Concurrent startTransition work (interruptible!)
	TransitionLane2     Lanes = 1 << 4
	TransitionLane3     Lanes = 1 << 5
	TransitionLane4     Lanes = 1 << 6
	IdleLane            Lanes = 1 << 7 // Background / low-priority telemetry
	OffscreenLane       Lanes = 1 << 8 // Hidden Activity/Offscreen background pre-render
	AllTransitionLanes  Lanes = TransitionLane1 | TransitionLane2 | TransitionLane3 | TransitionLane4
	UrgentLanes         Lanes = SyncLane | InputContinuousLane
)

// MergeLanes combines two lane masks.
func MergeLanes(a, b Lanes) Lanes { return a | b }

// RemoveLanes clears bits in subset from set.
func RemoveLanes(set, subset Lanes) Lanes { return set &^ subset }

// IncludesSomeLane reports whether a and b share at least one lane bit.
func IncludesSomeLane(a, b Lanes) bool { return (a & b) != NoLanes }

// IsSubsetOfLanes reports whether all bits in subset are contained in set.
func IsSubsetOfLanes(set, subset Lanes) bool { return (set & subset) == subset }

// GetHighestPriorityLane extracts the lowest-index (highest-priority) set bit.
func GetHighestPriorityLane(lanes Lanes) Lanes {
	if lanes == NoLanes {
		return NoLanes
	}
	return Lanes(1 << bits.TrailingZeros32(uint32(lanes)))
}

// IsUrgent reports whether any urgent (non-interruptible) lane is active.
func IsUrgent(lanes Lanes) bool {
	return IncludesSomeLane(lanes, UrgentLanes)
}

// LaneIndex returns the bit index (0..31) of the highest-priority set lane, or -1 if NoLanes.
func LaneIndex(lane Lanes) int {
	if lane == NoLanes {
		return -1
	}
	return bits.TrailingZeros32(uint32(lane))
}

// LaneExpirationTimeout returns the starvation deadline for a single priority lane.
// A zero duration means the lane either never starves (SyncLane) or never forces expiration (OffscreenLane).
func LaneExpirationTimeout(lane Lanes) time.Duration {
	switch lane {
	case SyncLane:
		return 0
	case InputContinuousLane:
		return 250 * time.Millisecond
	case DefaultLane:
		return 500 * time.Millisecond
	case TransitionLane1, TransitionLane2, TransitionLane3, TransitionLane4:
		return 3 * time.Second
	case IdleLane:
		return 10 * time.Second
	case OffscreenLane:
		return 0
	default:
		return 5 * time.Second
	}
}

// Flags tracks side effects discovered during the render phase (ReactFiberFlags.js).
type Flags uint32

const (
	NoFlags       Flags = 0
	Placement     Flags = 1 << 0 // Insert or move host node
	Update        Flags = 1 << 1 // Mutate host node props/style/text
	ChildDeletion Flags = 1 << 2 // Unmount deleted child fibers
	Passive       Flags = 1 << 3 // Run UseEffect asynchronously after paint
	Layout        Flags = 1 << 4 // Run UseLayoutEffect synchronously during commit
	DidCapture    Flags = 1 << 5 // ErrorBoundary or Suspense caught a signal
	Visibility    Flags = 1 << 6 // Activity/Offscreen transitioned visible <-> hidden
	MutationMask  Flags = Placement | Update | ChildDeletion | Visibility
)
