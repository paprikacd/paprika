// The drawings on the chart wall and on the demo's dashboards are already in the page. This changes their colours, opens
// one large, and reads out the value under the pointer.

// Colour looks: the series palette, and the ramp that the heatmaps use with it.
export const LOOKS = [
  { id: 'paprika', name: 'Paprika', ramp: 'paprika' },
  { id: 'ocean', name: 'Ocean', ramp: 'ocean' },
  { id: 'ember', name: 'Ember', ramp: 'thermal' },
  { id: 'forest', name: 'Forest', ramp: 'emerald' },
  { id: 'vivid', name: 'Vivid', ramp: 'plasma' },
  { id: 'mono', name: 'Mono', ramp: 'paprika' },
];

export const lookClass = (classes, look) => classes.replace(/\bpal-\w+/, `pal-${look.id}`).replace(/\brm-\w+/, `rm-${look.ramp}`);

const pad = (value) => String(value).padStart(2, '0');
const minutes = (clock) => { const [hour, minute] = clock.split(':'); return hour * 60 + Number(minute); };

export function shortNumber(value) {
  const size = Math.abs(value);
  if (size >= 100) return Math.round(value).toLocaleString('en-US');
  return String(size >= 10 ? Math.round(value) : Math.round(value * 100) / 100);
}

// What a chart with a time axis says at a point across it, from 0 to 1. Clock times are worked out between the labels.
export function readSeries(series, labels, at) {
  const last = series[0][2].length - 1;
  const index = Math.round(at * last);
  let title = labels[Math.round(at * (labels.length - 1))];
  if (/^\d\d:/.test(labels[0])) {
    const from = minutes(labels[0]);
    let to = minutes(labels.at(-1));
    if (to <= from) to += 1440;
    const now = Math.round(from + (to - from) * index / last) % 1440;
    title = `${pad(Math.floor(now / 60))}:${pad(now % 60)}`;
  }
  const rows = series.map(([name, unit, values]) => [name, values[index], unit]).sort((a, b) => b[1] - a[1]).slice(0, 6);
  return { title, rows: rows.map(([name, value, unit]) => [name, shortNumber(value) + unit]) };
}

function initTip(root, look) {
  const tip = document.createElement('div');
  tip.className = lookClass('cw-tip ck pal-paprika', look());
  tip.setAttribute('aria-hidden', 'true');
  root.append(tip);
  const parsed = new WeakMap();
  let shown = '';

  const seriesAt = (chart, x) => {
    const plot = chart.querySelector('[data-ser]');
    const box = plot?.getBoundingClientRect();
    return box && x >= box.left && x <= box.right ? plot : null;
  };
  const readingAt = (event) => {
    const chart = event.target.closest?.('.cw-b');
    if (!chart) return null;
    const mark = event.target.closest('[data-tip]');
    if (mark) {
      const [title, value = '', name = 'Now'] = mark.dataset.tip.split('|');
      return { title, rows: [[name, value]] };
    }
    const plot = event.target.closest('[data-ser]') ?? seriesAt(chart, event.clientX);
    if (!plot) return null;
    if (!parsed.has(plot)) parsed.set(plot, JSON.parse(plot.dataset.ser));
    const box = plot.getBoundingClientRect();
    return readSeries(parsed.get(plot), plot.dataset.t.split(','), Math.min(1, Math.max(0, (event.clientX - box.left) / (box.width || 1))));
  };
  const line = (...parts) => {
    const row = document.createElement('p');
    row.append(...parts);
    return row;
  };
  const cell = (tag, text) => Object.assign(document.createElement(tag), { textContent: text });

  const hide = () => { tip.style.visibility = 'hidden'; };
  const move = (event) => {
    const reading = readingAt(event);
    if (!reading) return hide();
    const key = JSON.stringify(reading);
    if (key !== shown) {
      shown = key;
      const title = line(reading.title);
      title.className = 'cw-tt';
      tip.replaceChildren(title, ...reading.rows.map(([name, value]) => line(cell('span', name), cell('b', value))));
    }
    const [width, height] = [220, 40 + reading.rows.length * 20];
    const right = event.clientX + 18 + width <= innerWidth;
    tip.style.left = `${Math.max(8, right ? event.clientX + 18 : event.clientX - width - 18)}px`;
    tip.style.top = `${Math.max(8, Math.min(innerHeight - height - 8, event.clientY + 16))}px`;
    tip.style.visibility = 'visible';
    return undefined;
  };
  root.addEventListener('pointermove', move);
  root.addEventListener('click', move);
  root.addEventListener('pointerleave', hide);
  addEventListener('scroll', hide, { passive: true });
  return { hide, tip };
}

