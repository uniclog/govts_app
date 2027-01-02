import {createContext, useCallback, useContext, useEffect, useMemo, useReducer, useRef, useState} from "react";
import {desktopAPI, type ChatDialogDTO, type ChatMessageDTO, type FriendsView} from "@client/api";
import {ChatStore, friendsContext} from "./chatStore";
import {channelNotificationScope} from "./channelNotifications";

// A person has one conversation. A friend is known by the contact; userId is
// the account on the current voice server, "" if the person has none there.
export type Person = {contact: string; userId: string; name: string};

export const isContact = (text: string) => /^sono:[a-z2-7]{40,80}$/i.test(text.trim());

// A reply must follow a confirmed invitation in this account's server history.
const invitedKey = "sonoryx.friendInviteMessages";
function invites(): [string, string][] {
    try {
        const saved = JSON.parse(localStorage.getItem(invitedKey) ?? "[]");
        return Array.isArray(saved) ? saved.filter((entry) => Array.isArray(entry) && typeof entry[0] === "string"
            && typeof entry[1] === "string" && /^\d+$/.test(entry[1])) : [];
    } catch { return []; }
}
export function setInvited(scope: string, userId: string, messageId?: string) {
    const key = `${scope}|${userId}`;
    const rest = invites().filter(([other]) => other !== key);
    try {
        localStorage.setItem(invitedKey, JSON.stringify(messageId ? [...rest, [key, messageId]].slice(-256) : rest));
        return true;
    } catch { return false; }
}
export function isInvited(scope: string, userId: string, replyId: string) {
    const sent = invites().find(([key]) => key === `${scope}|${userId}`)?.[1];
    return !!sent && /^\d+$/.test(replyId) && BigInt(replyId) > BigInt(sent);
}

// Several replies can render together. Consume the invitation before the first
// asynchronous contact update so only one card can accept automatically.
export function takeInvitation(scope: string, userId: string, replyId: string) {
    return isInvited(scope, userId, replyId) && setInvited(scope, userId);
}

// Accounts of voice servers whose owners became friends by an invitation there,
// "<scope>|<user id>" to contact. A server itself knows only those who get
// their messages through it.
const accountsKey = "sonoryx.friendAccounts";
function savedAccounts(): [string, string][] {
    try {
        const saved = JSON.parse(localStorage.getItem(accountsKey) ?? "[]");
        return Array.isArray(saved) ? saved.filter((entry) => Array.isArray(entry) && typeof entry[0] === "string" && typeof entry[1] === "string") : [];
    } catch { return []; }
}
function saveAccount(scope: string, userId: string, contact: string) {
    const key = `${scope}|${userId}`;
    try { localStorage.setItem(accountsKey, JSON.stringify([...savedAccounts().filter(([other]) => other !== key), [key, contact]].slice(-512))); } catch { /* The person then has two rows. */ }
}
function accountsOf(scope: string): Record<string, string> {
    return Object.fromEntries(savedAccounts().filter(([key]) => key.startsWith(`${scope}|`)).map(([key, contact]) => [key.slice(scope.length + 1), contact]));
}

export type Friends = {
    view?: FriendsView;
    store: ChatStore | null;
    // The chat of the voice server and its accounts that are friends: account ID to contact.
    server: ChatStore | null;
    links: Record<string, string>;
    dialog: (contact: string) => ChatDialogDTO | undefined;
    reload: () => Promise<void>;
    newKey?: (contact: string) => Promise<void>;
    invite: (userId: string) => Promise<void>;
    // Adds the person who sent an invitation; userId is "" outside the voice server's chat.
    accept: (contact: string, name: string, userId: string, isReply: boolean) => Promise<void>;
};

export const FriendsContext = createContext<Friends | null>(null);
export const useFriendsContext = () => useContext(FriendsContext);
const createKey: ((contact: string) => Promise<FriendsView>) | undefined = desktopAPI.friendsNewKey;

