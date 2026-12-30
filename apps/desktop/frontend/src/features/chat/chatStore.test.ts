import {afterEach, beforeEach, describe, expect, it, vi} from "vitest";
import {desktopAPI, type ChatMessageDTO, type ChatPageDTO, type ChatRequestDTO} from "../../api";
import {ChatStore, type ChatTarget} from "./chatStore";

vi.mock("../../api", () => ({desktopAPI: {chat: vi.fn(), fileQueue: vi.fn(), fileAttached: vi.fn().mockResolvedValue(undefined)}}));
const channel: ChatTarget = {kind: "channel", id: "1"};
const direct: ChatTarget = {kind: "direct", id: "2"};
const message = (id: number, senderId = "2", clientId = `client-${id}`): ChatMessageDTO => ({
    deleted: false, revision: "0", id: String(id), senderId, recipientId: "1", channelId: "0", clientId, senderName: "bob", text: `message ${id}`, sentAtMs: id,
});
const page = (extra: Partial<ChatPageDTO> = {}): ChatPageDTO => ({userId: "1", latestId: "0", readId: "0", cursor: "0", unread: 0, hasMore: false, messages: [], dialogs: [], ...extra});
let store: ChatStore;
// Store only awaits the bridge promise; cancellation is owned by the Go session.
const chat = vi.mocked(desktopAPI.chat as (request: ChatRequestDTO) => Promise<ChatPageDTO>);
const tick = () => (vi.mocked(window.setInterval).mock.calls[0][0] as () => void)();

beforeEach(() => {
    vi.useFakeTimers(); vi.setSystemTime(new Date("2026-10-02T12:00:00Z"));
    vi.stubGlobal("window", {setInterval: vi.fn(() => 1), clearInterval: vi.fn(), setTimeout: globalThis.setTimeout, clearTimeout: globalThis.clearTimeout});
    chat.mockReset(); chat.mockResolvedValue(page());
    vi.mocked(desktopAPI.fileAttached).mockReset().mockResolvedValue(undefined);
    vi.mocked(desktopAPI.fileQueue).mockReset().mockResolvedValue(["17", "18"].map((id) => ({id, direction: "upload", target: {kind: "direct", id: "2"}, name: `${id}.png`, size: 1, offset: 1, attachmentId: id, state: "ready", error: ""})));
    store = new ChatStore("context", "1"); store.setConnected(true);
});
afterEach(() => { store.dispose(); vi.useRealTimers(); vi.unstubAllGlobals(); });

