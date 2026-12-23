// Light or dark, one state for the whole page: <html data-theme>. The inline script in each page's head sets it
// before the first paint; this only switches it.
const KEY = 'pk-theme';

export const currentTheme = () => (document.documentElement.dataset.theme === 'dark' ? 'dark' : 'light');

function apply(theme) {
  document.documentElement.dataset.theme = theme;
  document.dispatchEvent(new CustomEvent('paprika:theme', { detail: { theme } }));
}

function label(button) {
  const next = currentTheme() === 'dark' ? 'Switch to light mode' : 'Switch to dark mode';
  button.setAttribute('aria-label', next);
  button.title = next;
}

// The new colours open out from the button, where the browser can do that and the reader has not asked for less motion.
function swap(button, theme) {
  const still = matchMedia('(prefers-reduced-motion: reduce)').matches;
  if (still || !document.startViewTransition) return apply(theme);
  const box = button.getBoundingClientRect();
  const x = box.left + box.width / 2;
  const y = box.top + box.height / 2;
  const reach = Math.hypot(Math.max(x, innerWidth - x), Math.max(y, innerHeight - y));
  document.startViewTransition(() => apply(theme)).ready.then(() => {
    document.documentElement.animate(
      { clipPath: [`circle(0px at ${x}px ${y}px)`, `circle(${reach}px at ${x}px ${y}px)`] },
      { duration: 760, easing: 'cubic-bezier(0.16, 1, 0.3, 1)', pseudoElement: '::view-transition-new(root)' },
    );
  }).catch(() => {});
}

export function initTheme() {
  for (const button of document.querySelectorAll('[data-theme-toggle]')) {
    label(button);
    button.addEventListener('click', () => {
      const next = currentTheme() === 'dark' ? 'light' : 'dark';
      try { localStorage.setItem(KEY, next); } catch { /* private window: the choice lasts for this page */ }
      swap(button, next);
    });
  }
  document.addEventListener('paprika:theme', () => document.querySelectorAll('[data-theme-toggle]').forEach(label));
}
