// SPDX-License-Identifier: AGPL-3.0-only
import { useCallback, useEffect, useRef, useState } from "react";

type State<T> = { source: unknown; data: T | null; error: unknown };

/**
 * Loads data when the component mounts and whenever the fetcher changes;
 * reload() fetches again. The fetcher must be stable (wrap it in
 * useCallback). Data and errors belong to the fetcher that produced them:
 * after the fetcher changes, the old result is not returned anymore, and a
 * result that arrives after a newer call started, or after the component
 * unmounted, is dropped. reload() resolves once its call has settled.
 */
export function useLoad<T>(fetcher: () => Promise<T>) {
  const [state, setState] = useState<State<T>>({ source: null, data: null, error: null });
  const latest = useRef(0);
  const run = useCallback((): Promise<void> => {
    const call = ++latest.current;
    return fetcher().then(
      (data) => {
        if (call === latest.current) setState({ source: fetcher, data, error: null });
      },
      (error: unknown) => {
        if (call !== latest.current) return;
        // A failed reload keeps the data of the same fetcher.
        setState((s) => ({ source: fetcher, data: s.source === fetcher ? s.data : null, error }));
      },
    );
  }, [fetcher]);
  useEffect(() => {
    void run();
    // Invalidates the call in flight when the fetcher changes or the
    // component unmounts.
    const counter = latest;
    return () => {
      counter.current++;
    };
  }, [run]);
  const current = state.source === fetcher;
  return {
    data: current ? state.data : null,
    error: current ? state.error : null,
    reload: run,
  };
}
