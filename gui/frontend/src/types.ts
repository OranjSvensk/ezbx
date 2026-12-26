// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

export interface CLIResult<T = unknown> {
  ok: boolean;
  code?: string;
  error?: string;
  output?: string;
  data?: T;
}

export interface BoardSummary {
  url: string;
  endpoint?: string;
  keySource: string;
  keyEnv?: string;
  keyFile?: string;
  keyStatus: string;
}

export interface BoxSummary {
  name: string;
  workspace: string;
  memory?: string;
  cpus?: number;
  pids: number;
  network: string;
  allow: string[];
  harnesses: string[];
  tools: string[];
  toolsSet: boolean;
  readonly: { path: string; name?: string }[];
  board?: BoardSummary;
  hermesAutoStart?: boolean;
}

export interface EngineSummary {
  url?: string;
  api: string;
  keyEnv?: string;
  keyStatus: string;
  host?: string;
  defaultModel?: string;
}

export interface ConfigSummary {
  configFile: string;
  stateDir: string;
  engine: EngineSummary;
  models: Record<string, { name?: string; context?: number; maxTokens?: number; reasoning?: boolean }>;
  gateway: { log: boolean; maxModelRequests: number };
  boxes: BoxSummary[];
}

export interface BoxStatus {
  state: string;
  workspace?: string;
  networkMode?: string;
  configNetworkMode?: string;
  allow: string[];
  gatewayHealthy: boolean;
  imageTag?: string;
  imageCurrent?: boolean;
  ezbxVersion: string;
  problems?: string[];
  boardRoute?: { configured: boolean; state: string; endpoint?: string; keySource?: string };
}

export interface DetectedEngine {
  id: string;
  name: string;
  url: string;
  models: { id: string; contextWindow?: number }[];
}

export interface StarterProfile {
  id: string;
  name: string;
  description: string;
  harnesses: string[];
  tools: string[];
  network: string;
  allow?: string[];
}

export interface ToolCatalog {
  packs: { id: string; name: string; description: string; tools: string[] }[];
  tools: { id: string; name: string; description: string }[];
}

export interface NetStatus {
  networkMode: string;
  configNetworkMode?: string;
  allow: string[];
  proxy?: { allowed: number; blocked: number; failed: number; open: number };
  recentlyBlocked: { host: string; count: number; last: string }[];
  logAvailable: boolean;
}

export interface HermesStatus {
  discordToken: string;
  allowedUsers: string;
  discordImport: boolean;
  sqliteVersion: string;
  pid: number;
  pidAlive: boolean;
  hasLock: boolean;
  processRunning: boolean;
  state: string;
  detail?: string;
}

export interface DoctorCheck {
  group: string;
  name: string;
  status: 'pass' | 'warn' | 'fail' | 'skip';
  detail?: string;
  fix?: string;
}

export interface SnapshotItem {
  id: string;
  kind: string;
  created: string;
  note?: string;
  files: number;
  sizeBytes: number;
  skipped: number;
}

export interface PlanPreview {
  configFile: string;
  changed: boolean;
  applied: boolean;
  changes: string[];
  preview?: string;
}

export interface BridgeConfig {
  command: string;
  args?: string[];
  workDir?: string;
  portUrl?: string;
}

export interface BridgeStatus {
  configured: boolean;
  managed: boolean;
  listening: boolean;
  address?: string;
  pid?: number;
  lastError?: string;
  log?: string;
}

export interface HarnessUpdateRow {
  id: string;
  pinned: string;
  latest?: string;
  status: string;
  detail?: string;
}
