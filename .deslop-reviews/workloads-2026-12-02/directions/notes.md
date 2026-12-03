# Workloads design directions

The reviewed surface is the light Blueprint fleet console used by platform engineers. The approved console redesign and the implemented Rollouts screen establish its navy navigation, steel actions, Barlow typography, square boards and hairline dividers. The recorded Kubernetes fixture contains two workloads, one provider sample and one completed run. A time-series or utilization chart would require more observations or a capacity denominator.

Both alternatives used the built-in image generator with the same two Chromium screenshots, first [Workloads](../before/inventory-1440.png), then [Rollouts](../before/rollouts-1440.png). Each concept depicts a 1440 × 900 desktop composition. The generated raster dimensions differ slightly. The comparison captures retain exact CSS and raster viewport sizes.

| Direction | What reads first | Operator trade-off |
| --- | --- | --- |
| **Selected — inventory and inspector** | The workload list followed by the selected instance, actions and measured resources | Adjacent boards keep selection and context visible when moving between instances. The revised concept puts the four counts on one line and puts run and termination before the tabs. |
| Status-led worklist | The failed workload followed by the healthy workload | The two phase groups aid triage. They add two headers for two rows and push the inspector below a growing inventory. The implementation keeps attention available as a filter. |

At thumbnail size, the revised split keeps the two workload names and inspector title prominent. At full size both alternatives show the same two workloads, 500m requested CPU, 0 mCPU measured CPU, missing measured memory and AUD 0.0015. The first split draft retained the four large boxes and put actions at the bottom. Its corrected generation moved those controls into the identity block. The shipped UI retains the real brand asset, namespace, readiness message, timestamps, UID and returned permissions. Mobile interaction follows the measured 390px flow.

The [brief](brief.json) quotes the [approved console design](../../../docs/superpowers/specs/2026-09-10-console-redesign-design.md). The following are the literal prompts passed to the generator, in generation order.

<details><summary>Initial inventory and inspector</summary>

```text
Use case: ui-mockup. Render one high-fidelity, front-on screenshot of the specified screen at the requested viewport.

Surface family: Paprika core fleet console, Workloads, alongside the Rollouts screen in the same light Blueprint shell. Image 1 supplies the target content and actions. Image 2 is the neighboring screen and establishes the surface treatment. Match its existing shell, type scale, controls and density. Render only the interface.

Binding rules from the target project’s design guidance. Apply the rules for this surface family throughout the mockup. They take precedence over art direction and review suggestions:

steel blue on paper

Barlow Condensed
over Barlow at a 13px base.

square
hairline "blueprint" frames with corner registration marks

Each tone carries a glyph as well as a colour

Direction: Inventory and inspector. Use a compact inline count strip immediately below the title. Build an asymmetrical two-column workspace: an inventory board taking roughly 55–58% and a distinct inspector alongside. Give the selected row a fine steel leading rule and subtle fill. Inspector header groups identity, phase and lifecycle actions, then tabs and comparison table. Left-align values into stable columns with a separate quiet measurement timestamp.

Art direction within the existing system: Match the existing delivery console's navy rail and restrained white boards exactly. The inventory title and two actual workload names form the first reading anchor. The inspector's concise resource table is second. Concentrate color in phase pills and the selected row. Only Create workload has a filled button.

Screen, audience and viewport: A platform engineer scanning sandbox instances and drilling into a selected workload. Landscape 1440 × 900, English, light mode. Preserve the target's actual left navigation (206 pixels), top scope bar and project context. The reviewed inventory is the central work surface.

Questions the viewer must be able to answer and action to take: Which workload needs attention? Which provider accepted this workload? What was requested versus actually measured? Can I inspect the last run or create a workload? Keep provider-specific config behind Placement.

Verbatim content, available data and controls: Title Workloads. Scope paprika-sandbox-local. Inventory contains precisely two stable rows: console-build, research-team, local-emulator, Ready; image-review, research-team, Unbound, Failed. Totals: 2 workloads, 1 Ready, 1 Needs attention (Failed + Degraded), 1 with a usage sample. Selected console-build. Tabs Overview, Runs (1), Placement. Resource usage columns Resource / Requested / Measured. CPU 500m / 0 mCPU. Memory 256Mi / Not reported. Accrued charge AUD 0.0015. Sample Dec 1, 11:01 PM UTC. Ready condition InstanceAvailable. Last run console-echo, Succeeded, Exit 0. Controls: Create workload, refresh, All phases, All providers, Submit a run, Terminate. Actions only where appropriate. Copy the existing sidebar and scope bar from the reference images.

Chart or other representation and how to read it: Use a short labeled count strip plus an inventory with named rows and right-aligned phases. Show a simple aligned three-column resource table in the inspector. One observation has no time series, capacity denominator or aggregate currency. Do not draw trends, gauges, cost charts, progress bars or consumptive percentages.

Visible content budget and mobile reading order: Fit the entire two-row inventory, three filters, inspector identity and phase, lifecycle actions, resource comparison, and accrued charge in the first desktop viewport. Maintain the existing shell footprint. On 390px, use one pane with the two tappable workload rows first; an opened detail replaces the list, with Inventory back control above identity. Keep measured and missing values distinct. No filler cards or empty placeholder rows. The baseline action is at y=797 on desktop, while the desktop clicked name is 20px high. Reclaim vertical space for the work rather than adding panels.

Render only the supplied facts. Copy category names verbatim, without adding explanatory subtitles, inferred schedules, dates, deltas, targets or benchmarks. Label units and time windows only when supplied. Show comparisons on a shared scale with direct labels where they fit. Encode status with text or shape as well as color. Use a table when exact lookup is the task.

Achieve density through aligned rows, shared headers, consistent units and grouping. Reclaim repeated card padding and redundant labels. Preserve readable type, actionable controls and room to distinguish groups. Every mark should answer a stated question.

Applicable review instructions for this particular screen:

Let workload names and exception state lead. Use one compact status/count line without decorative summary icons. Match the existing short page band, original rail, table and Blueprint edges.

Label the phase with glyph and text. Keep keyboard focus visible, link the selected row to the inspector, reserve a complete 44px row target, group the scoped lifecycle actions by identity, and place an adverse readiness reason immediately before resource usage when present. On mobile collapse the global scope controls into one clearly named Fleet scope button to leave room for commands and freshness. Show provider under the workload name on narrow screens.

Give the inventory and the inspector distinct first and second reading positions. Barlow Condensed for section headings, Barlow body, aligned monospace identifiers. Keep generous grouping while fitting the real two rows at the stated width.

Use white surfaces, paper #f2f2f3, the original navy #1d2d3d navigation, pale steel #eef6ff selection, square corners, crisp quiet hairlines, and the existing Paprika logo. Preserve readable contrast. No desktop-monitor mockup or wallpaper. The reference mark is missing at this deployment prefix. Draw the small real Paprika pepper mark and a legible light PAPRIKA wordmark on the same navy rail.

Keep summary, filter and row positions stable while loading. Show only instance-specific measurements in the inspector; keep the list usable if the inspector is refreshing.

Reuse page band, board header, native filter controls, status pills and the existing console buttons. Keep filter and selection states consistent across the two panes.

Visible acceptance checks: Two rows and one selected instance; Failed clearly locatable, AUD 0.0015 fully legible; Submit a run and Terminate associated only with console-build. No invented workload, billing trend, header counts or navigation sections.
```

