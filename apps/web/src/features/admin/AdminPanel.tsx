import { useCallback, useEffect, useMemo, useState } from "react";
import { messageFor, post, request } from "../../api/http";
import {ModulesPanel} from "../../../../desktop/frontend/src/features/admin/ModulesPanel";
import type {ModuleRequest, ModulesView} from "../../../../desktop/frontend/src/features/admin/moduleTypes";
import type { Channel, Snapshot } from "../../api/types";
import { Icon } from "../../components/Icon";
import { Select } from "../../components/Select";
import { useLocale } from "../../i18n/Locale";
import { AccountFileRights, FileAdmin } from "./FileAdmin";

// The desktop administration window (apps/desktop/frontend/src/features/admin/AdminPanel.tsx)
// over the gateway's /api/admin. The server checks every rule again; these
// mirror it only to disable controls it would refuse.

type Section = "serverPassword" | "accounts" | "channels" | "audit" | "files" | "modules";
interface Account { id: string; name: string; fingerprint: string; joinLevel: number; permissions: number; owner: boolean; online: boolean; banned: boolean; reason: string }
interface AuditEvent { id: string; at: number; actor: string; action: string; targetUserId: string; detail: string }
interface Page { next: string; accounts?: Account[]; audit?: AuditEvent[] }
type Viewer = Pick<Snapshot, "userId" | "isOwner" | "joinLevel" | "canKick" | "canBan" | "canDrag">;

const administer = (payload: Record<string, unknown>) => post<Page>("/api/admin", payload);
const permissions = [
  { id: "kick", bit: 1 }, { id: "ban", bit: 2 }, { id: "drag", bit: 4 }, { id: "admin", bit: 8 },
] as const;
const maxLevel = 65535;
const channelEditingServerVersion = "0.3.7";

function parseLevel(value: string): number | null {
  if (!/^\d{1,5}$/.test(value.trim())) return null;
  const level = Number(value);
  return level <= maxLevel ? level : null;
}
const isAdmin = (account: Account) => (account.permissions & 8) !== 0;
const canEditAccount = (viewer: Viewer, account: Account) =>
  !account.owner && account.id !== viewer.userId && (viewer.isOwner || (!isAdmin(account) && account.joinLevel <= viewer.joinLevel));
const canEditPermissions = (viewer: Viewer, account: Account) =>
  (viewer.isOwner && account.owner && account.id === viewer.userId) || canEditAccount(viewer, account);
function canTogglePermission(viewer: Viewer, account: Account, id: typeof permissions[number]["id"]) {
  if (!canEditPermissions(viewer, account)) return false;
  if (viewer.isOwner) return true;
  return { kick: viewer.canKick, ban: viewer.canBan, drag: viewer.canDrag, admin: false }[id];
}
const levelAllowed = (viewer: Viewer, level: number | null) => level !== null && (viewer.isOwner || level <= viewer.joinLevel);
function versionAtLeast(version: string, minimum: string) {
  const parse = (value: string) => value.trim().replace(/^v/, "").split(/[.+-]/).slice(0, 3).map((part) => Number.parseInt(part, 10));
  const have = parse(version), want = parse(minimum);
  if (have.length < 3 || have.some((part) => !Number.isFinite(part))) return false;
  for (let i = 0; i < 3; i++) if (have[i] !== want[i]) return have[i] > want[i];
  return true;
}

function useStatus() {
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const run = useCallback(async (operation: () => Promise<unknown>) => {
    setBusy(true);
    setError("");
    try { await operation(); return true; }
    catch (reason) { setError(messageFor(reason)); return false; }
    finally { setBusy(false); }
  }, []);
  return { error, busy, run };
}

