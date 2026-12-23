// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { CHART_TYPE_NOTES } from '../../src/chart-browser/chart-types';
import { lensRoutes } from '../src/lenses/lens-routes';

const landing = '../../../../landing';
const read = (name: string) => readFileSync(`${landing}/${name}`, 'utf8');
// The public site's modules are plain JavaScript without type declarations.
type Module = Record<string, (...args: unknown[]) => unknown>;
const line = (name: string): Promise<Module> => import(/* @vite-ignore */ resolve(landing, 'line', name));
const button = (scope: Element, name: string) =>
  [...scope.querySelectorAll('button')].find((item) => (item.getAttribute('aria-label') ?? item.textContent)?.trim() === name)!;

describe('public front page', () => {
  beforeEach(async () => {
    const { renderWall } = await line('render.mjs');
    document.body.innerHTML = read('index.html').replace('<!-- chart-wall:start -->', () => String(renderWall())).match(/<body[^>]*>([\s\S]*)<\/body>/)![1];
    const [{ initAgents }, { initCharts, initWallFilter }, { initRollout }, { initScenes }] = await Promise.all(
      ['agents.js', 'charts.js', 'rollout.js', 'scene.js'].map(line),
    );
    const wall = document.querySelector<HTMLElement>('[data-chart-wall]');
    initScenes();
    initRollout();
    initAgents();
    initCharts(wall);
    initWallFilter(wall, document.querySelector('[data-show-all]'));
  });
  afterEach(() => { document.body.innerHTML = ''; });

  it('hangs one drawing for every chart type the product has', () => {
    const shown = [...document.querySelectorAll<HTMLElement>('[data-chart]')].map((tile) => tile.dataset.chart!);
    expect(shown.sort()).toEqual(Object.keys(CHART_TYPE_NOTES).sort());
    expect(document.querySelector('[data-chart-count]')?.textContent).toBe(String(shown.length));
    expect(document.querySelectorAll('[data-chart] .ck > *').length).toBeGreaterThanOrEqual(shown.length);
  });

  it('filters the wall and changes its colours', () => {
    button(document.body, 'Kubernetes4').click();
    const visible = [...document.querySelectorAll<HTMLElement>('[data-chart]')].filter((tile) => !tile.hidden);
    expect(visible.length).toBe(4);
    expect(visible.every((tile) => tile.dataset.group === 'kubernetes')).toBe(true);
    document.querySelector<HTMLElement>('[data-look="ember"]')!.click();
    expect(document.querySelector('[data-chart] .ck')?.className).toContain('pal-ember');
  });

  it('opens a chart large and gives the keyboard its place back', () => {
    const open = document.querySelector<HTMLElement>('[data-enlarge]')!;
    open.click();
    expect(document.querySelectorAll('[role="dialog"]').length).toBe(1);
    expect(open.getAttribute('aria-label')).toMatch(/^Close /);
    open.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    expect(document.querySelectorAll('[role="dialog"]').length).toBe(0);
    expect(document.activeElement).toBe(open);
  });

  it('rolls back when errors spike, and starts over', () => {
    const rollouts = document.querySelector('#rollouts')!;
    button(rollouts, 'Errors spike').click();
    button(rollouts, 'Move to 10%').click();
    button(rollouts, 'Move to 25%').click();
    expect(rollouts.querySelector('[data-ro="share"]')?.textContent).toBe('0%');
    expect(rollouts.querySelector<HTMLElement>('[data-ro="advance"]')?.hidden).toBe(true);
    button(rollouts, 'Start again').click();
    expect(rollouts.querySelector<HTMLElement>('[data-ro="advance"]')?.hidden).toBe(false);
  });

  it('shows one state of a scene at a time', () => {
    const promotion = document.querySelector('#promotion')!;
    button(promotion, 'Approve for production').click();
    const states = [...promotion.querySelectorAll<HTMLElement>('[data-states]')].map((stage) => stage.dataset.state);
    expect(states).toEqual(['done', 'done', 'live']);
    expect([...promotion.querySelectorAll<HTMLElement>('[data-when]')].every((part) => part.hidden !== part.dataset.when!.includes('approved'))).toBe(true);
  });

  it('opens the gate only when the agent may change the fleet', () => {
    const agents = document.querySelector('#agents')!;
    expect(agents.querySelector('[data-trail]')?.textContent).not.toContain('rollback_release');
    button(agents, 'Change your fleet').click();
    expect(agents.querySelector<HTMLElement>('[data-gate]')?.dataset.gate).toBe('open');
    expect(agents.querySelector('[data-trail]')?.textContent).toContain('rollback_release');
  });
});

describe('gallery routes that the browser check opens', () => {
  it('exist in the gallery', () => {
    const list = read('verify-browser.mjs').match(/const showcaseRoutes = \[([^\]]+)\]/)![1];
    const routes = [...list.matchAll(/'([^']+)'/g)].map((match) => match[1]);
    const known = new Set(['charts', ...lensRoutes.map((lens) => lens.id)]);
    expect(routes.filter((route) => !known.has(route))).toEqual([]);
  });
});
