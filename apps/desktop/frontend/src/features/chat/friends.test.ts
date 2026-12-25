import {afterEach, beforeEach, describe, expect, it, vi} from "vitest";
import {desktopAPI, type ChatMessageDTO, type ChatPageDTO, type ChatRequestDTO} from "../../api";
import {ChatStore, friendsContext, mergeRows, type ChatTarget} from "./chatStore";
import {isContact, isInvited, personOf, setInvited, takeInvitation, type Friends} from "./friends";

vi.mock("../../api", () => ({desktopAPI: {chat: vi.fn(), fileQueue: vi.fn().mockResolvedValue([])}}));
const contact = `sono:${"a".repeat(56)}`;
const bob: ChatTarget = {kind: "direct", id: contact};
const message = (id: number, sentAtMs: number, extra: Partial<ChatMessageDTO> = {}): ChatMessageDTO => ({
    deleted: false, revision: "0", id: String(id), senderId: contact, recipientId: "me", channelId: "0", clientId: `client-${id}`, senderName: "bob", text: "", sentAtMs, ...extra,
});
const page = (extra: Partial<ChatPageDTO> = {}): ChatPageDTO => ({userId: "me", latestId: "0", readId: "0", cursor: "0", unread: 0, hasMore: false, messages: [], dialogs: [], ...extra});
const dialog = (userId: string, state: "friend" | "blocked" = "friend") => ({userId, displayName: "bob", latestId: "1", readId: "0", unread: 0, state});
const chat = vi.mocked(desktopAPI.chat as (request: ChatRequestDTO) => Promise<ChatPageDTO>);
let store: ChatStore;
beforeEach(() => {
    vi.useFakeTimers();
    const saved = new Map<string, string>();
    vi.stubGlobal("localStorage", {getItem: (key: string) => saved.get(key) ?? null, setItem: (key: string, value: string) => saved.set(key, value)});
    vi.stubGlobal("window", {setInterval: vi.fn(() => 1), clearInterval: vi.fn(), setTimeout: globalThis.setTimeout, clearTimeout: globalThis.clearTimeout});
    chat.mockReset(); chat.mockResolvedValue(page());
    store = new ChatStore(friendsContext, "me"); store.setConnected(true);
});
afterEach(() => { store.dispose(); vi.useRealTimers(); vi.unstubAllGlobals(); });

describe("the chat of friends", () => {
    it("does not wait between requests", async () => {
        await store.refreshDialogs(); await store.sync(bob); await store.sync(bob);
        expect(chat.mock.calls.length).toBeGreaterThan(3); // time has not moved
    });
    it("keeps all contacts when the server sends a complete list", async () => {
        chat.mockResolvedValueOnce(page({dialogs: Array.from({length: 300}, (_, i) => dialog(String(i)))}));
        await store.refreshDialogs();
        expect(store.dialogs).toHaveLength(300);
    });
    it("displays late deliveries by time while advancing the arrival cursor", async () => {
        chat.mockResolvedValueOnce(page()).mockResolvedValueOnce(page({messages: [message(1, 200)]}));
        await store.sync(bob);
        chat.mockResolvedValueOnce(page({messages: [message(2, 100)], cursor: "2"}));
        await store.sync(bob);
        const c = store.conversation(bob);
        expect(mergeRows(c, undefined, true).map((r) => r.key)).toEqual(["2", "1"]);
        expect(c.cursor).toBe("2");
        expect(c.messages.map((m) => m.id)).toEqual(["1", "2"]);
    });
    it("forgets a removed friend", async () => {
        store.conversation(bob).messages = [message(1, 1)];
        store.setDraft(bob, "old draft");
        chat.mockResolvedValueOnce(page({dialogs: [dialog(contact), dialog("sono:other")]}));
        await store.refreshDialogs();
        chat.mockResolvedValueOnce(page({dialogs: [dialog("sono:other")]}));
        await store.refreshDialogs();
        expect(store.dialogs.map((d) => d.userId)).toEqual(["sono:other"]);
        chat.mockResolvedValueOnce(page({dialogs: [dialog(contact)]}));
        await store.refreshDialogs();
        expect(store.conversation(bob).messages).toEqual([]);
        expect(store.conversation(bob).draft).toBe("");
    });
    it("sends a failed message again", async () => {
        store.conversation(bob).messages = [message(1, 1, {status: "failed"})];
        chat.mockResolvedValueOnce(page({messages: [message(1, 1, {status: "waiting", revision: "2"})]}));
        await store.resend(bob, "1");
        expect(chat.mock.calls[0][0]).toMatchObject({operation: "resend", targetId: contact, cursor: "1"});
        expect(store.conversation(bob).messages[0].status).toBe("waiting");
    });
});

describe("one conversation from two places", () => {
    const loaded = (messages: ChatMessageDTO[], hasOlder = false) => ({...store.conversation({kind: "direct", id: String(Math.random())}), messages, hasOlder, loaded: true});
    const keys = (rows: ReturnType<typeof mergeRows>) => rows.map((row) => row.key);
    it("joins them by time with different keys", () => {
        expect(keys(mergeRows(loaded([message(1, 20), message(2, 40)]), loaded([message(1, 10), message(2, 30), message(3, 50)])))).toEqual(["past-1", "1", "past-2", "2", "past-3"]);
    });
    it("keeps the order of each when a clock is wrong", () => {
        expect(keys(mergeRows(loaded([message(1, 90), message(2, 20)]), loaded([message(1, 50)])))).toEqual(["past-1", "1", "2"]);
    });
    it("holds back what is older than the loaded part", () => {
        const past = loaded([message(1, 10), message(2, 30)]);
        expect(keys(mergeRows(loaded([message(5, 20)], true), past))).toEqual(["5", "past-2"]);
        expect(keys(mergeRows(loaded([message(5, 20)]), past))).toEqual(["past-1", "5", "past-2"]);
    });
});

describe("people", () => {
    it("recognizes a contact and nothing around it", () => {
        expect(isContact(` ${contact}\n`)).toBe(true);
        expect(isContact(`add ${contact}`)).toBe(false);
        expect(isContact("sono:1")).toBe(false);
    });
    it("remembers whom the user has invited, by the server", () => {
        setInvited("server|me", "7", "20");
        expect(isInvited("server|me", "7", "19")).toBe(false);
        expect(isInvited("server|me", "7", "21")).toBe(true);
        expect(isInvited("other|me", "7", "21")).toBe(false);
        setInvited("server|me", "7");
        expect(isInvited("server|me", "7", "21")).toBe(false);
    });
    it("allows only one automatic acceptance when two replies render together", () => {
        setInvited("server|me", "7", "20");
        expect(takeInvitation("server|me", "7", "19")).toBe(false);
        expect(takeInvitation("server|me", "7", "21")).toBe(true);
        expect(takeInvitation("server|me", "7", "22")).toBe(false);
    });
    it("opens the chat of a friend for the account on the server", () => {
        const friends = (state: "friend" | "blocked") => ({links: {"7": contact}, dialog: () => ({...dialog(contact, state), displayName: "Bob"})}) as unknown as Friends;
        expect(personOf(friends("friend"), "7", "bob77")).toEqual({contact, userId: "7", name: "Bob"});
        expect(personOf(friends("blocked"), "7", "bob77")).toEqual({contact: "", userId: "7", name: "bob77"});
        expect(personOf(friends("friend"), "8", "eve")).toEqual({contact: "", userId: "8", name: "eve"});
    });
});
