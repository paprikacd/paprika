import { steer } from './fleet.js';

// The agent example: four switches, the gate in the picture, and what the agent can then find out and do.
const DEFAULTS = { fleet: true, act: false, signals: true, boards: true };

export function trailFor({ fleet, act, signals, boards }) {
  if (!signals) return [{ tool: 'query_metrics', text: 'Refused. You have not let it read your signals.', bad: true }];
  return [
    { tool: 'list_alert_instances', text: 'p99 latency has been over its goal since 10:44.' },
    { tool: 'query_traces', text: 'Requests are queueing for a database connection, 12.4% against a 2.0% limit.' },
    fleet
      ? { tool: 'get_rollout', text: 'Release 42 began at 10:41, three minutes before.' }
      : { tool: 'list_events', text: 'Something shipped at 10:41. It can\'t see what, because it can\'t see your fleet.' },
    boards
      ? { tool: 'patch_dashboard', text: 'Added connection wait time next to latency on Service health.' }
      : { tool: 'get_dashboard', text: 'Service health shows the same bend. Connection wait time isn\'t on it.' },
    act
      ? { tool: 'rollback_release', text: 'Waiting for your second yes. It covers going back to release 41, and nothing else.' }
      : { tool: 'Answer', text: fleet ? 'I would go back to release 41. That one is yours to press.' : 'I would undo what shipped at 10:41. That one is yours to press.' },
  ];
}

export const gateFor = (act) => (act
  ? { word: 'open', note: 'It can sync, approve and promote as you, with your own access and no more. A rollback still waits for a second yes from you.' }
  : { word: 'shut', note: 'It can look at everything you can see. The line stops at the gate until you open it.' });

function trailItem({ tool, text, bad }) {
  const item = document.createElement('li');
  if (bad) item.className = 'is-bad';
  for (const [name, words] of [['pl-talk-dot', ''], ['pl-mono', tool], ['pl-talk-text', text]]) {
    const part = document.createElement('span');
    part.className = name;
    part.textContent = words;
    item.append(part);
  }
  item.firstChild.setAttribute('aria-hidden', 'true');
  return item;
}

export function initAgents() {
  const root = document.querySelector('[data-agent]');
  if (!root) return;
  const scopes = { ...DEFAULTS };
  const trail = root.querySelector('[data-trail]');

  const draw = () => {
    for (const card of root.querySelectorAll('[data-scope]')) {
      const on = scopes[card.dataset.scope];
      card.classList.toggle('is-on', on);
      card.querySelector('[role="switch"]').setAttribute('aria-checked', String(on));
      card.querySelector('[role="switch"] span').textContent = on ? 'Allowed' : 'Off';
    }
    const gate = gateFor(scopes.act);
    steer('gate', { open: scopes.act ? 1 : 0 });
    root.querySelector('[data-gate-word]').textContent = gate.word;
    root.querySelector('[data-gate-note]').textContent = gate.note;
    root.querySelectorAll('[data-set-gate]').forEach((button) => button.setAttribute('aria-pressed', String(button.dataset.setGate === gate.word)));
    trail.replaceChildren(trail.firstElementChild, ...trailFor(scopes).map(trailItem));
  };

  root.addEventListener('click', (event) => {
    const button = event.target.closest('button');
    const card = button?.closest('[data-scope]');
    if (card) scopes[card.dataset.scope] = !scopes[card.dataset.scope];
    else if (button?.dataset.setGate) scopes.act = button.dataset.setGate === 'open';
    else return;
    draw();
  });
}
