// Прогон целиком (desktop-app «Прогоны»): задача, план, статус, кандидаты, их
// дифы и журналы гейта, матрица зондов, вердикт судьи, токены и платные вызовы.
// Два отмеченных кандидата сравниваются рядом по файлам.
import { useCallback, useEffect, useState } from "react";
import { useBackend } from "../api/backend";
import type { chat, runs } from "../api/models";
import { DiffView } from "../components/DiffView";
import { splitPatch } from "../feed/patch";
import { AuthorAttempts } from "./AuthorAttempts";
import { duration, gate, reviewText } from "./format";

// show — метка кандидата, чей диф открыть сразу (диф победителя из карточки прогона).
export function RunView({ repo, id, show, onClose }: { repo: string; id: string; show?: string; onClose: () => void }) {
  const backend = useBackend();
  const [d, setD] = useState<runs.Detail | null>(null);
  const [error, setError] = useState("");
  const [shown, setShown] = useState<string | null>(null);
  const [compare, setCompare] = useState<string[]>([]);

  const load = useCallback(() => {
    let live = true;
    backend.runs.Load(repo, id).then(
      (x) => {
        if (!live) return;
        setD(x);
        setError("");
      },
      (err) => live && setError(String(err)),
    );
    return () => {
      live = false;
    };
  }, [backend, repo, id]);

  useEffect(() => {
    setD(null);
    setShown(show ?? null);
    setCompare([]);
    return load();
  }, [load, show]);

  const rep = d?.Report;
  const cands = d?.Candidates ?? [];
  const toggle = (label: string) => setCompare((c) => (c.includes(label) ? c.filter((x) => x !== label) : [...c, label]));
  const pair = compare.length === 2 ? compare.map((l) => cands.find((c) => c.Label === l)).filter((c): c is runs.Candidate => !!c) : [];
  const open = cands.find((c) => c.Label === shown);

  return (
    <section className="run-view" aria-label={`Run ${id}`}>
      <header className="viewer-head">
        <span className="viewer-path" title={id}>
          Run {id}
        </span>
        <button type="button" aria-label="Refresh run" title="Refresh run" onClick={() => load()}>
          ↻
        </button>
        <button type="button" aria-label="Close run" onClick={onClose}>
          ×
        </button>
      </header>
      <div className="viewer-scroll">
        {error && (
          <p role="alert" className="notice error">
            {error}
          </p>
        )}
        {rep && (
          <>
            <dl className="run-facts">
              <dt>Status</dt>
              <dd>
                <span className="badge">{rep.status}</span>
                {rep.entry_mode === "do" && <span className="muted"> fibe do</span>}
              </dd>
              <dt>Mode</dt>
              <dd>{rep.slider}</dd>
              <dt>Time</dt>
              <dd>
                {rep.started_at ? new Date(rep.started_at as unknown as string).toLocaleString() : ""} · {duration(rep.wall_sec)}
              </dd>
              <dt>Cost</dt>
              <dd>
                Paid calls: {rep.paid_calls} of {rep.max_paid_calls}
                {rep.plan_paid_calls ? ` (planning: ${rep.plan_paid_calls})` : ""} · Local tokens: {rep.local_in_tokens} in, {rep.local_out_tokens} out
              </dd>
              <dt>Gate</dt>
              <dd>
                <code>{rep.gate_cmd}</code> · {rep.gate_mode}
              </dd>
            </dl>
            <AuthorAttempts author={rep.test_author} />
            {rep.error && <p className="notice error">{rep.error}</p>}
            {rep.judge_unavailable && <p className="notice">Judge unavailable: {rep.judge_unavailable}</p>}
            {rep.probes_unavailable && <p className="notice">Probes unavailable: {rep.probes_unavailable}</p>}
            <details open>
              <summary>Task</summary>
              <pre className="run-text">{d?.Task}</pre>
            </details>
            {d?.Plan != null && (
              <details>
                <summary>Plan</summary>
                <pre className="run-text">{JSON.stringify(d.Plan, null, 2)}</pre>
              </details>
            )}
            <table aria-label="Candidates" className="grid">
              <thead>
                <tr>
                  <th>Compare</th>
                  <th>Candidate</th>
                  <th>Model</th>
                  <th>Lens</th>
                  <th>Gate</th>
                  <th>Lines</th>
                  <th>Turns</th>
                  <th>Tokens</th>
                  <th>Time</th>
                </tr>
              </thead>
              <tbody>
                {cands.map((c) => {
                  const r = c.Result;
                  // Номера repair и эскалации свои (N+10, N+20): победитель — по номеру.
                  const winner = r.index === rep.winner_index;
                  return (
                    <tr key={c.Label} className={winner ? "winner" : ""}>
                      <td>
                        <input
                          type="checkbox"
                          aria-label={`Compare ${c.Label}`}
                          checked={compare.includes(c.Label)}
                          disabled={compare.length === 2 && !compare.includes(c.Label)}
                          onChange={() => toggle(c.Label)}
                        />
                      </td>
                      <td>
                        <button type="button" aria-pressed={shown === c.Label} onClick={() => setShown(shown === c.Label ? null : c.Label)}>
                          {c.Label}
                        </button>
                        {winner && <span className="badge"> winner</span>}
                      </td>
                      <td>{r.model || r.profile_name}</td>
                      <td>{r.lens}</td>
                      <td>{gate(r)}</td>
                      <td>{r.diff_lines}</td>
                      <td>{r.turns}</td>
                      <td>
                        {r.input_tokens} / {r.output_tokens}
                      </td>
                      <td>{duration(Number(r.duration) / 1e9)}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
            {open && <CandidateFiles c={open} />}
            {pair.length === 2 && <Compare a={pair[0]} b={pair[1]} />}
            <Probes rep={rep} labels={cands} />
            {rep.judge && (
              <section className="run-judge" aria-label="Judge verdict">
                <h4>
                  Judge: {rep.judge.verdict}
                  {rep.judge.winner ? ` · winner ${rep.judge.winner}` : ""}
                  {rep.judge.unjudged ? " · unjudged" : ""}
                </h4>
                <p>{rep.judge.summary}</p>
                <ul>
                  {(rep.judge.candidates ?? []).map((c) => (
                    <li key={c.id}>
                      {c.id}: {c.status}
                      {(c.defects ?? []).length > 0 && (
                        <ul>
                          {(c.defects ?? []).map((x, i) => (
                            <li key={i}>{x}</li>
                          ))}
                        </ul>
                      )}
                    </li>
                  ))}
                </ul>
              </section>
            )}
            {(rep.reviews ?? []).length > 0 && (
              <section className="run-judge" aria-label="Advisory reviews">
                <h4>Advisory reviews (no veto)</h4>
                {(rep.reviews ?? []).map((r) => (
                  <div key={r.profile}>
                    <p>{`${r.profile}${r.model ? ` (${r.model})` : ""}: ${reviewText(r)}`}</p>
                    {r.summary && <p>{r.summary}</p>}
                    {(r.findings ?? []).length > 0 && (
                      <ul>
                        {(r.findings ?? []).map((f, i) => (
                          <li key={i}>{[f.severity, f.file && (f.line ? `${f.file}:${f.line}` : f.file), f.text].filter(Boolean).join(" · ")}</li>
                        ))}
                      </ul>
                    )}
                  </div>
                ))}
              </section>
            )}
          </>
        )}
      </div>
    </section>
  );
}

function files(c: runs.Candidate): chat.FileDiff[] {
  return c.Patch ? splitPatch(c.Patch) : [];
}

function CandidateFiles({ c }: { c: runs.Candidate }) {
  return (
    <section className="run-candidate" aria-label={`Candidate ${c.Label}`}>
      {c.Problem && <p className="notice">{c.Problem}</p>}
      {!c.Problem && files(c).length === 0 && <p className="empty">No changes</p>}
      {files(c).map((f) => (
        <DiffView key={f.Path} file={f} />
      ))}
      {c.GateLog && (
        <details open>
          <summary>Gate log</summary>
          {c.GateLogCut && <p className="muted">Showing the end of the gate log</p>}
          <pre className="run-text">{c.GateLog}</pre>
        </details>
      )}
    </section>
  );
}

function Compare({ a, b }: { a: runs.Candidate; b: runs.Candidate }) {
  const fa = new Map(files(a).map((f) => [f.Path, f]));
  const fb = new Map(files(b).map((f) => [f.Path, f]));
  const paths = [...new Set([...fa.keys(), ...fb.keys()])].sort();
  const side = (c: runs.Candidate, f: chat.FileDiff | undefined) => (
    <div className="compare-side">
      {c.Problem ? <p className="notice">{c.Problem}</p> : f ? <DiffView file={f} head={false} /> : <p className="empty">No change in this file</p>}
    </div>
  );
  return (
    <section className="compare" aria-label={`Compare ${a.Label} and ${b.Label}`}>
      <div className="compare-head">
        <span>{a.Label}</span>
        <span>{b.Label}</span>
      </div>
      {paths.map((p) => (
        <div key={p} className="compare-file">
          <div className="compare-path">{p}</div>
          <div className="compare-row">
            {side(a, fa.get(p))}
            {side(b, fb.get(p))}
          </div>
        </div>
      ))}
    </section>
  );
}

function Probes({ rep, labels }: { rep: runs.Detail["Report"]; labels: runs.Candidate[] }) {
  const results = rep.probes?.results;
  if (!results || Object.keys(results).length === 0) return null;
  const idx = [...new Set(Object.values(results).flatMap((r) => Object.keys(r ?? {}).map(Number)))].sort((x, y) => x - y);
  const name = (i: number) => labels.find((c) => c.Result.index === i)?.Label ?? `c${i}`;
  return (
    <table aria-label="Probes" className="grid">
      <thead>
        <tr>
          <th>Probe</th>
          {idx.map((i) => (
            <th key={i}>{name(i)}</th>
          ))}
        </tr>
      </thead>
      <tbody>
        {Object.keys(results)
          .sort()
          .map((file) => (
            <tr key={file}>
              <td>{file}</td>
              {idx.map((i) => {
                const v = results[file]?.[`${i}`] ?? "";
                return (
                  <td key={i} className={`probe ${v}`}>
                    {v}
                  </td>
                );
              })}
            </tr>
          ))}
      </tbody>
    </table>
  );
}
