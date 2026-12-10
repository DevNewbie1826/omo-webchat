# omo-webchat interface contract

## Product shape

omo-webchat is a desktop-first agent chat client inside a workspace shell. The
sidebar organizes workspaces and chat sessions. The main pane is a focused
conversation surface. It must feel like a normal modern chat product, never a
terminal emulator and never a collection of disconnected cards.

## Personality

omo-webchat should feel like a focused, high-agency coding workstation: direct,
precise, dense enough for sustained use, and calm enough that conversation stays
primary. As a local, single-user coding-agent workstation, it should feel
immediate and owned rather than account-oriented or administrative. Its
boldness comes from decisive hierarchy, crisp typography, and clearly bounded
execution, not decoration, oversized chrome, or brand theatrics. It must not
feel like a SaaS dashboard, a terminal emulator, or a generic stack of
interchangeable gray cards.

## Design source

Three references govern this redesign:

- **Golo dark** (`/tmp/refshots/golo0.jpg`, `/tmp/refshots/golo1.jpg`): the
target dark chat material. Layered cool-tinted graphite fills, transparent
assistant prose, a quiet user pill, tonal separation through hairline borders
rather than stacked 1px frames, and a single violet accent reserved for live
agent states.
- **Orbita light** (`/tmp/refshots/orbita_mid.jpg`): the target light theme
and the choreography reference. Light surfaces separate by shadow and a
top-edge highlight instead of fill jumps, and floating layers read as glass
above the canvas.
- **StyleGallery** (link only: https://github.com/changeroa/StyleGallery):
not a visual source. Its scroll-ownership discipline informs the Spatial
structure section below: every scrollable region has exactly one owner and
scroll chaining is deliberate, never incidental. Its motion decision method
is how we decide what may move: a motion earns its place only when it answers
a concrete purpose, uses the shortest duration that still reads, and ships an
authored reduced-motion equivalent. These ideas are restated here in our own
words; no prose or assets are copied.

Earlier calibration against a captured native desktop chat app is
superseded: the palette in this document now comes from the token contract v2
(`.omo/plans/visual-redesign-tokens.md`) and the visual references above.

## Colour reference

Surface, text, and border colours come from the token contract v2
(`.omo/plans/visual-redesign-tokens.md`, binding). Dark is `:root`, light is
`[data-theme="light"]`. All values below are the contract; only text-tier,
status, and border hex values may be adjusted, and only to satisfy the
contrast rules in the theme contract. `--th-bg` and `--th-accent` are pinned.

| Token | Dark | Light | Role |
| --- | --- | --- | --- |
| `--th-bg` | `#17181b` | `#ffffff` | App canvas |
| `--th-surface` | `#1d1e22` | `#f7f7f8` | Sidebar, top bar, tool timeline body, shelf |
| `--th-surface-composer` | `#232429` | `#ffffff` | Composer capsule; light separates by shadow |
| `--th-surface-raised` | `#25262b` | `#ffffff` | Cards, menus solid fallback |
| `--th-surface-user` | `#2a2b31` | `#f1f1f3` | User pill bubble |
| `--th-surface-overlay` | `#25262b` | `#ffffff` | Solid fallback for overlays |
| `--th-glass` | `rgba(38,39,44,0.72)` | `rgba(255,255,255,0.72)` | Floating layers only: popovers, palettes, menus, modal panel |
| `--th-glass-filter` | `blur(20px) saturate(1.5)` | `blur(20px) saturate(1.8)` | With `@supports (backdrop-filter: blur(1px))`; fallback is solid `--th-surface-overlay` |
| `--th-tool-record-surface` | `color-mix(in srgb, var(--th-accent) 2%, var(--th-surface))` | same recipe | Whole tool card's quiet tinted material, collapsed or expanded |
| `--th-border-visible` | `rgba(255,255,255,0.16)` | `rgba(24,24,27,0.16)` | Shared neutral edge with at least 1.3:1 against the pane |
| `--th-tool-record-border` | `var(--th-border-visible)` | same | Neutral 1px tool-card hairline |
| `--th-hover` | `#2c2d33` | `#f1f1f3` | Hover fill |
| `--th-active` | `#34353c` | `#e9e9ec` | Active and selected fill |
| `--th-border-surface`, `--th-border-raised` | `rgba(255,255,255,0.06)` | `rgba(24,24,27,0.07)` | Default hairline |
| `--th-border-user`, `--th-border-overlay` | `rgba(255,255,255,0.10)` | `rgba(24,24,27,0.12)` | Strong hairline |
| `--th-border-strong` | `var(--th-border-overlay)` | same | Strong hairline alias |
| `--th-text` | `#ededf0` | `#18181b` | Primary text |
| `--th-text-dim` | `#c4c4cc` | `#3f3f46` | Secondary text |
| `--th-muted` | `#a1a1aa` | `#5f5f68` | Muted text; 4.5:1 on every fill including hover and active |
| `--th-faint` | `#71717a` | `#8b8b94` | Metadata only; 3.0:1, allowlist enforced by test |
| `--th-disabled-fg`, `--th-disabled-bg` | derived | derived | Disabled text and fill, derived from tested pairs |
| `--th-accent` | `#8b7cf6` | `#6d5bd0` | Agent-alive glyphs, spinners, strokes and focus treatment; running text uses `--th-accent-ink` |
| `--th-accent-hover` | `#9d90f8` | `#5b49c2` | Accent hover |
| `--th-accent-solid` | `#6d5bd0` | `#6d5bd0` | Filled controls: send, primary button, toggles |
| `--th-accent-solid-hover` | `#5b49c2` | `#5b49c2` | Filled control hover |
| `--th-accent-fg` | `#ffffff` | `#ffffff` | Text on `--th-accent-solid`, 4.5:1 |
| `--th-accent-soft` | `color-mix(in srgb, var(--th-accent) 14%, transparent)` | same | Text selection and subtle option wash |
| `--th-accent-select` | `color-mix(in srgb, var(--th-accent) 22%, var(--th-active))` | same | Selected-row wash |
| `--th-accent-bg` | `color-mix(in srgb, var(--th-accent) 12%, transparent)` | same | Running status tint, 4.5:1 with `--th-accent-ink` text over the pane and tool card |
| `--th-accent-ink` | `#9d90f8` | `#5b49c2` | Running status word and count text on `--th-accent-bg` |
| `--th-accent-glow` | `color-mix(in srgb, var(--th-accent) 35%, transparent)` | same | Halo (running node) |
| `--th-send` | `var(--th-accent-solid)` | same | Send/stop slot fill |
| `--th-send-hover` | `var(--th-accent-solid-hover)` | same | Send hover |
| `--th-send-fg` | `#ffffff` | `#ffffff` | Send glyph |
| `--th-ring` | `color-mix(in srgb, var(--th-accent) 55%, transparent)` | same | Focus ring |
| `--th-error`, `--th-error-bg`, `--th-error-fg` | `#f98085`, `rgba(249,128,133,0.12)`, `#0a0a0a` | `#b3252e`, `rgba(179,37,46,0.12)`, `#ffffff` | Failed/blocked text, light tint and text on solid error fills |
| `--th-success`, `--th-success-bg` | `#3fc084`, `rgba(63,192,132,0.12)` | `#146c43`, `rgba(20,108,67,0.12)` | Complete text and matching light tint |
| `--th-warning`, `--th-warning-bg` | `#f5a623`, `rgba(245,166,35,0.12)` | `#8a5200`, `rgba(138,82,0,0.12)` | Warning text and matching light tint |
| `--th-dur-run` | `700ms` | same | One continuous cadence for every running indicator |
| `--th-shadow-surface` | `0 1px 2px rgba(0,0,0,.28), 0 4px 12px rgba(0,0,0,.16)` | `0 1px 2px rgba(24,24,27,.04), 0 4px 12px rgba(24,24,27,.05)` | Persistent chrome |
| `--th-shadow-raised` | `0 2px 6px rgba(0,0,0,.24), 0 10px 28px -8px rgba(0,0,0,.45)` | `0 1px 3px rgba(24,24,27,.06), 0 10px 28px -10px rgba(24,24,27,.14)` | Cards, user bubble |
| `--th-shadow-overlay` | `0 8px 20px rgba(0,0,0,.30), 0 28px 64px -16px rgba(0,0,0,.60)` | `0 8px 20px rgba(24,24,27,.08), 0 28px 64px -16px rgba(24,24,27,.22)` | Floating layers, modals |
| `--th-highlight` | `inset 0 1px 0 rgba(255,255,255,.05)` | `inset 0 1px 0 rgba(255,255,255,.7)` | Top edge light on raised and overlay surfaces |
| `--th-backdrop` | `rgba(10,10,12,.55)` | `rgba(24,24,27,.24)` | Overlay scrim |

Accent usage is narrow and binding: violet identifies running or streaming
agent work (`--th-accent-ink` text on `--th-accent-bg`, `--th-accent`
glyphs/spinners/strokes, DAG halo and comet), focus rings and selection,
and send/primary filled controls. Complete is green, failed or
blocked red, and warning amber. Their text and light tints are semantic
status cues against the cool monochrome base, not extra brand accents.

Text tiers are binding: `--th-text`, `--th-text-dim`, and `--th-muted` meet
4.5:1 on every fill in both themes, hover and active included.
`--th-faint` is metadata-only at 3.0:1 on bg, surface, composer, raised, and
tool fills; the contract test enumerates its allowed selectors and fails any
faint text outside the allowlist. Status hues used as text keep their hue
identity but are lightened or darkened as needed to pass the same matrix.
Contrast wins over reference fidelity everywhere these two disagree; the
deviation is deliberate and tested, not a taste call.

## Tokens

The `--th-*` application tokens are the canonical source; the values live in
the colour reference above and in `frontend/src/styles/tokens.css`, which is
the only file that may declare palette values. Chat and shell styles must not
create a second competing global palette.

| Role | Token |
| --- | --- |
| App canvas | `--th-bg` |
| Sidebar / top bar / shelf | `--th-surface` |
| Whole tool record card | `--th-tool-record-surface`, `--th-tool-record-border` |
| Composer capsule | `--th-surface-composer` |
| Raised card / menu solid fallback | `--th-surface-raised` |
| User bubble | `--th-surface-user` |
| Overlay solid fallback | `--th-surface-overlay` |
| Floating glass fill and filter | `--th-glass`, `--th-glass-filter` |
| Hover / active | `--th-hover`, `--th-active` |
| Default hairline | `--th-border-surface`, `--th-border-raised` |
| Visible neutral boundary | `--th-border-visible`, `--th-tool-record-border` |
| Strong hairline | `--th-border-user`, `--th-border-overlay`, `--th-border-strong` |
| Text tiers | `--th-text`, `--th-text-dim`, `--th-muted`, `--th-faint` |
| Disabled | `--th-disabled-fg`, `--th-disabled-bg` |
| Accent glyphs, spinners, strokes | `--th-accent`, `--th-accent-hover` |
| Accent filled controls | `--th-accent-solid`, `--th-accent-solid-hover`, `--th-accent-fg` |
| Accent selection wash, running word/tint, halo, ring | `--th-accent-soft`, `--th-accent-select`, `--th-accent-ink`, `--th-accent-bg`, `--th-accent-glow`, `--th-ring` |
| Composer send action | `--th-send`, `--th-send-hover`, `--th-send-fg` |
| Status | `--th-error`, `--th-success`, `--th-warning` (+ each `-bg`; `--th-error-fg` only for solid error fills) |
| Elevation shadows | `--th-shadow-surface`, `--th-shadow-raised`, `--th-shadow-overlay` |
| Top-edge highlight | `--th-highlight` |
| Overlay scrim | `--th-backdrop` |
| Radius | `--th-radius-xs`, `--th-radius-sm`, `--th-radius`, `--th-radius-lg`, `--th-radius-xl`, `--th-radius-pill` |
| Type stacks | `--th-font-sans`, `--th-font-mono` |
| Motion | `--th-dur-fast`, `--th-dur`, `--th-dur-slow`, `--th-dur-emph`, `--th-dur-run`, `--th-ease`, `--th-ease-out`, `--th-ease-in-out`, `--th-ease-spring` |

Radius follows a scale, not a single small value: 6, 8, 12, 16, 24, and pill.
The concentric rule binds nested rounded surfaces: an inner radius equals the
outer radius minus the padding between them, with 6px as the floor. A 16px
user bubble padded 12px therefore carries a 4px-plus-floor treatment on inner
attachments, and a 24px modal panel inset by 12px gets 12px inner radii.

## Type scale

`--th-font-size` is the user-controlled base for the type tiers below, except
for compact phone DAG Graph node titles and state words (fixed at 11px). Define
the size, line-height, and tracking values below once in `tokens.css` as
`--th-type-<tier>-size`, `--th-type-<tier>-line`, and
`--th-type-<tier>-tracking`; component styles consume those tokens as a complete
style. The three allowed text weights are `--th-weight-read: 400`,
`--th-weight-emphasize: 510`, and `--th-weight-announce: 590`. Fonts without an
exact intermediate weight use the browser's nearest available face; components
must not substitute ad hoc `500`, `600`, or `700` values.

| Tier | Size relative to `--th-font-size` | Weight | Line-height | Letter-spacing | Job |
| --- | --- | --- | --- | --- | --- |
| Display | `calc(var(--th-font-size) * 1.7143)` | 590 | 1.15 | `-0.025em` | Empty-state or page-level statement; never routine chrome |
| Title | `calc(var(--th-font-size) * 1.2857)` | 590 | 1.25 | `-0.018em` | Modal and content-section titles |
| Input | `calc(var(--th-font-size) * 1.1429)` | 400 | 1.4 | `-0.008em` | Composer text and editable primary input |
| Body | `var(--th-font-size)` | 400 | 1.65 | `-0.005em` | Conversation prose and explanatory copy |
| Secondary | `calc(var(--th-font-size) * 0.9286)` | 400 | 1.45 | `0` | Dense navigation and execution output |
| Label | `calc(var(--th-font-size) * 0.8571)` | 510 | 1.35 | `0.01em` | Control, field, and compact block labels |
| Micro | `calc(var(--th-font-size) * 0.7857)` | 510 | 1.3 | `0.02em` | Status and terse metadata only |

The base is user-owned and never restyled globally: app-config applies the
user's font-size setting inline on `<html>` (default 13px, clamped 10-24),
while the `--th-font-size: 14px` declared in `tokens.css` is only the
pre-hydration fallback. The approved 14px-vs-15px prose comparison resolves
through the tier system, not a base bump: raising the fallback or the app
default would resize every chrome surface at once and fight the user's own
scaling. A 15px user setting must move every type tier, including the DAG List
view and desktop/tablet Graph text, except the fixed 11px compact phone Graph
titles and state words. The scaling evidence scenario pins the tier behavior.

The sans stack is Pretendard Variable, vendored as the dynamic-subset woff2
build with `font-display: swap`. Pretendard carries Korean and Latin in one
family with exact intermediate weights, so the 510 and 590 tiers resolve to
real faces instead of browser-synthesized approximations and Korean text no
longer falls back to an OS-dependent rendering. All user-readable text uses
`--th-font-sans`; the body tier line-height is 1.65. The mono
stack is restricted to code, paths, tool input and output, and identifiers. It
never sets UI labels, counts, badges, buttons, or chrome. No UI label uses
`text-transform: uppercase`; hierarchy comes from weight, size, and colour,
never from case. Component CSS must use a named tier for every text
`font-size`, never a raw `px`, `rem`, or `em` font size, except the compact phone
DAG Graph node titles and state words, fixed at 11px regardless of the user's
font-size setting. This rule makes a change to `--th-font-size` move the type
tiers rather than only inherited body text; the compact Graph is an
at-a-glance overview, and the setting-scaled List is its readable alternative.

At widths up to 480px, the login and selected sidebar and empty-state copy
preserve the user's type scale while applying scoped minimums of 17px for Body
and 15px for Secondary and Label text. The global `--th-font-size` remains
unchanged.

Major surfaces use the scale as follows:

- Chat message prose is Body; markdown headings use Title for `h1` and the
  announce weight at Body size for lower headings.
- A tool-execution block uses Label for its header and Secondary in its expanded
  body; command, argument, and output text use the mono stack.
- A sidebar row is Secondary at read weight; the selected row changes only to
  emphasize weight. Section captions are Label or Micro at emphasize weight
  and at least 4.5:1; counts are Micro.
- The top bar's primary title is Secondary at emphasize weight; path, provider,
  and model metadata are Label.
- Composer input is Input; attachment and queued-state metadata are Label.
- A modal uses Title for its heading, Body for explanatory copy, Label for
  controls and field labels, and Secondary for supporting metadata.

## Spacing scale

The spacing base unit is 4px. Margins, padding, layout gaps, and indentation use
only the following tokens; a 1px optical stroke and explicit structural sizes
such as pane widths or output height caps are not spacing.

| Token | Value | Units |
| --- | --- | --- |
| `--th-space-0` | 0 | 0 |
| `--th-space-0-5` | 2px | 0.5 |
| `--th-space-1` | 4px | 1 |
| `--th-space-2` | 8px | 2 |
| `--th-space-3` | 12px | 3 |
| `--th-space-4` | 16px | 4 |
| `--th-space-5` | 20px | 5 |
| `--th-space-6` | 24px | 6 |
| `--th-space-8` | 32px | 8 |
| `--th-space-9` | 36px | 9 |
| `--th-space-11` | 44px | 11 |
| `--th-space-12` | 48px | 12 |

Desktop sidebar rows are compact: 36px minimum height, 8px inline padding, 8px
between icon and label, and 2px between adjacent rows. On a coarse pointer they
become 44px minimum-height targets without increasing their text tier.
Tool-execution disclosure headers are 48px minimum height with 8px block and
12px inline padding, a 2px gap between their two text lines, and 8px between
adjacent blocks. The 48px is the header height, NOT the timeline indent:
tool cards and plain thinking disclosure rows start exactly `--th-space-6`
(24px) from the prose column's left edge at every width. Expanded tool regions use 12px padding
and a 12px gap between input and output sections; density does not change
between themes.

## State encoding

Status uses a coloured glyph, a coloured localized word at emphasize weight,
and a light tint of that SAME hue behind both: running/active uses
`--th-accent-ink` text and `--th-accent` glyphs/spinners on `--th-accent-bg`,
complete uses `--th-success` on
`--th-success-bg`, failed/blocked `--th-error` on `--th-error-bg`, and
warning `--th-warning` on `--th-warning-bg`. This applies to tool records,
goal and activity chips (todo, subagents, DAG list and header), graph nodes,
sidebar running counts and success/warning notices. Text on its tint meets
4.5:1 in both themes; the glyph and word also convey state without colour.
Pending, connected but idle, and disabled stay neutral and distinguishable by
word and weight. Borders and fulfilled edge strokes remain NEUTRAL: state is
never a coloured border or stroke, with ONE exception — DAG graph node cards.
A completed node card carries a subtle `--th-success` stroke (reduced
opacity) over its green tint, and a failed, cancelled or errored node card a
`--th-error` stroke over its red tint; pending and running node cards keep
their neutral stroke (running is carried by the accent tint, spinner and
halo). No other surface may copy this exception. The coloured
keyboard `:focus-visible` ring (`box-shadow: 0 0 0 3px var(--th-ring)`)
communicates focus, not status.

Selected palette and model rows and the active Thinking level use
`--th-accent-select`; approval options and provider cards use the subtler
`--th-accent-soft` wash. A check, active glyph or selected label distinguishes
the option without colour; selected options differ from their neighbours by
at least 1.3:1 where Q8 measures them. Segmented controls (theme, language,
List/Graph, shelf tabs) use a neutral thumb and track, not a status-coloured
border. Dark thumbs use `--th-active` over their neutral tracks; in light,
shelf tabs use `--th-surface-raised`, settings use `--th-active` over a
`--th-tool-record-border` track, and List/Graph uses `--th-muted` over
`--th-active`. Their active segments differ from the track by at least
1.3:1 in both themes and at 390px.
Section headings in the sidebar, files, settings and activity shelf use
emphasize weight and a text tier with at least 4.5:1, never uppercase.
Secondary actions (Cancel, Next, New folder, Choose files and Save) need a
visible tonal fill or neutral hairline in both themes, including disabled
states. Success toasts use `--th-success` glyph and word on
`--th-success-bg`, warning notices use the amber pair; list rows such as
queue and system stats keep a perceptible neutral separator or tier change.

## Elevation ladder

Elevation is a semantic relationship. Components request one of the levels
below and use its fill, border, shadow, and highlight tokens together; they
never invent a lighter fill or attach an unscoped shadow. Hover, selection,
focus, and status are state treatments on a level, not extra elevation
levels.

| Level and tokens | Job | Technique in both themes |
| --- | --- | --- |
| Canvas / `--th-bg` | Base application and transcript; also an inset output well inside a tool block | No border or shadow |
| Surface / `--th-surface`, `--th-shadow-surface` | Persistent elevated chrome: sidebar, top bar, activity shelf | One luminance step above canvas, `--th-shadow-surface` |
| Tool card / `--th-tool-record-surface`, `--th-tool-record-border` | Every tool record, collapsed and expanded | One tinted fill and neutral 1px hairline enclosing header and optional body at `--th-radius`; an inset Canvas output well stays inside the same card |
| Composer / `--th-surface-composer`, `--th-shadow-surface`, `--th-highlight` | The composer capsule only | Separates from the canvas by its one-step fill, the surface shadow, and the top-edge highlight; the light fill is white, so the shadow, highlight, and a single `--th-border-surface` hairline carry the separation |
| Raised / `--th-surface-raised`, `--th-shadow-raised`, `--th-highlight` | Cards, file panels, and floating controls that sit above the canvas | Solid fill with the raised shadow and top-edge highlight |
| Floating overlay / `--th-surface-overlay` or effective `--th-glass` + `--th-glass-filter`, `--th-border-overlay`, `--th-shadow-overlay`, `--th-highlight` | Popovers, palettes, menus, and modal panels above other content | Prefer the opaque fill where backdrop content could compete with text; glass is permitted only with a measured effective blur that prevents behind-text interference. Solid fallback is mandatory. Radius is `--th-radius-lg` for menus and palettes and `--th-radius-xl` for modal panels |
| User / `--th-surface-user`, `--th-shadow-raised` | The user chat bubble only: an authorship surface one visible step above Raised | The dedicated user fill plus the raised shadow at `--th-radius-lg` corners; borderless (styleContracts pins border-style none), so the bubble separates at a glance without accent decoration |
| Overlay / `--th-surface-overlay`, `--th-shadow-overlay`, `--th-highlight`, `--th-backdrop` | Modal dialogs and blocking drawers that must separate from every pane | Opaque panel with overlay shadow, top-edge highlight, and theme-scoped scrim |

Hover, selection, focus, and status stay state treatments on a level.
`--th-hover` is one luminance step from the surface in each theme's own
direction; `--th-active` steps further, toward the foreground mix in light and
toward white in dark.

Raised and floating surfaces also carry `--th-highlight`, an inset 1px top
edge light: subtle in dark, strong in light. It replaces the old habit of
stacking extra borders to show elevation. Dark is not shadowless: the dark
shadow values above are the contract, resolved per theme.

All chromatic and effect tokens live in both theme scopes (dark on `:root`,
light on `[data-theme="light"]`), both scopes declare exactly the same token
names with their matching `color-scheme`, and switching themes changes values,
never which tokens a component requests. `--th-ring` is a theme-resolved
accent-alpha focus treatment, never a white lift.

## Theme contract

Every palette choice and color-bearing effect is declared in
`frontend/src/styles/tokens.css`. Component styles contain no literal hex,
RGB(A), HSL(A), named palette color, or theme-specific `color-mix()`; they use a
semantic token instead. `transparent` and `currentColor` are allowed because
they introduce no palette choice. Dark and light scopes define exactly the same
color, state, elevation, focus, status, and shadow token names, and each scope
sets its matching `color-scheme`; switching themes changes values, never which
tokens a component requests. Both themes follow the measured reference fills:
dark resolves the layered-graphite direction through the captured dark values,
and the light theme uses the measured white surfaces with foreground-alpha
borders and shadows rather than a warm luminance ladder.

An automated token test parses both theme scopes, asserts that their token
name sets are identical, resolves alpha and `color-mix()` values against the
intended background, and enforces contrast in both themes:

- `--th-text`, `--th-text-dim`, and `--th-muted` hold a minimum WCAG contrast
  ratio of 4.5:1 on every fill they may appear on: `--th-bg`, `--th-surface`,
  `--th-surface-composer`, `--th-surface-raised`, `--th-surface-user`,
  `--th-surface-overlay`, `--th-hover`, `--th-active`, the tool material, and
  every status background. There is no 3:1 large-text exception because the
  same semantic tokens can appear at Label or Micro size.
- `--th-faint` is metadata-only and held to 3.0:1 on the bg, surface,
  composer, raised, and tool fills. The contract test enumerates the allowed
  faint selectors; faint text anywhere outside that allowlist fails the build.
- `--th-accent-fg` holds 4.5:1 on `--th-accent-solid` and
  `--th-accent-solid-hover`.
- `--th-accent-ink`, `--th-success`, `--th-error`, and `--th-warning`
  hold 4.5:1 on their matching status tints over both the pane and the
  tool record card; `--th-accent` remains the running glyph/spinner/stroke,
  not the status word on its 12% tint.
- `--th-error`, `--th-success`, and `--th-warning` used as text hold 4.5:1 on
  their own status backgrounds and on every elevation fill on which the status
  may appear; `--th-error-fg` holds 4.5:1 on solid `--th-error` fills,
  including Stop.
- `--th-send-fg` holds 4.5:1 on `--th-send` and `--th-send-hover`. An earlier
  icon-only 3:1 exception for the send glyph is retired: the slot fill is now
  `--th-accent-solid`, so the pair is held to the full text requirement.
- The neutral `--th-tool-record-border` hairline contrasts at least 1.3:1
  against the pane in both themes, without borrowing a status hue.

Opacity on a parent is not an acceptable way to create secondary or disabled
text, because it makes the effective contrast depend on whatever is behind it.
Choose a tested foreground/background token pair instead.

## Geometry

- Sidebar: fixed shell width from `--th-sidebar-w` (264px at the default
  scale; validate that rows, badges, and pagination fit without clipping at
  this width). The shell follows the fixed-sidenav-shell pattern: the sidebar
  column stays stable while the pane work area scrolls independently, and the
  work area is a shrinkable `minmax(0, 1fr)`-style track beside the fixed
  sidebar column so panes never inherit horizontal overflow. The expanded column is Surface (`--th-surface` plus `--th-shadow-surface`) and does not draw a structural line against the work area. The expanded
  sidebar has no separate navigation
  rail: collapse lives inside the sidebar toolbar (`.th-sidebar-nav`) as one
  of its trailing actions, so the expanded shell allocates zero width outside
  the content column. The collapsed state keeps a 44px rail
  (`--th-space-11`) whose only job is the reopen toggle; the toggle never
  overlaps pane titles in either state. Mobile retains its dismissible
  overlay drawer without the rail. The shared `--th-space-11` token is the
  coarse-pointer touch size and must not be re-valued to remove the expanded
  rail; only the expanded shell's allocation changes. The mobile drawer is
  sized and positioned to the visible surface: in an installed PWA, sidebar,
  drawer and backdrop consume the visual viewport's actual height and origin
  whether the keyboard is open or closed, without repeating the translation
  already supplied by `#root`. Background painting never justifies
  extending these interactive surfaces beyond the actual visible bounds.
  The desktop sidebar also follows the visible bottom. The sidebar shell reserves the bottom
  home-indicator inset at every width (`env(safe-area-inset-bottom)` — zero
  wherever the hardware has none, and the only protection on landscape phones
  beyond the 768px drawer breakpoint, where `#root` intentionally keeps a 0
  bottom inset for the full-bleed input bar). While the software keyboard is
  open the bottom inset is dropped (`html[data-th-keyboard-open]`) because
  the keyboard covers the gesture zone. The settings/logout row ends exactly
  at the usable visible bottom: footer bottom padding is zero at every width,
  leaving only the shell's necessary safe inset. The footer spacer stretches
  that row horizontally and never adds vertical reserve. The upward-opening Settings panel budgets its height from
  the visual viewport minus the safe top, the necessary closed-state bottom
  inset, and its footer anchor/offset. The keyboard marker releases only the
  obsolete bottom contribution, never top protection. Overflow belongs to the
  Settings interior so every control remains fully visible and hit-testable
  when scrolled into view, without scrolling or escaping clipping ancestors.
- Installed PWA surface: on the recorded installed device (iPhone 13 mini,
  iOS 26.6.1) the screen and large viewport measure 812 CSS px tall while
  the dynamic viewport and visual viewport measure 762. That is an observed
  geometry split from one resting device, not a native usable-height
  authority and not a claim about how WebKit computes those values
  internally. The intended contract: in standalone mode, `#root` follows
  the actual visible bounds, the VisualViewport height and origin
  (`--th-vh-unit`, `--th-vv-top`/`--th-vv-left`), with the origin applied
  exactly once, whether the keyboard is open or closed. The shell
  background, drawer and backdrop paint within those same visible bounds;
  background coverage is never a reason to enlarge the interactive layout
  beyond what is actually visible. Control-safe space is reserved once,
  inside the surface, never by shortening or lengthening a painted
  background: the composer stays full-bleed while its internal bottom
  reserve is the larger of its existing breathing padding and the necessary
  `env(safe-area-inset-bottom)`, and the sidebar keeps its single existing
  inset reserve with zero footer bottom padding. While the software
  keyboard is open the bottom inset reserves are released because the
  keyboard covers the gesture zone. Keyboard dismissal, rotation and
  foreground restoration re-publish current geometry without corrupting a
  compatible unobscured baseline, and recovery preserves focus and draft
  text. The raw visual variables keep their visual-viewport meaning for
  existing dialog and Settings consumers, and ordinary browsers keep the
  dynamic-viewport policy.
- Chat pane: fills all remaining width and height with no horizontal overflow.
- Header: full pane width at `--th-header-h`, Surface fill. It separates from
  the Canvas transcript by tone plus `--th-shadow-surface` — no border-bottom
  hairline. The session name is Secondary at emphasize weight (truncating,
  full path on `title`); provider identity beside it is quiet Label-tier
  muted text — never mono, never uppercase, no pill. Trailing actions are
  icon buttons (32px, 44px on coarse pointers): file panel toggle, icon-only
  Resync, split, disconnect, close; in narrow panes the provider badge yields
  and the split buttons hide before controls overflow.
- Conversation scrollport: fills all space between header and composer.
- Goal and activity panels share one column allocator. Fixed bands include
  dynamically mounted queue, recovery/error banners, status and composer.
  Neither rendered panel allocation is an input to the other. The goal uses
  its intrinsic content preference; activity retains its saved height or the
  280px default preference. Reserve 120px for conversation when feasible,
  allocate goal first while retaining a 48px activity row, and collapse a goal
  allocation below 48px without losing the user's expansion intent. Activity
  likewise hides an unreadable panel while retaining its resize grip and saved
  preference, restoring the panel automatically when space returns. The grip
  owns the activity panel gap for the entire open intent, including hidden
  panels. Registration and preference changes recompute the complete shelf
  set; saved/requested sizes remain independent of viewport allocations.
- Activity shelf anatomy: there is no combined summary row and no separate
  fold control; the tabs themselves are the selector and the toggle. When
  any activity exists, three equal primary tabs in user order
  (Todo / Subagents / DAG) sit in a `tablist` with compact per-domain counts;
  empty tabs keep their position and show a proper empty state. Activating
  the already-active tab while the shelf is open closes it; activating
  another tab while open switches to it. Enter and Space toggle the focused
  tab, while Arrow/Home/End move selection and focus across tabs. Initial
  selection is the first available content in user order; after an explicit
  choice, new activity never steals the selection. All three tabpanels stay
  mounted (hidden tabs carry `hidden`), so per-view scroll state and DOM
  identity survive switching, and hidden panels run no motion. Open intent,
  tab selection, DAG view mode and the user's panel height are four separate
  states: opening, closing, resizing and switching tabs never reset each
  other. Real tab semantics: roving tabindex,
  `aria-selected`/`aria-controls`/`tabpanel` wiring.
- Activity DAG view: graph is the default; the List mode remains available
  inside the DAG tab and the choice survives tab switches and open/close
  toggles. Nodes
  reuse the parsed waves/layering. Desktop/tablet Graph text follows the user's
  font-size setting and stays at least 11px at every supported size; its boxes
  and row pitch follow that text. The List view also follows the user's font
  setting. Compact phone Graph titles and state words are fixed at 11px
  regardless of that setting so the at-a-glance overview keeps at least three
  whole nodes visible; its boxes and row pitch use compact geometry. Actual SVG
  glyph widths determine title wrapping without
  clipping or ellipsizing the title or state word; the full prompt also
  stays in the `<title>`. Nodes expose their state as visible text plus a
  non-colour glyph. Completed nodes use `--th-success-bg` with a green glyph
  and word, failed nodes `--th-error-bg` with a red glyph and word, and
  running nodes `--th-accent-bg` with a larger violet spinner, emphasized
  `--th-accent-ink` word and visible `--th-accent-glow` halo. Per the ONE graph-card
  border exception in State encoding, completed node cards use a subtle
  green `--th-success` stroke, failed/cancelled/errored cards a red
  `--th-error` stroke, and pending/running cards keep neutral strokes. At
  every reachable halo opacity, the running word must keep at least 4.5:1
  against the painted halo, translucent node card and graph background;
  token-pair contrast over the pane alone does not establish this. The
  mixed stage shows at least five whole node cards at 1280px on first
  paint at the default app font setting (13px); its footer expander
  remains completely inside the panel. At 768px and wider, Graph titles
  and state words keep scaling with the font setting with an 11px floor,
  and may show fewer whole nodes at larger settings, for example three
  at 1280 and one at 768 at 24px, while horizontal scrolling reaches the
  rest. On
  phones the graph keeps this SAME left-to-right desktop structure: ONE
  forward flow, including branches, with no row wrap, snake or zigzag
  return. The graph reel owns horizontal scrolling only and never scrolls
  vertically. At phone width,
  compact node-card height and row/column gaps keep the one left-to-right
  flow far more visible than before; a phone graph taller than the panel
  may scroll vertically inside its tabpanel, retaining its own scroll state,
  with every card and word reachable and never cut by a non-scrolling clip.
  At desktop/tablet widths, a dense graph
  taller than the shelf may scroll vertically inside its tabpanel, which
  retains its own scroll state; every card remains reachable and no
  non-scrolling ancestor clips it. At least three WHOLE mixed-stage nodes are visible on
  first paint at 390px; phone Graph node titles and state words stay fixed at
  11px and are NEVER clipped or ellipsized. Compact sizing reduces padding and
  gaps, not content visibility: inside every compact phone node the top
  inner padding (node top edge to title ink top) and the bottom inner
  padding (state ink bottom to node bottom edge) are equal within 1px and
  at least 4px each, and the gap between the title and the state is no
  larger than that padding, at every compact stage and font setting; the
  fixed 11px text and the three-whole-node density gate are unchanged.
  Desktop density and graph structure are not changed
  by the phone treatment.
  Edges are directional (arrowhead markers).
  An edge leaving a completed source is fulfilled: its neutral edge and
  arrowhead contrast at least 3:1 against the graph background, never a
  status hue — dependency satisfaction is not destination success. Other
  edges stay at the neutral hairline. Edge flow
  animates only from a completed source to a running destination, only in
  the active Graph view while a run is running; flow stops under reduced
  motion, in hidden or closed panels, in List mode, and once the run reaches
  a terminal state. Motion is
  state-purposeful only: the running node's spinner and halo use
  `--th-dur-run` while the node is running and visible; a completion or
  failure plays one brief settle; a genuinely new node plays one restrained
  entry. No elapsed-time
  tick, tab switch, or reopen replays the graph: completion, cancellation
  and leaving the graph consume one-shot motion. Reduced motion shows the
  static glyph/word state. The peer tabs remain visible even when inner panel
  headers are hidden for lack of headroom.
- The content shell between header and composer owns auxiliary overflow only
  when fixed bands exceed the column. Banners, shelves, queue and recovery
  actions remain reachable by scrolling; the transcript retains its normal
  independent scrollport when space permits. No auxiliary band is clipped to
  make the composer fit.
- Reading column: `min(760px, 100%)`, horizontally centered. Structural
  containers remain full-width; only message content is constrained.
- Composer: full-width structural footer with its controls in the same centered
  reading column. Bottom breathing room is an internal, painted reserve,
  never a shortened background: 4px base, 16px on fine-pointer desktop.
  Whenever the keyboard is closed, the total bottom reserve is
  `max(base breathing, env(safe-area-inset-bottom))`, never their sum and
  never less than the base. The unchanged base padding stays, and an empty
  in-flow physical-reserve slot (a `flex: none` `::after` item at the end
  of the composer form) adds only the shortfall, `max(0, inset - base)`.
  The slot is not standalone-gated: an ordinary browser with a real bottom
  inset gets the same single reserve, while `#root` keeps its ordinary
  `100dvh` height policy. While the keyboard is open the slot is absent and
  only the base padding remains, because the keyboard covers the gesture
  zone.
- The composer is one unified capsule: a single `--th-surface-composer`
  capsule cornered at `--th-radius-xl` (QA S4 pins the computed 24px) that
  owns the plus attachment action, the multiline input, and the send/stop
  slot. The dark capsule separates from the Canvas by its fill,
  `--th-shadow-surface`, and `--th-highlight` alone (the border paints
  transparent); the light capsule is white on white, so the light theme
  alone keeps one `--th-border-surface` hairline. The capsule is the only
  focus surface — `:focus-within` layers the accent ring over the unchanged
  shadow, never a border-colour change; the textarea itself is bare and
  borderless.
- The input grows from one line to a 160px cap; controls stay bottom-anchored
  while it grows. The actual column further bounds the editor to its height
  minus 200px, with a 44px usable floor. This leaves room for composer chrome
  and the auxiliary scroll band in short/split columns; taller columns recover
  the normal cap without losing the multiline draft.
- File browser: absolute right-side overlay on desktop and full-pane overlay on
  narrow screens. Opening it must not change the chat pane flex axis.
- Split panes: each pane independently obeys this geometry down to 420px. Below
  that width, low-priority header metadata collapses before controls overflow.
- Pane dividers (`.th-divider`) are the 4px track `PANE_DIVIDER_SIZE` requires
  between split children (`col-resize` on horizontal splits, `row-resize` on
  vertical splits). The track stays that size because pointer and keyboard
  geometry depend on it, but it is not a painted separator: its background is
  transparent and its border is `0`. Once a split is mounted, the session work
  area is Surface and each leaf is a rounded Canvas card (`--th-radius-lg`,
  `--th-bg`); panes separate by that tonal gap. A divider is a real focusable
  control (`separator` semantics with `aria-orientation`,
  `aria-valuemin/max/now`), never a decorative hit strip. The visible handle
  is a centred pill (`::after`, `--th-radius-pill`, `--th-space-1` by
  `--th-space-9`) in `--th-border-strong`. It rests hidden (opacity 0, scaled
  to half on its long axis) and reveals on hover through opacity and
  transform. Drag (`.th-divider--dragging`) and keyboard focus turn the grip
  fill to `--th-accent`; the track itself never fills with accent or with
  `--th-border-surface`. `:focus-visible` clears the global full-length ring
  on the track and draws `0 0 0 3px var(--th-ring)` on the grip, distinct from
  the pane active outline and from composer focus. On coarse pointers the grip
  rests visible (there is no hover) and a `::before` hit strip grows 20px past
  the track on each side, so the target is 44px while the seam stays 4px.
  The divider advertises an axis-appropriate keyboard hint (its accessible
  description names the arrows that move it: Left/Right on a horizontal split,
  Up/Down on a vertical one). Keyboard geometry: Arrow keys move 5 percentage
  points along the split axis (Left/Up decrease, Right/Down increase), Home
  and End jump to the clamped bounds, and Escape returns focus to the pane
  control that opened divider adjustment. Keyboard-only users reach the divider
  through the pane's resize action, never by walking the transcript. There is
  no snapping and no numeric percentage input.
- Resize overlays: while a divider is dragged OR holds keyboard focus, every
  visible leaf pane — occupied and empty alike — shows a non-interactive
  (`pointer-events: none`) overlay with its current size as a rounded integer
  percentage. The denominator is always the whole session work area (the
  split region excluding the sidebar), not the immediate split parent, so
  three/four-pane horizontal, vertical, and mixed-nesting layouts all report
  true clamped geometry on both axes. Overlays persist for the entire drag
  or focus interval and disappear only after both have ended.

## Spatial structure

Scroll ownership follows the StyleGallery discipline restated in our own
words: every scrollable region has exactly one owner, scroll chaining between
regions is deliberate rather than incidental, and no region scrolls
implicitly because an ancestor does.

| Region | Shell pattern | Scroll owner |
| --- | --- | --- |
| App shell | fixed-sidenav shell | the sidebar owns its own vertical scroll; the pane work area beside it is a shrinkable track and never inherits horizontal overflow |
| Chat pane | scroll-body shell | the transcript is the sole vertical scroller; header, status row, and composer are fixed bands; banners, queue, and shelves scroll in the content shell between header and composer only when fixed bands exceed the column |
| Reading column | content limiter | a `min(760px, 100%)` constraint on message content, never a scroller itself |
| Split panes | independent panes | each pane owns its transcript scroll independently; no cross-pane scroll sharing |
| Activity shelf | supporting pane | each tabpanel keeps its own scroll state and stays mounted; hidden panels scroll nothing; a desktop/tablet dense DAG taller than the shelf may scroll vertically in its tabpanel so every card is reachable, never clipped by a non-scrolling ancestor |
| DAG graph | graph reel | the graph reel owns horizontal scroll only over one left-to-right flow and never scrolls vertically; at phone width the compact flow shows far more than before, at least three whole mixed-stage nodes on first paint at 390, and a taller graph scrolls vertically in its tabpanel with every card and word reachable, never cut by a non-scrolling clip; the vertical page scroll never moves the graph |
| Palettes, menus, modals, docks | imposter | overlay surfaces render above the region that summoned them, trap their own internal scroll, and never propagate wheel events into the transcript beneath |

Layout: Project roles and shared-chat access - project navigation beside one focused conversation -> fixed-sidenav-shell (https://raw.githubusercontent.com/changeroa/StyleGallery/main/patterns/viewport-shell/fixed-sidenav-shell.md); scroll owner: `.th-sidebar-body` and each pane's `.th-chat-scrollport` (the existing `.th-chat-main-content` deficit fallback remains); anti-patterns: no document overflow, no duplicate role panel, no hidden scroll owner.

## Invites and teams

### Screen brief

- **Invite inbox primary action:** accept an invitation. Priorities: project or
  team and role; inviter and expiry; accept/decline actions. Left out: invite
  management controls that belong to project sharing or team management.
- **Invite route primary action:** sign in with SSO when signed out, otherwise
  redeem the link. Priorities: what the invite grants; the current loading,
  success, or error result; the next action. Required results distinguish
  missing (404), expired or already used (410), and forbidden/email mismatch
  (403).
- **Teams primary action:** create a team. Priorities: team names and the
  current user's role; membership and each member's role; owner-only rename
  and delete, manager/member role changes, team invites, and leaving. Left out:
  project grants and team resource configuration, which belong to their own
  surfaces.
- Required controls and copy: invite accept and decline; SSO sign-in; team
  creation and rename fields; owner-only delete; member and manager role
  choices; invite email and role fields; leave action; visible loading, empty,
  success, and server-error states.

### Layout

Layout: Invites inbox - review and resolve pending invitations -> overlay-stack (https://raw.githubusercontent.com/changeroa/StyleGallery/main/patterns/overlay-exception/overlay-stack.md) composed with the existing ModalDialog; scroll owner: `.th-invites-body`; anti-patterns: no document or transcript scroll, no nested same-direction scroller, no clipped invite text.

Layout: Invite route - explain and resolve a one-time invitation -> center (https://raw.githubusercontent.com/changeroa/StyleGallery/main/patterns/centering/center.md); scroll owner: document; anti-patterns: no modal over the sign-in page, no clipped server result, no horizontal overflow from the token.

Layout: Teams management - manage one team and its members at a time -> overlay-stack (https://raw.githubusercontent.com/changeroa/StyleGallery/main/patterns/overlay-exception/overlay-stack.md) composed with the existing ModalDialog; scroll owner: `.th-teams-body`; anti-patterns: no document or transcript scroll, no nested same-direction scroller, no owner action exposed to non-owners.

The inbox and teams dialogs reuse the existing modal title, close control,
focus trap, and focus restoration. Their headers and close controls stay fixed;
only their named body regions scroll. The invite route remains an ordinary
page so the existing authentication check and SSO return path stay intact.
Async actions disable only their own controls while pending, report server
errors beside the affected content, and leave successful state visible in
place. All labels use `useT()` and both locale tables.

## Admin console

### Screen brief

- **Primary action:** manage user access, shared credentials, and global
  skills/plugins. Priorities: account status and OS identity; project-specific
  outcomes before deleting a user; credential configuration without exposing
  secrets; global resource state and actions; per-engine restart results.
- **Left out:** personal and team resource management belongs to the
  Skills & plugins surface. Provider keys are never read back or rendered.
- **Required content:** users with display name, email/verification state,
  admin and enabled state, last login, and OS account; admin toggle,
  enable/disable, and delete; per-project transfer or orphan choice and the
  shared-chat takeover confirmation; each supported shared credential's
  configured state, base URL, audience, set/replace and remove controls;
  global skills with ZIP/Git install and plugins with Git install, enabled
  state, toggle, and remove. ZIP archives remain skill-only because the
  resource API validates them as skill bundles containing `SKILL.md`. System
  stats and restart remain separate admin-only SettingsMenu surfaces; the
  multi-user restart shows per-user results. Errors, loading, empty states,
  and success remain beside their subject.

### Layout

Layout: Admin console - manage accounts and shared engine resources
-> overlay-stack composed with the existing ModalDialog; stable geometry with
a fixed title and tab row above the active `.th-admin-body` vertical scroll
owner. Inactive tabpanels stay mounted but hidden so every tab control resolves
its `aria-controls` target and form drafts survive tab switches. No nested
same-direction scroller, no document scroll, no visible credential secret,
and no admin-only action rendered to a non-admin.

The admin dialog uses the existing modal focus trap, close control, and
restoration. Its horizontal tabs use one roving tab stop: Left/Right move and
activate with wraparound; Home/End move to the first or last tab; native
Enter/Space activation remains available. User rows keep identity and account
state together; destructive outcomes remain next to the affected user's row.
Global resource operations reuse the resource API and existing tokenized form
controls. Body-family copy uses the next named type tier so the global
minimum font preference remains readable; larger user-selected sizes still
scale with the system tokens. Every label uses `useT()` with English and
Korean strings.

## Providers, skills, and chat ownership

### Screen brief

- **Providers primary action:** connect the selected provider. Priorities:
  provider name and connection state; whether a shared key is being used;
  contextual Connect, Add API key, and Disconnect actions. The OAuth URL opens
  from the user's action, and completion and any provider prompt stay in the
  provider panel. A pending login can be cancelled and releases its engine
  flow. Keys are never rendered after saving.
- **Skills & plugins primary action:** install a resource into the selected
  scope. Priorities: Mine, each team and Global scope; current user's role and
  edit permission; enabled state and resource name; supported install source.
  Team members and non-admins can inspect team and Global listings without
  seeing mutation controls. Skills use ZIP or Git; plugins use Git; npm package
  installs are available only in Mine's Plugins scope. npm packages are active
  entries and can be removed, but do not have a separate enable/disable state.
- **Chat authorship and ownership:** identify the user beside each user
  message; when its author is no longer a project member, label the chip
  Former member. Before a user's first send to a chat whose engine belongs to
  someone else, explain whose account will run the message and require an
  explicit Send or Cancel choice. Remember that confirmation per user, chat,
  and engine owner. Project owners can take over chats from the chat's sidebar
  action group, including legacy chats without an engine owner.
- **Left out:** provider subscription sharing, personal/team resource controls
  in Admin console, credentials in rendered content, and a second chat
  navigation surface.
- **Required content:** provider connection status, shared-key status, OAuth
  connect, API-key form, disconnect, provider login result, prompt, and cancel;
  scoped skills/plugins lists, install form, source restrictions, enable/
  disable and remove controls; localized author names, Former member state,
  first-send warning, and owner-only Take over action. All states and labels
  use English and Korean strings.

### Layout

Layout: Provider connections - manage the current user's model providers ->
overlay-stack composed with the existing ModalDialog; fixed title above the
`.th-provider-body` scroll owner. Provider rows keep status with their own
actions; login prompts remain inside the same dialog. No nested
same-direction scroller, no exposed credential, and no popup without a direct
user action.

Layout: Skills & plugins - inspect and manage personal, team, and global
resources -> overlay-stack composed with the existing ModalDialog; fixed
scope tabs above the active `.th-resources-body` scroll owner. Only scopes and
actions allowed by the user's role are editable; empty, loading, error, and
success states stay in the selected scope. No nested same-direction scroller
or horizontal overflow.

Layout: Chat authorship and engine ownership - identify the sender and the
account that runs a chat -> existing fixed-sidenav-shell and
scroll-body-shell; `.th-chat-scrollport` remains the transcript scroll owner,
and the first-send warning uses the existing ModalDialog above the pane.
Author chips stay beside user messages without changing their text column.
Take over stays in the chat row's existing action group. No document scroll,
no hidden engine owner, and no send before the user confirms.

The provider and resource dialogs use the existing focus trap, close control,
and focus restoration. The per-chat confirmation is stored under one
user-scoped key in `localStorage`; cancelling leaves the draft intact and
does not record consent. All colors, spacing, type, radii, and motion use the
existing tokens.

## Pane focus and session routing

- Exactly one pane is the active destination at a time. Pointer down anywhere
  on a pane — occupied or empty — and keyboard focus within it both make it
  active. The active pane carries exactly one subtle outline
  (`.th-pane--focused`): `1px solid var(--th-border-strong)` with
  `outline-offset: -1px`. It is an outline, not a border that shifts layout,
  not a box-shadow ring, and not an accent stroke. Divider focus is the grip's
  accent fill and its own ring; portal and menu focus must not imitate the
  pane outline.
- The active-pane outline is width-bound: at viewport widths up to 768px it
  is suppressed entirely (`.th-pane--focused` paints `outline-style: none`)
  because the single full-screen pane has no sibling pane to disambiguate.
  Active-pane identity itself is preserved — session routing still tracks
  exactly one active destination — desktop split panes keep their outline,
  and keyboard `:focus-visible` affordances are never suppressed by this
  rule.
- Sidebar interaction never moves the active destination by itself: the
  sidebar captures the active pane at click time and assigns the selected
  session there, instead of focusing whichever pane already hosts it.
- A session occupies at most one pane. Assigning a session that is already
  placed moves it: the old host becomes empty. Assigning over an occupied
  pane only unplaces the previous session — it is never deleted or stopped.
  Unsent text, pending image and selected command belong to that session, not
  its pane; moving or reopening it retains the draft and active-run Stop state.
  Drafts remain in the authenticated App's memory and clear with session removal
  or authentication loss, never in a process-global or persistent cache.
- A delayed open (discovered-session load, deferred fetch) is bound to the
  pane captured at click time. It must not target a different or since-closed
  pane, and a newer user selection in the same pane supersedes it; stale
  completions are dropped, never applied.
  Deferred New Chat follows the same captured destination contract. Completion
  does not steal a later active-pane or DOM-focus choice.
- Closing the active pane moves the active destination to a valid remaining
  pane. MRU ordering, sidebar highlight, and normal session-active handling
  are preserved without extra import steps.

## Sidebar

The column is the fixed Surface shell in Geometry. Its chrome:

- The brand (`.th-sidebar-logo`) is Body at announce weight on the sans stack. It is never mono.
- Section captions (`.th-sidebar-section-label` and live-session captions)
  are sentence-case at emphasize weight in `--th-muted` or stronger, with
  at least 4.5:1 against the shell. No label uses uppercase transformation.
- The add-workspace control (`.th-btn-add`) is a borderless ghost button at row height and `--th-radius-sm`; text buttons are never pills, which read as status chips. Hover and press are washes (`--th-hover`, `--th-active`), not a dashed outline.
- Session rows are Secondary. Selection is one `.th-tree-indicator` that slides
  with `transform` and fills `--th-active`; the selected label takes emphasize
  weight and a visible selected wash. Connected-but-idle, running and
  disconnected/idle rows differ by glyph, word and treatment, never by a
  coloured border.
- Running sessions use a legible accent glyph moving on `--th-dur-run`,
  not a tiny slow-breathing dot. When agents are running, `.th-tree-count`
  and live-card counts have tabular `--th-accent-ink` numerals on
  `--th-accent-bg`, with neutral borders if needed. Counts are Micro pills
  in the sans stack, not mono. Reduced motion keeps the static glyph and
  accessible running name; main-session work needs no child-agent count.
- Pinned live cards and home-live cards are raised surfaces. Their running
  pill uses the same `--th-accent-ink` text on `--th-accent-bg` and cadence
  as the tree and transcript. The name row's ink is vertically
  centred in the card's own border box within 1px, not merely centred inside
  its activation button, at every pointer, width and theme.
  The last-output preview alone uses mono, because it is output.
- Open-sessions heading text, live-card title text, and the parent tree-label
  column share a left edge; all right-hand count badges share a right edge,
  within 1px with one or three cards on fine and coarse pointers. The running
  total beside the open-sessions heading is a violet running pill with a
  spinner plus the number, matching the card chips and the workspace count
  pill. Workspace
  rename/add/delete actions appear inline on fine pointers when hovered,
  focused or selected. On coarse pointers only the `⋮` menu exposes those
  actions, each with a 44px target.
- A workspace name renders as one continuous run: when the full name fits,
  its spans sit flush so the name reads as a single word with no gap or
  kerning break mid-word. Only when truncation is unavoidable does the
  middle elide, and the distinguishing tail, including any trailing
  workspace number, always stays visible.
- A running workspace row keeps its spinner inside the count pill: one
  violet running pill shows the spinner plus the count, so the count pill
  and chevron columns line up within 1px on every row, running or not.
- Below 768px the same column is the dismissible drawer: Overlay fill, a hairline `--th-border-overlay`, the overlay shadow, entering and leaving on transform.

## Project roles and follower access

- **Primary action:** open a chat the current role can access. Project creation uses the existing `ModalDialog` flow; its primary action is Add workspace.
- **Information priorities:** project name and role; available chat names; read-only or access-removed status beside the chat composer.
- **Left out on purpose:** rename/delete controls a role cannot perform, the follower file panel when file reads are disabled, and agent-send controls for followers.
- **Required content:** Owner, Editor, or Follower for every project; owner-only project rename/delete; editor-or-owner chat creation and rename; chat deletion only for owners or the chat creator; the follower notice and disabled composer; the Access removed state; folder selection, new-folder creation, workspace name, path-overlap and actionable server errors.
- Role is text plus a neutral `--th-active` wash, never color alone. The sidebar name remains the activation target; the role label is non-interactive metadata and may not reduce the 44px coarse-pointer action target.
- A follower composer stays in its existing slot and height while disabled. A project role change updates that pane in place; revoked access closes its socket and replaces the composer with the Access removed state.
- The file panel is absent for followers unless the project enables file reading. When enabled, browsing and downloads remain available while upload and editor-save controls are absent.

## Empty panes and session opening

- An empty pane shows the same session inventory as the sidebar — stored
  sessions plus discovered, not-yet-loaded entries — through one consistent
  open flow. There is no separate import or preparation step in the user's
  path: transparency means the disk/import/load preparation happens
  invisibly behind the one open action, NOT translucent styling. Empty panes
  and their overlays remain opaque Canvas (`--th-bg`).
- The picker reads the sidebar's paged MRU data source with visible
  loading, error, and retry states; a load-more action pages in further
  discovered entries. Selecting a row opens that session in the pane the row
  belongs to, exactly once, leaving every other pane unchanged.
- Presence is one shared hero (`.th-empty-hero`): a circular orb
  (`.th-empty-orb`, diameter twice the Display size, `border-radius: 50%`,
  an accent radial, decorative and `aria-hidden`), a greeting in the Display
  tier (`.th-empty-title`: `--th-type-display-size`, announce weight, Display
  line height and tracking, `--th-text`), and a Body hint in `--th-muted`.
  The orb settles once from scale 0.9; greeting, hint, and action then rise
  on a stagger whose last step ends with `--th-dur-emph`. It is guidance
  motion, once per mount, and it does not loop. Under reduced motion every
  piece is already in its final state.
- Below 1024px that hero is the single-pane empty state (`.th-empty`), with
  the New chat or New workspace primary action inside the hero and the
  home-live block plus picker column beneath it. The mobile menu button stays
  a 44px target.
- At 1024px and above, SplitView does not mount `.th-empty`. The empty leaf
  is a Canvas card that stacks the home-live block over `.th-picker-pane`,
  and the picker mounts the same hero — orb and Display greeting — above its
  Micro caption, workspace select, and session list. The hero omits the
  inline call to action; the create action stays the primary button at the
  foot of the list. Session rows are calm surface cards: one line, the name
  ellipsizes, a neutral `--th-border` hairline rather than a state colour.
  The list column is at most 280px. Label and trailing status stay on that
  one line; the name truncates first.
- The New chat creation action is preserved in every empty pane.

## Model control placement

- The model control shares one compact control row with the status strip,
  directly above the composer capsule: statuses lead on the left and the
  current model selector is pinned to the row's right edge, on desktop and
  narrow layouts alike. The row keeps its position across pane resizes; the
  selector does not move with header metadata and does not reflow as the
  transcript changes.
- The control row, composer capsule, and transcript rows all resolve to one
  reading-column lane: containers outside the scrollport use
  `min(var(--th-chat-max), 100% - 2 * var(--th-chat-gutter))`, transcript rows
  add the scrollport's two reserved scrollbar gutters back to the same
  formula, and every band centers in the same column. The selector's right
  edge and the capsule's edge agree within 2 CSS px at every pane width, the
  row is one line in the normal case, and there is no document horizontal
  overflow. Context/cache metrics remain visible at rest, including zero,
  using Micro typography without truncation or an overflow scrollport. Under
  pressure whole metric/state items wrap within the control area. The selector
  retains a meaningful bounded share, including at 340px panes and with long
  Korean labels. Request-original inspection remains separate and preserves
  original text, draft, queue and focus.
- One bottom trigger shows the current model and reported reasoning level in
  both its visible and accessible state at every pane width. There is no header
  thinking select. Before catalog hydration, the exact reported model key is
  the identity fallback; an unloaded reasoning value selects no level.
- Both presentations use current identity, reasoning controls, model search,
  model list order. Reasoning remains available with an empty, loading or failed
  catalog. Unknown reported levels remain visible and selectable. Only explicit
  changes send a request; confirmation and rollback retain the existing session
  transaction contract.
- On desktop the picker opens as an upward popup anchored above the control
  (opaque `--th-surface-overlay` with the overlay shadow and highlight,
  bounded to `min(480px, 70dvh)`), so the list never covers the composer
  or send action. On narrow screens the existing
  viewport-contained sheet behavior is retained.
  Current identity, thinking controls and search stay fixed; only the list
  scrolls, including initial/keyboard option reveal. If the local upward bound
  cannot fit fixed chrome plus one whole option, use a viewport-contained
  desktop selection panel with trapped focus and Escape/close restoration.
  Short full viewports use one-line identity, a fixed native thinking select
  exposing every level, and compact Label-tier controls without reducing the
  user's base font. At 1440x150 and font24 at least one whole option remains.
  Popup navigation never scrolls hidden ancestors or moves the composer.
  Mobile keeps its existing pinned current identity and sheet behavior.
  Both presentations are opaque or prove blur effective enough that text behind
  cannot compete with options; selected model and Thinking level differ from
  neighbours by at least 1.3:1. Both presentations initially focus the
  non-text popup container. Forward Tab
  reaches reasoning before search; sheet/panel close precedes reasoning.
  Search accepts text, Arrow navigation and Enter selection after it receives
  focus. Anchored desktop forward exit from search reaches attachment; reverse
  exit from the first control restores the trigger. Sheets and fallback panels
  retain trapped focus.
  Escape restores the trigger in both presentations. Opening never focuses
  search or summons the mobile keyboard.
- Search, exact provider/model identity, thinking-level controls, keyboard
  selection, file/attachment/send actions, and responsive composer height
  contracts are unchanged by the move; the control renders the exact active
  model identity in both placements.

## Conversation anatomy

- Conversation rows come only from canonical RPC/history messages. Original
  submissions remain in request-identified feedback outside the scrollport.
- The status strip distinguishes sending, admitted (awaiting result), and
  unknown (outcome unconfirmed). Request words do not add progress rings. Unknown offers
  explicit original-draft recovery with a duplicate-submission warning; it
  never retries or fills the composer automatically. A completed send ACK
  retires that request, not an independently running assistant response.
- One stable indicator slot represents disconnected (amber warning glyph),
  otherwise server-running (violet spinner on `--th-dur-run`), otherwise idle
  (empty). Reconnect
  takes priority over stale running state. Localized accessible text and a
  descriptive tooltip replace visible Responding/Reconnecting words. Reduced
  motion retains a static recognizable ring. State changes do not move metrics
  or the model. Compacting, uncertain-send recovery, request inspection and
  steer feedback remain visible; context/cache need no disclosure.
- Failed originals follow their logical workspace/chat while panes move or
  remount. Recovery restores text, image, and command identity without sending.

- User messages align right in a restrained neutral bubble, maximum 80% of the
  reading column.
- Assistant prose aligns left directly on the canvas, with no bubble border or
  fill.
- Finalized and streaming assistant content occupy the same x-axis and width.
- A new user turn is distinguishable at a glance: transcript rows keep 8px
  block padding, and the row that opens a user turn (the first user message
  after other content, carrying the presentational `th-chat-row--turn-start`
  hook) pads its top with `--th-space-5`, so spacing before a user turn
  (28px total) visibly exceeds the 16px within-assistant rhythm without
  reordering the transcript.
- Tool calls render as individually bounded, tinted timeline cards on a
  shared rail. Collapsed and expanded records have the same outer card:
  Label title, coloured status word and round chevron in its header, with
  optional body and inset Canvas output well INSIDE it. The coloured status
  glyph is in the 24px gutter OUTSIDE the card. Each
  record separates from prose and neighbours by its light tint, neutral
  hairline and 8px spacing. The rail stays in the gutter and never crosses
  card fill or text. Glyph and word also convey status without colour.
- Thinking records remain plain disclosure rows on the rail, without card
  fill, hairline or radius. They share ONLY the 24px left indent, the rail
  and status glyph in its outer gutter, the mono body, and the no-clipping
  and immediate re-measure rules with tool records. The Thinking label and
  round collapse chevron disclose the body through the documented grid-rows
  interpolation; the rail never crosses their text.
- The completion status is metadata, not a separate message.
- Long words, URLs, code, Korean, and mixed-width text wrap without causing
  horizontal page overflow. No node title or state word, tool status word,
  or tool-card/thinking-disclosure body is clipped or ellipsized at any width.

## Tool-execution block anatomy

A tool invocation and all of its incremental or final output form one
addressable transcript block keyed by `toolCallId`. Invocation and result must
never render as detached rows or neighboring cards, and restored history and
live execution must converge on the same structure. The block stays inside
the reading-column width minus its `--th-space-6` (24px) left gutter and
uses one disclosure control and one shared
state. Each record is ONE card in either disclosure state: a subtle
`--th-tool-record-surface` tint, a 1px neutral
`--th-tool-record-border` hairline, and `--th-radius` corners enclosing
the header and optional body. Tool cards and plain thinking disclosure
rows start exactly 24px from the prose column's left edge at EVERY width;
their right edge stays inside the reading column. Tool cards have at least
8px between them. The
aria-hidden 1px `--th-border-surface` timeline rail and the status glyph
sit inside that 24px gutter OUTSIDE every card. Consecutive rail segments
join in the gutter across record gaps; neither rail nor glyph intersects
a tool-card rectangle, summary line or thinking-body text box. Only tool
records take the tinted card material; thinking stays transparent and
unbordered so tool execution stands out.
The entire card, including its expanded body, has a maximum width of the
pane reading column MINUS the 24px gutter, so its right edge never passes
the pane content edge on desktop or phone. This applies in both disclosure
states at every width.

The 48px-minimum disclosure header (8px block / 12px inline padding, 2px
between its two text lines) belongs INSIDE the card. It is the entire
button and normally shows two compact lines; the first may wrap under
width pressure to keep the status word visible:

1. The first line leads with the round collapse chevron — a 20px chip
   pointing RIGHT when collapsed and DOWN when expanded, taking hover and
   focus-visible background — then the operation title (a task
   summary when present, otherwise the tool name; a read of SKILL.md names
   the skill), and a trailing localized status word. The status word stays
   fully visible inside the card: under width pressure the invocation
   preview yields or the header wraps; the status word never clips or
   ellipsizes. Its status glyph lives in the 24px gutter alongside the card,
   not inside this header.
2. The second line is a single-line invocation summary: the command (or the
   serialized arguments) in the mono stack, then the latest non-empty output
   line after a ` · ` separator set in sans. The invocation is preserved
   before the preview truncates. When no arguments are available, the output
   preview alone carries the line.

Completed blocks restored from history start collapsed. An untouched block
stays collapsed in every phase — running included — so current work never
re-flows the transcript; only a failed block auto-opens, so errors are
impossible to miss. The first user toggle freezes that block's disclosure
choice (the transcript remembers it per `toolCallId`, surviving virtualizer
remounts); later phase updates and completion must not override that choice.
The entire header is the button, exposes `aria-expanded`, keeps its geometry
while state changes, and retains the visible status in either disclosure
state.
After expanding OR collapsing any tool or thinking record, the transcript
virtualizer re-measures the changed row immediately (within two animation
frames after disclosure settles). Rows below stay painted instead of
leaving a blank band, the virtualizer's total height follows the measured
rows, and the toggled record stays anchored: its top moves by no more than
1px. This applies in both themes at phone and desktop widths, including
the expanded failed-record collapse that previously blanked a phone
transcript. Measuring only on later scroll or unrelated updates is not
sufficient.

Expanded blocks keep the identical header INSIDE the same card and append
an inset body with no second outer border, shadow or detached enclosure.
The body box fits the card's content width at every pane size, wraps long
content and is never clipped or ellipsized at the pane edge. The bounded
output well may scroll internally for long output; this does not crop the
card body or hide its controls.
The body contains:

- a Command section when arguments contain a non-empty string `command`, shown
  verbatim, otherwise an Input section that renders arguments as two-space
  indented JSON; both use a Micro caption and mono content;
- an Output section when output exists, with a Micro caption and streamed or
  final Secondary mono text that preserves whitespace and wraps long unbroken
  values; and
- an internally scrollable output well insetting Canvas (`--th-bg`) inside the
  tool material, capped at `min(360px, 45dvh)`, so a long execution cannot
  take over the conversation scrollport. The well reports its real overflow
  state from a layout measure (ResizeObserver and scroll events, never
  timers); while clipped, a 20px bottom overlay gradient on the enclosing
  section signals more output below, and it clears once the reader reaches
  the bottom. The scrolling output well itself has no `mask-image` or
  `-webkit-mask-image`: masking its scroll layer can hide the first lines
  after another disclosure changes the virtual row's height.

Do not render an empty body merely to fill space. Failure output remains
available and is never replaced by a generic error label. The status glyph
sits in a clear gutter beside the card. Running uses a visibly larger
 `--th-accent` spinner on `--th-dur-run` beside an emphasized `--th-accent-ink` word
on `--th-accent-bg`. Done uses a `--th-success` check and word on
`--th-success-bg`; Failed uses an `--th-error` exclamation and word on
`--th-error-bg`. Word contrast on each tint is at least 4.5:1; none
changes the neutral card hairline. Reduced motion stops the spinner and
any word shimmer; a static glyph and localized word carry the state.

An executed card differs from a tool chooser menu. Its whole-record tint
appears regardless of disclosure; the inset output well uses Canvas, and
the neutral card hairline remains constant. Theme-scoped status hues stay
legible on the tool tint and their matching status tints.

The operation title and invocation preview use Label, status uses Micro, and
expanded command and output use Secondary with `--th-font-mono`; section
captions use Micro. The outer card carries the `--th-tool-record-border`
hairline and `--th-radius` in both states; the expanded body adds no
outline, shadow or whole-card status glow. Compact type and spacing keep
the record quieter than transparent Body-tier assistant prose without
lowering whole-record opacity. Fixed alignment, mono command text, status
glyph and word, and one card per invocation make it scannable.

## Queue slot

Run-time pending feedback lives in one fixed band between the activity
shelves and the composer — never inside the transcript scrollport — in the
same reading-column lane as the capsule. The panel is a tonal surface, not a
bordered box: `--th-surface` at `--th-radius-lg`, with the light theme alone
keeping one `--th-border-surface` hairline because white-on-white carries no
tone. Nothing inside the panel is ever bordered.

The header is one button: the webchat-owned pending count, an optional engine
summary, and the disclosure chevron. The engine summary — how many steers and
follow-ups the engine has parked — is a status wash chip, not a bordered
pill: `--th-warning` text on the `--th-warning-bg` wash at the pill radius.

The expanded list is a capped scrollport (`--th-queue-body-max`, 240px) of
rows. Webchat-owned rows lead with a clock glyph and their position number,
keep the full text on one ellipsized line, and carry reorder/remove icon
actions; local submissions awaiting their confirming frame render as waiting
rows with the localized Waiting label. Engine mirror rows are read-only and
one tier quieter (muted vs dim); because the expanded panel is the record for
a parked steer, their text wraps over as many lines as it needs and breaks
long unbroken strings instead of clipping. A ghost Clear all closes the band.
Waiting semantics ride the clock glyph and the dim/muted tiers — never a
dashed or coloured border.

## Composer commands and skills

- Typing `/` opens the slash-command list; typing `$` opens the dollar-skill list for `skill:<name>` entries. Both lists are attached immediately above the composer.
- The list is bounded to the reading column, never the viewport or sidebar.
- Both palettes are one opaque or effectively blurred floating layer directly
  above the capsule: prefer `--th-surface-overlay`; use `--th-glass` with
  `--th-glass-filter` only when behind-text interference is measured as
  absent (solid overlay fallback is mandatory), plus a
  `--th-border-overlay` hairline, `--th-shadow-overlay` with
  `--th-highlight`, and `--th-radius-lg` corners. They enter per the overlay
  motion rule — opacity + translateY + scale over `--th-dur` with
  `--th-ease-out` via `@starting-style`. A keyboard hint row rides the top:
  key caps as small `--th-hover` chips at `--th-radius-xs` with Micro copy,
  separated from the options by the surface hairline. The active option
  takes the `--th-accent-select` selected-row wash and a glyph, distinguishable
  from neighbours by at least 1.3:1; command names stay mono at the text
  tier and descriptions stay sans at the muted tier.
- Arrow Up/Down changes the active option; Enter/Tab selects; Escape closes.
- The active option uses `aria-selected`, visible focus/active styling, and is
  kept in view.
- Pointer selection and keyboard selection produce the same input value.
- Selecting a command does not send by itself; the user can add arguments.
- One subsequent submit produces exactly one outbound request.
- Send and Stop occupy the same stable control slot to prevent layout shift.
- The slot is a fixed circular icon-only control (36px on wide panes, 44px on
  narrow ones): the up-arrow glyph sends, the X glyph stops, and only the glyph
  swaps — the circle's geometry never changes between states. The visible label
  is screen-reader-only; the accessible name always matches the action.
- While a run is in flight, a steer control of the same geometry and send fill
  appears immediately before that slot — never inside it, so Stop keeps its
  position. It carries the run-time steer that is otherwise reachable only
  through Cmd/Ctrl+Enter, which a soft keyboard cannot produce; without it a
  touch device can only stop a run it wants to redirect. An empty draft leaves
  it disabled, and it is absent whenever no run is in flight.
- Send's fill is the accent family through `--th-send` (resolved to
  `--th-accent-solid`), with the glyph in `--th-send-fg` (white on the solid
  fill, 4.5:1); `--th-send-hover` resolves to `--th-accent-solid-hover`.
  Stop keeps `--th-error`, and disabled semantics are unchanged. Composer CSS
  never hardcodes the fill, it exists only as tokens.
- Attachments open through the icon-only plus action at the capsule's leading
  edge. A pending image renders as a thumbnail chip in its own row above the
  input row, inside the capsule; drag-and-drop and queued drafts keep working
  unchanged.

## Question band

Pending questions and approvals surface in fixed bands above the composer;
the transcript scrolls underneath and the composer keeps its band and its
focus.

The notice band stands in for a pending approval or question while its
question window is closed (and carries a non-blocking question until the user
opens the window): one line in a glass pill — title, question count, deadline
countdown, and an Open action pinned to the row's end. It is a floating
layer (opaque `--th-surface-overlay`, or proven effective filtered glass
with a solid Overlay fallback,
`--th-border-overlay` hairline, overlay shadow and highlight, pill radius)
and enters once with a small 8px rise on the small-pop spring; under reduced
motion it renders in its final state, with the text carrying the state.

The question bar hosts a non-blocking question in place: a one-line band on
the Surface fill behind a default hairline at the small radius, in the same
reading-column lane as the controls row. The question text truncates with an
ellipsis; the option chips are the answer values — they scroll horizontally
in their own lane with a visible thin scrollbar, never shrink, and never wrap
— while Send stays pinned outside the lane so it cannot be the control that
leaves the row. Wrapping onto a second line is the last resort, reserved for
when the pinned Send and the text floor genuinely cannot fit; clipping the
row is never allowed to push Send out of reach. The question window remains
the answering surface for multi-question requests and approvals.

## Session run indicators

- The main session's run state and the subagent run count are shown separately. Even with no child tasks, the run indicator turns on while the main session is responding or compacting.
- An indicator that a session is connected, or placed on screen, never stands in for an actual working indicator.
- Run completion reflects the state the server confirmed; a stale earlier poll result that arrives late never overwrites a newer run state.
- Running indicators for tools, goals, the activity list, the DAG, and the
  sidebar all use the `--th-accent` glyph and spinner, `--th-accent-ink`
  emphasized text, and the faint `--th-accent-bg` background. Progress
  animates on one `--th-dur-run` cycle (700ms); under reduced motion it keeps
  a static glyph and an accessible run name.
  Done uses `--th-success`, failed/blocked uses `--th-error`, and warnings use
  `--th-warning` text, each with a faint background of the same color.
  The main session is never added to the subagent count.

## Combined update dialog

- `/update` follows the existing command palette's select-then-send rule and keeps provider commands' precedence.
- The confirm, installing, error, and installed states reuse the existing `ModalDialog` and confirmation styles.
- Nothing installs before confirmation, and duplicate runs are blocked while installing. Closing the dialog is distinct from cancelling the install, and the result can be reopened in the same chat.
- The installed notice states that the running engine has not been replaced yet, and tells the user to save their work and restart the daemon and webchat.
- Status is announced with `role="status"` and errors with `role="alert"`, keeping the existing modal's focus restore and Escape-to-close.
- The install error log uses the Secondary-size monospace font and the error token. Output scrolls within `min(240px, 30dvh)`, and on short screens the dialog content scrolls too so the Retry button stays reachable.

## Engine restart

- An authenticated `POST /api/system/engine/restart` replaces only the running omo engine process in place. omo-webchat itself is not restarted, and the user stays logged in.
- On Linux and macOS, an engine the server did not start (such as one left behind after the server was killed) is also handled: if it serves this server's RPC socket, answers the RPC handshake, runs as the same user, and leads its own process group, its whole process group is stopped and replaced by an engine this server starts, even when another launcher started it. Chats running on it end. If the replacement still was not started by this server, the request is refused with 409 as before. On Windows, restarting an engine the server did not start is still refused.
- It shares the single-run lock with installation updates, so the two never run at the same time, and a second request arriving while one runs is refused.
- Open chats reopen automatically on the new engine connection, but an answer streaming at the moment of replacement is interrupted. The confirmation screen shows a warning when chats are running.
- The **Restart omo engine** item under System status in the settings menu opens a confirmation dialog that calls this endpoint. Applying a new version after an installation update uses the same action.
- It can also run on its own without an update, to start fresh after the engine has been running for a long time.

## New chat and Omo availability

- When Omo is available, clicking New Chat creates the session immediately
  without a provider-selection or confirmation step.
- While Omo availability is loading, unavailable, or could not be checked, a
  focused status modal offers Retry and Cancel without provider cards.
- Repeated activation while creation is in flight produces one session.
- Once created, the provider is part of the session identity and appears as
  compact read-only metadata in the chat header.
- Opening or switching sessions never changes another session's provider.
- The application never selects or sends a model during creation. The active
  CLI's reported default model is displayed when available and remains active
  until the user explicitly chooses another model.

## Responsive behavior

At 390x844 and comparable narrow sizes:

- the conversation and composer remain at least 320px wide;
- each tool card and plain thinking disclosure row, including its expanded
  body, remains inside the pane content box after the 24px gutter; tool
  status words, DAG node titles and state words remain fully visible
  without clipping or ellipsis;
- the DAG graph keeps one left-to-right desktop flow, never wraps rows or
  reverses direction; the reel scrolls horizontally, not vertically.
  Reduced node height and gaps show far more than before, with three whole
  nodes at first paint and every label at least 11px; a taller phone graph
  may scroll vertically, with every card and word reachable and never cut by
  a non-scrolling clip;
- the workspace path may hide; the current model name and thinking level stay
  visible in the compact model control, which shares the status row above the
  capsule with the selector pinned to its right edge (see Model control
  placement);
- the narrow model picker opens a viewport-contained sheet that keeps every
  edge, including its pinned 44px close header, inside the usable
  visual-viewport bounds: it compensates keyboard pan and keeps clear of
  display cutouts via the per-side safe-area insets, without focusing search
  or summoning its keyboard. When the bound is over-constrained the fixed
  chrome scrolls beneath the pinned identity header and the list keeps a
  bounded minimum scrollport, so no content paints outside the sheet. Current
  model/provider identity stays pinned above the scrolling options. When the
  sheet itself is very narrow (including an 85px panned sheet), its local width
  query puts the unchanged 44px close on its own row and gives identity the
  full inset content width with single-line ellipsis, never character fragments.
  Safe insets, type sizes and viewport handling are unchanged. Selection
  uses exact provider/model identity, independent of navigation focus, and
  the current row is visible on opening;
- header controls remain reachable with 44px touch targets;
- the composer's plus action and send/stop circle grow to 44px hit areas, and
  the input keeps a 44px minimum height;
- the composer may wrap attachments into a secondary row, but input and
  send/stop remain together;
- the slash palette fits within the visible viewport and does not sit behind the
  software keyboard;
- an empty pane shows the same session open flow as a desktop empty pane, and
  pane dividers keep a 44px hit target on coarse pointers: the visible seam
  stays a transparent 4px track, the grip rests visible, and the hit strip
  extends 20px to either side;
- no element creates horizontal document overflow.

## Motion

Motion tokens, shared and theme-independent:

| Token | Value | Use |
| --- | --- | --- |
| `--th-dur-fast` | 120ms | hover and press colour |
| `--th-dur` | 200ms | state change, popover open and close |
| `--th-dur-slow` | 320ms | enter, disclosure |
| `--th-dur-emph` | 480ms | one-time choreography only, such as the empty-state entrance |
| `--th-dur-run` | 700ms | one period for all continuously running indicators, always at most 800ms |

Easings: `--th-ease` `cubic-bezier(.2,0,0,1)` is the standard; `--th-ease-out`
`cubic-bezier(.16,1,.3,1)` carries entrances; `--th-ease-in-out`
`cubic-bezier(.65,0,.35,1)` carries movement between states; `--th-ease-spring`
`linear(0, 0.006, 0.025 2.8%, 0.101 6.1%, 0.539 18.9%, 0.721 25.3%, 0.849 31.5%, 0.937 38.1%, 0.968 41.8%, 0.991 45.7%, 1.006 50.1%, 1.015 55%, 1.017 63.9%, 1.001)`
is a small pop reserved for selection thumbs and check draw-in. A spring never
carries opacity alone and never runs longer than `--th-dur`.

Only these properties animate: transform, opacity, filter, clip-path,
stroke-dashoffset, and background-position. Hover may additionally
transition color, background-color, border-color, and box-shadow. Disclosure
may transition grid-template-rows as a documented exception. `visibility` may
appear in a transition list only as the discrete hide/show flip paired with an
opacity or transform fade (it never interpolates). Nothing animates width,
height, top, left, margin, or padding.

Every animation declares one purpose before it ships:

- Acknowledgement: press, hover, selection. `--th-dur-fast`, `--th-ease`.
- Continuity: session switch, pane focus change, selection indicator travel.
  `--th-dur`, `--th-ease-in-out`.
- Progress: running and streaming indicators, sidebar counts, tool spinner,
  DAG comet and halo. All continuously running indicators use
  `--th-dur-run` (700ms, never exceeding 800ms). Progress motion reflects
  real, observable state and never loops to suggest work that is not happening. An
  indeterminate indicator is a clearly indeterminate glyph, and under reduced
  motion it is a static glyph plus a visible word.
- Guidance: the entrance of an element the user must notice, such as a new DAG
  node or the one-time empty-state choreography. `--th-dur-slow` or
  `--th-dur-emph`, `--th-ease-out`.

Frequency-scaled intensity: the more often a motion can fire, the smaller and
faster it must be. Hover fires constantly and spends 120ms with no
translation. Selection moves often and slides over 200ms. A one-time entrance
may spend 480ms. No motion fires per elapsed-time tick, in hidden panels, or
on tab switches; DAG completion, cancellation, and leaving the graph consume
their one-shot motion rather than replaying it.

Interruption policy: in-flight motion is never left dead.

- Retarget: a re-aimed transition restarts from its current value toward the
  new target; reversing a disclosure mid-flight lands closed, not at a stale
  midpoint.
- Reverse: toggling back undoes the outgoing motion with the same duration.
- Settle: one-shot choreography (a completion check, a node settle) plays once
  and holds its end state; replaying it requires a genuinely new state.
- Coalesce: rapid repeated triggers, such as three session clicks within
  100ms, collapse into one final state; the last write wins and no stale
  intermediate frame renders.

Reduced motion: under `prefers-reduced-motion: reduce`, the global policy in
global.css collapses every animation and transition duration to about zero
with iteration-count 1. Each motion above ships an authored static equivalent
that conveys the same state: running becomes a static glyph plus a localized
word, entrances render in their final state, and the selection indicator still
moves, instantly, keeping its wash. State is never conveyed by motion alone.

Shared view transitions go through `runViewTransition(update, options?)` in
`frontend/src/lib/viewTransition.ts`. Pass the DOM state update that should
crossfade. The helper calls `document.startViewTransition(update)` when that
API exists and `prefers-reduced-motion: reduce` does not match. When the API
is missing or reduced motion matches, it runs `update` directly.
`::view-transition-old(root)` and `::view-transition-new(root)` in global.css
use `--th-dur` and `--th-ease-out`.

The update runs exactly once. If `startViewTransition` throws, or if `ready`,
`finished`, or `updateCallbackDone` rejects before the callback runs, the
update still runs. A rejection after the callback has run does not apply it
again. Visual failure never blocks the state update and never repeats it.

Latest-wins is an opt-in mode, `{ latestWins: true }`, on one shared lane. A
newer latest-wins call drops an older latest-wins update that has not yet run,
so rapid repeats (three session clicks within 100ms) apply only the last
update and no stale intermediate write lands. An update that has already run
is not rolled back. Calls that omit the flag always apply exactly once; they
do not drop lane updates and are not dropped by them. Reduced motion and a
missing API apply immediately, in call order; each call is already current
when it runs, and the last write is the final state.

Under reduced motion the helper does not call the API. The global policy
(`animation: none` and `transition: none` on the universal selector) stays as
it is. View-transition pseudos sit outside that selector, so the same media
query sets their animation duration to zero and keeps the fade's end state.

Session-switch continuity rides this helper. SplitView renders each leaf as
`.th-pane-wrap[data-pane-id]`; on a session change the pane's transcript
region (`.th-chat-scrollport`) crossfades to the new session while the rest
of the shell — header, shelves, queue, composer — holds still. The outgoing
and incoming snapshots carry one shared `view-transition-name` (plus the
`th-pane-session` class, which `view-transitions.css` clocks with `--th-dur`
and `--th-ease-out`), and the helper's opt-in latest-wins lane coalesces a
burst of clicks into one final state: the last session wins. Reduced motion
or a missing View Transitions API applies the update directly.

## Accessibility

- Every icon button has an accessible name.
- Dialogs trap and restore focus.
- Command list semantics follow combobox/listbox behavior.
- Pane dividers expose `separator` semantics with value attributes. Focus
  visible is the accent grip plus a 3px `--th-ring` on that grip, not an
  accent fill of the 4px track and not the pane's `--th-border-strong`
  outline. Escape from a focused divider restores focus to the originating
  pane control.
- Keyboard-only operation covers session creation, availability recovery, command
  selection, prompt submission, abort, pane focus movement, divider resize, and
  closing overlays.

## Accepted debt

This document is the contract for the foundation: palette, tokens,
typography, radius, elevation, glass, motion, state encoding, spatial
structure, and the global and secondary surfaces listed in the governing
plan. The T2 chat surface — pane header, transcript rows (user bubble, tool
and thinking timeline records, subagent records), queue, composer and
palettes, status row, question band, and session-switch continuity — is
redesigned and described in the sections above. The T3 shell and T4
activity/DAG surfaces shipped under the previous contract and are being
updated by the emphasis-restore surface nodes to meet this revised contract.
This emphasis-restore contract supersedes earlier neutral-only status,
transparent collapsed tool, slow running-dot and faint segmented-control
rules. Surface and QA-harness migrations are separate nodes of the governing
plan, not accepted visual debt or permission to ship the drained appearance.

## Release checks

The surface is shippable only after real Chrome evidence at desktop and mobile
widths confirms:

1. header, scrollport, and composer share the pane bounds;
2. file panel, split panes, and command palette do not alter those bounds;
3. one prompt appears once and is transmitted once;
4. every session carries the omo provider label;
5. no clipping, overlap, detached controls, or horizontal overflow exists;
6. keyboard and pointer paths both work;
7. the expanded sidebar allocates zero rail width, collapse is reachable from
   its toolbar, and the collapsed rail reopens without covering pane titles;
8. exactly one pane shows the active outline, sidebar selection lands in the
   pane captured at click, and moving a session empties its old host without
   deleting or stopping anything;
9. an empty pane opens stored and discovered sessions through the one open
   flow with loading/error/retry, and a delayed open never overwrites a newer
   selection or a closed pane;
10. the model control shares the status row above the composer with the
    selector pinned right, the desktop popup opens upward, and the narrow
    sheet stays inside usable visual-viewport bounds on all four sides;
11. during divider drag or focus every visible pane shows its whole-work-area
    percentage overlay, Escape restores the originating control, and bounds
    never overflow;
12. at mobile widths no active-pane outline paints while desktop split panes
    keep theirs, and the sidebar settings/logout row sits inside usable
    bounds with only the necessary safe inset and zero extra footer bottom
    padding, with the software keyboard open or closed and in either
    orientation. Settings must also pass independently supplied top insets
    0/59px crossed with bottom insets 0/34px, both keyboard states, both themes,
    and short/long lists: full control rectangles inside safe and ancestor
    clipping bounds, native hits, and interior-scroll reachability.
13. both themes at 1280, 768 and 390 show coloured glyph AND word on matching
    status tint with 4.5:1 text contrast, neutral tool borders and the ONE
    DAG node-card stroke exception from State encoding (completed green,
    failed/cancelled/error red, pending/running unchanged); running uses
    a shared cadence no slower than 800ms with static reduced-motion
    equivalents;
14. every collapsed or open tool record is one tinted rounded card with a
    visible neutral hairline, header and body in the same card, a right/down
    chevron; plain thinking disclosure rows have no card fill, hairline
    or radius. Both tool cards and thinking rows start exactly 24px from
    the prose edge at all widths, with rail and glyph in the outer gutter
    clear of cards, summaries and thinking text;
15. DAG completed paths contrast at least 3:1 and five whole mixed-stage
    nodes fit at 1280 at the default app font setting (13px); on phones one left-to-right flow shows far more than
    before, at least three whole mixed-stage nodes on first paint at 390,
    with labels at least 11px; a taller phone graph may scroll vertically
    with every card and word reachable, never cut by a non-scrolling clip; sidebar
    open-session columns align within 1px, and each open-session card's
    name ink is vertically centred in the card border box within 1px at
    every pointer and width; compact phone DAG nodes keep equal top and
    bottom inner padding of at least 4px (within 1px) with a title-state
    gap no larger than that padding; workspace actions are inline for
    fine pointers and in a 44px-target menu for coarse pointers;
16. overlays do not show competing text behind rows; active options and
    segments differ by at least 1.3:1, headings use emphasis weight without
    uppercase, and secondary controls have a visible fill or neutral hairline;
17. node titles and state words, tool status words and card bodies stay
    wholly visible without clipping or ellipsis; every card stays inside
    the pane content box at all widths. Expand/collapse re-measures the
    transcript immediately, paints subsequent rows and anchors the toggled
    record without a blank band;
18. emphasis-restore Q1-Q10, Q14-Q19 and Q23-Q26 pass on the built SPA and the
    contract, surface styles and QA probes agree without a drained-state rule.
    Q18 checks the first painted output line, initial scroll position and
    absence of an output-well mask, rejecting injected blank-band and
    mid-record starts. Q19 must check the drawer's distinguishing trailing
    workspace numbers and label width, rejecting a truncated DOM label
    through the same serialized probe used for the real rows. Untruncated
    workspace names render as one continuous run with no mid-word gap;
    only unavoidable truncation elides the middle while keeping the
    distinguishing tail. A running workspace row keeps its spinner inside
    the count pill so the count and chevron columns align within 1px
    across all rows.
