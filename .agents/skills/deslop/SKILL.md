---
name: deslop
description: Run a three-stage frontend critique, fix, and verification loop on a route, component, or UI diff. Explore creative directions with ImageGen and measure the reduction in verified defects across six design and React skills.
---

# Deslop UI review

Use the named route, flow, component, or diff. With no argument, review the UI affected by the working diff. If that identifies no surface, ask for a target. Trace shared components to their consumers and identify the primary user action. Keep this scope and the baseline fixed across rounds.

Invoking this macro authorizes in-scope fixes. Use the six skills for their review criteria, evidence and implementation guidance. This macro supplies the stage order and stopping rule. Carry the recorded direction into stage 2 without a separate design sign-off unless a fix would change product scope or requires a user decision.

## 1. Critique and count

Read the target project's design guidance first. Identify the surface family, consult `.impeccable/design.json` when present and inspect the corresponding components and CSS. Use the repo-root `DESIGN.md` by default. If the project keeps its rules elsewhere, pass that document to the prompt builder. If it has no design document, save the rules observed in its components, tokens and neighboring screen in the review directory and cite those sources. Capture the current target and a neighboring screen from the same family with isolated fixture data or masked private details. Treat the document and implemented sibling as the visual authority across the critique, generation, fixes and final browser check. Record existing drift as a finding.

Open all six installed skills. Prefer project-installed skills and the user's chosen Impeccable installation. The [setup guide](references/setup.md) lists the upstream packages. Build a coverage checklist from their actual rule indexes and checklists. For each rule record a finding ID, a checked result, an applicability reason, or a verification blocker. Group rules with the same applicability reason. Keep this working checklist during the run and summarize coverage by skill in the report.

| Skill | Evidence to inspect |
| --- | --- |
| `unslop` | Read `references/signs.md` and the nine passes. Inspect the rendered screen, its copy, and the product-specific design direction. Use the RTL guidance where relevant. |
| `vercel-react-best-practices` | Review every rule across the eight categories using the compiled `AGENTS.md` or individual rule files. Trace fetches, imports, rendering and subscriptions through the target's callers. Measure suspected performance problems where feasible. |
| `vercel-composition-patterns` | Check the complete rule set against component call sites, variants, state ownership, and provider APIs. Check React's installed version before applying version-specific guidance. |
| `impeccable` | Load project context as directed by the installed skill. Use both its critique and audit playbooks for hierarchy, task completion, accessibility, responsive behavior and interaction states. |
| `gpt-taste` | Review the full guide against the surface. Inspect actual headline wraps, action contrast, grid occupancy, imagery and motion at the relevant widths. |
| `design-taste-frontend` | Work through its finish checklist and relevant references. On applicable website pages use its browser checks and finish gate, preserve the gate result and disclose waivers. In app screens use the applicable visual, keyboard, responsive, and motion checks. |

Resolve conflicts from the user's brief, the purpose of the surface, existing product identity, accessibility and observed behavior. Record the decision once. For example, a marketing motion recipe supplies no reason by itself to add scroll pinning to an editor. An unavailable skill or check is a coverage gap.

Capture the baseline before editing. Exercise the primary flow at desktop and mobile sizes, including keyboard and relevant loading, empty, error and success states. Save reproducible evidence such as a screenshot, failing interaction, trace or source location. Give each distinct root cause a stable ID, severity, affected states, skill/rule references and a retest. Several skills or viewports can cite the same ID. Count confirmed defects only. High or critical severity covers a blocked core task, inaccessible essential control, data loss, or similarly severe impact.

For visual review, create a fresh `.deslop-reviews/<run>/` directory and save actual browser PNGs in its `before/` directory. Capture the primary screen on desktop and mobile, plus any distinct state needed to see a visual finding. Use descriptive filenames such as `dispatch-unassigned-mobile-390.png`. Record each shot's route, fixture data, UI state, scroll position, theme, viewport and device scale. Wait for fonts and assets to settle. Keep these originals across all rounds.

