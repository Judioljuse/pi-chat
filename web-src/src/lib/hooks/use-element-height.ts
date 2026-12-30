"use client";

import { type RefObject, useLayoutEffect, useState } from "react";

export function useElementHeight(
  ref: RefObject<HTMLElement | null>,
  active = true,
) {
  const [height, setHeight] = useState(0);

  useLayoutEffect(() => {
    const node = ref.current;
    if (!node || !active) return;
    const measure = () => setHeight(node.offsetHeight);
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(node);
    return () => observer.disconnect();
  }, [ref, active]);

  return height;
}
