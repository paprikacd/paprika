#!/usr/bin/env python3
"""Draw the stills of the front page's fleet scenes with the page's own shaders (landing/line/fleet.js).

Run it after changing a scene, a shader or a colour there, and commit the pictures:

    python3 -m pip install moderngl numpy pillow
    xvfb-run -a python3 hack/render-landing-fleet.py            # every scene into landing/line/art/
    xvfb-run -a python3 hack/render-landing-fleet.py /tmp/look route gate=open share=0,0.1,0.25,0.5,-1

The page shows these pictures where WebGL 2 is missing, and the first one while the page opens.
"""
import json
import pathlib
import subprocess
import sys

import moderngl
import numpy as np
from PIL import Image

LANDING = pathlib.Path(__file__).resolve().parent.parent / "landing"
FINE = 3  # samples across a pixel
READ_SCENES = """
import { pathToFileURL } from 'node:url';
const fleet = await import(pathToFileURL(process.argv[1]));
const pictures = Object.entries(fleet.SCENES).flatMap(([name, scene]) => [false, true].map((phone) => {
  const [width, height] = (phone ? scene.phone : scene).size;
  const { uniforms, toward, ribbon } = fleet.prepare(name, width / height, phone);
  return { name, phone, width, height, uniforms, toward: [...toward], ribbon: ribbon ?? [], live: scene.phone && phone ? scene.phone.live ?? scene.live : scene.live };
}));
console.log(JSON.stringify({
  pictures, mesh: fleet.blockMesh(), blocks: [fleet.VERTEX, fleet.FRAGMENT], route: [fleet.RIBBON_VERTEX, fleet.RIBBON_FRAGMENT],
  light: fleet.paletteFor('light'), dark: fleet.paletteFor('dark'),
}));
"""


def desktop_glsl(source: str) -> str:
    return source.replace("#version 300 es", "#version 330 core").replace("precision highp float;", "")


def fill(program: moderngl.Program, values: dict) -> None:
    for name, value in values.items():
        if name not in program:
            continue
        if name == "view":
            program[name].write(np.array(value, "f4").tobytes())
        else:
            program[name].value = tuple(value) if isinstance(value, list) else value


def main() -> None:
    out = pathlib.Path(sys.argv[1]) if len(sys.argv) > 1 else LANDING / "line" / "art"
    wanted = dict((*item.split("="), "")[:2] for item in sys.argv[2:])
    out.mkdir(parents=True, exist_ok=True)
    read = subprocess.run(["node", "--input-type=module", "-e", READ_SCENES, str(LANDING / "line" / "fleet.js")], check=True, capture_output=True, text=True)
    scenes = json.loads(read.stdout)
    gl = moderngl.create_standalone_context(require=330)
    gl.enable(moderngl.DEPTH_TEST)
    blocks, route = (gl.program(vertex_shader=desktop_glsl(vertex), fragment_shader=desktop_glsl(fragment)) for vertex, fragment in (scenes["blocks"], scenes["route"]))
    mesh = gl.buffer(np.array(scenes["mesh"], "f4").tobytes())
    for picture in scenes["pictures"]:
        name = picture["name"]
        if wanted and name not in wanted:
            continue
        state = wanted.get(name, "")
        scale = 1.5 if name == "route" and not picture["phone"] else 2 if picture["phone"] else 1
        width, height = (round(side * scale) for side in (picture["width"], picture["height"]))
        for theme in ("light", "dark"):
            values = {**picture["uniforms"], **scenes[theme], "time": 0.0}
            live = picture.get("live", 0)
            if name == "gate" and state == "open":
                values["wall"][3], live = 1, 1
            if name == "share" and state:
                values["share"] = [float(part) for part in state.split(",")]
            frame = gl.framebuffer([gl.renderbuffer((width * FINE, height * FINE))], gl.depth_renderbuffer((width * FINE, height * FINE)))
            frame.use()
            frame.clear(*values["page"], 1.0)
            fill(blocks, values)
            toward = gl.buffer(np.array(picture["toward"], "f4").tobytes())
            field = gl.vertex_array(blocks, [(mesh, "3f 3f", "corner", "normal"), (toward, "2f/i", "toward")])
            field.render(moderngl.TRIANGLES, instances=values["blocks"][0] * values["blocks"][1])
            if picture["ribbon"]:
                fill(route, {**values, "now": live})
                line = gl.buffer(np.array(picture["ribbon"], "f4").tobytes())
                gl.vertex_array(route, [(line, "4f", "point")]).render(moderngl.TRIANGLE_STRIP)
            image = Image.frombytes("RGB", frame.size, frame.read(components=3)).transpose(Image.Transpose.FLIP_TOP_BOTTOM)
            file = out / f"fleet-{name}-{theme}{'-phone' if picture['phone'] else ''}.webp"
            image.resize((width, height), Image.Resampling.LANCZOS).save(file, quality=55, method=6)
            print(file.name, f"{width}x{height}", f"{file.stat().st_size // 1024} KB")


if __name__ == "__main__":
    main()