describe("chat drafts and confirmations", () => {
    it("deletes only own messages and merges the server tombstone", async () => {
        const c = store.conversation(direct);
        c.messages = [message(1, "1"), message(2, "2")];
        await store.remove(direct, "2");
        expect(chat).not.toHaveBeenCalled();
        chat.mockResolvedValueOnce(page({messages: [{...message(1, "1"), text: "", deleted: true, revision: "5"}]}));
        await store.remove(direct, "1");
        expect(chat.mock.calls[0][0]).toMatchObject({operation: "delete", cursor: "1", kind: "direct", targetId: "2"});
        expect(c.messages[0].deleted).toBe(true);
        expect(c.messages[0].text).toBe("");
        await store.remove(direct, "1");
        expect(chat).toHaveBeenCalledTimes(1);
    });
    it("deletes a selected attachment without removing the message text", async () => {
        const c = store.conversation(direct);
        c.messages = [{...message(1, "1"), attachmentIds: ["17", "18"]}];
        chat.mockResolvedValueOnce(page({messages: [{...message(1, "1"), attachmentIds: ["18"], revision: "6"}]}));
        await store.remove(direct, "1", "17");
        expect(chat.mock.calls[0][0]).toMatchObject({operation: "delete-file", cursor: "1", attachmentIds: ["17"]});
        expect(c.messages[0].attachmentIds).toEqual(["18"]);
        expect(c.messages[0].text).toBe("message 1");
    });
    it("finishes attachments when history confirms a send whose acknowledgement was lost", async () => {
        chat.mockRejectedValueOnce(new Error("lost acknowledgement"));
        await store.send(direct, "photo", undefined, ["17"]);
        const pending = store.conversation(direct).pending[0];
        chat.mockResolvedValueOnce(page()); // Change watermark precedes the initial history.
        chat.mockResolvedValueOnce(page({messages: [{...message(1, "1", pending.clientId), attachmentIds: ["17"]}], cursor: "1"}));
        const sync = store.sync(direct);
        await vi.advanceTimersByTimeAsync(2000); await sync;
        expect(store.conversation(direct).pending).toEqual([]);
        expect(store.confirmedAttachments.has("17")).toBe(true);
        expect(desktopAPI.fileAttached).toHaveBeenCalledWith("context", ["17"]);
        expect(chat.mock.calls.filter(([request]) => request.operation === "send")).toHaveLength(1);
    });
    it("retries local queue completion without resending the delivered message", async () => {
        vi.mocked(desktopAPI.fileAttached).mockRejectedValueOnce(new Error("disk full"));
        chat.mockImplementationOnce(async (request) => page({messages: [{...message(1, "1", request.clientId), attachmentIds: ["17"]}]}));
        await store.send(direct, "photo", undefined, ["17"]);
        await vi.advanceTimersByTimeAsync(4000);
        tick(); await vi.advanceTimersByTimeAsync(1000);
        expect(store.conversation(direct).pending).toEqual([]);
        expect(store.conversation(direct).error).toBe("");
        expect(desktopAPI.fileAttached).toHaveBeenCalledTimes(2);
        expect(chat.mock.calls.filter(([request]) => request.operation === "send")).toHaveLength(1);
    });
    it("keeps attachment IDs and clientId when retrying a lost send acknowledgement", async () => {
        chat.mockRejectedValueOnce(new Error("lost acknowledgement"));
        await store.send(direct, "", undefined, ["17", "18"]);
        const pending = store.conversation(direct).pending[0];
        expect(pending.attachmentIds).toEqual(["17", "18"]);
        expect(desktopAPI.fileAttached).not.toHaveBeenCalled();
        chat.mockResolvedValueOnce(page({messages: [{...message(1, "1", pending.clientId), text: "", attachmentIds: ["17", "18"]}]}));
        const retry = store.send(direct, pending.text, pending);
        await vi.advanceTimersByTimeAsync(1000); await retry;
        expect(chat.mock.calls[1][0].attachmentIds).toEqual(["17", "18"]);
        expect(chat.mock.calls[1][0].clientId).toBe(chat.mock.calls[0][0].clientId);
        expect(desktopAPI.fileAttached).toHaveBeenCalledWith("context", ["17", "18"]);
        expect(store.conversation(direct).pending).toEqual([]);
    });
    it("limits UTF-8 bytes without cutting emoji and preserves newlines", () => {
        store.setDraft(channel, "я".repeat(600));
        expect(store.conversation(channel).draft).toBe("я".repeat(500));
        store.setDraft(channel, "🙂".repeat(251));
        expect(store.conversation(channel).draft).toBe("🙂".repeat(250));
        store.setDraft(channel, "first\nsecond");
        expect(store.conversation(channel).draft).toBe("first\nsecond");
    });
    it("retries with the original clientId and removes confirmed pending messages", async () => {
        chat.mockRejectedValueOnce(new Error("lost acknowledgement"));
        await store.send(direct, "hello");
        const pending = store.conversation(direct).pending[0];
        expect(pending.state).toBe("error");
        chat.mockResolvedValueOnce(page({messages: [message(1, "1", pending.clientId)], cursor: "1"}));
        const retry = store.send(direct, pending.text, pending);
        await vi.advanceTimersByTimeAsync(1000); await retry;
        expect(chat.mock.calls[0][0].clientId).toBe(chat.mock.calls[1][0].clientId);
        expect(store.conversation(direct).pending).toEqual([]);
        expect(store.conversation(direct).messages).toHaveLength(1);
    });
});

