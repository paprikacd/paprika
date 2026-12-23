// The pictures are stills. Where the browser can, a small shader draws the same picture and lets a slow breeze lean the
// wheat or drift the mist: <div data-breeze="field" data-horizon="0.31"> holding the two stills and an empty canvas.
// Any failure, or a wish for less motion, leaves the canvas out of sight and the still in place.
import { currentTheme } from './theme.js';

const MODES = { field: 0, mist: 2, near: 3 };
const VERTEX = 'attribute vec2 p; varying vec2 v; void main() { v = vec2(p.x * 0.5 + 0.5, 0.5 - p.y * 0.5); gl_Position = vec4(p, 0.0, 1.0); }';
const FRAGMENT = `
precision highp float;
varying vec2 v;
uniform sampler2D tex;
uniform vec4 crop;
uniform float time, hz, mode, ease;
float hash(vec2 p) { p = fract(p * vec2(123.34, 456.21)); p += dot(p, p + 45.32); return fract(p.x * p.y); }
float noise(vec2 p) {
  vec2 i = floor(p), f = fract(p); f = f * f * (3.0 - 2.0 * f);
  return mix(mix(hash(i), hash(i + vec2(1.0, 0.0)), f.x), mix(hash(i + vec2(0.0, 1.0)), hash(i + vec2(1.0, 1.0)), f.x), f.y);
}
float fbm(vec2 p) { return noise(p) * 0.6 + noise(p * 2.1 + 7.3) * 0.28 + noise(p * 4.3 + 1.7) * 0.12; }
void main() {
  vec2 uv = crop.xy + v * crop.zw;
  float below = smoothstep(hz, hz + 0.10, uv.y);
  float depth = max(uv.y - hz, 0.0) + 0.05;
  vec2 g = vec2((uv.x - 0.5) / depth, 0.34 / depth);
  vec2 d = vec2(0.0);
  float light = 0.0;
  if (mode < 0.5 || mode > 2.5) {
    float near = mode > 2.5 ? 0.32 : 1.0;
    float gust = fbm(vec2(g.x * 0.55 - time * 0.16, g.y * 0.9 + time * 0.03)) - 0.47;
    float flutter = sin(uv.x * 190.0 + uv.y * 90.0 + time * 1.7) * 0.5 + sin(uv.x * 83.0 - time * 1.1) * 0.5;
    d.x = near * below * depth * (gust * 0.030 + flutter * max(gust, 0.0) * 0.006);
    d.y = near * below * depth * max(gust, 0.0) * 0.008;
    light = below * gust * (mode > 2.5 ? 0.2 : 0.34);
  } else {
    float m = fbm(vec2(uv.x * 2.6 - time * 0.022, uv.y * 7.0)) - 0.47;
    d.x = m * 0.0035 * below;
    light = m * 0.16 * below;
  }
  vec3 c = texture2D(tex, uv + d * ease).rgb;
  gl_FragColor = vec4(c * (1.0 + light * ease), 1.0);
}
`;
const UNIFORMS = ['crop', 'time', 'hz', 'mode', 'ease'];

// The part of the picture that object-fit: cover would show, as [x, y, width, height] from 0 to 1.
export function coverCrop(boxWidth, boxHeight, imageWidth, imageHeight, atX = 0.5, atY = 0.5) {
  const scale = Math.max(boxWidth / imageWidth, boxHeight / imageHeight);
  const width = boxWidth / (imageWidth * scale);
  const height = boxHeight / (imageHeight * scale);
  return [(1 - width) * atX, (1 - height) * atY, width, height];
}

function compile(gl) {
  const program = gl.createProgram();
  for (const [type, source] of [[gl.VERTEX_SHADER, VERTEX], [gl.FRAGMENT_SHADER, FRAGMENT]]) {
    const shader = gl.createShader(type);
    gl.shaderSource(shader, source);
    gl.compileShader(shader);
    if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) return null;
    gl.attachShader(program, shader);
  }
  gl.linkProgram(program);
  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) return null;
  gl.bindBuffer(gl.ARRAY_BUFFER, gl.createBuffer());
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 3, -1, -1, 3]), gl.STATIC_DRAW);
  const position = gl.getAttribLocation(program, 'p');
  gl.enableVertexAttribArray(position);
  gl.vertexAttribPointer(position, 2, gl.FLOAT, false, 0, 0);
  gl.useProgram(program);
  return Object.fromEntries(UNIFORMS.map((name) => [name, gl.getUniformLocation(program, name)]));
}

