// Puts the chart wall into the front page when the site is built: its controls and one empty tile for each chart type.
// wall.js lays the tiles out and has the console's own chart code draw in them.
import { FIRST, GROUPS, WALL } from './catalogue.mjs';

const stop = (id, name, total) => `<button type="button" class="wx-stop" aria-pressed="${id === 'all'}" data-wall-group="${id}">${name} <span>${total}</span></button>`;

const tile = ({ type, name, group, example, lanes, height }, index) => `<li class="wx-tile" data-chart="${type}" data-group="${group}" data-example="${example}" data-lanes="${lanes}" data-height="${height}"${index < FIRST ? '' : ' data-late'}>
<h4><button type="button" data-open-chart>${name}</button></h4>
<div class="wx-box" data-chart-box></div></li>`;

export function renderWall() {
  return `<div class="wx" data-chart-wall>
<div class="wx-bar js-only">
<div class="wx-stops" role="group" aria-label="Show charts for">
${[stop('all', 'All', WALL.length), ...GROUPS.map(({ id, name }) => stop(id, name, WALL.filter((chart) => chart.group === id).length))].join('\n')}
</div>
<div class="wx-looks" role="group" aria-label="Chart style" data-looks></div>
</div>
<ul class="wx-wall" data-wall>
${WALL.map(tile).join('\n')}
</ul>
</div>`;
}