### Explore creative direction with $imagegen

Once per review, after capturing the baseline and before editing, load the host’s ImageGen skill if available. Use the built-in image generator to make **two alternative mockups** of the same primary screen, one call per option. Honor a requested number of options. Inspect the baseline screenshot with the host’s image viewer and supply it as a visual reference for both calls. Anchor each `ui-mockup` prompt in the same audience, task, viewport, real copy, controls and brand. Give each option a distinct design hypothesis tied to the audit, such as guiding attention through grouping versus typography. Keep the comparison focused on choices that could change how someone uses this screen.

**Build the literal prompts.** Write `directions/brief.json` with the fields below. Resolve `<skill-dir>` as the directory containing this installed SKILL.md. From the target project root, run `node "<skill-dir>/scripts/image-prompt.mjs" <brief.json> "<option name>" [design-document]` for each option. Pass its entire stdout as the image generator's prompt with the baseline reference. Each call receives the shared evidence and review instructions plus its own composition. Use descriptive, screen-specific sentences for these fields.

| Field | What goes into the prompt |
| --- | --- |
| `surfaceFamily`, `designRules` | Name the family. For each key `palette`, `typography`, `layout`, and `components`, copy a directly applicable passage verbatim from the chosen design document. The builder checks each passage against the document. Add the specific token values and component names for this screen to the composition. Inspect and attach both sanitized screenshots in order: target first, neighboring screen second. Record their paths in the notes. |
| `screen`, `decisions` | Name the surface, audience, state and viewport. Write the concrete questions someone should answer at a glance, and the next action those answers support. |
| `evidence` | Inspect the screen's data model, query, fixture and labels. Supply exact copy and a small representative slice of the available values, dates, units, denominators, categories and actions. When aggregating records, specify the calculation and use the actual result. |
| `encoding` | For a data view, actively look for a useful chart. Specify the question, chart type, fields, scales, series, values and where the reader sees the takeaway. Use a line for change over time, sorted bars for category comparisons, and a labeled stack for parts of a known whole. Pair an overview with compact detail rows when the task includes lookup or action. For a form or a screen without chartable evidence, describe the informative alternative, such as grouped inputs, validation text or a summary of the current state. |
| `density` | Count what the baseline actually shows. Set a realistic target for what should fit at the given viewport, such as a time range, one trend, five exception rows and their actions. Specify alignment, type hierarchy, grouping, spacing and which details move below the fold on mobile. Preserve legible labels and touch targets. |
| `review` | Object keyed by each of the six exact skill names above. Translate **every applicable audit finding and visible best practice** into a drawing instruction: what element to render, where, with what content or state. Use Unslop for product-specific hierarchy and chrome, Impeccable for tasks, state, accessibility and responsive order, GPT Taste for composition and grid fit, and Design Taste for edges, copy, material and motion fallbacks. Translate applicable React guidance into visible consequences such as stable-size loading regions, shared filter state, and consistent row variants. For a lens with only code checks, write `Implementation only: <reason>`; for an inapplicable lens use `Inapplicable: <reason>`. Its code checks stay in the implementation review. |
| `options` | Array of objects with `name`, `composition`, `artDirection` and `checks`. Explore reading order, grouping and chart placement within the same shell, palette, type roles, spacing ladder and component vocabulary. Use the neighboring screen as the style reference. Name the primary and secondary visual emphasis and set concrete checks at the real viewport size. |

Before selection, compare each raster directly with the sibling and the four quoted design rules. Reject off-system directions, including any inherited from an earlier brief, and regenerate with a specific correction. In stage 2 reuse the documented components and tokens. In stage 3 compare desktop and narrow browser captures and inspect computed styles for the canvas, type roles, dividers, spacing and controls. Open design-system regressions block sign-off. Include the surface family and any remaining discrepancies in the review.

