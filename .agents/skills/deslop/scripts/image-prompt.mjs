import { readFile } from 'node:fs/promises';

// Emit the literal prompt for one ImageGen call. All options share the same
// evidence and review constraints so the compositions can be compared fairly.
const [path, optionName, designPath = 'DESIGN.md'] = process.argv.slice(2);
if (!path || !optionName) throw new Error('Usage: node image-prompt.mjs <brief.json> <option-name> [design-document]');
const brief = JSON.parse(await readFile(path, 'utf8'));

function readText(object, key) {
  const value = object?.[key];
  if (typeof value !== 'string' || !value.trim()) throw new Error(`Missing prompt detail: ${key}`);
  return value.trim();
}

const sections = [
  ['Screen, audience and viewport', 'screen'],
  ['Questions the viewer must be able to answer and action to take', 'decisions'],
  ['Verbatim content, available data and controls', 'evidence'],
  ['Chart or other representation and how to read it', 'encoding'],
  ['Visible content budget and mobile reading order', 'density'],
];
const skills = ['unslop', 'impeccable', 'gpt-taste', 'design-taste-frontend', 'vercel-react-best-practices', 'vercel-composition-patterns'];
const option = (brief.options ?? []).find(item => item.name === optionName);
if (!option) throw new Error(`Unknown design option: ${optionName}`);
const direction = readText(option, 'composition');
const system = await readFile(designPath, 'utf8');
const family = readText(brief, 'surfaceFamily');
const designRules = ['palette', 'typography', 'layout', 'components'].map(category => {
  const quote = readText(brief.designRules, category);
  if (!system.includes(quote)) throw new Error(`Refresh designRules.${category} from ${designPath}`);
  return quote;
});

const prompt = [
  'Use case: ui-mockup. Render one high-fidelity, front-on screenshot of the specified screen at the requested viewport.',
  `Surface family: ${family}. Image 1 supplies the target content and actions. Image 2 is the neighboring screen and establishes the surface treatment. Match its existing shell, type scale, controls and density. Render only the interface.`,
  'Binding rules from the target project’s design guidance. Apply the rules for this surface family throughout the mockup. They take precedence over art direction and review suggestions:',
  ...designRules,
  `Direction: ${readText(option, 'name')}. ${direction}`,
  option.artDirection ? `Art direction within the existing system: ${readText(option, 'artDirection')}` : 'Use the documented type, spacing and action treatments to draw attention to the primary task.',
  ...sections.map(([label, key]) => `${label}: ${readText(brief, key)}`),
  'Render only the supplied facts. Copy category names verbatim, without adding explanatory subtitles, inferred schedules, dates, deltas, targets or benchmarks. Label units and time windows only when supplied. Show comparisons on a shared scale with direct labels where they fit. Encode status with text or shape as well as color. Use a table when exact lookup is the task.',
  'Achieve density through aligned rows, shared headers, consistent units and grouping. Reclaim repeated card padding and redundant labels. Preserve readable type, actionable controls and room to distinguish groups. Every mark should answer a stated question.',
  'Applicable review instructions for this particular screen:',
  ...skills.map(skill => readText(brief.review, skill)).filter(rule => !/^implementation only:|^inapplicable:/i.test(rule)),
  `Visible acceptance checks: ${readText(option, 'checks')}`,
];
console.log(prompt.join('\n\n'));
