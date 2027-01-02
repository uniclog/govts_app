import {memo, type ReactNode, useCallback, useEffect, useLayoutEffect, useReducer, useRef, useState} from "react";
import {createPortal} from "react-dom";
import {Icon} from "../../components/Icon";
import {avatarStyle} from "../../components/avatar";
import {errorText} from "../../locales";
import {useLocale} from "@client/locale";
import {chatLinkParts, openConfirmedLink, safeChatText} from "./chatLinks";
import {ChatStore, mergeRows, type ChatTarget} from "./chatStore";
import {desktopAPI, type ChatMessageDTO, type FileCapabilities} from "@client/api";
import {AttachmentCard, stageFiles, TransferQueue, useTransfers} from "./files";
import {EMOJI_GROUPS, isEmojiOnly, REACTION_EMOJI} from "./emoji";
import {EmojiPopover} from "./EmojiPopover";
import {PinnedMessages} from "./PinnedMessages";
import {friendsContext} from "./chatStore";
import {isContact} from "./friends";
import {InviteCard} from "./InviteCard";
import {MessageStatus} from "./MessageStatus";


function ignoreMiddleClick(event: {button: number; preventDefault: () => void}) {
    if (event.button === 1) event.preventDefault();
}

function ChatMessageText({text}: {text: string}) {
    return chatLinkParts(safeChatText(text)).map((part, index) => part.href
        ? <a key={index} href={part.href}
            onPointerDown={ignoreMiddleClick}
            onMouseDown={ignoreMiddleClick}
            onAuxClick={ignoreMiddleClick}
            onClick={(event) => { event.preventDefault(); if (event.button !== 0) return; openConfirmedLink(part.href!); }}>{part.text}</a>
        : <span key={index}>{part.text}</span>);
}

const resizeComposer = (input: HTMLTextAreaElement) => {
    input.style.height = "0px";
    const contentHeight = input.scrollHeight + input.offsetHeight - input.clientHeight;
    input.style.height = `${Math.max(32, Math.min(68, contentHeight))}px`;
    input.style.overflowY = contentHeight > 68 ? "auto" : "hidden";
};

const textEncoder = new TextEncoder();
const fullDate = (at: number, lang: string) => new Date(at).toLocaleString(lang, {day: "2-digit", month: "2-digit", year: "numeric", hour: "2-digit", minute: "2-digit"});

