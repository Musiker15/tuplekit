// SPDX-License-Identifier: AGPL-3.0-only
import { useCallback, useEffect, useState } from "react";

/**
 * Loads data when the component mounts; reload() fetches again. The fetcher
 * must be stable (wrap it in useCallback). A result that arrives after the
 * component unmounted is dropped.
 */
export function useLoad<T>(fetcher: () => Promise<T>) {
  const [data, setData] = useState<T | null>(null);
  const [error, setError] = useState<unknown>(null);
  useEffect(() => {
    let active = true;
    fetcher().then(
      (d) => {
        if (!active) return;
        setData(d);
        setError(null);
      },
      (e: unknown) => {
        if (active) setError(e);
      },
    );
    return () => {
      active = false;
    };
  }, [fetcher]);
  const reload = useCallback(() => {
    fetcher().then(
      (d) => {
        setData(d);
        setError(null);
      },
      (e: unknown) => setError(e),
    );
  }, [fetcher]);
  return { data, error, reload };
}