export function AdminPanel({ view }: { view: Snapshot }) {
  const { m } = useLocale();
  const [section, setSection] = useState<Section>("accounts");
  const moduleCall = useCallback((input?: ModuleRequest) => request<ModulesView>("/api/admin/modules", {
    method: input ? "POST" : "GET",
    headers: {"Content-Type": "application/json", "X-Sonoryx-Voice-Session": view.sessionId},
    body: input ? JSON.stringify(input) : undefined,
  }), [view.sessionId]);
  const title = section === "files" ? m.files.admin : m.admin[section];
  const nav = (id: Section, icon: "lock" | "users" | "channels" | "shield" | "file", label: string) =>
    <button type="button" aria-current={section === id ? "page" : undefined} onClick={() => setSection(id)}><Icon name={icon} />{label}</button>;
  return <section className="settings-page settings-shell admin-page">
    <div className="settings-layout">
      <nav className="settings-nav" aria-label={m.admin.sections}>
        <h2>{m.admin.title}</h2>
        {view.isOwner && nav("modules", "channels", m.admin.modules)}
        {view.isOwner && nav("serverPassword", "lock", m.admin.serverPassword)}
        {nav("accounts", "users", m.admin.accounts)}
        {nav("channels", "channels", m.admin.channels)}
        {nav("audit", "shield", m.admin.audit)}
        {nav("files", "file", m.files.admin)}
      </nav>
      <div className="settings-panel">
        <div className="settings-heading"><h2>{title}</h2><p>{view.serverName || m.connection.server}</p></div>
        <div className="settings-content">
          {section === "modules" && view.isOwner && <ModulesPanel key={view.sessionId} call={moduleCall}/>}
          {section === "serverPassword" && view.isOwner && <ServerPasswordSection />}
          {section === "accounts" && <AccountsSection view={view} />}
          {section === "channels" && <ChannelsSection view={view} />}
          {section === "audit" && <AuditSection />}
          {section === "files" && <FileAdmin />}
        </div>
      </div>
    </div>
  </section>;
}

function ServerPasswordSection() {
  const { m, w } = useLocale();
  const { error, busy, run } = useStatus();
  const [enabled, setEnabled] = useState<boolean | null>(null);
  const [password, setPassword] = useState("");
  const [confirmation, setConfirmation] = useState("");
  const [saved, setSaved] = useState(false);
  const load = useCallback(() => run(async () => setEnabled((await administer({ operation: "server-password" })).next === "1")), [run]);
  useEffect(() => { void load(); }, [load]);
  const tooLong = new TextEncoder().encode(password).length > 256;
  const mismatch = !!confirmation && password !== confirmation;
  const save = (value: string) => void run(async () => {
    await administer({ operation: "set-server-password", password: value });
    setPassword(""); setConfirmation(""); setSaved(true);
    setEnabled(value !== "");
  });
  return <form className="settings-card admin-detail-card admin-channel-form" onSubmit={(event) => {
    event.preventDefault();
    if (!busy && enabled !== null && password && password === confirmation && !tooLong) save(password);
  }}>
    <h3>{m.admin.serverPassword}</h3>
    <p className="device-hint">{m.admin.passwordHint}</p>
    {enabled !== null && <p className="device-hint">{enabled ? m.admin.passwordEnabled : m.admin.passwordDisabled}</p>}
    <label htmlFor="admin-server-password"><span className="setting-label">{m.admin.newPassword}</span>
      <input id="admin-server-password" type="password" autoComplete="new-password" value={password} disabled={busy} onChange={(event) => { setPassword(event.target.value); setSaved(false); }} /></label>
    <label htmlFor="admin-server-password-confirm"><span className="setting-label">{m.admin.confirmPassword}</span>
      <input id="admin-server-password-confirm" type="password" autoComplete="new-password" value={confirmation} disabled={busy} onChange={(event) => { setConfirmation(event.target.value); setSaved(false); }} /></label>
    {tooLong && <p className="form-error" role="alert">{m.errors["server-password-invalid"]}</p>}
    {mismatch && <p className="form-error" role="alert">{m.admin.passwordMismatch}</p>}
    {error && <p className="form-error" role="alert">{error}</p>}
    {saved && <p className="device-hint" role="status">{m.admin.passwordSaved}</p>}
    <div className="admin-list-actions">
      <button type="submit" className="primary-button" disabled={busy || enabled === null || !password || password !== confirmation || tooLong}>{m.admin.save}</button>
      {enabled && <button type="button" className="secondary-button danger-button" disabled={busy} onClick={() => { if (window.confirm(w.admin.removePasswordConfirm)) save(""); }}>{m.admin.removePassword}</button>}
    </div>
  </form>;
}

