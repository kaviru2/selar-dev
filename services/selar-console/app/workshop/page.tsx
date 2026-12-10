// /workshop — the participant's guided flow (consent, Day 1, wait, Day 7).
// Signed-out visitors are sent to the public join page.

import { redirect } from "next/navigation";
import { getSessionStatus } from "@/lib/auth";
import { normaliseGroup } from "@/lib/workshop";
import { WorkshopFlow } from "@/components/workshop/WorkshopFlow";

export const dynamic = "force-dynamic";

export default async function WorkshopPage({ searchParams }: { searchParams: Promise<{ g?: string }> }) {
  const { g } = await searchParams;
  const group = normaliseGroup(g);
  const session = await getSessionStatus();
  if (session.status === "invalid") redirect("/api/auth/session-expired");
  if (session.status === "anonymous") redirect(`/workshop/join${group ? `?g=${group}` : ""}`);
  return <WorkshopFlow group={group} />;
}
