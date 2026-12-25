import {useEffect, useRef, useState} from "react";
import {createPortal} from "react-dom";
import {desktopAPI, type FriendsView, type RecentServer} from "@client/api";
import {Icon} from "../../components/Icon";
import {errorText} from "../../locales";
import {useLocale} from "@client/locale";
import {isContact, type Friends} from "./friends";

const maxServers = 3;
const minPassword = 8;

function problemText(problem: string | undefined, online: boolean, m: ReturnType<typeof useLocale>["m"]) {
    return online ? "" : problem === "no_account" ? m.friends.noAccount : problem === "banned" ? m.friends.banned : m.friends.connecting;
}

const hostOf = (address: string) => address.replace(/:\d+$/, "");

function useRecentServers() {
    const [servers, setServers] = useState<RecentServer[]>();
    useEffect(() => {
        let active = true;
        void desktopAPI.recentServers().then((list) => { if (active) setServers(list ?? []); }).catch(() => undefined);
        return () => { active = false; };
    }, []);
    return servers;
}
// The network has its own port of a server, so the history finds it by the host,
// unless there are several servers on it.
function recentOf(servers: RecentServer[] | undefined, address: string) {
    const same = servers?.filter((server) => hostOf(server.address) === hostOf(address)) ?? [];
    return same.length === 1 ? same[0] : undefined;
}

// Servers of the history that can keep the user's messages.
function ServerButtons({view, onChanged, onError}: {view: FriendsView; onChanged: () => Promise<void>; onError: (error: string) => void}) {
    const {m} = useLocale();
    const servers = useRecentServers();
    const [busy, setBusy] = useState("");
    const used = new Set(view.servers.filter((server) => server.chosen).map((server) => recentOf(servers, server.address)));
    const free = servers?.filter((server) => !used.has(server));
    if (free && !free.length) return <p>{m.friends.noServers}</p>;
    return <div className="friend-servers">{free?.map((server) => <button key={server.address} type="button" className="friend-server" disabled={!!busy} onClick={async () => {
        setBusy(server.address); onError("");
        try { await desktopAPI.friendsAddServer(server.address); await onChanged(); } catch (e) { onError(errorText(e, m)); } finally { setBusy(""); }
    }}><Icon name="server"/><span><strong>{server.alias || server.address}</strong>{busy === server.address ? <small role="status">{m.friends.registering}</small> : server.alias && <small>{server.address}</small>}</span></button>)}</div>;
}

export function ServerChoice({view, onChanged}: {view: FriendsView; onChanged: () => Promise<void>}) {
    const {m} = useLocale();
    const [error, setError] = useState("");
    return <div className="friend-choice"><h3>{m.friends.choose}</h3><p>{m.friends.chooseHint}</p>
        {error && <p className="friend-error" role="alert">{error}</p>}
        <ServerButtons view={view} onChanged={onChanged} onError={setError}/></div>;
}

export function FriendsDialog({friends, view, onClose}: {friends: Friends; view: FriendsView; onClose: () => void}) {
    const {m, htmlLang} = useLocale();
    const dialog = useRef<HTMLDialogElement>(null);
    const [error, setError] = useState("");
    const [copied, setCopied] = useState(false);
    const [contact, setContact] = useState("");
    const [name, setName] = useState("");
    const [adding, setAdding] = useState(!view.servers.some((server) => server.chosen));
    const [password, setPassword] = useState("");
    const [replace, setReplace] = useState(false);
    const [saved, setSaved] = useState(0);
    const [restored, setRestored] = useState(false);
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
    const recent = useRecentServers();
    const chosen = view.servers.filter((server) => server.chosen).map((server) => {
        const known = recentOf(recent, server.address);
        return {...server, title: server.name || known?.alias || known?.address || server.address};
    });
    const blocked = friends.store?.dialogs.filter((d) => d.state === "blocked") ?? [];
    const backupAt = Math.max(saved, view.backupMs);
    return createPortal(<dialog ref={dialog} className="screen-share-dialog friends-dialog" aria-labelledby="friends-dialog-title" onClose={onClose}
        onClick={(event) => { if (event.target === event.currentTarget) dialog.current?.close(); }}>
        <header><h2 id="friends-dialog-title">{m.friends.manage}</h2><button type="button" className="friend-tool" aria-label={m.friends.close} title={m.friends.close} onClick={() => dialog.current?.close()}><Icon name="close"/></button></header>
        {error && <p className="friend-error" role="alert">{error}</p>}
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
        </section>
        <section><h3>{m.friends.servers}</h3>
            {chosen.map((server, index) => <div key={server.server} className="friend-server"><Icon name="server"/><span><strong>{server.title}</strong>
                <small>{index === 0 ? m.friends.main : m.friends.spare}{server.online ? "" : ` · ${problemText(server.problem, server.online, m)}`}</small></span>
                {chosen.length > 1 && <button type="button" className="friend-tool" title={m.friends.removeServer} aria-label={`${m.friends.removeServer}: ${server.title}`} onClick={() => void run(() => desktopAPI.friendsRemoveServer(server.server))}><Icon name="close"/></button>}</div>)}
            {adding ? <ServerButtons view={view} onError={setError} onChanged={async () => { setAdding(false); await friends.reload(); }}/>
                // Only the web gateway names a server: its own, the only one to register on.
                : chosen.length < maxServers && !chosen.some((server) => server.name) && <button className="friend-button" type="button" onClick={() => setAdding(true)}>{m.friends.addServer}</button>}
        </section>
        <section><h3>{m.friends.backup}</h3><p>{restored ? m.friends.restored : backupAt ? m.friends.backupAt(new Date(backupAt).toLocaleString(htmlLang)) : m.friends.backupNone}</p>
            <div className="friend-line"><input type="password" autoComplete="new-password" value={password} placeholder={`${m.friends.backupPassword}. ${m.friends.passwordHint}`} aria-label={m.friends.backupPassword} onChange={(event) => setPassword(event.target.value)}/>
                <button className="friend-button" type="button" disabled={restored || [...password].length < minPassword} onClick={() => void run(async () => { if (await desktopAPI.friendsBackup(password)) { setSaved(Date.now()); setPassword(""); } })}>{m.friends.backupMake}</button></div>
            <div className="friend-line"><label><input type="checkbox" checked={replace} onChange={(event) => setReplace(event.target.checked)}/>{m.friends.restoreReplace}</label>
                <button className="friend-button" type="button" disabled={restored || !password} onClick={() => void run(async () => { if (await desktopAPI.friendsRestore(password, replace)) { setRestored(true); setPassword(""); } })}>{m.friends.restore}</button></div>
        </section>
        {blocked.length > 0 && <section><h3>{m.friends.blockedPeople}</h3>{blocked.map((d) => <div key={d.userId} className="friend-line"><strong>{d.displayName}</strong><button className="friend-button" type="button" onClick={() => void run(() => desktopAPI.friendsContact("unblock", d.userId))}>{m.friends.unblock}</button></div>)}</section>}
    </dialog>, document.body);
}
