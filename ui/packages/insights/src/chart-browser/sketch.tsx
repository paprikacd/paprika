import type { ReactNode } from "react"

/**
 * One small drawing for each chart type, in the colours the chart itself takes by default. They show the shape a chart
 * has, not data: nothing in them is a reading, so they carry no numbers and are hidden from assistive technology.
 */
const W = 96, H = 64
const INK = "var(--gamma-chart-1)", STEEL = "var(--gamma-chart-2)", SKY = "var(--gamma-chart-3)", GREY = "color-mix(in srgb, var(--gamma-muted) 45%, var(--gamma-bg))"
const RULE = "var(--gamma-border)", QUIET = "var(--gamma-surface-2)"
const OK = "var(--gamma-cell-ok)", WARN = "var(--gamma-cell-warning)", BAD = "var(--gamma-cell-critical)"
/** Steps of the steel ramp, light to dark. */
const RAMP = [...[12, 34, 60, 88].map(share => `color-mix(in srgb, ${STEEL} ${share}%, var(--gamma-bg))`), `color-mix(in srgb, ${STEEL} 55%, ${INK})`]

/** A repeatable wander around `base`, so a sketch never changes between visits. */
const wave = (seed: number, base: number, reach: number, count = 24) =>
  Array.from({ length: count }, (_, at) => base + reach * (Math.sin(at * .9 + seed) * .5 + Math.sin(at * .37 + seed * 2.1) * .7 + Math.sin(at * 2.3 + seed * 3) * .22))
const x = (at: number, count: number) => at * W / (count - 1)
const trace = (values: number[]) => values.map((y, at) => `${at ? "L" : "M"}${x(at, values.length).toFixed(1)} ${y.toFixed(1)}`).join("")
const Line = ({ values, color = INK, width = 1.5 }: { values: number[]; color?: string; width?: number }) =>
  <path d={trace(values)} fill="none" stroke={color} strokeWidth={width} strokeLinejoin="round" />
const Area = ({ top, bottom, color, opacity }: { top: number[]; bottom?: number[]; color: string; opacity?: number }) => {
  const under = bottom ?? top.map(() => H)
  return <path d={`${trace(top)}${[...under].reverse().map((y, at) => `L${x(under.length - 1 - at, under.length).toFixed(1)} ${y.toFixed(1)}`).join("")}Z`} fill={color} opacity={opacity} />
}
const Box = ({ at: [left, top, width, height], fill }: { at: readonly [number, number, number, number]; fill: string }) => <rect x={left} y={top} width={width} height={height} fill={fill} />
/** Rows of cells; `paint` names the fill of each. */
function Cells({ columns, rows, gap = 2, paint }: { columns: number; rows: number; gap?: number; paint: (column: number, row: number) => string | null }) {
  const width = (W - gap * (columns - 1)) / columns, height = (H - gap * (rows - 1)) / rows
  return Array.from({ length: columns * rows }, (_, at) => {
    const column = at % columns, row = Math.floor(at / columns), fill = paint(column, row)
    return fill && <Box key={at} at={[column * (width + gap), row * (height + gap), width, height]} fill={fill} />
  })
}
const bars = (values: number[], paint: (at: number) => string, gap = 3) => {
  const width = (W - gap * (values.length - 1)) / values.length
  return values.map((value, at) => <Box key={at} at={[at * (width + gap), H - value, width, value]} fill={paint(at)} />)
}
const lying = (values: number[], paint: (at: number) => string, gap = 4) => {
  const height = (H - gap * (values.length - 1)) / values.length
  return values.map((value, at) => <Box key={at} at={[0, at * (height + gap), value, height]} fill={paint(at)} />)
}
const TextRow = ({ y, width }: { y: number; width: number }) => <Box at={[0, y, width, 3]} fill={GREY} />
const slice = (from: number, to: number, color: string) => {
  const point = (turn: number, radius: number) => `${(48 + radius * Math.sin(turn * 2 * Math.PI)).toFixed(2)} ${(32 - radius * Math.cos(turn * 2 * Math.PI)).toFixed(2)}`
  const large = to - from > .5 ? 1 : 0
  return <path key={from} d={`M${point(from, 30)}A30 30 0 ${large} 1 ${point(to, 30)}L${point(to, 16)}A16 16 0 ${large} 0 ${point(from, 16)}Z`} fill={color} />
}
const dots = (seed: number, count: number, paint: (at: number) => string, radius: (at: number) => number) => Array.from({ length: count }, (_, at) => {
  const across = ((at * 37 + seed * 11) % 89) + 4, down = 12 + ((at * 23 + seed * 7) % 38)
  return <circle key={at} cx={across} cy={down} r={radius(at)} fill={paint(at)} />
})
const Hexagon = ({ cx, cy, r, fill }: { cx: number; cy: number; r: number; fill: string }) =>
  <polygon fill={fill} points={[0, 1, 2, 3, 4, 5].map(side => `${(cx + r * Math.sin(side * Math.PI / 3)).toFixed(1)},${(cy + r * Math.cos(side * Math.PI / 3)).toFixed(1)}`).join(" ")} />
