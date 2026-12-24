// The fleet: a field of blocks, one for each workload, with the release route cut through it. A slow current of light
// moves over the blocks, the way wind moves over grass. <div data-fleet="route"> gets a canvas where the browser has
// WebGL 2, and a still picture of the same scene where it has not, or while the first frame is on its way. The stills
// come from this file too: hack/render-landing-fleet.py draws every scene with these shaders.
import { currentTheme } from './theme.js';

// `size` is the picture on a 1440 or a 390 wide page. Distances are in blocks: x runs across, z away from the reader. A route is drawn on the picture, in thousandths of its
// width and height, and laid on the ground from there, so it meets the page's own line at the edge. `live` is how far
// along the route the release is now, and `spread` how far around it the new release already runs.
export const SCENES = {
  // The top of the page: a commit on its way to production.
  route: {
    size: [1440, 560], blocks: [170, 120], from: [-70, -14], eye: [-13, 17.5, -17], look: [1, 0, 12], lens: 36, far: 104, relief: 7,
    routes: [[[33, 1040], [36, 960], [58, 880], [120, 812], [229, 768], [380, 732], [538, 672], [700, 604], [822, 520], [866, 430], [822, 352], [716, 296], [606, 246], [560, 200], [600, 164], [690, 140], [780, 122]]],
    live: 0.6, spread: 8,
    phone: {
      size: [390, 424], blocks: [90, 90], from: [-34, -12], eye: [-3, 19, -16], look: [2.5, 0, 6], lens: 46,
      routes: [[[62, 1040], [64, 900], [80, 760], [150, 640], [290, 560], [470, 512], [660, 460], [840, 392], [900, 316], [800, 248], [610, 208], [440, 172], [420, 136], [560, 110], [700, 98]]],
      live: 0.62, spread: 6,
    },
  },
  // Pipelines, from above: the steps' tracks are channels between the blocks.
  board: {
    // Drawn 2560 wide for a 1440 wide page, so that it also fills a wide screen. The tracks stand where the page draws them.
    size: [2560, 680], blocks: [156, 44], from: [-78, -21], eye: [0, 40, -9], look: [0, 0, 0], lens: 46, far: 400, relief: 2.6, cut: 0.9, slope: 4, ribbon: false,
    routes: [
      [[213, 515], [317, 515]], [[317, 515], [339, 500], [357, 388], [371, 278], [391, 262], [535, 262]], [[317, 515], [339, 530], [357, 640], [371, 752], [391, 768], [535, 768]],
      [[535, 262], [555, 278], [573, 388], [588, 500], [609, 515], [960, 515]], [[535, 768], [555, 752], [573, 640], [588, 530], [609, 515]],
    ],
    phone: {
      size: [390, 640], blocks: [30, 48], from: [-15, -24], eye: [0, 40, -9], look: [0, 0, 0], lens: 50, slope: 3,
      routes: [[[56, -10], [56, 1010]], [[56, 187], [70, 240], [300, 290], [548, 340], [548, 437], [530, 500], [300, 550], [70, 590], [56, 625]]],
    },
  },
  // Rollouts: five steps side by side. The lit blocks are the canary's share of the traffic at each one.
  share: {
    size: [1440, 420], blocks: [150, 44], from: [-75, -22], eye: [0, 170, -210], look: [0, 0, 0], lens: 5.6, far: 4000, relief: 0, zones: [94.4, 1000], share: [0, 0.1, 0.25, -1, -1],
    phone: { size: [390, 300], blocks: [50, 64], from: [-25, -32], eye: [0, 170, -210], look: [0, 0, 0], lens: 7.4, zones: [133, 1000] },
  },
  // Agents: a wall across the route. Its gate goes down when the agent may change things.
  gate: {
    size: [1440, 620], blocks: [150, 96], from: [-75, -9], eye: [0, 13, -17], look: [0, 1.2, 12], lens: 38, far: 96, relief: 6, wall: [17, 5.6, 2.2],
    routes: [[[36, 1030], [40, 960], [66, 900], [130, 858], [260, 838], [390, 800], [470, 720], [496, 620], [500, 520], [500, 440], [500, 360], [500, 300], [500, 250], [500, 215]]],
    live: 0.5, spread: 0,
    phone: {
      size: [390, 420], blocks: [80, 90], from: [-40, -10], eye: [0, 16, -17], look: [0, 0.4, 9], lens: 50,
      routes: [[[56, 1030], [58, 960], [80, 900], [140, 858], [264, 838], [390, 800], [470, 720], [496, 620], [500, 520], [500, 440], [500, 360], [500, 300], [500, 250], [500, 215]]],
    },
  },
  // The foot of the page: the line comes in, and everything around it runs the new release.
  home: {
    size: [1440, 640], blocks: [160, 110], from: [-84, -12], eye: [10, 15, -16], look: [-2, 0, 12], lens: 36, far: 100, relief: 7,
    routes: [[[33, -40], [34, 60], [35, 200], [38, 340], [52, 470], [110, 580], [230, 640], [400, 640], [560, 600], [690, 540], [760, 500]]],
    live: 1, spread: 13,
    phone: {
      size: [390, 420], blocks: [90, 90], from: [-46, -12], eye: [4, 19, -16], look: [-2, 0, 6], lens: 46, spread: 8,
      routes: [[[56, -40], [56, 60], [57, 200], [61, 340], [74, 470], [126, 580], [236, 640], [400, 640], [560, 600], [690, 540], [760, 500]]],
    },
  },
};
const PALETTES = {
  light: { page: '#F7F7F5', top: '#FFFFFF', side: '#D3D6D8', edge: '#A9AEB4', glint: '#3E6E99', live: '#E94B2E', line: '#0F1115' },
  dark: { page: '#0F1115', top: '#1C222A', side: '#0B0D11', edge: '#3D4955', glint: '#9DC1E4', live: '#F0603F', line: '#F2F1EE' },
};

