# Vibes NOC design system

## 1. Atmosphere and identity

Vibes is a dense, dark network operations console. It favors live evidence, compact controls, and stable spatial memory over decoration. Its signature is a full-field traffic graph framed by restrained instrument panels and monospace operational metadata.

## 2. Color

The active theme owns graph saturation and lightness. UI chrome uses the semantic tokens in `frontend/src/styles/noc-ui-kit/tokens`.

| Role | Token or source | Usage |
| --- | --- | --- |
| Page | `--surface-page` | App background |
| Card | `--surface-card` | Floating panels and inspectors |
| Chrome | `--surface-chrome` | Header and status bar |
| Raised | `--surface-raised` | Selected controls |
| Primary text | `--text-hi` | Titles and values |
| Body text | `--text-body` | Explanatory copy |
| Muted text | `--text-muted` | Labels and secondary values |
| Faint text | `--text-faint` | Tertiary metadata |
| Borders | `--line-hairline`, `--line-soft`, `--line-strong` | Separation and controls |
| Focus | `--line-focus`, `--focus-ring` | Keyboard focus |
| Status | `--status-*`, `--signal-*` | Operational state only |
| Team nodes | Active theme `nodeSat`, `nodeLightMin`, `nodeLightMax` | Stable hue derived only from team number |
| Infrastructure nodes | Achromatic values derived from active theme lightness | Competition, staff, WAN, other, and unmapped groups |
| Protocol edges | Active theme `edge*` fields | TCP, UDP, ICMP, HTTP, and default edges |

Rules:

- Protocol edge colors keep their existing meaning.
- Team color must not depend on host IP, role, traffic, arrival order, or team count.
- Infrastructure groups are achromatic and distinguishable from each other and from teams.
- Raw colors stay in theme and token definitions. Components consume semantic tokens or calculated graph colors.

## 3. Typography

The project uses the existing `--font-sans`, `--font-display`, and `--font-mono` stacks. Operational labels and addresses use mono roles.

| Role | Token | Usage |
| --- | --- | --- |
| Screen title | `--type-h1` | Major screen title |
| Panel title | `--type-h2` | Panel heading |
| Section title | `--type-h3` | Inspector section |
| Body | `--type-body` | Default UI copy |
| Control | `--type-ui`, `--type-ui-sm` | Buttons and toggles |
| Label | `--type-label` | Uppercase machine metadata |
| Data | `--type-data`, `--type-data-sm` | IPs, counts, and network names |

## 4. Spacing and layout

All intentional spacing follows the existing 4px scale from `--spacing-1` through `--spacing-20`. Panels use `--pad-card` or `--pad-card-tight`; dense rows use `--pad-cell-x` and `--pad-cell-y`. The canvas owns the main viewport between `--topbar-h` and the status bar. Floating tools remain draggable and must not alter canvas pan, zoom, hit testing, or scroll ownership.

Network grouping is semantic. Enriched nodes use their classified network group key. Unmapped nodes retain an informational fallback group rather than receiving an IP-derived identity.

## 5. Components

### Theme legend

- Structure: draggable floating panel, header controls, network filter rows, then existing protocol color controls.
- Variants: all groups, one or more selected teams, infrastructure only.
- Spacing: `--spacing-1` through `--spacing-4`, with the established compact row density.
- States: default, hover, active, focus, and empty data.
- Accessibility: semantic buttons with pressed state and visible focus. Text labels and counts supplement color.
- Motion: existing control transition only. Dragging remains immediate.
- Layout: vertical stack. Team, infrastructure, and individual raw other-network rows remain visible with pre-filter unique live host counts.

### Network metadata block

- Structure: label-value rows for group, raw network name, and optional role.
- Variants: team, infrastructure, other, and unmapped.
- Spacing: dense inspector rows using `--spacing-1` and `--spacing-2`.
- States: omitted optional role, preserved raw name, explicit unmapped value.
- Accessibility: metadata is text, never color-only.
- Motion: none.
- Layout: stack before syslog detail.

### Canvas hover card

- Structure: IP, classified group, raw network name, and optional role.
- States: hidden, visible, identity changed, pointer moved.
- Accessibility: duplicates inspectable metadata available by click in the inspector.
- Motion: imperative position updates only. Content changes only when hovered identity changes.
- Layout: fixed overlay with no pointer events.

## 6. Motion and interaction

Controls use `--transition-control`. Surfaces use `--transition-surface`. Reduced motion collapses token durations to zero. Canvas pointer movement must not update React state. Team buttons are multi-select union filters. Infrastructure-only is exclusive. All clears every derived filter.

Filtering changes only the active graph view. Hidden nodes leave rendering, hit testing, focus selection, and physics, but a filter-only coordinate cache restores their prior position and velocity when they become visible again. Pin rules remain in the pin store throughout filtering.

## 7. Depth and surface

The system uses mixed depth with one strict rule: fixed panels use either a defined border or soft elevation according to the existing NOC token contract. Graph nodes and edges provide the visual field; new metadata controls must stay flat and compact. No new glow or decorative gradient is introduced.

## 8. Accessibility constraints and accepted debt

### Constraints

- Target WCAG 2.2 AA for text and controls.
- Every filter is keyboard reachable and exposes its selected state.
- Color never carries team or infrastructure identity alone. Labels and counts remain visible.
- Hover metadata is also available through the click inspector.
- Reduced-motion preferences continue to zero transition durations.

### Accepted debt

No accepted design or accessibility debt is recorded. Browser visual and pointer verification is the next QA step.
