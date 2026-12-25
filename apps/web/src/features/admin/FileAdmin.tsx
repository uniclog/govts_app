import { useCallback, useEffect, useState } from "react";
import { messageFor, post, request } from "../../api/http";
import { Icon } from "../../components/Icon";
import { useLocale } from "../../i18n/Locale";
import { fileSize } from "../../../../desktop/frontend/src/features/chat/files";

// The desktop file administration (apps/desktop/frontend/src/features/admin/FileAdmin.tsx)
// over /api/admin/files.

interface FilePolicy {
  MaxFileBytes: number; UserQuotaBytes: number; ServerQuotaBytes: number; MinFreeBytes: number;
  UserBytesPerSecond: number; ServerBytesPerSecond: number; MaxTransfers: number;
  UploadTTL: number; Retention: number; Revision: number;
  UploadsEnabled: boolean; DownloadsEnabled: boolean;
}
interface Entry { id: string; name: string; deleted: boolean; size: number }
interface FileView {
  config: FilePolicy; files: Entry[] | null; freeBytes: number;
  usage: { logicalBytes: number }; metrics: { activeTransfers: number };
}
type Rights = { upload: boolean; download: boolean };
type NumberKey = Exclude<keyof FilePolicy, "UploadsEnabled" | "DownloadsEnabled" | "Revision">;

const path = "/api/admin/files";
const fields: [NumberKey, number, "maxMiB" | "userGiB" | "serverGiB" | "freeGiB" | "userKiB" | "serverKiB" | "parallel" | "ttlHours" | "retentionDays"][] = [
  ["MaxFileBytes", 1048576, "maxMiB"], ["UserQuotaBytes", 1073741824, "userGiB"], ["ServerQuotaBytes", 1073741824, "serverGiB"],
  ["MinFreeBytes", 1073741824, "freeGiB"], ["UserBytesPerSecond", 1024, "userKiB"], ["ServerBytesPerSecond", 1024, "serverKiB"],
  ["MaxTransfers", 1, "parallel"], ["UploadTTL", 3_600_000_000_000, "ttlHours"], ["Retention", 86_400_000_000_000, "retentionDays"],
];

