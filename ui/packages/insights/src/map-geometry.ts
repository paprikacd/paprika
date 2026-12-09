import { mesh, feature } from "topojson-client";
import type { Topology, GeometryCollection } from "topojson-specification";
import worldCountriesTopo from "world-atlas/countries-110m.json";
import usStatesTopo from "us-atlas/states-10m.json";

export interface CartographicLabel {
  readonly code: string;
  readonly name: string;
  readonly lon: number;
  readonly lat: number;
  readonly kind: "country" | "state";
  /** Minimum effective world magnification (`720 / viewBoxWidth`) required to display cleanly. */
  readonly minScale: number;
}

export interface VectorRegionFeature {
  readonly id: string;
  readonly name: string;
  readonly kind: "country" | "state";
  readonly path: string;
}

function projectLon(lon: number): number {
  return (lon + 180) * 2;
}

function projectLat(lat: number): number {
  return (90 - lat) * 2;
}

/**
 * Converts a list of GeoJSON LineStrings (lon/lat) into a single compact SVG path string
 * in our 720×360 WGS84 equirectangular coordinate space, splitting any antimeridian jumps.
 */
export function linesToSvgPath(lines: readonly (readonly [number, number][])[]): string {
  const segments: string[] = [];
  for (const line of lines) {
    if (line.length < 2) continue;
    let prevLon: number | null = null;
    let open = false;
    for (let i = 0; i < line.length; i++) {
      const [lon, lat] = line[i];
      if (!Number.isFinite(lon) || !Number.isFinite(lat)) {
        open = false;
        prevLon = null;
        continue;
      }
      const x = projectLon(lon);
      const y = projectLat(lat);
      const antimeridianJump = prevLon !== null && Math.abs(lon - prevLon) > 180;
      if (!open || antimeridianJump) {
        segments.push(`M${x.toFixed(2)},${y.toFixed(2)}`);
        open = true;
      } else {
        segments.push(`L${x.toFixed(2)},${y.toFixed(2)}`);
      }
      prevLon = lon;
    }
  }
  return segments.join("");
}

/**
 * Converts GeoJSON Polygon or MultiPolygon rings to an SVG path in 720×360 WGS84 space,
 * skipping malformed rings that cross the antimeridian horizontally.
 */
function polygonsToSvgPath(geometry: { type: string; coordinates: unknown }): string {
  const polys: number[][][][] =
    geometry.type === "Polygon"
      ? [geometry.coordinates as number[][][]]
      : geometry.type === "MultiPolygon"
        ? (geometry.coordinates as number[][][][])
        : [];
  const parts: string[] = [];
  for (const poly of polys) {
    for (const ring of poly) {
      if (ring.length < 3) continue;
      let crossesAntimeridian = false;
      for (let i = 1; i < ring.length; i++) {
        if (Math.abs(ring[i][0] - ring[i - 1][0]) > 180) {
          crossesAntimeridian = true;
          break;
        }
      }
      if (crossesAntimeridian) continue;
      let d = "";
      for (let i = 0; i < ring.length; i++) {
        const x = projectLon(ring[i][0]);
        const y = projectLat(ring[i][1]);
        d += `${i === 0 ? "M" : "L"}${x.toFixed(1)},${y.toFixed(1)}`;
      }
      parts.push(`${d}Z`);
    }
  }
  return parts.join("");
}

/**
 * Accurate WGS84 interior state/province border polylines for Australia, Canada, and the UK,
 * complementing the 50 US states from `us-atlas/states-10m.json`.
 */