// The panel re-renders on every keystroke; a row only when its own props change.
const ChatMessageRow = memo(function ChatMessageRow({rowId, message, own, active, connected, context, menuOpen, pinned, canPin, highlighted, onReact, onPin, onOpenMenu, onOpenReactions, onCopy, onResend}: {
    rowId: string; message: ChatMessageDTO; own: boolean; active: boolean; connected: boolean; context: string; menuOpen: boolean; pinned: boolean; canPin: boolean; highlighted: boolean;
    onReact: (id: string, emoji: string) => void; onPin: (id: string) => void; onResend?: (id: string) => void; onOpenMenu?: (id: string, button: HTMLElement) => void; onOpenReactions?: (id: string, row: HTMLElement, point: {x: number; y: number}) => void; onCopy: (text: string) => Promise<boolean>;
}) {
    const {m, htmlLang} = useLocale();
    const [copied, setCopied] = useState(false);
    useEffect(() => {
        if (!copied) return;
        const timer = window.setTimeout(() => setCopied(false), 1500);
        return () => window.clearTimeout(timer);
    }, [copied]);
    const expiresAt = message.call?.state === "ringing" ? message.call.expires : undefined;
    const [, refreshCall] = useReducer((n: number) => n + 1, 0);
    useEffect(() => {
        if (!expiresAt || expiresAt <= Date.now()) return;
        const timer = window.setTimeout(refreshCall, expiresAt - Date.now());
        return () => window.clearTimeout(timer);
    }, [expiresAt]);
    if (message.call && !message.deleted) {
        const {state, expires} = message.call;
        const label = state === "ringing" ? expires <= Date.now() ? m.calls.missed : own ? m.calls.ringing : m.calls.incoming
            : m.calls[state as keyof typeof m.calls] || m.calls.title;
        return <article className="call-history" data-message-id={rowId}>
            <Icon name="hangup"/><span>{label}</span>
            <time title={fullDate(message.sentAtMs, htmlLang)} dateTime={new Date(message.sentAtMs).toISOString()}>
                {new Date(message.sentAtMs).toLocaleTimeString(htmlLang, {hour: "2-digit", minute: "2-digit"})}
            </time>
        </article>;
    }
    const canCopy = !message.deleted && !!message.text.trim();
    const invite = !message.deleted && isContact(message.text);
    const hasMenu = !!onOpenMenu && own && !message.deleted, hasPin = canPin && !message.deleted;
    return <article data-message-id={rowId} className={`chat-message ${own ? "own" : ""}${message.deleted ? " is-deleted" : ""}${highlighted ? " is-highlighted" : ""}`} onContextMenu={(event) => {
        // React also bubbles this from portals, such as the photo viewer with its own menu.
        if (message.call || message.deleted || !connected || !onOpenReactions || !event.currentTarget.contains(event.target as Node)) return;
        event.preventDefault();
        onOpenReactions(message.id, event.currentTarget, {x: event.clientX, y: event.clientY});
    }}>
        <span className="chat-author-avatar" style={avatarStyle(message.senderName)} aria-hidden="true">{message.senderName.slice(0, 1).toUpperCase()}</span>
        <div className="chat-message-body">
            <div className="chat-message-meta"><strong className="chat-message-author">{message.senderName}</strong><time title={fullDate(message.sentAtMs, htmlLang)} dateTime={new Date(message.sentAtMs).toISOString()}>{new Date(message.sentAtMs).toLocaleTimeString(htmlLang, {hour: "2-digit", minute: "2-digit"})}</time>{message.status && !message.deleted && !message.call && <MessageStatus status={message.status} onResend={onResend && (() => onResend(message.id))}/>}{message.deleted && <span className="chat-message-deleted">{m.chat.deleted}</span>}{pinned && !message.deleted && <span className="chat-message-pin" title={m.chat.pinned} aria-label={m.chat.pinned}><Icon name="pin"/></span>}</div>
            {invite && active && <InviteCard message={message} own={own} context={context}/>}
            {message.unknown && !message.deleted && <div className="chat-message-text"><em>{m.friends.unknown}</em></div>}
            {!message.deleted && !invite && message.text && <div className={`chat-message-text${!message.attachmentIds?.length && isEmojiOnly(message.text) ? " chat-emoji is-emoji-only" : ""}`}><ChatMessageText text={message.text}/></div>}
            {active && !message.deleted && message.attachmentIds?.map((id) => <AttachmentCard key={id} context={context} id={id}/>)}
            {!message.deleted && !!message.reactions?.length && <div className="chat-reactions" role="group" aria-label={m.chat.reactions}>
                {message.reactions.map((reaction) => <button key={reaction.emoji} className={`chat-reaction${reaction.mine ? " is-mine" : ""}`} type="button" aria-pressed={reaction.mine} disabled={!connected} aria-label={m.chat.reactionLabel(reaction.emoji, reaction.count)} title={m.chat.reactionLabel(reaction.emoji, reaction.count)} onClick={() => onReact(message.id, reaction.emoji)}><span className="chat-emoji" aria-hidden="true">{reaction.emoji}</span><span aria-hidden="true">{reaction.count}</span></button>)}
            </div>}
        </div>
        {(canCopy || hasPin || hasMenu) && <div className="chat-message-actions">
            {canCopy && <button className={`chat-message-copy-button${copied ? " is-copied" : ""}`} type="button" title={copied ? m.chat.copied : m.chat.copyText} aria-label={copied ? m.chat.copied : m.chat.copyText} onClick={() => void onCopy(safeChatText(message.text)).then(setCopied)}><Icon name={copied ? "check" : "copy"}/></button>}
            {hasPin && <button className={`chat-message-pin-button${pinned ? " is-pinned" : ""}`} type="button" title={pinned ? m.chat.unpin : m.chat.pin} aria-label={pinned ? m.chat.unpin : m.chat.pin} aria-pressed={pinned} onClick={() => onPin(message.id)}><Icon name="pin"/></button>}
            {hasMenu && <button className="chat-message-menu-button" type="button" title={m.chat.actions} aria-label={m.chat.actions} aria-haspopup="menu" aria-expanded={menuOpen} aria-controls={menuOpen ? "chat-message-actions" : undefined} onClick={(event) => onOpenMenu(message.id, event.currentTarget)}>⋯</button>}
        </div>}
    </article>;
});