function AccountsSection({ view }: { view: Snapshot }) {
  const { m } = useLocale();
  const { error, busy, run } = useStatus();
  const [accounts, setAccounts] = useState<Account[]>([]);
  const [next, setNext] = useState("0");
  const [loaded, setLoaded] = useState(false);
  const [query, setQuery] = useState("");
  const [selectedID, setSelectedID] = useState("");
  const load = useCallback((cursor: string) => run(async () => {
    const page = await administer({ operation: "accounts", cursor });
    const items = page.accounts ?? [];
    setAccounts((current) => cursor === "0" ? items : [...current, ...items.filter((item) => !current.some((known) => known.id === item.id))]);
    setNext(page.next);
    setLoaded(true);
  }), [run]);
  useEffect(() => { void load("0"); }, [load]);
  const needle = query.trim().toLocaleLowerCase();
  const visible = accounts.filter((account) => !needle || account.name.toLocaleLowerCase().includes(needle) || account.id.includes(needle) || account.fingerprint.includes(needle));
  const selected = accounts.find((account) => account.id === selectedID);
  return <div className="admin-accounts">
    <section className="settings-card admin-list-card">
      <h3>{m.admin.accounts}</h3>
      <input type="search" className="admin-search" value={query} placeholder={m.admin.search} aria-label={m.admin.search} onChange={(event) => setQuery(event.target.value)} />
      {error && <div className="device-error" role="alert">{error}</div>}
      <ul className="admin-list" aria-busy={busy}>
        {visible.map((account) => <li key={account.id}>
          <button type="button" className="admin-account-row" aria-pressed={account.id === selectedID} onClick={() => setSelectedID(account.id)}>
            <span className={`admin-presence ${account.online ? "online" : ""}`} aria-hidden="true" />
            <span className="admin-account-main">
              <span className="admin-account-title"><span className="admin-account-name" title={account.name}>{account.name}</span><span className="admin-account-id">#{account.id}</span></span>
              <Badges account={account} />
            </span>
          </button>
        </li>)}
      </ul>
      {loaded && visible.length === 0 && <p className="device-hint">{m.admin.empty}</p>}
      <div className="admin-list-actions">
        {next !== "0" && <button type="button" className="secondary-button" disabled={busy} onClick={() => void load(next)}>{busy ? m.admin.loading : m.admin.loadMore}</button>}
        <button type="button" className="text-button" disabled={busy} onClick={() => void load("0")}>{m.admin.reload}</button>
      </div>
    </section>
    {selected ? <AccountDetail key={selected.id} view={view} account={selected}
      onChange={(account) => setAccounts((current) => current.map((item) => item.id === account.id ? account : item))}
      onRemove={(id) => { setAccounts((current) => current.filter((item) => item.id !== id)); setSelectedID(""); }} />
      : <section className="settings-card admin-detail-card"><p className="device-hint">{m.admin.selectAccount}</p></section>}
  </div>;
}

function Badges({ account }: { account: Account }) {
  const { m } = useLocale();
  return <span className="admin-badges">
    {account.owner && <span className="admin-badge accent">{m.admin.owner}</span>}
    {isAdmin(account) && !account.owner && <span className="admin-badge">{m.admin.admin}</span>}
    {account.banned && <span className="admin-badge danger">{m.admin.banned}</span>}
    {account.online && <span className="admin-badge">{m.admin.online}</span>}
  </span>;
}

