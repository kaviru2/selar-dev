import { describe, expect, it } from "vitest";
import { workshopRegisterDestination } from "./safe-redirect";
import { buildAnswers, formatClock, normaliseGroup, stepLabel, workshopReturnPath } from "./workshop";

describe("workshop helpers", () => {
  it("normalises the join-link group and drops anything unsafe", () => {
    expect(normaliseGroup("g1")).toBe("G1");
    expect(normaliseGroup(" G2 ")).toBe("G2");
    expect(normaliseGroup("<script>")).toBe("");
    expect(normaliseGroup("/evil")).toBe("");
    expect(normaliseGroup(null)).toBe("");
    expect(workshopReturnPath("G1")).toBe("/workshop?g=G1");
    expect(workshopReturnPath("")).toBe("/workshop");
  });

  it("only lets the workshop join link change where registration lands", () => {
    expect(workshopRegisterDestination("/workshop?g=G1")).toBe("/workshop?g=G1");
    expect(workshopRegisterDestination("/workshop")).toBe("/workshop");
    expect(workshopRegisterDestination("/reader?doc=1")).toBe("/library");
    expect(workshopRegisterDestination("/workshopx")).toBe("/library");
    expect(workshopRegisterDestination("//evil.example/workshop")).toBe("/library");
    expect(workshopRegisterDestination(null)).toBe("/library");
  });

  it("labels steps and formats the timer", () => {
    expect(stepLabel({ step_index: 0, steps: [{ id: "a", title: "A" }, { id: "b", title: "B" }] })).toBe("Step 1 of 2");
    expect(stepLabel({ step_index: 2, steps: [{ id: "a", title: "A" }, { id: "b", title: "B" }] })).toBeNull();
    expect(formatClock(360)).toBe("6:00");
    expect(formatClock(59.6)).toBe("0:59");
    expect(formatClock(-3)).toBe("0:00");
  });

  it("never invents a confidence for an untouched slider", () => {
    const qs = [{ id: "q1", text: "" }, { id: "q2", text: "" }];
    const day1 = buildAnswers(qs, { q1: " clay " }, null);
    expect(day1).toEqual({ answers: { q1: { answer: "clay" }, q2: { answer: "" } }, untouched: null });
    const day7 = buildAnswers(qs, {}, { q1: 0 });
    expect(day7.untouched).toBe("q2");
    expect(day7.answers.q1.confidence).toBe(0);
    expect(day7.answers.q2.confidence).toBeNull();
  });
});
