// The demo's timeline as plain functions: the same moment reads the same at every range, in the build and in the browser.
export const RANGES = [
  { minutes: 60, name: 'the last hour' },
  { minutes: 360, name: 'the last 6 hours' },
  { minutes: 1440, name: 'the last day' },
  { minutes: 10080, name: 'the last week' },
];
const DAY = 1440;
const NOW = 18 * 60;
const POINTS = 240;

const smooth = (t) => t * t * (3 - 2 * t);
const mix = (a, b, t) => a + (b - a) * t;
const logistic = (x) => 1 / (1 + Math.exp(x));

function noise(seed) {
  const at = (step) => { const x = Math.sin(step * 127.1 + seed * 311.7) * 43758.5453; return x - Math.floor(x) - 0.5; };
  return (x, offset = 0) => { const step = Math.floor(x); return mix(at(step + offset), at(step + 1 + offset), smooth(x - step)); };
}

// One signal, `ago` minutes ago. Last week had the same daily shape, and neither of the two events.
export function valueAt(board, index, ago, { lastWeek = false } = {}) {
  const signal = board.signals[index];
  const wobble = noise(index * 7 + board.seed + (lastWeek ? 60 : 1));
  const quick = wobble(ago / 6);
  let value = signal.base + signal.swing * (0.9 * Math.sin((ago + 200) / DAY * 2 * Math.PI) + 0.9 * wobble(ago / 45, 900) + 0.7 * quick);
  if (!lastWeek) {
    const [first, second] = board.events.map((event) => event.ago);
    const gap = first - second;
    const up = logistic((ago - first + 8) / Math.max(5, gap * 0.05));
    const down = logistic((ago - second + 16) / Math.max(6, gap * 0.08));
    value += signal.bump * (up - down) * (0.86 + 0.28 * quick);
    if (board.stays) value += signal.bump * down * 0.9;
  }
  return Math.min(signal.top, Math.max(signal.floor ?? 0, value));
}

export function clock(ago) {
  const minute = (((NOW - ago) % DAY) + DAY) % DAY;
  return `${String(Math.floor(minute / 60)).padStart(2, '0')}:${String(Math.floor(minute % 60)).padStart(2, '0')}`;
}

export function when(ago, range) {
  if (range <= DAY) return clock(ago);
  const days = Math.floor((ago + DAY - NOW) / DAY);
  return ['today', 'yesterday'][days] ?? `${days} days ago`;
}

export const formatValue = (value, digits) => value.toLocaleString('en-US', { minimumFractionDigits: digits, maximumFractionDigits: digits });

const height = (signal, value) => (100 - (value - (signal.floor ?? 0)) / (signal.top - (signal.floor ?? 0)) * 100).toFixed(1);

function curve(board, index, range, options) {
  let path = '';
  for (let point = 0; point <= POINTS; point += 1) {
    const ago = (1 - point / POINTS) * range;
    path += `${point ? 'L' : 'M'}${(point / POINTS * 1000).toFixed(1)} ${height(board.signals[index], valueAt(board, index, ago, options))}`;
  }
  return path;
}

// Everything the timeline draws for one board, range and pair of switches.
export function timelineState(board, { range = DAY, marks = true, compare = false } = {}) {
  const events = !marks ? [] : board.events.filter((event) => event.ago < range).map((event, index) => {
    const crowded = range > 360 && index === 0 && (board.events[0].ago - board.events[1].ago) / range < 0.13;
    return { ...event, at: (1 - event.ago / range) * 100, time: range <= DAY ? clock(event.ago) : '', left: crowded };
  });
  const quiet = `Nothing changed in ${RANGES.find((choice) => choice.minutes === range).name}.`;
  return {
    events,
    ticks: [1, 0.75, 0.5, 0.25, 0].map((part) => (part ? when(part * range, range) : 'now')),
    say: !marks ? 'What changed is hidden.' : events.length ? '' : quiet,
    signals: board.signals.map((signal, index) => {
      const line = curve(board, index, range);
      return {
        line,
        fill: index === 0 ? `${line}L1000 100L0 100Z` : '',
        goal: signal.goal ? `M0 ${height(signal, signal.goal)}H1000` : '',
        lastWeek: compare ? curve(board, index, range, { lastWeek: true }) : '',
      };
    }),
  };
}

const escape = (text) => String(text).replace(/[&<>"]/g, (character) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' })[character]);
const stroke = (d, name) => (d ? `<path class="${name}" d="${d}"></path>` : '');

// The timeline's markup. It holds only our own sample data, and the build and the page both use it.
export function timelineMarkup(board, options) {
  const state = timelineState(board, options);
  const left = (event) => `style="left: ${event.at.toFixed(2)}%"`;
  const event = (item) => `<span class="dm-e${item.bad ? ' bad' : ''}${item.left ? ' rt' : ''}" ${left(item)}><b>${escape(item.name)}<em>${item.time}</em></b><i></i></span>`;
  const row = (signal, index) => {
    const drawn = state.signals[index];
    return `<div class="dm-r"><div class="dm-rh"><h2 class="pl-h3">${escape(signal.name)}</h2><p class="dm-v"><b data-value>${formatValue(valueAt(board, index, 0), signal.digits)}</b><span>${escape(signal.unit)}</span></p><p class="pl-small" data-at>${escape(signal.note)}</p></div>
<div class="dm-c"><svg viewBox="0 0 1000 100" preserveAspectRatio="none" role="img" aria-label="${escape(`${signal.name}: ${signal.note}`)}"><path class="dm-grid" d="M0 0.5H1000M0 50H1000"></path>${stroke(drawn.fill, 'dm-fill')}<path class="dm-base" d="M0 99.5H1000"></path>${stroke(drawn.goal, 'dm-goal')}${stroke(drawn.lastWeek, 'dm-was')}${stroke(drawn.line, 'dm-line-now')}</svg><span class="dm-y">${signal.top.toLocaleString('en-US')}</span></div></div>`;
  };
  return `<div class="dm-ax"><i class="dm-axl"></i><div class="dm-pl">${state.events.map(event).join('')}<span class="dm-now"></span></div></div>
<div class="dm-rows"><div class="dm-over" aria-hidden="true">${state.events.map((item) => `<i class="${item.bad ? 'bad' : ''}" ${left(item)}></i>`).join('')}<i class="dm-cur" data-cursor></i></div>
${board.signals.map(row).join('\n')}</div>
<div class="dm-x">${state.ticks.map((tick) => `<span>${tick}</span>`).join('')}</div>
<p class="dm-say pl-small" aria-live="polite">${state.say}</p>`;
}
