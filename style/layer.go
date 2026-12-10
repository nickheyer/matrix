package style

// Layer defines centralized Z-index stacking tiers for overlays, floating windows,
// notifications, and tooltips so independent packages never collide.
const (
	LayerBase        = 0
	LayerFloat       = 100
	LayerDropdown    = 300
	LayerDrawer      = 400
	LayerModal       = 500
	LayerPopover     = 600
	LayerCommand     = 700
	LayerContextMenu = 750
	LayerDrag        = 800
	LayerToast       = 850
	LayerTooltip     = 900
	LayerDevTools    = 950
)
