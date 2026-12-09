package neo

import (
	"maps"
	"sync"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
)

// FieldState holds the live registration, value, dirty/touched flags, and validation
// status for a single input participating in a [Form].
type FieldState struct {
	ID       string
	Name     string
	Value    any
	Initial  any
	Touched  bool
	Dirty    bool
	Valid    bool
	Error    string
	Message  string
	Validate func() bool
	Reset    func()
}

// FormSnapshot captures an immutable point-in-time summary of a [Form]'s fields.
type FormSnapshot struct {
	Values  map[string]any
	Errors  map[string]string
	Dirty   bool
	Touched bool
	Valid   bool
}

// FormHandle coordinates field registration, validation, submission, and resets
// for an enclosing [Form] component.
type FormHandle struct {
	ID     string
	mu     sync.Mutex
	fields map[string]FieldState
	bump   func()

	// The callbacks are replaced by every render of the Form, while Submit and Reset may run
	// on any goroutine: like fields, they are read and written under mu.
	onSubmit  func(FormSnapshot)
	onInvalid func(FormSnapshot)
	onReset   func()
}

// setCallbacks installs the Form's current OnSubmit, OnInvalid and OnReset.
func (f *FormHandle) setCallbacks(onSubmit, onInvalid func(FormSnapshot), onReset func()) {
	f.mu.Lock()
	f.onSubmit, f.onInvalid, f.onReset = onSubmit, onInvalid, onReset
	f.mu.Unlock()
}

func newFormHandle(id string, bump func()) *FormHandle {
	return &FormHandle{
		ID:     id,
		fields: make(map[string]FieldState),
		bump:   bump,
	}
}

// Register adds or updates a field entry in the form registry.
func (f *FormHandle) Register(st FieldState) {
	if f == nil || st.ID == "" {
		return
	}
	f.mu.Lock()
	f.fields[st.ID] = st
	f.mu.Unlock()
}

// Unregister removes a field entry when an input unmounts.
func (f *FormHandle) Unregister(id string) {
	if f == nil || id == "" {
		return
	}
	f.mu.Lock()
	delete(f.fields, id)
	f.mu.Unlock()
}

// Snapshot returns an immutable [FormSnapshot] across all registered fields.
func (f *FormHandle) Snapshot() FormSnapshot {
	snap := FormSnapshot{
		Values: make(map[string]any),
		Errors: make(map[string]string),
		Valid:  true,
	}
	if f == nil {
		return snap
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	for id, fld := range f.fields {
		key := fld.Name
		if key == "" {
			key = id
		}
		snap.Values[key] = fld.Value
		if fld.Error != "" {
			snap.Errors[key] = fld.Error
		}
		if fld.Dirty {
			snap.Dirty = true
		}
		if fld.Touched {
			snap.Touched = true
		}
		if !fld.Valid {
			snap.Valid = false
		}
	}
	return snap
}

// Validate runs validation callbacks on every registered field and reports overall validity.
func (f *FormHandle) Validate() bool {
	if f == nil {
		return true
	}
	f.mu.Lock()
	validators := make([]func() bool, 0, len(f.fields))
	for _, fld := range f.fields {
		if fld.Validate != nil {
			validators = append(validators, fld.Validate)
		}
	}
	f.mu.Unlock()

	allOK := true
	for _, fn := range validators {
		if !fn() {
			allOK = false
		}
	}
	snap := f.Snapshot()
	if f.bump != nil {
		f.bump()
	}
	return allOK && snap.Valid
}

// Submit validates all registered fields and fires OnSubmit (if valid) or OnInvalid.
func (f *FormHandle) Submit() FormSnapshot {
	if f == nil {
		return FormSnapshot{Valid: true}
	}
	ok := f.Validate()
	snap := f.Snapshot()
	f.mu.Lock()
	onSubmit, onInvalid := f.onSubmit, f.onInvalid
	f.mu.Unlock()
	if ok && snap.Valid {
		if onSubmit != nil {
			onSubmit(snap)
		}
	} else if onInvalid != nil {
		onInvalid(snap)
	}
	return snap
}

// Reset invokes every registered field's reset callback and notifies OnReset.
func (f *FormHandle) Reset() {
	if f == nil {
		return
	}
	f.mu.Lock()
	resets := make([]func(), 0, len(f.fields))
	for _, fld := range f.fields {
		if fld.Reset != nil {
			resets = append(resets, fld.Reset)
		}
	}
	onReset := f.onReset
	f.mu.Unlock()

	for _, fn := range resets {
		fn()
	}
	if onReset != nil {
		onReset()
	}
	if f.bump != nil {
		f.bump()
	}
}

// Fields returns a shallow copy of the current registered fields keyed by ID.
func (f *FormHandle) Fields() map[string]FieldState {
	if f == nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]FieldState, len(f.fields))
	maps.Copy(out, f.fields)
	return out
}

// FormContext carries the active [*FormHandle] to descendant inputs.
var FormContext = matrix.NewContext[*FormHandle]("NeoForm", nil)

