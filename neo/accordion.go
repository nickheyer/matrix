package neo

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
)

// AccordionItem defines one entry in a convenience [Accordion].
type AccordionItem struct {
	ID          string
	Label       string
	Description string
	Disabled    bool
	Content     matrix.Node
}

// AccordionProps configures a single-open [Accordion] built atop [CollapseGroup].
type AccordionProps struct {
	Items []AccordionItem
	// OpenID is the item open when the accordion mounts ("" for none). Changing it later
	// opens that item instead. Clicks open and close items too and are reported through
	// OnChange; a parent that feeds OnChange back into OpenID keeps the two in step.
	OpenID string
	// Elevation of the accordion container (default 0: a flat outlined panel, as the
	// reference NeoAccordion).
	Elevation int
	// Divider draws a hairline between each item's trigger and its content.
	Divider  bool
	Glass    bool
	Rounded  Radius
	TestID   string
	OnChange func(string)
}

// Accordion renders a mutually exclusive collapsible stack from Items inside one
// outlined panel, items separated by hairlines (reference NeoAccordion, segmented).
func Accordion(props AccordionProps) matrix.Node {
	return matrix.FC(accordionComponent, props)
}

func accordionComponent(c *matrix.Ctx, props AccordionProps) matrix.Node {
	// The open item is the accordion's own state: taken from OpenID at mount and whenever
	// OpenID changes, and set by clicks. The group shows exactly that item.
	openID, setOpenID := matrix.UseState(c, props.OpenID)
	prevProp := matrix.UseRef(c, props.OpenID)
	if props.OpenID != prevProp.Current {
		prevProp.Current = props.OpenID
		openID = props.OpenID
		setOpenID(props.OpenID)
	}
	openIDs := []string{} // not nil: none open is a value the group shows, too
	if openID != "" {
		openIDs = []string{openID}
	}
	children := make([]matrix.Node, 0, len(props.Items))
	for _, item := range props.Items {
		it := item
		children = append(children, Collapse(CollapseProps{
			ID:          it.ID,
			Label:       it.Label,
			Description: it.Description,
			Disabled:    it.Disabled,
			Divider:     props.Divider,
			Glass:       props.Glass,
			Borderless:  true,
			TestID:      testIDWithSuffix(props.TestID, it.ID),
		}, it.Content).(*matrix.Element).WithKey("acc-"+it.ID))
	}
	group := CollapseGroup(CollapseGroupProps{
		Accordion: true,
		OpenIDs:   openIDs,
		segmented: true,
		OnChange: func(ids []string) {
			next := ""
			if len(ids) > 0 {
				next = ids[0]
			}
			setOpenID(next)
			if props.OnChange != nil {
				props.OnChange(next)
			}
		},
	}, children...)
	// Reference padding 0.5rem 1.25rem: the frame row covers the block padding and two
	// columns (plus the half-cell box inset) the inline padding.
	return Surface(
		SurfaceProps{
			Elevation:     props.Elevation,
			Glass:         props.Glass,
			Rounded:       props.Rounded,
			Width:         style.Pct(100),
			Padding:       style.PadXY(2, 0),
			FlexDirection: style.Column,
			NoShrink:      true,
			TestID:        props.TestID,
		},
		group,
	)
}
