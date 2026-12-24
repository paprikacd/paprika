// Copy buttons: <button data-copy-target="id of the command" data-copy-feedback="id of the status line">
const copyStates = new WeakMap();
const feedbackStates = new WeakMap();

async function writeToClipboard(text) {
  if (navigator.clipboard && window.isSecureContext) {
    try {
      await navigator.clipboard.writeText(text);
      return;
    } catch {
      // Continue to the selection-based fallback when permission is denied.
    }
  }

  const previousFocus = document.activeElement;
  const textarea = document.createElement('textarea');
  textarea.value = text;
  textarea.setAttribute('readonly', '');
  textarea.style.position = 'fixed';
  textarea.style.opacity = '0';
  textarea.style.pointerEvents = 'none';
  document.body.appendChild(textarea);
  textarea.select();
  textarea.setSelectionRange(0, textarea.value.length);

  let copied = false;
  try {
    copied = document.execCommand('copy');
  } finally {
    const textareaHadFocus = document.activeElement === textarea;
    textarea.remove();
    if (textareaHadFocus && document.activeElement === document.body && previousFocus instanceof HTMLElement && previousFocus.isConnected) {
      previousFocus.focus({ preventScroll: true });
    }
  }
  if (!copied) throw new Error('Copy command was rejected');
}

function isCurrentCopy(button, state, feedback) {
  return copyStates.get(button) === state && feedbackStates.get(feedback) === state;
}

function announce(button, state, feedback, message) {
  feedback.textContent = '';
  requestAnimationFrame(() => {
    if (isCurrentCopy(button, state, feedback)) feedback.textContent = message;
  });
}

async function copy(button, defaultLabel) {
  const target = document.getElementById(button.dataset.copyTarget);
  const feedback = document.getElementById(button.dataset.copyFeedback);
  if (!target || !feedback) return;

  const previous = copyStates.get(button);
  if (previous?.timer) clearTimeout(previous.timer);
  const previousFeedback = feedbackStates.get(feedback);
  if (previousFeedback) {
    clearTimeout(previousFeedback.timer);
    previousFeedback.timer = null;
    previousFeedback.owner.textContent = previousFeedback.defaultLabel;
  }
  const state = { timer: null, owner: button, defaultLabel };
  copyStates.set(button, state);
  feedbackStates.set(feedback, state);
  feedback.textContent = '';

  try {
    await writeToClipboard(target.textContent.trim());
    if (!isCurrentCopy(button, state, feedback)) return;
    button.textContent = 'Copied';
    announce(button, state, feedback, 'Command copied.');
    const name = /^(mcp|observe)-/.test(button.dataset.copyTarget) ? 'mcp_copy' : 'code_copy';
    window.dispatchEvent(new CustomEvent('paprika:analytics', { detail: { name } }));
  } catch {
    if (!isCurrentCopy(button, state, feedback)) return;
    button.textContent = 'Try again';
    announce(button, state, feedback, 'Copy failed. Select the command text and copy it manually.');
  }

  state.timer = setTimeout(() => {
    if (!isCurrentCopy(button, state, feedback)) return;
    button.textContent = defaultLabel;
    feedback.textContent = '';
    state.timer = null;
  }, 1800);
}

export function initCopy() {
  for (const button of document.querySelectorAll('[data-copy-target]')) {
    const defaultLabel = button.textContent.trim();
    button.addEventListener('click', () => copy(button, defaultLabel));
  }
}
