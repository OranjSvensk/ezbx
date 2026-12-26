// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

import { useCallback, useEffect, useMemo, useState } from 'react';
import wordmarkDark from './assets/wordmark-dark.svg';
import { getApp } from './api';
import type {
  BoxStatus,
  BoxSummary,
  BridgeStatus,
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

type Tab = 'overview' | 'create' | 'settings' | 'doctor' | 'snapshots';

const NETWORK_MODES = ['airgap', 'off', 'allow', 'on'] as const;
const KNOWN_HARNESSES = [
  { id: 'pi', label: 'Pi' },
  { id: 'opencode', label: 'OpenCode' },
  { id: 'omp', label: 'oh-my-pi' },
  { id: 'codex', label: 'Codex CLI' },
  { id: 'claude', label: 'Claude Code' },
  { id: 'hermes', label: 'Hermes Agent' },
  { id: 'openclaw', label: 'OpenClaw' },
];

export default function App() {
  const app = getApp();
  const [tab, setTab] = useState<Tab>('overview');
  const [version, setVersion] = useState<string>('');
  const [ezbxPath, setEzbxPath] = useState<string>('');
  const [config, setConfig] = useState<ConfigSummary | null>(null);
  const [selectedBox, setSelectedBox] = useState<string>('');
  const [status, setStatus] = useState<BoxStatus | null>(null);
  const [net, setNet] = useState<NetStatus | null>(null);
  const [hermes, setHermes] = useState<HermesStatus | null>(null);
  const [hermesLog, setHermesLog] = useState<string>('');
  const [bridge, setBridge] = useState<BridgeStatus | null>(null);
  const [bridgeCmd, setBridgeCmd] = useState<string>('');
  const [bridgeArgs, setBridgeArgs] = useState<string>('');
  const [bridgeDir, setBridgeDir] = useState<string>('');
  const [bridgeLogOpen, setBridgeLogOpen] = useState<boolean>(false);
  const [buildLog, setBuildLog] = useState<string[]>([]);
  const [updates, setUpdates] = useState<HarnessUpdateRow[]>([]);
  const [events, setEvents] = useState<string[]>([]);
  const [profiles, setProfiles] = useState<StarterProfile[]>([]);
  const [catalog, setCatalog] = useState<ToolCatalog | null>(null);
  const [detected, setDetected] = useState<DetectedEngine[]>([]);
  const [doctorChecks, setDoctorChecks] = useState<DoctorCheck[]>([]);
  const [snapshots, setSnapshots] = useState<SnapshotItem[]>([]);
  const [reviewDiff, setReviewDiff] = useState<string>('');
  const [snapNote, setSnapNote] = useState<string>('');
  const [hostInput, setHostInput] = useState<string>('');
  const [busy, setBusy] = useState<boolean>(false);
  const [notice, setNotice] = useState<{ kind: 'ok' | 'err'; text: string } | null>(null);

  // Settings editor state (independent Engine vs Box edits with diff preview).
  const [engURL, setEngURL] = useState('');
  const [engAPI, setEngAPI] = useState('auto');
  const [engKeyEnv, setEngKeyEnv] = useState('');
  const [engDefaultModel, setEngDefaultModel] = useState('');
  const [engPlan, setEngPlan] = useState<PlanPreview | null>(null);
  const [boxToolsDraft, setBoxToolsDraft] = useState<string[]>([]);
  const [boxMemoryDraft, setBoxMemoryDraft] = useState('');
  const [boxBoardURL, setBoxBoardURL] = useState('');
  const [boxBoardSource, setBoxBoardSource] = useState<'key_file' | 'key_env'>('key_file');
  const [boxBoardKeyRef, setBoxBoardKeyRef] = useState('');
  const [boxPlan, setBoxPlan] = useState<PlanPreview | null>(null);
  const [credStatus, setCredStatus] = useState<{ supported: boolean; stored: boolean; target: string } | null>(null);
  const [credSecret, setCredSecret] = useState('');

  // Wizard state.
  const [wizStep, setWizStep] = useState(0);
  const [wizName, setWizName] = useState('main');
  const [wizProfile, setWizProfile] = useState('offline');
  const [wizWorkspace, setWizWorkspace] = useState('');
  const [wizNetwork, setWizNetwork] = useState('off');
  const [wizAllow, setWizAllow] = useState('');
  const [wizHarnesses, setWizHarnesses] = useState<string[]>(['pi']);
  const [wizTools, setWizTools] = useState<string[]>(['pack:coding']);
  const [wizMemory, setWizMemory] = useState('4g');
  const [wizURL, setWizURL] = useState('');
  const [wizBoardURL, setWizBoardURL] = useState('');
  const [wizBoardSource, setWizBoardSource] = useState<'key_file' | 'key_env'>('key_file');
  const [wizBoardKeyRef, setWizBoardKeyRef] = useState('');

  const activeBox: BoxSummary | undefined = useMemo(
    () => config?.boxes.find((b) => b.name === selectedBox) ?? config?.boxes[0],
    [config, selectedBox],
  );

  const showError = useCallback((msg?: string) => {
    setNotice({ kind: 'err', text: msg || 'Operation failed.' });
  }, []);

  const refreshBox = useCallback(
    async (boxName: string, boxMeta?: BoxSummary) => {
      if (!app || !boxName) return;
      const [stRes, netRes] = await Promise.all([app.BoxStatus(boxName), app.NetStatus(boxName)]);
      if (stRes.ok && stRes.data) setStatus(stRes.data);
      if (netRes.ok && netRes.data) setNet(netRes.data);
      else setNet(null);
      if (boxMeta?.harnesses.includes('hermes') && stRes.data?.state === 'running') {
        const hRes = await app.HermesStatus(boxName);
        if (hRes.ok && hRes.data) setHermes(hRes.data);
      } else {
        setHermes(null);
      }
      const [brCfg, brSt, credRes] = await Promise.all([
        app.BridgeConfigGet(boxName),
        app.BridgeStatus(boxName, boxMeta?.board?.url ?? ''),
        app.BoardKeyCredStatus(boxName),
      ]);
      setBridge(brSt);
      setBridgeCmd(brCfg.command ?? '');
      setBridgeArgs((brCfg.args ?? []).join(' '));
      setBridgeDir(brCfg.workDir ?? '');
      if (credRes.ok && credRes.data) setCredStatus(credRes.data);
      else setCredStatus(null);
    },
    [app],
  );

  const refreshAll = useCallback(async () => {
    if (!app) return;
    const [verRes, cfgRes, profRes, toolRes, path] = await Promise.all([
      app.Version(),
      app.ConfigShow(),
      app.ListProfiles(),
      app.ListTools(),
      app.EzbxPath(),
    ]);
    setEzbxPath(path);
    if (verRes.ok && verRes.data) setVersion(verRes.data.version);
    if (profRes.ok && profRes.data) setProfiles(profRes.data);
    if (toolRes.ok && toolRes.data) setCatalog(toolRes.data);
    if (cfgRes.ok && cfgRes.data) {
      setConfig(cfgRes.data);
      setEngURL(cfgRes.data.engine.url ?? '');
      setEngAPI(cfgRes.data.engine.api ?? 'auto');
      setEngKeyEnv(cfgRes.data.engine.keyEnv ?? '');
      setEngDefaultModel(cfgRes.data.engine.defaultModel ?? '');
      const chosen =
        cfgRes.data.boxes.find((b) => b.name === selectedBox) ?? cfgRes.data.boxes[0];
      if (chosen) {
        setSelectedBox(chosen.name);
        setBoxToolsDraft(chosen.tools ?? []);
        setBoxMemoryDraft(chosen.memory ?? '');
        setBoxBoardURL(chosen.board?.url ?? '');
        setBoxBoardSource(chosen.board?.keySource === 'key_env' ? 'key_env' : 'key_file');
        setBoxBoardKeyRef(chosen.board?.keyFile || chosen.board?.keyEnv || '');
        await refreshBox(chosen.name, chosen);
      }
    } else if (cfgRes.code === 'config_invalid') {
      setConfig(null);
      setTab('create');
    }
  }, [app, refreshBox, selectedBox]);

  useEffect(() => {
    void refreshAll();
  }, [refreshAll]);

  useEffect(() => {
    if (!app || !activeBox) return;
    setEvents([]);
    void app.StartEventStream(activeBox.name);
    const offEvent = window.runtime?.EventsOn('ezbx:event', (line) => {
      setEvents((prev) => [line, ...prev].slice(0, 40));
    });
    const offBuild = window.runtime?.EventsOn('ezbx:build', (line) => {
      setBuildLog((prev) => [...prev.slice(-199), line]);
    });
    return () => {
      offEvent?.();
      offBuild?.();
      void app.StopEventStream();
    };
  }, [app, activeBox?.name]);

  const applyProfile = (id: string) => {
    setWizProfile(id);
    const p = profiles.find((x) => x.id === id);
    if (!p) return;
    setWizHarnesses(p.harnesses);
    setWizTools(p.tools);
    setWizNetwork(p.network);
    setWizAllow((p.allow ?? []).join(', '));
  };

  const withBusy = async (fn: () => Promise<void>) => {
    setBusy(true);
    setNotice(null);
    try {
      await fn();
    } finally {
      setBusy(false);
    }
  };

  const handleStartStop = (action: 'start' | 'stop') =>
    withBusy(async () => {
      if (!app || !activeBox) return;
      const res = action === 'start' ? await app.StartBox(activeBox.name) : await app.StopBox(activeBox.name);
      if (!res.ok) return showError(res.error);
      setNotice({ kind: 'ok', text: `Box "${activeBox.name}" ${action === 'start' ? 'started' : 'stopped'}.` });
      await refreshBox(activeBox.name, activeBox);
    });

  const handleNetMode = (mode: string) =>
    withBusy(async () => {
      if (!app || !activeBox) return;
      const res = await app.SetNetMode(activeBox.name, mode);
      if (!res.ok) return showError(res.error);
      setNotice({ kind: 'ok', text: `Network switched to "${mode}".` });
      await refreshBox(activeBox.name, activeBox);
    });

  const handleAllowRemove = (verb: 'allow' | 'remove', host: string) =>
    withBusy(async () => {
      if (!app || !activeBox || !host.trim()) return;
      const res = verb === 'allow' ? await app.AllowHost(activeBox.name, host.trim()) : await app.RemoveHost(activeBox.name, host.trim());
      if (!res.ok) return showError(res.error);
      setHostInput('');
      await refreshBox(activeBox.name, activeBox);
    });

  const handleHermes = (verb: 'start' | 'stop' | 'restart' | 'logs') =>
    withBusy(async () => {
      if (!app || !activeBox) return;
      if (verb === 'logs') {
        const res = await app.HermesLogs(activeBox.name, 80);
        if (!res.ok) return showError(res.error);
        setHermesLog(res.data?.log || '(no logs yet)');
        return;
      }
      const res =
        verb === 'start'
          ? await app.HermesStart(activeBox.name, true)
          : verb === 'stop'
            ? await app.HermesStop(activeBox.name)
            : await app.HermesRestart(activeBox.name, true);
      if (!res.ok) return showError(res.error);
      setNotice({ kind: 'ok', text: `Hermes gateway ${verb} complete.` });
      await refreshBox(activeBox.name, activeBox);
    });

  const handleToggleHermesAuto = (next: boolean) =>
    withBusy(async () => {
      if (!app || !activeBox) return;
      const res = await app.UpdateBox({ box: activeBox.name, hermesAutoStart: next });
      if (!res.ok) return showError(res.error);
      setNotice({ kind: 'ok', text: `Hermes auto-start ${next ? 'enabled' : 'disabled'}.` });
      await refreshAll();
    });

  const handleDoctor = () =>
    withBusy(async () => {
      if (!app || !activeBox) return;
      const res = await app.RunDoctor(activeBox.name);
      if (!res.data?.checks) return showError(res.error);
      setDoctorChecks(res.data.checks);
    });

  const handleBuild = () =>
    withBusy(async () => {
      if (!app || !activeBox) return;
      setBuildLog([`Building images for "${activeBox.name}"…`]);
      const res = await app.BuildBox(activeBox.name);
      if (!res.ok) return showError(res.error);
      setNotice({ kind: 'ok', text: `Images for "${activeBox.name}" are up to date.` });
      await refreshBox(activeBox.name, activeBox);
    });

  const handleBridgeAction = (action: 'save' | 'start' | 'stop' | 'restart') =>
    withBusy(async () => {
      if (!app || !activeBox) return;
      if (action === 'save') {
        const res = await app.BridgeConfigSet(activeBox.name, {
          command: bridgeCmd.trim(),
          args: bridgeArgs
            .split(/\s+/)
            .map((s) => s.trim())
            .filter(Boolean),
          workDir: bridgeDir.trim(),
          portUrl: activeBox.board?.url ?? '',
        });
        if (!res.ok) return showError(res.error);
        setNotice({ kind: 'ok', text: 'Saved host board bridge command.' });
      } else {
        const res =
          action === 'start'
            ? await app.BridgeStart(activeBox.name)
            : action === 'stop'
              ? await app.BridgeStop(activeBox.name)
              : await app.BridgeRestart(activeBox.name);
        if (!res.ok) return showError(res.error);
        setNotice({ kind: 'ok', text: res.output || `Bridge ${action} done.` });
      }
      setBridge(await app.BridgeStatus(activeBox.name, activeBox.board?.url ?? ''));
    });

  const handleCheckUpdates = () =>
    withBusy(async () => {
      if (!app) return;
      const res = await app.HarnessUpdates();
      if (!res.data) return showError(res.error);
      setUpdates(res.data);
    });

  const handleLoadSnapshots = () =>
    withBusy(async () => {
      if (!app || !activeBox) return;
      const res = await app.ListSnapshots(activeBox.name);
      if (!res.ok) return showError(res.error);
      setSnapshots(res.data?.snapshots ?? []);
    });

  const handleCreateBox = () =>
    withBusy(async () => {
      if (!app) return;
      const allow = wizAllow
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean);
      const res = await app.CreateBox({
        box: wizName.trim(),
        workspace: wizWorkspace.trim(),
        profile: wizProfile,
        network: wizNetwork,
        allow,
        harnesses: wizHarnesses,
        tools: wizTools,
        memory: wizMemory.trim(),
        url: config ? '' : wizURL.trim(),
        boardUrl: wizBoardURL.trim(),
        boardKeyFile: wizBoardURL.trim() && wizBoardSource === 'key_file' ? wizBoardKeyRef.trim() : '',
        boardKeyEnv: wizBoardURL.trim() && wizBoardSource === 'key_env' ? wizBoardKeyRef.trim() : '',
      });
      if (!res.ok) return showError(res.error);
      setNotice({ kind: 'ok', text: `Created sandbox "${wizName.trim()}". Run ezbx build --box ${wizName.trim()} once, then click Start.` });
      setSelectedBox(wizName.trim());
      setTab('overview');
      setWizStep(0);
      await refreshAll();
    });

  const handleEngineUpdate = (planOnly: boolean) =>
    withBusy(async () => {
      if (!app) return;
      const res = await app.SetEngine({
        url: engURL.trim(),
        api: engAPI,
        keyEnv: engKeyEnv.trim(),
        clearKeyEnv: engKeyEnv.trim() === '',
        defaultModel: engDefaultModel.trim(),
        clearDefaultModel: engDefaultModel.trim() === '',
        planOnly,
      });
      if (!res.ok) return showError(res.error);
      if (planOnly) setEngPlan(res.data ?? null);
      else {
        setEngPlan(null);
        setNotice({ kind: 'ok', text: 'Updated [engine] without changing your boxes or models.' });
        await refreshAll();
      }
    });

  const handleBoxUpdate = (planOnly: boolean) =>
    withBusy(async () => {
      if (!app || !activeBox) return;
      const res = await app.UpdateBox({
        box: activeBox.name,
        tools: boxToolsDraft,
        setTools: true,
        memory: boxMemoryDraft.trim(),
        boardUrl: boxBoardURL.trim(),
        boardKeyFile: boxBoardURL.trim() && boxBoardSource === 'key_file' ? boxBoardKeyRef.trim() : '',
        boardKeyEnv: boxBoardURL.trim() && boxBoardSource === 'key_env' ? boxBoardKeyRef.trim() : '',
        clearBoard: boxBoardURL.trim() === '' && Boolean(activeBox.board),
        planOnly,
      });
      if (!res.ok) return showError(res.error);
      if (planOnly) setBoxPlan(res.data ?? null);
      else {
        setBoxPlan(null);
        setNotice({ kind: 'ok', text: `Updated box "${activeBox.name}" without touching [engine] or [models].` });
        await refreshAll();
      }
    });

  const groupedDoctor = useMemo(() => {
    const groups = new Map<string, DoctorCheck[]>();
    for (const c of doctorChecks) {
      const list = groups.get(c.group) ?? [];
      list.push(c);
      groups.set(c.group, list);
    }
    return Array.from(groups.entries());
  }, [doctorChecks]);

  if (!app) {
    return (
      <div className="main">
        <h1>ezbx</h1>
        <p className="banner banner-err">Wails runtime bindings were not found. Launch this UI through `wails dev` or the built desktop app.</p>
      </div>
    );
  }

  return (
    <div className="layout">
      <aside className="sidebar">
        <div className="brand">
          <img src={wordmarkDark} alt="ezbx" />
        </div>
        <nav className="nav">
          <button className={tab === 'overview' ? 'active' : ''} onClick={() => setTab('overview')}>
            Overview
          </button>
          <button className={tab === 'create' ? 'active' : ''} onClick={() => setTab('create')}>
            + New Sandbox
          </button>
          <button className={tab === 'settings' ? 'active' : ''} onClick={() => setTab('settings')}>
            Network &amp; Settings
          </button>
          <button
            className={tab === 'doctor' ? 'active' : ''}
            onClick={() => {
              setTab('doctor');
              if (doctorChecks.length === 0) void handleDoctor();
            }}
          >
            Doctor
          </button>
          <button
            className={tab === 'snapshots' ? 'active' : ''}
            onClick={() => {
              setTab('snapshots');
              void handleLoadSnapshots();
            }}
          >
            Undo &amp; Snapshots
          </button>
        </nav>
        <div className="sidebar-footer">
          <div>ezbx {version ? `v${version}` : '—'}</div>
          <div className="mono" title={ezbxPath}>
            {ezbxPath ? ezbxPath.split(/[\\/]/).pop() : 'ezbx'}
          </div>
        </div>
      </aside>

      <main className="main">
        <div className="topbar">
          <h1>
            {tab === 'overview' && 'Sandbox Overview'}
            {tab === 'create' && 'New Sandbox'}
            {tab === 'settings' && 'Network & Settings'}
            {tab === 'doctor' && 'Doctor & Diagnostics'}
            {tab === 'snapshots' && 'Undo & Snapshots'}
          </h1>
          <div className="controls-row">
            {config && config.boxes.length > 0 && (
              <select
                value={activeBox?.name ?? ''}
                onChange={(e) => {
                  const name = e.target.value;
                  setSelectedBox(name);
                  const meta = config.boxes.find((b) => b.name === name);
                  if (meta) {
                    setBoxToolsDraft(meta.tools ?? []);
                    setBoxMemoryDraft(meta.memory ?? '');
                    setBoxBoardURL(meta.board?.url ?? '');
                    setBoxBoardSource(meta.board?.keySource === 'key_env' ? 'key_env' : 'key_file');
                    setBoxBoardKeyRef(meta.board?.keyFile || meta.board?.keyEnv || '');
                    void refreshBox(name, meta);
                  }
                }}
              >
                {config.boxes.map((b) => (
                  <option key={b.name} value={b.name}>
                    {b.name}
                  </option>
                ))}
              </select>
            )}
            <button className="btn" disabled={busy} onClick={() => void refreshAll()}>
              Refresh
            </button>
          </div>
        </div>

        {notice && (
          <div className={`banner ${notice.kind === 'err' ? 'banner-err' : 'banner-ok'}`}>
            {notice.text}
          </div>
        )}

        {tab === 'overview' && activeBox && (
          <>
            <div className="grid-cards">
              <section className="card">
                <div className="card-head">
                  <h2>Box: {activeBox.name}</h2>
                  <span className={`badge badge-${status?.state ?? 'stopped'}`}>{status?.state ?? 'loading'}</span>
                </div>
                <div className="kv">
                  <div>
                    Workspace: <strong className="mono">{activeBox.workspace}</strong>
                  </div>
                  <div>
                    Harnesses: <strong>{activeBox.harnesses.join(', ')}</strong>
                  </div>
                  <div>
                    Image:{' '}
                    <strong>
                      {status?.imageCurrent === false ? 'Update available' : status?.imageCurrent ? 'Current' : status?.imageTag ?? '—'}
                    </strong>
                  </div>
                </div>
                <div className="controls-row">
                  <button className="btn btn-primary" disabled={busy || status?.state === 'running'} onClick={() => void handleStartStop('start')}>
                    Start
                  </button>
                  <button className="btn" disabled={busy || status?.state === 'stopped'} onClick={() => void handleStartStop('stop')}>
                    Stop
                  </button>
                  <button className="btn" disabled={busy} onClick={() => void handleBuild()}>
                    Build Image
                  </button>
                </div>
              </section>

              <section className="card">
                <div className="card-head">
                  <h2>Model Engine</h2>
                  <span className={`badge badge-${config?.engine.keyStatus === 'none' ? 'skip' : config?.engine.keyStatus ?? 'skip'}`}>
                    key: {config?.engine.keyStatus ?? 'none'}
                  </span>
                </div>
                <div className="kv">
                  <div>
                    URL: <strong className="mono">{config?.engine.url || 'Not set (airgap only)'}</strong>
                  </div>
                  <div>
                    API: <strong>{config?.engine.api}</strong>
                  </div>
                  {config?.engine.defaultModel && (
                    <div>
                      Default: <strong>{config.engine.defaultModel}</strong>
                    </div>
                  )}
                </div>
                <div className="controls-row">
                  <button
                    className="btn"
                    disabled={busy}
                    onClick={() =>
                      void withBusy(async () => {
                        const res = await app.DetectEngines();
                        if (res.data?.engines) {
                          setDetected(res.data.engines);
                          setNotice({ kind: 'ok', text: `Detected ${res.data.engines.length} local model server(s).` });
                        } else showError(res.error);
                      })
                    }
                  >
                    Detect
                  </button>
                  <button className="btn" onClick={() => setTab('settings')}>
                    Edit Engine
                  </button>
                </div>
              </section>

              <section className="card">
                <div className="card-head">
                  <h2>Gateway &amp; Network</h2>
                  <span className={`badge badge-${status?.gatewayHealthy ? 'pass' : 'stopped'}`}>
                    {status?.gatewayHealthy ? 'healthy' : 'offline'}
                  </span>
                </div>
                <div className="pill-group">
                  {NETWORK_MODES.map((m) => (
                    <button
                      key={m}
                      className={`pill ${status?.networkMode === m ? 'active' : ''}`}
                      disabled={busy || status?.state !== 'running'}
                      onClick={() => void handleNetMode(m)}
                    >
                      {m}
                    </button>
                  ))}
                </div>
                <div className="kv">
                  <div>
                    Blocked hosts: <strong>{net?.recentlyBlocked.length ?? 0}</strong>
                  </div>
                </div>
              </section>

              <section className="card">
                <div className="card-head">
                  <h2>Board Bridge</h2>
                  <span className={`badge badge-${activeBox.board ? (bridge?.listening ? 'pass' : 'fail') : 'skip'}`}>
                    {activeBox.board ? (bridge?.listening ? 'listening' : 'stopped') : 'disabled'}
                  </span>
                </div>
                {activeBox.board ? (
                  <div className="kv">
                    <div>
                      URL: <strong className="mono">{activeBox.board.url}</strong>
                    </div>
                    <div>
                      Board key: <strong>{activeBox.board.keySource}</strong> ({activeBox.board.keyStatus})
                    </div>
                    {bridge?.address && (
                      <div>
                        Host port <strong className="mono">{bridge.address}</strong>:{' '}
                        <strong>{bridge.listening ? 'reachable' : 'not listening'}</strong>
                        {bridge.managed && bridge.pid ? ` (PID ${bridge.pid})` : ''}
                      </div>
                    )}
                    {bridge?.lastError && <div style={{ color: 'var(--fail)' }}>{bridge.lastError}</div>}
                  </div>
                ) : (
                  <div className="kv">Optional host MCP endpoint is not configured for this box.</div>
                )}
                <div className="controls-row">
                  {bridge?.configured && (
                    <>
                      <button className="btn btn-primary" disabled={busy || bridge.managed} onClick={() => void handleBridgeAction('start')}>
                        Start Bridge
                      </button>
                      <button className="btn" disabled={busy || !bridge.managed} onClick={() => void handleBridgeAction('restart')}>
                        Restart
                      </button>
                      <button className="btn" disabled={busy || !bridge.managed} onClick={() => void handleBridgeAction('stop')}>
                        Stop
                      </button>
                      <button className="btn" onClick={() => setBridgeLogOpen((v) => !v)}>
                        {bridgeLogOpen ? 'Hide Logs' : 'Logs'}
                      </button>
                    </>
                  )}
                  <button className="btn" onClick={() => setTab('doctor')}>
                    Check Bridge
                  </button>
                </div>
              </section>

              {activeBox.harnesses.includes('hermes') && (
                <section className="card">
                  <div className="card-head">
                    <h2>Hermes Discord</h2>
                    <span className={`badge badge-${hermes?.state ?? 'stopped'}`}>{hermes?.state ?? 'stopped'}</span>
                  </div>
                  <div className="kv">
                    <div>
                      DISCORD_BOT_TOKEN: <strong>{hermes?.discordToken ?? '—'}</strong>
                    </div>
                    <div>
                      discord.py: <strong>{hermes ? (hermes.discordImport ? 'ready' : 'missing') : 'box stopped'}</strong>
                    </div>
                    <label style={{ display: 'flex', gap: 6, alignItems: 'center', marginTop: 4 }}>
                      <input
                        type="checkbox"
                        checked={Boolean(activeBox.hermesAutoStart)}
                        onChange={(e) => void handleToggleHermesAuto(e.target.checked)}
                      />
                      Auto-start with box
                    </label>
                  </div>
                  <div className="controls-row">
                    <button className="btn btn-primary" disabled={busy || status?.state !== 'running'} onClick={() => void handleHermes('start')}>
                      Start
                    </button>
                    <button className="btn" disabled={busy || status?.state !== 'running'} onClick={() => void handleHermes('restart')}>
                      Restart
                    </button>
                    <button className="btn" disabled={busy || status?.state !== 'running'} onClick={() => void handleHermes('stop')}>
                      Stop
                    </button>
                    <button className="btn" disabled={busy || status?.state !== 'running'} onClick={() => void handleHermes('logs')}>
                      Logs
                    </button>
                  </div>
                </section>
              )}
            </div>

            {buildLog.length > 0 && (
              <section className="card" style={{ marginBottom: 16 }}>
                <div className="card-head">
                  <h3>Build Output</h3>
                  <button className="btn" onClick={() => setBuildLog([])}>
                    Close
                  </button>
                </div>
                <pre className="logbox">{buildLog.join('\n')}</pre>
              </section>
            )}

            {bridgeLogOpen && bridge && (
              <section className="card" style={{ marginBottom: 16 }}>
                <div className="card-head">
                  <h3>Board Bridge Log (redacted)</h3>
                  <button className="btn" onClick={() => setBridgeLogOpen(false)}>
                    Close
                  </button>
                </div>
                <pre className="logbox">{bridge.log || '(no bridge output yet)'}</pre>
              </section>
            )}

            {hermesLog && (
              <section className="card" style={{ marginBottom: 16 }}>
                <div className="card-head">
                  <h3>Hermes Gateway Log (redacted)</h3>
                  <button className="btn" onClick={() => setHermesLog('')}>
                    Close
                  </button>
                </div>
                <pre className="logbox">{hermesLog}</pre>
              </section>
            )}

            <section className="card">
              <div className="card-head">
                <h3>Live Activity</h3>
                <span className="badge badge-skip">{events.length} events</span>
              </div>
              <pre className="logbox">{events.length > 0 ? events.join('\n') : 'Waiting for box events...'}</pre>
            </section>
          </>
        )}

        {tab === 'create' && (
          <section className="card">
            <div className="wizard-steps">
              {['1. Model', '2. Profile', '3. Harnesses & Tools', '4. Folders & Board', '5. Review'].map((label, i) => (
                <button key={label} className={`pill ${wizStep === i ? 'active' : ''}`} onClick={() => setWizStep(i)}>
                  {label}
                </button>
              ))}
            </div>

            {wizStep === 0 && (
              <div className="form-grid">
                <div className="field">
                  <label>Sandbox name (lowercase letters, digits, dashes)</label>
                  <input value={wizName} onChange={(e) => setWizName(e.target.value)} placeholder="main" />
                </div>
                {!config && (
                  <div className="field">
                    <label>Local model server URL (leave blank for airgap)</label>
                    <div className="controls-row">
                      <input style={{ flex: 1 }} value={wizURL} onChange={(e) => setWizURL(e.target.value)} placeholder="http://127.0.0.1:1234" />
                      <button
                        className="btn"
                        disabled={busy}
                        onClick={() =>
                          void withBusy(async () => {
                            const res = await app.DetectEngines();
                            if (res.data?.engines) {
                              setDetected(res.data.engines);
                              if (res.data.engines[0]) setWizURL(res.data.engines[0].url);
                            }
                          })
                        }
                      >
                        Detect
                      </button>
                    </div>
                    {detected.map((d) => (
                      <button key={d.url} className="btn" style={{ alignSelf: 'flex-start' }} onClick={() => setWizURL(d.url)}>
                        Use {d.name} ({d.url})
                      </button>
                    ))}
                  </div>
                )}
                <div className="controls-row">
                  <button className="btn btn-primary" onClick={() => setWizStep(1)}>
                    Next: Profile
                  </button>
                </div>
              </div>
            )}

            {wizStep === 1 && (
              <div className="form-grid">
                <div className="profile-grid">
                  {profiles.map((p) => (
                    <button key={p.id} className={`profile-card ${wizProfile === p.id ? 'active' : ''}`} onClick={() => applyProfile(p.id)}>
                      <div style={{ fontWeight: 600, marginBottom: 4 }}>{p.name}</div>
                      <div className="kv">{p.description}</div>
                    </button>
                  ))}
                </div>
                <div className="controls-row">
                  <button className="btn" onClick={() => setWizStep(0)}>
                    Back
                  </button>
                  <button className="btn btn-primary" onClick={() => setWizStep(2)}>
                    Next: Harnesses
                  </button>
                </div>
              </div>
            )}

            {wizStep === 2 && (
              <div className="form-grid">
                <div className="field">
                  <label>Harnesses</label>
                  <div className="pill-group">
                    {KNOWN_HARNESSES.map((h) => {
                      const on = wizHarnesses.includes(h.id);
                      return (
                        <button
                          key={h.id}
                          className={`pill ${on ? 'active' : ''}`}
                          onClick={() => setWizHarnesses((prev) => (on ? prev.filter((x) => x !== h.id) : [...prev, h.id]))}
                        >
                          {h.label}
                        </button>
                      );
                    })}
                  </div>
                </div>
                <div className="field">
                  <label>Tool packs</label>
                  <div className="pill-group">
                    {(catalog?.packs ?? []).map((p) => {
                      const id = `pack:${p.id}`;
                      const on = wizTools.includes(id);
                      return (
                        <button
                          key={id}
                          className={`pill ${on ? 'active' : ''}`}
                          onClick={() => setWizTools((prev) => (on ? prev.filter((x) => x !== id) : [...prev, id]))}
                        >
                          {p.name} ({id})
                        </button>
                      );
                    })}
                  </div>
                </div>
                <div className="controls-row">
                  <button className="btn" onClick={() => setWizStep(1)}>
                    Back
                  </button>
                  <button className="btn btn-primary" onClick={() => setWizStep(3)}>
                    Next: Folders
                  </button>
                </div>
              </div>
            )}

            {wizStep === 3 && (
              <div className="form-grid">
                <div className="field">
                  <label>Workspace folder (the ONLY folder the agent can edit)</label>
                  <div className="controls-row">
                    <input style={{ flex: 1 }} value={wizWorkspace} onChange={(e) => setWizWorkspace(e.target.value)} placeholder="Choose a folder..." />
                    <button
                      className="btn"
                      onClick={() =>
                        void app.PickFolder('Select workspace folder').then((dir) => {
                          if (dir) setWizWorkspace(dir);
                        })
                      }
                    >
                      Browse…
                    </button>
                  </div>
                </div>
                <div className="field">
                  <label>Network mode &amp; memory</label>
                  <div className="controls-row">
                    <select value={wizNetwork} onChange={(e) => setWizNetwork(e.target.value)}>
                      {NETWORK_MODES.map((m) => (
                        <option key={m} value={m}>
                          {m}
                        </option>
                      ))}
                    </select>
                    <input value={wizMemory} onChange={(e) => setWizMemory(e.target.value)} placeholder="4g" style={{ width: 90 }} />
                    {wizNetwork === 'allow' && (
                      <input style={{ flex: 1 }} value={wizAllow} onChange={(e) => setWizAllow(e.target.value)} placeholder="registry.npmjs.org, pypi.org" />
                    )}
                  </div>
                </div>
                <div className="field">
                  <label>Optional MCP board route (host board key — separate from bot tokens in .env)</label>
                  <div className="controls-row">
                    <input style={{ flex: 1 }} value={wizBoardURL} onChange={(e) => setWizBoardURL(e.target.value)} placeholder="http://127.0.0.1:18087/mcp" />
                    <select value={wizBoardSource} onChange={(e) => setWizBoardSource(e.target.value as 'key_file' | 'key_env')}>
                      <option value="key_file">key_file (recommended)</option>
                      <option value="key_env">key_env</option>
                    </select>
                    <input style={{ flex: 1 }} value={wizBoardKeyRef} onChange={(e) => setWizBoardKeyRef(e.target.value)} placeholder={wizBoardSource === 'key_file' ? 'Path to board.key' : 'BOARD_WORKER_TOKEN'} />
                    {wizBoardSource === 'key_file' && (
                      <button
                        className="btn"
                        onClick={() =>
                          void app.PickFile('Select board key file').then((f) => {
                            if (f) setWizBoardKeyRef(f);
                          })
                        }
                      >
                        Pick File
                      </button>
                    )}
                  </div>
                </div>
                <div className="controls-row">
                  <button className="btn" onClick={() => setWizStep(2)}>
                    Back
                  </button>
                  <button className="btn btn-primary" onClick={() => setWizStep(4)}>
                    Review
                  </button>
                </div>
              </div>
            )}

            {wizStep === 4 && (
              <div className="form-grid">
                <div className="kv">
                  <div>
                    Name: <strong>{wizName}</strong>
                  </div>
                  <div>
                    Workspace: <strong className="mono">{wizWorkspace || '(required)'}</strong>
                  </div>
                  <div>
                    Profile: <strong>{wizProfile}</strong> | Network: <strong>{wizNetwork}</strong> | Memory: <strong>{wizMemory}</strong>
                  </div>
                  <div>
                    Harnesses: <strong>{wizHarnesses.join(', ')}</strong>
                  </div>
                  <div>
                    Tools: <strong>{wizTools.join(', ') || 'none'}</strong>
                  </div>
                </div>
                <div className="controls-row">
                  <button className="btn" onClick={() => setWizStep(3)}>
                    Back
                  </button>
                  <button className="btn btn-primary" disabled={busy || !wizName.trim() || !wizWorkspace.trim()} onClick={() => void handleCreateBox()}>
                    Create Sandbox
                  </button>
                </div>
              </div>
            )}
          </section>
        )}

        {tab === 'settings' && (
          <div className="form-grid">
            <section className="card">
              <div className="card-head">
                <h2>Network &amp; Approved Hosts</h2>
              </div>
              <div className="controls-row">
                <input style={{ flex: 1 }} value={hostInput} onChange={(e) => setHostInput(e.target.value)} placeholder="registry.npmjs.org" />
                <button className="btn btn-primary" disabled={busy || !activeBox} onClick={() => void handleAllowRemove('allow', hostInput)}>
                  Approve Host
                </button>
              </div>
              {(net?.allow ?? []).map((h) => (
                <div key={h} className="list-item">
                  <span className="mono">{h}</span>
                  <button className="btn btn-danger" onClick={() => void handleAllowRemove('remove', h)}>
                    Remove
                  </button>
                </div>
              ))}
              {(net?.recentlyBlocked ?? []).length > 0 && (
                <>
                  <h3 style={{ margin: '10px 0 0', fontSize: 13 }}>Recently blocked</h3>
                  {net?.recentlyBlocked.map((b) => (
                    <div key={b.host} className="list-item">
                      <span className="mono">
                        {b.host} ({b.count}x)
                      </span>
                      <button className="btn" onClick={() => void handleAllowRemove('allow', b.host)}>
                        Approve
                      </button>
                    </div>
                  ))}
                </>
              )}
            </section>

            <section className="card">
              <div className="card-head">
                <h2>Engine Settings (shared; never alters boxes)</h2>
              </div>
              <div className="form-grid">
                <input value={engURL} onChange={(e) => setEngURL(e.target.value)} placeholder="http://127.0.0.1:1234" />
                <div className="controls-row">
                  <select value={engAPI} onChange={(e) => setEngAPI(e.target.value)}>
                    <option value="auto">auto</option>
                    <option value="openai">openai</option>
                    <option value="lmstudio">lmstudio</option>
                    <option value="anthropic">anthropic</option>
                  </select>
                  <input value={engKeyEnv} onChange={(e) => setEngKeyEnv(e.target.value)} placeholder="key_env name (optional)" />
                  <input value={engDefaultModel} onChange={(e) => setEngDefaultModel(e.target.value)} placeholder="default_model (optional)" />
                </div>
                <div className="controls-row">
                  <button className="btn" disabled={busy} onClick={() => void handleEngineUpdate(true)}>
                    Preview Diff
                  </button>
                  <button className="btn btn-primary" disabled={busy} onClick={() => void handleEngineUpdate(false)}>
                    Save Engine
                  </button>
                </div>
                {engPlan && <pre className="logbox">{engPlan.changes.join('\n') || 'No changes.'}</pre>}
              </div>
            </section>

            {activeBox && (
              <section className="card">
                <div className="card-head">
                  <h2>Host Board Bridge Sidecar (optional, runs in background)</h2>
                </div>
                <div className="form-grid">
                  <div className="controls-row">
                    <input style={{ flex: 1 }} value={bridgeCmd} onChange={(e) => setBridgeCmd(e.target.value)} placeholder="Command (e.g. python3 or node)" />
                    <input style={{ flex: 2 }} value={bridgeArgs} onChange={(e) => setBridgeArgs(e.target.value)} placeholder="Args (e.g. bridge.py --port 18087)" />
                  </div>
                  <div className="controls-row">
                    <input style={{ flex: 1 }} value={bridgeDir} onChange={(e) => setBridgeDir(e.target.value)} placeholder="Working folder (optional)" />
                    <button
                      className="btn"
                      onClick={() =>
                        void app.PickFolder('Select bridge working folder').then((d) => {
                          if (d) setBridgeDir(d);
                        })
                      }
                    >
                      Browse…
                    </button>
                    <button className="btn btn-primary" disabled={busy || !bridgeCmd.trim()} onClick={() => void handleBridgeAction('save')}>
                      Save Bridge
                    </button>
                  </div>
                </div>
              </section>
            )}

            <section className="card">
              <div className="card-head">
                <h2>Harness Updates</h2>
                <button className="btn" disabled={busy} onClick={() => void handleCheckUpdates()}>
                  Check Registry
                </button>
              </div>
              {updates.length === 0 ? (
                <div className="kv">Compares bundled harness pins with upstream stable releases without touching running boxes.</div>
              ) : (
                updates.map((u) => (
                  <div key={u.id} className="list-item">
                    <div>
                      <strong className="mono">{u.id}</strong> — pinned {u.pinned} → {u.latest ?? 'unknown'}
                    </div>
                    <span className={`badge badge-${u.status === 'up_to_date' ? 'pass' : u.status === 'update_available' ? 'warn' : 'skip'}`}>
                      {u.status.replace(/_/g, ' ')}
                    </span>
                  </div>
                ))
              )}
            </section>

            {activeBox && (
              <section className="card">
                <div className="card-head">
                  <h2>Box Settings: {activeBox.name} (never alters engine/models)</h2>
                </div>
                <div className="form-grid">
                  <div className="pill-group">
                    {(catalog?.packs ?? []).map((p) => {
                      const id = `pack:${p.id}`;
                      const on = boxToolsDraft.includes(id);
                      return (
                        <button
                          key={id}
                          className={`pill ${on ? 'active' : ''}`}
                          onClick={() => setBoxToolsDraft((prev) => (on ? prev.filter((x) => x !== id) : [...prev, id]))}
                        >
                          {id}
                        </button>
                      );
                    })}
                  </div>
                  <div className="controls-row">
                    <input value={boxMemoryDraft} onChange={(e) => setBoxMemoryDraft(e.target.value)} placeholder="memory (e.g. 8g)" style={{ width: 120 }} />
                    <input style={{ flex: 1 }} value={boxBoardURL} onChange={(e) => setBoxBoardURL(e.target.value)} placeholder="Board MCP URL (optional)" />
                    <select value={boxBoardSource} onChange={(e) => setBoxBoardSource(e.target.value as 'key_file' | 'key_env')}>
                      <option value="key_file">key_file</option>
                      <option value="key_env">key_env</option>
                    </select>
                    <input style={{ flex: 1 }} value={boxBoardKeyRef} onChange={(e) => setBoxBoardKeyRef(e.target.value)} placeholder="board key file or env var" />
                  </div>
                  {credStatus?.supported && (
                    <div className="controls-row" style={{ alignItems: 'center', flexWrap: 'wrap' }}>
                      <span className={`badge badge-${credStatus.stored ? 'pass' : 'skip'}`}>
                        {credStatus.stored ? 'key stored' : 'no saved key'}
                      </span>
                      <span className="muted mono" style={{ fontSize: 12 }}>{credStatus.target}</span>
                      <input
                        type="password"
                        autoComplete="off"
                        style={{ flex: 1, minWidth: 180 }}
                        value={credSecret}
                        onChange={(e) => setCredSecret(e.target.value)}
                        placeholder="Board key for Windows Credential Manager"
                      />
                      <button
                        className="btn"
                        disabled={busy || !credSecret.trim()}
                        onClick={() =>
                          void withBusy(async () => {
                            const res = await app.BoardKeyCredSave(activeBox.name, credSecret);
                            if (!res.ok) return showError(res.error);
                            setCredSecret('');
                            const st = await app.BoardKeyCredStatus(activeBox.name);
                            if (st.ok && st.data) setCredStatus(st.data);
                            setNotice({ kind: 'ok', text: res.output || 'Saved board key to Windows Credential Manager.' });
                          })
                        }
                      >
                        Save Key
                      </button>
                      <button
                        className="btn"
                        disabled={busy || !credStatus.stored || boxBoardSource !== 'key_file' || !boxBoardKeyRef.trim()}
                        title="Writes the stored key to a private 0600 key_file path without exposing it to JS or logs"
                        onClick={() =>
                          void withBusy(async () => {
                            const res = await app.BoardKeyCredSyncFile(activeBox.name, boxBoardKeyRef.trim());
                            if (!res.ok) return showError(res.error);
                            setNotice({ kind: 'ok', text: res.output || 'Synced board key to private key file.' });
                          })
                        }
                      >
                        Sync to key_file
                      </button>
                      <button
                        className="btn"
                        disabled={busy || !credStatus.stored}
                        onClick={() =>
                          void withBusy(async () => {
                            const res = await app.BoardKeyCredDelete(activeBox.name);
                            if (!res.ok) return showError(res.error);
                            const st = await app.BoardKeyCredStatus(activeBox.name);
                            if (st.ok && st.data) setCredStatus(st.data);
                            setNotice({ kind: 'ok', text: res.output || 'Removed board key from Windows Credential Manager.' });
                          })
                        }
                      >
                        Delete Key
                      </button>
                    </div>
                  )}
                  <div className="controls-row">
                    <button className="btn" disabled={busy} onClick={() => void handleBoxUpdate(true)}>
                      Preview Diff
                    </button>
                    <button className="btn btn-primary" disabled={busy} onClick={() => void handleBoxUpdate(false)}>
                      Save Box
                    </button>
                  </div>
                  {boxPlan && <pre className="logbox">{boxPlan.changes.join('\n') || 'No changes.'}</pre>}
                </div>
              </section>
            )}
          </div>
        )}

        {tab === 'doctor' && (
          <div className="form-grid">
            <div className="controls-row">
              <button className="btn btn-primary" disabled={busy || !activeBox} onClick={() => void handleDoctor()}>
                {busy ? 'Running Doctor…' : 'Run Doctor'}
              </button>
            </div>
            {groupedDoctor.map(([group, checks]) => (
              <section key={group} className="card">
                <h2 style={{ margin: 0, fontSize: 15 }}>{group}</h2>
                {checks.map((c, idx) => (
                  <div key={`${c.name}-${idx}`} className="doctor-row">
                    <span className={`badge badge-${c.status}`}>{c.status}</span>
                    <div>
                      <div>
                        <strong>{c.name}</strong>
                        {c.detail ? `: ${c.detail}` : ''}
                      </div>
                      {c.fix && <div className="fix-note">{c.fix}</div>}
                      {c.name === 'line endings (CRLF)' && c.status === 'warn' && activeBox && (
                        <button
                          className="btn"
                          style={{ marginTop: 6 }}
                          disabled={busy}
                          onClick={() =>
                            void withBusy(async () => {
                              const res = await app.FixGitCRLF(activeBox.workspace);
                              if (!res.ok) return showError(res.error);
                              setNotice({ kind: 'ok', text: res.output || 'Set repo-local core.autocrlf = false.' });
                              await handleDoctor();
                            })
                          }
                        >
                          Set repo-local core.autocrlf = false
                        </button>
                      )}
                    </div>
                  </div>
                ))}
              </section>
            ))}
          </div>
        )}

        {tab === 'snapshots' && (
          <div className="form-grid">
            <section className="card">
              <div className="controls-row">
                <input style={{ flex: 1 }} value={snapNote} onChange={(e) => setSnapNote(e.target.value)} placeholder="Snapshot note (optional)" />
                <button
                  className="btn btn-primary"
                  disabled={busy || !activeBox}
                  onClick={() =>
                    void withBusy(async () => {
                      if (!activeBox) return;
                      const res = await app.TakeSnapshot(activeBox.name, snapNote.trim());
                      if (!res.ok) return showError(res.error);
                      setSnapNote('');
                      await handleLoadSnapshots();
                    })
                  }
                >
                  Take Snapshot
                </button>
              </div>
            </section>
            <section className="card">
              {snapshots.length === 0 ? (
                <div className="kv">No snapshots yet.</div>
              ) : (
                snapshots.map((s) => (
                  <div key={s.id} className="list-item">
                    <div>
                      <strong className="mono">{s.id}</strong> ({s.kind}) — {s.files} files{s.note ? ` — ${s.note}` : ''}
                    </div>
                    <div className="controls-row">
                      <button
                        className="btn"
                        disabled={busy || !activeBox}
                        onClick={() =>
                          void withBusy(async () => {
                            if (!activeBox) return;
                            const res = await app.ReviewSnapshot(activeBox.name, s.id, true);
                            if (!res.ok) return showError(res.error);
                            const text = (res.data?.diffs ?? [])
                              .map((d) => d.diff || `${d.path}: ${d.note || ''}`)
                              .join('\n\n');
                            setReviewDiff(text || 'No file changes since this snapshot.');
                          })
                        }
                      >
                        Review Diff
                      </button>
                      <button
                        className="btn btn-danger"
                        disabled={busy || !activeBox}
                        onClick={() =>
                          void withBusy(async () => {
                            if (!activeBox) return;
                            const res = await app.RewindSnapshot(activeBox.name, s.id);
                            if (!res.ok) return showError(res.error);
                            setNotice({ kind: 'ok', text: `Rewound workspace to ${s.id}.` });
                            await handleLoadSnapshots();
                          })
                        }
                      >
                        Rewind
                      </button>
                    </div>
                  </div>
                ))
              )}
            </section>
            {reviewDiff && (
              <section className="card">
                <div className="card-head">
                  <h3>Diff Preview</h3>
                  <button className="btn" onClick={() => setReviewDiff('')}>
                    Close
                  </button>
                </div>
                <pre className="logbox">{reviewDiff}</pre>
              </section>
            )}
          </div>
        )}
      </main>
    </div>
  );
}
