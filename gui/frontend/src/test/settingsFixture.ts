// Фикстура экрана настроек: описание конфига, как его отдаёт SettingsAPI.Load.
import type { app } from "../api/models";

export const G = "/h/.config/fibe/profiles.yaml";
export const R = "/r/.fibe/profiles.yaml";

export const profiles = {
  stand: { name: "stand", kind: "local_stand", family: "qwen", lane: "free", base_url: "http://s:8004", model: "m", context_window: 600000, optimal_jobs: 2 },
  gemma: { name: "gemma", kind: "local_stand", family: "gemma", lane: "free", base_url: "http://g:1", model: "g" },
  opus: { name: "opus", kind: "claude_sub", family: "claude", lane: "paid", model: "opus" },
  sonnet: { name: "sonnet", kind: "claude_sub", family: "claude", lane: "paid", model: "sonnet" },
};

export type Over = {
  effective?: Record<string, unknown> | null;
  global?: Record<string, unknown>;
  repo?: Record<string, unknown>;
  error?: string;
  source?: Record<string, string>;
  uses?: Record<string, string[]>;
  app?: Record<string, unknown>;
};

export function settings(o: Over = {}): app.Settings {
  const effective =
    o.effective === null
      ? null
      : { default_local: "stand", default_paid: "opus", profiles, modes: { quality: { paid: "opus" } }, ...o.effective };
  return {
    Config: {
      Global: { File: { Path: G, Data: null, Version: "gv" }, Error: "", Set: ["default_local", "default_paid", "modes.quality", "profiles.stand", "profiles.gemma", "profiles.opus", "profiles.sonnet"], Values: { default_local: "stand", default_paid: "opus", profiles: {} }, ...o.global },
      Repo: { File: { Path: R, Data: null, Version: "" }, Error: "", Set: null, Values: null, ...o.repo },
      Effective: effective,
      Error: o.error ?? "",
      Modes: [
        { name: "cheap", local: "stand", paid: "opus", candidates: 2, max_paid_calls: 1 },
        { name: "balanced", local: "stand", paid: "opus", candidates: 3, max_paid_calls: 5, probes: "auto" },
        { name: "quality", local: "stand", paid: "opus", candidates: 3, max_paid_calls: 8, probes: "always" },
      ],
      Source: { default_local: G, default_paid: G, "modes.quality": G, "profiles.stand": G, "profiles.gemma": G, "profiles.opus": G, "profiles.sonnet": G, ...o.source },
    },
    App: { Orchestrator: "", ...o.app },
    AppFile: { Path: "/h/.config/fibe/app.yaml", Data: null, Version: "" },
    AppError: "",
    Toolchain: "",
    ToolchainError: "",
    Uses: { stand: ["default_local"], opus: ["default_paid", "modes.quality.paid"], ...o.uses },
  } as unknown as app.Settings;
}

export const set = (Key: string[], Value: unknown) => ({ Key, Value, Delete: false });
export const del = (Key: string[]) => ({ Key, Value: null, Delete: true });
