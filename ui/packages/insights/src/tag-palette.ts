/**
 * Deterministic pastel tag color palette aligned with Paprika & Gamma's warm editorial design tokens.
 * Each tone pairs a soft pastel fill, harmonious border, and high-contrast ink (>= 4.5:1) for light and dark themes.
 */

export type TagToneName =
  | "terracotta"
  | "sage"
  | "sky"
  | "amber"
  | "rose"
  | "lavender"
  | "teal"
  | "berry"
  | "moss"
  | "periwinkle"

export interface TagToneSpec {
  name: TagToneName
  /** Soft pastel surface background (light mode). */
  bg: string
  /** High-contrast foreground text (light mode). */
  fg: string
  /** Subtle pastel hairline border (light mode). */
  border: string
  /** Accent dot / active outline color. */
  dot: string
  /** Dark-mode soft tinted surface. */
  darkBg: string
  /** Dark-mode high-contrast foreground text. */
  darkFg: string
  /** Dark-mode hairline border. */
  darkBorder: string
}

export const TAG_PALETTE: Record<TagToneName, TagToneSpec> = {
  terracotta: {
    name: "terracotta",
    bg: "#faeee8",
    fg: "#8c3b1f",
    border: "#e8c4b2",
    dot: "#b65332",
    darkBg: "#332019",
    darkFg: "#f5baa4",
    darkBorder: "#5c3628",
  },
  sage: {
    name: "sage",
    bg: "#eaf4ed",
    fg: "#235c3a",
    border: "#bedac6",
    dot: "#327959",
    darkBg: "#182c21",
    darkFg: "#9fd8b5",
    darkBorder: "#2b4f3b",
  },
  sky: {
    name: "sky",
    bg: "#e9f0fa",
    fg: "#234e80",
    border: "#bfd4ee",
    dot: "#3f72b4",
    darkBg: "#182538",
    darkFg: "#a5c8f2",
    darkBorder: "#2b4363",
  },
  amber: {
    name: "amber",
    bg: "#faf5e6",
    fg: "#6b470c",
    border: "#e3d0a0",
    dot: "#986111",
    darkBg: "#302615",
    darkFg: "#ebd08e",
    darkBorder: "#544120",
  },
  rose: {
    name: "rose",
    bg: "#fceeee",
    fg: "#8d282c",
    border: "#ecc0c2",
    dot: "#b4473d",
    darkBg: "#331b1e",
    darkFg: "#f4aeb2",
    darkBorder: "#5c2e33",
  },
  lavender: {
    name: "lavender",
    bg: "#f2eefb",
    fg: "#53348c",
    border: "#d4c7ef",
    dot: "#7b56b8",
    darkBg: "#251d36",
    darkFg: "#cbb9f5",
    darkBorder: "#443463",
  },
  teal: {
    name: "teal",
    bg: "#e7f5f6",
    fg: "#0f5c68",
    border: "#b6dce0",
    dot: "#0c8d9e",
    darkBg: "#142a2e",
    darkFg: "#95dbe3",
    darkBorder: "#234c54",
  },
  berry: {
    name: "berry",
    bg: "#faedf4",
    fg: "#7d2356",
    border: "#e6bfd5",
    dot: "#a63a78",
    darkBg: "#311a28",
    darkFg: "#f0aed2",
    darkBorder: "#572c46",
  },
  moss: {
    name: "moss",
    bg: "#f0f5e6",
    fg: "#3e5914",
    border: "#cbdea8",
    dot: "#587d1c",
    darkBg: "#212b16",
    darkFg: "#c0de8e",
    darkBorder: "#3b4d26",
  },
  periwinkle: {
    name: "periwinkle",
    bg: "#edf0fc",
    fg: "#314091",
    border: "#c4cdf0",
    dot: "#4d5fc2",
    darkBg: "#1b213b",
    darkFg: "#b3c0f7",
    darkBorder: "#313c6b",
  },
}

export const TAG_TONE_ORDER: readonly TagToneName[] = [
  "sky",
  "terracotta",
  "sage",
  "lavender",
  "amber",
  "teal",
  "berry",
  "periwinkle",
  "moss",
  "rose",
]

/**
 * Curated semantic pins ensure common operational tags appearing together
 * (e.g. `#slo #latency #tier-1`, `#postgres #pool #saturation`, `#incident #payments #postgres`)
 * always carry immediately recognizable, visually distinct pastel hues.
 */
const SEMANTIC_TAG_TONES: Record<string, TagToneName> = {
  slo: "sky",
  sli: "sky",
  availability: "sky",
  latency: "amber",
  p95: "amber",
  p99: "amber",
  "tier-1": "terracotta",
  "tier-0": "rose",
  "tier-2": "moss",
  postgres: "teal",
  postgresql: "teal",
  database: "teal",
  db: "teal",
  mysql: "teal",
  redis: "berry",
  kafka: "periwinkle",
  clickhouse: "amber",
  pool: "lavender",
  saturation: "rose",
  incident: "rose",
  critical: "rose",
  error: "rose",
  errors: "rose",
  "5xx": "rose",
  oom: "rose",
  dlq: "amber",
  warning: "amber",
  deploy: "sage",
  deployment: "sage",
  release: "sage",
  sync: "sage",
  rollout: "sage",
  canary: "lavender",
  autoscaling: "moss",
  scaling: "moss",
  config: "periwinkle",
  security: "periwinkle",
  auth: "periwinkle",
  tls: "teal",
  waf: "berry",
  edge: "sky",
  payments: "berry",
  checkout: "terracotta",
  orders: "amber",
  gpu: "lavender",
  vllm: "lavender",
  "ml-platform": "lavender",
  maintenance: "moss",
  storage: "terracotta",
  alert: "terracotta",
  "alert-rule": "terracotta",
}

/** Normalize a raw tag label (strip leading `#`, trim, lowercase). */
export function normalizeTagName(tag: string): string {
  return tag.trim().replace(/^#+/, "").toLowerCase()
}

/** Deterministic FNV-1a 32-bit hash for stable cross-session color assignment. */
function hashTag(input: string): number {
  let hash = 0x811c9dc5
  for (let i = 0; i < input.length; i++) {
    hash ^= input.charCodeAt(i)
    hash = Math.imul(hash, 0x01000193)
  }
  return hash >>> 0
}

/** Return the deterministic pastel tone name for any tag string. */
export function getTagTone(tag: string): TagToneName {
  const key = normalizeTagName(tag)
  if (!key) return "sky"
  const pinned = SEMANTIC_TAG_TONES[key]
  if (pinned) return pinned
  return TAG_TONE_ORDER[hashTag(key) % TAG_TONE_ORDER.length]
}

/** Return the complete pastel tone specification for any tag string. */
export function getTagToneSpec(tag: string): TagToneSpec {
  return TAG_PALETTE[getTagTone(tag)]
}
