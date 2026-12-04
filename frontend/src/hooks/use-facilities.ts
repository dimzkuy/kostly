import { useCallback, useEffect, useState } from 'react';

import { useApp } from '@/context/app-context';
import { ApiError, getFacilities } from '@/lib/api';
import type { FacilityItem } from '@/types/kostly';

interface UseFacilitiesResult {
  facilities: FacilityItem[];
  isLoading: boolean;
  error: string | null;
  reload: () => void;
}

export function useFacilities(): UseFacilitiesResult {
  const { isAuthenticated, isAuthLoading } = useApp();
  const [facilities, setFacilities] = useState<FacilityItem[]>([]);
  const [isLoading, setIsLoading] = useState<boolean>(true);
  const [error, setError] = useState<string | null>(null);
  const [reloadSeq, setReloadSeq] = useState(0);

  const reload = useCallback(() => {
    setReloadSeq((n) => n + 1);
  }, []);

  useEffect(() => {
    if (isAuthLoading) {
      return;
    }

    if (!isAuthenticated) {
      queueMicrotask(() => {
        setFacilities([]);
        setError('Silakan masuk terlebih dahulu untuk memuat daftar fasilitas.');
        setIsLoading(false);
      });
      return;
    }

    const controller = new AbortController();
    queueMicrotask(() => {
      if (controller.signal.aborted) return;
      setIsLoading(true);
      setError(null);

      void getFacilities(controller.signal)
        .then((items) => {
          if (controller.signal.aborted) return;
          setFacilities(items);
          setError(null);
        })
        .catch((err: unknown) => {
          if (controller.signal.aborted) return;
          if (err instanceof DOMException && err.name === 'AbortError') return;
          const msg =
            err instanceof ApiError
              ? err.message
              : 'Gagal memuat daftar fasilitas dari server.';
          setError(msg);
        })
        .finally(() => {
          if (!controller.signal.aborted) {
            setIsLoading(false);
          }
        });
    });

    return () => {
      controller.abort();
    };
  }, [isAuthenticated, isAuthLoading, reloadSeq]);

  return { facilities, isLoading, error, reload };
}
