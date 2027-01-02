import {useEffect, useRef, useState} from "react";
import {createPortal} from "react-dom";
import {desktopAPI, type FriendsView, type FriendsServerChoice} from "@client/api";
import {Icon} from "../../components/Icon";
import {errorText} from "../../locales";
import {useLocale} from "@client/locale";
import {isContact, type Friends} from "./friends";

const minPassword = 8;

function problemText(problem: string | undefined, online: boolean, m: ReturnType<typeof useLocale>["m"]) {
    if (problem === "record_too_large") return m.errors["registration failed: record_too_large"];
    return online ? "" : problem === "no_account" ? m.friends.noAccount : problem === "banned" ? m.friends.banned : m.friends.connecting;
}

type PickerProps = {
    view: FriendsView;
    onChanged: () => Promise<void>;
    onError: (error: string) => void;
    onBusy?: (busy: boolean) => void;
};

function ServerButtons({view, onChanged, onError, onBusy}: PickerProps) {
    const {m} = useLocale();
    const [servers, setServers] = useState<FriendsServerChoice[]>();
    const [busy, setBusy] = useState("");
    useEffect(() => {
        let active = true;
        void desktopAPI.friendsServers().then((list) => {
            if (active) setServers(list);
        }).catch((e) => {
            if (active) onError(errorText(e, m));
        });
        return () => { active = false; };
    }, [m, onError]);

    const used = new Set(view.servers.filter((server) => server.chosen).map((server) => server.server.split("#")[1]));
    const free = servers?.filter((server) => !used.has(server.server.split("#")[1]));
    if (!free) return null;
    if (!free.length) return <p>{m.friends.noServers}</p>;

    const choose = async (address: string) => {
        setBusy(address);
        onBusy?.(true);
        onError("");
        try {
            await desktopAPI.friendsAddServer(address);
            await onChanged();
        } catch (e) {
            onError(errorText(e, m));
        } finally {
            setBusy("");
            onBusy?.(false);
        }
    };
    return <div className="friend-servers">
        {free.map((server) => <button key={server.address} type="button" className="friend-server" disabled={!!busy}
            onClick={() => void choose(server.address)}>
            <Icon name="server"/><span><strong>{server.alias || server.address}</strong>
                {busy === server.address ? <small role="status">{m.friends.registering}</small> : server.alias && <small>{server.address}</small>}
            </span>
        </button>)}
    </div>;
}

export function ServerChoice({view, onChanged}: {view: FriendsView; onChanged: () => Promise<void>}) {
    const {m} = useLocale();
    const [error, setError] = useState("");
    return <div className="friend-choice"><h3>{m.friends.choose}</h3><p>{m.friends.chooseHint}</p>
        {error && <p className="friend-error" role="alert">{error}</p>}
        <ServerButtons view={view} onChanged={onChanged} onError={setError}/></div>;
}

function RegistrationServers({view, onChanged}: {view: FriendsView; onChanged: () => Promise<void>}) {
    const {m} = useLocale();
    const [adding, setAdding] = useState(false);
    const [removing, setRemoving] = useState("");
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState("");
    const chosen = view.servers.filter((server) => server.chosen);
    const showPicker = !chosen.length || adding;
    const target = chosen.find((server) => server.server === removing);

    const reset = () => {
        setAdding(false);
        setRemoving("");
        setError("");
    };
    const unlink = async () => {
        setBusy(true);
        setError("");
        try {
            await desktopAPI.friendsRemoveServer(removing);
            await onChanged();
            reset();
        } catch (e) {
            setError(errorText(e, m));
        } finally {
            setBusy(false);
        }
    };
    return <section>
        {chosen.map((server, index) => {
            const title = server.name || server.address;
            const role = index === 0 ? m.friends.main : m.friends.spare;
            return <div key={server.server} className="friend-server">
                <Icon name="server"/><span><strong title={server.address}>{title}</strong>
                    <small>{role}{server.online
                        ? server.mailbox ? "" : ` · ${m.friends.noMailbox}`
                        : ` · ${problemText(server.problem, server.online, m)}`}</small>
                </span>
                <button type="button" className="friend-button" disabled={busy}
                    aria-label={`${m.friends.removeServer}: ${title}`} onClick={() => {
                        reset();
                        setRemoving(server.server);
                    }}>{m.friends.removeServer}</button>
            </div>;
        })}
        {error && <p className="friend-error" role="alert">{error}</p>}
        {removing && target && <div className="friend-notice">
            <strong>{target.name || target.address}</strong>
            <p>{chosen.length === 1 ? m.friends.unlinkLast : m.friends.unlinkHint}</p>
            <div className="friend-line">
                <button type="button" className="friend-button is-danger" disabled={busy} onClick={() => void unlink()}>{m.friends.removeServer}</button>
                <button type="button" className="friend-button" disabled={busy} onClick={reset}>{m.friends.cancel}</button>
            </div>
        </div>}
        {showPicker ? <>
            <p>{m.friends.chooseHint}</p>
            <ServerButtons view={view} onBusy={setBusy} onError={setError}
                onChanged={async () => {await onChanged(); reset();}}/>
            {chosen.length > 0 && <button type="button" className="friend-button" disabled={busy} onClick={reset}>{m.friends.cancel}</button>}
        </> : desktopAPI.friendsMultipleServers && !removing && <button className="friend-button" type="button"
            onClick={() => {reset(); setAdding(true);}}>{m.friends.addServer}</button>}
    </section>;
}

