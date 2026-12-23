import { BOARDS } from './boards.js';
import { initCharts } from './charts.js';
import { initTheme } from './theme.js';
import { clock, formatValue, timelineMarkup, valueAt, when } from './timeline.js';

const main = document.querySelector('main');
const timeline = main.querySelector('[data-timeline]');
const stops = document.querySelectorAll('[data-board]');
const ranges = main.querySelectorAll('[data-range]');
let current = 0;
let at = null;
const options = { range: 1440, marks: true, compare: false };

// Writes the three readings at a point along the timeline, from 0 to 1, or now. The page is not drawn again for it.
function read(point) {
  at = point;
  const board = BOARDS[current];
  const ago = point === null ? 0 : (1 - point) * options.range;
  const cursor = timeline.querySelector('[data-cursor]');
  cursor.style.visibility = point === null ? 'hidden' : 'visible';
  cursor.style.left = `${(point ?? 0) * 100}%`;
  timeline.querySelectorAll('.dm-r').forEach((row, index) => {
    const signal = board.signals[index];
    row.querySelector('[data-value]').textContent = formatValue(valueAt(board, index, ago), signal.digits);
    let note = signal.note;
    if (point !== null) note = options.range <= 1440 ? `at ${clock(ago)}` : `${when(ago, options.range)}, ${clock(ago)}`;
    row.querySelector('[data-at]').textContent = note;
  });
}

function draw() {
  timeline.innerHTML = timelineMarkup(BOARDS[current], options);
  read(null);
}

function pick(index) {
  current = index;
  main.querySelector('[data-board-name]').textContent = BOARDS[index].name;
  main.querySelector('[data-board-say]').textContent = BOARDS[index].say;
  main.querySelectorAll('[data-board-charts]').forEach((grid) => { grid.hidden = Number(grid.dataset.boardCharts) !== index; });
  stops.forEach((stop, position) => {
    stop.classList.toggle('is-on', position === index);
    stop.setAttribute('aria-pressed', String(position === index));
  });
  draw();
}

const pointAt = (event) => {
  const box = timeline.querySelector('.dm-c').getBoundingClientRect();
  return event.clientX > box.left - 12 ? Math.min(1, Math.max(0, (event.clientX - box.left) / (box.width || 1))) : null;
};

initTheme();
initCharts(main);
stops.forEach((stop, index) => stop.addEventListener('click', () => {
  pick(index);
  history.replaceState(null, '', index ? `#${BOARDS[index].name.toLowerCase()}` : location.pathname + location.search);
}));
ranges.forEach((button) => button.addEventListener('click', () => {
  options.range = Number(button.dataset.range);
  ranges.forEach((other) => other.setAttribute('aria-pressed', String(other === button)));
  draw();
}));
for (const [name, selector] of [['marks', '[data-marks]'], ['compare', '[data-compare]']]) {
  const button = main.querySelector(selector);
  button.addEventListener('click', () => {
    options[name] = !options[name];
    button.setAttribute('aria-checked', String(options[name]));
    draw();
  });
}
timeline.addEventListener('pointermove', (event) => read(pointAt(event)));
timeline.addEventListener('pointerleave', () => read(null));
timeline.addEventListener('keydown', (event) => {
  const step = { ArrowLeft: -1, ArrowRight: 1 }[event.key];
  if (step) {
    event.preventDefault();
    read(Math.min(1, Math.max(0, (at ?? 1) + step / 48)));
  } else if (event.key === 'Escape') read(null);
});

const asked = BOARDS.findIndex((board) => board.name.toLowerCase() === location.hash.slice(1).toLowerCase());
if (asked > 0) pick(asked);
