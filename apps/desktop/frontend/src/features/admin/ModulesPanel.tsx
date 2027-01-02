import {useEffect, useRef, useState} from "react";
import {useLocale} from "@client/locale";
import type {InstalledModule, ModuleField, ModuleRequest, ModuleSettings, ModulesView} from "./moduleTypes";

export function ModulesPanel({call}: {call: (input?: ModuleRequest) => Promise<ModulesView>}) {
 const {m} = useLocale();
 const [view, setView] = useState<ModulesView>();
 const [url, setURL] = useState("");
 const [target, setTarget] = useState("");
 const [error, setError] = useState("");
 const [busy, setBusy] = useState(false);
 const busyRef = useRef(false);
 const live = useRef(true);
 const file = useRef<HTMLInputElement>(null);
 useEffect(() => {
  live.current = true; let disposed = false;
  setBusy(true); busyRef.current = true;
  void call().then((next) => {if (!disposed) setView(next);})
   .catch(() => {if (!disposed) setError(m.modules.unavailable);})
   .finally(() => {if (!disposed) {setBusy(false); busyRef.current = false;}});
  return () => {disposed = true; live.current = false;};
 }, [call, m.modules.unavailable]);
 const problem = (cause: unknown) => {
  const text = String(cause);
  for (const entry of view?.modules ?? []) for (const [code, label] of Object.entries(entry.manifest.errors ?? {})) if (text.includes(code)) return label;
  if (/forbidden/.test(text)) return m.modules.ownerOnly;
  if (/already_installed/.test(text)) return m.modules.alreadyInstalled;
  if (/github/.test(text)) return m.modules.githubFailed;
  if (/package|manifest|wasm|artifact/.test(text)) return m.modules.invalidPackage;
  if (/rate_limited/.test(text)) return m.modules.rateLimited;
  if (/expired/.test(text)) return m.modules.expired;
  if (/queue_full/.test(text)) return m.modules.queueFull;
  if (/subscription_ended/.test(text)) return m.modules.eventsStopped;
  if (/settings/.test(text)) return m.modules.invalidSettings;
  return m.modules.failed;
 };
 const run = async (input?: ModuleRequest) => {
  if (busyRef.current) return false;
  busyRef.current = true; setBusy(true); setError("");
  try {
   const next = await call(input);
   if (live.current) {setView(next); if (input?.action === "install" || input?.action === "update") {setURL(""); setTarget("");}}
   return true;
  } catch (cause) {if (live.current) setError(problem(cause)); return false;}
  finally {busyRef.current = false; if (live.current) setBusy(false);}
 };
 const installFile = async (selected?: File) => {
  if (!selected || busyRef.current) return;
  if (selected.size > 8 * 1024 * 1024 || !selected.name.toLowerCase().endsWith(".zip")) {setError(m.modules.invalidPackage); return;}
  busyRef.current = true; setBusy(true);
  try {
   const data = await new Promise<string>((resolve, reject) => {
    const reader = new FileReader(); reader.onerror = reject;
    reader.onload = () => resolve(String(reader.result).split(",")[1]); reader.readAsDataURL(selected);
   });
   busyRef.current = false;
   if (live.current) await run({action: target ? "update" : "install", id: target || undefined, package: data});
  } catch {if (live.current) setError(m.modules.invalidPackage);}
  finally {busyRef.current = false; if (live.current) setBusy(false);}
 };
 return <div className="file-admin" aria-busy={busy}>
  {error && <p className="device-error" role="alert">{error}</p>}
  {view?.error && <p className="device-error" role="alert">{problem(view.error)}</p>}
  <form className="settings-card admin-channel-form" onSubmit={(event) => {event.preventDefault(); void run({action: target ? "update" : "install", id: target || undefined, url: url.trim()});}}>
   <h3>{target ? `${m.modules.update}: ${target}` : m.modules.install}</h3>
   <p className="device-hint">{target ? m.modules.updateHint : m.modules.installHint}</p>
   <label><span className="setting-label">{m.modules.github}</span><input type="url" value={url} onChange={(event) => setURL(event.target.value)} disabled={busy} placeholder="https://github.com/owner/repository"/></label>
   <div className="file-admin-actions">
    <button type="submit" className="primary-button" disabled={busy || !url.trim()}>{target ? m.modules.update : m.modules.install}</button>
    <button type="button" className="secondary-button" disabled={busy} onClick={() => file.current?.click()}>{m.modules.fromZip}</button>
    {target && <button type="button" disabled={busy} onClick={() => {setTarget(""); setURL("");}}>{m.modules.cancel}</button>}
    <button type="button" className="secondary-button" disabled={busy} onClick={() => void run()}>{m.admin.reload}</button>
   </div>
   <input ref={file} type="file" accept=".zip,application/zip" hidden onChange={(event) => {void installFile(event.target.files?.[0]); event.target.value = "";}}/>
  </form>
  {view && view.modules.length === 0 && <p>{m.modules.empty}</p>}
  {view?.modules.map((entry) => <ModuleCard key={`${entry.manifest.id}:${entry.manifest.version}:${JSON.stringify(entry.values)}:${entry.enabled}`} entry={entry} busy={busy} run={run} problem={problem} update={() => {setTarget(entry.manifest.id); setURL("");}}/>)}
 </div>;
}
function ModuleCard({entry, busy, run, problem, update}: {
 entry: InstalledModule; busy: boolean;
 run: (input: ModuleRequest) => Promise<boolean>; problem: (cause: unknown) => string; update: () => void;
}) {
 const {m} = useLocale();
 const [settings, setSettings] = useState<ModuleSettings>({enabled: entry.enabled, values: {...entry.values}, cooldownSeconds: entry.cooldownSeconds});
 const [confirm, setConfirm] = useState(false);
 const [notice, setNotice] = useState("");
 const fields = entry.manifest.fields ?? [];
 const dirty = settings.enabled !== entry.enabled || settings.cooldownSeconds !== entry.cooldownSeconds || fields.some((field) => (settings.values[field.key] ?? "") !== (entry.values[field.key] ?? ""));
 return <form className="settings-card admin-channel-form" onSubmit={(event) => {
  event.preventDefault(); setNotice("");
  void run({action: "save", id: entry.manifest.id, settings}).then((ok) => {if (ok) {
   setSettings({...settings, values: Object.fromEntries(Object.entries(settings.values).filter(([key]) => !fields.some((f) => f.key === key && f.kind === "secret")))});
   setNotice(m.modules.saved);
  }});
 }}>
  <h3>{entry.manifest.name} · {entry.manifest.version}</h3>
  <p>{entry.enabled ? m.modules.enabled : m.modules.disabled} · {m.modules.pending}: {entry.pending}</p>
  <p className="device-hint">{m.modules.permissions}: {entry.manifest.events?.join(", ")} · {entry.manifest.network?.join(", ")}</p>
  {entry.lastSentMs > 0 && <p>{m.modules.lastSent}: {new Date(entry.lastSentMs).toLocaleString()}</p>}
  {entry.lastError && <p className="device-error" role="alert">{problem(entry.lastError)}</p>}
  <fieldset className="file-admin-fieldset" disabled={busy}>
   <label className="file-admin-check"><input type="checkbox" checked={settings.enabled} onChange={(event) => setSettings({...settings, enabled: event.target.checked})}/>{m.modules.enable}</label>
   {fields.map((field) => <ModuleControl key={field.key} field={field}
    value={settings.values[field.key] ?? ""} required={settings.enabled && !!field.required}
    secretSaved={!!entry.secrets[field.key]}
    onChange={(value) => setSettings({...settings, values: {...settings.values, [field.key]: value}})}/>)}
   <label><span className="setting-label">{m.modules.cooldown}</span><input type="number" min={0} max={3600} required value={settings.cooldownSeconds} onChange={(event) => setSettings({...settings, cooldownSeconds: Number(event.target.value)})}/></label>
  </fieldset>
  <p className="device-hint">{m.modules.saveHint}</p>
  <div className="file-admin-actions">
   <button type="submit" className="primary-button" disabled={busy || !dirty}>{m.admin.save}</button>
   <button type="button" className="secondary-button" disabled={busy || dirty} onClick={() => {setNotice(""); void run({action: "test", id: entry.manifest.id}).then((ok) => {if (ok) setNotice(m.modules.testSent);});}}>{m.modules.test}</button>
   <button type="button" className="secondary-button" disabled={busy} onClick={update}>{m.modules.update}</button>
   <button type="button" className="secondary-button" disabled={busy} onClick={() => setConfirm(true)}>{m.modules.remove}</button>
  </div>
  {confirm && <div><p>{m.modules.removeConfirm}</p><button type="button" disabled={busy} onClick={() => void run({action: "remove", id: entry.manifest.id})}>{m.modules.remove}</button><button type="button" disabled={busy} onClick={() => setConfirm(false)}>{m.modules.cancel}</button></div>}
  {notice && <p role="status">{notice}</p>}
 </form>;
}

