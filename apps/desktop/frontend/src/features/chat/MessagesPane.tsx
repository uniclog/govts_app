import {useEffect, useMemo, useRef, useState} from "react";
import {createPortal} from "react-dom";
import {desktopAPI, type ParticipantDTO} from "@client/api";
import {Icon} from "../../components/Icon";
import {errorText} from "../../locales";
import {useLocale} from "@client/locale";
import {ChatPanel} from "./ChatPanel";
import type {ChatTarget} from "./chatStore";
import {DialogList} from "./DialogList";
import {personOf, type Friends, type Person} from "./friends";
import {FriendsDialog, KeyConfirmation, ServerChoice} from "./FriendsDialog";
import {avatarStyle} from "../../components/avatar";

const callAPI: {open: (contact: string) => Promise<void>} | undefined = desktopAPI.friendCalls;

// All conversations of the user, before joining a voice server and on it.
export function MessagesPane({friends, participants, active, connected, localName, person: chosen, onPerson}: {
    friends: Friends; participants: ParticipantDTO[]; active: boolean;
    // connected is about the voice server; friends need none.
    connected: boolean; localName: string; person: Person | null; onPerson: (person: Person | null) => void;
}) {
    const {m} = useLocale();
    const [managing, setManaging] = useState<"friends" | "servers">();
    const [confirm, setConfirm] = useState<"takeOver" | "newKey">();
    const [error, setError] = useState("");
    // Somebody of the server may have become a friend while the chat is open.
    const person = chosen && !chosen.contact ? personOf(friends, chosen.userId, chosen.name) : chosen;
    const dialog = person?.contact ? friends.dialog(person.contact) : undefined;
    const gone = !!person?.contact && !!friends.store?.dialogsLoaded && (!dialog || dialog.state === "blocked");
    useEffect(() => { if (gone) onPerson(null); }, [gone, onPerson]);
    const userId = person?.contact ? Object.entries(friends.links).find(([, contact]) => contact === person.contact)?.[0] ?? "" : person?.userId ?? "";
    const target = useMemo<ChatTarget>(() => ({kind: "direct", id: person?.contact || userId}), [person?.contact, userId]);
    const earlier = useMemo(() => person?.contact && userId && friends.server && connected ? {store: friends.server, target: {kind: "direct", id: userId} as ChatTarget} : undefined, [person?.contact, userId, friends.server, connected]);
    const run = async (operation: () => Promise<unknown>) => {
        setError("");
        try { await operation(); friends.store?.changed(); } catch (e) { setError(errorText(e, m)); }
    };
    const view = friends.view;
    const ready = !!view?.available && view.servers.some((server) => server.chosen);
    const store = person?.contact ? friends.store : friends.server;
    const online = !!userId && participants.some((p) => p.userId === userId);
    const confirmKey = async () => {
        if (confirm === "newKey") {
            await friends.newKey!(view!.contact);
            setManaging("friends");
        } else {
            await desktopAPI.friendsTakeOver();
            await friends.reload();
        }
    };
    const invitable = !!person && !person.contact && !!view?.available;
    return <>
        {error && <div className="chat-error" role="alert">{error}<button onClick={() => setError("")}>{m.friends.close}</button></div>}
        {person && store && !gone ? <ChatPanel key={`${store.context}:${target.id}`} store={store} target={target} earlier={earlier} localName={localName}
                title={dialog?.displayName ?? participants.find((p) => p.userId === userId)?.displayName ?? person.name}
                online={userId ? online : undefined} active={active} connected={person.contact ? true : connected} onBack={() => onPerson(null)}
                contactHeader={dialog?.state === "friend" ? <FriendMenu online={userId ? online : undefined} disabled={!ready || !!view?.replaced} key={person.contact} contact={person.contact} name={dialog.displayName} run={run} onRemoved={() => friends.store?.forgetContact(person.contact)} onRenamed={() => void friends.store?.latest(target)}/> : undefined}
                actions={invitable ? <button className="chat-back" type="button" title={m.friends.addShort} aria-label={m.friends.addShort} disabled={!connected} onClick={() => ready ? void run(() => friends.invite(userId)) : setManaging("servers")}><Icon name="userPlus"/></button> : undefined}
                footer={dialog?.state === "request" ? <div className="friend-request">
                    <strong>{m.friends.requestFrom(dialog.displayName)}</strong><small>{m.friends.requestHint}</small>
                    <div><button className="friend-button is-primary" type="button" onClick={() => void run(() => desktopAPI.friendsContact("add", person.contact))}>{m.friends.accept}</button>
                        <button className="friend-button" type="button" onClick={() => void run(async () => { await desktopAPI.friendsContact("remove", person.contact); friends.store?.forgetContact(person.contact); })}>{m.friends.decline}</button>
                        <button className="friend-button is-danger" type="button" onClick={() => void run(() => desktopAPI.friendsContact("block", person.contact))}>{m.friends.block}</button></div>
                </div> : undefined}/>
            : <DialogList friends={friends} server={connected ? friends.server : null} participants={participants} active={active} connected={connected} onOpen={onPerson}
                actions={view?.available && <>
                    <button className="friend-tool" type="button" title={m.friends.choose} aria-label={m.friends.choose} onClick={() => setManaging("servers")}><Icon name="server"/></button>
                    <button className="friend-tool" type="button" title={m.friends.manage} aria-label={m.friends.manage} onClick={() => setManaging("friends")}><Icon name="userPlus"/></button>
                </>}>
                {view?.replaced ? <div className="friend-notice" role="status">
                    <span>{m.friends.replaced}</span>
                    <div className="friend-key-actions">
                        <button className="friend-button is-primary" type="button" onClick={() => setConfirm("takeOver")}>{m.friends.takeOver}</button>
                        {friends.newKey && <button type="button" className="friend-button" onClick={() => setConfirm("newKey")}>{m.friends.newKey}</button>}
                    </div>
                </div>
                    : view && !view.available ? <div className="friend-notice" role="alert">{errorText(view.error, m)}</div>
                    : view && !ready && !(connected && friends.server?.dialogs.length) ? <ServerChoice view={view} onChanged={friends.reload}/> : null}
            </DialogList>}
        {confirm && view && <KeyConfirmation action={confirm} onConfirm={confirmKey} onClose={() => setConfirm(undefined)}/>}
        {managing && view && <FriendsDialog friends={friends} view={view} serversOnly={managing === "servers"} onClose={() => setManaging(undefined)}/>}
    </>;
}

