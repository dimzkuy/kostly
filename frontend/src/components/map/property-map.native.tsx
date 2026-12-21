import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { ActivityIndicator, Linking, Pressable, StyleSheet, Text, View } from 'react-native';
import { WebView, type WebViewMessageEvent, type WebViewProps } from 'react-native-webview';

import { AppIcon } from '@/components/ui/app-icon';
import { Palette } from '@/constants/theme';
import {
  isValidCoordinatePair,
  MAP_TILE_CONFIG,
  type PropertyMapProps,
} from './property-map.types';

interface WebViewHandle {
  injectJavaScript: (script: string) => void;
}

const TypedWebView = WebView as unknown as React.ComponentType<
  WebViewProps & { ref?: React.Ref<WebViewHandle> }
>;

function buildLeafletHtml(params: {
  initialLat: number | null;
  initialLng: number | null;
  interactive: boolean;
  markerTitle: string;
}): string {
  const safeConfig = JSON.stringify({
    initialLat: params.initialLat,
    initialLng: params.initialLng,
    interactive: params.interactive,
    markerTitle: params.markerTitle,
    tileUrl: MAP_TILE_CONFIG.urlTemplate,
    maxZoom: MAP_TILE_CONFIG.maxZoom,
    defaultCenter: MAP_TILE_CONFIG.defaultCenter,
    defaultZoom: MAP_TILE_CONFIG.defaultZoom,
    selectedZoom: MAP_TILE_CONFIG.selectedZoom,
  });

  return `<!DOCTYPE html>
<html lang="id">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0, maximum-scale=1.0, user-scalable=no" />
  <link rel="stylesheet" href="https://unpkg.com/leaflet@1.9.4/dist/leaflet.css" />
  <style>
    html, body, #map { margin: 0; padding: 0; width: 100%; height: 100%; background: #F1F5F9; }
    .leaflet-control-attribution { font-size: 10px; }
  </style>
</head>
<body>
  <div id="map"></div>
  <script src="https://unpkg.com/leaflet@1.9.4/dist/leaflet.js"></script>
  <script>
    (function () {
      if (typeof L === 'undefined') {
        if (window.ReactNativeWebView) {
          window.ReactNativeWebView.postMessage(JSON.stringify({ type: 'MAP_ERROR', message: 'Leaflet failed to load.' }));
        }
        return;
      }

      var cfg = ${safeConfig};
      var hasInitial = typeof cfg.initialLat === 'number' && typeof cfg.initialLng === 'number';
      var center = hasInitial ? [cfg.initialLat, cfg.initialLng] : [cfg.defaultCenter.latitude, cfg.defaultCenter.longitude];
      var zoom = hasInitial ? cfg.selectedZoom : cfg.defaultZoom;

      var map = L.map('map', { zoomControl: true, attributionControl: false }).setView(center, zoom);
      var tileLayer = L.tileLayer(cfg.tileUrl, { maxZoom: cfg.maxZoom });
      tileLayer.on('tileerror', function () {
        if (window.ReactNativeWebView) {
          window.ReactNativeWebView.postMessage(JSON.stringify({ type: 'TILE_ERROR' }));
        }
      });
      tileLayer.addTo(map);

      var marker = null;
      var pinIcon = L.divIcon({
        className: 'kostly-pin',
        html: '<div style="width:22px;height:22px;border-radius:9999px;background:#2563EB;border:3px solid #FFFFFF;box-shadow:0 2px 6px rgba(15,23,42,0.35);"></div>',
        iconSize: [22, 22],
        iconAnchor: [11, 11]
      });

      function emitCoords(lat, lng) {
        if (window.ReactNativeWebView) {
          window.ReactNativeWebView.postMessage(JSON.stringify({
            type: 'COORDINATE_CHANGE',
            latitude: Number(lat.toFixed(6)),
            longitude: Number(lng.toFixed(6))
          }));
        }
      }

      function setMarker(lat, lng, panTo) {
        if (typeof lat !== 'number' || typeof lng !== 'number' || !isFinite(lat) || !isFinite(lng)) return;
        if (!marker) {
          marker = L.marker([lat, lng], { draggable: cfg.interactive, icon: pinIcon }).addTo(map);
          if (cfg.markerTitle) {
            marker.bindPopup(cfg.markerTitle);
          }
          if (cfg.interactive) {
            marker.on('dragend', function () {
              var pos = marker.getLatLng();
              emitCoords(pos.lat, pos.lng);
            });
          }
        } else {
          marker.setLatLng([lat, lng]);
        }
        if (panTo) {
          map.setView([lat, lng], cfg.selectedZoom);
        }
      }

      if (hasInitial) {
        setMarker(cfg.initialLat, cfg.initialLng, false);
      }

      if (cfg.interactive) {
        map.on('click', function (e) {
          setMarker(e.latlng.lat, e.latlng.lng, false);
          emitCoords(e.latlng.lat, e.latlng.lng);
        });
      }

      window.__kostlySetLocation = function (lat, lng) {
        setMarker(lat, lng, true);
      };

      window.__kostlyResetLocation = function () {
        if (marker) {
          map.removeLayer(marker);
          marker = null;
        }
        map.setView([cfg.defaultCenter.latitude, cfg.defaultCenter.longitude], cfg.defaultZoom);
      };
    })();
  </script>
</body>
</html>`;
}

