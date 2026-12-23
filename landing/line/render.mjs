// Draws the chart wall and the demo's dashboards into the pages when the site is built.
import { readFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { BOARDS } from './boards.js';
import { GROUPS, TYPES, WALL, typeOf } from './catalogue.mjs';
import { LOOKS } from './charts.js';
import { timelineMarkup } from './timeline.js';

const drawings = resolve(dirname(fileURLToPath(import.meta.url)), 'chart-drawings');
const FIRST = { desk: 14, phone: 7 };

const escape = (text) => text.replace(/[&<>"]/g, (character) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' })[character]);

function tile({ drawing, title, columns, height }, { heading, late = '' }) {
  const type = typeOf(drawing);
  const { name, group, look } = TYPES[type];
  const narrow = columns < 3;
  return `<div class="cw-c cw-s${columns} cw-k-${type}${late}" data-chart="${type}" data-group="${group}"${narrow ? ' data-narrow' : ''} style="--h: ${height}px; grid-row: span ${Math.floor((height + 110) / 10)}">
<article class="cw-a${narrow ? ' cwn' : ''}" role="group" aria-label="${escape(title)}"><header><${heading} class="cw-name">${escape(title)}</${heading}><span>${name}</span><button type="button" class="pl-icon-btn js-only" data-enlarge aria-label="Open ${escape(title)} large"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M14 4h6v6M10 20H4v-6M20 4l-7 7M4 20l7-7"></path></svg></button></header>
<div class="cw-b"><div class="ck pal-paprika ${look}">${readFileSync(resolve(drawings, `${drawing}.html`), 'utf8').trim()}</div></div></article></div>`;
}

const looks = `<div class="cw-looks js-only" role="group" aria-label="Chart colours">
${LOOKS.map((look, index) => `<button type="button" class="ck cw-sw pal-${look.id}" aria-pressed="${index === 0}" data-look="${look.id}"><i></i><i></i><i></i><i></i><span>${look.name}</span></button>`).join('\n')}
</div>`;

export function renderWall() {
  const count = (id) => WALL.filter((chart) => TYPES[typeOf(chart.drawing)].group === id).length;
  const stop = ({ id, name }, total) => `<button type="button" class="cw-stop${id === 'all' ? ' is-on' : ''}" aria-pressed="${id === 'all'}" data-wall-group="${id}"><i></i><b>${name}</b><span>${total}</span></button>`;
  const late = (index) => (index < FIRST.phone ? '' : index < FIRST.desk ? ' cw-late-phone' : ' cw-late');
  return `<div class="cw" data-chart-wall>
<div class="cw-line js-only" role="group" aria-label="Show charts for">
${[stop({ id: 'all', name: 'All' }, WALL.length), ...GROUPS.map((group) => stop(group, count(group.id)))].join('\n')}
</div>
${looks}
<div class="cw-grid" data-view="first">
${WALL.map((chart, index) => tile(chart, { heading: 'h4', late: late(index) })).join('\n')}
</div>
</div>`;
}

export const renderTimeline = () => timelineMarkup(BOARDS[0]);

export function renderBoards() {
  const board = ({ name, charts }, index) => `<div class="cw-grid" data-board-charts="${index}" role="group" aria-label="${name} charts"${index ? ' hidden' : ''}>
${charts.map((chart) => tile(chart, { heading: 'h2' })).join('\n')}
</div>`;
  return `${looks}\n${BOARDS.map(board).join('\n')}`;
}