export function useFriends(server: ChatStore | null, connected: boolean, onMessages: (messages: ChatMessageDTO[], store: ChatStore) => void): Friends {
    const [view, setView] = useState<FriendsView>();
    const [store, setStore] = useState<ChatStore | null>(null);
    const [links, setLinks] = useState<Record<string, string>>({});
    const [, refresh] = useReducer((n: number) => n + 1, 0);
    const handler = useRef(onMessages);
    handler.current = onMessages;
    const revision = useRef(0);
    const reload = useCallback(async () => {
        const request = ++revision.current;
        try {
            const next = await desktopAPI.friends();
            if (request === revision.current) setView(next);
        } catch { /* The next event asks again. */ }
    }, []);
    const newKey = useCallback(async (contact: string) => {
        const next = await createKey!(contact);
        revision.current++;
        setView(next);
        setLinks({});
        // Invitations and account links belonged to the previous account.
        try {
            localStorage.removeItem(invitedKey);
            localStorage.removeItem(accountsKey);
            localStorage.removeItem("sonoryx.updateDrafts:" + friendsContext);
        } catch { /* Storage is optional. */ }
    }, []);
    useEffect(() => {
        void reload();
        return desktopAPI.onFriendsChanged((kind) => { if (kind === "state") void reload(); });
    }, [reload]);
    const contact = view?.available ? view.contact : "";
    useEffect(() => {
        if (!contact) return;
        const next = new ChatStore(friendsContext, contact);
        next.setMessageReceivedHandler((messages) => handler.current(messages, next));
        next.setConnected(true);
        setStore(next);
        const offChanges = desktopAPI.onFriendsChanged((kind) => { if (kind !== "state" && kind !== "files") next.changed(); });
        const offStore = next.subscribe(refresh);
        next.changed();
        return () => { offChanges(); offStore(); next.dispose(); setStore(null); };
    }, [contact]);

    const known = store?.dialogs.filter((d) => d.state === "friend").map((d) => d.userId).sort().join() ?? "";
    const serverContext = server?.context ?? "";
    useEffect(() => {
        if (!connected || !serverContext || !known) { setLinks({}); return; }
        let active = true, timer = 0;
        const invited = accountsOf(channelNotificationScope(serverContext));
        setLinks(invited);
        // A new account of a friend appears later, so the list is read again from time to time.
        const read = () => void desktopAPI.friendsOnServer(serverContext).then((next) => { if (active) setLinks({...invited, ...next}); }).catch(() => undefined)
            .finally(() => { if (active) timer = window.setTimeout(read, 60_000); });
        read();
        return () => { active = false; window.clearTimeout(timer); };
    }, [connected, serverContext, known]);

    const invite = useCallback(async (userId: string) => {
        if (!server || !contact) return;
        const sent = await server.send({kind: "direct", id: userId}, contact);
        if (sent) setInvited(channelNotificationScope(server.context), userId, sent);
    }, [server, contact]);
    const accept = useCallback(async (other: string, name: string, userId: string, isReply: boolean) => {
        const scope = server ? channelNotificationScope(server.context) : "";
        await desktopAPI.friendsContact("add", other, name);
        store?.changed();
        if (!server || !userId) return;
        // The answer to an invitation carries the own contact; an answer needs no other.
        saveAccount(scope, userId, other);
        if (!isReply) await server.send({kind: "direct", id: userId}, contact);
    }, [server, store, contact]);
    const dialogs = store?.dialogs;
    const dialog = useCallback((id: string) => dialogs?.find((d) => d.userId === id), [dialogs]);
    return useMemo(() => ({view, store, server, links, dialog, reload, newKey: createKey ? newKey : undefined, invite, accept}), [view, store, server, links, dialog, reload, newKey, invite, accept]);
}

// The other side's name is not known to be true, so a long one is cut by the styles only.
export function personOf(friends: Friends | null, userId: string, name: string): Person {
    const contact = friends?.links[userId] ?? "";
    const known = contact ? friends?.dialog(contact) : undefined;
    return known?.state === "friend" ? {contact, userId, name: known.displayName} : {contact: "", userId, name};
}
