// workshop-server.ts — server-only helpers for the design workshop.
// The Go API is the kill switch: GET /workshop/info answers 404 unless
// WORKSHOP_ENABLED=true, so the console needs no flag of its own and can
// never show the module while the API has it off.

import type { WorkshopInfo } from "@/lib/workshop";

const API_BASE = process.env.API_INTERNAL_URL || "http://localhost:8080";

/** Public study wording, or null when the module is off or unreachable. */
export async function getWorkshopInfo(): Promise<WorkshopInfo | null> {
  try {
    const res = await fetch(`${API_BASE}/workshop/info`, { cache: "no-store" });
    if (!res.ok) return null;
    return (await res.json()) as WorkshopInfo;
  } catch {
    return null;
  }
}

export async function workshopEnabled(): Promise<boolean> {
  return (await getWorkshopInfo()) !== null;
}
