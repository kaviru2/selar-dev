// /admin/workshop — facilitator dashboard for the design workshop.
// The admin layout already enforces users.role = admin on the server; the
// API answers 404 for every workshop route while WORKSHOP_ENABLED is off,
// in which case this page is a 404 too.

import { notFound } from "next/navigation";
import { AdminApiError, adminGet } from "@/lib/admin-server";
import { WorkshopDashboard, type WorkshopOverview } from "@/components/admin-workshop/WorkshopDashboard";
import "./workshop-admin.css";

export const dynamic = "force-dynamic";

export default async function AdminWorkshopPage() {
  let overview: WorkshopOverview;
  try {
    overview = await adminGet<WorkshopOverview>("/workshop/overview");
  } catch (e) {
    if (e instanceof AdminApiError && e.status === 404) notFound();
    throw e;
  }
  return (
    <main className="adm-wrap"><div className="adm-inner">
      <header className="ui-page-head">
        <div>
          <div className="ui-eyebrow">Admin</div>
          <h1>Design workshop</h1>
          <p>Join link for students: <code>/workshop/join?g=G1</code> (change the group code per session). See docs/WORKSHOP.md for the run order.</p>
        </div>
      </header>
      <WorkshopDashboard initial={overview} />
    </div></main>
  );
}
