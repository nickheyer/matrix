package ui

// Variant selects semantic visual styling for buttons, badges, and alerts.
type Variant uint8

// Variant constants select semantic visual emphasis for buttons and badges.
const (
	VariantDefault Variant = iota
	VariantPrimary
	VariantSecondary
	VariantGhost
	VariantSuccess
	VariantWarning
	VariantDanger
	VariantInfo
)

// subTestID names a part of a widget for tests: "<base>-<part>", where base is the TestID the
// widget was given - so the scrollbar of the table "users" is "users-table-scrollbar" and can
// be told from that of the table next to it. A widget without a TestID has nothing to scope
// its parts with; they go by the bare part name.
func subTestID(base, part string) string {
	if base == "" {
		return part
	}
	return base + "-" + part
}
