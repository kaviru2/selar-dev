"use client";

// WorkshopCode.tsx — shares the participant code between the flow (which
// loads it from /api/workshop/state) and the header pill in the /workshop
// layout, so the code is visible on every step (the draw step asks
// participants to write it on their paper).

import { createContext, useContext, useEffect, useState } from "react";

const Ctx = createContext<{ code: string; setCode: (c: string) => void }>({ code: "", setCode: () => {} });

export function WorkshopCodeProvider({ children }: { children: React.ReactNode }) {
  const [code, setCode] = useState("");
  // The sticky reading timer sits just under the sticky header. The header's
  // height changes with the code pill and text wrapping, so publish it as a
  // CSS variable instead of hard-coding it.
  useEffect(() => {
    const top = document.querySelector<HTMLElement>(".ws-top");
    if (!top || typeof ResizeObserver === "undefined") return;
    const set = () => document.documentElement.style.setProperty("--ws-top-h", `${Math.ceil(top.getBoundingClientRect().height)}px`);
    set();
    const ro = new ResizeObserver(set);
    ro.observe(top);
    return () => ro.disconnect();
  }, []);
  return <Ctx.Provider value={{ code, setCode }}>{children}</Ctx.Provider>;
}

export const useWorkshopCode = () => useContext(Ctx);

export function WorkshopCodePill() {
  const { code } = useWorkshopCode();
  if (!code) return null;
  return (
    <span className="ws-codepill" data-testid="ws-codepill" aria-label={`Your code is ${code}`}>
      <small>Your code</small>
      <b>{code}</b>
    </span>
  );
}
