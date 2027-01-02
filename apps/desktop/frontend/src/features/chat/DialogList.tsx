import {useEffect, useState, type ReactNode} from "react";
import {Icon} from "../../components/Icon";
import {avatarStyle} from "../../components/avatar";
import {errorText} from "../../locales";
import {useLocale} from "@client/locale";
import type {ChatDialogDTO, ParticipantDTO} from "@client/api";
import type {ChatStore} from "./chatStore";
import {isContact, type Friends, type Person} from "./friends";
import {MessageStatus} from "./MessageStatus";
import {safeChatText} from "./chatLinks";

type Row = Person & {key: string; online: boolean; unread: number; request: boolean; last?: ChatDialogDTO["last"]};

function shortTime(at: number, lang: string): string {
    const date = new Date(at);
    return date.toDateString() === new Date().toDateString()
        ? date.toLocaleTimeString(lang, {hour: "2-digit", minute: "2-digit"})
        : date.toLocaleDateString(lang, {day: "2-digit", month: "2-digit"});
}

// Friends, and on a voice server also everyone the account has written with
// there. A friend who is there too has one row.
export function DialogList({friends, server, participants, active, connected, actions, children, onOpen}: {
    friends: Friends; server: ChatStore | null; participants: ParticipantDTO[]; active: boolean; connected: boolean;
    actions?: ReactNode; children?: ReactNode;
    onOpen: (person: Person) => void;
}) {
    const {m, htmlLang} = useLocale();
    const [query, setQuery] = useState("");
    useEffect(() => {
        if (active && connected) void server?.refreshDialogs();
    }, [server, active, connected]);
    const online = new Map(participants.filter((p) => p.userId && p.userId !== "0").map((p) => [p.userId!, p.displayName]));
    const there = new Map(Object.entries(friends.links).map(([userId, contact]) => [contact, userId]));
    const serverDialogs = (server?.dialogs ?? []).filter((d) => d.userId !== server!.userId);
    const rows: Row[] = [];
    const joined = new Set<string>();
    for (const d of friends.store?.dialogs ?? []) {
        if (d.state === "blocked") continue;
        const userId = d.state === "friend" ? there.get(d.userId) ?? "" : "";
        if (userId) joined.add(userId);
        rows.push({key: d.userId, contact: d.userId, userId, name: d.displayName, online: online.has(userId), request: d.state === "request", last: d.last ?? undefined,
            unread: d.unread + (serverDialogs.find((other) => other.userId === userId)?.unread ?? 0)});
    }
    for (const d of serverDialogs) if (!joined.has(d.userId)) {
        rows.push({key: `account:${d.userId}`, contact: "", userId: d.userId, name: online.get(d.userId) ?? d.displayName, online: online.has(d.userId), request: false, unread: d.unread});
    }
    // Both lists come newest first; what waits for an answer goes to the top.
    rows.sort((a, b) => Number(b.request) - Number(a.request) || Number(b.unread > 0) - Number(a.unread > 0));
    const needle = query.trim().toLocaleLowerCase();
    const shown = rows.filter((row) => !needle || row.name.toLocaleLowerCase().includes(needle));
    const loaded = (!friends.store || friends.store.dialogsLoaded) && (!server || server.dialogsLoaded);
    const preview = (row: Row) => {
        if (row.request) return m.friends.request;
        if (!row.last) return row.userId ? (row.online ? m.chat.online : m.chat.offline) : "";
        const mine = row.last.senderId === friends.store?.userId;
        const text = row.last.call ? m.calls.title : isContact(row.last.text) ? m.friends.invite : safeChatText(row.last.text).replace(/\s+/g, " ").trim() || (row.last.attachmentIds?.length ? m.friends.file : "");
        return `${mine ? m.friends.you : ""}${text}`;
    };
    return <section className="dialog-list" aria-label={m.friends.title}>
        <div className="dialog-tools">
            {rows.length > 0 && <label className="dialog-search"><Icon name="search"/><input type="search" value={query} onChange={(event) => setQuery(event.target.value)} placeholder={m.channels.dialogSearch} aria-label={m.channels.dialogSearch}/></label>}
            {actions}
        </div>
        {children}
        {server?.dialogError && <div className="chat-error" role="alert">{errorText(server.dialogError, m)}<button onClick={() => void server.refreshDialogs()} disabled={!connected}>{m.chat.retry}</button></div>}
        <div className="dialog-items" role="list">
            {shown.map((row) => <div role="listitem" key={row.key}>
                <button type="button" className={`dialog-item${row.unread ? " has-unread" : ""}`} title={row.name} onClick={() => onOpen({contact: row.contact, userId: row.userId, name: row.name})}
                        aria-label={`${row.name}. ${preview(row)}${row.unread ? `, ${m.friends.unread(row.unread)}` : ""}`}>
                    <span className={`dialog-avatar${row.online ? " is-online" : ""}`} style={avatarStyle(row.name)} aria-hidden="true">{row.name.slice(0, 1).toUpperCase()}</span>
                    <span className="dialog-text" aria-hidden="true"><strong>{row.name}</strong><small>{preview(row)}</small></span>
                    <span className="dialog-side" aria-hidden="true">
                        {row.last && !row.request && <time>{shortTime(row.last.sentAtMs, htmlLang)}</time>}
                        {row.unread > 0 ? <span className="count-badge">{row.unread > 999 ? "999+" : row.unread}</span> : row.last?.status && <MessageStatus status={row.last.status}/>}
                    </span>
                </button>
            </div>)}
        </div>
        {!rows.length && !server?.dialogError && !children && <div className="chat-placeholder">
            <Icon name="chat"/>
            {loaded ? <><h3>{m.friends.empty}</h3><p>{m.friends.emptyHint}</p></> : <p>{m.channels.dialogsLoading}</p>}
        </div>}
        {rows.length > 0 && !shown.length && <p className="dialog-none">{m.channels.dialogsNoMatch}</p>}
    </section>;
}
