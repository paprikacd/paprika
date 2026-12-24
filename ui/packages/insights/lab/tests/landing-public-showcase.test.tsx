// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { CHART_TYPE_NOTES } from '../../src/chart-browser/chart-types';
import { lensRoutes } from '../src/lenses/lens-routes';
import { describe as describeChart, looks } from '../src/wall/wall';
import { sampleClient } from '../src/wall/dashboard';

const landing = '../../../../landing';
const read = (name: string) => readFileSync(`${landing}/${name}`, 'utf8');
// The public site's modules are plain JavaScript without type declarations.
type Module = Record<string, (...args: unknown[]) => unknown>;
const line = (name: string): Promise<Module> => import(/* @vite-ignore */ resolve(landing, 'line', name));
const button = (scope: Element, name: string) =>
  [...scope.querySelectorAll('button')].find((item) => (item.getAttribute('aria-label') ?? item.textContent)?.trim() === name)!;

describe('public front page', () => {
  // The page's side of the wall is under test here; the charts' side is the product's own code.
  const wall = { show: vi.fn(), clear: vi.fn(), setTheme: vi.fn(), setLook: vi.fn() };
  beforeEach(async () => {
    const { renderWall } = await line('render.mjs');
    document.body.innerHTML = read('index.html').replace('<!-- chart-wall:start -->', () => String(renderWall())).match(/<body[^>]*>([\s\S]*)<\/body>/)![1];
    const [{ initAgents }, { initRollout }, { initScenes }, { initWall }] = await Promise.all(
      ['agents.js', 'rollout.js', 'scene.js', 'wall.js'].map(line),
    );
    vi.clearAllMocks();
    vi.stubGlobal('IntersectionObserver', class {
      constructor(private readonly act: (entries: { isIntersecting: boolean; target: Element }[]) => void) {}
      observe(target: Element) { this.act([{ isIntersecting: true, target }]); }
      unobserve() {}
    });
    initScenes();
    initRollout();
    initAgents();
    initWall(document.querySelector('[data-chart-wall]'), document.querySelector('[data-show-all]'), async () => ({ mountWall: () => wall, describe: describeChart, looks }));
    await vi.waitFor(() => expect(document.querySelector<HTMLElement>('[data-chart-wall]')!.dataset.ready).toBe(''));
  });
  afterEach(() => { document.body.innerHTML = ''; vi.unstubAllGlobals(); });

  const tiles = () => [...document.querySelectorAll<HTMLElement>('[data-chart]')];

  it('hangs one live chart for every chart type the product has', () => {
    const shown = tiles().map((tile) => tile.dataset.chart!);
    expect([...shown].sort()).toEqual(Object.keys(CHART_TYPE_NOTES).sort());
    expect(document.querySelector('[data-chart-count]')?.textContent).toBe(String(shown.length));
    expect(wall.show).toHaveBeenCalledTimes(shown.length);
    for (const [, chart] of wall.show.mock.calls) expect(describeChart(chart), chart.type).toBeTruthy();
  });

  it('filters the wall, shows all of it and changes its look', () => {
    const visible = () => tiles().filter((tile) => !tile.hidden);
    expect(visible().length).toBeLessThan(tiles().length);
    button(document.body, 'Kubernetes 4').click();
    expect(visible().length).toBe(4);
    expect(visible().every((tile) => tile.dataset.group === 'kubernetes')).toBe(true);
    button(document.body, 'All 36').click();
    document.querySelector<HTMLElement>('[data-show-all]')!.click();
    expect(visible().length).toBe(tiles().length);
    document.querySelector<HTMLElement>(`[data-look="${looks[0].id}"]`)!.click();
    expect(wall.setLook).toHaveBeenLastCalledWith(looks[0].id);
  });

  it('opens a chart large, goes to the next one and gives the keyboard its place back', () => {
    const [first, second] = tiles().map((tile) => tile.querySelector<HTMLElement>('[data-open-chart]')!);
    const dialog = document.querySelector('dialog')!;
    first.click();
    expect(dialog.open).toBe(true);
    expect(dialog.querySelector('h2')?.textContent).toBe(first.textContent);
    expect(JSON.parse(dialog.querySelector('pre')!.textContent!)).toHaveProperty('title');
    button(dialog, 'Next chart').click();
    expect(dialog.querySelector('h2')?.textContent).toBe(second.textContent);
    button(dialog, 'Close').click();
    expect(dialog.open).toBe(false);
    expect(wall.clear).toHaveBeenCalled();
    expect(document.activeElement).toBe(second);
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
    expect(agents.querySelector('[data-gate-word]')?.textContent).toBe('open');
    expect(agents.querySelector('[data-trail]')?.textContent).toContain('rollback_release');
  });
});

describe('Insights demo page', () => {
  it('names only dashboards the example library has, and can read each one', async () => {
    const ids = [...read('insights.html').matchAll(/data-dashboard="([^"]+)"/g)].map((match) => match[1]);
    expect(ids.length).toBe(6);
    for (const id of ids) expect((await sampleClient.get(id)).dashboard.widgets.length).toBeGreaterThan(0);
    await expect(sampleClient.remove(ids[0])).rejects.toThrow(/only reads/);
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
