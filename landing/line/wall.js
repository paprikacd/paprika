// The chart wall. The tiles are in the page; the charts in them are the console's own widgets, drawn by the console's own
// code (line/charts/, built from ui/packages/insights/lab/src/wall) on the sample data of its example dashboards. That code
// loads when the reader comes near the wall, and each chart starts when its tile does.
import { currentTheme } from './theme.js';

const CHARTS = new URL('./charts/', import.meta.url);
const DEMO = './demo/dashboard/insights/?example=1&dashboard=';
const GAP = 12;
// The most a tile may grow to close the gap below it.
const STRETCH = 200;

// Masonry: each tile goes where it can hang highest, in lanes across and pixels down. Then every tile grows down to the
// one below it, so the wall has no holes.
export function pack(tiles, lanes = 3, gap = GAP) {
  const bottoms = new Array(lanes).fill(0);
  const placed = tiles.map(({ lanes: wish, height }) => {
    const width = Math.min(wish, lanes);
    let best = null;
    for (let x = 0; x + width <= lanes; x += 1) {
      const under = bottoms.slice(x, x + width);
      const y = Math.max(...under);
      const waste = under.reduce((sum, bottom) => sum + y - bottom, 0);
      if (!best || y < best.y || (y === best.y && waste < best.waste)) best = { x, y, waste };
    }
    bottoms.fill(best.y + height + gap, best.x, best.x + width);
    return { x: best.x, y: best.y, width, height };
  });
  const end = Math.max(0, ...bottoms);
  for (const tile of placed) {
    const below = placed.filter((other) => other.y >= tile.y + tile.height && other.x < tile.x + tile.width && tile.x < other.x + other.width);
    const floor = Math.min(end, ...below.map((other) => other.y));
    tile.height = Math.min(tile.height + STRETCH, floor - gap - tile.y);
  }
  return { tiles: placed, height: Math.max(0, end - gap) };
}

// How many lanes the wall has at a width.
export const lanesAt = (width) => (width >= 1000 ? 3 : width >= 620 ? 2 : 1);

const make = (tag, props = {}, ...children) => {
  const node = Object.assign(document.createElement(tag), props);
  node.append(...children);
  return node;
};

let loading;
// The console's chart code and its stylesheet, once for the page.
export function loadCharts() {
  loading ??= Promise.all([
    import(new URL('wall.js', CHARTS).href),
    new Promise((done, failed) => {
      document.head.append(make('link', { rel: 'stylesheet', href: new URL('style.css', CHARTS).href, onload: done, onerror: failed }));
    }),
  ]).then(([charts]) => charts);
  return loading;
}

const near = (margin, act) => {
  const observer = new IntersectionObserver((entries) => entries.filter((entry) => entry.isIntersecting).forEach(({ target }) => {
    observer.unobserve(target);
    act(target);
  }), { rootMargin: margin });
  return observer;
};

const chartOf = (tile) => ({ type: tile.dataset.chart, example: Number(tile.dataset.example) });
const nameOf = (tile) => tile.querySelector('[data-open-chart]').textContent;

// One chart, large: the same widget, live, with what it is good for, its other examples and its source.
function initLarge(root, tiles, charts, wall) {
  const part = (name) => dialog.querySelector(`[data-large="${name}"]`);
  const dialog = make('dialog', { className: 'wx-large' });
  dialog.setAttribute('aria-labelledby', 'wx-large-name');
  dialog.innerHTML = `<header><h2 class="pl-h2 pl-h2s" id="wx-large-name" data-large="name"></h2>
<div><button type="button" class="pl-icon-btn" data-large="back" aria-label="Previous chart"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M15 5l-7 7 7 7"></path></svg></button><button type="button" class="pl-icon-btn" data-large="next" aria-label="Next chart"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M9 5l7 7-7 7"></path></svg></button><button type="button" class="pl-icon-btn" data-large="close" aria-label="Close"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 5l14 14M19 5L5 19"></path></svg></button></div></header>
<div class="wx-large-in"><div class="wx-box" data-large="box"></div>
<aside><p class="pl-small" data-large="good"></p><p class="pl-small wx-needs" data-large="needs"></p>
<div class="wx-examples" role="group" aria-label="Examples" data-large="examples"></div>
<p class="pl-small">From the <a class="pl-doc" data-large="from"></a> dashboard, on sample data.</p>
<details><summary>Widget JSON</summary><pre class="pl-code" data-large="source"></pre></details></aside></div>`;
  root.append(dialog);
  let tile = null;

  const show = (chart) => {
    const about = charts.describe(chart);
    if (!about) return;
    part('name').textContent = nameOf(tile);
    part('good').textContent = about.goodFor;
    part('needs').textContent = about.needs;
    part('source').textContent = about.source;
    part('from').textContent = about.dashboard.title.replace(' · Sample', '');
    part('from').href = DEMO + encodeURIComponent(about.dashboard.id);
    part('examples').replaceChildren(...about.examples.map((title, example) => {
      const button = make('button', { type: 'button', textContent: title, onclick: () => show({ ...chart, example }) });
      button.setAttribute('aria-pressed', String(example === chart.example));
      return button;
    }));
    part('examples').hidden = about.examples.length < 2;
    wall.show(part('box'), chart);
  };
  const open = (next) => {
    tile = next;
    if (!dialog.open) dialog.showModal();
    show(chartOf(tile));
  };
  const step = (by) => {
    const shown = tiles.filter((other) => !other.hidden);
    open(shown[(shown.indexOf(tile) + by + shown.length) % shown.length]);
  };
  part('back').addEventListener('click', () => step(-1));
  part('next').addEventListener('click', () => step(1));
  part('close').addEventListener('click', () => dialog.close());
  dialog.addEventListener('click', (event) => { if (event.target === dialog) dialog.close(); });
  dialog.addEventListener('keydown', (event) => {
    // Inside a chart the arrow keys read its values.
    if (event.target.closest('.wx-box, pre') || !['ArrowLeft', 'ArrowRight'].includes(event.key)) return;
    event.preventDefault();
    step(event.key === 'ArrowRight' ? 1 : -1);
  });
  dialog.addEventListener('close', () => {
    wall.clear(part('box'));
    tile.querySelector('[data-open-chart]').focus({ preventScroll: true });
  });
  return open;
}