export const VERTEX = `#version 300 es
precision highp float;
layout(location = 0) in vec3 corner;
layout(location = 1) in vec3 normal;
layout(location = 2) in vec2 toward;
uniform mat4 view;
uniform ivec2 blocks;
uniform vec2 origin;
uniform vec3 now;
uniform vec4 field;
uniform vec4 wall;
uniform vec2 zones;
uniform float time;
uniform float share[5];
out vec3 at;
flat out vec3 facing;
flat out vec4 state;
out float away;
out float beside;
float hash(vec2 p) { p = fract(p * vec2(123.34, 456.21)); p += dot(p, p + 45.32); return fract(p.x * p.y); }
float noise(vec2 p) {
  vec2 i = floor(p), f = fract(p); f = f * f * (3.0 - 2.0 * f);
  return mix(mix(hash(i), hash(i + vec2(1.0, 0.0)), f.x), mix(hash(i + vec2(0.0, 1.0)), hash(i + vec2(1.0, 1.0)), f.x), f.y);
}
float fbm(vec2 p) { return noise(p) * 0.62 + noise(p * 2.07 + 7.3) * 0.27 + noise(p * 4.3 + 1.7) * 0.11; }
void main() {
  ivec2 cell = ivec2(gl_InstanceID % blocks.x, gl_InstanceID / blocks.x);
  vec2 spot = origin + vec2(cell) + 0.5;
  float luck = hash(vec2(cell) + 3.7);
  float open = smoothstep(field.z, field.z + field.w, length(toward));
  float rise = fbm(spot * 0.085 + 11.0);
  float current = fbm(vec2(spot.x * 0.075 - time * 0.055, spot.y * 0.09 + time * 0.012) + 31.0);
  float swell = smoothstep(0.44, 0.74, current);
  float height = 0.1 + open * (field.x * 1.25 * rise * rise + swell * field.y) + min(open * 6.0, 1.0) * (0.12 + luck * 0.5);
  float lit = 0.0;
  if (zones.y > 0.0) {
    // Five steps: which one this block belongs to, and whether it runs the canary there. A share below 0 is still to come.
    float step5 = (spot.x - zones.x) / zones.y;
    int zone = clamp(int(floor(step5)), 0, 4);
    float edge5 = min(fract(step5), 1.0 - fract(step5)) * zones.y;
    float part = share[zone];
    float inside = step(0.0, step5) * step(0.75, edge5);
    lit = inside * smoothstep(-0.03, 0.03, part - luck) * step(0.0005, part);
    swell *= part < -0.5 || step5 < 0.0 ? 0.12 : 1.0;
    height = part < -0.5 || step5 < 0.0 ? 0.08 : inside * (0.55 + luck * 0.7 + swell * 0.8 + lit * 1.5) + 0.05;
  } else {
    float reach = distance(spot, now.xy) / max(now.z, 0.001);
    lit = step(reach, 1.0) * step(luck, (1.0 - reach) * 0.8 + 0.05) * step(0.002, open);
    height += lit * (0.35 + 0.9 * (1.0 - reach));
    float across = abs(spot.y - wall.x);
    if (wall.y > 0.0 && across < 1.1) {
      float gate = 1.0 - smoothstep(wall.z, wall.z + 0.2, length(toward));
      height = mix(wall.y + luck * 0.5, mix(wall.y * 0.8, 0.06, wall.w), gate);
      lit = gate * (1.0 - wall.w);
    }
  }
  vec3 world = vec3(spot.x + corner.x * 0.8, corner.y * height, spot.y + corner.z * 0.8);
  at = vec3(corner.xz + 0.5, corner.y * height);
  facing = normal;
  state = vec4(lit, swell, luck, height);
  gl_Position = view * vec4(world, 1.0);
  away = gl_Position.w;
  beside = exp(-max(length(toward - corner.xz * 0.8) - 0.3, 0.0) * 1.5);
}`;