describe("pinned messages", () => {
    it("keeps the pagination boundary when unpinning from outside the loaded history", async () => {
        const c = store.conversation(channel);
        c.loaded = true;
        c.hasOlder = true;
        c.cursor = "102";
        c.messages = [message(100), message(101), message(102)];
        c.pinned = ["4"];
        chat.mockResolvedValueOnce(page({messages: [{...message(4), revision: "7"}]}));
        chat.mockResolvedValueOnce(page({pinnedIds: []}));
        await store.pin(channel, "4");
        await vi.advanceTimersByTimeAsync(0);
        expect(c.pinned).toEqual([]);
        expect(c.messages.map(m => m.id)).toEqual(["100", "101", "102"]);
        chat.mockResolvedValueOnce(page({messages: [message(99)], cursor: "99"}));
        const older = store.sync(channel, true);
        await vi.advanceTimersByTimeAsync(1000);
        await older;
        expect(chat.mock.calls[chat.mock.calls.length - 1][0]).toMatchObject({operation: "history", cursor: "100"});
        expect(c.messages.map(m => m.id)).toEqual(["99", "100", "101", "102"]);
    });

    it("applies the new revision to a loaded message when unpinning", async () => {
        const c = store.conversation(channel);
        c.loaded = true;
        c.messages = [message(4)];
        c.pinned = ["4"];
        chat.mockResolvedValueOnce(page({messages: [{...message(4), revision: "7"}]}));
        await store.pin(channel, "4");
        expect(c.messages[0].revision).toBe("7");
    });

    it("stops fetching the same pin page if another user removed the requested pin", async () => {
        const c = store.conversation(channel);
        c.loaded = true;
        c.pinned = ["4", "3"];
        chat.mockResolvedValue(page({messages: [message(3)]}));
        const load = store.loadPinTexts(channel);
        await vi.advanceTimersByTimeAsync(50000);
        await load;
        expect(chat).toHaveBeenCalledTimes(1);
    });
});

describe("history windows", () => {
    it("keeps a continuous old window and reloads latest instead of inserting across a gap", async () => {
        const c = store.conversation(direct);
        c.loaded = true; c.cursor = "1000"; c.messages = Array.from({length: 500}, (_, i) => message(501 + i));
        chat.mockResolvedValueOnce(page({messages: [500, 499, 498, 497].map((id) => message(id)), cursor: "497"}));
        await store.sync(direct, true);
        expect(c.olderWindow).toBe(true); expect(c.messages[0].id).toBe("497");
        expect(c.messages[c.messages.length - 1]?.id).toBe("996");
        chat.mockResolvedValueOnce(page({messages: [message(1001)], cursor: "1001", latestId: "1001"}));
        const sync = store.sync(direct); await vi.advanceTimersByTimeAsync(1000); await sync;
        expect(c.cursor).toBe("1001"); expect(c.newMessages).toBe(true);
        expect(c.messages[c.messages.length - 1]?.id).toBe("996");
        chat.mockResolvedValueOnce(page());
        chat.mockResolvedValueOnce(page({messages: [message(1002), message(1001)], cursor: "1001", latestId: "1002"}));
        const latest = store.latest(direct); await vi.advanceTimersByTimeAsync(2000); await latest;
        expect(c.messages.map((m) => m.id)).toEqual(["1001", "1002"]);
        expect(c.olderWindow).toBe(false); expect(c.newMessages).toBe(false);
    });
    it("confirms sends in the frozen window without displaying or marking unseen messages read", async () => {
        const c = store.conversation(direct);
        c.loaded = true; c.cursor = "500"; c.messages = [message(10)]; c.olderWindow = true;
        chat.mockImplementation(async (r: ChatRequestDTO) => page({messages: [message(501, "1", r.clientId)], cursor: "501"}));
        await store.send(direct, "hello");
        expect(c.pending).toHaveLength(0); expect(c.messages.map((m) => m.id)).toEqual(["10"]);
        expect(c.newMessages).toBe(true);
        await store.markRead(direct); tick(); await vi.advanceTimersByTimeAsync(1000);
        expect(chat.mock.calls.some(([r]) => r.operation === "read")).toBe(false);
    });
});

