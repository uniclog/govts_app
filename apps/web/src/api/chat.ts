import { currentWebMessages } from "../i18n/Locale";
import { APIError, post, request } from "./http";
import type { Command, Send } from "./types";
import { addUpload, controlUpload, forgetUploads, onHandedOver, uploadsOf, uploadsSent } from "./uploads";

// The desktop chat (apps/desktop/frontend/src/features/chat) runs in the browser
// over these calls: the same names and answers as in the desktop api.ts. Messages
// of the voice server go through the page's WebSocket, those with friends over
// HTTP; the gateway keeps both the key and the history of the latter.

export type FriendsServer = { server: string; address: string; name: string; chosen: boolean; mailbox: boolean; online: boolean; problem?: string; voiceAddress?: string };
export type FriendsServerChoice = { server: string; address: string; alias: string; local?: boolean };
export type FriendsView = { available: boolean; error?: string; contact: string; online: boolean; replaced: boolean; servers: FriendsServer[]; backupMs: number };
export type FileTask = { id: string; direction: string; target: { kind: "channel" | "direct"; id: string }; name: string; size: number; offset: number; attachmentId: string; state: string; error?: string };
export type FileAttachment = { id: string; name: string; size: number; sha256: string; deleted: boolean };
export type FileCapabilities = { maxFileBytes: number; chunkBytes: number; maxAttachments: number; uploadsEnabled: boolean; downloadsEnabled: boolean };
export type ParticipantDTO = { sessionId: string; userId?: string; displayName: string };
export type ChatRequestDTO = { context: string; operation: string; kind: string; targetId: string; cursor: string; forward: boolean; clientId: string; text: string; attachmentIds?: string[] };
export type ChatMessageDTO = {
  call?: {state: string; expires: number};
  id: string; revision: string; senderId: string; recipientId: string; channelId: string; clientId: string; senderName: string; text: string; sentAtMs: number;
  deleted: boolean; reactions?: { emoji: string; count: number; mine: boolean }[]; attachmentIds?: string[]; status?: string; unknown?: boolean;
};
export type ChatDialogDTO = { userId: string; displayName: string; latestId: string; readId: string; unread: number; state?: string; last?: ChatMessageDTO | null };
export type ChatPageDTO = {
  userId: string; latestId: string; readId: string; unread: number; cursor: string; hasMore: boolean;
  messages: ChatMessageDTO[]; dialogs: ChatDialogDTO[]; pinnedIds?: string[];
};

const friends = "friends";
let send: Send = () => Promise.reject(new Error(currentWebMessages().gateway.lost));
let serverName = "";
const listeners = new Set<(kind: string) => void>();

export function connectChat(next: Send) { send = next; }
export function setServerName(name: string) { serverName = name; }
export function friendsChanged(kind: string) {
  if (kind === "files") transfersStale = true;
  for (const listener of [...listeners]) listener(kind);
}
// The page has a new connection to the gateway and may have missed something.
export function friendsConnected() {
  for (const kind of ["files", "state", "message"]) friendsChanged(kind);
}
export function endChat() {
  forgetUploads();
  transfers = [];
}

const act = (action: string, contact = "", name = "") => post<void>("/api/friends", { action, contact, name });
const fileURL = (context: string, id: string) => context === friends ? `/api/friends/files/${id}/content` : `/api/files/attachments/${id}`;

async function binary(path: string, init?: RequestInit) {
  const response = await fetch(path, { ...init, credentials: "same-origin", cache: "no-store" });
  if (!response.ok) {
    const problem = await response.json().catch(() => undefined);
    throw new APIError(response.status, problem?.error ?? currentWebMessages().gateway.noAnswer);
  }
  return response.blob();
}

function base64(data: Blob) {
  return new Promise<string>((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result).split(",")[1] ?? "");
    reader.onerror = () => reject(reader.error);
    reader.readAsDataURL(data);
  });
}

async function imageType(data: Blob) {
  const head = new Uint8Array(await data.slice(0, 12).arrayBuffer());
  const text = String.fromCharCode(...head);
  if (text.startsWith("\x89PNG")) return "image/png";
  if (text.startsWith("\xff\xd8\xff")) return "image/jpeg";
  if (text.startsWith("RIFF") && text.endsWith("WEBP")) return "image/webp";
  throw new Error(currentWebMessages().errors.unsupportedImage);
}

const maxImageBytes = 32 << 20;

function save(url: string, name: string) {
  const link = document.createElement("a");
  link.href = url;
  link.download = name;
  link.click();
}

function pickFiles(multiple: boolean, accept = "") {
  return new Promise<File[]>((resolve) => {
    const input = document.createElement("input");
    input.type = "file";
    input.multiple = multiple;
    input.accept = accept;
    input.addEventListener("change", () => resolve([...input.files ?? []]), { once: true });
    input.addEventListener("cancel", () => resolve([]), { once: true });
    input.click();
  });
}

// The gateway's own transfers for friends. It tells about their changes, so an
// open chat asks for them only while something moves.
let transfers: FileTask[] = [];
let transfersStale = true;
onHandedOver((task) => { transfers = [...transfers.filter(({ id }) => id !== task.id), task]; });

async function friendTransfers() {
  if (transfersStale || transfers.some(({ state }) => state === "running" || state === "queued" || state === "verifying")) {
    transfersStale = false;
    try { transfers = await request<FileTask[]>("/api/friends/transfers"); }
    catch (reason) { transfersStale = true; throw reason; }
  }
  return transfers;
}

