import type { run } from "../api/models";

type Summary = run.RunReport["timing"];
const labels: Record<string,string> = {
  waiting_slot: "waiting for a slot", slot: "working", waiting_command: "waiting for a command",
  request: "receiving response", first_data: "waiting for response", command: "running command",
  tool: "using tool", retry: "retry delay", gate: "checking result", red_gate: "checking RED",
  base_gate: "checking base", executor: "working", workspace: "preparing copy", setup: "setting up",
};
const seconds = (ms: number) => Math.max(0, Math.floor(ms / 1000)) + "s";

export function Timing({ value: v, now }: { value?: Summary; now?: number }) {
  if (!v) return null;
  const elapsed = now ? Math.max(v.elapsed_ms, now - Date.parse(String(v.started_at))) : v.elapsed_ms;
  return <div className="agent-action" style={{overflowWrap: "anywhere"}}>
    {v.limit ? <div>{v.model} · {v.busy}/{v.limit} slots · {v.waiting} waiting · {v.source}</div> : null}
    {v.source === "fallback" && <div role="status">Set optimal_jobs on the stand or model to allow parallel work.</div>}
    {v.actors?.map((a) => {
      const current = a.active?.at(-1);
      const name = a.role.replaceAll("_"," ") + (a.index ? " #" + a.index : "");
      if (now && !current) return null;
      const details = Object.keys(a.total_ms ?? {}).length;
      return <div key={name + ":" + a.attempt}>
        {name} · {current ? (labels[current.phase] ?? current.phase) + " " + seconds(elapsed - current.start_ms) :
          details ? Object.entries(a.total_ms ?? {}).map(([k,d]) => (labels[k] ?? k) + " " + seconds(d ?? 0) +
            (a.outcomes?.[k] && a.outcomes[k] !== "ok" ? " (" + a.outcomes[k] + ")" : "")).join(" · ") : a.outcome}
        {a.last_response_ms != null && now && " · last reply " + seconds(elapsed - a.last_response_ms) + " ago"}
      </div>;
    })}
    {v.log && <div>{v.log === "partial" ? "Timing log incomplete" : "Log · " + v.log}</div>}
    {v.partial && <div>Incomplete measurements</div>}
  </div>;
}