function ModuleControl({field, value, required, secretSaved, onChange}: {
 field: ModuleField;
 value: string;
 required: boolean;
 secretSaved: boolean;
 onChange: (value: string) => void;
}) {
 const {m} = useLocale();
 if (field.kind === "checkbox") {
  return <label className="file-admin-check">
   <input type="checkbox" checked={value === "true"} required={required}
    onChange={(event) => onChange(String(event.target.checked))}/>
   {field.label}
  </label>;
 }
 const props = {
  value,
  required: required && !secretSaved,
  onChange: (event: React.ChangeEvent<HTMLInputElement | HTMLTextAreaElement | HTMLSelectElement>) => onChange(event.target.value),
 };
 let control;
 switch (field.kind) {
  case "select":
   control = <select {...props}>
    <option value="">{m.modules.noSelection}</option>
    {field.options.map((option) => <option key={option.value} value={option.value}>{option.label}</option>)}
   </select>;
   break;
  case "number":
   control = <input {...props} type="number" min={field.min} max={field.max} step={field.step ?? "any"}/>;
   break;
  case "textarea":
   control = <textarea {...props} maxLength={4096}/>;
   break;
  default:
   control = <input {...props} type={field.kind === "secret" ? "password" : "text"}
    autoComplete={field.kind === "secret" ? "new-password" : "off"} maxLength={4096}
    placeholder={secretSaved ? m.modules.secretSaved : ""}/>;
 }
 return <label><span className="setting-label">{field.label}</span>{control}</label>;
}
