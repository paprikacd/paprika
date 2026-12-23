// A scene is a part of the page with a few named states, all of them already in the markup:
//   <section data-scene="clean">           the state it is in
//   <button data-set-scene="fail">         goes to a state, and is pressed while it is there
//   <p data-when="clean fail">             shows in those states only
//   <div data-states="clean:done fail:next">  gets data-state for each one
const words = (value) => value.split(/\s+/).filter(Boolean);

export function setScene(scene, name) {
  const mine = (selector) => [...scene.querySelectorAll(selector)].filter((node) => node.closest('[data-scene]') === scene);
  scene.dataset.scene = name;
  for (const node of mine('[data-when]')) node.toggleAttribute('hidden', !words(node.dataset.when).includes(name));
  for (const node of mine('[data-states]')) {
    const state = words(node.dataset.states).map((pair) => pair.split(':')).find(([key]) => key === name);
    if (state) node.dataset.state = state[1];
  }
  for (const button of mine('[data-set-scene]')) {
    if (button.hasAttribute('aria-pressed')) button.setAttribute('aria-pressed', String(button.dataset.setScene === name));
  }
}

export function initScenes(root = document) {
  for (const scene of root.querySelectorAll('[data-scene]')) {
    scene.addEventListener('click', (event) => {
      const button = event.target.closest('[data-set-scene]');
      if (!button || button.closest('[data-scene]') !== scene) return;
      setScene(scene, button.dataset.setScene);
      // The button that was pressed may have gone. Leave the keyboard on the one that took its place.
      if (button.closest('[hidden]')) scene.querySelector(':not([hidden]) > [data-set-scene]')?.focus({ preventScroll: true });
    });
  }
}