export function ChatPanel({store, target, title, active, connected, online, localName, onBack, earlier, actions, contactHeader, footer}: {
    store: ChatStore; target: ChatTarget; title: string; active: boolean; connected: boolean; online?: boolean; localName: string;
    // Shown as a back arrow in a direct conversation opened from the list.
    onBack?: () => void;
    // The conversation with the same person on the voice server, shown as one with this one.
    earlier?: {store: ChatStore; target: ChatTarget};
    actions?: ReactNode;
    contactHeader?: ReactNode;
    // Takes the place of the composer.
    footer?: ReactNode;
}) {
    const {m, htmlLang} = useLocale();
    const tasks = useTransfers(store.context, connected, active);
    // Runs on every keystroke; the confirmed set can hold thousands of IDs and is not copied.
    const pendingIds = new Set(store.conversation(target).pending.flatMap((p) => p.attachmentIds ?? []));
    const pendingFiles = {has: (id: string) => store.confirmedAttachments.has(id) || pendingIds.has(id)};
    const uploads = tasks.filter((t) => t.direction === "upload" && t.target.kind === target.kind && t.target.id === target.id && t.state !== "done" && t.state !== "cancelled" && !pendingFiles.has(t.attachmentId));
    const ready = uploads.filter((t) => t.state === "ready");
    const [caps, setCaps] = useState<FileCapabilities>();
    const [fileError, setFileError] = useState("");
    const [menu, setMenu] = useState<{id: string; x: number; y: number}>();
    const [messageError, setMessageError] = useState("");
    const menuRef = useRef<HTMLDivElement>(null);
    const menuOrigin = useRef<HTMLElement | null>(null);
    // messageId is set for a reaction choice and absent for the composer panel.
    const [emojiPanel, setEmojiPanel] = useState<{anchor: HTMLElement; messageId?: string; point?: {x: number; y: number}}>();
    const closeEmojiPanel = useCallback(() => setEmojiPanel(undefined), []);
    const composerCaret = useRef<number | null>(null);
    useEffect(() => {setMenu(undefined); setEmojiPanel(undefined); setMessageError("");}, [target.kind, target.id, active, connected]);
    useEffect(() => {
        if (!menu) return;
        (menuRef.current?.querySelector<HTMLButtonElement>("button:not(:disabled)") ?? menuRef.current)?.focus({preventScroll: true});
        const outside = (event: PointerEvent) => {if (!menuRef.current?.contains(event.target as Node) && !menuOrigin.current?.contains(event.target as Node)) setMenu(undefined);};
        const close = () => setMenu(undefined);
        window.addEventListener("pointerdown", outside);
        window.addEventListener("resize", close);
        window.addEventListener("blur", close);
        document.addEventListener("scroll", close, true);
        return () => {window.removeEventListener("pointerdown", outside); window.removeEventListener("resize", close); window.removeEventListener("blur", close); document.removeEventListener("scroll", close, true);};
    }, [menu]);
    const [staging, setStaging] = useState(false);
    useEffect(() => {let disposed = false; setCaps(undefined); if (connected && active) void desktopAPI.fileCapabilities(store.context).then((c) => {if (!disposed) setCaps(c);}).catch(() => undefined); return () => {disposed = true;};}, [store.context, connected, active]);
    const addFiles = async (files: File[]) => {
        if (!caps?.uploadsEnabled || staging) return;
        if (uploads.length + files.length > caps.maxAttachments) {setFileError(m.files.limit); return;}
        setStaging(true); setFileError("");
        try {await stageFiles(store.context, target, files, caps.maxFileBytes);} catch(e) {setFileError(errorText(e, m));} finally {setStaging(false);}
    };
    const messageDate = (at: number) => fullDate(at, htmlLang);
    const [, refresh] = useReducer((n: number) => n + 1, 0);
    const history = useRef<HTMLDivElement>(null);
    const historyContent = useRef<HTMLDivElement>(null);
    const composer = useRef<HTMLTextAreaElement | null>(null);
    const atBottom = useRef(true);
    const previousHeight = useRef<number | null>(null);
    const previousAnchor = useRef<{id: string; top: number} | null>(null);
    const [newMessages, setNewMessages] = useState(false);
    const [visible, setVisible] = useState(document.visibilityState === "visible");
    useEffect(() => store.subscribe(refresh), [store]);
    useEffect(() => store.subscribeContent(refresh), [store]);
    useEffect(() => {
        if (!earlier) return;
        const offs = [earlier.store.subscribe(refresh), earlier.store.subscribeContent(refresh)];
        return () => { for (const off of offs) off(); };
    }, [earlier]);
    useEffect(() => {
        if (earlier && active && visible) return earlier.store.watch(earlier.target);
    }, [earlier, active, visible]);
    const reactEarlier = useCallback((id: string, emoji: string) => { if (earlier) void earlier.store.react(earlier.target, id, emoji); }, [earlier]);
    const resendMessage = useCallback((id: string) => void store.resend({kind: target.kind, id: target.id}, id), [store, target.kind, target.id]);
    const pinMessage = useCallback((id: string) => void store.pin({kind: target.kind, id: target.id}, id), [store, target.kind, target.id]);
    const reactToMessage = useCallback((id: string, emoji: string) => void store.react({kind: target.kind, id: target.id}, id, emoji), [store, target.kind, target.id]);
    const openMessageMenu = useCallback((id: string, button: HTMLElement) => {
        menuOrigin.current = button;
        const bounds = button.getBoundingClientRect();
        setMenu((current) => current?.id === id ? undefined : {id, x: Math.max(8, Math.min(bounds.right - 228, window.innerWidth - 236)), y: Math.max(8, bounds.bottom + 96 > window.innerHeight ? bounds.top - 88 : bounds.bottom + 4)});
    }, []);
    const openReactionPanel = useCallback((id: string, anchor: HTMLElement, point: {x: number; y: number}) => {
        setMenu(undefined);
        setEmojiPanel({anchor, messageId: id, point});
    }, []);
    useEffect(() => {
        const changed = () => setVisible(document.visibilityState === "visible");
        document.addEventListener("visibilitychange", changed);
        return () => document.removeEventListener("visibilitychange", changed);
    }, []);
    const c = store.conversation(target);
    const past = earlier?.store.conversation(earlier.target);
    const rows = mergeRows(c, past, store.context === friendsContext);
    const hasOlder = c.hasOlder || !!past?.hasOlder, loading = c.loading || !!past?.loading;
    const pastPending = !!past && !past.loaded && !past.error;
    const pins = store.pinsSupported ? c.pinned : [];
    const pinnedIds = new Set(pins);
    const canPin = connected && store.pinsSupported;
    const [highlighted, setHighlighted] = useState<string>();
    const revealing = useRef<string | null>(null);
    useEffect(() => {
        if (!highlighted) return;
        const timer = window.setTimeout(() => setHighlighted(undefined), 1800);
        return () => window.clearTimeout(timer);
    }, [highlighted]);
    const menuMessage = menu ? c.messages.find((message) => message.id === menu.id && !message.deleted) : undefined;
    useEffect(() => {if (menu && !menuMessage) setMenu(undefined);}, [menu, menuMessage]);
    const reactionMessage = emojiPanel?.messageId ? c.messages.find((message) => message.id === emojiPanel.messageId && !message.deleted) : undefined;
    useEffect(() => {if (emojiPanel?.messageId && !reactionMessage) setEmojiPanel(undefined);}, [emojiPanel, reactionMessage]);
    useLayoutEffect(() => {
        if (composerCaret.current === null) return;
        composer.current?.setSelectionRange(composerCaret.current, composerCaret.current);
        composerCaret.current = null;
    }, [c.draft]);
    const insertEmoji = (emoji: string) => {
        const input = composer.current;
        const start = input?.selectionStart ?? c.draft.length, end = input?.selectionEnd ?? c.draft.length;
        const draft = c.draft.slice(0, start) + emoji + c.draft.slice(end);
        // The store cuts an overlong draft at its tail, which would lose the user's text.
        if (textEncoder.encode(draft).length > 1000) return;
        composerCaret.current = start + emoji.length;
        store.setDraft(target, draft);
        if (c.draft !== draft) composerCaret.current = null;
    };
    const copyFailed = m.chat.copyFailed;
    const copyMessage = useCallback(async (text: string) => {
        setMessageError("");
        try {await navigator.clipboard.writeText(text); return true;} catch {setMessageError(copyFailed); return false;}
    }, [copyFailed]);
    useLayoutEffect(() => {
        if (!active || !composer.current) return;
        const input = composer.current;
        const resize = () => {
            resizeComposer(input);
            if (atBottom.current && history.current) history.current.scrollTop = history.current.scrollHeight;
        };
        resize();
        let width = input.clientWidth;
        const observer = new ResizeObserver(() => {
            if (input.clientWidth === width) return;
            width = input.clientWidth;
            resize();
        });
        observer.observe(input);
        return () => observer.disconnect();
    }, [c.draft, active]);
    const firstID = rows[0]?.key, lastID = rows[rows.length - 1]?.key;
    useLayoutEffect(() => {
        const node = history.current;
        const content = historyContent.current;
        if (!active || !node || !content) return;
        // Attachment metadata and decoded previews can resize existing messages
        // without changing their IDs. Keep following the end until the user scrolls up.
        const observer = new ResizeObserver(() => {
            if (atBottom.current && previousHeight.current === null) node.scrollTop = node.scrollHeight;
        });
        observer.observe(content);
        observer.observe(node);
        return () => observer.disconnect();
    }, [active]);
    useEffect(() => {
        if (!active || !connected || !visible) return;
        const unwatch = store.watch(target);
        if (!store.conversation(target).loaded) void store.sync(target, false, true);
        return unwatch;
    }, [store, target.kind, target.id, active, connected, visible]);
    useLayoutEffect(() => {
        if (!active || !history.current) return;
        if (previousHeight.current !== null && loading) return;
        if (previousHeight.current !== null) {
            const anchor = previousAnchor.current;
            const node = anchor ? history.current.querySelector<HTMLElement>(`[data-message-id="${anchor.id}"]`) : null;
            history.current.scrollTop += node && anchor ? node.getBoundingClientRect().top - anchor.top : history.current.scrollHeight - previousHeight.current;
            previousHeight.current = null;
            previousAnchor.current = null;
        } else if (atBottom.current) history.current.scrollTop = history.current.scrollHeight;
        else setNewMessages(true);
    }, [lastID, firstID, rows.length, c.pending.length, active]);
    // Runs after the scroll effect above, so a revealed message wins over following the end.
    useLayoutEffect(() => {
        const id = revealing.current, node = history.current;
        if (!id || !node || c.loading) return;
        const row = node.querySelector<HTMLElement>(`[data-message-id="${id}"]`);
        if (!row) return;
        revealing.current = null;
        row.scrollIntoView({block: "center"});
        atBottom.current = node.scrollHeight - node.scrollTop - node.clientHeight < 40;
        setNewMessages(false);
        setHighlighted(id);
    });
    const markRead = () => { void store.markRead(target); if (earlier) void earlier.store.markRead(earlier.target); };
    const pinUnavailable = m.chat.pinUnavailable;
    const revealMessage = useCallback(async (id: string) => {
        setMessageError("");
        revealing.current = id;
        const wasAtBottom = atBottom.current;
        atBottom.current = false;
        const shown = await store.reveal(target, id);
        if (!shown) {
            revealing.current = null;
            atBottom.current = wasAtBottom;
            const c = store.conversation(target);
            if (!c.loading && !c.error) setMessageError(pinUnavailable);
        }
        refresh();
    }, [store, target, pinUnavailable]);
    useEffect(() => {
        if (active && connected && visible && atBottom.current) markRead();
    }, [lastID, c.cursor, loading, active, connected, visible, store, target.id, target.kind, earlier]);
    const bytes = textEncoder.encode(c.draft).length;
    const valid = (c.draft.trim().length > 0 || ready.length > 0) && bytes <= 1000 && !c.draft.includes("\0") && ready.length === uploads.length && ready.length <= 4 && !staging;
    const send = () => { if (!connected || !valid) return; setEmojiPanel(undefined); void store.send(target, c.draft, undefined, ready.map((t) => t.attachmentId)); };
    const older = async () => {
        if (loading) return;
        previousHeight.current = history.current?.scrollHeight ?? null;
        const top = history.current?.getBoundingClientRect().top ?? 0;
        const anchor = [...(history.current?.querySelectorAll<HTMLElement>("[data-message-id]") ?? [])].find((node) => node.getBoundingClientRect().bottom > top);
        previousAnchor.current = anchor ? {id: anchor.dataset.messageId!, top: anchor.getBoundingClientRect().top} : null;
        // Messages of the friend come first: older ones of the server show under them.
        if (c.hasOlder || !earlier) await store.sync(target, true);
        else await earlier.store.sync(earlier.target, true);
        const now = mergeRows(c, past, store.context === friendsContext);
        // A failed/no-op load must not affect the next incoming message's scroll.
        if (firstID === now[0]?.key && lastID === now[now.length - 1]?.key) {
            previousHeight.current = null; previousAnchor.current = null;
        }
        refresh();
    };
    const canDropFiles = !footer && connected && !!caps?.uploadsEnabled;
    return <section className="chat-panel" aria-label={title}
        data-file-drop-target={canDropFiles ? "" : undefined} data-drop-hint={m.files.dropHint}
        onDragLeave={(e) => {if (!e.currentTarget.contains(e.relatedTarget as Node | null)) e.currentTarget.classList.remove("file-drop-target-active");}}
        onDragOver={(e) => {if (canDropFiles && e.dataTransfer.types.includes("Files")) e.preventDefault();}}
        onDrop={(e) => {e.preventDefault(); if (canDropFiles) void addFiles([...e.dataTransfer.files]);}}
        onPaste={(e) => {const files = [...e.clipboardData.files]; if(files.length && caps && canDropFiles) {e.preventDefault(); void addFiles(files);}}}>
        {target.kind === "direct" && <header className="chat-heading">{onBack && <button className="chat-back" type="button" aria-label={m.channels.backToDialogs} title={m.channels.backToDialogs} onClick={onBack}><Icon name="arrowLeft"/></button>}{contactHeader ?? <>
            <strong title={title}>{title}</strong>
            {online !== undefined && <span>{online ? m.chat.online : m.chat.offline}</span>}
            {actions}
        </>}</header>}
        {active && <PinnedMessages store={store} target={target} pinned={pins} connected={connected} onReveal={(id) => void revealMessage(id)} onCopy={copyMessage}/>}
        {c.error && <div className="chat-error" role="alert">{errorText(c.error, m)}<button onClick={() => void store.sync(target)} disabled={!connected || c.loading}>{m.chat.retry}</button></div>}
        {messageError && <div className="chat-error" role="alert">{messageError}</div>}
        <div ref={history} className="chat-history" aria-label={m.chat.history} onScroll={() => {
            const node = history.current;
            if (!node) return;
            atBottom.current = node.scrollHeight - node.scrollTop - node.clientHeight < 40;
            if (atBottom.current) {
                setNewMessages(false);
                if (active && connected && visible) markRead();
            }
            if (active && connected && node.scrollTop < 20 && node.scrollHeight > node.clientHeight && hasOlder && !loading) void older();
        }}>
            <div ref={historyContent} className="chat-history-content">
            {hasOlder && <button className="chat-older" disabled={!connected || loading} onClick={() => void older()}>{m.chat.older}</button>}
            {!c.loaded && <div className="chat-placeholder"><Icon name="chat"/><p>{c.loading ? m.chat.loading : connected ? m.chat.openToLoad : m.chat.waiting}</p></div>}
            {c.loaded && !rows.length && !pastPending && !c.pending.length && <div className="chat-placeholder">{m.chat.empty}</div>}
            {rows.map(({key, message, past}) => past && earlier ? <ChatMessageRow key={key} rowId={key} message={message} own={message.senderId === earlier.store.userId} active={active} connected={connected} context={earlier.store.context} menuOpen={false} pinned={false} canPin={false} highlighted={false} onReact={reactEarlier} onPin={pinMessage} onCopy={copyMessage}/> : <ChatMessageRow key={key} rowId={key} message={message} onResend={message.status === "failed" ? resendMessage : undefined} own={message.senderId === store.userId} active={active} connected={connected} context={store.context} menuOpen={menu?.id === message.id} pinned={pinnedIds.has(message.id)} canPin={canPin} highlighted={highlighted === message.id} onReact={reactToMessage} onPin={pinMessage} onOpenMenu={openMessageMenu} onOpenReactions={openReactionPanel} onCopy={copyMessage}/>)}
            {c.pending.map((p) => <article key={p.clientId} className="chat-message own pending">
                <time dateTime={new Date(p.sentAtMS).toISOString()}>{messageDate(p.sentAtMS)}</time>{" "}<strong>{localName}</strong>{": "}<ChatMessageText text={p.text}/>{" "}
                {p.attachmentIds?.length ? <span>📎 {p.attachmentIds.length}</span> : null}
                {p.state === "sending" ? <span className="chat-send-status" role="status" aria-label={m.chat.sending} title={m.chat.sending}>…</span> : <button disabled={!connected} title={errorText(p.error ?? "", m)} aria-label={m.chat.retrySend(errorText(p.error ?? "chat-send-failed", m))} onClick={() => void store.send(target, p.text, p)}>{m.chat.retry}</button>}
            </article>)}
            </div>
        </div>
        {(newMessages || c.olderWindow || c.newMessages) && <button className="chat-new" disabled={!connected || c.loading} onClick={async () => {
            atBottom.current = true;
            if (c.olderWindow) await store.latest(target);
            if (history.current) history.current.scrollTop = history.current.scrollHeight;
            atBottom.current = true; setNewMessages(false);
            if (active && connected && visible) void store.markRead(target);
        }}>{m.chat.jump}</button>}
        {footer ?? <div className="chat-compose-area">
        {active && <TransferQueue context={store.context} tasks={tasks.filter((task) => task.direction !== "upload" || !pendingFiles.has(task.attachmentId))} report={setFileError}/>}
        {staging && <small className="chat-file-staging" role="status">{m.files.preparing}</small>}
        {fileError && <div className="chat-error" role="alert">{fileError}</div>}
        <div className={`chat-composer${caps?.uploadsEnabled ? " has-attachments" : ""}`}>
            {caps?.uploadsEnabled && <button className="chat-attach-button" type="button" aria-label={m.files.attach} title={`${m.files.attach}\n${m.files.originalMetadata}`} disabled={!connected || staging || uploads.length >= caps.maxAttachments} onClick={() => {setFileError(""); void desktopAPI.filePick(store.context, target.kind, target.id).catch((e) => setFileError(errorText(e, m)));}}><Icon name="attachment"/></button>}
            <div className={`chat-input${bytes >= 800 ? " has-counter" : ""}`}>
            <textarea ref={composer} rows={1} maxLength={1000} aria-label={m.chat.message} title={m.chat.composerHint} value={c.draft}
                onChange={(event) => store.setDraft(target, event.target.value)}
                onKeyDown={(event) => { if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing && event.keyCode !== 229) { event.preventDefault(); send(); } }}/>
            {/* Native placeholders lose their ellipsis while the field holds focus. */}
            {!c.draft && <span className="chat-input-placeholder" aria-hidden="true">{connected ? m.chat.placeholder : m.chat.draftWaiting}</span>}
            {bytes >= 800 && <small className={bytes > 1000 ? "is-over-limit" : ""} title={m.chat.bytes}>{bytes}/1000</small>}
            <button className="chat-emoji-button" type="button" title={m.chat.emoji} aria-label={m.chat.emoji} aria-haspopup="dialog" aria-expanded={!!emojiPanel && !emojiPanel.messageId} onClick={(event) => {
                const anchor = event.currentTarget;
                setEmojiPanel((current) => current && !current.messageId ? undefined : {anchor});
            }}><Icon name="smile"/></button>
            </div>
            <button className="chat-send-button" disabled={!connected || !valid} type="button" title={m.chat.send} aria-label={m.chat.send} onClick={send}><Icon name="send"/></button>
        </div>
        </div>}
        {emojiPanel && !emojiPanel.messageId && active && <EmojiPopover anchor={emojiPanel.anchor} label={m.chat.emoji} className="is-composer" closeOnScroll={false} onClose={closeEmojiPanel}>
            {EMOJI_GROUPS.map((group) => <section key={group.id} className="chat-emoji-group" aria-label={m.chat.emojiGroups[group.id]}>
                <h4>{m.chat.emojiGroups[group.id]}</h4>
                <div>{group.emoji.map((emoji) => <button key={emoji} className="chat-emoji" type="button" onClick={(event) => {
                    insertEmoji(emoji);
                    // Mouse users keep typing; keyboard users keep moving through the panel.
                    if (event.detail > 0) composer.current?.focus({preventScroll: true});
                }}>{emoji}</button>)}</div>
            </section>)}
        </EmojiPopover>}
        {emojiPanel?.messageId && reactionMessage && active && <EmojiPopover anchor={emojiPanel.anchor} label={m.chat.addReaction} point={emojiPanel.point} className="is-reaction" closeOnScroll onClose={closeEmojiPanel}>
            {REACTION_EMOJI.map((emoji) => {
                const mine = !!reactionMessage.reactions?.some((reaction) => reaction.emoji === emoji && reaction.mine);
                return <button key={emoji} className={`chat-emoji${mine ? " is-mine" : ""}`} type="button" aria-pressed={mine} onClick={() => {
                    void store.react(target, reactionMessage.id, emoji);
                    setEmojiPanel(undefined);
                }}>{emoji}</button>;
            })}
        </EmojiPopover>}
        {menu && menuMessage && active && createPortal(<div ref={menuRef} id="chat-message-actions" tabIndex={-1} className="chat-context-menu" role="menu" aria-label={m.chat.actions} style={{left: menu.x, top: menu.y}} onKeyDown={(event) => {
            if (event.key === "Escape" || event.key === "Tab") {event.preventDefault(); setMenu(undefined); menuOrigin.current?.focus();}
            if (event.key === "ArrowDown" || event.key === "ArrowUp") {event.preventDefault(); const buttons = [...(menuRef.current?.querySelectorAll<HTMLButtonElement>("button:not(:disabled)") ?? [])]; const current = buttons.indexOf(document.activeElement as HTMLButtonElement); buttons[(current + (event.key === "ArrowDown" ? 1 : buttons.length - 1)) % buttons.length]?.focus();}
        }}>
            {menuMessage.senderId === store.userId && <button className="is-danger" type="button" role="menuitem" disabled={!connected} onClick={() => {void store.remove(target, menu.id); setMenu(undefined); menuOrigin.current?.focus();}}>{store.context === friendsContext ? m.friends.deleteHere : m.chat.deleteMessage}</button>}
        </div>, document.body)}
    </section>;
}
