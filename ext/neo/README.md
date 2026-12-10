# matrix-neo

`github.com/nickheyer/matrix/ext/neo` (`package neo`) is an opinionated **morphonic** (neumorphic / soft-relief) UI style system and component library for [Matrix](https://github.com/nickheyer/matrix), derived faithfully from Neo's OKLCH color system, four-corner directional lighting, and tactile component primitives.

## Features

- **Exact OKLCH Color Math (`oklch.go`, `tokens.go`, `theme.go`):**
  - Full `OKLCH <-> OKLab <-> Linear sRGB <-> sRGB` conversions with per-channel sRGB clipping of out-of-gamut colors, matching what browsers render for the same tokens (`ToStyleColor()`), relative lightness/chroma/hue transforms (`WithLightness`, `DeltaL`, `WithAlpha`), and premultiplied sRGB color mixing (`MixSRGB`).
  - Seeded with Neo's exact light/dark OKLCH tokens (`WhiteSoft`, `Grey`, `GreyDark`, `Blue`, `Purple`, `Red`, `Orange`, `Green`) and symmetric shadow contrast deltas (`DefaultShadowIntensity = 0.06`).
  - `Palette.ToMatrixTheme()` bridges Neo tokens into `matrix.ThemeContext`.

- **Analytic SDF Multi-Backend Morphonic Surface Engine (`morph_sdf.go`, `morph_widgets.go`, `elevation.go`, `surface.go`):**
  - Four-corner `LightSource` (`SourceTopLeft`, `SourceTopRight`, `SourceBottomRight`, `SourceBottomLeft`) dynamically rotates lit vs. shaded bevels, inner carved walls, and Gaussian dual shadows.
  - **Unified Pixel & Curved Text Rendering (`RenderAuto`, `RenderPixels`, `RenderText`):**
    - **Native Kitty / DEC Sixel Pixel Shader (`RenderAuto`, `RenderPixels`):** Rasterizes true anti-aliased rounded corners and closed-form Gaussian (`erfc`) dual outer & inner shadows across 4 non-overlapping perimeter strips (strictly outside child text rects so terminal text stays 100% sharp; on Kitty the strips are straight-alpha, so shadow margins and rounded corners blend over whatever lies beneath, and each unique strip is uploaded to the terminal once and afterwards only re-placed) plus pixel-sculpted Switches, Checkboxes, Radios, Sliders, Progress troughs, Dividers, Pills, and 3x3 LoadingMatrix cubes.
    - **Hybrid Curved Text Fallback (`RenderText`):** Clean, VS Code `xterm.js`-safe fallback matching Kitty's exact spatial footprints with zero fake blur, outer BG shadow smudges, floating inner BG moats, or Legacy Computing sextants (`U+1FB00..U+1FBFF`): `Solid` buttons and `Filled` pills render as solid `50%..50%` half-block fills (`▗▄▖` / `▐█▌` / `▝▀▘`); `Tinted`/colored and neutral surfaces (`Raised`, `Pressed`, `Flat`, `Glass`, `Input`, `Card`, `Toast`, 3-row `Pill`) render as crisp curved `╭─╮│╰─╯` outlines on canvas BG; corner `Badge` counters notch cleanly into 3-row borders (`╭─── 3╮`); and inline 1-row tabs/segments use ``/`` caps.
  - Supports elevations `-5..+5` (`Raised`, `Inset`, `Flat`), `Pressed` (raised outer collar + carved inner well), `Convex` (inner-only pillow bevel; a cell luminance ramp in text mode), `Glass` (translucent veil + soft all-round shadow + lit-edge hairline), `Filled`, `Opaque`, `Tinted`, `Borderless`, and pulsing `Skeleton` modes. Outer and inner shadows follow the reference per-level table (offset, blur, color), scaled so 1rem is one cell height and compressed to fit the cells a surface owns.

- **Theme Provider & Live Controls (`provider.go`):**
  - `ThemeProvider` supplies `neo.ThemeContext` and `matrix.ThemeContext` on an explicit opaque canvas background (`WhiteSoft` / `Grey`) so translucent compositing stays accurate in both Light and Dark modes.
  - `UseTheme`, `ThemeSelector`, `SourceSelector`, `TransitionSelector`, `RenderModeSelector`, `ThemePicker`, and `ThemeSelectors`.
  - Background/text overrides (`ThemeHandle.SetBackground`, `SetText`, `ResetOverrides`, and the `ThemePicker` presets) are kept per mode: a preset picked in dark mode stays with dark mode.

- **Complete Morphonic Component Suite:**
  - **Buttons (`buttons.go`):** `Button` (`Text`, `Flat`, `Raised`, `Filled`, `Solid`, `Toggle`, `Loading`, `Skeleton`, `Coalesce`, `Pulse`), `ButtonGroup`, `CloseButton`, `ArrowButton`, `SwitchButton`, `CheckboxButton`, `RadioButton`.
  - **Cards & Badges (`cards.go`):** `Card`, `Divider` (flat hairline by default, recessed groove at negative elevations), `Pill`, `Badge` (8 anchor placements; `Rounded` shapes the pixel orb's corners).
  - **Inputs & Forms (`inputs.go`, `form.go`):** `Input`, `PasswordInput`, `PinInput`, `NumberStep`, `Switch` (`Tinted`, carved `Elevation`), `Checkbox` (with indeterminate), `Radio` / `RadioGroup`, `Range` (draggable slider; step `Ticks`, carved `Elevation`), `Select` (Portal dropdown), `Form`, and `FieldSet`.
  - **Navigation & Workflows (`nav.go`, `collapse.go`, `stepper.go`):** `Tabs` / `TabPanel`, `Collapse` / `CollapseGroup` / `Accordion`, `Stepper`.
  - **Feedback, Text & Overlays (`progress.go`, `loading.go`, `text.go`, `floating.go`, `icons.go`):** `Progress` / `ProgressBar` (carved or raised `Elevation`; `Track: false` for the bars alone), `LoadingMatrix` (3x3 wave loader), `SkeletonText` / `SkeletonContainer`, `Typewriter`, `Mark`, `Ellipsis`, `Dialog` / `DialogConfirm`, `Drawer`, `NotificationProvider` / `UseNotifications` / `NotificationStack`, `Tooltip`, and `Menu`.

## Examples

- [examples/neo](../../examples/neo) — Morphonic UI showcase: light/dark OKLCH themes, 4-corner directional lighting, raised/inset/convex/glass surfaces, forms, stepper, dialogs, and notifications (`cd examples && go run ./neo`).
- [examples/neodos](../../examples/neodos) — NEO-DOS digital rain with a glass operator deck (`cd examples && go run ./neodos`).

## Verification

```bash
cd ext/neo
go vet ./...
go build ./...
go test -race -count=1 -cover ./...
```