export const FRAGMENT = `#version 300 es
precision highp float;
in vec3 at;
flat in vec3 facing;
flat in vec4 state;
in float away;
in float beside;
uniform vec3 page, top, side, edge, glint, live;
uniform float far;
uniform float night;
uniform vec3 line;
out vec4 color;
void main() {
  float up = facing.y;
  vec3 body = mix(side, top, 0.18 + 0.5 * at.z / (at.z + 1.6));
  vec3 c = up > 0.5 ? top : body * (abs(facing.x) > 0.5 ? mix(0.93, 0.8, night) : 1.0);
  float pixel = max(away * 0.0016, 0.012);
  float rim = up > 0.5
    ? min(min(at.x, 1.0 - at.x), min(at.y, 1.0 - at.y))
    : state.w - at.z;
  float trim = 1.0 - smoothstep(0.03, 0.03 + pixel * 1.6, rim);
  c = mix(c, edge, trim * mix(0.55, 0.8, night));
  c = mix(c, glint, state.y * (up > 0.5 ? 0.2 : 0.1) + trim * state.y * 0.5);
  float lamp = up > 0.5 ? 1.0 - smoothstep(0.09, 0.09 + pixel * 2.0, distance(at.xy, vec2(0.5))) : 0.0;
  c = mix(c, glint, lamp * step(0.82, state.z) * (0.35 + 0.65 * state.y));
  vec3 warm = up > 0.5 ? live : live * mix(0.86, 0.34 + 0.4 * smoothstep(0.0, state.w, at.z), night);
  c = mix(c, warm, state.x);
  c = mix(c, mix(live, vec3(1.0), 0.45), state.x * trim * 0.7);
  c = mix(c, line, beside * exp(-at.z * 1.1) * mix(0.1, 0.42, night) * (up > 0.5 ? 0.5 : 1.0));
  float mist = smoothstep(far * 0.34, far, away);
  color = vec4(mix(c, page, mist), 1.0);
}`;

