export interface MapCoordinate {
  latitude: number;
  longitude: number;
}

export interface PropertyMapProps {
  latitude: number | null;
  longitude: number | null;
  interactive?: boolean;
  onChangeCoordinate?: (coords: MapCoordinate | null) => void;
  markerTitle?: string;
  height?: number;
}

export const MAP_TILE_CONFIG = {
  urlTemplate: 'https://tile.openstreetmap.org/{z}/{x}/{y}.png',
  attributionText: '© OpenStreetMap contributors',
  attributionUrl: 'https://www.openstreetmap.org/copyright',
  maxZoom: 19,
  defaultCenter: { latitude: -6.2088, longitude: 106.8456 } as MapCoordinate,
  defaultZoom: 12,
  selectedZoom: 16,
} as const;

export function isValidCoordinatePair(
  lat: unknown,
  lng: unknown
): lat is number {
  return (
    typeof lat === 'number' &&
    typeof lng === 'number' &&
    Number.isFinite(lat) &&
    Number.isFinite(lng) &&
    lat >= -90 &&
    lat <= 90 &&
    lng >= -180 &&
    lng <= 180
  );
}
