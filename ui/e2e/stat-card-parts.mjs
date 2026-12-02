// Shared by the stat suites. Every visible part of a stat card (reading, bar, extra rows, compact note, sparkline) must lie
// inside the card body and the reading's value must be whole. A part that does not fit is dropped by the card, so this check
// is what proves nothing is silently cut: an overflow-hidden body clips a part without any scrollbar.
import assert from "node:assert/strict";

/** Scrolls each tile into view and reads its stat body, its reading value and its visible parts. */
export async function measureStatCards(page, ids) {
  for (const id of ids) {
    const tile = page.locator(`[data-widget-id="${id}"]`);
    await tile.scrollIntoViewIfNeeded();
    await tile.locator("[data-metric-value]").first().waitFor({ timeout: 20_000 });
  }
  return page.evaluate(widgetIds => widgetIds.map(id => {
    const tile = document.querySelector(`[data-widget-id="${id}"]`);
    const rect = node => { const r = node.getBoundingClientRect(); return { left: r.left, right: r.right, top: r.top, bottom: r.bottom, width: r.width, height: r.height }; };
    const root = tile?.querySelector("[data-stat-density]");
    if (!root) return { id, density: null, body: null, value: null, parts: [] };
    // A part is visible when it has a drawn width; screen-reader-only text is a 1 px box by design.
    const visible = node => node && node.getBoundingClientRect().width > 2;
    const part = (name, node) => visible(node) ? { name, rect: rect(node) } : null;
    const parts = [
      part("reading", root.querySelector("[data-stat-reading]")),
      part("bar", root.querySelector("[data-stat-bar]")),
      part("extras", root.querySelector("[data-stat-extras]")),
      part("compact-note", root.querySelector("[data-stat-compact-note]")),
      part("sparkline", root.querySelector("[data-stat-sparkline]")),
    ].filter(Boolean);
    const value = root.querySelector("[data-metric-value]");
    return { id, density: root.dataset.statDensity, body: rect(root), tile: rect(tile), value: rect(value), parts };
  }), ids);
}

/** Asserts every visible part and the reading lie inside the card body, to within 1 px. */
export function assertStatPartsInsideBody(cards, label) {
  const inside = (inner, outer) => inner.left >= outer.left - 1 && inner.right <= outer.right + 1 && inner.top >= outer.top - 1 && inner.bottom <= outer.bottom + 1;
  for (const card of cards) {
    const where = `${label} ${card.id} (${card.density})`;
    assert.ok(card.body, `${where}: the card has no stat body`);
    assert.ok(card.value, `${where}: the reading value is missing`);
    assert.ok(inside(card.value, card.body), `${where}: the reading value is cut by the card body: ${JSON.stringify({ value: card.value, body: card.body })}`);
    for (const part of card.parts) {
      assert.ok(inside(part.rect, card.body), `${where}: ${part.name} is cut by the card body: ${JSON.stringify({ part: part.rect, body: card.body })}`);
    }
  }
}