// The route itself: a ribbon on the ground, solid where the release has been and dim where it is still to go, with one
// slow pulse of light on its way from the commit to where the release is now.
export const RIBBON_VERTEX = `#version 300 es
precision highp float;
layout(location = 0) in vec4 point;
uniform mat4 view;
out vec2 along;
out float away;
void main() { gl_Position = view * vec4(point.x, 0.5, point.y, 1.0); along = point.zw; away = gl_Position.w; }`;
export const RIBBON_FRAGMENT = `#version 300 es
precision highp float;
in vec2 along;
in float away;
uniform vec3 page, live, line;
uniform float far, time, now, night;
out vec4 color;
void main() {
  float ahead = smoothstep(now - 0.002, now + 0.002, along.x);
  float pulse = exp(-pow((along.x - fract(time * 0.035 + 0.55) * now) * 34.0, 2.0)) * (1.0 - ahead);
  vec3 c = mix(line, live, pulse);
  c = mix(c, mix(page, line, 0.34), ahead * step(abs(along.y), 0.52));
  color = vec4(mix(c, page, smoothstep(far * 0.4, far, away)), 1.0);
}`;

const rgb = (hex) => [1, 3, 5].map((at) => parseInt(hex.slice(at, at + 2), 16) / 255);
const minus = (a, b) => a.map((value, axis) => value - b[axis]);
const cross = ([a, b, c], [x, y, z]) => [b * z - c * y, c * x - a * z, a * y - b * x];
const unit = (v) => v.map((value) => value / Math.hypot(...v));

// The camera as one matrix, column by column. x is mirrored so that right on the screen is right in the field.
export function cameraFor({ eye, look, lens }, aspect) {
  const back = unit(minus(eye, look));
  const right = unit(cross(back, [0, 1, 0]));
  const up = cross(right, back);
  const zoom = 1 / Math.tan((lens * Math.PI) / 360);
  const [near, end] = [0.5, 400];
  const rows = [
    right.map((value) => (value * zoom) / aspect), up.map((value) => value * zoom), back,
  ].map((axis) => [...axis, -axis.reduce((sum, value, index) => sum + value * eye[index], 0)]);
  const [across, upward, depth] = rows;
  const forward = depth.map((value) => -value);
  const deep = depth.map((value, index) => (value * (end + near)) / (near - end) + (index === 3 ? (2 * end * near) / (near - end) : 0));
  return [0, 1, 2, 3].flatMap((column) => [across[column], upward[column], deep[column], forward[column]]);
}

// Where a point of the picture, in thousandths, lies on the ground.
function ground([across, down], { eye, look, lens }, aspect) {
  const back = unit(minus(eye, look));
  const right = unit(cross(back, [0, 1, 0]));
  const up = cross(right, back);
  const reach = Math.tan((lens * Math.PI) / 360);
  const [x, y] = [(across / 500 - 1) * reach * aspect, (1 - down / 500) * reach];
  const ray = back.map((value, axis) => right[axis] * x + up[axis] * y - value);
  return [eye[0] - (ray[0] * eye[1]) / ray[1], eye[2] - (ray[2] * eye[1]) / ray[1]];
}

// A smooth line through the points of a route, evenly spaced on the ground.
export function layRoute(scene, points, aspect, steps = 160) {
  const knots = points.map((point) => ground(point, scene, aspect));
  const curve = [];
  for (let index = 0; index < knots.length - 1; index += 1) {
    const [a, b, c, d] = [-1, 0, 1, 2].map((offset) => knots[Math.min(Math.max(index + offset, 0), knots.length - 1)]);
    for (let part = 0; part < 24; part += 1) {
      const t = part / 24;
      curve.push([0, 1].map((axis) => 0.5 * (2 * b[axis] + (c[axis] - a[axis]) * t + (2 * a[axis] - 5 * b[axis] + 4 * c[axis] - d[axis]) * t * t + (3 * b[axis] - a[axis] - 3 * c[axis] + d[axis]) * t ** 3)));
    }
  }
  curve.push(knots.at(-1));
  const length = [0];
  for (let index = 1; index < curve.length; index += 1) length.push(length[index - 1] + Math.hypot(...minus(curve[index], curve[index - 1])));
  let at = 1;
  return Array.from({ length: steps + 1 }, (_, step) => {
    const goal = (length.at(-1) * step) / steps;
    while (at < length.length - 1 && length[at] < goal) at += 1;
    const t = (goal - length[at - 1]) / (length[at] - length[at - 1] || 1);
    return curve[at].map((value, axis) => curve[at - 1][axis] + (value - curve[at - 1][axis]) * t);
  });
}