describe("session lifecycle", () => {
    it("cancels a queued send before reconnect and preserves its original text and clientId", async () => {
        const initial = store.sync(channel); await vi.advanceTimersByTimeAsync(0); await initial;
        const send = store.send(direct, "keep me");
        await vi.advanceTimersByTimeAsync(0);
        store.setConnected(false); store.setConnected(true);
        await vi.advanceTimersByTimeAsync(1000); await send;
        expect(chat).toHaveBeenCalledTimes(2);
        expect(store.conversation(direct).pending[0]).toMatchObject({text: "keep me", state: "error"});
    });
    it("ignores an in-flight history response from the previous session", async () => {
        let resolve!: (p: ChatPageDTO) => void;
        chat.mockImplementationOnce(() => new Promise((done) => { resolve = done; }));
        const sync = store.sync(direct); await vi.advanceTimersByTimeAsync(0);
        store.setConnected(false); store.setConnected(true);
        resolve(page({messages: [message(1)], cursor: "1"})); await sync;
        expect(store.conversation(direct).messages).toEqual([]);
        expect(store.conversation(direct).loading).toBe(false);
    });
});

describe("request scheduler", () => {
    it("opens a new conversation without a fixed delay between watermark and history", async () => {
        chat.mockResolvedValueOnce(page({cursor: "11"}));
        chat.mockResolvedValueOnce(page({messages: [message(25)], cursor: "25"}));
        const sync = store.sync(direct);
        await vi.advanceTimersByTimeAsync(0);
        expect(store.conversation(direct)).toMatchObject({loaded: true, changeCursor: "11", cursor: "25"});
        await sync;
        expect(chat.mock.calls.map(([r]) => r.operation)).toEqual(["changes", "history"]);
    });

    it("keeps each opening pair together and spaces consecutive openings", async () => {
        const first = store.sync(channel);
        const second = store.sync(direct);
        await vi.advanceTimersByTimeAsync(0);
        expect(store.conversation(channel).loaded).toBe(true);
        expect(store.conversation(direct).loaded).toBe(false);
        expect(chat.mock.calls.map(([r]) => r.operation)).toEqual(["changes", "history"]);
        await vi.advanceTimersByTimeAsync(999);
        expect(chat).toHaveBeenCalledTimes(2);
        await vi.advanceTimersByTimeAsync(1);
        await Promise.all([first, second]);
        expect(chat.mock.calls.map(([r]) => r.operation)).toEqual(["changes", "history", "changes", "history"]);
    });

    it("opens history while an unrelated background read is waiting for its reply", async () => {
        let release!: (response: ChatPageDTO) => void;
        chat.mockImplementationOnce(() => new Promise(resolve => { release = resolve; }));
        const dialogs = store.refreshDialogs();
        await vi.advanceTimersByTimeAsync(0);
        const history = store.sync(channel);
        await vi.advanceTimersByTimeAsync(0);
        expect(store.conversation(channel).loaded).toBe(true);
        expect(chat.mock.calls.map(([r]) => r.operation)).toEqual(["dialogs", "changes", "history"]);
        release(page());
        await Promise.all([dialogs, history]);
    });

    it("keeps loaded messages and attachments without errors when background polling fails", async () => {
        const c = store.conversation(channel);
        c.loaded = true; c.cursor = "1";
        c.messages = [{...message(1), attachmentIds: ["17"]}];
        store.watch(channel);
        chat.mockImplementation(async (request) => {
            if (request.operation !== "dialogs") throw new Error("request timed out");
            return page();
        });
        // A conversation loads its pin list once, after history and changes.
        tick(); await vi.advanceTimersByTimeAsync(3000);
        expect(c.error).toBe("");
        expect(c.messages).toHaveLength(1);
        expect(c.messages[0].attachmentIds).toEqual(["17"]);
        expect(chat.mock.calls.map(([request]) => request.operation)).toEqual(["history", "changes", "pins", "dialogs"]);
    });
    it("captures the change watermark before history and catches deletions concurrent with opening", async () => {
        store.watch(channel);
        chat.mockImplementation(async (request) => {
            if (request.operation === "changes" && request.forward) return page({cursor: "5000"});
            if (request.operation === "history") return page({cursor: "99", latestId: "99", messages: [message(99)]});
            if (request.operation === "changes") return page({cursor: "5001", messages: [{...message(99), text: "", deleted: true, revision: "5001"}]});
            return page();
        });
        tick(); await vi.advanceTimersByTimeAsync(3000);
        const requests = chat.mock.calls.map(([request]) => request);
        expect(requests[0]).toMatchObject({operation: "changes", forward: true, cursor: "0"});
        expect(requests[1].operation).toBe("history");
        expect(requests[2]).toMatchObject({operation: "changes", forward: false, cursor: "5000"});
        const c = store.conversation(channel);
        expect(c.messages[0].deleted).toBe(true);
        expect(c.changeCursor).toBe("5001");
    });
    it("recovers deletion of an old message without adding unseen messages or accepting stale history", async () => {
        const c = store.conversation(channel);
        c.loaded = true; c.cursor = "100"; c.messages = [message(1)];
        store.watch(channel);
        chat.mockImplementation(async (request) => request.operation === "changes"
            ? page({cursor: "9", messages: [{...message(1), deleted: true, text: "", revision: "9"}, {...message(99), deleted: true, text: "", revision: "8"}]})
            : page({cursor: "100", latestId: "100"}));
        tick(); await vi.advanceTimersByTimeAsync(3000);
        expect(c.changeCursor).toBe("9"); expect(c.cursor).toBe("100");
        expect(c.messages.map((entry) => entry.id)).toEqual(["1"]);
        expect(c.messages[0].deleted).toBe(true);
        chat.mockResolvedValueOnce(page({messages: [message(1)], cursor: "100"}));
        const sync = store.sync(channel); await vi.advanceTimersByTimeAsync(1000); await sync;
        expect(c.messages[0].deleted).toBe(true);
    });
    it("coalesces notifications and duplicate watchers into one sync pass", async () => {
        store.watch(channel); store.watch(channel);
        for (let i = 0; i < 100; i++) store.invalidate();
        tick(); await vi.advanceTimersByTimeAsync(4000);
        expect(chat.mock.calls.map(([r]) => r.operation)).toEqual(["changes", "history", "changes", "pins", "dialogs"]);
        for (let i = 0; i < 100; i++) store.invalidate();
        tick(); await vi.advanceTimersByTimeAsync(0);
        expect(chat).toHaveBeenCalledTimes(5);
    });
    it("coalesces read markers to the greatest visible ID", async () => {
        store.watch(channel);
        const c = store.conversation(channel); c.loaded = true;
        for (const id of [1, 3, 2]) { c.messages = [message(id)]; c.cursor = String(id); await store.markRead(channel); }
        tick(); await vi.advanceTimersByTimeAsync(2000);
        const reads = chat.mock.calls.filter(([r]) => r.operation === "read");
        expect(reads).toHaveLength(1); expect(reads[0][0].cursor).toBe("3");
    });
    it("spaces requests by a second and pauses after a rate-limit rejection", async () => {
        chat.mockRejectedValueOnce(new Error("server error: лимит запросов чата; повторите позже"));
        await store.sync(channel);
        await store.refreshDialogs(); expect(chat).toHaveBeenCalledTimes(1);
        await vi.advanceTimersByTimeAsync(59999); await store.sync(channel);
        expect(chat).toHaveBeenCalledTimes(1);
        await vi.advanceTimersByTimeAsync(1);
        const resumed = store.sync(channel); await vi.advanceTimersByTimeAsync(0); await resumed;
        expect(chat).toHaveBeenCalledTimes(3);
        const dialogs = store.refreshDialogs(); await vi.advanceTimersByTimeAsync(999);
        expect(chat).toHaveBeenCalledTimes(3);
        await vi.advanceTimersByTimeAsync(1); await dialogs; expect(chat).toHaveBeenCalledTimes(4);
    });
});

