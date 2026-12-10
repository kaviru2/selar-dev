import { renderToStaticMarkup } from "react-dom/server";
import { beforeEach, describe, expect, it, vi } from "vitest";

const h = vi.hoisted(() => ({
  redirect: (to: string): never => { throw new Error(`REDIRECT:${to}`); },
  calls: [] as string[],
  session: { status: "anonymous" } as { status: string; user?: Record<string, unknown> },
}));
vi.mock("next/navigation", () => ({ redirect: (to: string) => { h.calls.push(to); return h.redirect(to); } }));
vi.mock("@/lib/auth", () => ({ getSessionStatus: async () => h.session }));
vi.mock("@/components/Topbar", () => ({ Topbar: () => <nav data-testid="topbar" /> }));
vi.mock("@/components/AnalyticsProvider", () => ({
  AnalyticsProvider: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  ConsentBanner: () => null,
}));
vi.mock("@/lib/context", () => ({ SelarProvider: ({ children }: { children: React.ReactNode }) => <>{children}</> }));

import AppLayout from "./layout";

const user = { id: "u1", email: "s@example.invalid", cohort: "control", drive_connected: false, preferences: {}, created_at: "" };

describe("app shell and the design workshop", () => {
  beforeEach(() => { h.calls.length = 0; });

  it("sends an active workshop participant to /workshop instead of SELAR", async () => {
    h.session = { status: "authenticated", user: { ...user, workshop_restricted: true } };
    await expect(AppLayout({ children: <p>library</p> })).rejects.toThrow("REDIRECT:/workshop");
  });

  it("renders SELAR as before for everyone else (including when the module is off)", async () => {
    h.session = { status: "authenticated", user };
    const html = renderToStaticMarkup(await AppLayout({ children: <p>library</p> }));
    expect(html).toContain("library");
    expect(html).toContain("topbar");
    expect(h.calls).toEqual([]);
  });
});
