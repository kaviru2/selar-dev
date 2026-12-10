// /admin/workshop/[code] — one participant: arm, responses, answers with
// keys, photos (served through the admin-only photo route) and a timeline.

import Link from "next/link";
import { notFound } from "next/navigation";
import { AdminApiError, adminGet } from "@/lib/admin-server";
import { FacilitatorPhotoUpload } from "@/components/admin-workshop/FacilitatorPhotoUpload";
import "../workshop-admin.css";

export const dynamic = "force-dynamic";

interface Detail {
  participant: {
    code: string; group: string; reading_version: string; day1_set: string; faculty: string; year: string;
    audio_consent: boolean; consent_version: string; consented_at: string; phase: number; step: number;
    day1_done_at: string | null; day7_started_at: string | null; day7_done_at: string | null; withdrawn_at: string | null;
  };
  responses: { day: number; step: string; data: Record<string, unknown>; submitted_at: string }[];
  answers: { day: number; question_id: string; question: string; key: string; answer: string; confidence: number | null; auto_correct: boolean; final_correct: boolean | null; asked_day1: boolean; format: string }[];
  uploads: { id: string; day: number; kind: string; uploaded_by: string; created_at: string; size_bytes: number }[];
  events: { kind: string; detail: Record<string, unknown> | null; at: string }[];
}

const fmt = (iso: string | null | undefined) => (iso ? new Date(iso).toISOString().replace("T", " ").slice(0, 16) + " UTC" : "–");

function Value({ v }: { v: unknown }) {
  if (Array.isArray(v)) return <>{v.join(", ") || "–"}</>;
  if (typeof v === "boolean") return <>{v ? "yes" : "no"}</>;
  if (v === null || v === undefined || v === "") return <span className="adm-muted">–</span>;
  return <>{String(v)}</>;
}

export default async function WorkshopParticipantPage({ params }: { params: Promise<{ code: string }> }) {
  const { code } = await params;
  let d: Detail;
  try {
    d = await adminGet<Detail>(`/workshop/participants/${encodeURIComponent(code)}`);
  } catch (e) {
    if (e instanceof AdminApiError && e.status === 404) notFound();
    throw e;
  }
  const p = d.participant;
  return (
    <main className="adm-wrap"><div className="adm-inner">
      <p><Link href="/admin/workshop">← All participants</Link></p>
      <header className="ui-page-head">
        <div>
          <div className="ui-eyebrow">Design workshop</div>
          <h1>{p.code}</h1>
          <p>
            Group {p.group || "–"} · reading v{p.reading_version} · Day 1 set {p.day1_set} · {p.faculty || "–"}, year {p.year || "–"} ·
            audio {p.audio_consent ? "yes" : "no"} · consent {p.consent_version} at {fmt(p.consented_at)}
            {p.withdrawn_at && <> · <b>withdrawn {fmt(p.withdrawn_at)}</b></>}
          </p>
        </div>
      </header>

      <h2 className="wsa-h">Photos</h2>
      {d.uploads.length === 0 ? <p className="adm-muted">No photos yet.</p> : (
        <div className="wsa-photos">
          {d.uploads.map((u) => (
            <figure key={u.id}>
              <a href={`/api/admin/workshop/photos/${u.id}`} target="_blank" rel="noreferrer">
                {/* eslint-disable-next-line @next/next/no-img-element -- authenticated API image, not a static asset */}
                <img src={`/api/admin/workshop/photos/${u.id}`} alt={`${p.code} ${u.kind}`} loading="lazy" />
              </a>
              <figcaption>Day {u.day} {u.kind} · {u.uploaded_by} · {fmt(u.created_at)}</figcaption>
            </figure>
          ))}
        </div>
      )}
      {!p.withdrawn_at && <FacilitatorPhotoUpload code={p.code} />}

      <h2 className="wsa-h">Answers</h2>
      {d.answers.length === 0 ? <p className="adm-muted">No answers yet.</p> : (
        <div className="adm-table-wrap">
          <table className="adm-table">
            <thead><tr><th>Day</th><th>Q</th><th>Question</th><th>Key</th><th>Answer</th><th className="num">Sure</th><th>Asked D1</th><th>Format</th><th>Suggestion</th><th>Confirmed</th></tr></thead>
            <tbody>
              {d.answers.map((a) => (
                <tr key={`${a.day}-${a.question_id}`}>
                  <td>{a.day}</td><td>{a.question_id}</td><td className="wsa-wrap">{a.question}</td><td className="wsa-wrap">{a.key}</td>
                  <td className="wsa-wrap">{a.answer || <span className="adm-muted">(blank)</span>}</td>
                  <td className="num">{a.confidence === null ? "–" : `${a.confidence}%`}</td>
                  <td>{a.asked_day1 ? "yes" : "no"}</td><td>{a.format}</td>
                  <td>{a.auto_correct ? "correct" : "wrong"}</td>
                  <td>{a.final_correct === null ? <span className="adm-muted">pending</span> : a.final_correct ? "correct" : "wrong"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      <h2 className="wsa-h">Responses</h2>
      {d.responses.length === 0 ? <p className="adm-muted">No responses yet.</p> : d.responses.map((r) => (
        <details key={`${r.day}-${r.step}`} className="wsa-response">
          <summary>Day {r.day} · {r.step} <span className="adm-muted">{fmt(r.submitted_at)}</span></summary>
          <dl>
            {Object.entries(r.data).map(([k, v]) => (<div key={k}><dt>{k}</dt><dd><Value v={v} /></dd></div>))}
          </dl>
        </details>
      ))}

      <h2 className="wsa-h">Timeline</h2>
      <ol className="adm-timeline">
        {d.events.map((e, i) => (
          <li key={i}>
            <time dateTime={e.at}>{fmt(e.at)}</time>
            <span>{e.kind}</span>
            <span className="adm-muted">{e.detail ? Object.entries(e.detail).map(([k, v]) => `${k}: ${String(v)}`).join(" · ") : ""}</span>
          </li>
        ))}
      </ol>
    </div></main>
  );
}
