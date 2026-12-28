import { useCallback, useEffect, useRef, useState } from "react";

export function useResource<T>(load: () => Promise<T>, intervalMs = 0) {
  const [data, setData] = useState<T>();
  const [error, setError] = useState<Error>();
  const [isLoading, setLoading] = useState(true);
  const sequence = useRef(0);
  const loadRef = useRef(load);
  loadRef.current = load;
  const reload = useCallback(async () => {
    const current = ++sequence.current;
    setLoading(true);
    try {
      const value = await loadRef.current();
      if (current === sequence.current) {
        setData(value);
        setError(undefined);
      }
    } catch (failure) {
      if (current === sequence.current)
        setError(
          failure instanceof Error
            ? failure
            : new Error("Could not load Redline."),
        );
    } finally {
      if (current === sequence.current) setLoading(false);
    }
  }, []);
  useEffect(() => {
    void reload();
    const timer = intervalMs
      ? setInterval(() => void reload(), intervalMs)
      : undefined;
    return () => {
      ++sequence.current;
      if (timer) clearInterval(timer);
    };
  }, [reload, intervalMs]);
  return { data, error, isLoading, reload };
}