</details>

<details><summary>Status-led worklist</summary>

```text
Use case: ui-mockup. Render one high-fidelity, front-on screenshot of the specified screen at the requested viewport.

Surface family: Paprika core fleet console, Workloads, alongside the Rollouts screen in the same light Blueprint shell. Image 1 supplies the target content and actions. Image 2 is the neighboring screen and establishes the surface treatment. Match its existing shell, type scale, controls and density. Render only the interface.

Binding rules from the target project’s design guidance. Apply the rules for this surface family throughout the mockup. They take precedence over art direction and review suggestions:

steel blue on paper

Barlow Condensed
over Barlow at a 13px base.

square
hairline "blueprint" frames with corner registration marks

Each tone carries a glyph as well as a colour

Direction: Status-led worklist. With the identical sidebar and header, organize the inventory into a wider horizontal queue with an attention group containing image-review and a Ready group containing console-build. A selected row opens an attached full-width detail underneath. Set two small columns below it: Resource usage and the latest condition. Keep counts in the board header. Keep rows left aligned and the action for the selected name close to its header.

Art direction within the existing system: A continuous editorial table organized by phase gravity rather than symmetric panels. Paper and steel Blueprint register marks and the original nav stay fixed. Large hierarchy belongs to names and condition states, not oversized numbers.

Screen, audience and viewport: A platform engineer scanning sandbox instances and drilling into a selected workload. Landscape 1440 × 900, English, light mode. Preserve the target's actual left navigation (206 pixels), top scope bar and project context. The reviewed inventory is the central work surface.

Questions the viewer must be able to answer and action to take: Which workload needs attention? Which provider accepted this workload? What was requested versus actually measured? Can I inspect the last run or create a workload? Keep provider-specific config behind Placement.

Verbatim content, available data and controls: Title Workloads. Scope paprika-sandbox-local. Inventory contains precisely two stable rows: console-build, research-team, local-emulator, Ready; image-review, research-team, Unbound, Failed. Totals: 2 workloads, 1 Ready, 1 Needs attention (Failed + Degraded), 1 with a usage sample. Selected console-build. Tabs Overview, Runs (1), Placement. Resource usage columns Resource / Requested / Measured. CPU 500m / 0 mCPU. Memory 256Mi / Not reported. Accrued charge AUD 0.0015. Sample Dec 1, 11:01 PM UTC. Ready condition InstanceAvailable. Last run console-echo, Succeeded, Exit 0. Controls: Create workload, refresh, All phases, All providers, Submit a run, Terminate. Actions only where appropriate. Copy the existing sidebar and scope bar from the reference images.

Chart or other representation and how to read it: Use a short labeled count strip plus an inventory with named rows and right-aligned phases. Show a simple aligned three-column resource table in the inspector. One observation has no time series, capacity denominator or aggregate currency. Do not draw trends, gauges, cost charts, progress bars or consumptive percentages.

Visible content budget and mobile reading order: Fit the entire two-row inventory, three filters, inspector identity and phase, lifecycle actions, resource comparison, and accrued charge in the first desktop viewport. Maintain the existing shell footprint. On 390px, use one pane with the two tappable workload rows first; an opened detail replaces the list, with Inventory back control above identity. Keep measured and missing values distinct. No filler cards or empty placeholder rows. The baseline action is at y=797 on desktop, while the desktop clicked name is 20px high. Reclaim vertical space for the work rather than adding panels.

Render only the supplied facts. Copy category names verbatim, without adding explanatory subtitles, inferred schedules, dates, deltas, targets or benchmarks. Label units and time windows only when supplied. Show comparisons on a shared scale with direct labels where they fit. Encode status with text or shape as well as color. Use a table when exact lookup is the task.

Achieve density through aligned rows, shared headers, consistent units and grouping. Reclaim repeated card padding and redundant labels. Preserve readable type, actionable controls and room to distinguish groups. Every mark should answer a stated question.

Applicable review instructions for this particular screen:

Let workload names and exception state lead. Use one compact status/count line without decorative summary icons. Match the existing short page band, original rail, table and Blueprint edges.

Label the phase with glyph and text. Keep keyboard focus visible, link the selected row to the inspector, reserve a complete 44px row target, group the scoped lifecycle actions by identity, and place an adverse readiness reason immediately before resource usage when present. On mobile collapse the global scope controls into one clearly named Fleet scope button to leave room for commands and freshness. Show provider under the workload name on narrow screens.

Give the inventory and the inspector distinct first and second reading positions. Barlow Condensed for section headings, Barlow body, aligned monospace identifiers. Keep generous grouping while fitting the real two rows at the stated width.

Use white surfaces, paper #f2f2f3, the original navy #1d2d3d navigation, pale steel #eef6ff selection, square corners, crisp quiet hairlines, and the existing Paprika logo. Preserve readable contrast. No desktop-monitor mockup or wallpaper. The reference mark is missing at this deployment prefix. Draw the small real Paprika pepper mark and a legible light PAPRIKA wordmark on the same navy rail.

Keep summary, filter and row positions stable while loading. Show only instance-specific measurements in the inspector; keep the list usable if the inspector is refreshing.

Reuse page band, board header, native filter controls, status pills and the existing console buttons. Keep filter and selection states consistent across the two panes.

Visible acceptance checks: Both of the same two workloads and every relevant control appear; status groups must not double the data or imply that 0 mCPU is a missing sample. The two layouts must be visibly distinct; keep enough detail in view to read charge.
```

