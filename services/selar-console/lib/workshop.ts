// workshop.ts — client-side types and pure helpers for the design workshop
// (docs/WORKSHOP.md). The Go API owns step order, timers, the Day 7 lock and
// scoring; the console only renders what GET /api/workshop/state returns.

export interface WorkshopInfo {
  title: string;
  content_version: string;
  content_status: string;
  consent: string[];
  audio: string;
  screen: string;
  contact: string;
}

export interface WorkshopStepMeta {
  id: string;
  title: string;
}

export interface WorkshopQuestion {
  id: string;
  text: string;
}

export interface ReadingPart {
  key: string;
  heading: string;
  format: "paragraph" | "points";
  text?: string;
  points?: string[];
  figure?: string;
}

export interface WorkshopState {
  code: string;
  day: 1 | 7;
  steps: WorkshopStepMeta[];
  step_index: number;
  step_id?: string;
  // Step-specific payload; never contains answer keys (server-enforced).
  payload?: Record<string, unknown>;
  waiting?: boolean;
  opens_at?: string;
  finished?: boolean;
  withdrawn?: boolean;
}

export interface WorkshopStateResponse {
  participant: boolean;
  info: WorkshopInfo;
  state?: WorkshopState;
}

export const WORKSHOP_GROUP_PATTERN = /^[A-Za-z0-9_-]{0,20}$/;

/** Normalise the ?g= group from the join link (invalid values are dropped). */
export function normaliseGroup(raw: string | null | undefined): string {
  const g = (raw || "").trim();
  return WORKSHOP_GROUP_PATTERN.test(g) ? g.toUpperCase() : "";
}

/** Where sign-in/registration returns a student from the join link. */
export function workshopReturnPath(group: string): string {
  return group ? `/workshop?g=${group}` : "/workshop";
}

/** "Step 2 of 5" style label; null once the day is complete. */
export function stepLabel(state: Pick<WorkshopState, "step_index" | "steps">): string | null {
  if (state.step_index >= state.steps.length) return null;
  return `Step ${state.step_index + 1} of ${state.steps.length}`;
}

/** mm:ss for the reading timer. */
export function formatClock(seconds: number): string {
  const s = Math.max(0, Math.floor(seconds));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}

/**
 * Build the answers object for a quiz step. A confidence of null means the
 * slider was never touched; the server rejects that on Day 7, so the client
 * reports the first untouched question instead of silently sending a default.
 */
export function buildAnswers(
  questions: WorkshopQuestion[],
  answers: Record<string, string>,
  confidence: Record<string, number | null> | null,
): { answers: Record<string, { answer: string; confidence?: number | null }>; untouched: string | null } {
  const out: Record<string, { answer: string; confidence?: number | null }> = {};
  let untouched: string | null = null;
  for (const q of questions) {
    const item: { answer: string; confidence?: number | null } = { answer: (answers[q.id] || "").trim() };
    if (confidence) {
      const c = confidence[q.id];
      item.confidence = typeof c === "number" ? c : null;
      if (item.confidence === null && untouched === null) untouched = q.id;
    }
    out[q.id] = item;
  }
  return { answers: out, untouched };
}

/** Day 7 opening date in the participant's locale. */
export function formatOpens(iso: string | undefined): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return d.toLocaleDateString(undefined, { weekday: "long", day: "numeric", month: "long" });
}

/** Facilitator-facing labels for the requirements board theory tags. */
export const WORKSHOP_THEORIES: { value: string; label: string }[] = [
  { value: "transience", label: "Transience" },
  { value: "schema", label: "Schema" },
  { value: "cognitive_load", label: "Cognitive load" },
  { value: "other", label: "Other" },
];

export const WORKSHOP_EXPORTS: { name: string; label: string; contacts?: boolean }[] = [
  { name: "summary.csv", label: "Summary (one row per participant)" },
  { name: "answers.csv", label: "Answers with scores" },
  { name: "responses.csv", label: "All step responses" },
  { name: "requirements.csv", label: "Requirements board" },
  { name: "contacts.csv", label: "Contacts (separate, identifiable)", contacts: true },
];

/** Downscale a camera photo to at most 2000 px JPEG before upload. */
export async function compressPhoto(file: File): Promise<Blob> {
  if (typeof createImageBitmap !== "function") return file;
  const img = await createImageBitmap(file);
  const scale = Math.min(1, 2000 / Math.max(img.width, img.height));
  const canvas = document.createElement("canvas");
  canvas.width = Math.round(img.width * scale);
  canvas.height = Math.round(img.height * scale);
  canvas.getContext("2d")?.drawImage(img, 0, 0, canvas.width, canvas.height);
  return new Promise((resolve) => canvas.toBlob((b) => resolve(b || file), "image/jpeg", 0.82));
}

/** POST a photo (raw bytes) and return its id; throws with a readable message. */
export async function uploadWorkshopPhoto(url: string, file: File): Promise<string> {
  const body = await compressPhoto(file);
  const res = await fetch(url, { method: "POST", headers: { "Content-Type": body.type || "image/jpeg" }, body });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || "Could not upload the photo");
  return data.id as string;
}
