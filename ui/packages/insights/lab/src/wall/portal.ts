import gammaTheme from '@insights/gamma/gamma-theme.module.css';

/**
 * Where a chart on the page puts its tooltips and menus: in the open dialog that holds it, or else in the page's body.
 * They read the theme from this node.
 */
export function portalFor(box: HTMLElement, theme: 'light' | 'dark'): HTMLElement {
  const host = box.closest('dialog') ?? document.body;
  let portal = host.querySelector<HTMLElement>(':scope > [data-chart-portal]');
  if (!portal) {
    portal = document.createElement('div');
    portal.dataset.chartPortal = '';
    portal.dataset.chartScope = '';
    portal.className = gammaTheme.scope;
    host.append(portal);
  }
  portal.dataset.insightsTheme = theme;
  return portal;
}
