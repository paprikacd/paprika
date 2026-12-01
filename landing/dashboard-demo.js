(() => {
  'use strict';

  const iframe = document.querySelector('#dashboard-demo-frame');
  const links = Array.from(document.querySelectorAll('[data-demo-dashboard], [data-demo-view]'));
  const openLinks = document.querySelectorAll('[data-demo-open], [data-demo-open-mobile]');
  const caption = document.querySelector('[data-demo-caption]');
  const fallback = document.querySelector('[data-demo-fallback]');
  if (!iframe || !links.length || !caption) return;

  // The console is about 7 MB of application. It loads only when this script runs and the chapter is near the viewport,
  // never from the markup: a browser without JavaScript would fetch it and could not run it.
  function load(href) {
    if (fallback) fallback.hidden = true;
    if (iframe.src !== href) iframe.src = href;
  }
  function loadFirst() {
    if (!iframe.src && iframe.dataset.src) load(new URL(iframe.dataset.src, document.baseURI).href);
  }
  if ('IntersectionObserver' in window) {
    const near = new IntersectionObserver((entries) => {
      if (!entries.some((entry) => entry.isIntersecting)) return;
      near.disconnect();
      loadFirst();
    }, { rootMargin: '600px 0px' });
    near.observe(iframe.parentElement);
  } else loadFirst();

  // The landing owns navigation; the demo console owns rendering and its sample data.
  // Every link is also a plain deep link, so it works with JavaScript off or in a new tab.
  function activate(link) {
    // A link opens one dashboard, or the chart browser: every chart type, in place of the workspace.
    const id = link.dataset.demoDashboard;
    const view = link.dataset.demoView;
    if (view ? view !== 'charts' : !id || !/^[a-z][a-z0-9-]*$/.test(id)) return;
    const url = new URL('./demo/dashboard/insights/', document.baseURI);
    if (view) url.searchParams.set('view', view);
    else {
      url.searchParams.set('example', '1');
      url.searchParams.set('dashboard', id);
    }
    load(url.href);
    const name = (link.querySelector('span') || link).textContent.trim();
    iframe.title = 'Paprika Insights demo console: ' + name + ' (sample data)';
    for (const item of links) {
      if (view ? item.dataset.demoView === view : item.dataset.demoDashboard === id) item.setAttribute('aria-current', 'true');
      else item.removeAttribute('aria-current');
    }
    for (const item of openLinks) item.setAttribute('href', url.href);
    caption.textContent = link.dataset.demoDescription || 'An example dashboard on sample data.';
  }

  for (const link of links) {
    link.addEventListener('click', (event) => {
      if (event.button !== 0 || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
      event.preventDefault();
      activate(link);
      // A choice made in the list below the frame brings the frame back into view.
      if (!link.closest('.chart-showcase-tabs')) {
        const reduced = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
        iframe.scrollIntoView({ block: 'center', behavior: reduced ? 'auto' : 'smooth' });
      }
    });
  }
})();