class Breeze {
  constructor(box) {
    this.box = box;
    this.canvas = box.querySelector('canvas');
    this.mode = MODES[box.dataset.breeze] ?? 0;
    this.horizon = Number(box.dataset.horizon ?? 0.6);
    this.seen = false;
    this.observer = new IntersectionObserver((entries) => {
      this.seen = entries.at(-1).isIntersecting;
      if (this.seen) this.run();
    }, { rootMargin: '80px' });
  }

  start() {
    this.image = this.box.querySelector(currentTheme() === 'dark' ? '.pl-n' : '.pl-d');
    this.ready = false;
    this.observer.observe(this.box);
  }

  stop() {
    this.observer.disconnect();
    this.seen = false;
    this.image = null;
    this.canvas.classList.remove('is-on');
    cancelAnimationFrame(this.frame);
    this.frame = 0;
  }

  async load() {
    const image = this.image;
    if (this.loading === image) return;
    this.loading = image;
    try {
      const bitmap = await createImageBitmap(await (await fetch(image.currentSrc || image.src)).blob());
      if (this.image !== image || !this.paint(bitmap)) return;
      this.ready = true;
      this.began = performance.now();
      if (this.seen) this.run();
    } catch { /* the still stays */ } finally {
      this.loading = null;
    }
  }

  paint(bitmap) {
    this.gl ??= this.canvas.getContext('webgl', { alpha: false, antialias: false, powerPreference: 'low-power' });
    const { gl } = this;
    if (!gl) return false;
    this.at ??= compile(gl);
    if (!this.at) return false;
    this.size = [bitmap.width, bitmap.height];
    this.texture ??= gl.createTexture();
    gl.bindTexture(gl.TEXTURE_2D, this.texture);
    for (const wrap of [gl.TEXTURE_WRAP_S, gl.TEXTURE_WRAP_T]) gl.texParameteri(gl.TEXTURE_2D, wrap, gl.CLAMP_TO_EDGE);
    for (const filter of [gl.TEXTURE_MIN_FILTER, gl.TEXTURE_MAG_FILTER]) gl.texParameteri(gl.TEXTURE_2D, filter, gl.LINEAR);
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGB, gl.RGB, gl.UNSIGNED_BYTE, bitmap);
    return !gl.getError();
  }

  run() {
    if (this.frame || !this.image) return;
    if (!this.ready) {
      this.load();
      return;
    }
    let last = 0;
    const tick = (now) => {
      this.frame = 0;
      if (!this.seen || !this.image) return;
      if (now - last >= 32) {
        last = now;
        this.draw(Math.max(0, now - this.began) / 1000);
        this.canvas.classList.add('is-on');
      }
      this.frame = requestAnimationFrame(tick);
    };
    this.frame = requestAnimationFrame(tick);
  }

  draw(seconds) {
    const { gl, at, canvas } = this;
    const [boxWidth, boxHeight] = [canvas.clientWidth, canvas.clientHeight];
    if (!boxWidth || !boxHeight) return;
    const density = Math.min(devicePixelRatio || 1, 1.5, 2200 / boxWidth);
    const [width, height] = [Math.round(boxWidth * density), Math.round(boxHeight * density)];
    if (canvas.width !== width || canvas.height !== height) Object.assign(canvas, { width, height });
    const [x, y] = getComputedStyle(this.image).objectPosition.split(' ').map((part) => parseFloat(part) / 100);
    const crop = 'fill' in this.box.dataset ? [0, 0, 1, 1] : coverCrop(boxWidth, boxHeight, ...this.size, x, y);
    gl.viewport(0, 0, width, height);
    gl.uniform4f(at.crop, ...crop);
    gl.uniform1f(at.time, seconds);
    gl.uniform1f(at.hz, this.horizon);
    gl.uniform1f(at.mode, this.mode);
    gl.uniform1f(at.ease, Math.min(1, seconds / 4));
    gl.drawArrays(gl.TRIANGLES, 0, 3);
  }
}

export function initBreeze() {
  if (typeof IntersectionObserver === 'undefined' || typeof createImageBitmap === 'undefined') return;
  const breezes = [...document.querySelectorAll('[data-breeze]')].map((box) => new Breeze(box));
  const still = matchMedia('(prefers-reduced-motion: reduce)');
  const restart = () => breezes.forEach((breeze) => {
    breeze.stop();
    if (!still.matches) breeze.start();
  });
  still.addEventListener('change', restart);
  document.addEventListener('paprika:theme', restart);
  restart();
}
