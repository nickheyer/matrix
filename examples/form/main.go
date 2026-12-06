package main

import (
	"fmt"
	"net/mail"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/devtools"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui"
)

var roleOptions = []ui.SelectOption{
	{Value: "engineer", Label: "Staff Engineer"},
	{Value: "designer", Label: "Design Technologist"},
	{Value: "sre", Label: "Site Reliability Engineer"},
}

func roleLabel(val string) string {
	for _, opt := range roleOptions {
		if opt.Value == val {
			return opt.Label
		}
	}
	return val
}

// validateName requires at least 2 letters and rejects purely numeric or symbol-only inputs.
func validateName(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "Name is required"
	}
	letters := 0
	for _, r := range trimmed {
		if unicode.IsLetter(r) {
			letters++
			continue
		}
		if r == ' ' || r == '-' || r == '\'' || r == '.' {
			continue
		}
		return "Use letters, spaces, hyphens, or apostrophes"
	}
	if letters < 2 {
		return "Enter at least 2 letters"
	}
	return ""
}

// validateEmail performs strict structural validation (RFC 5322 parse + domain/TLD checks).
func validateEmail(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "Email is required"
	}
	if strings.ContainsAny(trimmed, " \t\r\n") {
		return "Email cannot contain spaces"
	}
	addr, err := mail.ParseAddress(trimmed)
	if err != nil || addr.Address != trimmed {
		return "Enter a valid email (e.g. ada@matrix.dev)"
	}
	at := strings.LastIndexByte(trimmed, '@')
	if at <= 0 || at >= len(trimmed)-1 {
		return "Missing local part or domain"
	}
	local := trimmed[:at]
	domain := trimmed[at+1:]
	if strings.HasPrefix(local, ".") || strings.HasSuffix(local, ".") || strings.Contains(local, "..") {
		return "Invalid email local part"
	}
	if !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") || strings.Contains(domain, "..") {
		return "Domain must include a valid TLD"
	}
	labels := strings.Split(domain, ".")
	for _, lbl := range labels {
		if len(lbl) == 0 || strings.HasPrefix(lbl, "-") || strings.HasSuffix(lbl, "-") {
			return "Invalid domain label"
		}
	}
	tld := labels[len(labels)-1]
	if len(tld) < 2 {
		return "TLD must be at least 2 letters"
	}
	for _, r := range tld {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')) {
			return "TLD must contain only letters"
		}
	}
	return ""
}

func main() {
	if err := matrix.RunWith(App,
		matrix.WithTitle("Matrix Interactive Form"),
		matrix.WithTheme(&style.TokyoNight),
		devtools.Option(),
	); err != nil {
		fmt.Fprintf(os.Stderr, "matrix error: %v\n", err)
		os.Exit(1)
	}
}

