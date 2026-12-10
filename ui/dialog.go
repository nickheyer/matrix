package ui

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
)

// ConfirmDialogProps configures a standard confirmation dialog built on [Modal].
type ConfirmDialogProps struct {
	Open         bool
	Title        string
	Message      string
	ConfirmLabel string // defaults to "Confirm"
	CancelLabel  string // defaults to "Cancel"
	Variant      Variant
	Width        style.Dimension // defaults to 52 cells
	TestID       string
	OnConfirm    func()
	OnClose      func()
}

// ConfirmDialog renders a themed yes/no confirmation modal.
func ConfirmDialog(props ConfirmDialogProps) matrix.Node {
	if !props.Open {
		return nil
	}
	return matrix.FC(confirmDialogComponent, props)
}

func confirmDialogComponent(c *matrix.Ctx, p ConfirmDialogProps) matrix.Node {
	th := matrix.UseTheme(c)
	confirmLabel := p.ConfirmLabel
	if confirmLabel == "" {
		confirmLabel = "Confirm"
	}
	cancelLabel := p.CancelLabel
	if cancelLabel == "" {
		cancelLabel = "Cancel"
	}
	variant := p.Variant
	if variant == VariantDefault {
		variant = VariantPrimary
	}
	width := p.Width
	if width.IsAuto() {
		width = style.Cells(52)
	}
	return Modal(ModalProps{
		Open:    true,
		Title:   p.Title,
		Width:   width,
		OnClose: p.OnClose,
		TestID:  p.TestID,
		Footer: matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 2, JustifyContent: style.JustifyEnd}},
			Button(ButtonProps{Label: cancelLabel, Variant: VariantGhost, TestID: subTestID(p.TestID, "cancel"), OnClick: p.OnClose}),
			Button(ButtonProps{Label: confirmLabel, Variant: variant, TestID: subTestID(p.TestID, "ok"), OnClick: p.OnConfirm}),
		),
	},
		matrix.Text(p.Message, style.Style{FG: th.TextPrimary}),
	)
}

// PromptDialogProps configures a single-line text input prompt dialog built on [Modal].
type PromptDialogProps struct {
	Open         bool
	Title        string
	InitialValue string
	Placeholder  string
	ConfirmLabel string // defaults to "OK"
	CancelLabel  string // defaults to "Cancel"
	Width        style.Dimension
	TestID       string
	OnSubmit     func(value string)
	OnClose      func()
}

// PromptDialog renders a modal with an auto-focused [TextInput] initialized from InitialValue
// each time the dialog opens.
func PromptDialog(props PromptDialogProps) matrix.Node {
	if !props.Open {
		return nil
	}
	return matrix.FC(promptDialogComponent, props)
}

func promptDialogComponent(c *matrix.Ctx, p PromptDialogProps) matrix.Node {
	value, setValue := matrix.UseState(c, p.InitialValue)
	matrix.UseEffect(c, func() matrix.Cleanup {
		setValue(p.InitialValue)
		return nil
	}, p.InitialValue)

	confirmLabel := p.ConfirmLabel
	if confirmLabel == "" {
		confirmLabel = "OK"
	}
	cancelLabel := p.CancelLabel
	if cancelLabel == "" {
		cancelLabel = "Cancel"
	}
	width := p.Width
	if width.IsAuto() {
		width = style.Cells(50)
	}
	submit := func() {
		if p.OnSubmit != nil {
			p.OnSubmit(value)
		}
	}
	return Modal(ModalProps{
		Open:    true,
		Title:   p.Title,
		Width:   width,
		OnClose: p.OnClose,
		TestID:  p.TestID,
		Footer: matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 2, JustifyContent: style.JustifyEnd}},
			Button(ButtonProps{Label: cancelLabel, Variant: VariantGhost, TestID: subTestID(p.TestID, "cancel"), OnClick: p.OnClose}),
			Button(ButtonProps{Label: confirmLabel, Variant: VariantPrimary, TestID: subTestID(p.TestID, "ok"), OnClick: submit}),
		),
	},
		TextInput(TextInputProps{
			Value:       value,
			Placeholder: p.Placeholder,
			AutoFocus:   true,
			FocusID:     subTestID(p.TestID, "input"),
			TestID:      subTestID(p.TestID, "input"),
			OnChange:    setValue,
			OnSubmit: func(v string) {
				if p.OnSubmit != nil {
					p.OnSubmit(v)
				}
			},
		}),
	)
}

