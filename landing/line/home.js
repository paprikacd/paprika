import { initAgents } from './agents.js';
import { initBreeze } from './breeze.js';
import { initCharts, initWallFilter } from './charts.js';
import { initCopy } from './copy.js';
import { initRollout } from './rollout.js';
import { initScenes } from './scene.js';
import { initTheme } from './theme.js';

const wall = document.querySelector('[data-chart-wall]');

initTheme();
initScenes();
initRollout();
initAgents();
initCopy();
initCharts(wall);
initWallFilter(wall, document.querySelector('[data-show-all]'));
initBreeze();