export function PropertyMap({
  latitude,
  longitude,
  interactive = false,
  onChangeCoordinate,
  markerTitle = 'Lokasi Properti',
  height = 240,
}: PropertyMapProps) {
  const webViewRef = useRef<WebViewHandle | null>(null);
  const [isLoading, setIsLoading] = useState(true);
  const [hasError, setHasError] = useState(false);

  const [initialCoords] = useState(() => ({ latitude, longitude }));

  const html = useMemo(
    () =>
      buildLeafletHtml({
        initialLat: initialCoords.latitude,
        initialLng: initialCoords.longitude,
        interactive,
        markerTitle,
      }),
    [initialCoords.latitude, initialCoords.longitude, interactive, markerTitle]
  );

  useEffect(() => {
    if (!webViewRef.current || isLoading || hasError) return;
    if (isValidCoordinatePair(latitude, longitude) && typeof longitude === 'number') {
      const safeLat = Number(latitude);
      const safeLng = Number(longitude);
      webViewRef.current.injectJavaScript(
        `window.__kostlySetLocation && window.__kostlySetLocation(${safeLat}, ${safeLng}); true;`
      );
    } else if (latitude === null && longitude === null) {
      webViewRef.current.injectJavaScript(
        `window.__kostlyResetLocation && window.__kostlyResetLocation(); true;`
      );
    }
  }, [latitude, longitude, isLoading, hasError]);

  const handleMessage = useCallback(
    (event: WebViewMessageEvent) => {
      try {
        const parsed = JSON.parse(event.nativeEvent.data) as {
          type?: unknown;
          latitude?: unknown;
          longitude?: unknown;
        };
        if (parsed.type === 'MAP_ERROR') {
          setHasError(true);
          return;
        }
        if (parsed.type === 'COORDINATE_CHANGE') {
          if (!interactive || !onChangeCoordinate) return;
          if (
            typeof parsed.latitude === 'number' &&
            typeof parsed.longitude === 'number' &&
            isValidCoordinatePair(parsed.latitude, parsed.longitude)
          ) {
            onChangeCoordinate({
              latitude: Number(parsed.latitude.toFixed(6)),
              longitude: Number(parsed.longitude.toFixed(6)),
            });
          }
        }
      } catch {
        // Ignore malformed messages from WebView.
      }
    },
    [interactive, onChangeCoordinate]
  );

  return (
    <View style={[styles.container, { height }]}>
      {hasError ? (
        <View style={styles.fallbackBox}>
          <AppIcon name="map" size={26} color={Palette.neutral[400]} />
          <Text style={styles.fallbackTitle}>Peta gagal dimuat</Text>
          <Text style={styles.fallbackSub}>
            Periksa koneksi internet Anda lalu coba muat ulang peta.
          </Text>
          <Pressable
            onPress={() => {
              setHasError(false);
              setIsLoading(true);
            }}
            style={styles.retryBtn}>
            <Text style={styles.retryBtnText}>Muat Ulang Peta</Text>
          </Pressable>
        </View>
      ) : (
        <>
          <TypedWebView
            ref={webViewRef}
            source={{ html, baseUrl: 'https://kostly.app' }}
            originWhitelist={['https://*', 'about:blank']}
            javaScriptEnabled
            nestedScrollEnabled
            scrollEnabled={false}
            onMessage={handleMessage}
            onLoadStart={() => setIsLoading(true)}
            onLoadEnd={() => setIsLoading(false)}
            onError={() => {
              setIsLoading(false);
              setHasError(true);
            }}
            onHttpError={() => {
              setIsLoading(false);
              setHasError(true);
            }}
            style={styles.webview}
          />
          {isLoading && (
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
        </>
      )}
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
  webview: {
    flex: 1,
    backgroundColor: 'transparent',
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
  fallbackBox: {
    flex: 1,
    alignItems: 'center',
    justifyContent: 'center',
    padding: 16,
    gap: 6,
  },
  fallbackTitle: {
    fontSize: 14,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: Palette.neutral[800],
  },
  fallbackSub: {
    fontSize: 12,
    fontFamily: 'Inter_400Regular',
    color: Palette.neutral[500],
    textAlign: 'center',
  },
  retryBtn: {
    marginTop: 4,
    backgroundColor: Palette.primary[600],
    paddingHorizontal: 14,
    paddingVertical: 7,
    borderRadius: 10,
  },
  retryBtnText: {
    fontSize: 12,
    fontFamily: 'Inter_600SemiBold',
    fontWeight: '600',
    color: '#FFFFFF',
  },
  attributionBadge: {
    position: 'absolute',
    right: 6,
    bottom: 6,
    backgroundColor: 'rgba(255, 255, 255, 0.88)',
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
