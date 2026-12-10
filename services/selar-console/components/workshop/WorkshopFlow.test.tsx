import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ConsentForm, StepView, WorkshopFlow } from "./WorkshopFlow";
import { WorkshopCodePill, WorkshopCodeProvider } from "./WorkshopCode";
import type { WorkshopInfo, WorkshopState } from "@/lib/workshop";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const info: WorkshopInfo = {
  title: "How Students Study: Design Workshop",
  content_version: "draft-test",
  content_status: "DRAFT, pending ethics approval.",
  consent: ["one", "two", "three", "four", "five"],
  audio: "audio ok",
  screen: "Already in another study?",
  contact: "team@example.invalid",
};

let container: HTMLDivElement;
let root: Root;
let fetchMock: ReturnType<typeof vi.fn>;
const settle = () => act(async () => { for (let i = 0; i < 5; i++) await new Promise((r) => setTimeout(r, 0)); });
const $ = <T extends Element>(sel: string) => container.querySelector(sel) as T;
const $$ = (sel: string) => Array.from(container.querySelectorAll(sel)) as HTMLElement[];
const click = (el: Element) => act(() => { (el as HTMLElement).click(); });
const submit = () => act(async () => { $<HTMLFormElement>("form").requestSubmit(); });
function type(el: HTMLInputElement | HTMLTextAreaElement | HTMLSelectElement, value: string) {
  const proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : el instanceof HTMLSelectElement ? HTMLSelectElement.prototype : HTMLInputElement.prototype;
  act(() => {
    Object.getOwnPropertyDescriptor(proto, "value")!.set!.call(el, value);
    el.dispatchEvent(new Event(el instanceof HTMLSelectElement ? "change" : "input", { bubbles: true }));
  });
}
const json = (body: unknown, status = 200) => Promise.resolve(new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } }));
const lastBody = () => JSON.parse(fetchMock.mock.calls.at(-1)![1].body as string);

beforeEach(() => {
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
  fetchMock = vi.fn();
  vi.stubGlobal("fetch", fetchMock);
  window.scrollTo = vi.fn() as unknown as typeof window.scrollTo;
});
afterEach(() => {
  act(() => root.unmount());
  container.remove();
  vi.unstubAllGlobals();
});

function state(step_id: string, payload: Record<string, unknown> = {}, extra: Partial<WorkshopState> = {}): WorkshopState {
  return { code: "P01", day: 1, steps: [{ id: step_id, title: "Title" }, { id: "next", title: "Next" }], step_index: 0, step_id, payload, ...extra };
}

describe("workshop consent page", () => {
  it("renders the wording from content and requires all five ticks", async () => {
    const onJoined = vi.fn();
    act(() => root.render(<ConsentForm info={info} group="G1" onJoined={onJoined} />));
    expect(container.textContent).toContain("five");
    expect(container.textContent).toContain("audio ok");
    expect(container.textContent).toContain("Already in another study?");
    // A group from ?g= is fixed text, not an editable field, and has no hint.
    expect($("[data-testid=ws-group-fixed]").textContent).toBe("G1");
    expect($("input#ws-group")).toBeNull();
    expect(container.textContent).not.toContain("From your join link");
    await submit();
    expect(container.textContent).toContain("All consent boxes must be ticked");
    expect(fetchMock).not.toHaveBeenCalled();

    $$("input[name^=consent-]").forEach((el) => click(el));
    click($('input[name=other_study][value="no"]'));
    type($("#ws-faculty"), "Computing");
    type($("#ws-year"), "2");
    fetchMock.mockReturnValueOnce(json({ code: "P01" }, 201));
    await submit();
    await settle();
    expect(fetchMock).toHaveBeenCalledWith("/api/workshop/join", expect.objectContaining({ method: "POST" }));
    expect(lastBody()).toMatchObject({ consent: [true, true, true, true, true], audio: false, other_study: "no", faculty: "Computing", year: "2", group: "G1" });
    expect(onJoined).toHaveBeenCalled();
  });

  it("shows the screen-out message for people already in another study", async () => {
    act(() => root.render(<ConsentForm info={info} group="" onJoined={vi.fn()} />));
    $$("input[name^=consent-]").forEach((el) => click(el));
    click($('input[name=other_study][value="yes"]'));
    type($("#ws-faculty"), "Arts");
    type($("#ws-year"), "1");
    fetchMock.mockReturnValueOnce(json({ error: "Because you are part of another study…", screened_out: true }, 403));
    await submit();
    await settle();
    expect($("[data-testid=ws-screened-out]")).not.toBeNull();
  });

  it("keeps the group editable when there is no ?g= in the link", () => {
    act(() => root.render(<ConsentForm info={info} group="" onJoined={vi.fn()} />));
    expect($<HTMLInputElement>("input#ws-group")).not.toBeNull();
    expect($("[data-testid=ws-group-fixed]")).toBeNull();
  });
});