// The route as a strip of triangles: x, z, how far along it, and which side.
export function ribbonMesh(points, width = 0.46) {
  return points.flatMap(([x, z], index) => {
    const [ahead, behind] = [points[Math.min(index + 1, points.length - 1)], points[Math.max(index - 1, 0)]];
    const [dx, dz] = unit([ahead[0] - behind[0], ahead[1] - behind[1]]);
    return [1, -1].flatMap((side) => [x + dz * side * width / 2, z - dx * side * width / 2, index / (points.length - 1), side]);
  });
}

// For each block, the way to the nearest point of a route.
export function towardRoutes({ blocks: [across, deep], from }, routes) {
  const way = new Float32Array(across * deep * 2).fill(1000);
  for (let block = 0; block < across * deep; block += 1) {
    const [x, z] = [from[0] + (block % across) + 0.5, from[1] + Math.floor(block / across) + 0.5];
    let near = Infinity;
    for (const route of routes) {
      for (let index = 1; index < route.length; index += 1) {
        const [[ax, az], [bx, bz]] = [route[index - 1], route[index]];
        const [dx, dz] = [bx - ax, bz - az];
        const t = Math.min(Math.max(((x - ax) * dx + (z - az) * dz) / (dx * dx + dz * dz || 1), 0), 1);
        const [wx, wz] = [ax + dx * t - x, az + dz * t - z];
        if (wx * wx + wz * wz < near) {
          near = wx * wx + wz * wz;
          way.set([wx, wz], block * 2);
        }
      }
    }
  }
  return way;
}

// A scene ready to draw at one shape of picture: its camera, its meshes and every uniform that does not change by the frame.
export function prepare(name, aspect, phone = false) {
  const scene = { ...SCENES[name], ...(phone ? SCENES[name].phone : {}) };
  const routes = (scene.routes ?? []).map((points) => layRoute(scene, points, aspect, scene.ribbon === false ? 24 : 160));
  const ribbon = scene.ribbon === false || !routes.length ? null : routes[0];
  const [left, right] = (scene.zones ?? [0, 0]).map((across) => ground([across, 600], scene, aspect)[0]);
  return {
    scene, routes,
    toward: towardRoutes(scene, routes),
    ribbon: ribbon && ribbonMesh(ribbon),
    uniforms: {
      view: cameraFor(scene, aspect), blocks: scene.blocks, origin: scene.from, far: scene.far,
      now: ribbon ? [...ribbon[Math.round(scene.live * (ribbon.length - 1))], scene.spread] : [0, 0, 0],
      field: [scene.relief, 0.9, scene.cut ?? 0.8, scene.slope ?? 15],
      wall: [...(scene.wall ?? [0, 0, 0]), 0],
      zones: [left, (right - left) / 5], share: scene.share ?? [0, 0, 0, 0, 0],
    },
  };
}

export const paletteFor = (theme) => ({
  night: theme === 'dark' ? 1 : 0,
  ...Object.fromEntries(Object.entries(PALETTES[theme]).map(([name, hex]) => [name, rgb(hex)])),
});

// A block from its top and four sides: corner and normal, 30 of them.
export function blockMesh() {
  const mesh = [];
  const face = (normal, a, b, c, d) => [a, b, c, a, c, d].forEach((corner) => mesh.push(...corner, ...normal));
  const [l, h] = [-0.5, 0.5];
  face([0, 1, 0], [l, 1, l], [h, 1, l], [h, 1, h], [l, 1, h]);
  face([0, 0, -1], [l, 0, l], [h, 0, l], [h, 1, l], [l, 1, l]);
  face([1, 0, 0], [h, 0, l], [h, 0, h], [h, 1, h], [h, 1, l]);
  face([-1, 0, 0], [l, 0, h], [l, 0, l], [l, 1, l], [l, 1, h]);
  return mesh;
}