type KeyAction = "newKey" | "takeOver" | "restore";

export function KeyConfirmation({action, onConfirm, onClose}: {
    action: KeyAction; onConfirm: () => Promise<void>; onClose: () => void;
}) {
    const {m} = useLocale();
    const dialog = useRef<HTMLDialogElement>(null);
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState("");
    useEffect(() => {
        const node = dialog.current!;
        node.showModal();
        return () => node.close();
    }, []);
    const confirm = async () => {
        setBusy(true);
        setError("");
        try {
            await onConfirm();
            onClose();
        } catch (e) {
            setError(errorText(e, m));
            setBusy(false);
        }
    };
    const title = action === "newKey" ? m.friends.newKey : action === "takeOver" ? m.friends.takeOver : m.friends.restore;
    const hint = action === "newKey" ? m.friends.newKeyHint : action === "takeOver" ? m.friends.takeOverHint : m.friends.replaceHint;
    return createPortal(<dialog ref={dialog} className="link-confirm key-confirm" aria-labelledby="key-confirm-title"
        onCancel={(event) => { event.preventDefault(); if (!busy) onClose(); }}>
        <h2 id="key-confirm-title">{title}?</h2>
        <p>{hint}</p>
        {error && <p className="friend-error" role="alert">{error}</p>}
        <div className="screen-dialog-actions">
            <button type="button" disabled={busy} onClick={onClose}>{m.friends.cancel}</button>
            <button type="button" className="primary-button" disabled={busy} onClick={() => void confirm()}>{title}</button>
        </div>
    </dialog>, document.body);
}