export function initWall(root = document.querySelector('[data-chart-wall]'), more = document.querySelector('[data-show-all]'), load = loadCharts) {
  if (!root) return;
  const list = root.querySelector('[data-wall]');
  const tiles = [...list.children];
  const stops = [...root.querySelectorAll('[data-wall-group]')];
  let group = 'all';
  let all = false;

  const lay = () => {
    const lanes = lanesAt(list.clientWidth);
    const shown = tiles.filter((tile) => !tile.hidden);
    const { tiles: places, height } = pack(shown.map((tile) => ({ lanes: Number(tile.dataset.lanes), height: Number(tile.dataset.height) })), lanes);
    list.style.setProperty('--lanes', lanes);
    list.style.height = `${height}px`;
    shown.forEach((tile, index) => {
      const { x, y, width, height: tall } = places[index];
      for (const [name, value] of [['--x', x], ['--w', width], ['--y', `${y}px`], ['--h', `${tall}px`]]) tile.style.setProperty(name, value);
    });
    list.classList.add('is-laid');
  };
  const filter = () => {
    for (const tile of tiles) tile.hidden = group === 'all' ? !all && 'late' in tile.dataset : tile.dataset.group !== group;
    for (const stop of stops) stop.setAttribute('aria-pressed', String(stop.dataset.wallGroup === group));
    if (more) more.hidden = all || group !== 'all';
    lay();
  };
  stops.forEach((stop) => stop.addEventListener('click', () => { group = stop.dataset.wallGroup; filter(); }));
  more?.addEventListener('click', () => {
    all = true;
    filter();
    tiles.find((tile) => 'late' in tile.dataset)?.querySelector('[data-open-chart]').focus({ preventScroll: true });
  });
  filter();
  addEventListener('resize', lay);

  let wanted = null;
  const start = () => load().then((charts) => {
    const wall = charts.mountWall({ theme: currentTheme() });
    document.addEventListener('paprika:theme', () => wall.setTheme(currentTheme()));
    const arrive = near('500px 0px', (tile) => {
      wall.show(tile.querySelector('[data-chart-box]'), chartOf(tile));
      tile.classList.add('is-live');
    });
    tiles.forEach((tile) => arrive.observe(tile));
    initLooks(root.querySelector('[data-looks]'), charts.looks, wall);
    const open = initLarge(root, tiles, charts, wall);
    list.addEventListener('click', (event) => {
      const button = event.target.closest('[data-open-chart]');
      if (button) open(button.closest('.wx-tile'));
    });
    if (wanted) open(wanted);
    root.dataset.ready = '';
  }, () => {
    list.before(make('p', { className: 'pl-small', textContent: 'The charts could not be loaded. Reload the page to try again.' }));
  });
  // A click before the charts are here is kept until they are.
  list.addEventListener('click', (event) => {
    if ('ready' in root.dataset) return;
    wanted = event.target.closest('[data-open-chart]')?.closest('.wx-tile') ?? wanted;
  });
  near('900px 0px', start).observe(root);
}

function initLooks(row, looks, wall) {
  const buttons = [{ id: '', label: 'As saved', colours: [] }, ...looks].map(({ id, label, colours }) => {
    const button = make('button', { type: 'button' }, ...colours.map((colour) => {
      const dot = make('i');
      dot.style.background = colour;
      return dot;
    }), label);
    button.dataset.look = id;
    button.setAttribute('aria-pressed', String(id === ''));
    button.addEventListener('click', () => {
      wall.setLook(id);
      buttons.forEach((other) => other.setAttribute('aria-pressed', String(other === button)));
    });
    return button;
  });
  row.replaceChildren(...buttons);
}
