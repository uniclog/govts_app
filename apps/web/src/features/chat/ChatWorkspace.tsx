import { useCallback, useEffect, useMemo, useReducer, useRef, useState, type KeyboardEvent } from "react";
import type { ClientEvent, Participant } from "../../api/types";
import { Icon } from "../../components/Icon";
import { useFittingTabs } from "../../components/useFittingTabs";
import { useLocale } from "../../i18n/Locale";
import { ChatPanel } from "../../../../desktop/frontend/src/features/chat/ChatPanel";
import type { ChatStore } from "../../../../desktop/frontend/src/features/chat/chatStore";
import { personOf, type Friends, type Person } from "../../../../desktop/frontend/src/features/chat/friends";
import { MessagesPane } from "../../../../desktop/frontend/src/features/chat/MessagesPane";
import { EventPanel } from "../connection/ConnectionViews";

// The desktop content pane (apps/desktop/frontend/src/App.tsx, ChannelsPage):
// channel chat, messages with people and the event log behind one tab bar.

const contentTabs = ["chat", "dialogs", "events"] as const;
type ContentTab = typeof contentTabs[number];
export type DirectChat = { userId: string; name: string };

const unreadOf = (store: ChatStore | null) =>
  store?.dialogs.reduce((sum, dialog) => dialog.state === "blocked" ? sum : sum + dialog.unread, 0) ?? 0;

export function ChatWorkspace({ server, friends, channelId, channelName, localName, requested, events, participants, connected, hidden, offscreen = false, onUnread }: {
  server: ChatStore | null;
  friends: Friends;
  // "0" while there is no channel; the last one's chat then stays readable.
  channelId: string;
  channelName: string;
  localName: string;
  requested?: DirectChat & { at: number };
  events: ClientEvent[];
  participants: Participant[];
  connected: boolean;
  hidden: boolean;
  // offscreen: laid out but slid away on the phone pager; it counts as hidden
  // for unread marks while keeping its place in the track.
  offscreen?: boolean;
  onUnread?: (count: number) => void;
}) {
  const { m } = useLocale();
  const shown = !hidden && !offscreen;
  const [tab, setTab] = useState<ContentTab>("chat");
  const [person, setPerson] = useState<Person | null>(null);
  const [, refresh] = useReducer((count: number) => count + 1, 0);
  useEffect(() => server?.subscribe(refresh), [server]);
  const people = useMemo(() => participants.map(({ id, userId, name }) => ({ sessionId: id, userId, displayName: name })), [participants]);
  const last = useRef({ id: channelId, name: channelName });
  if (channelId !== "0") last.current = { id: channelId, name: channelName };
  const channel = last.current;

  // A conversation opens in place of the list; the back button or the tab itself returns to it.
  const handled = useRef(0);
  useEffect(() => {
    if (!requested || requested.at === handled.current || requested.userId === "0" || requested.userId === server?.userId) return;
    handled.current = requested.at;
    setPerson(personOf(friends, requested.userId, requested.name));
    setTab("dialogs");
  }, [requested, friends, server]);
  const openPerson = useCallback((next: Person | null) => {
    setPerson(next);
    if (!next) requestAnimationFrame(() => document.getElementById("dialogs-tab")?.focus());
  }, []);

  const channelUnread = server && channel.id !== "0" ? server.conversation({ kind: "channel", id: channel.id }).unread : 0;
  const dialogUnread = unreadOf(server) + unreadOf(friends.store);
  const tabBar = useFittingTabs<HTMLDivElement>([m, channelUnread, dialogUnread]);
  useEffect(() => { onUnread?.(channelUnread + dialogUnread); }, [onUnread, channelUnread, dialogUnread]);
  useEffect(() => () => onUnread?.(0), [onUnread]);
  const keys = (event: KeyboardEvent<HTMLDivElement>) => {
    if ((event.target as HTMLElement).getAttribute("role") !== "tab" || !["ArrowLeft", "ArrowRight", "Home", "End"].includes(event.key)) return;
    event.preventDefault();
    const index = contentTabs.indexOf(tab);
    const next = event.key === "Home" ? contentTabs[0] : event.key === "End" ? contentTabs[contentTabs.length - 1]
      : contentTabs[(index + (event.key === "ArrowRight" ? 1 : -1) + contentTabs.length) % contentTabs.length];
    setTab(next);
    document.getElementById(`${next}-tab`)?.focus();
  };

  return <section id="server-content-pane" className="channel-content" hidden={hidden} data-mobile-page="chat">
    <div className="channel-tabs" role="tablist" aria-label={m.channels.content} onKeyDown={keys}>
      <div className="workspace-primary-tabs" role="presentation" ref={tabBar}>
        <button id="chat-tab" data-main-tab="" role="tab" tabIndex={tab === "chat" ? 0 : -1} aria-selected={tab === "chat"} aria-controls="chat-panel" title={m.channels.chatLong} onClick={() => setTab("chat")}>
          <Icon name="chat" /><span className="tab-label tab-label-long">{m.channels.chatLong}</span><span className="tab-label tab-label-short">{m.channels.chat}</span>
          {channelUnread > 0 && <span className="count-badge">{channelUnread > 999 ? "999+" : channelUnread}</span>}</button>
        <button id="dialogs-tab" data-main-tab="" role="tab" tabIndex={tab === "dialogs" ? 0 : -1} aria-selected={tab === "dialogs"} aria-controls="dialogs-panel" title={m.channels.dialogs}
          onClick={() => { if (tab === "dialogs") setPerson(null); else setTab("dialogs"); }}>
          <Icon name="mail" /><span className="tab-label tab-label-long">{m.channels.dialogs}</span><span className="tab-label tab-label-short">{m.channels.dialogsShort}</span>
          {dialogUnread > 0 && <span className="count-badge">{dialogUnread > 999 ? "999+" : dialogUnread}</span>}</button>
        <span className="tab-separator" aria-hidden="true" />
        <button id="events-tab" className="service-tab" role="tab" tabIndex={tab === "events" ? 0 : -1} aria-selected={tab === "events"} aria-controls="events-panel"
          aria-label={m.channels.events} title={m.channels.events} onClick={() => setTab("events")}><Icon name="history" /><span className="tab-label">{m.channels.events}</span></button>
      </div>
    </div>
    <div id="chat-panel" role="tabpanel" aria-labelledby="chat-tab" hidden={tab !== "chat"}>
      {server && channel.id !== "0"
        ? <ChatPanel key={channel.id} store={server} target={{ kind: "channel", id: channel.id }} title={m.channels.channelChat(channel.name)} localName={localName}
          active={tab === "chat" && shown} connected={connected && channelId === channel.id} />
        : <div className="chat-placeholder">{m.channels.waitingChannel}</div>}
    </div>
    <div id="events-panel" role="tabpanel" aria-labelledby="events-tab" hidden={tab !== "events"}><EventPanel events={events} active={tab === "events" && shown} /></div>
    <div id="dialogs-panel" role="tabpanel" aria-labelledby="dialogs-tab" hidden={tab !== "dialogs"}>
      <MessagesPane friends={friends} participants={people} active={tab === "dialogs" && shown} connected={connected} localName={localName} person={person} onPerson={openPerson} />
    </div>
  </section>;
}
