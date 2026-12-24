import { initAgents } from './agents.js';
import { initCopy } from './copy.js';
import { initFleet } from './fleet.js';
import { initRollout } from './rollout.js';
import { initScenes } from './scene.js';
import { initTheme } from './theme.js';
import { initWall } from './wall.js';

initTheme();
initScenes();
initRollout();
initAgents();
initCopy();
initFleet();
initWall();