export function FriendsDialog({friends, view, serversOnly, onClose}: {friends: Friends; view: FriendsView; serversOnly: boolean; onClose: () => void}) {
    const {m, htmlLang} = useLocale();
    const dialog = useRef<HTMLDialogElement>(null);
    const [error, setError] = useState("");
    const [copied, setCopied] = useState(false);
    const [contact, setContact] = useState("");
    const [name, setName] = useState("");
    const [password, setPassword] = useState("");
    const [replace, setReplace] = useState(false);
    const [saved, setSaved] = useState(0);
    const [restored, setRestored] = useState(false);
    const [confirm, setConfirm] = useState<KeyAction>();
    const [created, setCreated] = useState(false);
    useEffect(() => { dialog.current?.showModal(); }, []);
    useEffect(() => {
        if (!copied) return;
        const timer = window.setTimeout(() => setCopied(false), 1500);
        return () => window.clearTimeout(timer);
    }, [copied]);
    const run = async (operation: () => Promise<unknown>) => {
        setError("");
        try { await operation(); await friends.reload(); friends.store?.changed(); return true; } catch (e) { setError(errorText(e, m)); return false; }
    };
    const restore = async () => {
        if (await desktopAPI.friendsRestore(password, replace)) {
            setRestored(true);
            setPassword("");
            await friends.reload();
        }
    };
    const newKey = async () => {
        await friends.newKey!(view.contact);
        setCreated(true);
        setCopied(false);
        setSaved(0);
        setPassword("");
        setReplace(false);
        setContact("");
        setName("");
        setError("");
    };
    const blocked = friends.store?.dialogs.filter((d) => d.state === "blocked") ?? [];
    const backupAt = Math.max(saved, view.backupMs);
    return createPortal(<dialog ref={dialog} className="screen-share-dialog friends-dialog" aria-labelledby="friends-dialog-title" onClose={onClose}
        onClick={(event) => { if (event.target === event.currentTarget) dialog.current?.close(); }}>
        <header><h2 id="friends-dialog-title">{serversOnly ? m.friends.choose : m.friends.manage}</h2><button type="button" className="friend-tool" aria-label={m.friends.close} title={m.friends.close} onClick={() => dialog.current?.close()}><Icon name="close"/></button></header>
        {serversOnly ? <RegistrationServers view={view} onChanged={friends.reload}/> : <>
        {error && <p className="friend-error" role="alert">{error}</p>}
        {confirm && <KeyConfirmation action={confirm} onConfirm={confirm === "newKey" ? newKey : restore} onClose={() => setConfirm(undefined)}/>}
        {created && <p className="friend-notice" role="status">{m.friends.newKeyCreated}</p>}
        <section><h3>{m.friends.add}</h3>
            <form className="friend-form" onSubmit={(event) => {
                event.preventDefault();
                if (!isContact(contact)) { setError(m.friends.wrongContact); return; }
                void run(() => desktopAPI.friendsContact("add", contact, name)).then((added) => { if (added) dialog.current?.close(); });
            }}>
                <input type="text" autoFocus value={contact} spellCheck={false} placeholder="sono:…" aria-label={m.friends.contact} onChange={(event) => setContact(event.target.value)}/>
                <div className="friend-line"><input type="text" value={name} maxLength={32} placeholder={`${m.friends.name} — ${m.friends.nameHint.toLocaleLowerCase()}`} aria-label={m.friends.name} onChange={(event) => setName(event.target.value)}/>
                    <button className="friend-button is-primary" type="submit" disabled={!contact.trim()}>{m.friends.add}</button></div>
            </form>
        </section>
        <section><h3>{m.friends.myContact}</h3><p>{m.friends.myContactHint}</p>
            <div className="friend-line"><code>{view.contact}</code><button className="friend-button" type="button" onClick={() => void navigator.clipboard.writeText(view.contact).then(() => setCopied(true)).catch(() => setError(m.chat.copyFailed))}><Icon name={copied ? "check" : "copy"}/>{copied ? m.friends.copied : m.friends.copy}</button></div>
            {friends.newKey && <button className="friend-button" type="button" disabled={restored} onClick={() => setConfirm("newKey")}>{m.friends.newKey}</button>}
        </section>
        <section><h3>{m.friends.backup}</h3><p>{restored ? m.friends.restored : backupAt ? m.friends.backupAt(new Date(backupAt).toLocaleString(htmlLang)) : m.friends.backupNone}</p>
            <div className="friend-line"><input type="password" autoComplete="new-password" value={password} placeholder={`${m.friends.backupPassword}. ${m.friends.passwordHint}`} aria-label={m.friends.backupPassword} onChange={(event) => setPassword(event.target.value)}/>
                <button className="friend-button" type="button" disabled={restored || [...password].length < minPassword} onClick={() => void run(async () => { if (await desktopAPI.friendsBackup(password)) { setSaved(Date.now()); setPassword(""); } })}>{m.friends.backupMake}</button></div>
            <div className="friend-line"><label><input type="checkbox" checked={replace} onChange={(event) => setReplace(event.target.checked)}/>{m.friends.restoreReplace}</label>
                <button className="friend-button" type="button" disabled={restored || !password} onClick={() => { if (replace) setConfirm("restore"); else void run(restore); }}>{m.friends.restore}</button></div>
        </section>
        {blocked.length > 0 && <section><h3>{m.friends.blockedPeople}</h3>{blocked.map((d) => <div key={d.userId} className="friend-line"><strong>{d.displayName}</strong><button className="friend-button" type="button" onClick={() => void run(() => desktopAPI.friendsContact("unblock", d.userId))}>{m.friends.unblock}</button></div>)}</section>}
        </>}
    </dialog>, document.body);
}