const PHONE = '(max-width: 820px)';
const FRAME = 1000 / 30;
function compile(gl, vertex, fragment) {
  const program = gl.createProgram();
  for (const [type, source] of [[gl.VERTEX_SHADER, vertex], [gl.FRAGMENT_SHADER, fragment]]) {
    const shader = gl.createShader(type);
    gl.shaderSource(shader, source);
    gl.compileShader(shader);
    gl.attachShader(program, shader);
  }
  gl.linkProgram(program);
  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) throw new Error(gl.getProgramInfoLog(program) || 'The fleet could not be drawn');
  const places = new Map();
  return {
    program,
    set(name, value) {
      if (!places.has(name)) places.set(name, gl.getUniformLocation(program, name));
      const place = places.get(name);
      if (!place) return;
      if (name === 'view') gl.uniformMatrix4fv(place, false, value);
      else if (name === 'share') gl.uniform1fv(place, value);
      else if (name === 'blocks') gl.uniform2i(place, ...value);
      else gl[`uniform${value.length ?? 1}f`](place, ...[value].flat());
    },
  };
}

// The vertex array for one mesh: `parts` says how many numbers each input takes, and `each` marks one value a block.
function layOut(gl, inputs) {
  const array = gl.createVertexArray();
  gl.bindVertexArray(array);
  for (const { data, parts, at, each = 0 } of inputs) {
    gl.bindBuffer(gl.ARRAY_BUFFER, gl.createBuffer());
    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(data), gl.STATIC_DRAW);
    const stride = parts.reduce((sum, part) => sum + part, 0) * 4;
    parts.reduce((offset, part, index) => {
      gl.enableVertexAttribArray(at + index);
      gl.vertexAttribPointer(at + index, part, gl.FLOAT, false, stride, offset);
      gl.vertexAttribDivisor(at + index, each);
      return offset + part * 4;
    }, 0);
  }
  return array;
}

// The pictures move only while the page keeps up. Once frames have come two seconds late in all, they stand still for good;
// frames on time work that off, and one long pause counts for half a second at most.
export function paceKeeper(calm) {
  let late = 0;
  return {
    still: () => calm() || late >= 2000,
    took(gap) { if (late < 2000) late = Math.max(0, late + (gap > 100 ? Math.min(gap, 500) : -20)); },
  };
}

class Fleet {
  constructor(box, pace) {
    this.box = box;
    this.pace = pace;
    this.name = box.dataset.fleet;
    this.phone = matchMedia(PHONE);
    this.share = [...(SCENES[this.name].share ?? [])];
    this.open = 0;
    this.goal = { share: [...this.share], open: 0 };
    this.seen = false;
    this.observer = new IntersectionObserver((entries) => {
      this.seen = entries.at(-1).isIntersecting;
      if (this.seen) this.wake();
    }, { rootMargin: '160px' });
    this.observer.observe(box);
  }

  // Everything that depends on the shape of the picture. Runs when it is first seen and when its size changes shape.
  build() {
    const canvas = this.canvas ??= Object.assign(document.createElement('canvas'), { className: 'pl-fleet' });
    if (!canvas.isConnected) this.box.append(canvas);
    const gl = this.gl ??= canvas.getContext('webgl2', { alpha: false, antialias: true, powerPreference: 'low-power', failIfMajorPerformanceCaveat: true });
    if (!gl) throw new Error('No WebGL 2, or only in software');
    this.blocks ??= compile(gl, VERTEX, FRAGMENT);
    this.route ??= compile(gl, RIBBON_VERTEX, RIBBON_FRAGMENT);
    this.shape = this.shapeNow();
    this.scene = prepare(this.name, canvas.clientWidth / canvas.clientHeight, this.phone.matches);
    const mesh = blockMesh();
    this.corners = mesh.length / 6;
    this.count = this.scene.uniforms.blocks[0] * this.scene.uniforms.blocks[1];
    this.field = layOut(gl, [{ data: mesh, parts: [3, 3], at: 0 }, { data: this.scene.toward, parts: [2], at: 2, each: 1 }]);
    this.ribbon = this.scene.ribbon && layOut(gl, [{ data: this.scene.ribbon, parts: [4], at: 0 }]);
    gl.enable(gl.DEPTH_TEST);
  }