describe("received message handler", () => {
    it("reports only new messages of other people after the history is loaded", async () => {
        const received = vi.fn();
        store.setMessageReceivedHandler(received);
        chat.mockResolvedValueOnce(page()); // Change watermark before the first history.
        chat.mockResolvedValueOnce(page({messages: [message(1)], cursor: "1"}));
        let sync = store.sync(channel);
        await vi.advanceTimersByTimeAsync(2000); await sync;
        expect(received).not.toHaveBeenCalled();

        chat.mockResolvedValueOnce(page({messages: [message(2), message(3, "1"), {...message(4), deleted: true}], cursor: "4"}));
        sync = store.sync(channel, false, true);
        await vi.advanceTimersByTimeAsync(1000); await sync;
        expect(received).toHaveBeenCalledTimes(1);
        expect(received.mock.calls[0][0].map((m: {id: string}) => m.id)).toEqual(["2"]);

        chat.mockResolvedValueOnce(page({messages: [message(2)], cursor: "4"}));
        sync = store.sync(channel, false, true);
        await vi.advanceTimersByTimeAsync(1000); await sync;
        expect(received).toHaveBeenCalledTimes(1);
    });
});

describe("direct messages found by the dialog list", () => {
    const dialog = (latestId: string, unread = 1) => ({userId: "2", displayName: "bob", latestId, readId: "0", unread});
    const refresh = async () => { const done = store.refreshDialogs(); await vi.advanceTimersByTimeAsync(3000); await done; };
    it("announces a new message of a closed conversation once, but nothing from the first pass", async () => {
        const received = vi.fn();
        store.setMessageReceivedHandler(received);
        chat.mockResolvedValueOnce(page({dialogs: [dialog("5")]}));
        await refresh();
        expect(received).not.toHaveBeenCalled();
        expect(chat).toHaveBeenCalledTimes(1);

        chat.mockResolvedValueOnce(page({dialogs: [dialog("7", 2)]}));
        chat.mockResolvedValueOnce(page({messages: [message(7), message(6, "1"), message(5)]}));
        await refresh();
        expect(chat.mock.calls[2][0]).toMatchObject({operation: "history", kind: "direct", targetId: "2", cursor: "0"});
        expect(received).toHaveBeenCalledTimes(1);
        expect(received.mock.calls[0][0].map((m: {id: string}) => m.id)).toEqual(["7"]);

        chat.mockResolvedValueOnce(page({dialogs: [dialog("7", 2)]}));
        await refresh();
        expect(received).toHaveBeenCalledTimes(1);
        expect(chat).toHaveBeenCalledTimes(4);
    });
    it("raises one popup when the list and the conversation bring the same message", async () => {
        const received = vi.fn();
        store.setMessageReceivedHandler(received);
        const c = store.conversation(direct);
        c.loaded = true; c.messages = [message(5)]; c.cursor = "5";
        chat.mockResolvedValueOnce(page({dialogs: [dialog("5")]}));
        await refresh();
        chat.mockResolvedValueOnce(page({dialogs: [dialog("7")]}));
        chat.mockResolvedValueOnce(page({messages: [message(7), message(5)]}));
        await refresh();
        expect(received).toHaveBeenCalledTimes(1);

        chat.mockResolvedValueOnce(page({messages: [message(7)], cursor: "7"}));
        const sync = store.sync(direct, false, true);
        await vi.advanceTimersByTimeAsync(1000); await sync;
        expect(c.messages.map((m) => m.id)).toEqual(["5", "7"]);
        expect(received).toHaveBeenCalledTimes(1);
    });
    it("leaves an open conversation to announce its own messages", async () => {
        const c = store.conversation(direct);
        c.loaded = true; c.messages = [message(5)];
        store.watch(direct);
        chat.mockResolvedValueOnce(page({dialogs: [dialog("5")]}));
        await refresh();
        chat.mockResolvedValueOnce(page({dialogs: [dialog("7")]}));
        await refresh();
        expect(chat.mock.calls.map(([r]) => r.operation)).toEqual(["dialogs", "dialogs"]);
    });
});