function serverCommand({ operation, kind, targetId, cursor, forward, text, clientId, attachmentIds }: ChatRequestDTO): Command {
  if (operation === "dialogs") return { type: "chat.dialogs", cursor };
  const target = kind === "channel" ? { channelId: targetId } : { userId: targetId };
  switch (operation) {
    case "changes": return forward ? { type: "chat.watermark", ...target } : { type: "chat.changes", ...target, cursor };
    case "send": return { type: "chat.send", ...target, text, clientId, attachmentIds };
    case "react": return { type: "chat.react", ...target, cursor, text, forward };
    case "pin": return { type: "chat.pin", ...target, cursor, forward };
    case "history": case "pins": return { type: `chat.${operation}`, ...target, cursor, forward };
    case "read": case "delete": return { type: `chat.${operation}`, ...target, cursor };
    default: throw new Error(`unknown chat operation: ${operation}`);
  }
}

const backupKey = "sonoryx.friendBackup";
function savedBackup(contact: string) {
  try {
    const saved = JSON.parse(localStorage.getItem(backupKey) ?? "null");
    return saved?.contact === contact && typeof saved.at === "number" ? saved.at as number : 0;
  } catch { return 0; }
}

export const desktopAPI = {
  async chat(input: ChatRequestDTO): Promise<ChatPageDTO> {
    if (input.context === friends) return post<ChatPageDTO>("/api/friends/chat", input);
    const page = await send(serverCommand(input));
    if (!page) throw new Error(currentWebMessages().gateway.noAnswer);
    return page;
  },

  async fileQueue(context: string): Promise<FileTask[]> {
    return context === friends ? [...await friendTransfers(), ...uploadsOf(context)] : uploadsOf(context);
  },
  async fileAttached(_context: string, ids: string[]) { uploadsSent(ids); },
  // Files for friends are kept by the same server, under the same limits.
  fileCapabilities: (_context: string) => request<FileCapabilities>("/api/files/capabilities"),
  async fileControl(_context: string, id: string, action: string) {
    if (controlUpload(id, action)) return;
    await post<void>(`/api/friends/transfers/${id}`, { action });
    transfersStale = true;
  },
  async fileAdd(context: string, kind: string, target: string, file: File) { addUpload(context, kind, target, file); },
  async filePick(context: string, kind: string, target: string) {
    const files = await pickFiles(true);
    if (!files.length) return;
    const { maxAttachments, maxFileBytes } = await request<FileCapabilities>("/api/files/capabilities");
    if (files.length > maxAttachments) throw new Error(currentWebMessages().errors.attachmentLimit(maxAttachments));
    for (const file of files) if (file.size > maxFileBytes) throw new Error(currentWebMessages().errors.fileTooLarge(file.name));
    for (const file of files) addUpload(context, kind, target, file);
  },
  fileMetadata(context: string, ids: string[]) {
    const query = new URLSearchParams(ids.map((id) => ["id", id]));
    return request<FileAttachment[]>(`${context === friends ? "/api/friends/files" : "/api/files/info"}?${query}`);
  },
  async filePreview(context: string, id: string) {
    const path = context === friends ? `/api/friends/files/${id}/preview` : `/api/files/attachments/${id}/preview`;
    return "data:image/jpeg;base64," + await base64(await binary(path));
  },
  fileOriginalImage(context: string, id: string): Promise<string> & { cancel: () => void } {
    const controller = new AbortController();
    const load = async () => {
      const data = await binary(fileURL(context, id), { signal: controller.signal });
      if (data.size > maxImageBytes) throw new Error(currentWebMessages().errors.imageTooLarge);
      return `data:${await imageType(data)};base64,${await base64(data)}`;
    };
    return Object.assign(load(), { cancel: () => controller.abort() });
  },
  async fileSave(context: string, id: string) {
    const [file] = await desktopAPI.fileMetadata(context, [id]);
    if (!file || file.deleted) throw new Error(currentWebMessages().errors.unavailableAttachment);
    save(fileURL(context, id), file.name);
  },

  async friends(): Promise<FriendsView> {
    const view = await request<FriendsView>("/api/friends");
    return { ...view, backupMs: savedBackup(view.contact) };
  },
  onFriendsChanged(listener: (kind: string) => void) {
    listeners.add(listener);
    return () => { listeners.delete(listener); };
  },
  friendsServers: async (): Promise<FriendsServerChoice[]> => [{ server: "", address: window.location.host, alias: serverName }],
  friendsMultipleServers: false,
  friendCalls: undefined,
  friendsAddServer: (_address: string) => act("register"),
  friendsRemoveServer: (server: string) => act("remove-server", server),
  friendsTakeOver: () => act("take-over"),
  friendsNewKey: undefined,
  friendsContact: (action: "add" | "rename" | "remove" | "block" | "unblock", contact: string, name = "") => act(action, contact, name),
  friendsOnServer: (_context: string) => request<Record<string, string> | null>("/api/friends/people"),
  async friendsBackup(password: string) {
    const view = await request<FriendsView>("/api/friends");
    const copy = await binary("/api/friends/backup", {
      method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ password }),
    });
    const url = URL.createObjectURL(copy);
    save(url, `sonoryx-${new Date().toLocaleDateString("sv")}.sono`);
    window.setTimeout(() => URL.revokeObjectURL(url), 60_000);
    try { localStorage.setItem(backupKey, JSON.stringify({ contact: view.contact, at: Date.now() })); } catch { /* Only the date is lost. */ }
    return true;
  },
  async friendsRestore(password: string, replace: boolean) {
    const [file] = await pickFiles(false, ".sono");
    if (!file) return false;
    await post<void>("/api/friends/restore", { password, replace, copy: await base64(file) });
    // The session has ended with the old key; the page asks to log in again.
    window.location.reload();
    return true;
  },

  async openLink(href: string) { window.open(href, "_blank", "noopener,noreferrer"); },
};
