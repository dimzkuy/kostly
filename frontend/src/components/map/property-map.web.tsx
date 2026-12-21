import React, { useEffect, useRef, useState } from 'react';
import { ActivityIndicator, Linking, Pressable, StyleSheet, Text, View } from 'react-native';
import type * as LeafletNS from 'leaflet';

import { Palette } from '@/constants/theme';
import {
  isValidCoordinatePair,
  MAP_TILE_CONFIG,
  type PropertyMapProps,
} from './property-map.types';

const LEAFLET_CSS_ID = 'kostly-leaflet-css';
const LEAFLET_CSS_URL = 'https://unpkg.com/leaflet@1.9.4/dist/leaflet.css';

function ensureLeafletCss(): void {
  if (typeof document === 'undefined') return;
  if (document.getElementById(LEAFLET_CSS_ID)) return;
  const link = document.createElement('link');
  link.id = LEAFLET_CSS_ID;
  link.rel = 'stylesheet';
  link.href = LEAFLET_CSS_URL;
  document.head.appendChild(link);
}

export function PropertyMap({
  latitude,
  longitude,
  interactive = false,
  onChangeCoordinate,
  markerTitle = 'Lokasi Properti',
  height = 240,
}: PropertyMapProps) {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const mapRef = useRef<LeafletNS.Map | null>(null);
  const markerRef = useRef<LeafletNS.Marker | null>(null);
  const leafletRef = useRef<typeof LeafletNS | null>(null);
  const onChangeRef = useRef(onChangeCoordinate);
  useEffect(() => {
    onChangeRef.current = onChangeCoordinate;
  }, [onChangeCoordinate]);

  const [isMapReady, setIsMapReady] = useState(false);

  const initialCoordsRef = useRef({ latitude, longitude });

  useEffect(() => {
    if (typeof window === 'undefined' || !containerRef.current) return;

    let cancelled = false;
    ensureLeafletCss();

    void import('leaflet').then((LModule) => {
      if (cancelled || !containerRef.current || mapRef.current) return;

      const L = (LModule.default ?? LModule) as typeof LeafletNS;
      leafletRef.current = L;

      const initLat = initialCoordsRef.current.latitude;
      const initLng = initialCoordsRef.current.longitude;
      const hasInit = isValidCoordinatePair(initLat, initLng) && typeof initLng === 'number';
      const center: [number, number] = hasInit
        ? [initLat as number, initLng as number]
        : [MAP_TILE_CONFIG.defaultCenter.latitude, MAP_TILE_CONFIG.defaultCenter.longitude];
      const zoom = hasInit ? MAP_TILE_CONFIG.selectedZoom : MAP_TILE_CONFIG.defaultZoom;

      const map = L.map(containerRef.current, {
        zoomControl: true,
        attributionControl: false,
      }).setView(center, zoom);

      L.tileLayer(MAP_TILE_CONFIG.urlTemplate, {
        maxZoom: MAP_TILE_CONFIG.maxZoom,
      }).addTo(map);

      const pinIcon = L.divIcon({
        className: 'kostly-map-pin',
        html: '<div style="width:22px;height:22px;border-radius:9999px;background:#2563EB;border:3px solid #FFFFFF;box-shadow:0 2px 6px rgba(15,23,42,0.35);"></div>',
        iconSize: [22, 22],
        iconAnchor: [11, 11],
      });

      const placeOrMoveMarker = (lat: number, lng: number, pan: boolean) => {
        if (!markerRef.current) {
          const m = L.marker([lat, lng], { draggable: interactive, icon: pinIcon }).addTo(map);
          if (markerTitle) {
            m.bindPopup(markerTitle);
          }
          if (interactive) {
            m.on('dragend', () => {
              const pos = m.getLatLng();
              onChangeRef.current?.({
                latitude: Number(pos.lat.toFixed(6)),
                longitude: Number(pos.lng.toFixed(6)),
              });
            });
          }
          markerRef.current = m;
        } else {
          markerRef.current.setLatLng([lat, lng]);
        }
        if (pan) {
          map.setView([lat, lng], MAP_TILE_CONFIG.selectedZoom);
        }
      };

      if (hasInit) {
        placeOrMoveMarker(initLat as number, initLng as number, false);
      }

      if (interactive) {
        map.on('click', (e: LeafletNS.LeafletMouseEvent) => {
          const lat = Number(e.latlng.lat.toFixed(6));
          const lng = Number(e.latlng.lng.toFixed(6));
          placeOrMoveMarker(lat, lng, false);
          onChangeRef.current?.({ latitude: lat, longitude: lng });
        });
      }

      mapRef.current = map;
      setIsMapReady(true);
    });

    return () => {
      cancelled = true;
      if (mapRef.current) {
        mapRef.current.remove();
        mapRef.current = null;
      }
      markerRef.current = null;
      leafletRef.current = null;
    };
  }, [interactive, markerTitle]);

  useEffect(() => {
    const map = mapRef.current;
    const L = leafletRef.current;
    if (!map || !L || !isMapReady) return;

    if (isValidCoordinatePair(latitude, longitude) && typeof longitude === 'number') {
      const lat = Number(latitude);
      const lng = Number(longitude);
      if (!markerRef.current) {
        const pinIcon = L.divIcon({
          className: 'kostly-map-pin',
          html: '<div style="width:22px;height:22px;border-radius:9999px;background:#2563EB;border:3px solid #FFFFFF;box-shadow:0 2px 6px rgba(15,23,42,0.35);"></div>',
          iconSize: [22, 22],
          iconAnchor: [11, 11],
        });
        const m = L.marker([lat, lng], { draggable: interactive, icon: pinIcon }).addTo(map);
        if (markerTitle) {
          m.bindPopup(markerTitle);
        }
        if (interactive) {
          m.on('dragend', () => {
            const pos = m.getLatLng();
            onChangeRef.current?.({
              latitude: Number(pos.lat.toFixed(6)),
              longitude: Number(pos.lng.toFixed(6)),
            });
          });
        }
        markerRef.current = m;
      } else {
        markerRef.current.setLatLng([lat, lng]);
      }
      map.setView([lat, lng], MAP_TILE_CONFIG.selectedZoom);
    } else if (latitude === null && longitude === null) {
      if (markerRef.current) {
        map.removeLayer(markerRef.current);
        markerRef.current = null;
      }
      map.setView(
        [MAP_TILE_CONFIG.defaultCenter.latitude, MAP_TILE_CONFIG.defaultCenter.longitude],
        MAP_TILE_CONFIG.defaultZoom
      );
    }
  }, [latitude, longitude, interactive, markerTitle, isMapReady]);

  return (
    <View style={[styles.container, { height }]}>
      <div ref={containerRef} style={{ width: '100%', height: '100%' }} />
      {!isMapReady && (
        <View style={styles.loadingOverlay}>
          <ActivityIndicator size="small" color={Palette.primary[600]} />
          <Text style={styles.loadingText}>Memuat peta...</Text>
        </View>
      )}
      <Pressable
        onPress={() => void Linking.openURL(MAP_TILE_CONFIG.attributionUrl)}
        style={styles.attributionBadge}>
        <Text style={styles.attributionText}>{MAP_TILE_CONFIG.attributionText}</Text>
      </Pressable>
    </View>
  );
}

const styles = StyleSheet.create({
  container: {
    width: '100%',
    borderRadius: 14,
    overflow: 'hidden',
    borderWidth: 1,
    borderColor: Palette.neutral[200],
    backgroundColor: Palette.neutral[100],
    position: 'relative',
  },
  loadingOverlay: {
    ...StyleSheet.absoluteFill,
    backgroundColor: 'rgba(248, 250, 252, 0.88)',
    alignItems: 'center',
    justifyContent: 'center',
    gap: 6,
  },
  loadingText: {
    fontSize: 12,
    fontFamily: 'Inter_500Medium',
    color: Palette.neutral[600],
  },
  attributionBadge: {
    position: 'absolute',
    right: 6,
    bottom: 6,
    zIndex: 500,
    backgroundColor: 'rgba(255, 255, 255, 0.9)',
    paddingHorizontal: 7,
    paddingVertical: 3,
    borderRadius: 6,
  },
  attributionText: {
    fontSize: 10,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[700],
  },
});
