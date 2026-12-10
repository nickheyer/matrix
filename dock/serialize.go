package dock

import (
	"encoding/json"
	"fmt"
)

// MarshalJSON encodes SplitDir as a canonical JSON string ("horizontal" or "vertical").
func (d SplitDir) MarshalJSON() ([]byte, error) {
	if !d.valid() {
		return nil, fmt.Errorf("dock: invalid SplitDir %d", d)
	}
	return json.Marshal(d.String())
}

// UnmarshalJSON decodes SplitDir from its canonical JSON string or integer value.
func (d *SplitDir) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		switch s {
		case "horizontal":
			*d = SplitHorizontal
			return nil
		case "vertical":
			*d = SplitVertical
			return nil
		default:
			return fmt.Errorf("dock: unknown SplitDir %q", s)
		}
	}
	var n uint8
	if err := json.Unmarshal(data, &n); err == nil {
		cand := SplitDir(n)
		if !cand.valid() {
			return fmt.Errorf("dock: invalid SplitDir %d", n)
		}
		*d = cand
		return nil
	}
	return fmt.Errorf("dock: invalid SplitDir JSON %s", string(data))
}

// MarshalJSON encodes NodeKind as a canonical JSON string ("split" or "tabs").
func (k NodeKind) MarshalJSON() ([]byte, error) {
	if !k.valid() {
		return nil, fmt.Errorf("dock: invalid NodeKind %d", k)
	}
	return json.Marshal(k.String())
}

// UnmarshalJSON decodes NodeKind from its canonical JSON string or integer value.
func (k *NodeKind) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		switch s {
		case "split":
			*k = KindSplit
			return nil
		case "tabs":
			*k = KindTabs
			return nil
		default:
			return fmt.Errorf("dock: unknown NodeKind %q", s)
		}
	}
	var n uint8
	if err := json.Unmarshal(data, &n); err == nil {
		cand := NodeKind(n)
		if !cand.valid() {
			return fmt.Errorf("dock: invalid NodeKind %d", n)
		}
		*k = cand
		return nil
	}
	return fmt.Errorf("dock: invalid NodeKind JSON %s", string(data))
}

// MarshalJSON encodes DropZone as a canonical JSON string.
func (z DropZone) MarshalJSON() ([]byte, error) {
	if !z.valid() {
		return nil, fmt.Errorf("dock: invalid DropZone %d", z)
	}
	return json.Marshal(z.String())
}

// UnmarshalJSON decodes DropZone from its canonical JSON string or integer value.
func (z *DropZone) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		switch s {
		case "none":
			*z = ZoneNone
			return nil
		case "left":
			*z = ZoneLeft
			return nil
		case "right":
			*z = ZoneRight
			return nil
		case "top":
			*z = ZoneTop
			return nil
		case "bottom":
			*z = ZoneBottom
			return nil
		case "center":
			*z = ZoneCenter
			return nil
		default:
			return fmt.Errorf("dock: unknown DropZone %q", s)
		}
	}
	var n uint8
	if err := json.Unmarshal(data, &n); err == nil {
		cand := DropZone(n)
		if !cand.valid() {
			return fmt.Errorf("dock: invalid DropZone %d", n)
		}
		*z = cand
		return nil
	}
	return fmt.Errorf("dock: invalid DropZone JSON %s", string(data))
}

type layoutJSON Layout

// MarshalJSON serializes the Layout to JSON.
func (l Layout) MarshalJSON() ([]byte, error) {
	return json.Marshal(layoutJSON(l))
}

// UnmarshalJSON decodes a Layout from JSON without mutating raw fields beyond initialization.
func (l *Layout) UnmarshalJSON(data []byte) error {
	var raw layoutJSON
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*l = Layout(raw)
	if l.Panes == nil {
		l.Panes = make(map[string]PaneMeta)
	}
	return nil
}

// EncodeLayout normalizes l and encodes it as canonical JSON bytes.
func EncodeLayout(l Layout) ([]byte, error) {
	norm := l.Normalize()
	return json.Marshal(norm)
}

// DecodeLayout decodes a JSON layout payload, validates its invariants, and returns a normalized Layout.
func DecodeLayout(data []byte) (Layout, error) {
	var l Layout
	if err := json.Unmarshal(data, &l); err != nil {
		return Layout{}, fmt.Errorf("dock: invalid layout JSON: %w", err)
	}
	if err := l.Validate(); err != nil {
		return Layout{}, err
	}
	return l.Normalize(), nil
}
