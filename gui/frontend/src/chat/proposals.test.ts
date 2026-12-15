import { applyEvent, fromState } from "./session";
import type { ChatEvent, chat, history } from "../api/models";
import { tstState } from "../test/state";

// swarm-unknown-toolchain 4.2: событие прогона несёт данные карточки с набором;
// событие без них убирает запись.
const prop = { Gate: "make check", Tests: [{ Pattern: "t/**", Files: 3 }] } as unknown as chat.SwarmProposal;
const mkRun = (state: string) => ({ ID: 4, SessionID: "s", State: state }) as unknown as history.Run;

test("a run event with a proposal updates the proposals; one without removes the entry", () => {
  let v = fromState(tstState("s"));
  const ev = (seq: number, state: string, p?: chat.SwarmProposal): ChatEvent => ({ SessionID: "s", Seq: seq, Kind: "run", Run: mkRun(state), Proposal: p });
  let r = applyEvent(v, ev(1, "proposed", prop));
  expect(r.reload).toBe(false);
  v = r.view;
  expect(v.swarm.Proposals?.["4"]).toBe(prop);
  const next = { ...prop, Gate: "make ci" } as chat.SwarmProposal;
  v = applyEvent(v, ev(2, "trying", next)).view;
  expect(v.swarm.Proposals?.["4"]?.Gate).toBe("make ci");
  expect(v.swarm.Runs).toHaveLength(1);
  v = applyEvent(v, ev(3, "queued")).view;
  expect(v.swarm.Proposals?.["4"]).toBeUndefined();
  expect(v.swarm.Runs?.[0].State).toBe("queued");
});

test("a run without a proposal keeps the other runs' entries", () => {
  const v = fromState(tstState("s"));
  let r = applyEvent(v, { SessionID: "s", Seq: 1, Kind: "run", Run: mkRun("proposed"), Proposal: prop }).view;
  r = applyEvent(r, { SessionID: "s", Seq: 2, Kind: "run", Run: { ...mkRun("queued"), ID: 5 } as history.Run }).view;
  expect(r.swarm.Proposals?.["4"]).toBe(prop);
});