// UseForm returns the nearest ancestor [*FormHandle], or nil outside a [Form].
func UseForm(c *matrix.Ctx) *FormHandle {
	return matrix.UseContext(c, FormContext)
}

// FormProps configures a morphonic [Form] container with field registration & validation.
type FormProps struct {
	ID         string
	Legend     string
	Borderless bool
	Elevation  int
	Flat       bool
	Glass      bool
	Tinted     bool
	Rounded    Radius
	Gap        int
	Padding    style.Edges
	Width      style.Dimension
	TestID     string
	Style      style.Style
	OnSubmit   func(FormSnapshot)
	OnInvalid  func(FormSnapshot)
	OnReset    func()
}

type formComponentProps struct {
	props    FormProps
	children []matrix.Node
}

// Form provides a [FormContext] to descendant fields and optionally wraps them in a [FieldSet].
func Form(props FormProps, children ...matrix.Node) matrix.Node {
	return matrix.FC(formComponent, formComponentProps{
		props:    props,
		children: children,
	})
}

func formComponent(c *matrix.Ctx, fp formComponentProps) matrix.Node {
	p := fp.props
	autoID := matrix.UseId(c)
	id := p.ID
	if id == "" {
		id = "neo-form-" + autoID
	}
	_, setRev := matrix.UseStateFunc(c, 0)
	handleRef := matrix.UseRef[*FormHandle](c, nil)
	if handleRef.Current == nil {
		handleRef.Current = newFormHandle(id, func() {
			setRev(func(n int) int { return n + 1 })
		})
	}
	h := handleRef.Current
	h.setCallbacks(p.OnSubmit, p.OnInvalid, p.OnReset)

	body := FieldSet(FieldSetProps{
		Legend:     p.Legend,
		Borderless: p.Borderless || (p.Legend == "" && p.Elevation == 0 && !p.Flat),
		Elevation:  p.Elevation,
		Flat:       p.Flat,
		Glass:      p.Glass,
		Tinted:     p.Tinted,
		Rounded:    p.Rounded,
		Gap:        p.Gap,
		Padding:    p.Padding,
		Width:      p.Width,
		TestID:     p.TestID,
		Style:      p.Style,
	}, fp.children...)

	return matrix.Provider(FormContext, h, body)
}

// FieldSetProps configures a morphonic [FieldSet] group with an optional legend header.
type FieldSetProps struct {
	Legend     string
	Borderless bool
	Elevation  int
	Flat       bool
	Glass      bool
	Tinted     bool
	Rounded    Radius
	Gap        int
	Padding    style.Edges
	Width      style.Dimension
	TestID     string
	Style      style.Style
}

type fieldSetComponentProps struct {
	props    FieldSetProps
	children []matrix.Node
}

// FieldSet renders a morphonic field grouping with an optional legend heading.
func FieldSet(props FieldSetProps, children ...matrix.Node) matrix.Node {
	return matrix.FC(fieldSetComponent, fieldSetComponentProps{
		props:    props,
		children: children,
	})
}

func fieldSetComponent(c *matrix.Ctx, fsp fieldSetComponentProps) matrix.Node {
	th := UseTheme(c)
	p := fsp.props
	// Reference NeoFieldSet: a flat box with a 1px --neo-border-color outline and no shadow.
	elev := p.Elevation
	gap := p.Gap
	if gap == 0 {
		gap = 1
	}
	pad := p.Padding
	if pad == (style.Edges{}) && !p.Borderless {
		pad = style.PadXY(1, 0)
	}

	// Reference NeoFieldSet :hover: the outline takes --neo-border-color-highlight and the legend
	// --neo-text-color-highlight. (Its :focus-within twin has no terminal equivalent: something
	// inside a form always holds focus.)
	hovered, setHovered := matrix.UseState(c, false)
	legendFG := th.Palette.FG // plain <legend>: text colour, normal weight
	if hovered {
		legendFG = th.Palette.FGHighlight
	}

	var nodes []matrix.Node
	if p.Legend != "" {
		nodes = append(nodes, matrix.Text(p.Legend, style.Style{
			FG:       legendFG.ToStyleColor(),
			TextWrap: style.WrapTruncate,
			NoShrink: true,
		}))
	}
	nodes = append(nodes, fsp.children...)

	return Surface(
		SurfaceProps{
			Elevation: elev,
			Hovered:   hovered && !p.Borderless,
			Handlers: matrix.EventHandlers{
				OnMouseEnter: func(_ *matrix.SyntheticMouseEvent) { setHovered(true) },
				OnMouseLeave: func(_ *matrix.SyntheticMouseEvent) { setHovered(false) },
			},
			Borderless:    p.Borderless,
			Glass:         p.Glass,
			Tinted:        p.Tinted,
			Rounded:       p.Rounded,
			Width:         p.Width,
			Padding:       pad,
			Gap:           gap,
			FlexDirection: style.Column,
			NoShrink:      true,
			Style:         p.Style,
			TestID:        p.TestID,
		},
		nodes...,
	)
}
