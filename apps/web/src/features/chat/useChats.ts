import { useEffect, useRef, useState } from "react";
import { post } from "../../api/http";
import type { Snapshot } from "../../api/types";
import { useLocale } from "../../i18n/Locale";
import { messagePreview } from "../../../../desktop/frontend/src/features/chat/channelNotifications";
import { ChatStore } from "../../../../desktop/frontend/src/features/chat/chatStore";
import { isContact, useFriends } from "../../../../desktop/frontend/src/features/chat/friends";
import { channelMuted, notifyWhenHidden } from "./notifications";

const ring = () => void post<void>("/api/audio/message-cue", {}).catch(() => undefined);

// The chats of the voice server and of friends, as the desktop App.tsx keeps
// them: they live as long as the page and survive a lost connection.
export function useChats(view: Snapshot | undefined, connected: boolean) {
  const { m } = useLocale();
  const [server, setServer] = useState<ChatStore | null>(null);
  const current = useRef<ChatStore | null>(null);
  const now = useRef({ channels: view?.channels ?? [], m });
  now.current = { channels: view?.channels ?? now.current.channels, m };
  const userId = view?.userId ?? "0", channelId = view?.channelId ?? "0";

  useEffect(() => {
    if (!connected || userId === "0") return;
    const context = "web|" + userId;
    if (current.current?.context === context && !current.current.isDisposed) return;
    current.current?.dispose();
    const store = new ChatStore(context, userId);
    store.setMessageReceivedHandler((messages) => {
      const heard = messages.filter((message) => message.channelId === "0" || !channelMuted(message.channelId));
      if (!heard.length) return;
      const { channels, m } = now.current;
      const latest = heard.reduce((a, b) => BigInt(b.id) > BigInt(a.id) ? b : a);
      const channel = channels.find(({ id }) => id === latest.channelId)?.name;
      ring();
      notifyWhenHidden(channel ? `${latest.senderName} · ${channel}` : latest.senderName,
        isContact(latest.text) ? m.friends.invite : messagePreview(latest, m.chat.pinAttachment),
        latest.channelId === "0" ? "sonoryx-direct-" + latest.senderId : "sonoryx-chat-" + latest.channelId);
    });
    current.current = store;
    setServer(store);
  }, [connected, userId]);
  useEffect(() => () => { current.current?.dispose(); current.current = null; }, []);
  useEffect(() => { server?.setConnected(connected); }, [server, connected]);
  useEffect(() => { server?.changed(); }, [server, view?.chatRevision]);
  // The chat of the current channel is followed even when it is not on screen.
  useEffect(() => {
    if (!server || !connected || channelId === "0") return;
    return server.watch({ kind: "channel", id: channelId });
  }, [server, connected, channelId]);

  // A stranger's text is not shown before the user accepts them.
  const friends = useFriends(server, connected, (messages, store) => {
    const state = (id: string) => store.dialogs.find(({ userId }) => userId === id)?.state;
    const latest = messages.filter(({ senderId }) => state(senderId) !== "blocked").pop();
    if (!latest) return;
    ring();
    notifyWhenHidden(latest.senderName, state(latest.senderId) !== "friend" ? m.friends.request
      : latest.call ? m.calls.title : isContact(latest.text) ? m.friends.invite : messagePreview(latest, m.friends.file), "sonoryx-friend-" + latest.senderId);
  });
  return { server, friends };
}