function FriendMenu({contact, name, disabled, online, run, onRemoved, onRenamed}: {online?: boolean; disabled: boolean; contact: string; name: string; run: (operation: () => Promise<unknown>) => Promise<void>; onRemoved: () => void; onRenamed: () => void}) {
    const {m} = useLocale();
    const [open, setOpen] = useState<{x: number; y: number}>();
    const [asking, setAsking] = useState<"rename" | "remove" | "block">();
    const [draft, setDraft] = useState(name);
    const heading = useRef<HTMLButtonElement>(null);
    const button = useRef<HTMLButtonElement>(null), menu = useRef<HTMLDivElement>(null), dialog = useRef<HTMLDialogElement>(null);
    useEffect(() => {
        if (!open) return;
        menu.current?.querySelector<HTMLButtonElement>("button:not(:disabled)")?.focus();
        const outside = (event: Event) => { if (!menu.current?.contains(event.target as Node) && !button.current?.contains(event.target as Node) && !heading.current?.contains(event.target as Node)) setOpen(undefined); };
        const close = () => setOpen(undefined);
        window.addEventListener("pointerdown", outside); window.addEventListener("resize", close); window.addEventListener("blur", close);
        return () => { window.removeEventListener("pointerdown", outside); window.removeEventListener("resize", close); window.removeEventListener("blur", close); };
    }, [open]);
    useEffect(() => { if (asking) dialog.current?.showModal(); }, [asking]);
    const ask = (action: "rename" | "remove" | "block") => { setOpen(undefined); setDraft(name); setAsking(action); };
    const toggle = () => {
        const box = button.current!.getBoundingClientRect();
        setOpen(open ? undefined : {x: Math.max(8, box.right - 280), y: box.bottom + 4});
    };
    return <>
        <button ref={heading} className="contact-heading" type="button" title={name} aria-haspopup="menu" aria-expanded={!!open} onClick={toggle}>
            <strong>{name}</strong>
        </button>
        {online !== undefined && <span>{online ? m.chat.online : m.chat.offline}</span>}
        {callAPI && <button type="button" className="friend-button is-primary call-button" disabled={disabled}
            onClick={() => void run(() => callAPI.open(contact))}>
            <Icon name="hangup"/>{m.calls.start}
        </button>}
        <button ref={button} className="chat-back" type="button" title={m.friends.actions} aria-label={m.friends.actions}
            aria-haspopup="menu" aria-expanded={!!open} onClick={toggle}><Icon name="more"/></button>
        {open && createPortal(<div ref={menu} className="chat-context-menu contact-card" role="menu" aria-label={m.friends.actions} style={{left: open.x, top: open.y}} onKeyDown={(event) => {
            if (event.key === "Escape" || event.key === "Tab") { event.preventDefault(); setOpen(undefined); button.current?.focus(); }
            if (event.key === "ArrowDown" || event.key === "ArrowUp") {
                event.preventDefault();
                const items = [...event.currentTarget.querySelectorAll<HTMLButtonElement>("button:not(:disabled)")], at = items.indexOf(document.activeElement as HTMLButtonElement);
                items[(at + (event.key === "ArrowDown" ? 1 : items.length - 1)) % items.length].focus();
            }
        }}>
            <div className="contact-card-header">
                <span className="dialog-avatar" style={avatarStyle(name)} aria-hidden="true">{name.slice(0, 1).toUpperCase()}</span>
                <strong title={name}>{name}</strong>
            </div>
            <button type="button" role="menuitem" onClick={() => ask("rename")}>{m.friends.rename}</button>
            <button type="button" role="menuitem" onClick={() => ask("block")}>{m.friends.block}</button>
            <button type="button" role="menuitem" className="is-danger" onClick={() => ask("remove")}>{m.friends.remove}</button>
        </div>, document.body)}
        {asking && createPortal(<dialog ref={dialog} className="link-confirm" onClose={() => { setAsking(undefined); button.current?.focus(); }}>
            <form className="friend-form" onSubmit={(event) => {
                event.preventDefault();
                dialog.current?.close();
                void run(async () => {
                    await desktopAPI.friendsContact(asking, contact, draft);
                    if (asking === "rename") onRenamed();
                    if (asking === "remove") onRemoved();
                });
            }}>
                <h2>{asking === "rename" ? m.friends.rename : asking === "block" ? `${m.friends.block}: ${name}?` : `${m.friends.remove}?`}</h2>
                {asking === "rename" && <input autoFocus value={draft} maxLength={32} aria-label={m.friends.name} onChange={(event) => setDraft(event.target.value)}/>}
                {asking === "remove" && <p>{m.friends.removeText(name)}</p>}
                <div className="screen-dialog-actions"><button type="button" onClick={() => dialog.current?.close()}>{m.friends.cancel}</button>
                    <button className="primary-button" type="submit" disabled={asking === "rename" && !draft.trim()}>{asking === "rename" ? m.friends.save : asking === "block" ? m.friends.block : m.friends.remove}</button></div>
            </form>
        </dialog>, document.body)}
    </>;
}