const EXTRA_SUBNATIONAL_BORDERS: readonly (readonly [number, number][])[] = [
  // Australia: WA / NT + WA / SA along 129°E
  [[129.0, -14.8], [129.0, -31.7]],
  // Australia: NT / SA along 26°S
  [[129.0, -26.0], [138.0, -26.0]],
  // Australia: NT / QLD along 138°E
  [[138.0, -16.8], [138.0, -26.0]],
  // Australia: SA / QLD (26°S to 141°E, then south to 29°S)
  [[138.0, -26.0], [141.0, -26.0], [141.0, -29.0]],
  // Australia: SA / NSW & SA / VIC along 141°E
  [[141.0, -29.0], [141.0, -34.0], [140.96, -34.0], [140.96, -38.05]],
  // Australia: QLD / NSW (~29°S east to Tweed Heads)
  [[141.0, -29.0], [149.0, -29.0], [151.3, -28.6], [152.3, -28.3], [153.55, -28.16]],
  // Australia: NSW / VIC (Murray River east to Cape Howe)
  [[140.96, -34.0], [142.2, -34.2], [143.3, -34.7], [144.8, -36.1], [146.9, -36.05], [148.2, -36.8], [149.97, -37.5]],

  // Canada: 60°N territorial parallel (BC/YT, AB/NT, SK/NT, MB/NU)
  [[-139.05, 60.0], [-94.8, 60.0]],
  // Canada: BC / AB
  [[-120.0, 60.0], [-120.0, 54.0], [-118.4, 52.8], [-116.5, 51.4], [-114.07, 49.0]],
  // Canada: AB / SK along 110°W
  [[-110.0, 60.0], [-110.0, 49.0]],
  // Canada: SK / MB along ~102°W
  [[-102.0, 60.0], [-101.4, 49.0]],
  // Canada: MB / ON
  [[-95.15, 49.0], [-95.15, 52.8], [-88.95, 56.85]],
  // Canada: ON / QC
  [[-79.52, 51.4], [-79.52, 47.6], [-78.8, 46.7], [-76.8, 45.8], [-74.35, 45.2], [-74.66, 45.0]],
  // Canada: YT / NT
  [[-136.5, 68.8], [-135.0, 66.8], [-131.5, 64.8], [-128.0, 62.5], [-123.8, 60.0]],
  // Canada: NT / NU
  [[-102.0, 60.0], [-102.0, 64.2], [-110.0, 68.0], [-110.0, 70.0]],

  // UK: England / Scotland (Solway Firth to Berwick-upon-Tweed)
  [[-3.08, 54.98], [-2.55, 55.28], [-2.01, 55.77]],
  // UK: England / Wales
  [[-3.08, 53.22], [-3.05, 52.75], [-3.02, 52.1], [-2.68, 51.62]],
];

let cachedCountryBordersPath: string | null = null;
let cachedStateBordersPath: string | null = null;
let cachedCountryFeatures: VectorRegionFeature[] | null = null;

/**
 * Returns the Natural Earth 1:110m international country borders as an SVG path
 * in 720×360 equirectangular WGS84 coordinates. Computed once and memoized.
 */
export function getCountryBordersPath(): string {
  if (cachedCountryBordersPath !== null) return cachedCountryBordersPath;
  const topo = worldCountriesTopo as unknown as Topology<{ countries: GeometryCollection }>;
  const borderMesh = mesh(topo, topo.objects.countries, (a, b) => a !== b);
  cachedCountryBordersPath = linesToSvgPath(borderMesh.coordinates as [number, number][][]);
  return cachedCountryBordersPath;
}

/**
 * Returns US state borders (from `us-atlas/states-10m.json`) plus Australian states,
 * Canadian provinces, and UK nation borders in 720×360 WGS84 coordinates.
 */
export function getStateBordersPath(): string {
  if (cachedStateBordersPath !== null) return cachedStateBordersPath;
  const usTopo = usStatesTopo as unknown as Topology<{ states: GeometryCollection }>;
  const usMesh = mesh(usTopo, usTopo.objects.states, (a, b) => a !== b);
  const usPath = linesToSvgPath(usMesh.coordinates as [number, number][][]);
  const extraPath = linesToSvgPath(EXTRA_SUBNATIONAL_BORDERS);
  cachedStateBordersPath = `${usPath}${extraPath}`;
  return cachedStateBordersPath;
}

/**
 * Returns individual country polygon outlines for subtle hover highlighting and region naming.
 */
export function getCountryFeatures(): readonly VectorRegionFeature[] {
  if (cachedCountryFeatures !== null) return cachedCountryFeatures;
  const topo = worldCountriesTopo as unknown as Topology<{ countries: GeometryCollection<{ name?: string }> }>;
  const fc = feature(topo, topo.objects.countries);
  const result: VectorRegionFeature[] = [];
  for (const item of fc.features) {
    const name = item.properties?.name;
    if (!name || !item.geometry || !("coordinates" in item.geometry)) continue;
    const path = polygonsToSvgPath(item.geometry);
    if (!path) continue;
    result.push({
      id: String(item.id ?? name),
      name,
      kind: "country",
      path,
    });
  }
  cachedCountryFeatures = result;
  return cachedCountryFeatures;
}

