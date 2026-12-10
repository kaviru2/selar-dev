// /workshop/join?g=G1 — public join link for the design workshop.
// Explains the session and hands the student to the existing SELAR account
// system (register or sign in, email/password or Google), which then returns
// them to /workshop for the consent page.

import Link from "next/link";
import { redirect } from "next/navigation";
import { getSessionStatus } from "@/lib/auth";
import { getWorkshopInfo } from "@/lib/workshop-server";
import { normaliseGroup, workshopReturnPath } from "@/lib/workshop";
import { GoogleSignInButton } from "@/components/auth/GoogleSignInButton";

export const dynamic = "force-dynamic";

export default async function WorkshopJoinPage({ searchParams }: { searchParams: Promise<{ g?: string }> }) {
  const { g } = await searchParams;
  const group = normaliseGroup(g);
  const back = workshopReturnPath(group);
  const session = await getSessionStatus();
  if (session.status === "authenticated") redirect(back);
  const info = await getWorkshopInfo();
  const from = encodeURIComponent(back);
  return (
    <div className="ws-card">
      <p className="ws-eyebrow">{group ? `Group ${group}` : "Welcome"}</p>
      <h1>{info?.title || "Design workshop"}</h1>
      <p>Thanks for coming. Today you will:</p>
      <ol className="ws-steps">
        <li>answer a few questions about how you study,</li>
        <li>sketch a study helper on paper,</li>
        <li>read a short page and answer some questions.</li>
      </ol>
      <p>There is a short follow-up session about a week later. Everything happens on this phone, one step at a time.</p>
      <p className="ws-muted">First create an account (or sign in if you already have one). You&apos;ll see the consent form next.</p>
      <div className="ws-join-actions">
        <Link className="ui-btn ui-btn--primary ui-btn--lg ui-btn--block" href={`/register?from=${from}`}>Create an account</Link>
        <Link className="ui-btn ui-btn--ghost ui-btn--lg ui-btn--block" href={`/login?from=${from}`}>I already have an account</Link>
        <GoogleSignInButton from={back} />
      </div>
      {info && <p className="ws-muted ws-small">Questions: {info.contact}</p>}
    </div>
  );
}
