export type MapRegionId =
  | "global"
  | "north-america"
  | "europe"
  | "asia-pacific"
  | "south-america"
  | "africa"
  | "oceania"
  | "us"
  | "ca"
  | "uk"
  | "de"
  | "au"
  | "jp"
  | "in"
  | "br";

export interface MapRegionDef {
  id: MapRegionId;
  label: string;
  group: "World" | "Continent" | "Country";
  lonMin: number;
  lonMax: number;
  latMin: number;
  latMax: number;
  gridStep: number;
  /** Whether sub-national state/province borders should default on when viewing this region. */
  defaultStateBorders?: boolean;
}

export const MAP_REGIONS: Readonly<Record<MapRegionId, MapRegionDef>> = {
  global: { id: "global", label: "Global", group: "World", lonMin: -180, lonMax: 180, latMin: -90, latMax: 90, gridStep: 60 },
  "north-america": { id: "north-america", label: "North America", group: "Continent", lonMin: -168, lonMax: -52, latMin: 12, latMax: 72, gridStep: 20, defaultStateBorders: true },
  europe: { id: "europe", label: "Europe", group: "Continent", lonMin: -14, lonMax: 42, latMin: 34, latMax: 71, gridStep: 10 },
  "asia-pacific": { id: "asia-pacific", label: "Asia-Pacific", group: "Continent", lonMin: 68, lonMax: 162, latMin: -14, latMax: 56, gridStep: 20 },
  "south-america": { id: "south-america", label: "South America", group: "Continent", lonMin: -86, lonMax: -32, latMin: -58, latMax: 15, gridStep: 15 },
  africa: { id: "africa", label: "Africa", group: "Continent", lonMin: -22, lonMax: 56, latMin: -38, latMax: 38, gridStep: 15 },
  oceania: { id: "oceania", label: "Oceania", group: "Continent", lonMin: 108, lonMax: 180, latMin: -48, latMax: 4, gridStep: 15, defaultStateBorders: true },
  us: { id: "us", label: "United States", group: "Country", lonMin: -128, lonMax: -64, latMin: 22, latMax: 52, gridStep: 10, defaultStateBorders: true },
  ca: { id: "ca", label: "Canada", group: "Country", lonMin: -142, lonMax: -52, latMin: 41, latMax: 72, gridStep: 15, defaultStateBorders: true },
  uk: { id: "uk", label: "United Kingdom", group: "Country", lonMin: -11, lonMax: 4, latMin: 49, latMax: 61, gridStep: 5, defaultStateBorders: true },
  de: { id: "de", label: "Germany & Central EU", group: "Country", lonMin: 2, lonMax: 18, latMin: 45, latMax: 56, gridStep: 4 },
  au: { id: "au", label: "Australia", group: "Country", lonMin: 111, lonMax: 156, latMin: -45, latMax: -9, gridStep: 10, defaultStateBorders: true },
  jp: { id: "jp", label: "Japan", group: "Country", lonMin: 127, lonMax: 148, latMin: 29, latMax: 46, gridStep: 5 },
  in: { id: "in", label: "India", group: "Country", lonMin: 66, lonMax: 99, latMin: 6, latMax: 37, gridStep: 10 },
  br: { id: "br", label: "Brazil", group: "Country", lonMin: -76, lonMax: -33, latMin: -35, latMax: 7, gridStep: 10 },
};

export const MAP_REGION_OPTIONS: readonly MapRegionDef[] = Object.values(MAP_REGIONS);

export interface MapViewport {
  region: MapRegionDef;
  x0: number;
  y0: number;
  width: number;
  height: number;
  aspect: number;
  viewBox: string;
}

/**
 * Computes the SVG viewBox and plane aspect ratio for a geographic region in the
 * 720x360 WGS84 equirectangular coordinate space used by `worldLandPath`.
 */
export function regionViewport(regionId: MapRegionId = "global"): MapViewport {
  const region = MAP_REGIONS[regionId] ?? MAP_REGIONS.global;
  const x0 = (region.lonMin + 180) * 2;
  const x1 = (region.lonMax + 180) * 2;
  const y0 = (90 - region.latMax) * 2;
  const y1 = (90 - region.latMin) * 2;
  const width = Math.max(1, x1 - x0);
  const height = Math.max(1, y1 - y0);
  const aspect = width / height;
  return {
    region,
    x0,
    y0,
    width,
    height,
    aspect,
    viewBox: `${x0} ${y0} ${width} ${height}`,
  };
}

/**
 * Projects WGS84 latitude/longitude onto normalized [0, 1] x [0, 1] coordinates
 * inside the active regional viewport.
 */
export function projectToRegion(lat: number, lon: number, regionId: MapRegionId = "global"): { x: number; y: number; inside: boolean } {
  const vp = regionViewport(regionId);
  const svgX = (lon + 180) * 2;
  const svgY = (90 - lat) * 2;
  const x = (svgX - vp.x0) / vp.width;
  const y = (svgY - vp.y0) / vp.height;
  const inside = x >= -0.02 && x <= 1.02 && y >= -0.02 && y <= 1.02;
  return { x, y, inside };
}

export function formatLatLabel(lat: number): string {
  if (lat === 0) return "0°";
  return `${Math.abs(lat)}°${lat > 0 ? "N" : "S"}`;
}

export function formatLonLabel(lon: number): string {
  if (lon === 0) return "0°";
  return `${Math.abs(lon)}°${lon > 0 ? "E" : "W"}`;
}
