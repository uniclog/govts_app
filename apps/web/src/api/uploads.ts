import { currentWebMessages } from "../i18n/Locale";
import { sha256 } from "@noble/hashes/sha2.js";
import { bytesToHex } from "@noble/hashes/utils.js";
import type { FileTask } from "./chat";
import { messageFor, request } from "./http";

// Files on their way from the browser. A file for the voice server is sent on by
// the gateway part by part. A file for a friend is first put together on the
// gateway, which then encrypts and uploads it in its own queue.

type Status = { id: string; state: string; offset: number; attachmentId: string };
type Upload = FileTask & { context: string; file: File; digest?: string; remote?: string; running?: AbortController };

const base = "/api/files/uploads";
const friendBase = "/api/friends/uploads";
let uploads: Upload[] = [];
let handedOver: (task: FileTask) => void = () => undefined;

export function onHandedOver(listener: (task: FileTask) => void) { handedOver = listener; }

async function digestFile(file: File, signal: AbortSignal) {
  const hash = sha256.create();
  const reader = file.stream().getReader();
  try {
    for (;;) {
      signal.throwIfAborted();
      const { value, done } = await reader.read();
      if (done) break;
      hash.update(value);
    }
    signal.throwIfAborted();
    return bytesToHex(hash.digest());
  } finally {
    if (signal.aborted) await reader.cancel();
    reader.releaseLock();
  }
}

function delay(signal: AbortSignal) {
  return new Promise<void>((resolve, reject) => {
    const abort = () => { window.clearTimeout(timer); reject(signal.reason); };
    const timer = window.setTimeout(() => { signal.removeEventListener("abort", abort); resolve(); }, 1000);
    if (signal.aborted) abort();
    else signal.addEventListener("abort", abort, { once: true });
  });
}

const json = (body: unknown, signal: AbortSignal): RequestInit =>
  ({ method: "POST", signal, headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });

async function toServer(upload: Upload, signal: AbortSignal) {
  const { file } = upload;
  upload.digest ??= await digestFile(file, signal);
  upload.state = "running";
  let status = upload.remote
    ? await request<Status>(`${base}/${upload.remote}`, { signal })
    : await request<Status>(base, json({
        ...(upload.target.kind === "channel" ? { channelId: upload.target.id } : { userId: upload.target.id }),
        requestId: upload.id, name: file.name, size: file.size, sha256: upload.digest,
      }, signal));
  const path = `${base}/${upload.remote = status.id}`;
  upload.offset = status.offset;
  const { chunkBytes } = await request<{ chunkBytes: number }>("/api/files/capabilities", { signal });
  while (status.state === "uploading" && status.offset < file.size) {
    const from = status.offset;
    const chunk = file.slice(from, Math.min(from + chunkBytes, file.size));
    status = await request<Status>(path, { method: "PATCH", signal, headers: { "Upload-Offset": String(from) }, body: chunk });
    if (status.offset !== from + chunk.size) throw new Error(currentWebMessages().errors.uploadInterrupted);
    upload.offset = status.offset;
  }
  if (status.state === "uploading") status = await request<Status>(path + "/complete", { method: "POST", signal });
  while (status.state === "verifying") {
    upload.state = "verifying";
    await delay(signal);
    status = await request<Status>(path, { signal });
  }
  if ((status.state !== "ready" && status.state !== "attached") || !/^[1-9][0-9]*$/.test(status.attachmentId)) {
    throw new Error(currentWebMessages().errors.uploadUnconfirmed);
  }
  Object.assign(upload, { attachmentId: status.attachmentId, state: "ready", offset: file.size });
}

async function toFriend(upload: Upload, signal: AbortSignal) {
  const { file } = upload;
  // A part that was on its way at a pause may have been written, so it starts anew.
  await discard(upload);
  upload.offset = 0;
  upload.state = "running";
  const { id, chunkBytes } = await request<{ id: string; chunkBytes: number }>(friendBase, json({ size: file.size }, signal));
  const path = `${friendBase}/${upload.remote = id}`;
  while (upload.offset < file.size) {
    const chunk = file.slice(upload.offset, upload.offset + chunkBytes);
    await request(path, { method: "PATCH", signal, headers: { "Upload-Offset": String(upload.offset) }, body: chunk });
    upload.offset += chunk.size;
  }
  signal.throwIfAborted();
  // Not to be stopped: the gateway may have taken the file already.
  const task = await request<FileTask>(path, json({ contact: upload.target.id, name: file.name }, AbortSignal.timeout(120_000)));
  uploads = uploads.filter((other) => other !== upload);
  handedOver(task);
}

async function discard(upload: Upload) {
  const { remote } = upload;
  if (!remote) return;
  upload.remote = undefined;
  await request(`${upload.context === "friends" ? friendBase : base}/${remote}`, { method: "DELETE" }).catch(() => undefined);
}

async function run(upload: Upload) {
  if (upload.running) return;
  const controller = upload.running = new AbortController();
  upload.state = "queued";
  upload.error = undefined;
  try {
    await (upload.context === "friends" ? toFriend : toServer)(upload, controller.signal);
  } catch (reason) {
    if (controller.signal.aborted) upload.state = "paused";
    else Object.assign(upload, { state: "error", error: messageFor(reason) });
  } finally {
    upload.running = undefined;
  }
}

export function addUpload(context: string, kind: string, target: string, file: File) {
  const upload: Upload = {
    context, file, id: crypto.randomUUID().replaceAll("-", ""), direction: "upload", target: { kind: kind as "channel" | "direct", id: target },
    name: file.name, size: file.size, offset: 0, attachmentId: "0", state: "queued",
  };
  uploads.push(upload);
  void run(upload);
}

export const uploadsOf = (context: string): FileTask[] => uploads.filter((upload) => upload.context === context)
  .map(({ id, direction, target, name, size, offset, attachmentId, state, error }) => ({ id, direction, target, name, size, offset, attachmentId, state, error }));

// Returns false when the transfer is not one of the browser's.
export function controlUpload(id: string, action: string) {
  const upload = uploads.find((other) => other.id === id);
  if (!upload) return false;
  if (action === "resume") void run(upload);
  else upload.running?.abort();
  if (action === "cancel") {
    uploads = uploads.filter((other) => other !== upload);
    void discard(upload);
  }
  return true;
}

export function uploadsSent(ids: string[]) {
  uploads = uploads.filter(({ attachmentId }) => !ids.includes(attachmentId));
}

export function forgetUploads() {
  for (const upload of uploads) upload.running?.abort();
  uploads = [];
}