describe("rapid chat switching", () => {
    const open = (target: ChatTarget) => {
        const close = store.watch(target);
        const sync = store.sync(target, false, true);
        return {close, sync};
    };
    const requests = () => chat.mock.calls.map(([r]) => [r.targetId, r.operation]);

    it("restarts history on return even if the poll already skipped the busy channel", async () => {
        let release!: (value: ChatPageDTO) => void;
        chat.mockResolvedValueOnce(page({cursor: "5"}));
        chat.mockImplementationOnce(() => new Promise(resolve => { release = resolve; }));
        const first = open(channel);
        await vi.advanceTimersByTimeAsync(0);
        first.close();
        const other = open({kind: "channel", id: "2"});
        other.close();
        const current = open(channel);
        await vi.advanceTimersByTimeAsync(1000);
        tick();
        await vi.advanceTimersByTimeAsync(0);
        chat.mockResolvedValueOnce(page({cursor: "8"}));
        chat.mockResolvedValueOnce(page({messages: [message(9)], cursor: "9"}));
        release(page({messages: [message(6)], cursor: "6"}));
        await vi.advanceTimersByTimeAsync(0);
        expect(store.conversation(channel)).toMatchObject({loaded: true, loading: false, error: "", changeCursor: "8", messages: [message(9)]});
        await Promise.all([first.sync, other.sync, current.sync]);
    });

    it.each(["channel", "direct"] as const)("skips a closed %s during the opening delay", async kind => {
        const first = open({kind, id: "2"});
        await vi.advanceTimersByTimeAsync(0);
        first.close();
        const middle = open({kind, id: "3"});
        await vi.advanceTimersByTimeAsync(0);
        middle.close();
        const target = {kind, id: "4"};
        const last = open(target);
        await vi.advanceTimersByTimeAsync(999);
        expect(store.conversation(target).loaded).toBe(false);
        await vi.advanceTimersByTimeAsync(1);
        expect(store.conversation(target).loaded).toBe(true);
        expect(requests()).toEqual([["2", "changes"], ["2", "history"], ["4", "changes"], ["4", "history"]]);
        expect(store.conversation({kind, id: "3"})).toMatchObject({loaded: false, loading: false, error: ""});
        await Promise.all([first.sync, middle.sync, last.sync]);
    });

    it("reuses a direct history request on return without loading the abandoned dialog", async () => {
        let release!: (value: ChatPageDTO) => void;
        chat.mockResolvedValueOnce(page({cursor: "5"}));
        chat.mockImplementationOnce(() => new Promise(resolve => { release = resolve; }));
        const first = open(direct);
        await vi.advanceTimersByTimeAsync(0);
        first.close();
        const other = open({kind: "direct", id: "3"});
        other.close();
        const current = open(direct);
        release(page({messages: [message(6)], cursor: "6"}));
        await vi.advanceTimersByTimeAsync(1000);
        await Promise.all([first.sync, other.sync, current.sync]);
        expect(requests()).toEqual([["2", "changes"], ["2", "history"]]);
        expect(store.conversation(direct)).toMatchObject({loaded: true, loading: false, error: "", messages: [message(6)]});
    });

    it("keeps a direct opening when a second panel still watches it", async () => {
        const first = open(channel);
        await vi.advanceTimersByTimeAsync(0);
        const next = open(direct);
        const closeSecond = store.watch(direct);
        next.close();
        await vi.advanceTimersByTimeAsync(1000);
        expect(store.conversation(direct).loaded).toBe(true);
        closeSecond();
        await Promise.all([first.sync, next.sync]);
    });
});

