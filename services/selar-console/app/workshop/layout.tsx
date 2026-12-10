// /workshop layout — neutral "Design workshop" shell for participants.
// Deliberately outside the (app) group: no SELAR topbar, library, reader,
// graph or chat navigation. 404 unless the Go API has WORKSHOP_ENABLED=true.

import { notFound } from "next/navigation";
import type { Metadata } from "next";
import { getWorkshopInfo } from "@/lib/workshop-server";
import { WorkshopCodePill, WorkshopCodeProvider } from "@/components/workshop/WorkshopCode";
import "./workshop.css";

export const dynamic = "force-dynamic";

export const metadata: Metadata = {
  title: "Design workshop",
  robots: { index: false, follow: false },
};

export default async function WorkshopLayout({ children }: { children: React.ReactNode }) {
  const info = await getWorkshopInfo();
  if (!info) notFound();
  const draft = info.content_status.toUpperCase().startsWith("DRAFT");
  return (
    <WorkshopCodeProvider>
      <div className="ws-shell">
        <header className="ws-top">
          <div className="ws-brand">
            Design workshop
            <small>{info.title}</small>
          </div>
          <div className="ws-top-pills">
            <WorkshopCodePill />
            {draft && <span className="ws-draft" title={info.content_status}>Draft content</span>}
          </div>
        </header>
        <main id="main" className="ws-main">{children}</main>
      </div>
    </WorkshopCodeProvider>
  );
}