export function FileAdmin() {
  const { m } = useLocale();
  const [view, setView] = useState<FileView>();
  const [policy, setPolicy] = useState<FilePolicy>();
  const [more, setMore] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [confirm, setConfirm] = useState("");

  const load = useCallback(async (cursor = "", signal?: AbortSignal) => {
    const result = await request<FileView>(path + (cursor ? "?cursor=" + cursor : ""), { signal });
    if (signal?.aborted) return;
    setMore(result.files?.length === 50);
    setView((previous) => cursor && previous ? { ...result, files: [...(previous.files ?? []), ...(result.files ?? [])] } : result);
    if (!cursor) setPolicy(result.config);
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    void load("", controller.signal).catch((reason) => { if (!controller.signal.aborted) setError(messageFor(reason)); });
    return () => controller.abort();
  }, [load]);

  async function run(operation: () => Promise<void>) {
    setBusy(true);
    setError("");
    try { await operation(); }
    catch (reason) { setError(messageFor(reason)); }
    finally { setBusy(false); }
  }

  return <div className="file-admin">
    {error && <div className="device-error" role="alert">{error}</div>}
    <section className="settings-card file-admin-overview">
      <div className="file-admin-heading"><h3>{m.files.admin}</h3>
        <button type="button" className="secondary-button file-admin-refresh" disabled={busy} onClick={() => void run(() => load())}><Icon name="refresh" />{m.admin.reload}</button>
      </div>
      {view && <dl className="file-admin-stats">
        <div><dt>{m.files.used}</dt><dd>{fileSize(view.usage?.logicalBytes ?? 0)}</dd></div>
        <div><dt>{m.files.free}</dt><dd>{fileSize(view.freeBytes)}</dd></div>
        <div><dt>{m.files.active}</dt><dd>{view.metrics?.activeTransfers ?? 0}</dd></div>
      </dl>}
    </section>
    {policy && <form className="settings-card" onSubmit={(event) => {
      event.preventDefault();
      void run(async () => { await post<void>(path, { action: "policy", config: policy }); await load(); });
    }}>
      <h3>{m.files.limits}</h3>
      <fieldset className="file-admin-fieldset" disabled={busy}>
        <div className="file-policy-grid">{fields.map(([key, unit, label]) =>
          <label className="file-admin-field" key={key}><span className="setting-label">{m.files[label]}</span>
            <input type="number" required min={0} step={key === "MaxTransfers" ? 1 : "any"} value={policy[key] / unit}
              onChange={(event) => setPolicy({ ...policy, [key]: Math.round((event.target.valueAsNumber || 0) * unit) })} /></label>)}</div>
        <div className="file-admin-permissions">
          <label className="file-admin-check"><input type="checkbox" checked={policy.UploadsEnabled} onChange={(event) => setPolicy({ ...policy, UploadsEnabled: event.target.checked })} />{m.files.allowUpload}</label>
          <label className="file-admin-check"><input type="checkbox" checked={policy.DownloadsEnabled} onChange={(event) => setPolicy({ ...policy, DownloadsEnabled: event.target.checked })} />{m.files.allowDownload}</label>
        </div>
        <div className="file-admin-actions"><button type="submit" className="primary-button">{m.admin.save}</button></div>
      </fieldset>
    </form>}
    <section className="settings-card">
      <h3>{m.files.attachments}</h3>
      {view && !view.files?.length && <p className="device-hint">{m.files.noAttachments}</p>}
      <div className="file-admin-list">
        {view?.files?.map((file) => <div className={`file-admin-item${file.deleted ? " is-deleted" : ""}`} key={file.id}>
          <Icon name="file" />
          <div className="file-admin-item-info"><strong>{file.name}</strong><small>{fileSize(file.size)} · #{file.id}{file.deleted ? ` · ${m.files.deleted}` : ""}</small></div>
          {!file.deleted && <button type="button" className="secondary-button danger-button" disabled={busy} onClick={() => setConfirm(file.id)}>{m.files.delete}</button>}
          {confirm === file.id && <div className="file-admin-confirm">
            <p>{m.files.confirmDelete}</p>
            <div className="file-admin-actions">
              <button type="button" className="secondary-button danger-button" disabled={busy} onClick={() => void run(async () => {
                await post<void>(path, { action: "delete", id: file.id }); setConfirm(""); await load();
              })}>{m.files.delete}</button>
              <button type="button" className="text-button" onClick={() => setConfirm("")}>{m.admin.cancel}</button>
            </div>
          </div>}
        </div>)}
      </div>
      {more && <div className="file-admin-actions"><button type="button" className="secondary-button" disabled={busy}
        onClick={() => void run(() => load(view?.files?.at(-1)?.id))}>{m.admin.loadMore}</button></div>}
    </section>
  </div>;
}

export function AccountFileRights({ id, disabled }: { id: string; disabled: boolean }) {
  const { m } = useLocale();
  const [rights, setRights] = useState<Rights>();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    setError("");
    void request<Rights>(path + "/rights/" + id, { signal: controller.signal }).then(setRights)
      .catch((reason) => { if (!controller.signal.aborted) setError(messageFor(reason)); });
    return () => controller.abort();
  }, [id, attempt]);
  async function change(key: keyof Rights, value: boolean) {
    if (!rights) return;
    const next = { ...rights, [key]: value };
    setError("");
    setBusy(true);
    try { await post<void>(path, { action: "rights", id, ...next }); setRights(next); }
    catch (reason) { setError(messageFor(reason)); }
    finally { setBusy(false); }
  }
  return <div className="admin-account-file-rights" aria-busy={!rights && !error}>
    <h4>{m.files.admin}</h4>
    {error && <div className="device-error" role="alert">{error} <button className="text-button" type="button" onClick={() => setAttempt((value) => value + 1)}>{m.admin.reload}</button></div>}
    {!rights && !error && <p className="device-hint">{m.admin.loading}</p>}
    {rights && (["upload", "download"] as const).map((permission) => <div className="setting-toggle" key={permission}>
      <strong>{permission === "upload" ? m.files.allowUpload : m.files.allowDownload}</strong>
      <label className="switch"><input type="checkbox" aria-label={permission === "upload" ? m.files.allowUpload : m.files.allowDownload} checked={rights[permission]}
        disabled={disabled || busy} onChange={(event) => void change(permission, event.target.checked)} /><span /></label>
    </div>)}
  </div>;
}