describe("channel visits", () => {
    const left = new Error("server error: чат доступен только участникам текущего канала");
    it("does not send a channel read that waited in the queue after the user left", async () => {
        let release!: (value: ChatPageDTO) => void;
        chat.mockImplementationOnce(() => new Promise((resolve) => { release = resolve; }));
        const unwatch = store.watch(channel);
        const first = store.sync(direct);
        const queued = store.sync(channel);
        await vi.advanceTimersByTimeAsync(0); // The direct read holds the queue; the channel read waits.
        unwatch();
        release(page());
        await vi.advanceTimersByTimeAsync(3000); await first; await queued;
        expect(chat.mock.calls.filter(([r]) => r.kind === "channel")).toEqual([]);
        expect(store.conversation(channel).error).toBe("");
    });
    it("keeps no error from a rejection that came after the user left", async () => {
        let reject!: (error: Error) => void;
        chat.mockImplementationOnce(() => new Promise((_, fail) => { reject = fail; }));
        const unwatch = store.watch(channel);
        const sync = store.sync(channel);
        await vi.advanceTimersByTimeAsync(0);
        unwatch();
        reject(left);
        await sync;
        expect(store.conversation(channel).error).toBe("");
        expect(store.conversation(channel).loaded).toBe(false);
    });
    it("still shows the error while the user stays in the channel", async () => {
        chat.mockRejectedValueOnce(left);
        store.watch(channel);
        await store.sync(channel);
        expect(store.conversation(channel).error).toContain("чат доступен только участникам текущего канала");
    });
});