// App renders a multi-field interactive form with strict debounced validation,
// focus ring, mouse-scrollable Select, tight DOM-style Checkbox/Toggle hit targets,
// and word-wrapped confirmation modal.
func App(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	app := matrix.UseApp(c)

	name, setName := matrix.UseState(c, "")
	email, setEmail := matrix.UseState(c, "")
	role, setRole := matrix.UseState(c, "engineer")
	telemetry, setTelemetry := matrix.UseState(c, true)
	alerts, setAlerts := matrix.UseState(c, false)
	submitted, setSubmitted := matrix.UseState(c, false)

	// Debounce email validation by 250ms so error messages don't flash mid-keystroke.
	debouncedEmail := matrix.UseDebounce(c, email, 250*time.Millisecond)

	nameErr := validateName(name)
	emailErr := validateEmail(debouncedEmail)
	emailPending := email != debouncedEmail
	canSubmit := nameErr == "" && emailErr == "" && !emailPending

	resetForm := func() {
		setName("")
		setEmail("")
		setRole("engineer")
		setTelemetry(true)
		setAlerts(false)
		setSubmitted(false)
	}

	submitForm := func() {
		if canSubmit {
			setSubmitted(true)
		}
	}

	reg := keymap.MustNewStrict(
		keymap.Binding{
			ID:         "submit",
			Keys:       keymap.KeysSave(),
			Category:   "Form",
			Title:      "Submit Form",
			ShortLabel: "Submit",
			Priority:   30,
			Run:        submitForm,
		},
		keymap.Binding{
			ID:         "reset",
			Keys:       keymap.KeysRefresh(),
			Category:   "Form",
			Title:      "Reset Fields",
			ShortLabel: "Reset",
			Priority:   20,
			Run:        resetForm,
		},
		keymap.Binding{
			ID:         "quit",
			Keys:       keymap.KeysQuitCtrl(),
			Category:   "App",
			Title:      "Quit",
			ShortLabel: "Quit",
			Priority:   10,
			Run:        app.Quit,
		},
	)
	km := keymap.UseKeymap(c, reg)

	emailBadge := ui.Badge(ui.BadgeProps{Label: "✓ Valid", Variant: ui.VariantSuccess})
	if emailPending {
		emailBadge = ui.Badge(ui.BadgeProps{Label: "Validating…", Variant: ui.VariantInfo})
	} else if emailErr != "" {
		emailBadge = ui.Badge(ui.BadgeProps{Label: emailErr, Variant: ui.VariantDanger})
	}

	nameBadge := ui.Badge(ui.BadgeProps{Label: "✓ Valid", Variant: ui.VariantSuccess})
	if nameErr != "" {
		nameBadge = ui.Badge(ui.BadgeProps{Label: nameErr, Variant: ui.VariantWarning})
	}

	return matrix.Col(
		matrix.HostProps{
			Style: style.Style{
				Width:          style.Pct(100),
				Height:         style.Pct(100),
				BG:             th.Canvas,
				JustifyContent: style.JustifySpaceBetween,
			},
		},
		matrix.Box(
			matrix.HostProps{
				Style: style.Style{
					FlexGrow:       1,
					JustifyContent: style.JustifyCenter,
					AlignItems:     style.AlignCenter,
					Padding:        style.Pad(1),
				},
			},
			ui.Panel(
				ui.PanelProps{
					Title:       "Workspace Provisioning Form",
					HeaderRight: matrix.Text("Tab / Shift+Tab", style.Style{FG: th.TextMuted, TextWrap: style.WrapNone}),
					Focused:     true,
					Style:       style.Style{Width: style.Cells(64), Padding: style.PadXY(2, 1), Gap: 1},
				},
				matrix.Col(
					matrix.HostProps{Style: style.Style{Gap: 0}},
					matrix.Row(
						matrix.HostProps{Style: style.Style{JustifyContent: style.JustifySpaceBetween}},
						matrix.Text("Full Name", style.Style{FG: th.TextSecondary, Attrs: style.AttrBold, TextWrap: style.WrapNone}),
						nameBadge,
					),
					ui.TextInput(ui.TextInputProps{
						Value:       name,
						Placeholder: "Ada Lovelace",
						FocusID:     "field-name",
						TestID:      "field-name",
						AutoFocus:   true,
						OnChange:    setName,
					}),
				),
				matrix.Col(
					matrix.HostProps{Style: style.Style{Gap: 0}},
					matrix.Row(
						matrix.HostProps{Style: style.Style{JustifyContent: style.JustifySpaceBetween}},
						matrix.Text("Work Email (250ms debounced)", style.Style{FG: th.TextSecondary, Attrs: style.AttrBold, TextWrap: style.WrapNone}),
						emailBadge,
					),
					ui.TextInput(ui.TextInputProps{
						Value:       email,
						Placeholder: "ada@matrix.dev",
						FocusID:     "field-email",
						TestID:      "field-email",
						OnChange:    setEmail,
					}),
				),
				matrix.Col(
					matrix.HostProps{Style: style.Style{Gap: 0}},
					matrix.Text("Role", style.Style{FG: th.TextSecondary, Attrs: style.AttrBold, TextWrap: style.WrapNone}),
					ui.Select(ui.SelectProps{
						Value:    role,
						FocusID:  "field-role",
						TestID:   "field-role",
						Options:  roleOptions,
						OnChange: setRole,
					}),
				),
				ui.Checkbox(ui.CheckboxProps{
					Label:    "Enable anonymous performance telemetry",
					Checked:  telemetry,
					FocusID:  "field-telemetry",
					TestID:   "field-telemetry",
					OnChange: setTelemetry,
				}),
				ui.Toggle(ui.ToggleProps{
					Label:    "Pager alerts on P99 > 16ms",
					Value:    alerts,
					FocusID:  "field-alerts",
					TestID:   "field-alerts",
					OnChange: setAlerts,
				}),
				ui.Divider(""),
				matrix.Row(
					matrix.HostProps{Style: style.Style{JustifyContent: style.JustifyEnd, Gap: 1}},
					ui.Button(ui.ButtonProps{
						Label:   "Reset",
						TestID:  "reset-btn",
						Variant: ui.VariantGhost,
						OnClick: resetForm,
					}),
					ui.Button(ui.ButtonProps{
						Label:    "Create Workspace",
						TestID:   "submit-btn",
						Variant:  ui.VariantPrimary,
						Disabled: !canSubmit,
						OnClick:  submitForm,
					}),
				),
			),
		),
		ui.StatusBar(ui.StatusBarProps{
			Left: []matrix.Node{
				ui.Badge(ui.BadgeProps{
					Label: func() string {
						if canSubmit {
							return "READY"
						}
						return "INCOMPLETE"
					}(),
					Variant: func() ui.Variant {
						if canSubmit {
							return ui.VariantSuccess
						}
						return ui.VariantWarning
					}(),
				}),
			},
			Hints: append([]ui.KeyHint{{Key: "Tab", Label: "Next Field"}}, km.Hints(3)...),
		}),
		ui.Modal(
			ui.ModalProps{
				Open:    submitted,
				Title:   "Workspace Provisioned",
				Width:   style.Cells(56),
				OnClose: func() { setSubmitted(false) },
				Footer: ui.Button(ui.ButtonProps{
					Label:   "Done",
					TestID:  "modal-done",
					Variant: ui.VariantPrimary,
					OnClick: func() { setSubmitted(false) },
				}),
			},
			matrix.Text(fmt.Sprintf("Owner: %s <%s>", strings.TrimSpace(name), strings.TrimSpace(email)), style.Style{FG: th.TextPrimary, Attrs: style.AttrBold}),
			matrix.Text(fmt.Sprintf("Role: %s • Telemetry: %v • Alerts: %v", roleLabel(role), telemetry, alerts), style.Style{FG: th.TextSecondary}),
		),
	)
}