// FileDialogProps configures a file-picker modal combining [FileBrowser] with a path input.
type FileDialogProps struct {
	Open         bool
	Title        string
	RootDir      string
	Extensions   []string
	ConfirmLabel string // defaults to "Open"
	Placeholder  string // defaults to "or type, paste or drop a path"
	Width        style.Dimension
	Height       style.Dimension
	TestID       string
	OnSelect     func(path string)
	OnClose      func()
}

// FileDialog renders a modal file picker with a virtualized [FileBrowser] and a manual path
// entry field supporting "~" home expansion.
func FileDialog(props FileDialogProps) matrix.Node {
	if !props.Open {
		return nil
	}
	return matrix.FC(fileDialogComponent, props)
}

func fileDialogComponent(c *matrix.Ctx, p FileDialogProps) matrix.Node {
	path, setPath := matrix.UseState(c, "")
	picked, setPicked := matrix.UseState(c, "")
	cwd := matrix.UseMemo(c, func() string {
		if p.RootDir != "" {
			return p.RootDir
		}
		dir, err := os.Getwd()
		if err != nil {
			return "."
		}
		return dir
	}, p.RootDir)

	title := p.Title
	if title == "" {
		title = "Open file"
	}
	confirmLabel := p.ConfirmLabel
	if confirmLabel == "" {
		confirmLabel = "Open"
	}
	placeholder := p.Placeholder
	if placeholder == "" {
		placeholder = "or type, paste or drop a path"
	}
	width := p.Width
	if width.IsAuto() {
		width = style.Pct(80)
	}
	height := p.Height
	if height.IsAuto() {
		height = style.Pct(90)
	}

	submit := func() {
		target := strings.TrimSpace(path)
		if target == "" {
			target = picked
		}
		if target == "" {
			return
		}
		setPath("")
		if p.OnSelect != nil {
			p.OnSelect(expandDialogHome(target))
		}
	}

	return Modal(ModalProps{
		Open:    true,
		Title:   title,
		Width:   width,
		Height:  height,
		OnClose: p.OnClose,
		TestID:  p.TestID,
	},
		FileBrowser(FileBrowserProps{
			RootDir:    cwd,
			Extensions: p.Extensions,
			AutoFocus:  true,
			FocusID:    subTestID(p.TestID, "files"),
			TestID:     subTestID(p.TestID, "files"),
			Style:      style.Style{FlexGrow: 1, MinHeight: 4},
			OnSelect: func(e FileEntry) {
				if e.IsDir {
					setPicked("")
					return
				}
				setPicked(e.Path)
			},
			OnOpen: func(e FileEntry) {
				if !e.IsDir && p.OnSelect != nil {
					p.OnSelect(e.Path)
				}
			},
		}),
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 1, AlignItems: style.AlignCenter, NoShrink: true}},
			TextInput(TextInputProps{
				Value:       path,
				Placeholder: placeholder,
				FocusID:     subTestID(p.TestID, "path"),
				TestID:      subTestID(p.TestID, "path"),
				Style:       style.Style{FlexGrow: 1},
				OnChange:    setPath,
				OnSubmit:    func(string) { submit() },
			}),
			Button(ButtonProps{
				Label:   confirmLabel,
				Variant: VariantPrimary,
				TestID:  subTestID(p.TestID, "ok"),
				Style:   style.Style{AlignSelf: style.AlignCenter, HasAlignSelf: true},
				OnClick: submit,
			}),
		),
	)
}

func expandDialogHome(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return filepath.Join(home, path[1:])
		}
	}
	return path
}