function AccountDetail({ view, account, onChange, onRemove }: { view: Snapshot; account: Account; onChange: (account: Account) => void; onRemove: (id: string) => void }) {
  const { m } = useLocale();
  const { error, busy, run } = useStatus();
  const [level, setLevel] = useState(String(account.joinLevel));
  const [reason, setReason] = useState("");
  useEffect(() => setLevel(String(account.joinLevel)), [account.joinLevel]);
  const editable = canEditAccount(view, account);
  const parsedLevel = parseLevel(level);
  const banAllowed = editable && (view.isOwner || view.canBan);
  const update = (payload: Record<string, unknown>) => run(async () => {
    const page = await administer({ id: account.id, ...payload });
    const patched = page.accounts?.[0];
    if (patched) onChange(patched);
  });
  const reasonTooLong = new TextEncoder().encode(reason).length > 256;
  const labels = { kick: [m.admin.permKick, m.admin.permKickHint], ban: [m.admin.permBan, m.admin.permBanHint], drag: [m.admin.permDrag, m.admin.permDragHint], admin: [m.admin.permAdmin, m.admin.permAdminHint] } as const;
  return <section className="settings-card admin-detail-card" aria-busy={busy}>
    <h3>{account.name} <span className="admin-account-id">#{account.id}</span></h3>
    <p className="device-hint admin-fingerprint">{m.admin.fingerprint}: <code>{account.fingerprint}</code></p>
    <Badges account={account} />
    {!editable && <p className="device-hint">{canEditPermissions(view, account) ? m.admin.ownerPermissionsHint : m.admin.protected}</p>}
    {error && <div className="device-error" role="alert">{error}</div>}
    {permissions.map((permission) => <div key={permission.id} className="setting-toggle">
      <div><strong>{labels[permission.id][0]}</strong><p>{labels[permission.id][1]}</p></div>
      <label className="switch"><input type="checkbox" aria-label={labels[permission.id][0]} checked={(account.permissions & permission.bit) !== 0}
        disabled={busy || !canTogglePermission(view, account, permission.id)}
        onChange={(event) => void update({ operation: "permission", permission: permission.bit, enabled: event.target.checked })} /><span /></label>
    </div>)}
    <form className="admin-inline-form" onSubmit={(event) => {
      event.preventDefault();
      if (parsedLevel !== null && levelAllowed(view, parsedLevel)) void update({ operation: "join-level", level: parsedLevel });
    }}>
      <label><span className="setting-label">{m.admin.joinLevel}</span>
        <input inputMode="numeric" value={level} disabled={busy || !editable} onChange={(event) => setLevel(event.target.value)} /></label>
      <button type="submit" className="secondary-button" disabled={busy || !editable || !levelAllowed(view, parsedLevel) || parsedLevel === account.joinLevel}>{m.admin.save}</button>
      <p className="device-hint">{view.isOwner ? m.admin.joinLevelHint : m.admin.joinLevelLimit(view.joinLevel)}</p>
    </form>
    {editable && <AccountFileRights id={account.id} disabled={busy} />}
    <div className="admin-inline-form admin-ban">
      {account.banned ? <>
        <p className="device-hint">{m.admin.bannedReason(account.reason)}</p>
        <button type="button" className="secondary-button" disabled={busy || !banAllowed} onClick={() => void update({ operation: "ban", enabled: false, reason: "" })}>{m.admin.unban}</button>
      </> : <>
        <label><span className="setting-label">{m.admin.banReason}</span>
          <input value={reason} maxLength={256} disabled={busy || !banAllowed} onChange={(event) => setReason(event.target.value)} /></label>
        <button type="button" className="secondary-button danger-button" disabled={busy || !banAllowed || reasonTooLong} onClick={() => {
          if (window.confirm(m.admin.banConfirm(account.name))) void update({ operation: "ban", enabled: true, reason: reason.trim() });
        }}>{m.admin.ban}</button>
      </>}
    </div>
    {versionAtLeast(view.serverVersion, channelEditingServerVersion) && <div className="admin-inline-form admin-ban">
      <p className="device-hint">{account.banned ? m.admin.deleteAccountBanned : m.admin.deleteAccountHint}</p>
      <button type="button" className="secondary-button danger-button" disabled={busy || !banAllowed || account.banned} onClick={() => {
        if (window.confirm(m.admin.deleteAccountConfirm(account.name))) void run(async () => { await administer({ operation: "delete-account", id: account.id }); onRemove(account.id); });
      }}>{m.admin.deleteAccount}</button>
    </div>}
  </section>;
}

