"use client";

// WorkshopFlow.tsx — the participant's phone flow for the design workshop.
// Renders consent (before a participant record exists), then whatever step
// the server says is current. Every submission goes to POST
// /api/workshop/step; the server rejects any step other than the current
// one, so this component holds no flow logic of its own.

import { useCallback, useEffect, useRef, useState } from "react";
import {
  buildAnswers,
  formatClock,
  formatOpens,
  stepLabel,
  uploadWorkshopPhoto,
  type ReadingPart,
  type WorkshopInfo,
  type WorkshopQuestion,
  type WorkshopState,
  type WorkshopStateResponse,
} from "@/lib/workshop";
import { WorkshopFigure } from "./WorkshopFigure";
import { useWorkshopCode } from "./WorkshopCode";

type Data = Record<string, unknown>;

async function api<T>(path: string, body?: unknown): Promise<T> {
  const res = await fetch(path, {
    method: body === undefined ? "GET" : "POST",
    headers: body === undefined ? undefined : { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
    cache: "no-store",
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    const err = new Error(data.error || "Something went wrong") as Error & { screenedOut?: boolean };
    err.screenedOut = Boolean(data.screened_out);
    throw err;
  }
  return data as T;
}

export function WorkshopFlow({ group }: { group: string }) {
  const [resp, setResp] = useState<WorkshopStateResponse | null>(null);
  const [loadError, setLoadError] = useState("");
  const { setCode } = useWorkshopCode();

  // State is only set after the request settles (never synchronously).
  const load = useCallback(
    () =>
      api<WorkshopStateResponse>("/api/workshop/state").then(
        (r) => {
          setLoadError("");
          setResp(r);
          setCode(r.state && !r.state.withdrawn ? r.state.code : "");
        },
        (e: Error) => setLoadError(e.message),
      ),
    [setCode],
  );

  useEffect(() => {
    void load();
  }, [load]);

  if (loadError) {
    return (
      <div className="ws-card">
        <p className="ws-err" role="alert">{loadError}</p>
        <button className="ui-btn ui-btn--primary" onClick={() => void load()}>Try again</button>
      </div>
    );
  }
  if (!resp) return <div className="ws-card ws-center"><p className="ws-muted">Loading…</p></div>;
  if (!resp.participant || !resp.state) return <ConsentForm info={resp.info} group={group} onJoined={load} />;
  return <StepView key={`${resp.state.day}-${resp.state.step_index}-${resp.state.waiting}`} state={resp.state} info={resp.info} reload={load} />;
}

// ---------------------------------------------------------------- consent

export function ConsentForm({ info, group, onJoined }: { info: WorkshopInfo; group: string; onJoined: () => void }) {
  const [ticks, setTicks] = useState<boolean[]>(() => info.consent.map(() => false));
  const [audio, setAudio] = useState(false);
  const [other, setOther] = useState("");
  const [faculty, setFaculty] = useState("");
  const [year, setYear] = useState("");
  const [groupCode, setGroupCode] = useState(group);
  const [name, setName] = useState("");
  const [phone, setPhone] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [screenedOut, setScreenedOut] = useState("");

  if (screenedOut) {
    return (
      <div className="ws-card ws-center" data-testid="ws-screened-out">
        <h1>Thank you</h1>
        <p>{screenedOut}</p>
      </div>
    );
  }

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError("");
    if (!ticks.every(Boolean)) return setError("All consent boxes must be ticked to take part");
    if (!other) return setError("Please answer the question about other studies.");
    if (!faculty.trim() || !year) return setError("Please tell us your faculty and year of study");
    setBusy(true);
    try {
      await api("/api/workshop/join", { consent: ticks, audio, other_study: other, faculty, year, group: groupCode, name, phone });
      onJoined();
    } catch (err) {
      const e2 = err as Error & { screenedOut?: boolean };
      if (e2.screenedOut) setScreenedOut(e2.message);
      else setError(e2.message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <form className="ws-card" onSubmit={submit} noValidate>
      <p className="ws-eyebrow">Before we start</p>
      <h1>Taking part</h1>
      <p>Please read each statement and tick it if you agree. You need all {info.consent.length} to take part.</p>
      {info.consent.map((text, i) => (
        <label className="ws-check" key={i}>
          <input
            type="checkbox"
            name={`consent-${i}`}
            checked={ticks[i]}
            onChange={(e) => setTicks((t) => t.map((v, j) => (j === i ? e.target.checked : v)))}
          />
          <span>{text}</span>
        </label>
      ))}
      <p className="ws-subhead">Optional</p>
      <label className="ws-check">
        <input type="checkbox" name="audio" checked={audio} onChange={(e) => setAudio(e.target.checked)} />
        <span>{info.audio}</span>
      </label>

      <fieldset className="ws-field">
        <legend className="ws-q">{info.screen}</legend>
        <div className="ws-chips">
          {[["no", "No"], ["yes", "Yes"]].map(([v, l]) => (
            <label className="ws-check" key={v}>
              <input type="radio" name="other_study" value={v} checked={other === v} onChange={() => setOther(v)} /> <span>{l}</span>
            </label>
          ))}
        </div>
      </fieldset>

      <label className="ws-q" htmlFor="ws-faculty">Faculty</label>
      <input id="ws-faculty" className="ws-input" value={faculty} onChange={(e) => setFaculty(e.target.value)} autoComplete="off" />
      <label className="ws-q" htmlFor="ws-year">Year of study</label>
      <select id="ws-year" className="ws-input" value={year} onChange={(e) => setYear(e.target.value)}>
        <option value="">Choose…</option>
        {["1", "2", "3", "4", "Other"].map((y) => <option key={y} value={y}>{y === "Other" ? "Other" : `Year ${y}`}</option>)}
      </select>
      {group ? (
        <>
          <div className="ws-q" id="ws-group-label">Group</div>
          <div className="ws-readonly" id="ws-group" role="group" aria-labelledby="ws-group-label" data-testid="ws-group-fixed">{group}</div>
        </>
      ) : (
        <>
          <label className="ws-q" htmlFor="ws-group">Group <small>Your facilitator will tell you, e.g. G1.</small></label>
          <input id="ws-group" className="ws-input" value={groupCode} onChange={(e) => setGroupCode(e.target.value)} autoComplete="off" />
        </>
      )}

      <details className="ws-details">
        <summary>Contact details for the follow-up (optional)</summary>
        <p className="ws-muted">Kept separately from your answers and used only to remind you about the follow-up session.</p>
        <label className="ws-q" htmlFor="ws-name">Name</label>
        <input id="ws-name" className="ws-input" value={name} onChange={(e) => setName(e.target.value)} autoComplete="name" />
        <label className="ws-q" htmlFor="ws-phone">Phone</label>
        <input id="ws-phone" className="ws-input" value={phone} onChange={(e) => setPhone(e.target.value)} autoComplete="tel" inputMode="tel" />
      </details>

      <p className="ws-err" role="alert">{error}</p>
      <button type="submit" className="ui-btn ui-btn--primary ui-btn--lg ui-btn--block" disabled={busy}>
        {busy ? "Saving…" : "I agree, start"}
      </button>
      <p className="ws-muted ws-small">Questions: {info.contact}</p>
    </form>
  );
}

// ---------------------------------------------------------------- steps

function Waiting({ state, reload }: { state: WorkshopState; reload: () => void }) {
  const opens = formatOpens(state.opens_at);
  return (
    <div className="ws-card ws-center" data-testid="ws-waiting">
      <h1>That&apos;s it for today</h1>
      <p>Thank you! See you at the follow-up session in about a week.</p>
      <p>Your code is</p>
      <div className="ws-code">{state.code}</div>
      <p className="ws-muted">Please don&apos;t look anything up about today&apos;s activities before then. Just carry on as normal.</p>
      {opens && <p className="ws-muted">This page unlocks on {opens}, or when your facilitator opens it.</p>}
      <button type="button" className="ui-btn ws-btn-secondary" onClick={reload}>Check again</button>
    </div>
  );
}

export function StepView({ state, info, reload }: { state: WorkshopState; info: WorkshopInfo; reload: () => void }) {
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const collectRef = useRef<() => Data | string>(() => ({}));
  const formRef = useRef<HTMLFormElement>(null);

  if (state.withdrawn) {
    return <div className="ws-card ws-center"><h1>Thank you</h1><p>Your answers and photos have been removed.</p><p className="ws-muted">Questions: {info.contact}</p></div>;
  }
  if (state.waiting) return <Waiting state={state} reload={reload} />;
  if (state.finished || !state.step_id) {
    return <div className="ws-card ws-center" data-testid="ws-finished"><h1>All done. Thank you!</h1><p>You can close this page.</p></div>;
  }

  const p = state.payload || {};
  const title = state.steps[state.step_index]?.title || "";
  const last = state.step_index === state.steps.length - 1;

  const submit = async (e?: React.FormEvent) => {
    e?.preventDefault();
    if (busy) return;
    setError("");
    const data = collectRef.current();
    if (typeof data === "string") return setError(data);
    setBusy(true);
    try {
      await api("/api/workshop/step", { step_id: state.step_id, data });
      window.scrollTo?.(0, 0);
      reload();
    } catch (err) {
      setError((err as Error).message);
      setBusy(false);
    }
  };

  const register = (fn: () => Data | string) => {
    collectRef.current = fn;
  };

  const body = (() => {
    switch (state.step_id) {
      case "about": return <About p={p} register={register} />;
      case "draw": return <Draw p={p} register={register} code={state.code} />;
      case "read": return <Read p={p} register={register} onTimeUp={() => formRef.current?.requestSubmit()} />;
      case "quiz1": return <Quiz p={p} register={register} withConfidence={false} />;
      case "reflect1": return <Reflect p={p} register={register} />;
      case "recall": return <Recall register={register} />;
      case "map": return <MapStep register={register} />;
      case "quiz7": return <Quiz p={p} register={register} withConfidence />;
      case "week": return <Week p={p} register={register} />;
      case "connect": return <Connect p={p} register={register} />;
      case "load": return <Load p={p} register={register} />;
      case "redesign": return <Redesign p={p} register={register} />;
      case "debrief": return <Debrief p={p} register={register} />;
      default: return <p>Unknown step.</p>;
    }
  })();

  const nextLabel = state.step_id === "read" && !p.expired ? "I'm done reading" : last ? "Finish" : "Next";
  return (
    <form ref={formRef} className="ws-card" onSubmit={submit} noValidate data-step={state.step_id}>
      <p className="ws-eyebrow">{stepLabel(state)}</p>
      <h1>{title}</h1>
      {body}
      <p className="ws-err" role="alert">{error}</p>
      <button type="submit" className="ui-btn ui-btn--primary ui-btn--lg ui-btn--block" disabled={busy}>
        {busy ? "Saving…" : nextLabel}
      </button>
    </form>
  );
}

type StepProps = { p: Data; register: (fn: () => Data | string) => void };

// --- small controls

function Checks({ name, options, values, onChange }: { name: string; options: string[]; values: string[]; onChange: (v: string[]) => void }) {
  return (
    <div className="ws-chips">
      {options.map((o) => (
        <label className="ws-check" key={o}>
          <input type="checkbox" name={name} checked={values.includes(o)} onChange={(e) => onChange(e.target.checked ? [...values, o] : values.filter((x) => x !== o))} />
          <span>{o}</span>
        </label>
      ))}
    </div>
  );
}

function Radios({ name, options, value, onChange, legend }: { name: string; options: [string, string][]; value: string; onChange: (v: string) => void; legend: React.ReactNode }) {
  return (
    <fieldset className="ws-field">
      <legend className="ws-q">{legend}</legend>
      <div className="ws-chips">
        {options.map(([v, l]) => (
          <label className="ws-check" key={v}>
            <input type="radio" name={name} value={v} checked={value === v} onChange={() => onChange(v)} /> <span>{l}</span>
          </label>
        ))}
      </div>
    </fieldset>
  );
}

/**
 * A 0–100 slider whose value is null until the participant moves it. The
 * native range input always has a value, so "touched" is tracked separately
 * and an untouched slider is sent as null (the server rejects that).
 */
export function PercentSlider({ id, label, value, onChange, low = "0% (nothing)", high = "100% (everything)" }: {
  id: string; label: React.ReactNode; value: number | null; onChange: (v: number) => void; low?: string; high?: string;
}) {
  return (
    <div className="ws-slider">
      <label className="ws-q" htmlFor={id}>{label}</label>
      <input
        id={id}
        type="range"
        min={0}
        max={100}
        step={5}
        value={value ?? 50}
        data-touched={value === null ? "false" : "true"}
        aria-valuetext={value === null ? "not answered" : `${value}%`}
        onChange={(e) => onChange(Number(e.target.value))}
        onInput={(e) => onChange(Number((e.target as HTMLInputElement).value))}
      />
      <div className="ws-anchors"><span>{low}</span><span>{high}</span></div>
      <div className="ws-rangeval">{value === null ? <span className="ws-slider-hint" data-testid="ws-slider-hint">Not answered yet: tap or drag along the bar</span> : `${value}%`}</div>
    </div>
  );
}

function Photo({ kind, label, onState }: { kind: "drawing" | "map" | "redesign"; label: string; onState: (s: { uploaded: boolean; facilitator: boolean }) => void }) {
  const [status, setStatus] = useState("");
  const [preview, setPreview] = useState("");
  const [uploaded, setUploaded] = useState(false);
  const [fac, setFac] = useState(false);
  useEffect(() => onState({ uploaded, facilitator: fac }), [uploaded, fac, onState]);
  return (
    <div className="ws-photo">
      <label className="ws-q" htmlFor={`ws-photo-${kind}`}>{label}<small>Take a clear photo from straight above, in good light.</small></label>
      <input
        id={`ws-photo-${kind}`}
        type="file"
        accept="image/jpeg,image/png,image/webp,image/*"
        capture="environment"
        onChange={async (e) => {
          const f = e.target.files?.[0];
          if (!f) return;
          setStatus("Uploading…");
          try {
            await uploadWorkshopPhoto(`/api/workshop/photos?kind=${kind}`, f);
            setPreview(URL.createObjectURL(f));
            setUploaded(true);
            setStatus("Uploaded");
          } catch (err) {
            setStatus((err as Error).message);
          }
        }}
      />
      <p className="ws-muted" aria-live="polite">{status}</p>
      {/* eslint-disable-next-line @next/next/no-img-element -- local blob preview of the participant's own photo */}
      {preview && <img className="ws-photo-prev" src={preview} alt="" />}
      <label className="ws-check">
        <input type="checkbox" checked={fac} onChange={(e) => setFac(e.target.checked)} />
        <span>A facilitator will photograph it for me</span>
      </label>
    </div>
  );
}

// --- Day 1

function About({ p, register }: StepProps) {
  const [subject, setSubject] = useState("");
  const [subjectOther, setSubjectOther] = useState("");
  const [materials, setMaterials] = useState<string[]>([]);
  const [revision, setRevision] = useState<string[]>([]);
  const [story, setStory] = useState("");
  const [forgetting, setForgetting] = useState("");
  register(() => (subject ? { subject, subjectOther, materials, revision, studyStory: story, forgetting } : "Pick the subject you study most"));
  return (
    <>
      <p>Some quick questions about how you study now. There are no right answers.</p>
      <label className="ws-q" htmlFor="ws-subject">Which subject area do you study most?</label>
      <select id="ws-subject" className="ws-input" value={subject} onChange={(e) => setSubject(e.target.value)}>
        <option value="">Choose…</option>
        {(p.subjects as string[] || []).map((s) => <option key={s}>{s}</option>)}
      </select>
      <input className="ws-input ws-gap" placeholder="If other, which?" value={subjectOther} onChange={(e) => setSubjectOther(e.target.value)} aria-label="Other subject" />
      <p className="ws-q">What do you study with? <small>Tick all that apply.</small></p>
      <Checks name="materials" options={(p.materials as string[]) || []} values={materials} onChange={setMaterials} />
      <p className="ws-q">Before an exam, what do you usually do? <small>Tick all that apply.</small></p>
      <Checks name="revision" options={(p.revision_methods as string[]) || []} values={revision} onChange={setRevision} />
      <label className="ws-q" htmlFor="ws-story">Describe the last time you studied for an exam. What did you actually do, step by step?</label>
      <textarea id="ws-story" className="ws-input" value={story} onChange={(e) => setStory(e.target.value)} />
      <label className="ws-q" htmlFor="ws-forg">When you come back to something you studied weeks ago, what&apos;s hardest about it?</label>
      <textarea id="ws-forg" className="ws-input" value={forgetting} onChange={(e) => setForgetting(e.target.value)} />
    </>
  );
}

function usePhotoState(initial: boolean) {
  const [photo, setPhoto] = useState({ uploaded: initial, facilitator: false });
  const onState = useCallback((s: { uploaded: boolean; facilitator: boolean }) => setPhoto((prev) => ({ uploaded: prev.uploaded || s.uploaded, facilitator: s.facilitator })), []);
  return [photo, onState] as const;
}

function Draw({ p, register, code }: StepProps & { code: string }) {
  const [features, setFeatures] = useState("");
  const [first, setFirst] = useState("");
  const [photo, onPhoto] = usePhotoState(Boolean(p.has_photo));
  register(() => {
    if (!photo.uploaded && !photo.facilitator) return "Add a photo of your drawing (or tick that a facilitator will take it)";
    if (!features.trim()) return "List at least one feature";
    return { features, firstThing: first, facilitatorWillPhotograph: photo.facilitator };
  });
  return (
    <>
      <p className="ws-task">{String(p.task || "")}</p>
      <p><b>Use the paper and pens on the table.</b> You have about 15 minutes. Boxes, arrows and stick figures are perfect. If you change your mind, <b>cross it out</b> instead of starting again. We&apos;re interested in that too!</p>
      <p><b>Write your code</b>{code ? <> (<b className="ws-inline-code">{code}</b>, also shown at the top of the screen)</> : null} in the corner of the page before you start. When you&apos;re done, come back here.</p>
      <Photo kind="drawing" label="Photo of your drawing" onState={onPhoto} />
      <label className="ws-q" htmlFor="ws-feat">List the features of your study helper <small>One per line.</small></label>
      <textarea id="ws-feat" className="ws-input" value={features} onChange={(e) => setFeatures(e.target.value)} />
      <label className="ws-q" htmlFor="ws-first">What&apos;s the very first thing you&apos;d see when you open it?</label>
      <input id="ws-first" className="ws-input" value={first} onChange={(e) => setFirst(e.target.value)} />
    </>
  );
}

function Read({ p, register, onTimeUp }: StepProps & { onTimeUp: () => void }) {
  const [notes, setNotes] = useState(false);
  const [left, setLeft] = useState(Number(p.seconds_left) || 0);
  const fired = useRef(false);
  register(() => ({ tookNotes: notes }));
  useEffect(() => {
    if (p.expired) return;
    const end = Date.now() + (Number(p.seconds_left) || 0) * 1000;
    const id = setInterval(() => {
      const s = Math.max(0, Math.round((end - Date.now()) / 1000));
      setLeft(s);
      if (s === 0 && !fired.current) {
        fired.current = true;
        clearInterval(id);
        onTimeUp();
      }
    }, 500);
    return () => clearInterval(id);
  }, [p.expired, p.seconds_left, onTimeUp]);
  if (p.expired) return <p>Reading time is over. Tap Next to continue.</p>;
  const parts = (p.parts as ReadingPart[]) || [];
  return (
    <>
      <div className={`ws-timer${left <= 60 ? " ws-timer--low" : ""}`} role="timer" aria-live="off">
        <span>Reading time</span><b>{formatClock(left)}</b>
      </div>
      <p className="ws-muted">Study this page as you normally would. You may take notes on paper. When time runs out, the page closes and we&apos;ll collect your notes.</p>
      <article className="ws-reading">
        <h2>{String(p.title || "")}</h2>
        {parts.map((part) => (
          <section key={part.key}>
            <h3>{part.heading}</h3>
            {part.format === "paragraph" ? (
              <p>{part.text}</p>
            ) : (
              <>
                <ol>{(part.points || []).map((x, i) => <li key={i}>{x}</li>)}</ol>
                <WorkshopFigure name={part.figure || ""} />
              </>
            )}
          </section>
        ))}
      </article>
      <label className="ws-check"><input type="checkbox" checked={notes} onChange={(e) => setNotes(e.target.checked)} /> <span>I took notes on paper</span></label>
    </>
  );
}

function Quiz({ p, register, withConfidence }: StepProps & { withConfidence: boolean }) {
  const questions = (p.questions as WorkshopQuestion[]) || [];
  const [answers, setAnswers] = useState<Record<string, string>>({});
  const [conf, setConf] = useState<Record<string, number | null>>({});
  register(() => {
    const built = buildAnswers(questions, answers, withConfidence ? conf : null);
    if (built.untouched) {
      const n = questions.findIndex((q) => q.id === built.untouched) + 1;
      return `Move the "how sure" slider for question ${n}`;
    }
    return { answers: built.answers };
  });
  return (
    <>
      <p>
        {withConfidence
          ? "Answer from memory. A short phrase is fine. For each one, also tell us how sure you are."
          : "Please hand your notes to the facilitator first. Answer from memory, and a short phrase is fine. If you don't know, leave it blank."}
      </p>
      {questions.map((q, i) => (
        <div className="ws-qitem" key={q.id}>
          <label className="ws-q" htmlFor={`ws-a-${q.id}`}>{i + 1}. {q.text}</label>
          <input id={`ws-a-${q.id}`} className="ws-input" autoComplete="off" value={answers[q.id] || ""} onChange={(e) => setAnswers((a) => ({ ...a, [q.id]: e.target.value }))} />
          {withConfidence && (
            <PercentSlider id={`ws-c-${q.id}`} label="How sure are you?" value={conf[q.id] ?? null} onChange={(v) => setConf((c) => ({ ...c, [q.id]: v }))} low="0% (a guess)" high="100% (certain)" />
          )}
        </div>
      ))}
    </>
  );
}

function Reflect({ p, register }: StepProps) {
  const halves = (p.halves as { key: string; heading: string }[]) || [];
  const [harder, setHarder] = useState("");
  const [effort, setEffort] = useState("");
  const [reminded, setReminded] = useState("");
  const [prediction, setPrediction] = useState<number | null>(null);
  register(() => {
    if (!harder || !effort || prediction === null) return "Please answer every question (move the slider to give your guess)";
    return { harderHalf: harder, effort: Number(effort), reminded, prediction };
  });
  return (
    <>
      <Radios name="harder" legend="Which half felt harder to read?" value={harder} onChange={setHarder} options={[...halves.map((h) => [h.key, h.heading] as [string, string]), ["same", "About the same"]]} />
      <fieldset className="ws-field">
        <legend className="ws-q">How much effort did the reading take? <small>1 = very low · 9 = very high</small></legend>
        <div className="ws-scale">
          {[1, 2, 3, 4, 5, 6, 7, 8, 9].map((n) => (
            <label key={n}><input type="radio" name="effort" value={n} checked={effort === String(n)} onChange={() => setEffort(String(n))} /><span>{n}</span></label>
          ))}
        </div>
      </fieldset>
      <label className="ws-q" htmlFor="ws-rem">Did any of it remind you of something you already know? What?</label>
      <textarea id="ws-rem" className="ws-input" placeholder="e.g. something from home, a subject, a place…" value={reminded} onChange={(e) => setReminded(e.target.value)} />
      <PercentSlider id="ws-pred" label="How much of this reading do you think you'll still remember in a week?" value={prediction} onChange={setPrediction} />
    </>
  );
}

// --- Day 7

function Recall({ register }: { register: StepProps["register"] }) {
  const [text, setText] = useState("");
  register(() => (text.trim() ? { text } : "Write anything you remember, even single words"));
  return (
    <>
      <p>Last week you read a short page about an island. <b>Before anything else</b>, write down everything you still remember about it: facts, words, numbers, anything. Bullet points are fine. Please write the ideas <b>in the order they come back to you</b>.</p>
      <textarea className="ws-input ws-tall" aria-label="What you remember" value={text} onChange={(e) => setText(e.target.value)} />
    </>
  );
}

function MapStep({ register }: { register: StepProps["register"] }) {
  const [note, setNote] = useState("");
  const [photo, onPhoto] = usePhotoState(false);
  register(() => (!photo.uploaded && !photo.facilitator ? "Add a photo of your map (or tick that a facilitator will take it)" : { note, facilitatorWillPhotograph: photo.facilitator }));
  return (
    <>
      <p>On the paper on the table, draw a quick map of what you still remember. Draw <b>lines between things that go together</b>. You have 3 minutes.</p>
      <Photo kind="map" label="Photo of your map" onState={onPhoto} />
      <label className="ws-q" htmlFor="ws-mn">Anything you want to say about your map? <small>Optional.</small></label>
      <input id="ws-mn" className="ws-input" value={note} onChange={(e) => setNote(e.target.value)} />
    </>
  );
}

function Week({ p, register }: StepProps) {
  const [w, setW] = useState({ thoughtAbout: false, talked: false, lookedUp: false });
  const [expected, setExpected] = useState("");
  const [reflection, setReflection] = useState("");
  const [helper, setHelper] = useState("");
  const [helperOther, setHelperOther] = useState("");
  register(() => (!expected || !helper ? "Please answer every question" : { ...w, expectedTest: expected, predictionReflection: reflection, day3Helper: helper, day3Other: helperOther }));
  const prediction = typeof p.prediction === "number" ? p.prediction : null;
  return (
    <>
      <p className="ws-q">During the week, did you…</p>
      {([["thoughtAbout", "think about the reading"], ["talked", "talk about it with anyone"], ["lookedUp", "look anything up about it"]] as const).map(([k, l]) => (
        <label className="ws-check" key={k}><input type="checkbox" checked={w[k]} onChange={(e) => setW((x) => ({ ...x, [k]: e.target.checked }))} /> <span>{l}</span></label>
      ))}
      <Radios name="expected" legend="Did you expect to be asked about the reading again today?" value={expected} onChange={setExpected} options={[["yes", "Yes"], ["no", "No"], ["unsure", "Not sure"]]} />
      <label className="ws-q" htmlFor="ws-pr">
        {prediction !== null
          ? <>Last week you guessed you&apos;d remember about <b data-testid="ws-prediction">{prediction}%</b>. How close do you think that was?</>
          : "How much do you think you remembered compared with what you expected?"}
      </label>
      <textarea id="ws-pr" className="ws-input" value={reflection} onChange={(e) => setReflection(e.target.value)} />
      <Radios name="d3" legend="If something had reminded you about it on day 3, what would have helped most?" value={helper} onChange={setHelper}
        options={[["question", "A question to answer"], ["summary", "A short summary"], ["map", "A map of the ideas"], ["fulltext", "The full text again"], ["other", "Something else"]]} />
      <input className="ws-input ws-gap" placeholder="If something else, what?" aria-label="Something else" value={helperOther} onChange={(e) => setHelperOther(e.target.value)} />
    </>
  );
}

function Connect({ p, register }: StepProps) {
  const questions = (p.questions as WorkshopQuestion[]) || [];
  const [text, setText] = useState<Record<string, string>>({});
  const [better, setBetter] = useState("");
  const [together, setTogether] = useState("");
  const [alone, setAlone] = useState("");
  register(() => (!better ? "Please answer every question" : { ...text, remindedBetter: better, together, alone }));
  const reminded = String(p.reminded || "");
  return (
    <>
      {questions.map((q) => (
        <div key={q.id}>
          <label className="ws-q" htmlFor={`ws-${q.id}`}>{q.text}</label>
          <textarea id={`ws-${q.id}`} className="ws-input" value={text[q.id] || ""} onChange={(e) => setText((t) => ({ ...t, [q.id]: e.target.value }))} />
        </div>
      ))}
      <Radios name="rb" value={better} onChange={setBetter} options={[["yes", "Yes"], ["no", "No"], ["unsure", "Not sure"], ["na", "Nothing reminded me"]]}
        legend={reminded
          ? <>Last week you wrote that the reading reminded you of: <i data-testid="ws-reminded">“{reminded}”</i>. Do you remember those parts better than the rest?</>
          : "Last week, did any part remind you of something you knew? Do you remember those parts better?"} />
      <label className="ws-q" htmlFor="ws-tg">Which ideas came back to you together, as a group?</label>
      <textarea id="ws-tg" className="ws-input" value={together} onChange={(e) => setTogether(e.target.value)} />
      <label className="ws-q" htmlFor="ws-al">Which came back alone, or not at all?</label>
      <textarea id="ws-al" className="ws-input" value={alone} onChange={(e) => setAlone(e.target.value)} />
    </>
  );
}

function Load({ p, register }: StepProps) {
  const halves = (p.halves as { key: string; heading: string; format: string }[]) || [];
  const [betterHalf, setBetterHalf] = useState("");
  const [first, setFirst] = useState("");
  const [heavy, setHeavy] = useState("");
  const [relearn, setRelearn] = useState("");
  register(() => (!betterHalf || !first ? "Please answer every question" : { betterHalf, firstComes: first, heavyLost: heavy, relearn }));
  return (
    <>
      <p>On your page last week, one half was a normal paragraph and the other was short points with a small drawing:</p>
      <ul>{halves.map((h) => <li key={h.key}><b>{h.heading}</b>: {h.format === "paragraph" ? "paragraph" : "short points + drawing"}</li>)}</ul>
      <Radios name="bh" legend="Which half do you remember better?" value={betterHalf} onChange={setBetterHalf} options={[...halves.map((h) => [h.key, h.heading] as [string, string]), ["same", "About the same"]]} />
      <Radios name="fc" legend="When you try to remember, what comes first?" value={first} onChange={setFirst} options={[["words", "The words"], ["drawing", "The drawing"], ["list", "The list"], ["nothing", "Nothing in particular"]]} />
      <label className="ws-q" htmlFor="ws-hl">Last week, which part felt heavy to read? Is that also the part you&apos;ve lost?</label>
      <textarea id="ws-hl" className="ws-input" value={heavy} onChange={(e) => setHeavy(e.target.value)} />
      <label className="ws-q" htmlFor="ws-rl">If you had to learn this again, how would you want the page to look?</label>
      <textarea id="ws-rl" className="ws-input" value={relearn} onChange={(e) => setRelearn(e.target.value)} />
    </>
  );
}

function Redesign({ p, register }: StepProps) {
  const [added, setAdded] = useState("");
  const [useless, setUseless] = useState("");
  const [one, setOne] = useState("");
  const [photo, onPhoto] = usePhotoState(Boolean(p.has_photo));
  register(() => (!photo.uploaded && !photo.facilitator ? "Add a photo of your green-pen changes (or tick that a facilitator will take it)" : { added, useless, oneThing: one, facilitatorWillPhotograph: photo.facilitator }));
  const drawingId = typeof p.drawing_id === "string" ? p.drawing_id : "";
  return (
    <>
      {drawingId && (
        <>
          <p>Here&apos;s the study helper you drew last week:</p>
          {/* eslint-disable-next-line @next/next/no-img-element -- authenticated API image, not a static asset */}
          <img className="ws-photo-prev" src={`/api/workshop/photos/${drawingId}`} alt="Your drawing from day 1" />
        </>
      )}
      <p className="ws-task">Your facilitator will hand you your drawing and a <b>green pen</b>. Now that you&apos;ve felt how much you forgot in one week, what would you add, remove or change? Draw it straight onto your old page in green.</p>
      <Photo kind="redesign" label="Photo of your green-pen changes" onState={onPhoto} />
      <label className="ws-q" htmlFor="ws-ad">What did you add, and why?</label>
      <textarea id="ws-ad" className="ws-input" value={added} onChange={(e) => setAdded(e.target.value)} />
      <label className="ws-q" htmlFor="ws-us">Is anything on your old drawing now useless?</label>
      <textarea id="ws-us" className="ws-input" value={useless} onChange={(e) => setUseless(e.target.value)} />
      <label className="ws-q" htmlFor="ws-ot">If your helper could do only ONE thing on day 3, what should it be?</label>
      <input id="ws-ot" className="ws-input" value={one} onChange={(e) => setOne(e.target.value)} />
    </>
  );
}

function Debrief({ p, register }: StepProps) {
  const [keep, setKeep] = useState(true);
  const [questions, setQuestions] = useState("");
  register(() => ({ keepData: keep, questions }));
  return (
    <>
      <p><b>Thank you. Here&apos;s what this was really about.</b></p>
      <p>We&apos;re designing a study tool that helps students hold on to what they read over a semester. We didn&apos;t tell you everything last week, because we wanted to see your own ideas and how much people naturally remember after a week. Knowing about the follow-up questions might have changed how you studied. Please don&apos;t worry about your score. Everyone forgets, and that is exactly what we&apos;re studying.</p>
      <p>Your answers are linked only to your code, not your name. Now that you know the full purpose, you can still ask us to remove your data.</p>
      <label className="ws-check"><input type="checkbox" name="keep" checked={keep} onChange={(e) => setKeep(e.target.checked)} /> <span>I&apos;m happy for my answers and drawings to be used in this research</span></label>
      {!keep && <p className="ws-warn">When you tap Finish, your answers and photos will be deleted.</p>}
      <label className="ws-q" htmlFor="ws-qq">Any questions or comments for us? <small>Optional.</small></label>
      <textarea id="ws-qq" className="ws-input" value={questions} onChange={(e) => setQuestions(e.target.value)} />
      <p className="ws-muted">Questions later: {String(p.contact || "")}</p>
    </>
  );
}