describe("workshop flow", () => {
  it("shows consent before a participant record exists and the waiting screen after Day 1", async () => {
    fetchMock.mockReturnValueOnce(json({ participant: false, info }));
    act(() => root.render(<WorkshopFlow group="G2" />));
    await settle();
    expect(container.textContent).toContain("Taking part");

    act(() => root.unmount());
    root = createRoot(container);
    fetchMock.mockReturnValueOnce(json({ participant: true, info, state: { ...state("x"), step_index: 2, waiting: true, opens_at: "2026-12-18T09:00:00Z" } }));
    act(() => root.render(<WorkshopFlow group="" />));
    await settle();
    expect($("[data-testid=ws-waiting]")).not.toBeNull();
    expect(container.textContent).toContain("P01");
    const again = $$("button").find((b) => b.textContent === "Check again")!;
    expect(again.className).toContain("ws-btn-secondary");
    expect(again.className).not.toContain("ui-btn--ghost");
  });

  it("shows the participant code in the header pill on every step", async () => {
    for (const step of ["about", "draw", "recall"]) {
      act(() => root.unmount());
      root = createRoot(container);
      fetchMock.mockReturnValueOnce(json({ participant: true, info, state: { ...state(step, { task: "Draw" }), code: "P07" } }));
      act(() => root.render(<WorkshopCodeProvider><header><WorkshopCodePill /></header><WorkshopFlow group="" /></WorkshopCodeProvider>));
      await settle();
      expect($("[data-testid=ws-codepill]")?.textContent).toContain("P07");
    }
  });

  it("shows no code pill before consent", async () => {
    fetchMock.mockReturnValueOnce(json({ participant: false, info }));
    act(() => root.render(<WorkshopCodeProvider><WorkshopCodePill /><WorkshopFlow group="G1" /></WorkshopCodeProvider>));
    await settle();
    expect($("[data-testid=ws-codepill]")).toBeNull();
  });

  it("renders no SELAR navigation", async () => {
    fetchMock.mockReturnValueOnce(json({ participant: true, info, state: state("recall") }));
    act(() => root.render(<WorkshopFlow group="" />));
    await settle();
    const text = container.innerHTML.toLowerCase();
    for (const word of ["library", "reader", "graph", "chat"]) expect(text).not.toContain(`href="/${word}`);
  });
});