type ChannelForm = { parentId: string; name: string; topic: string; description: string; position: number; maxUsers: number; minJoinLevel: number; bitrate: number; application: "voip" | "audio" };
const settingsOf = (channel: Channel): ChannelForm => ({
  parentId: channel.parentId, name: channel.name, topic: channel.topic, description: channel.description, position: channel.position,
  maxUsers: channel.maxUsers, minJoinLevel: channel.minJoinLevel, bitrate: channel.bitrate, application: channel.application,
});

function channelTree(channels: Channel[]) {
  const children = new Map<string, Channel[]>();
  for (const channel of channels) children.set(channel.parentId, [...(children.get(channel.parentId) ?? []), channel]);
  const result: { channel: Channel; depth: number }[] = [];
  const visit = (parent: string, depth: number) => {
    for (const channel of [...(children.get(parent) ?? [])].sort((a, b) => a.position - b.position || a.name.localeCompare(b.name))) {
      if (result.some((item) => item.channel.id === channel.id)) continue;
      result.push({ channel, depth });
      visit(channel.id, depth + 1);
    }
  };
  visit("0", 0);
  return result;
}

function ChannelsSection({ view }: { view: Snapshot }) {
  const { m } = useLocale();
  const { error, busy, run } = useStatus();
  const [selectedID, setSelectedID] = useState("");
  const [creatingUnder, setCreatingUnder] = useState<string | null>(null);
  const tree = useMemo(() => channelTree(view.channels), [view.channels]);
  const selected = view.channels.find((channel) => channel.id === selectedID);
  const editable = (channel: Channel) => view.isOwner || channel.minJoinLevel <= view.joinLevel;
  const move = (channel: Channel, direction: -1 | 1) => {
    const siblings = view.channels.filter((item) => item.parentId === channel.parentId).sort((a, b) => a.position - b.position || a.name.localeCompare(b.name));
    const index = siblings.findIndex((item) => item.id === channel.id);
    const target = index + direction;
    if (target < 0 || target >= siblings.length) return;
    [siblings[index], siblings[target]] = [siblings[target], siblings[index]];
    void run(async () => {
      for (const [position, item] of siblings.entries()) {
        if (item.position !== position) await administer({ operation: "update-channel", id: item.id, channel: { ...settingsOf(item), position } });
      }
    });
  };
  if (!versionAtLeast(view.serverVersion, channelEditingServerVersion)) {
    return <section className="settings-card">
      <h3>{m.admin.channels}</h3>
      <p className="device-hint">{m.admin.channelsHint}</p>
      <p className="device-hint">{m.admin.channelEditingNeedsServer(channelEditingServerVersion)}</p>
      {tree.map(({ channel }) => <ChannelLevelRow key={channel.id} view={view} channel={channel} />)}
    </section>;
  }
  return <div className="admin-accounts">
    <section className="settings-card admin-list-card">
      <h3>{m.admin.channels}</h3>
      <div className="admin-list-actions admin-list-actions-top">
        <button type="button" className="secondary-button" onClick={() => { setCreatingUnder(selected?.id ?? "0"); setSelectedID(""); }}>{m.admin.createChannel}</button>
      </div>
      {error && <div className="device-error" role="alert">{error}</div>}
      <ul className="admin-list admin-channel-tree" aria-busy={busy}>
        {tree.map(({ channel, depth }) => <li key={channel.id} style={{ paddingLeft: depth * 14 }}>
          <div className="admin-channel-node">
            <button type="button" className="admin-account-row" aria-pressed={channel.id === selectedID} onClick={() => { setSelectedID(channel.id); setCreatingUnder(null); }}>
              <span className="admin-account-main"><span className="admin-account-title">
                <span className="admin-account-name" title={channel.name}>{channel.name}</span>
                {channel.minJoinLevel > 0 && <span className="admin-badge">{m.admin.levelBadge(channel.minJoinLevel)}</span>}
                {channel.id === view.defaultChannelId && <span className="admin-badge accent">{m.admin.defaultChannel}</span>}
              </span></span>
            </button>
            <span className="admin-channel-order">
              <button type="button" className="text-button" title={m.admin.moveUp} aria-label={m.admin.moveUpNamed(channel.name)} disabled={busy || !editable(channel)} onClick={() => move(channel, -1)}>↑</button>
              <button type="button" className="text-button" title={m.admin.moveDown} aria-label={m.admin.moveDownNamed(channel.name)} disabled={busy || !editable(channel)} onClick={() => move(channel, 1)}>↓</button>
            </span>
          </div>
        </li>)}
      </ul>
    </section>
    {selected || creatingUnder !== null
      ? <ChannelEditor key={selected?.id ?? `new-${creatingUnder}`} view={view} channel={selected} parentId={creatingUnder ?? "0"}
        onDone={(id) => { setCreatingUnder(null); setSelectedID(id ?? ""); }} />
      : <section className="settings-card admin-detail-card"><p className="device-hint">{m.admin.selectChannel}</p></section>}
  </div>;
}

