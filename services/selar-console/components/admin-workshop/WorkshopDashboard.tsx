"use client";

// WorkshopDashboard.tsx — facilitator dashboard for the design workshop
// (/admin/workshop). All data comes from /api/admin/workshop/*, which is
// admin-only and 404 while WORKSHOP_ENABLED is off. The participant table
// and requirements board refresh every 10 s while the page is open.

import Link from "next/link";
import { useCallback, useEffect, useState } from "react";
import { WORKSHOP_EXPORTS, WORKSHOP_THEORIES } from "@/lib/workshop";

export interface WorkshopRow {
  code: string;
  group: string;
  reading_version: string;
  day1_set: string;
  faculty: string;
  year: string;
  current: string;
  registered_at: string;
  day1_done_at: string | null;
  day7_unlocked_at: string | null;
  day7_started_at: string | null;
  day7_done_at: string | null;
  gap_days: number | null;
  day1_pct: number | null;
  day7_pct: number | null;
  day7_asked_day1_pct: number | null;
  day7_not_asked_pct: number | null;
  day7_paragraph_pct: number | null;
  day7_points_pct: number | null;
  prediction: number | null;
  prediction_diff: number | null;
  day7_mean_confidence: number | null;
  unconfirmed: number;
  audio_consent: boolean;
  day7_mode: string;
  withdrawn: boolean;
}

export interface WorkshopOverview {
  rows: WorkshopRow[];
  gap_days: number;
  content_version: string;
  content_status: string;
}

export interface ScoringAnswer {
  code: string;
  day: number;
  question_id: string;
  question: string;
  key: string;
  answer: string;
  confidence: number | null;
  auto_correct: boolean;
  final_correct: boolean | null;
  set: string;
  asked_day1: boolean;
}

export interface Requirement {
  id: number;
  text: string;
  theory: string;
  sources: string;
  votes: number;
  created_at: string;
}