const OPEN = 'M14 4h6v6M10 20H4v-6M20 4l-7 7M4 20l7-7';
const CLOSE = 'M5 5l14 14M19 5L5 19';

function initLarge(root, hideTip) {
  let open = null;
  const backdrop = Object.assign(document.createElement('div'), { className: 'cw-back', hidden: true });
  root.append(backdrop);

  const button = (tile) => tile.querySelector('[data-enlarge]');
  const mark = (tile, large) => {
    const card = tile.querySelector('.cw-a');
    card.classList.toggle('is-big', large);
    card.classList.toggle('cwn', !large && 'narrow' in tile.dataset);
    card.setAttribute('role', large ? 'dialog' : 'group');
    card.toggleAttribute('aria-modal', large);
    if (large) card.setAttribute('aria-modal', 'true');
    button(tile).setAttribute('aria-label', large ? `Close ${card.getAttribute('aria-label')}` : `Open ${card.getAttribute('aria-label')} large`);
    button(tile).querySelector('path').setAttribute('d', large ? CLOSE : OPEN);
  };
  const show = (tile) => {
    const before = open;
    if (before) mark(before, false);
    if (tile) mark(tile, true);
    open = tile;
    backdrop.hidden = !tile;
    hideTip();
    button(tile ?? before)?.focus({ preventScroll: true });
  };

  root.addEventListener('click', (event) => {
    const tile = event.target.closest('[data-enlarge]')?.closest('.cw-c');
    if (tile) show(tile === open ? null : tile);
  });
  backdrop.addEventListener('click', () => show(null));
  root.addEventListener('keydown', (event) => {
    if (!open) return;
    if (event.key === 'Escape') show(null);
    // The close button is the only control in there, so the keyboard stays on it.
    else if (event.key === 'Tab') event.preventDefault();
    else if (event.key === 'ArrowRight' || event.key === 'ArrowLeft') {
      event.preventDefault();
      const tiles = [...root.querySelectorAll('.cw-c')].filter((tile) => tile.offsetParent !== null || tile === open);
      const step = event.key === 'ArrowRight' ? 1 : tiles.length - 1;
      show(tiles[(tiles.indexOf(open) + step) % tiles.length]);
    }
  });
}

export function initCharts(root) {
  if (!root) return;
  let look = LOOKS[0];
  const { hide, tip } = initTip(root, () => look);
  initLarge(root, hide);
  const buttons = root.querySelectorAll('[data-look]');
  buttons.forEach((button) => button.addEventListener('click', () => {
    look = LOOKS.find((candidate) => candidate.id === button.dataset.look);
    for (const chart of root.querySelectorAll('.cw-b > .ck')) chart.className = lookClass(chart.className, look);
    tip.className = lookClass(tip.className, look);
    buttons.forEach((other) => other.setAttribute('aria-pressed', String(other === button)));
  }));
}

// The wall's own controls: one kind of chart at a time, and the ones past the first screen.
export function initWallFilter(root, more) {
  const grid = root?.querySelector('.cw-grid');
  if (!grid) return;
  const stops = root.querySelectorAll('[data-wall-group]');
  let all = false;
  stops.forEach((stop) => stop.addEventListener('click', () => {
    const group = stop.dataset.wallGroup;
    grid.dataset.view = group === 'all' && !all ? 'first' : 'all';
    for (const tile of grid.children) tile.hidden = group !== 'all' && tile.dataset.group !== group;
    stops.forEach((other) => {
      other.setAttribute('aria-pressed', String(other === stop));
      other.classList.toggle('is-on', other === stop);
    });
    if (more) more.hidden = all || group !== 'all';
  }));
  more?.addEventListener('click', () => {
    all = true;
    const next = [...grid.children].find((tile) => tile.offsetParent === null);
    grid.dataset.view = 'all';
    more.hidden = true;
    next?.querySelector('[data-enlarge]').focus({ preventScroll: true });
  });
}