function ChannelEditor({ view, channel, parentId, onDone }: { view: Snapshot; channel?: Channel; parentId: string; onDone: (id?: string) => void }) {
  const { m } = useLocale();
  const { error, busy, run } = useStatus();
  const [draft, setDraft] = useState(() => {
    const base = channel ? settingsOf(channel) : { parentId, name: "", topic: "", description: "", position: 0, maxUsers: 0, minJoinLevel: 0, bitrate: 64000, application: "voip" as const };
    return { ...base, position: String(base.position), maxUsers: String(base.maxUsers), minJoinLevel: String(base.minJoinLevel), bitrateKbps: String(Math.round(base.bitrate / 1000)) };
  });
  const [confirmDelete, setConfirmDelete] = useState(false);
  const set = (patch: Partial<typeof draft>) => setDraft((current) => ({ ...current, ...patch }));
  const isDefault = channel?.id === view.defaultChannelId;
  const editable = !channel || view.isOwner || channel.minJoinLevel <= view.joinLevel;
  const numbers = { position: Number(draft.position), maxUsers: Number(draft.maxUsers), minJoinLevel: parseLevel(draft.minJoinLevel), bitrate: Number(draft.bitrateKbps) * 1000 };
  const descendants = useMemo(() => {
    const result = new Set(channel ? [channel.id] : []);
    let grew = true;
    while (grew) {
      grew = false;
      for (const item of view.channels) if (result.has(item.parentId) && !result.has(item.id)) { result.add(item.id); grew = true; }
    }
    return result;
  }, [view.channels, channel]);
  const valid = !!draft.name.trim() && /^\d+$/.test(draft.position) && /^\d+$/.test(draft.maxUsers) && levelAllowed(view, numbers.minJoinLevel)
    && /^\d+$/.test(draft.bitrateKbps) && numbers.bitrate >= 6000 && numbers.bitrate <= 472000;
  const members = channel ? view.participants.filter((person) => person.channelId === channel.id).length : 0;
  const hasChildren = !!channel && view.channels.some((item) => item.parentId === channel.id);
  const submit = () => {
    if (!valid || busy) return;
    const settings = { parentId: draft.parentId, name: draft.name.trim(), topic: draft.topic, description: draft.description, position: numbers.position,
      maxUsers: isDefault ? 0 : numbers.maxUsers, minJoinLevel: isDefault ? 0 : numbers.minJoinLevel, bitrate: numbers.bitrate, application: draft.application };
    void run(async () => {
      await administer({ operation: channel ? "update-channel" : "create-channel", id: channel?.id ?? "", channel: settings });
      if (!channel) onDone();
    });
  };
  return <section className="settings-card admin-detail-card" aria-busy={busy}>
    <h3>{channel ? channel.name : m.admin.newChannel}{channel && <span className="admin-account-id"> #{channel.id}</span>}</h3>
    {!editable && <p className="device-hint">{m.admin.channelProtected}</p>}
    {isDefault && <p className="device-hint">{m.admin.defaultChannelHint}</p>}
    {error && <div className="device-error" role="alert">{error}</div>}
    <form className="admin-channel-form" onSubmit={(event) => { event.preventDefault(); submit(); }}>
      <label><span className="setting-label">{m.admin.channelName}</span>
        <input value={draft.name} maxLength={64} disabled={busy || !editable} onChange={(event) => set({ name: event.target.value })} /></label>
      <label><span className="setting-label">{m.admin.channelTopic}</span>
        <input value={draft.topic} maxLength={128} disabled={busy || !editable} onChange={(event) => set({ topic: event.target.value })} /></label>
      <label><span className="setting-label">{m.admin.channelDescription}</span>
        <textarea rows={3} value={draft.description} maxLength={512} disabled={busy || !editable} onChange={(event) => set({ description: event.target.value })} /></label>
      <Select id={`channel-parent-${channel?.id ?? "new"}`} label={m.admin.channelParent} value={draft.parentId} disabled={busy || !editable || isDefault}
        options={[{ value: "0", label: m.admin.rootChannel }, ...view.channels.filter((item) => !descendants.has(item.id)).map((item) => ({ value: item.id, label: item.name }))]}
        onChange={(value) => set({ parentId: value })} />
      <div className="admin-channel-grid">
        <label><span className="setting-label">{m.admin.channelPosition}</span>
          <input inputMode="numeric" value={draft.position} disabled={busy || !editable} onChange={(event) => set({ position: event.target.value })} /></label>
        <label><span className="setting-label">{m.admin.channelMaxUsers}</span>
          <input inputMode="numeric" value={draft.maxUsers} disabled={busy || !editable || isDefault} onChange={(event) => set({ maxUsers: event.target.value })} /></label>
        <label><span className="setting-label">{m.admin.minJoinLevelLabel}</span>
          <input inputMode="numeric" value={draft.minJoinLevel} disabled={busy || !editable || isDefault} onChange={(event) => set({ minJoinLevel: event.target.value })} /></label>
        <label><span className="setting-label">{m.admin.channelBitrate}</span>
          <input inputMode="numeric" value={draft.bitrateKbps} disabled={busy || !editable} onChange={(event) => set({ bitrateKbps: event.target.value })} /></label>
      </div>
      <Select id={`channel-application-${channel?.id ?? "new"}`} label={m.admin.channelApplication} value={draft.application} disabled={busy || !editable}
        options={[{ value: "voip", label: m.admin.applicationVoip, detail: m.admin.applicationVoipHint }, { value: "audio", label: m.admin.applicationAudio, detail: m.admin.applicationAudioHint }]}
        onChange={(value) => set({ application: value === "audio" ? "audio" : "voip" })} />
      <p className="device-hint">{m.admin.channelLimitsHint}</p>
      <div className="admin-list-actions">
        <button type="submit" className="primary-button" disabled={busy || !editable || !valid}>{channel ? m.admin.save : m.admin.createChannel}</button>
        {!channel && <button type="button" className="text-button" disabled={busy} onClick={() => onDone()}>{m.admin.cancel}</button>}
      </div>
    </form>
    {channel && !isDefault && <div className="admin-channel-delete">
      {hasChildren && <p className="device-hint">{m.admin.deleteChannelHasChildren}</p>}
      {confirmDelete ? <>
        <p className="device-hint">{m.admin.deleteChannelConfirm(channel.name, members)}</p>
        <div className="admin-list-actions">
          <button type="button" className="secondary-button danger-button" disabled={busy || hasChildren || !editable}
            onClick={() => void run(async () => { await administer({ operation: "delete-channel", id: channel.id }); onDone(); })}>{m.admin.deleteChannel}</button>
          <button type="button" className="text-button" disabled={busy} onClick={() => setConfirmDelete(false)}>{m.admin.cancel}</button>
        </div>
      </> : <div className="admin-list-actions">
        <button type="button" className="secondary-button danger-button" disabled={busy || hasChildren || !editable} onClick={() => setConfirmDelete(true)}>{m.admin.deleteChannel}</button>
      </div>}
    </div>}
  </section>;
}

function ChannelLevelRow({ view, channel }: { view: Snapshot; channel: Channel }) {
  const { m } = useLocale();
  const { error, busy, run } = useStatus();
  const [value, setValue] = useState(String(channel.minJoinLevel));
  useEffect(() => setValue(String(channel.minJoinLevel)), [channel.minJoinLevel]);
  const parsed = parseLevel(value);
  const editable = view.isOwner || channel.minJoinLevel <= view.joinLevel;
  return <form className="admin-inline-form admin-channel-row" onSubmit={(event) => {
    event.preventDefault();
    if (parsed !== null && levelAllowed(view, parsed)) void run(() => administer({ operation: "channel-join-level", id: channel.id, level: parsed }));
  }}>
    <label><span className="setting-label">{channel.name}</span>
      <input inputMode="numeric" aria-label={m.admin.minJoinLevel(channel.name)} value={value} disabled={busy || !editable} onChange={(event) => setValue(event.target.value)} /></label>
    <button type="submit" className="secondary-button" disabled={busy || !editable || !levelAllowed(view, parsed) || parsed === channel.minJoinLevel}>{m.admin.save}</button>
    {error && <div className="device-error" role="alert">{error}</div>}
  </form>;
}

function AuditSection() {
  const { m, htmlLang } = useLocale();
  const { error, busy, run } = useStatus();
  const [entries, setEntries] = useState<AuditEvent[]>([]);
  const [next, setNext] = useState("0");
  const [loaded, setLoaded] = useState(false);
  const load = useCallback((cursor: string) => run(async () => {
    const page = await administer({ operation: "audit", cursor });
    const items = page.audit ?? [];
    setEntries((current) => cursor === "0" ? items : [...current, ...items.filter((item) => !current.some((known) => known.id === item.id))]);
    setNext(page.next);
    setLoaded(true);
  }), [run]);
  useEffect(() => { void load("0"); }, [load]);
  const format = useMemo(() => new Intl.DateTimeFormat(htmlLang, { dateStyle: "short", timeStyle: "medium" }), [htmlLang]);
  const actorName = (actor: string) => actor === "local-console" ? m.admin.console : actor;
  return <section className="settings-card">
    <h3>{m.admin.audit}</h3>
    {error && <div className="device-error" role="alert">{error}</div>}
    <table className="admin-audit" aria-busy={busy}>
      <thead><tr><th>{m.admin.auditTime}</th><th>{m.admin.auditActor}</th><th>{m.admin.auditAction}</th><th>{m.admin.auditTarget}</th><th>{m.admin.auditDetail}</th></tr></thead>
      <tbody>
        {entries.map((entry) => <tr key={entry.id}>
          <td>{entry.at > 0 ? format.format(new Date(entry.at)) : "—"}</td>
          <td>{actorName(entry.actor)}</td>
          <td><code>{entry.action}</code></td>
          <td>{entry.targetUserId && entry.targetUserId !== "0" ? m.admin.accountRef(entry.targetUserId) : "—"}</td>
          <td className="admin-audit-detail">{entry.detail}</td>
        </tr>)}
      </tbody>
    </table>
    {loaded && entries.length === 0 && <p className="device-hint">{m.admin.auditEmpty}</p>}
    <div className="admin-list-actions">
      {next !== "0" && <button type="button" className="secondary-button" disabled={busy} onClick={() => void load(next)}>{busy ? m.admin.loading : m.admin.loadMore}</button>}
      <button type="button" className="text-button" disabled={busy} onClick={() => void load("0")}>{m.admin.reload}</button>
    </div>
  </section>;
}
