// The canary example. rolloutState is the whole of its logic: a kind of release and a step in, everything on screen out.
export const WEIGHTS = [0, 10, 25, 50, 100];
const LAST = WEIGHTS.length - 1;

// Where each kind of release stops: errors show once a quarter of the traffic is on it, an empty query fails at once.
const FAILS_AT = { healthy: Infinity, spike: 2, empty: 1 };

function stepAt(index, step, failed) {
  if (failed && index === step) return ['failed', 'rolled back'];
  if (index > step) return ['next', failed ? 'never reached' : 'to come'];
  if (index === 0) return [step === 0 ? 'live' : 'done', step === 0 ? 'ready' : 'before'];
  if (index === LAST) return ['live', 'promoted'];
  return index === step ? ['live', 'checks passing'] : ['done', 'passed'];
}

const QUERY = { ok: '5xx stays at or under 1% over 5m', spike: '5xx at 4.8%, the limit is 1% over 5m', empty: 'The query came back empty' };

function noteFor(example, step, failed) {
  if (failed && example === 'empty') return `Nothing answered the query at ${WEIGHTS[step]}%. No data isn't a pass, so all traffic went back to release 41.`;
  if (failed) return `The Prometheus check failed at ${WEIGHTS[step]}%, so all traffic went back to release 41. Nobody had to press anything.`;
  if (step === LAST) return 'Every check passed at every step. Release 42 now takes all the traffic.';
  if (step === 0) return 'Move it forward one step at a time and watch the checks.';
  return `All four checks pass at ${WEIGHTS[step]}%, so the canary is ready for more.`;
}

export function rolloutState(example, step) {
  const failed = step >= FAILS_AT[example];
  const share = failed ? 0 : WEIGHTS[step];
  const check = step === 0 ? ['pending', 'Waiting'] : ['healthy', 'Passing'];
  return {
    step,
    failed,
    share,
    steps: WEIGHTS.map((_, index) => stepAt(index, step, failed)),
    shares: WEIGHTS.map((weight, index) => (failed && index > step ? 0 : weight)),
    checks: { pods: check, http: check, restarts: check, query: failed ? ['failed', example === 'empty' ? 'No data' : 'Failed'] : check },
    query: failed ? QUERY[example] : QUERY.ok,
    note: noteFor(example, step, failed),
    next: failed || step === LAST ? null : WEIGHTS[step + 1],
  };
}

// The canary's share as the top edge of the poppies: five steps of the same width, each with a soft rise at its start.
// It always has the same number of points, so one shape can ease into the next.
export function poppyEdge(shares) {
  const points = [];
  shares.forEach((share, index) => {
    const before = index ? shares[index - 1] : 0;
    for (let part = 0; part <= 8; part += 1) {
      const t = part / 8;
      const rise = t * t * (3 - 2 * t);
      points.push(`${(index * 20 + t * 5).toFixed(2)}% ${(100 - (before + (share - before) * rise)).toFixed(2)}%`);
    }
  });
  return `polygon(${[...points, `100% ${100 - shares.at(-1)}%`, '100% 100%', '0% 100%'].join(', ')})`;
}

export function initRollout() {
  const root = document.querySelector('[data-rollout]');
  if (!root) return;
  const part = (name) => root.querySelector(`[data-ro="${name}"]`);
  const steps = root.querySelectorAll('.pl-step');
  let example = 'healthy';
  let step = 2;

  const draw = () => {
    const state = rolloutState(example, step);
    const tagAt = Math.max(step, 1);
    part('share').textContent = `${state.share}%`;
    part('share-word').textContent = state.failed ? 'of traffic, after the rollback' : 'of traffic is on the canary';
    state.steps.forEach(([name, word], index) => {
      steps[index].dataset.state = name;
      steps[index].querySelector('.pl-step-word').textContent = word;
    });
    part('poppies').style.clipPath = poppyEdge(state.shares);
    part('ahead').style.left = state.failed ? '100%' : `${(step + 1) * 20}%`;
    part('tag').classList.toggle('is-off', step === 0);
    part('tag').style.left = `${tagAt * 20 + (tagAt === LAST ? 0 : 5)}%`;
    part('tag').style.bottom = `${Math.min(state.shares[tagAt], 88)}%`;
    part('note').textContent = state.note;
    part('query').textContent = state.query;
    for (const [name, [status, word]] of Object.entries(state.checks)) {
      const pill = root.querySelector(`[data-ro-check="${name}"]`);
      pill.dataset.status = status;
      pill.textContent = word;
    }
    const advance = part('advance');
    const hadFocus = document.activeElement === advance;
    advance.hidden = state.next === null;
    if (state.next !== null) advance.textContent = `Move to ${state.next}%`;
    else if (hadFocus) part('restart').focus({ preventScroll: true });
    root.querySelectorAll('[data-ro-example]').forEach((button) => button.setAttribute('aria-pressed', String(button.dataset.roExample === example)));
  };

  part('advance').addEventListener('click', () => { step = Math.min(step + 1, LAST); draw(); });
  part('restart').addEventListener('click', () => { step = 0; draw(); });
  root.querySelectorAll('[data-ro-example]').forEach((button) => button.addEventListener('click', () => {
    example = button.dataset.roExample;
    step = 0;
    draw();
  }));
}