</details>

<details><summary>Selected inventory and inspector</summary>

```text
Use case: ui-mockup. Render one high-fidelity, front-on screenshot of the specified screen at the requested viewport.

Surface family: Paprika core fleet console, Workloads, alongside the Rollouts screen in the same light Blueprint shell. Image 1 supplies the target content and actions. Image 2 is the neighboring screen and establishes the surface treatment. Match its existing shell, type scale, controls and density. Render only the interface.

Binding rules from the target project’s design guidance. Apply the rules for this surface family throughout the mockup. They take precedence over art direction and review suggestions:

steel blue on paper

Barlow Condensed
over Barlow at a 13px base.

square
hairline "blueprint" frames with corner registration marks

Each tone carries a glyph as well as a colour

Direction: Inventory and inspector. The first mock preserved the four KPI boxes and put actions on the bottom, undoing the audit. Correct those two specific failures. Directly under the title: a single THIN one-line typographic strip: 2 workloads | 1 Ready | 1 Needs attention | 1 with a usage sample. All numbers inline, zero boxes, zero icons, maximum 36px strip height. Left 55%: title, three filters and exact inventory. Right 45%: console-build with Ready, project; DIRECTLY UNDER THE NAME and ABOVE tabs show visible outlined Submit a run and Terminate buttons. Then tabs. Next the Resource usage table, AUD 0.0015 and InstanceAvailable. On the desktop sketch the action buttons are close to the top, not near the bottom of the image. Use the real paprika sidebar from the screenshot.

Art direction within the existing system: Match the existing delivery console's navy rail and restrained white boards exactly. The inventory title and two actual workload names form the first reading anchor. The inspector's concise resource table is second. Concentrate color in phase pills and the selected row. Only Create workload has a filled button.

Screen, audience and viewport: A platform engineer scanning sandbox instances and drilling into a selected workload. Landscape 1440 × 900, English, light mode. Preserve the target's actual left navigation (206 pixels), top scope bar and project context. The reviewed inventory is the central work surface.

Questions the viewer must be able to answer and action to take: Which workload needs attention? Which provider accepted this workload? What was requested versus actually measured? Can I inspect the last run or create a workload? Keep provider-specific config behind Placement.

Verbatim content, available data and controls: Title Workloads. Scope paprika-sandbox-local. Inventory contains precisely two stable rows: console-build, research-team, local-emulator, Ready; image-review, research-team, Unbound, Failed. Totals: 2 workloads, 1 Ready, 1 Needs attention (Failed + Degraded), 1 with a usage sample. Selected console-build. Tabs Overview, Runs (1), Placement. Resource usage columns Resource / Requested / Measured. CPU 500m / 0 mCPU. Memory 256Mi / Not reported. Accrued charge AUD 0.0015. Sample Dec 1, 11:01 PM UTC. Ready condition InstanceAvailable. Last run console-echo, Succeeded, Exit 0. Controls: Create workload, refresh, All phases, All providers, Submit a run, Terminate. Actions only where appropriate. Copy the existing sidebar and scope bar from the reference images.

Chart or other representation and how to read it: Use a short labeled count strip plus an inventory with named rows and right-aligned phases. Show a simple aligned three-column resource table in the inspector. One observation has no time series, capacity denominator or aggregate currency. Do not draw trends, gauges, cost charts, progress bars or consumptive percentages.

Visible content budget and mobile reading order: Fit the entire two-row inventory, three filters, inspector identity and phase, lifecycle actions, resource comparison, and accrued charge in the first desktop viewport. Maintain the existing shell footprint. On 390px, use one pane with the two tappable workload rows first; an opened detail replaces the list, with Inventory back control above identity. Keep measured and missing values distinct. No filler cards or empty placeholder rows. The baseline action is at y=797 on desktop, while the desktop clicked name is 20px high. Reclaim vertical space for the work rather than adding panels.

Render only the supplied facts. Copy category names verbatim, without adding explanatory subtitles, inferred schedules, dates, deltas, targets or benchmarks. Label units and time windows only when supplied. Show comparisons on a shared scale with direct labels where they fit. Encode status with text or shape as well as color. Use a table when exact lookup is the task.

Achieve density through aligned rows, shared headers, consistent units and grouping. Reclaim repeated card padding and redundant labels. Preserve readable type, actionable controls and room to distinguish groups. Every mark should answer a stated question.

Applicable review instructions for this particular screen:

Let workload names and exception state lead. Use one compact status/count line without decorative summary icons. Match the existing short page band, original rail, table and Blueprint edges.

Label the phase with glyph and text. Keep keyboard focus visible, link the selected row to the inspector, reserve a complete 44px row target, group the scoped lifecycle actions by identity, and place an adverse readiness reason immediately before resource usage when present. On mobile collapse the global scope controls into one clearly named Fleet scope button to leave room for commands and freshness. Show provider under the workload name on narrow screens.

Give the inventory and the inspector distinct first and second reading positions. Barlow Condensed for section headings, Barlow body, aligned monospace identifiers. Keep generous grouping while fitting the real two rows at the stated width.

Use white surfaces, paper #f2f2f3, the original navy #1d2d3d navigation, pale steel #eef6ff selection, square corners, crisp quiet hairlines, and the existing Paprika logo. Preserve readable contrast. No desktop-monitor mockup or wallpaper. The reference mark is missing at this deployment prefix. Draw the small real Paprika pepper mark and a legible light PAPRIKA wordmark on the same navy rail.

Keep summary, filter and row positions stable while loading. Show only instance-specific measurements in the inspector; keep the list usable if the inspector is refreshing.

Reuse page band, board header, native filter controls, status pills and the existing console buttons. Keep filter and selection states consistent across the two panes.

Visible acceptance checks: Do not place actions at the bottom or hide them in menus. One horizontal count line with no KPI cards, two rows, two buttons above tabs, compact aligned comparison, and the actual site palette. The only filled action is Create workload.
```

</details>
