import { initTheme, currentTheme } from './theme.js';
import { loadCharts } from './wall.js';

// The Insights demo: six example dashboards, one at a time, in the console's own viewer. The address keeps which one.
const DEMO = './demo/dashboard/insights/?example=1&dashboard=';

export function initBoards(load = loadCharts) {
  const main = document.querySelector('main');
  const live = main.querySelector('[data-live]');
  const stops = [...document.querySelectorAll('[data-board]')];
  let current = stops[0];
  let board = null;

  const pick = (stop) => {
    current = stop;
    main.querySelector('[data-board-name]').textContent = stop.textContent;
    main.querySelector('[data-board-say]').textContent = stop.dataset.say;
    main.querySelector('[data-board-open]').href = DEMO + stop.dataset.dashboard;
    for (const other of stops) other.setAttribute('aria-pressed', String(other === stop));
    board?.show({ id: stop.dataset.dashboard });
  };
  stops.forEach((stop, index) => stop.addEventListener('click', () => {
    pick(stop);
    history.replaceState(null, '', index ? `#${stop.dataset.board}` : location.pathname + location.search);
  }));
  const asked = stops.find((stop) => stop.dataset.board === location.hash.slice(1).toLowerCase());
  if (asked) pick(asked);

  return load().then((charts) => {
    live.replaceChildren();
    board = charts.mountDashboard(live, { id: current.dataset.dashboard, theme: currentTheme() });
    document.addEventListener('paprika:theme', () => board.show({ theme: currentTheme() }));
  }, () => {
    live.firstElementChild.textContent = 'The dashboard could not be loaded. Reload the page to try again.';
  });
}

initTheme();
initBoards();
