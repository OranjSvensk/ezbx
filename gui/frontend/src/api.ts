// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

import type {
  BoxStatus,
  BridgeConfig,
  BridgeStatus,
  CLIResult,
  ConfigSummary,
  DetectedEngine,
  DoctorCheck,
  HarnessUpdateRow,
  HermesStatus,
  NetStatus,
  PlanPreview,
  SnapshotItem,
  StarterProfile,
  ToolCatalog,
} from './types';

interface WailsApp {
  EzbxPath(): Promise<string>;
  Version(): Promise<CLIResult<{ version: string; contractVersion: number; features: string[]; platform: string }>>;
  ConfigShow(): Promise<CLIResult<ConfigSummary>>;
  BoxStatus(boxName: string): Promise<CLIResult<BoxStatus>>;
  StartBox(boxName: string): Promise<CLIResult<BoxStatus>>;
  StopBox(boxName: string): Promise<CLIResult<BoxStatus>>;
  DestroyBox(boxName: string, removeConfig: boolean): Promise<CLIResult<{ removed: string[]; kept: string[] }>>;
  CreateBox(req: Record<string, unknown>): Promise<CLIResult>;
  UpdateBox(req: Record<string, unknown>): Promise<CLIResult<PlanPreview>>;
  SetEngine(req: Record<string, unknown>): Promise<CLIResult<PlanPreview>>;
  DetectEngines(): Promise<CLIResult<{ engines: DetectedEngine[] }>>;
  ListProfiles(): Promise<CLIResult<StarterProfile[]>>;
  ListTools(): Promise<CLIResult<ToolCatalog>>;
  NetStatus(boxName: string): Promise<CLIResult<NetStatus>>;
  SetNetMode(boxName: string, mode: string): Promise<CLIResult>;
  AllowHost(boxName: string, host: string): Promise<CLIResult>;
  RemoveHost(boxName: string, host: string): Promise<CLIResult>;
  RunDoctor(boxName: string): Promise<CLIResult<{ checks: DoctorCheck[] }>>;
  HermesStatus(boxName: string): Promise<CLIResult<HermesStatus>>;
  HermesStart(boxName: string, clearStale: boolean): Promise<CLIResult<HermesStatus>>;
  HermesStop(boxName: string): Promise<CLIResult<HermesStatus>>;
  HermesRestart(boxName: string, clearStale: boolean): Promise<CLIResult<HermesStatus>>;
  HermesLogs(boxName: string, lines: number): Promise<CLIResult<{ lines: number; log: string }>>;
  ListSnapshots(boxName: string): Promise<CLIResult<{ workspace: string; keep: number; storeBytes: number; snapshots: SnapshotItem[] }>>;
  TakeSnapshot(boxName: string, note: string): Promise<CLIResult>;
  ReviewSnapshot(boxName: string, id: string, diff: boolean): Promise<CLIResult<{ snapshotId: string; changed: string[]; deleted: string[]; added: string[]; diffs?: { path: string; diff?: string; note?: string; binary?: boolean }[] }>>;
  RewindSnapshot(boxName: string, id: string): Promise<CLIResult>;
  HarnessUpdates(): Promise<CLIResult<HarnessUpdateRow[]>>;
  BuildBox(boxName: string): Promise<CLIResult>;
  BridgeConfigGet(boxName: string): Promise<BridgeConfig>;
  BridgeConfigSet(boxName: string, cfg: BridgeConfig): Promise<CLIResult>;
  BridgeStatus(boxName: string, fallbackURL: string): Promise<BridgeStatus>;
  BridgeStart(boxName: string): Promise<CLIResult>;
  BridgeStop(boxName: string): Promise<CLIResult>;
  BridgeRestart(boxName: string): Promise<CLIResult>;
  FixGitCRLF(repoDir: string): Promise<CLIResult>;
  BoardKeyCredStatus(boxName: string): Promise<CLIResult<{ supported: boolean; stored: boolean; target: string }>>;
  BoardKeyCredSave(boxName: string, secret: string): Promise<CLIResult<{ stored: boolean; target: string }>>;
  BoardKeyCredDelete(boxName: string): Promise<CLIResult<{ stored: boolean; target: string }>>;
  BoardKeyCredSyncFile(boxName: string, destPath: string): Promise<CLIResult<{ path: string }>>;
  PickFolder(title: string): Promise<string>;
  PickFile(title: string): Promise<string>;
  StartEventStream(boxName: string): Promise<void>;
  StopEventStream(): Promise<void>;
}

declare global {
  interface Window {
    go?: { main?: { App?: WailsApp } };
    runtime?: { EventsOn(event: string, cb: (data: string) => void): () => void };
  }
}

export function getApp(): WailsApp | undefined {
  return window.go?.main?.App;
}
