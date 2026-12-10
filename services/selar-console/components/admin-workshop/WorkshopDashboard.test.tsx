import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

vi.mock("next/link", () => ({ default: ({ href, children }: { href: string; children: React.ReactNode }) => <a href={href}>{children}</a> }));
vi.mock("next/navigation", () => ({ usePathname: () => "/admin/workshop", useRouter: () => ({ refresh: vi.fn(), push: vi.fn() }) }));

import { AdminTabs } from "@/components/admin/AdminTabs";
import { Board, Scoring, WorkshopDashboard, type WorkshopOverview } from "./WorkshopDashboard";

const row = {
  code: "P01", group: "G1", reading_version: "1", day1_set: "A", faculty: "Computing", year: "2", current: "done",
  registered_at: "2026-12-01T09:00:00Z", day1_done_at: "2026-12-01T10:00:00Z", day7_unlocked_at: null, day7_started_at: "2026-12-08T10:00:00Z",
  day7_done_at: "2026-12-08T11:00:00Z", gap_days: 7, day1_pct: 100, day7_pct: 58, day7_asked_day1_pct: 83, day7_not_asked_pct: 33,
  day7_paragraph_pct: 50, day7_points_pct: 67, prediction: 40, prediction_diff: 18, day7_mean_confidence: 60, unconfirmed: 12,
  audio_consent: true, day7_mode: "in_person", withdrawn: false,
};
const overview: WorkshopOverview = { rows: [row], gap_days: 7, content_version: "draft-x", content_status: "DRAFT, pending ethics approval." };

let container: HTMLDivElement;
let root: Root;
let fetchMock: ReturnType<typeof vi.fn>;
const settle = () => act(async () => { for (let i = 0; i < 5; i++) await new Promise((r) => setTimeout(r, 0)); });
const json = (body: unknown, status = 200) => Promise.resolve(new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } }));

beforeEach(() => {
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
  fetchMock = vi.fn();
  vi.stubGlobal("fetch", fetchMock);
});
afterEach(() => {
  act(() => root.unmount());
  container.remove();
  vi.unstubAllGlobals();
});

describe("admin workshop tab", () => {
  it("is hidden unless the API reports the module enabled", () => {
    expect(renderToStaticMarkup(<AdminTabs />)).not.toContain("/admin/workshop");
    expect(renderToStaticMarkup(<AdminTabs workshop />)).toContain('href="/admin/workshop"');
  });
});

describe("workshop dashboard", () => {
  it("shows the participant table with arm, splits, prediction diff, audio and mode", () => {
    const html = renderToStaticMarkup(<WorkshopDashboard initial={overview} />);
    expect(html).toContain("DRAFT, pending ethics approval");
    expect(html).toContain('href="/admin/workshop/P01"');
    for (const s of ["v1 · A", "100%", "58%", "83%", "33%", "50%", "67%", "40%", "+18", "Yes", "12 to confirm"]) expect(html).toContain(s);
    expect(html).toMatch(/<option value="in_person" selected="">/);
    expect(html).not.toContain("@");
    // Code column is pinned while the wide table scrolls.
    expect(html).toContain('<th class="wsa-sticky">Code</th>');
    expect(html).toMatch(/<td class="wsa-sticky"><a href="\/admin\/workshop\/P01">/);
  });

  it("keeps the single-participant Unlock disabled until a code is typed", () => {
    act(() => root.render(<WorkshopDashboard initial={overview} />));
    const unlock = Array.from(container.querySelectorAll("button")).find((b) => b.textContent === "Unlock")!;
    expect(unlock.disabled).toBe(true);
    const input = container.querySelector<HTMLInputElement>('input[aria-label="Participant code"]')!;
    const set = (v: string) => act(() => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, v);
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    set("   ");
    expect(unlock.disabled).toBe(true);
    set("p03");
    expect(unlock.disabled).toBe(false);
  });

  it("confirms an answer from the scoring queue", async () => {
    const ans = { code: "P01", day: 7, question_id: "q1", question: "What lines the tanks?", key: "Crushed blue clay", answer: "clay", confidence: 80,
      auto_correct: true, final_correct: null, set: "A", asked_day1: true };
    fetchMock.mockReturnValueOnce(json({ answers: [ans] }));
    act(() => root.render(<Scoring />));
    await settle();
    expect(fetchMock.mock.calls[0][0]).toBe("/api/admin/workshop/scoring?pending=1");
    expect(container.textContent).toContain("Crushed blue clay");
    fetchMock.mockReturnValueOnce(json({ ok: true })).mockReturnValueOnce(json({ answers: [] }));
    const btn = Array.from(container.querySelectorAll("button")).find((b) => b.textContent === "Correct")!;
    await act(async () => btn.click());
    await settle();
    expect(fetchMock.mock.calls[1][0]).toBe("/api/admin/workshop/answers");
    expect(JSON.parse(fetchMock.mock.calls[1][1].body)).toEqual({ code: "P01", day: 7, question_id: "q1", correct: true });
    expect(container.textContent).toContain("Nothing to confirm");
  });

  it("adds a requirement with a theory tag and source codes", async () => {
    fetchMock.mockReturnValueOnce(json({ requirements: [] }));
    act(() => root.render(<Board />));
    await settle();
    const [text, sources] = Array.from(container.querySelectorAll("input")) as HTMLInputElement[];
    const set = (el: HTMLInputElement | HTMLSelectElement, v: string, ev = "input") => act(() => {
      Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el), "value")!.set!.call(el, v);
      el.dispatchEvent(new Event(ev, { bubbles: true }));
    });
    set(text, "Ask one question three days later");
    set(container.querySelector("select")!, "schema", "change");
    set(sources, "P01, P03");
    fetchMock.mockReturnValueOnce(json({ id: 1 }, 201)).mockReturnValueOnce(json({ requirements: [
      { id: 1, text: "Ask one question three days later", theory: "schema", sources: "P01, P03", votes: 0, created_at: "2026-12-01T00:00:00Z" },
    ] }));
    await act(async () => container.querySelector("form")!.requestSubmit());
    await settle();
    expect(JSON.parse(fetchMock.mock.calls[1][1].body)).toEqual({ text: "Ask one question three days later", theory: "schema", sources: "P01, P03" });
    expect(container.textContent).toContain("Schema");
    expect(container.textContent).toContain("from P01, P03");
    expect(container.querySelector(".wsa-votes")!.textContent).toBe("▲0votes▼");
  });

  it("labels the vote count", async () => {
    fetchMock.mockReturnValueOnce(json({ requirements: [
      { id: 1, text: "A", theory: "schema", sources: "", votes: 1, created_at: "2026-12-01T00:00:00Z" },
      { id: 2, text: "B", theory: "schema", sources: "", votes: 3, created_at: "2026-12-01T00:00:00Z" },
    ] }));
    act(() => root.render(<Board />));
    await settle();
    const labels = Array.from(container.querySelectorAll(".wsa-votes-label")).map((e) => e.textContent);
    expect(labels).toEqual(["vote", "votes"]);
  });
});