async function call<T>(path: string, method = "GET", body?: unknown): Promise<T> {
  const res = await fetch(path, {
    method,
    headers: body === undefined ? undefined : { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
    cache: "no-store",
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || `Request failed (${res.status})`);
  return data as T;
}

export const pct = (v: number | null | undefined) => (v === null || v === undefined ? "–" : `${v}%`);
export const when = (iso: string | null | undefined) => {
  if (!iso) return "–";
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? "–" : d.toLocaleString(undefined, { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" });
};
const signed = (v: number | null) => (v === null ? "–" : `${v > 0 ? "+" : ""}${v}`);

type Tab = "participants" | "scoring" | "board" | "exports";

export function WorkshopDashboard({ initial }: { initial: WorkshopOverview }) {
  const [tab, setTab] = useState<Tab>("participants");
  const [overview, setOverview] = useState(initial);
  const [error, setError] = useState("");

  const refresh = useCallback(async () => {
    try {
      setOverview(await call<WorkshopOverview>("/api/admin/workshop/overview"));
      setError("");
    } catch (e) {
      setError((e as Error).message);
    }
  }, []);

  useEffect(() => {
    const id = setInterval(() => void refresh(), 10000);
    return () => clearInterval(id);
  }, [refresh]);

  const pending = overview.rows.reduce((n, r) => n + r.unconfirmed, 0);
  const tabs: [Tab, string][] = [
    ["participants", `Participants (${overview.rows.length})`],
    ["scoring", `Scoring${pending ? ` (${pending} to confirm)` : ""}`],
    ["board", "Requirement finalised list"],
    ["exports", "Exports"],
  ];

  return (
    <>
      {overview.content_status.toUpperCase().startsWith("DRAFT") && (
        <p className="adm-warn" role="note">Content {overview.content_version}: {overview.content_status}</p>
      )}
      {error && <p className="adm-error" role="alert">{error}</p>}
      <div className="wsa-tabs" role="tablist" aria-label="Workshop sections">
        {tabs.map(([id, label]) => (
          <button key={id} role="tab" aria-selected={tab === id} className={tab === id ? "on" : ""} onClick={() => setTab(id)}>{label}</button>
        ))}
      </div>
      {tab === "participants" && <Participants overview={overview} refresh={refresh} />}
      {tab === "scoring" && <Scoring onChange={refresh} />}
      {tab === "board" && <Board />}
      {tab === "exports" && <Exports />}
    </>
  );
}

function Participants({ overview, refresh }: { overview: WorkshopOverview; refresh: () => Promise<void> }) {
  const [unlockCode, setUnlockCode] = useState("");
  const [unlockGroup, setUnlockGroup] = useState("");
  const [msg, setMsg] = useState("");
  const groups = Array.from(new Set(overview.rows.map((r) => r.group).filter(Boolean))).sort();

  const unlock = async (body: Record<string, unknown>, label: string) => {
    setMsg("");
    try {
      const r = await call<{ unlocked: number }>("/api/admin/workshop/unlock", "POST", body);
      setMsg(`${label}: ${r.unlocked} participant${r.unlocked === 1 ? "" : "s"} unlocked.`);
      await refresh();
    } catch (e) {
      setMsg((e as Error).message);
    }
  };
  const setMode = async (code: string, mode: string) => {
    await call(`/api/admin/workshop/participants/${code}/mode`, "POST", { mode }).catch((e) => setMsg((e as Error).message));
    await refresh();
  };

  return (
    <section aria-labelledby="wsa-p-h">
      <h2 id="wsa-p-h" className="wsa-h">Participants</h2>
      <p className="adm-muted">Day 7 opens {overview.gap_days} day{overview.gap_days === 1 ? "" : "s"} after Day 1 (WORKSHOP_GAP_DAYS), or when you unlock it. Scores use confirmed marks where given, otherwise the keyword suggestion.</p>
      <form className="wsa-unlock" onSubmit={(e) => { e.preventDefault(); if (unlockCode.trim()) void unlock({ code: unlockCode.trim() }, unlockCode.trim().toUpperCase()); }}>
        <label>Unlock Day 7 for a participant
          <input value={unlockCode} onChange={(e) => setUnlockCode(e.target.value)} placeholder="P03" aria-label="Participant code" />
        </label>
        <button className="ui-btn ui-btn--sm" type="submit" disabled={!unlockCode.trim()}>Unlock</button>
        <label>… or a whole group
          <select value={unlockGroup} onChange={(e) => setUnlockGroup(e.target.value)} aria-label="Group">
            <option value="">Choose group</option>
            {groups.map((g) => <option key={g}>{g}</option>)}
          </select>
        </label>
        <button className="ui-btn ui-btn--sm" type="button" disabled={!unlockGroup} onClick={() => void unlock({ group: unlockGroup }, `Group ${unlockGroup}`)}>Unlock group</button>
        {msg && <span className="adm-muted" role="status">{msg}</span>}
      </form>
      {overview.rows.length === 0 ? <p className="adm-muted">Nobody has joined yet.</p> : (<>
        <p className="adm-muted wsa-table-hint">18 columns: scroll the table sideways. The Code column stays pinned on the left. →</p>
        <div className="adm-table-wrap wsa-scroll">
          <table className="adm-table" data-testid="wsa-participants">
            <thead>
              <tr>
                <th className="wsa-sticky">Code</th><th>Group</th><th>Arm</th><th>Current step</th><th>Day 1 done</th><th>Day 7 done</th><th className="num">Gap (days)</th>
                <th className="num">Day 1</th><th className="num">Day 7</th><th className="num">D7 asked on D1</th><th className="num">D7 not asked</th>
                <th className="num">D7 paragraph</th><th className="num">D7 points</th><th className="num">Prediction</th><th className="num">Diff</th>
                <th className="num">To confirm</th><th>Audio</th><th>Day 7 mode</th>
              </tr>
            </thead>
            <tbody>
              {overview.rows.map((r) => (
                <tr key={r.code} className={r.withdrawn ? "wsa-withdrawn" : ""}>
                  <td className="wsa-sticky"><Link href={`/admin/workshop/${r.code}`}>{r.code}</Link></td>
                  <td>{r.group || "–"}</td>
                  <td>v{r.reading_version} · {r.day1_set}</td>
                  <td>{r.current}</td>
                  <td>{when(r.day1_done_at)}</td>
                  <td>{when(r.day7_done_at)}</td>
                  <td className="num">{r.gap_days ?? "–"}</td>
                  <td className="num">{pct(r.day1_pct)}</td>
                  <td className="num">{pct(r.day7_pct)}</td>
                  <td className="num">{pct(r.day7_asked_day1_pct)}</td>
                  <td className="num">{pct(r.day7_not_asked_pct)}</td>
                  <td className="num">{pct(r.day7_paragraph_pct)}</td>
                  <td className="num">{pct(r.day7_points_pct)}</td>
                  <td className="num">{pct(r.prediction)}</td>
                  <td className="num">{signed(r.prediction_diff)}</td>
                  <td className="num">{r.unconfirmed || "0"}</td>
                  <td>{r.audio_consent ? "Yes" : "No"}</td>
                  <td>
                    <select value={r.day7_mode} onChange={(e) => void setMode(r.code, e.target.value)} aria-label={`Day 7 mode for ${r.code}`}>
                      <option value="">–</option>
                      <option value="in_person">In person</option>
                      <option value="remote">Remote</option>
                    </select>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </>)}
    </section>
  );
}

export function Scoring({ onChange }: { onChange?: () => void }) {
  const [answers, setAnswers] = useState<ScoringAnswer[] | null>(null);
  const [pendingOnly, setPendingOnly] = useState(true);
  const [error, setError] = useState("");

  const load = useCallback(
    () =>
      call<{ answers: ScoringAnswer[] }>(`/api/admin/workshop/scoring${pendingOnly ? "?pending=1" : ""}`).then(
        (r) => setAnswers(r.answers),
        (e: Error) => setError(e.message),
      ),
    [pendingOnly],
  );
  useEffect(() => {
    void load();
  }, [load]);

  const grade = async (a: ScoringAnswer, correct: boolean | null) => {
    try {
      await call("/api/admin/workshop/answers", "PUT", { code: a.code, day: a.day, question_id: a.question_id, correct });
      await load();
      onChange?.();
    } catch (e) {
      setError((e as Error).message);
    }
  };

  return (
    <section aria-labelledby="wsa-s-h">
      <h2 id="wsa-s-h" className="wsa-h">Scoring queue</h2>
      <p className="adm-muted">The keyword match is only a suggestion. Confirm or override every answer before using the scores.</p>
      <label className="wsa-inline"><input type="checkbox" checked={pendingOnly} onChange={(e) => setPendingOnly(e.target.checked)} /> Only answers not yet confirmed</label>
      {error && <p className="adm-error" role="alert">{error}</p>}
      {answers === null ? <p className="adm-muted">Loading…</p> : answers.length === 0 ? <p className="adm-muted">Nothing to confirm.</p> : (
        <div className="adm-table-wrap">
          <table className="adm-table wsa-scoring">
            <thead><tr><th>Code</th><th>Day</th><th>Question</th><th>Key</th><th>Answer</th><th className="num">Sure</th><th>Suggestion</th><th>Decision</th></tr></thead>
            <tbody>
              {answers.map((a) => (
                <tr key={`${a.code}-${a.day}-${a.question_id}`}>
                  <td>{a.code}</td>
                  <td>{a.day}</td>
                  <td className="wsa-wrap">{a.question}</td>
                  <td className="wsa-wrap">{a.key}</td>
                  <td className="wsa-wrap">{a.answer || <span className="adm-muted">(blank)</span>}</td>
                  <td className="num">{pct(a.confidence)}</td>
                  <td>{a.auto_correct ? "correct" : "wrong"}</td>
                  <td className="wsa-actions">
                    <button className={`ui-btn ui-btn--sm${a.final_correct === true ? " ui-btn--primary" : ""}`} onClick={() => void grade(a, true)} aria-pressed={a.final_correct === true}>Correct</button>
                    <button className={`ui-btn ui-btn--sm${a.final_correct === false ? " ui-btn--warm" : ""}`} onClick={() => void grade(a, false)} aria-pressed={a.final_correct === false}>Wrong</button>
                    {a.final_correct !== null && <button className="ui-btn ui-btn--sm ui-btn--ghost" onClick={() => void grade(a, null)}>Clear</button>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

export function Board() {
  const [items, setItems] = useState<Requirement[] | null>(null);
  const [text, setText] = useState("");
  const [theory, setTheory] = useState("transience");
  const [sources, setSources] = useState("");
  const [error, setError] = useState("");

  const load = useCallback(
    () =>
      call<{ requirements: Requirement[] }>("/api/admin/workshop/requirements").then(
        (r) => setItems(r.requirements),
        (e: Error) => setError(e.message),
      ),
    [],
  );
  useEffect(() => {
    void load();
    const id = setInterval(() => void load(), 10000);
    return () => clearInterval(id);
  }, [load]);

  const add = async (e: React.FormEvent) => {
    e.preventDefault();
    setError("");
    try {
      await call("/api/admin/workshop/requirements", "POST", { text, theory, sources });
      setText("");
      setSources("");
      await load();
    } catch (err) {
      setError((err as Error).message);
    }
  };
  const act = async (path: string, method: string, body?: unknown) => {
    try {
      await call(path, method, body);
      await load();
    } catch (err) {
      setError((err as Error).message);
    }
  };
  const label = (t: string) => WORKSHOP_THEORIES.find((x) => x.value === t)?.label || t;

  return (
    <section aria-labelledby="wsa-b-h">
      <h2 id="wsa-b-h" className="wsa-h">Requirement finalised list</h2>
      <form className="wsa-board-form" onSubmit={add}>
        <label className="wsa-grow">Requirement<input value={text} onChange={(e) => setText(e.target.value)} placeholder="e.g. Ask me one question about a reading three days later" /></label>
        <label>Theory
          <select value={theory} onChange={(e) => setTheory(e.target.value)}>
            {WORKSHOP_THEORIES.map((t) => <option key={t.value} value={t.value}>{t.label}</option>)}
          </select>
        </label>
        <label>Sources<input value={sources} onChange={(e) => setSources(e.target.value)} placeholder="P03, P07" /></label>
        <button className="ui-btn ui-btn--primary ui-btn--sm" type="submit" disabled={!text.trim()}>Add</button>
      </form>
      {error && <p className="adm-error" role="alert">{error}</p>}
      {items === null ? <p className="adm-muted">Loading…</p> : items.length === 0 ? <p className="adm-muted">No requirements yet.</p> : (
        <ol className="wsa-board" aria-label="Requirements, most votes first">
          {items.map((r) => (
            <li key={r.id}>
              <div className="wsa-votes">
                <button className="ui-btn ui-btn--sm ui-btn--ghost" title="Add a vote" aria-label={`Add a vote: ${r.text}`} onClick={() => void act(`/api/admin/workshop/requirements/${r.id}/vote`, "POST", { delta: 1 })}>▲</button>
                <b data-testid="wsa-votes">{r.votes}</b>
                <small className="wsa-votes-label">vote{r.votes === 1 || r.votes === -1 ? "" : "s"}</small>
                <button className="ui-btn ui-btn--sm ui-btn--ghost" title="Remove a vote" aria-label={`Remove a vote: ${r.text}`} onClick={() => void act(`/api/admin/workshop/requirements/${r.id}/vote`, "POST", { delta: -1 })}>▼</button>
              </div>
              <div className="wsa-req">
                <p>{r.text}</p>
                <span className={`wsa-tag wsa-tag--${r.theory}`}>{label(r.theory)}</span>
                {r.sources && <span className="adm-muted"> · from {r.sources}</span>}
              </div>
              <button className="ui-btn ui-btn--sm ui-btn--ghost" aria-label={`Remove: ${r.text}`} onClick={() => { if (confirm("Remove this requirement?")) void act(`/api/admin/workshop/requirements/${r.id}`, "DELETE"); }}>Remove</button>
            </li>
          ))}
        </ol>
      )}
    </section>
  );
}

function Exports() {
  return (
    <section aria-labelledby="wsa-e-h">
      <h2 id="wsa-e-h" className="wsa-h">CSV exports</h2>
      <p className="adm-muted">Study exports identify people by participant code only. Contacts are a separate file: store it apart from the study data and delete it after the follow-up.</p>
      <ul className="wsa-exports">
        {WORKSHOP_EXPORTS.map((x) => (
          <li key={x.name}>
            <a className={`ui-btn ui-btn--sm${x.contacts ? " ui-btn--warm" : ""}`} href={`/api/admin/workshop/export/${x.name}`} download>{x.name}</a>
            <span>{x.label}</span>
          </li>
        ))}
      </ul>
    </section>
  );
}
