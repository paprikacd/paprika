import { readdir, writeFile } from 'node:fs/promises';
import { extname, join, resolve } from 'node:path';

const run = process.argv[2];
if (!run) throw new Error('Usage: node gallery.mjs <review-directory>');

async function filenames(stage) {
  try {
    const entries = await readdir(join(run, stage), { withFileTypes: true });
    return entries.filter(entry => entry.isFile()).map(entry => entry.name);
  } catch (error) {
    if (error.code === 'ENOENT') return [];
    throw error;
  }
}

async function screenshots(stage) {
  return new Set((await filenames(stage)).filter(name => /\.png$/i.test(name)));
}

const [before, after, directions] = await Promise.all([screenshots('before'), screenshots('after'), filenames('directions')]);
const names = [...new Set([...before, ...after])].sort();
const concepts = directions.filter(name => /\.(png|jpe?g|webp)$/i.test(name)).sort();
const hasNotes = directions.includes('notes.md');
if (!names.length && !concepts.length && !hasNotes) throw new Error('No screenshots or creative directions found');

function titleFor(name) {
  return name.slice(0, -extname(name).length).replace(/[-_]/g, ' ').replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;');
}

function frame(stage, files, name) {
  const label = stage === 'before' ? 'Before' : 'After';
  const url = stage + '/' + encodeURIComponent(name);
  const content = files.has(name)
    ? `<a href="${url}"><img src="${url}" alt="${label} screenshot, open full size"></a>`
    : '<p>Screenshot unavailable</p>';
  return `<figure><figcaption>${label}</figcaption>${content}</figure>`;
}

const sections = names.map(name => {
  const title = titleFor(name);
  return `<section><h2>${title}</h2><div class="pair">${frame('before', before, name)}${frame('after', after, name)}</div></section>`;
});
if (concepts.length || hasNotes) {
  const previews = concepts.map(name => {
    const label = name.startsWith('selected-') ? 'Selected · ' + titleFor(name.slice(9)) : titleFor(name);
    const url = 'directions/' + encodeURIComponent(name);
    return `<figure><figcaption>${label}</figcaption><a href="${url}"><img src="${url}" alt="Generated concept, open full size"></a></figure>`;
  });
  const notes = hasNotes ? '<p><a href="directions/notes.md">Prompts and direction decision</a></p>' : '';
  sections.push(`<section><h2>Creative directions</h2><div class="pair">${previews.join('')}</div>${notes}</section>`);
}
const output = resolve(run, 'index.html');
await writeFile(output, `<!doctype html>
<html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Deslop screenshot review</title>
<style>
* { box-sizing: border-box; }
body { margin: 0 auto; padding: 24px; max-width: 1680px; font: 16px/1.5 system-ui, sans-serif; color: #202320; }
h1 { margin: 0; } h2 { margin: 32px 0 8px; overflow-wrap: anywhere; }
.pair { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 16px; }
figure { margin: 0; } figcaption { margin-bottom: 6px; font-weight: 600; }
img { display: block; max-width: 100%; height: auto; border: 1px solid #ccc; }
@media (max-width: 640px) { .pair { grid-template-columns: 1fr; } }
</style><main><h1>Deslop screenshot review</h1>${sections.join('\n')}</main></html>\n`);
console.log(output);