describe("workshop steps", () => {
  it("rejects an untouched prediction slider on the reflection step", async () => {
    act(() => root.render(<StepView state={state("reflect1", { halves: [{ key: "build", heading: "Building" }, { key: "share", heading: "Sharing" }] })} info={info} reload={vi.fn()} />));
    click($('input[name=harder][value="build"]'));
    click($('input[name=effort][value="6"]'));
    await submit();
    expect(container.textContent).toContain("move the slider");
    expect(fetchMock).not.toHaveBeenCalled();
    expect($("#ws-pred").getAttribute("data-touched")).toBe("false");
    expect($("[data-testid=ws-slider-hint]").textContent).toContain("tap or drag");

    // Moving the slider (even to the displayed middle) counts as an answer.
    type($("#ws-pred"), "50");
    expect($("#ws-pred").getAttribute("data-touched")).toBe("true");
    expect($("[data-testid=ws-slider-hint]")).toBeNull();
    fetchMock.mockReturnValueOnce(json({ ok: true }));
    await submit();
    await settle();
    expect(lastBody()).toEqual({ step_id: "reflect1", data: { harderHalf: "build", effort: 6, reminded: "", prediction: 50 } });
  });

  it("requires every Day 7 confidence slider and sends answers without keys", async () => {
    const questions = [{ id: "q1", text: "What lines the tanks?" }, { id: "q2", text: "Who decides?" }];
    const reload = vi.fn();
    act(() => root.render(<StepView state={state("quiz7", { questions }, { day: 7 })} info={info} reload={reload} />));
    type($("#ws-a-q1"), "blue clay");
    type($("#ws-c-q1"), "80");
    await submit();
    expect(container.textContent).toContain('Move the "how sure" slider for question 2');
    type($("#ws-c-q2"), "20");
    fetchMock.mockReturnValueOnce(json({ ok: true }));
    await submit();
    await settle();
    expect(lastBody()).toEqual({ step_id: "quiz7", data: { answers: { q1: { answer: "blue clay", confidence: 80 }, q2: { answer: "", confidence: 20 } } } });
    expect(reload).toHaveBeenCalled();
  });

  it("shows the server error when a step is closed", async () => {
    act(() => root.render(<StepView state={state("recall")} info={info} reload={vi.fn()} />));
    type($("textarea"), "tanks");
    fetchMock.mockReturnValueOnce(json({ error: "That step is not open. Refresh the page." }, 409));
    await submit();
    await settle();
    expect(container.textContent).toContain("That step is not open");
  });

  it("requires a photo or the facilitator tick on the drawing step", async () => {
    act(() => root.render(<StepView state={state("draw", { task: "Draw it", has_photo: false })} info={info} reload={vi.fn()} />));
    expect($(".ws-inline-code").textContent).toBe("P01");
    type($("#ws-feat"), "a map");
    await submit();
    expect(container.textContent).toContain("Add a photo of your drawing");
    click($$("input[type=checkbox]").find((el) => el.closest("label")?.textContent?.includes("facilitator"))!);
    await settle();
    fetchMock.mockReturnValueOnce(json({ ok: true }));
    await submit();
    await settle();
    expect(lastBody().data).toMatchObject({ features: "a map", facilitatorWillPhotograph: true });
  });

  it("renders the reading in the participant's format with a server timer", () => {
    const parts = [
      { key: "build", heading: "Building", format: "paragraph", text: "Paragraph text." },
      { key: "share", heading: "Sharing", format: "points", points: ["Point one", "Point two"], figure: "calendar" },
    ];
    act(() => root.render(<StepView state={state("read", { title: "Velora", parts, seconds_left: 125, total_seconds: 360 })} info={info} reload={vi.fn()} />));
    expect($("[role=timer]").textContent).toContain("2:05");
    expect(container.textContent).toContain("Paragraph text.");
    expect($$("ol li").length).toBe(2);
    expect($("figure svg")).not.toBeNull();
  });

  it("echoes the Day 1 prediction and what the reading reminded them of", () => {
    act(() => root.render(<StepView state={state("week", { prediction: 40 }, { day: 7 })} info={info} reload={vi.fn()} />));
    expect($("[data-testid=ws-prediction]").textContent).toBe("40%");
    act(() => root.render(<StepView state={state("connect", { questions: [], reminded: "village wells" }, { day: 7 })} info={info} reload={vi.fn()} />));
    expect($("[data-testid=ws-reminded]").textContent).toContain("village wells");
  });

  it("warns before withdrawing at the debrief", async () => {
    act(() => root.render(<StepView state={state("debrief", { contact: "team" }, { day: 7 })} info={info} reload={vi.fn()} />));
    click($("input[name=keep]"));
    expect(container.textContent).toContain("will be deleted");
    fetchMock.mockReturnValueOnce(json({ ok: true }));
    await submit();
    await settle();
    expect(lastBody()).toEqual({ step_id: "debrief", data: { keepData: false, questions: "" } });
  });
});