export const MAP_CARTOGRAPHIC_LABELS: readonly CartographicLabel[] = [
  // Major countries (visible at global/continent scale)
  { code: "USA", name: "United States", lon: -98.5, lat: 39.5, kind: "country", minScale: 1.0 },
  { code: "CAN", name: "Canada", lon: -106.0, lat: 57.5, kind: "country", minScale: 1.0 },
  { code: "MEX", name: "Mexico", lon: -102.5, lat: 23.8, kind: "country", minScale: 1.2 },
  { code: "BRA", name: "Brazil", lon: -51.9, lat: -10.8, kind: "country", minScale: 1.0 },
  { code: "ARG", name: "Argentina", lon: -65.2, lat: -35.0, kind: "country", minScale: 1.2 },
  { code: "COL", name: "Colombia", lon: -73.1, lat: 4.1, kind: "country", minScale: 1.8 },
  { code: "CHL", name: "Chile", lon: -71.2, lat: -31.5, kind: "country", minScale: 1.8 },
  { code: "UK", name: "United Kingdom", lon: -2.2, lat: 54.2, kind: "country", minScale: 1.4 },
  { code: "IRL", name: "Ireland", lon: -8.1, lat: 53.3, kind: "country", minScale: 2.8 },
  { code: "FRA", name: "France", lon: 2.4, lat: 46.8, kind: "country", minScale: 1.6 },
  { code: "DEU", name: "Germany", lon: 10.4, lat: 51.2, kind: "country", minScale: 1.6 },
  { code: "ESP", name: "Spain", lon: -3.7, lat: 40.3, kind: "country", minScale: 1.6 },
  { code: "ITA", name: "Italy", lon: 12.6, lat: 42.9, kind: "country", minScale: 1.8 },
  { code: "POL", name: "Poland", lon: 19.2, lat: 52.1, kind: "country", minScale: 2.0 },
  { code: "NLD", name: "Netherlands", lon: 5.3, lat: 52.3, kind: "country", minScale: 3.2 },
  { code: "SWE", name: "Sweden", lon: 15.6, lat: 62.0, kind: "country", minScale: 1.8 },
  { code: "NOR", name: "Norway", lon: 8.5, lat: 61.5, kind: "country", minScale: 2.0 },
  { code: "FIN", name: "Finland", lon: 26.0, lat: 64.0, kind: "country", minScale: 2.0 },
  { code: "CHE", name: "Switzerland", lon: 8.2, lat: 46.8, kind: "country", minScale: 3.5 },
  { code: "AUT", name: "Austria", lon: 14.1, lat: 47.6, kind: "country", minScale: 3.4 },
  { code: "UKR", name: "Ukraine", lon: 31.4, lat: 49.0, kind: "country", minScale: 1.8 },
  { code: "TUR", name: "Turkey", lon: 35.2, lat: 39.0, kind: "country", minScale: 1.6 },
  { code: "EGY", name: "Egypt", lon: 30.8, lat: 26.8, kind: "country", minScale: 1.4 },
  { code: "NGA", name: "Nigeria", lon: 8.6, lat: 9.1, kind: "country", minScale: 1.6 },
  { code: "KEN", name: "Kenya", lon: 37.9, lat: 0.4, kind: "country", minScale: 1.8 },
  { code: "ZAF", name: "South Africa", lon: 24.5, lat: -29.0, kind: "country", minScale: 1.2 },
  { code: "SAU", name: "Saudi Arabia", lon: 45.0, lat: 24.0, kind: "country", minScale: 1.5 },
  { code: "ARE", name: "UAE", lon: 54.4, lat: 24.1, kind: "country", minScale: 2.6 },
  { code: "RUS", name: "Russia", lon: 94.0, lat: 62.5, kind: "country", minScale: 1.0 },
  { code: "IND", name: "India", lon: 79.0, lat: 21.8, kind: "country", minScale: 1.0 },
  { code: "CHN", name: "China", lon: 104.2, lat: 35.8, kind: "country", minScale: 1.0 },
  { code: "JPN", name: "Japan", lon: 138.2, lat: 36.4, kind: "country", minScale: 1.4 },
  { code: "KOR", name: "South Korea", lon: 127.8, lat: 36.4, kind: "country", minScale: 2.4 },
  { code: "SGP", name: "Singapore", lon: 103.8, lat: 1.35, kind: "country", minScale: 2.2 },
  { code: "IDN", name: "Indonesia", lon: 113.9, lat: -1.5, kind: "country", minScale: 1.5 },
  { code: "AUS", name: "Australia", lon: 134.5, lat: -25.5, kind: "country", minScale: 1.0 },
  { code: "NZL", name: "New Zealand", lon: 172.5, lat: -42.5, kind: "country", minScale: 1.8 },

  // US States (appear cleanly on US / North America / zoomed views)
  { code: "WA", name: "Washington", lon: -120.5, lat: 47.4, kind: "state", minScale: 2.8 },
  { code: "OR", name: "Oregon", lon: -120.5, lat: 44.0, kind: "state", minScale: 3.0 },
  { code: "CA", name: "California", lon: -119.4, lat: 37.2, kind: "state", minScale: 2.4 },
  { code: "NV", name: "Nevada", lon: -116.8, lat: 39.3, kind: "state", minScale: 3.4 },
  { code: "AZ", name: "Arizona", lon: -111.7, lat: 34.3, kind: "state", minScale: 3.2 },
  { code: "UT", name: "Utah", lon: -111.7, lat: 39.3, kind: "state", minScale: 3.6 },
  { code: "CO", name: "Colorado", lon: -105.5, lat: 39.0, kind: "state", minScale: 3.0 },
  { code: "NM", name: "New Mexico", lon: -106.0, lat: 34.5, kind: "state", minScale: 3.6 },
  { code: "MT", name: "Montana", lon: -109.6, lat: 47.0, kind: "state", minScale: 3.0 },
  { code: "WY", name: "Wyoming", lon: -107.5, lat: 43.0, kind: "state", minScale: 3.8 },
  { code: "TX", name: "Texas", lon: -99.3, lat: 31.5, kind: "state", minScale: 2.4 },
  { code: "OK", name: "Oklahoma", lon: -97.5, lat: 35.5, kind: "state", minScale: 3.8 },
  { code: "KS", name: "Kansas", lon: -98.4, lat: 38.5, kind: "state", minScale: 3.8 },
  { code: "NE", name: "Nebraska", lon: -99.8, lat: 41.5, kind: "state", minScale: 3.8 },
  { code: "MN", name: "Minnesota", lon: -94.3, lat: 46.2, kind: "state", minScale: 3.2 },
  { code: "IA", name: "Iowa", lon: -93.5, lat: 42.0, kind: "state", minScale: 4.0 },
  { code: "MO", name: "Missouri", lon: -92.5, lat: 38.4, kind: "state", minScale: 3.8 },
  { code: "IL", name: "Illinois", lon: -89.2, lat: 40.0, kind: "state", minScale: 3.2 },
  { code: "WI", name: "Wisconsin", lon: -89.8, lat: 44.6, kind: "state", minScale: 3.8 },
  { code: "MI", name: "Michigan", lon: -84.8, lat: 43.8, kind: "state", minScale: 3.4 },
  { code: "OH", name: "Ohio", lon: -82.7, lat: 40.3, kind: "state", minScale: 3.6 },
  { code: "GA", name: "Georgia", lon: -83.4, lat: 32.7, kind: "state", minScale: 3.2 },
  { code: "FL", name: "Florida", lon: -81.7, lat: 28.4, kind: "state", minScale: 2.6 },
  { code: "NC", name: "North Carolina", lon: -79.4, lat: 35.5, kind: "state", minScale: 3.6 },
  { code: "VA", name: "Virginia", lon: -78.6, lat: 37.5, kind: "state", minScale: 3.4 },
  { code: "PA", name: "Pennsylvania", lon: -77.8, lat: 40.9, kind: "state", minScale: 3.4 },
  { code: "NY", name: "New York", lon: -75.5, lat: 43.0, kind: "state", minScale: 2.6 },
  { code: "MA", name: "Massachusetts", lon: -71.8, lat: 42.3, kind: "state", minScale: 4.5 },

  // Australian States
  { code: "WA", name: "Western Australia", lon: 122.2, lat: -25.2, kind: "state", minScale: 2.6 },
  { code: "NT", name: "Northern Territory", lon: 133.5, lat: -19.8, kind: "state", minScale: 3.0 },
  { code: "SA", name: "South Australia", lon: 135.8, lat: -30.0, kind: "state", minScale: 3.0 },
  { code: "QLD", name: "Queensland", lon: 144.8, lat: -22.5, kind: "state", minScale: 2.6 },
  { code: "NSW", name: "New South Wales", lon: 147.0, lat: -32.4, kind: "state", minScale: 2.8 },
  { code: "VIC", name: "Victoria", lon: 144.5, lat: -36.8, kind: "state", minScale: 3.4 },
  { code: "TAS", name: "Tasmania", lon: 146.6, lat: -42.0, kind: "state", minScale: 3.8 },

  // Canadian Provinces
  { code: "BC", name: "British Columbia", lon: -125.0, lat: 54.0, kind: "state", minScale: 2.6 },
  { code: "AB", name: "Alberta", lon: -115.0, lat: 54.5, kind: "state", minScale: 2.8 },
  { code: "SK", name: "Saskatchewan", lon: -106.0, lat: 54.5, kind: "state", minScale: 3.2 },
  { code: "MB", name: "Manitoba", lon: -97.5, lat: 55.0, kind: "state", minScale: 3.2 },
  { code: "ON", name: "Ontario", lon: -85.0, lat: 50.5, kind: "state", minScale: 2.6 },
  { code: "QC", name: "Quebec", lon: -71.5, lat: 52.5, kind: "state", minScale: 2.6 },
];