  shapeNow() { return `${(this.canvas.clientWidth / (this.canvas.clientHeight || 1)).toFixed(2)} ${this.phone.matches}`; }

  // Moves what the page has asked for a little closer. Says whether there is further to go.
  ease() {
    const by = this.pace.still() ? 1 : 0.07;
    let moving = false;
    const near = (from, to) => {
      // A step that is still to come has no share yet: it starts from nothing, and goes back at once.
      const start = to < 0 ? to : Math.max(from, 0);
      if (Math.abs(to - start) < 0.002) return to;
      moving = by < 1;
      return start + (to - start) * by;
    };
    this.share = this.share.map((value, index) => near(value, this.goal.share[index]));
    this.open = near(this.open, this.goal.open);
    return moving;
  }

  draw(seconds) {
    const { gl, canvas, scene } = this;
    const density = Math.min(devicePixelRatio || 1, 2, 2400 / canvas.clientWidth);
    const [width, height] = [canvas.clientWidth, canvas.clientHeight].map((side) => Math.round(side * density));
    if (canvas.width !== width || canvas.height !== height) Object.assign(canvas, { width, height });
    const colours = paletteFor(currentTheme());
    const values = { ...scene.uniforms, ...colours, time: seconds, share: this.share, wall: [...scene.uniforms.wall.slice(0, 3), this.open] };
    gl.viewport(0, 0, width, height);
    gl.clearColor(...colours.page, 1);
    gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT);
    gl.useProgram(this.blocks.program);
    for (const [name, value] of Object.entries(values)) this.blocks.set(name, value);
    gl.bindVertexArray(this.field);
    gl.drawArraysInstanced(gl.TRIANGLES, 0, this.corners, this.count);
    if (!this.ribbon) return;
    gl.useProgram(this.route.program);
    for (const [name, value] of Object.entries({ ...values, now: scene.scene.live + (1 - scene.scene.live) * this.open })) this.route.set(name, value);
    gl.bindVertexArray(this.ribbon);
    gl.drawArrays(gl.TRIANGLE_STRIP, 0, scene.ribbon.length / 4);
  }

  wake() {
    if (this.failed || this.frame) return;
    let last = 0;
    const tick = (now) => {
      this.frame = 0;
      if (!this.seen || this.failed) return;
      let moving = !this.pace.still();
      if (now - last >= FRAME - 2) {
        if (last) this.pace.took(now - last);
        last = now;
        try {
          if (!this.scene || this.shape !== this.shapeNow()) this.build();
          moving = this.ease() || moving;
          this.draw(this.pace.still() ? 0 : now / 1000);
          this.canvas.classList.add('is-on');
        } catch {
          this.fail();
          return;
        }
      }
      if (moving) this.frame = requestAnimationFrame(tick);
    };
    this.frame = requestAnimationFrame(tick);
  }

  // No graphics card to draw it, or no WebGL 2: the still, unless the page has it already.
  fail() {
    this.failed = true;
    this.observer.disconnect();
    this.canvas?.remove();
    const still = this.box.querySelector('noscript');
    if (still) still.outerHTML = still.textContent;
  }

  set(goal) {
    Object.assign(this.goal, goal);
    if (this.seen) this.wake();
  }
}

// Starts every picture on the page. The rollout and agent examples steer theirs by name.
export function initFleet() {
  if (typeof IntersectionObserver === 'undefined') return;
  const calm = matchMedia('(prefers-reduced-motion: reduce)');
  const pace = paceKeeper(() => calm.matches);
  const fleets = [...document.querySelectorAll('[data-fleet]')].map((box) => new Fleet(box, pace));
  const redraw = () => fleets.forEach((fleet) => { if (fleet.seen) fleet.wake(); });
  calm.addEventListener('change', redraw);
  addEventListener('resize', redraw);
  document.addEventListener('paprika:theme', redraw);
  document.addEventListener('paprika:fleet', ({ detail: { name, ...goal } }) => fleets.filter((fleet) => fleet.name === name).forEach((fleet) => fleet.set(goal)));
}

export const steer = (name, goal) => document.dispatchEvent(new CustomEvent('paprika:fleet', { detail: { name, ...goal } }));