Judge the design twice. At thumbnail size, identify the first and second things that draw the eye. At native size, check whether the text, rows, chart and controls look sized for a working product. Compare the silhouette with an actual reference from the project or product domain when available. Flag concrete misses such as a small comparison dominating the primary task, repeated filled buttons forming the loudest shape, or every section enclosed in an identical panel. If both options pass the data checks but miss the intended hierarchy or look interchangeable, revise the composition and generate a corrected option. In stage 2, carry the selected proportions, typography and signature detail into the implementation. Compare the final browser capture to those decisions and document material drift.

Before generation, compare each emitted prompt with the stage 1 coverage checklist. Fill any missing applicable instruction and resolve conflicts for this surface. Inspect the rendered options at the intended size. Try answering the stated questions from each image. Check the chart against its source values, count visible rows, read the labels and locate the primary action. Record specific successes and misses in the notes. If an option invents data, draws a misleading chart or hides an essential action, correct the prompt and regenerate that option before selecting it. Choose the direction that best supports the task and state which concrete decisions will carry into stage 2. An already clean screen can retain its current direction. Reuse the decision across fix rounds. Use the browser retests to close findings.

Copy the generated rasters into the run's `directions/` folder. Give each a descriptive filename and prefix the chosen concept with `selected-` if one was chosen. Save the exact prompts, generation mode, choice and rationale in `directions/notes.md`. If generation is unavailable, record the gap, continue the review, and report which visual comparisons remain unverified.

## 2. Fix the findings

Apply in-scope fixes, starting with high-impact causes and shared components. Use Unslop's ordered passes for visual work and Impeccable's craft guidance before editing UI. Preserve the intended workflow and factual content. Batch related changes, exercise affected consumers and add a focused regression test when existing coverage misses the failure. If the initial review is clean, make no edits and confirm it in stage 3.

## 3. Recheck and decide

Rebuild as needed. Repeat stage 1's checklist on the current implementation, using the same routes, states, data, viewport sizes and primary actions. Compare screenshots, rerun failed checks and exercise changed flows end to end. Run the relevant project suite. Reopen recurring IDs and assign new IDs to regressions. A finding stays open until its retest passes, including when verification is blocked.

Let **B** be the initial unique defect count and **O** the current open count including new findings. The default target is **O ≤ floor(B / 2)**, with zero open high or critical findings, zero open regressions introduced by this run, and completed applicable verification. Honor a user-specified reduction target. With B = 0, report a clean baseline only after confirmation, and omit the percentage.

If the target is missed, repeat all three stages on the outstanding findings and recheck the full scope in stage 3. Retain the original B. Stop when the target is met, or report **incomplete** if the remaining work is blocked or two consecutive rounds yield no net improvement and there is no concrete new fix to try. Respect checker-specific retry limits and report unresolved failures. A lower count alone cannot clear a failed required check.

Report baseline and per-round open counts, percentage reduction, severity, outstanding IDs, six-skill coverage and any gaps. Include the exact tests run, before/after evidence for the primary flow, and the gate result where applicable.

At the final recheck, replay the recorded capture settings and save a fresh screenshot for each original in `after/` under the same filename, including on a clean or incomplete run. Build the comparison gallery with `node "<skill-dir>/scripts/gallery.mjs" .deslop-reviews/<run>` from the project root. Open the gallery and verify that the images load and show the intended pairs. If a capture is blocked, show the available evidence and identify the missing view.

In the final review, **embed the before and after images inline** for the primary desktop and mobile views, label each pair with its screen and viewport, and say what changed. Use Markdown image syntax with absolute paths or the client's native image attachments. Link the generated `index.html` for every pair at full resolution. Include the gallery path in terminal output so the user can open it directly.

Show the generated options under **Creative directions**, label the chosen direction, and explain the choice in one sentence. Link the prompt notes. Keep the before/after slots exclusively for actual browser captures.

Unslop by Damir Sokolovsky is used under CC BY 4.0. [Original skill](https://heydamir.design/unslop)