const mark = (state: 0 | 1 | 2, cx: number, cy: number) => state === 0 ? <circle cx={cx} cy={cy} r={3} fill="var(--gamma-status-ok)" />
  : state === 1 ? <polygon points={`${cx},${cy - 4} ${cx + 4},${cy + 3} ${cx - 4},${cy + 3}`} fill="var(--gamma-status-warning)" />
  : <polygon points={`${cx},${cy - 4} ${cx + 4},${cy} ${cx},${cy + 4} ${cx - 4},${cy}`} fill="var(--gamma-status-critical)" />

const stack = [wave(1, 48, 3), wave(2, 30, 4), wave(3, 16, 3)]
const level = (column: number, row: number, columns: number) => Math.max(0, 1 - Math.hypot((column / columns - .55) * 1.6, (row - 3) / 3.4) + Math.sin(column * 2.2) * .12)

export const CHART_SKETCHES: Readonly<Record<string, ReactNode>> = {
  timeseries: <><Line values={wave(4, 20, 7)} color={SKY} /><Line values={wave(1, 38, 4)} width={2.25} /><Line values={wave(7, 55, 2)} color={STEEL} /></>,
  "stacked-timeseries": <><Area top={stack[2]} bottom={stack[1]} color={INK} /><Area top={stack[1]} bottom={stack[0]} color={SKY} /><Area top={stack[0]} color={STEEL} /></>,
  "small-multiples": [0, 1, 2, 3].map(at => <g key={at} transform={`translate(${at % 2 * 51} ${Math.floor(at / 2) * 34}) scale(.47)`}><Line values={wave(at * 3 + 1, 34, 10, 14)} color={INK} width={3} /><path d="M0 62H96" stroke={RULE} strokeWidth={2} /></g>),
  "directional-traffic": <><Area top={wave(2, 14, 6)} bottom={wave(2, 32, 0)} color={INK} opacity={.18} /><Line values={wave(2, 14, 6)} /><Area top={wave(2, 32, 0)} bottom={wave(5, 50, 6)} color={STEEL} opacity={.18} /><Line values={wave(5, 50, 6)} color={STEEL} /><path d="M0 32H96" stroke={INK} /></>,
  "records-line": <><Line values={[50, 40, 34, 28, 18, 10]} width={2.25} />{[50, 40, 34, 28, 18, 10].map((y, at) => <circle key={at} cx={x(at, 6)} cy={y} r={2.5} fill={INK} />)}<Line values={[54, 50, 52, 44, 46, 38]} color={STEEL} />{[54, 50, 52, 44, 46, 38].map((y, at) => <circle key={at} cx={x(at, 6)} cy={y} r={2.5} fill={STEEL} />)}</>,
  streamgraph: <><Area top={wave(1, 12, 6)} bottom={wave(2, 24, 6)} color={GREY} /><Area top={wave(2, 24, 6)} bottom={wave(3, 38, 6)} color={SKY} /><Area top={wave(3, 38, 6)} bottom={wave(4, 48, 5)} color={STEEL} /><Area top={wave(4, 48, 5)} bottom={wave(5, 58, 4)} color={INK} /></>,
  stat: <>{[6, 20, 34].map(cx => <ellipse key={cx} cx={cx} cy={15} rx={4.5} ry={10} fill="none" stroke={INK} strokeWidth={4} />)}<Box at={[46, 21, 22, 5]} fill={GREY} /><Area top={wave(3, 46, 3)} color={INK} opacity={.12} /><Line values={wave(3, 46, 3)} /></>,
  "threshold-gauge": <><path d="M20 52A32 32 0 1 1 76 52" fill="none" stroke={QUIET} strokeWidth={10} /><path d="M20 52A32 32 0 0 1 62 9" fill="none" stroke={INK} strokeWidth={10} /><path d="M48 38L60 18" stroke={INK} strokeWidth={2} /></>,
  "slo-summary": <><Area top={[4, 8, 9, 14, 22, 24, 30, 34, 44, 46, 50]} color={INK} opacity={.12} /><path d="M0 4H9V8H22V14H34V22H48V30H60V38H72V46H84V52H96" fill="none" stroke={INK} strokeWidth={2.25} /><path d="M0 4L96 64" stroke={INK} strokeDasharray="4 3" /></>,
  bar: lying([96, 54, 42, 26, 16], at => at ? STEEL : INK),
  pie: <>{slice(0, .46, INK)}{slice(.47, .72, STEEL)}{slice(.73, .86, SKY)}{slice(.87, .99, GREY)}</>,
  "records-bar": <>{[14, 40, 22, 58, 48, 34].map((value, at) => <g key={at}><Box at={[at * 16.5, H - value, 6, value]} fill={INK} /><Box at={[at * 16.5 + 7, H - value * .3, 6, value * .3]} fill={SKY} /></g>)}</>,
  "record-treemap": <><Box at={[0, 0, 34, 64]} fill={RAMP[3]} /><Box at={[36, 0, 30, 36]} fill={RAMP[4]} /><Box at={[36, 38, 30, 26]} fill={RAMP[2]} /><Box at={[68, 0, 28, 24]} fill={RAMP[2]} /><Box at={[68, 26, 28, 20]} fill={RAMP[1]} /><Box at={[68, 48, 13, 16]} fill={RAMP[1]} /><Box at={[83, 48, 13, 16]} fill={RAMP[0]} /></>,
  "record-matrix": <Cells columns={4} rows={4} paint={(column, row) => RAMP[(column * 3 + row * 5) % 5]} />,
  "scatter-quadrant": <><path d="M0 0V64H96" fill="none" stroke={RULE} strokeWidth={1.5} /><path d="M50 0V64M0 32H96" stroke={RULE} strokeDasharray="3 3" />{dots(3, 11, at => at === 4 ? INK : STEEL, at => 1.8 + at % 4)}</>,
  "distribution-heatmap": <Cells columns={14} rows={7} gap={1} paint={(column, row) => RAMP[Math.min(4, Math.floor(level(column, row, 14) * 5))]} />,
  histogram: bars([8, 26, 50, 62, 48, 36, 24, 16, 10, 6, 3], at => at > 7 ? GREY : INK, 2),
  "box-plot": [[8, 22, 40, 56], [4, 14, 30, 48], [26, 34, 46, 58], [34, 40, 50, 60], [20, 30, 44, 54]].map(([top, upper, lower, bottom], at) => <g key={at}><path d={`M${9 + at * 19.5} ${top}V${bottom}`} stroke={INK} /><Box at={[3 + at * 19.5, upper, 12, lower - upper]} fill={SKY} /><Box at={[3 + at * 19.5, (upper + lower) / 2 - 1, 12, 2.4]} fill={INK} /></g>),
  heatmap: <Cells columns={4} rows={3} gap={3} paint={(column, row) => column === 0 && row === 1 ? WARN : column === 2 && row === 2 ? BAD : OK} />,
  "status-grid": <Cells columns={11} rows={5} paint={(column, row) => column === 5 && row === 1 ? WARN : column === 4 && row === 4 ? BAD : OK} />,
  "status-history": <Cells columns={24} rows={5} gap={0} paint={(column, row) => row === 0 && column > 8 && column < 13 ? BAD : row === 1 && column === 10 ? WARN : row === 3 && column > 17 ? GREY : OK} />,
  "uptime-calendar": <Cells columns={7} rows={5} paint={(column, row) => row === 0 && column < 2 || row === 4 && column > 3 ? QUIET : row === 2 && column > 0 && column < 3 ? WARN : row === 1 && column === 5 ? BAD : OK} />,
  "uptime-timeline": <Cells columns={30} rows={4} gap={1} paint={(column, row) => (column * 7 + row * 13) % 41 === 3 ? BAD : (column * 5 + row * 3) % 37 === 9 ? WARN : OK} />,
  "incident-calendar": <Cells columns={7} rows={5} paint={(column, row) => row === 0 && column < 3 ? null : RAMP[[0, 0, 1, 0, 2, 0, 0, 3, 0, 1, 0][(column * 5 + row * 3) % 11]]} />,
  table: <>{[0, 1, 2, 3, 4].map(at => <g key={at}><TextRow y={at * 14} width={30 - at * 3} /><Box at={[44, at * 14 - 1, [36, 20, 14, 10, 6][at], 6]} fill={INK} /><path d={`M0 ${at * 14 + 9}H96`} stroke={RULE} /></g>)}</>,
  "record-table": <>{([2, 2, 1, 1, 0] as const).map((state, at) => <g key={at}><TextRow y={at * 13 + 3} width={34 - at * 2} /><Box at={[46, at * 13 + 1, [26, 22, 16, 12, 8][at], 6]} fill={STEEL} />{mark(state, 88, at * 13 + 5)}<path d={`M0 ${at * 13 + 11}H96`} stroke={RULE} /></g>)}</>,
  "record-list": [0, 1, 2, 3].map(at => <g key={at} transform={`translate(${at % 2 * 51} ${Math.floor(at / 2) * 34})`}><path d="M0 1H44" stroke={INK} strokeWidth={2} /><Box at={[0, 7, 26, 5]} fill={INK} /><Box at={[0, 16, 40, 3]} fill={GREY} /><Box at={[0, 22, 30, 3]} fill={GREY} /></g>),
  traces: <><Box at={[0, 0, 96, 7]} fill={INK} /><Box at={[2, 11, 8, 7]} fill={SKY} /><Box at={[10, 22, 50, 7]} fill={STEEL} /><Box at={[16, 33, 40, 7]} fill={STEEL} /><Box at={[62, 44, 24, 7]} fill={GREY} /><Box at={[88, 55, 6, 7]} fill={INK} /></>,
  "geo-heatmap": <>{[[12, 20], [21, 20], [16.5, 28], [25.5, 28], [44, 18], [53, 18], [48.5, 26], [57.5, 26], [74, 24], [83, 24], [78.5, 32], [30, 48], [39, 48], [76, 50]].map(([cx, cy], at) => <Hexagon key={at} cx={cx} cy={cy} r={5} fill={RAMP[(at * 3 + 1) % 5]} />)}</>,
  "connection-map": <><path d="M4 18C14 6 30 10 34 20C30 30 24 28 22 40C14 34 4 30 4 18ZM44 14C56 4 86 6 92 18C86 30 74 28 68 36C60 32 46 28 44 14Z" fill={RULE} />{([[14, 20, 0], [28, 18, 0], [54, 18, 0], [62, 26, 1], [84, 20, 0], [76, 28, 2]] as const).map(([cx, cy, state], at) => <circle key={at} cx={cx} cy={cy} r={3.2} fill={["var(--gamma-status-ok)", "var(--gamma-status-warning)", "var(--gamma-status-critical)"][state]} />)}</>,
  "pipeline-topology": <><path d="M8 12C26 12 24 30 40 30M8 52C26 52 24 34 40 34M50 32C66 32 66 12 84 12M50 34C66 34 66 52 84 52" fill="none" stroke={SKY} strokeWidth={5} /><Box at={[0, 4, 9, 16]} fill={INK} /><Box at={[0, 44, 9, 16]} fill={INK} /><Box at={[40, 22, 10, 20]} fill={INK} /><Box at={[84, 4, 9, 16]} fill={INK} /><Box at={[84, 44, 9, 16]} fill={INK} /></>,
  "lock-tree": <><path d="M8 20C22 20 20 8 34 8H78M8 20C24 20 24 32 52 32M8 52C22 52 20 44 40 44M8 52C22 52 20 60 40 60" fill="none" stroke={INK} strokeWidth={1.5} /><circle cx={8} cy={20} r={5} fill="var(--gamma-status-critical)" /><circle cx={8} cy={52} r={5} fill="var(--gamma-status-critical)" />{[[34, 8], [56, 8], [80, 8], [54, 32], [42, 44], [42, 59]].map(([cx, cy]) => <circle key={`${cx} ${cy}`} cx={cx} cy={cy} r={4} fill={INK} />)}</>,
  "kubernetes-placement": <><Box at={[0, 0, 26, 18]} fill={INK} /><Box at={[0, 20, 26, 12]} fill={STEEL} /><Box at={[28, 0, 16, 32]} fill={INK} /><Box at={[0, 34, 18, 30]} fill={STEEL} /><Box at={[20, 34, 24, 14]} fill={SKY} /><Box at={[20, 50, 24, 14]} fill={STEEL} /><Box at={[52, 0, 20, 24]} fill={INK} /><Box at={[74, 0, 22, 14]} fill={INK} /><Box at={[74, 16, 22, 18]} fill={GREY} /><Box at={[52, 26, 20, 16]} fill={SKY} /><Box at={[52, 44, 20, 20]} fill={GREY} /><Box at={[74, 36, 22, 28]} fill={GREY} /></>,
  "kubernetes-resource-bars": <>{[70, 36, 78, 44, 14].map((value, at) => <g key={at}><Box at={[0, at * 13.4, 96, 10]} fill={QUIET} /><Box at={[0, at * 13.4, value, 10]} fill={INK} /></g>)}<path d="M58 0V64" stroke={STEEL} strokeWidth={2} /></>,
  "kubernetes-throttle-matrix": <Cells columns={12} rows={5} paint={(column, row) => RAMP[Math.max(0, Math.min(4, Math.round(4 - Math.abs(column - 6) * .8 - row * .8)))]} />,
  "kubernetes-resource-trend": <><path d="M0 8H96" stroke="var(--gamma-status-warning)" strokeWidth={1.5} /><path d="M0 34H96" stroke={INK} strokeDasharray="4 3" /><Area top={wave(6, 46, 7)} color={INK} opacity={.12} /><Line values={wave(6, 46, 7)} width={2} /></>,
}

/** The drawing of a chart type, or an empty frame for a type this list does not know yet. */
export function ChartSketch({ id, className }: { id: string; className?: string }) {
  return (
    <svg className={className} viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="xMinYMid meet" aria-hidden="true" focusable="false" data-chart-sketch={id}>
      {CHART_SKETCHES[id] ?? <rect x={1} y={1} width={W - 2} height={H - 2} fill="none" stroke={RULE} strokeWidth={1.5} strokeDasharray="4 3" />}
    </svg>
  )
}
