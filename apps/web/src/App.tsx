import { useCallback, useEffect, useMemo, useRef, useState, type CSSProperties } from "react";
import { APIError, currentSession, logout, messageFor, post, publicConfig } from "./api/http";
import { useGateway } from "./api/useGateway";
import type { LoginMode, MemberJoined, Participant, Snapshot, WebSession } from "./api/types";
import { applyAppearance, loadAppearance, type Appearance } from "./appearance";
import { useVoice } from "./audio/useVoice";
import { avatarStyle } from "./components/avatar";
import { applicationLogo, BrandMark, VoiceMark } from "./components/Brand";
import { Icon } from "./components/Icon";
import { MobileDock, mobilePages, useInactivePages, useNarrow, usePageSwipe, type MobilePage } from "./components/MobilePager";
import { SettingsOverlay } from "./components/SettingsOverlay";
import { StageScene } from "./components/StageScene";
import { useWorkspaceResize } from "./components/useWorkspaceResize";
import { AdminPanel } from "./features/admin/AdminPanel";
import { LobbyBar, Login } from "./features/auth/Login";
import { ChannelTree } from "./features/channels/ChannelTree";
import { ChatWorkspace, type DirectChat } from "./features/chat/ChatWorkspace";
import { useChats } from "./features/chat/useChats";
import { channelMuted, memberNotificationsEnabled, notifyWhenHidden, setChannelMuted, useMutedChannels } from "./features/chat/notifications";
import { ConnectionProgress, ConnectionStatsPopup } from "./features/connection/ConnectionViews";
import { ParticipantRow } from "./features/participants/ParticipantRow";
import { ScreenStageTile, ScreenViewer } from "./features/screen/ScreenTile";
import { useScreenShare } from "./features/screen/useScreenShare";
import { SettingsPage, type DeviceChoice } from "./features/settings/SettingsPage";
import { attentionLockSeconds, errorText, rawError, useLocale } from "./i18n/Locale";
import { FriendsContext } from "../../desktop/frontend/src/features/chat/friends";
import { LinkConfirmDialog } from "../../desktop/frontend/src/features/chat/LinkConfirm";
import { freshWakeGate, wakeClock, wakeDecision, wakeFailed, wakeRejected, wakeSent, type WakeGate } from "../../desktop/frontend/src/features/participants/wakeLimit";

type Overlay = "settings" | "admin" | null;

function savedDevice(kind: "capture" | "playback") {
  try { return localStorage.getItem("sonoryx.web." + kind) ?? ""; } catch { return ""; }
}

function useDevices(): DeviceChoice {
  const [capture, setCaptureState] = useState(() => savedDevice("capture"));
  const [playback, setPlaybackState] = useState(() => savedDevice("playback"));
  const save = (kind: "capture" | "playback", value: string) => {
    try { localStorage.setItem("sonoryx.web." + kind, value); } catch { /* Keep this tab's selection. */ }
  };
  return {
    capture, playback,
    setCapture: (id) => { setCaptureState(id); save("capture", id); },
    setPlayback: (id) => { setPlaybackState(id); save("playback", id); },
  };
}

function useAppearance() {
  const [appearance, setAppearance] = useState(loadAppearance);
  const change = useCallback((value: Appearance) => { applyAppearance(value); setAppearance(value); }, []);
  return [appearance, change] as const;
}

function WakeNotice({ until, now }: { until: number; now: number }) {
  const { m } = useLocale();
  const left = wakeClock(Math.max(1, (until - now) / 1000));
  return <div className="wake-notice">
    <span className="wake-notice-icon" aria-hidden="true"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round"><circle cx="12" cy="12" r="8" /><path d="M12 8v4.5l3 2" /></svg></span>
    <div>
      <strong>{m.people.wakeBlockedTitle}</strong>
      <p>{m.people.wakeBlockedBody}</p>
      <p className="wake-notice-time" aria-hidden="true">{m.people.wakeBlockedIn(left)}</p>
      <span className="wake-notice-live" role="status">{m.people.wakeBlockedTitle}. {m.people.wakeBlockedBody}</span>
    </div>
  </div>;
}

function Workspace({ session, expired, signedOut, devices, appearance, onAppearance }: {
  session: WebSession; expired: () => void; signedOut: () => void;
  devices: DeviceChoice; appearance: Appearance; onAppearance: (value: Appearance) => void;
}) {
  const { m, w } = useLocale();
  const channelsRef = useRef<Snapshot["channels"]>([]);
  const mRef = useRef(m);
  mRef.current = m;
  const memberJoined = useCallback((event: MemberJoined) => {
    const channel = channelsRef.current.find(({ id }) => id === event.channelId);
    if (channel && memberNotificationsEnabled() && !channelMuted(channel.id)) {
      notifyWhenHidden(event.name, mRef.current.channels.arrivedIn(channel.name), "sonoryx-presence-" + channel.id);
    }
  }, []);
  const { view, events, socketState, connection, send } = useGateway(session, expired, memberJoined);
  useEffect(() => { channelsRef.current = view?.channels ?? []; }, [view?.channels]);
  const [overlay, setOverlay] = useState<Overlay>(null);
  const [busy, setBusy] = useState(false);
  const [actionError, setActionErrorState] = useState("");
  const [errorTick, setErrorTick] = useState(0);
  const [showInfo, setShowInfo] = useState(false);
  const [query, setQuery] = useState("");
  const [requested, setRequested] = useState<DirectChat & { at: number }>();
  const setActionError = useCallback((message: string) => {
    setActionErrorState(message);
    if (message) setErrorTick((tick) => tick + 1);
  }, []);
  useEffect(() => {
    if (!actionError) return;
    const timer = window.setTimeout(() => setActionErrorState(""), 5000);
    return () => window.clearTimeout(timer);
  }, [actionError, errorTick]);

  const online = socketState === "online";
  const connected = online && view?.status === "connected";
  const voice = useVoice(online, connection, session.iceServers, view?.muted ?? true, view?.deafened ?? false, send, devices.capture, devices.playback, w.voice);
  useEffect(() => { if (voice.deviceNote) setActionError(voice.deviceNote); }, [voice.deviceNote, setActionError]);
  useEffect(() => { if (voice.error) setActionError(voice.error); }, [voice.error, setActionError]);
  const room = view?.channels.find(({ id }) => id === view.channelId);
  const screen = useScreenShare(connected && room ? view.sessionId + ":" + room.id : "", session.iceServers);
  useEffect(() => { if (screen.error) setActionError(screen.error); }, [screen.error, setActionError]);
  const participants = view?.participants ?? [];
  const members = participants.filter(({ channelId }) => channelId === room?.id);
  const local = participants.find(({ id }) => id === view?.sessionId);
  const localName = local?.name ?? m.channels.you;
  const streams = (view?.screenStreams ?? []).filter((stream) => stream.channelId === room?.id);
  const screenOwners = useMemo(() => new Set((view?.screenStreams ?? []).map((stream) => stream.ownerId)), [view?.screenStreams]);
  const channelStreams = streams.map(({ id, ownerId }) => ({
    id, own: ownerId === view?.sessionId, owner: participants.find((person) => person.id === ownerId)?.name ?? m.screen.participant,
  }));
  const watchable = channelStreams.filter(({ own }) => !own);
  const watched = watchable.find(({ id }) => id === screen.viewerID);
  const viewerEnded = screen.viewerID !== "" && !watched;
  const closeView = screen.closeView;
  useEffect(() => { if (viewerEnded) closeView(); }, [viewerEnded, closeView]);
  const micOff = !!view?.muted || voice.mic !== "ready";
  const away = !!local?.away;
  const muted = useMutedChannels();
  const roomMuted = !!room && muted.has(room.id);
  const infoVisible = showInfo && !!room && connected;
  const workspaceResize = useWorkspaceResize({ browser: m.channels.resizeChannels, chat: infoVisible ? m.channels.resizeInfo : m.channels.resizeChat, pixels: m.channels.pixels });
  // Phones show one pane at a time; the dock and swipes move between them.
  const narrow = useNarrow();
  const [page, setPage] = useState<MobilePage>("stage");
  const [settingsShown, setSettingsShown] = useState(false);
  const [chatUnread, setChatUnread] = useState(0);
  const { server: serverChat, friends } = useChats(view, connected);
  const pageIndex = mobilePages.indexOf(page);
  const goPage = useCallback((index: number) => setPage(mobilePages[index]), []);
  usePageSwipe(workspaceResize.layoutRef, narrow, pageIndex, goPage);
  useInactivePages(workspaceResize.layoutRef, narrow, page);
  useEffect(() => { if (page === "settings") setSettingsShown(true); }, [page]);
  useEffect(() => { if (narrow && overlay === "settings") { setOverlay(null); setPage("settings"); } }, [narrow, overlay]);
  const openSettings = () => { if (narrow) setPage("settings"); else setOverlay("settings"); };
  const mainRef = useRef<HTMLElement>(null);
  useEffect(() => { if (mainRef.current) mainRef.current.inert = overlay !== null; }, [overlay]);
  const adminAvailable = connected && !!view?.canAdmin;
  useEffect(() => { if (overlay === "admin" && !adminAvailable) setOverlay(null); }, [overlay, adminAvailable]);

  const change = useCallback(async (command: Parameters<typeof send>[0]) => {
    setBusy(true);
    try { await send(command); }
    catch (reason) { setActionError(messageFor(reason)); }
    finally { setBusy(false); }
  }, [send, setActionError]);

  const wakeGate = useRef<WakeGate>(freshWakeGate());
  const [wakeUntil, setWakeUntil] = useState(0);
  const [wakeNow, setWakeNow] = useState(() => Date.now());
  useEffect(() => { wakeGate.current = freshWakeGate(); setWakeUntil(0); }, [view?.sessionId]);
  useEffect(() => {
    if (!wakeUntil) return;
    const timer = window.setInterval(() => {
      const now = Date.now();
      if (now >= wakeGate.current.until) { wakeGate.current = freshWakeGate(); setWakeUntil(0); return; }
      setWakeNow(now);
    }, 1000);
    return () => window.clearInterval(timer);
  }, [wakeUntil]);
  const wake = useCallback(async (participant: Participant) => {
    if (wakeDecision(wakeGate.current, Date.now()) !== "send") {
      setWakeNow(Date.now());
      setWakeUntil(wakeGate.current.until);
      return;
    }
    try {
      await send({ type: "wake", participantId: participant.id });
      wakeSent(wakeGate.current, Date.now());
    } catch (reason) {
      const lockedFor = attentionLockSeconds(reason);
      if (lockedFor != null) {
        wakeRejected(wakeGate.current, Date.now(), lockedFor);
        setWakeNow(Date.now());
        setWakeUntil(wakeGate.current.until);
        return;
      }
      wakeFailed(wakeGate.current);
      setActionError(messageFor(reason));
    }
  }, [send, setActionError]);

  const moveParticipant = (participantId: string, channelId: string) => {
    void post<void>("/api/moderation", { action: "move", participantId, channelId }).catch((reason) => setActionError(messageFor(reason)));
  };
  const openMessage = (person: Participant) => {
    if (person.userId === "0" || person.userId === view?.userId) return;
    setShowInfo(false);
    setRequested({ userId: person.userId, name: person.name, at: Date.now() });
    setPage("chat");
  };

  useEffect(() => {
    if (!connected) return;
    const onKeyDown = (event: KeyboardEvent) => {
      const target = event.target;
      if (event.repeat || event.defaultPrevented || event.isComposing || event.getModifierState("AltGraph") ||
        !event.ctrlKey || !event.altKey || event.shiftKey || event.metaKey ||
        (target instanceof HTMLElement && (target.isContentEditable || target.closest("input, textarea, select")))) return;
      if (event.code === "KeyM" && !voice.micBusy) { event.preventDefault(); void voice.toggleMicrophone(); }
      else if (event.code === "KeyD" && !busy) { event.preventDefault(); void change({ type: "deafen", value: !view?.deafened }); }
      else if (event.code === "KeyE" && !busy) { event.preventDefault(); void change({ type: "away", value: !away }); }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [connected, busy, voice.micBusy, voice.toggleMicrophone, view?.deafened, away, change]);

  const [leaving, setLeaving] = useState(false);
  async function leave() {
    setLeaving(true);
    try {
      await screen.stop();
      await logout();
      signedOut();
    } catch (reason) {
      setActionError(messageFor(reason));
      setLeaving(false);
    }
  }

  const gatewayIssue = socketState === "online" ? "" : socketState === "connecting" ? w.gateway.connecting : socketState === "duplicate" ? w.gateway.duplicate : w.gateway.lost;
  const status = !online ? (socketState === "connecting" ? "connecting" : "reconnecting") : view?.status ?? "connecting";
  const speaking = members.filter((person) => person.speaking && !person.muted && !person.deafened && !person.away);
  const micLabel = voice.mic === "requesting" ? w.voice.micRequesting : micOff ? m.connection.micOn : m.connection.micOff;
  const ownPreview = screen.local;
  const screenTiles = channelStreams.map(({ id, own, owner }) => <ScreenStageTile key={id} owner={owner} own={own} advertised canWatch={screen.enabled}
    preview={own && ownPreview?.id === id ? ownPreview.preview : undefined} onWatch={() => void screen.watch(id)} />);
  if (ownPreview && !channelStreams.some(({ id }) => id === ownPreview.id)) {
    screenTiles.push(<ScreenStageTile key={ownPreview.id} owner={localName} own advertised={false} canWatch={false} preview={ownPreview.preview} />);
  }
  const stageCards = members.map((person) => <div className="stage-participant-group" key={person.id}>
    <ParticipantRow participant={person} local={person.id === view?.sessionId} variant="stage" sharingScreen={screenOwners.has(person.id)}
      canKick={!!view?.canKick} canBan={!!view?.canBan} canDrag={false} canWake={connected} onWake={(person) => void wake(person)}
      depth={0} onError={setActionError} onMessage={openMessage} />
  </div>);
  // The voice controls: under the stage on wide screens, in the bottom dock on phones.
  const controls = connected && room && view ? <div className="audio-control-island" role="group" aria-label={m.connection.audioGroup}>
    <button type="button" className={`voice-control ${micOff ? "active" : ""}`} aria-pressed={micOff} disabled={voice.micBusy}
      aria-label={micLabel} title={micLabel} onClick={() => void voice.toggleMicrophone()}><Icon name="mic" /><span>{m.connection.mic}</span></button>
    <button type="button" className={`voice-control ${view.deafened ? "active" : ""}`} aria-pressed={view.deafened} disabled={busy}
      aria-label={view.deafened ? m.connection.soundOn : m.connection.soundOff} title={view.deafened ? m.connection.soundOn : m.connection.soundOff}
      onClick={() => void change({ type: "deafen", value: !view.deafened })}><Icon name="headphones" /><span>{m.connection.audio}</span></button>
    <button type="button" className={`voice-control away-control ${away ? "active" : ""}`} aria-pressed={away} disabled={busy}
      aria-label={away ? m.connection.hereHint : m.connection.awayHint} title={away ? m.connection.hereHint : m.connection.awayHint}
      onClick={() => void change({ type: "away", value: !away })}><Icon name="moon" /><span>{away ? m.connection.here : m.connection.away}</span></button>
    <button type="button" className={`voice-control screen-share-button ${screen.publishing ? "sharing" : ""}`} aria-pressed={screen.publishing}
      disabled={!screen.enabled || screen.busy} aria-label={screen.publishing ? m.connection.stopShare : m.connection.startShare}
      title={screen.publishing ? m.connection.stopShare : m.connection.startShare}
      onClick={() => screen.publishing ? screen.stop() : void screen.publish()}><Icon name="screen" /><span>{screen.publishing ? m.connection.stopShare : m.connection.sharing}</span></button>
    {voice.playBlocked && <button type="button" className="voice-control web-play" aria-label={w.voice.play} title={w.voice.play}
      onClick={() => void voice.play()}><Icon name="play" /><span>{m.connection.audio}</span></button>}
    <button type="button" className="voice-control voice-disconnect" aria-label={m.connection.disconnect} title={m.connection.disconnect} disabled={leaving}
      onClick={() => void leave()}><Icon name="hangup" /><span>{m.connection.leave}</span></button>
  </div> : null;
  const layoutStyle = { ...workspaceResize.style, "--web-page": pageIndex } as CSSProperties;

  return <div className="app-shell server-shell">
    <main className="main-area server-main" ref={mainRef}>
      <header className="status-bar server-titlebar">
        <div className="app-brand"><BrandMark /><strong>SRX — {room?.name || view?.serverName || m.connection.server}</strong></div>
        {gatewayIssue && <div className="sync-pill" role="status">{gatewayIssue}</div>}
        {online && voice.status === "connecting" && <div className="sync-pill" role="status">{w.voice.connecting}</div>}
        {online && voice.status === "offline" && <div className="sync-pill web-voice-issue" role="status">{w.voice.offline}
          <button type="button" onClick={voice.retry}>{w.voice.reconnect}</button></div>}
      </header>
      {actionError && <div className="error-banner" role="alert">{errorText(actionError, m)}</div>}
      {wakeUntil > wakeNow && <WakeNotice until={wakeUntil} now={wakeNow} />}
      <section className="channels-page">
        <div ref={workspaceResize.layoutRef} style={layoutStyle} className={`channels-layout ${infoVisible ? "" : "info-hidden"} ${workspaceResize.resizing ? "is-resizing" : ""}${narrow ? " web-pager" : ""}`}>
          <section id="channel-browser-pane" className="panel channel-browser" data-mobile-page="channels">
            <header className="workspace-server-header server-switcher">
              <div className="server-switcher-trigger" title={window.location.host}>
                <span className="server-switcher-brand"><VoiceMark /></span>
                <strong>{view?.serverName || m.connection.server}</strong>
              </div>
            </header>
            <label className="channel-search"><Icon name="search" /><input id="server-channel-search" value={query} onChange={(event) => setQuery(event.target.value)}
              placeholder={m.channels.search} aria-label={m.channels.search} /></label>
            <section className="sidebar-section" aria-label={m.channels.browser}>
              <div className="panel-heading"><h2>{m.channels.voiceChannels}</h2></div>
              <div className="channel-scroll">
                {view ? <ChannelTree query={query} channels={view.channels} participants={participants} sessionId={view.sessionId} screenOwners={screenOwners}
                  canKick={view.canKick} canBan={view.canBan} canDrag={view.canDrag && connected} wakeEnabled={connected} currentID={view.channelId}
                  mutedIDs={muted} onError={setActionError} onMessage={openMessage} onWake={(person) => void wake(person)}
                  onJoin={(id) => {
                    if (id !== view.channelId && connected) void change({ type: "join", channelId: id });
                    if (connected) setPage("stage");
                  }}
                  onMove={moveParticipant} />
                  : <div className="empty-state">{gatewayIssue || w.gateway.connecting}</div>}
              </div>
            </section>
            <footer className="workspace-user-footer">
              <span className={`footer-avatar ${local?.speaking && !micOff ? "speaking" : ""}`} style={avatarStyle(localName)}>{localName.slice(0, 1).toUpperCase()}</span>
              <div className="workspace-user-identity"><strong title={localName}>{localName}</strong>
                <ConnectionStatsPopup sessionId={view?.sessionId ?? "0"} status={status} /></div>
              {adminAvailable && <button id="open-admin" type="button" aria-label={m.admin.open} title={m.admin.open} onClick={() => setOverlay("admin")}><Icon name="shield" /></button>}
              <button id="open-settings" type="button" aria-label={m.connection.settings} title={m.connection.settings} onClick={openSettings}><Icon name="settings" /></button>
            </footer>
          </section>
          <div className="workspace-divider workspace-browser-divider" {...workspaceResize.separatorProps("browser")} />
          <section className={`channel-stage${streams.length || ownPreview ? " has-screen-stage" : ""}${connected && room ? "" : " connection-pending"}`} data-mobile-page="stage">
            {connected && room && view ? <>
              <header className="channel-stage-heading">
                <span className="channel-heading-icon"><Icon name="voice" /></span>
                <div><h2 title={room.name}>{room.name}</h2>
                  <p title={room.topic}>{room.topic || m.channels.voice} · {members.length}{room.maxUsers ? ` / ${room.maxUsers}` : ""} · opus {m.channels.kbps(Math.round(room.bitrate / 1000))}</p></div>
                <span className="channel-member-stack" aria-label={m.channels.members}>{members.slice(0, 4).map((person) =>
                  <span key={person.id} style={avatarStyle(person.name)} title={person.name}>{person.name.slice(0, 1).toUpperCase()}</span>)}
                  {members.length > 4 && <small>+{members.length - 4}</small>}</span>
                <button className={`info-toggle channel-notify-toggle${roomMuted ? " is-muted" : ""}`} type="button" title={roomMuted ? m.channels.unmuteChannel : m.channels.muteChannel}
                  aria-label={roomMuted ? m.channels.unmuteChannel : m.channels.muteChannel} aria-pressed={roomMuted} onClick={() => setChannelMuted(room.id, !roomMuted)}>
                  <Icon name={roomMuted ? "bellOff" : "bell"} /></button>
                <button className="info-toggle" type="button" title={m.channels.info} aria-label={m.channels.info} aria-expanded={showInfo} onClick={() => {
                  if (narrow) { setShowInfo(true); setPage("chat"); } else setShowInfo(!showInfo);
                }}><Icon name="info" /></button>
              </header>
              {watched ? <div className="web-screen-stage">
                <ScreenViewer current={watched} streams={watchable} preview={screen.remote} onWatch={(id) => void screen.watch(id)} onClose={screen.closeView} />
                <div className="participants-strip">{stageCards}</div>
              </div> : <div className="participants-stage" data-backdrop={appearance.stageBackdrop} role="region" tabIndex={0} aria-label={m.channels.stage}>
                <StageScene backdrop={appearance.stageBackdrop} />
                <div className={`stage-speaking-summary ${speaking.length ? "is-speaking" : ""}`}><Icon name="voice" />
                  <span>{speaking.length ? `${m.channels.speakingNow} ${speaking.map((person) => person.name).join(", ")}` : m.channels.quiet}</span></div>
                <div className="stage-member-summary"><Icon name="users" />{members.length}{room.maxUsers ? ` / ${room.maxUsers}` : ""}</div>
                <div className="participants-strip" data-single={members.length + screenTiles.length === 1}>
                  {stageCards}
                  {screenTiles}
                  {!members.length && !screenTiles.length && <div className="stage-empty">{m.channels.emptyStage}</div>}
                </div>
              </div>}
              {!narrow && <div className="channel-audio-dock">{controls}</div>}
            </> : <ConnectionProgress status={view?.status ?? "connecting"} error={view?.error ?? gatewayIssue} events={events} onCancel={() => void leave()} />}
          </section>
          <div className="workspace-divider workspace-chat-divider" {...workspaceResize.separatorProps("chat")} />
          <FriendsContext.Provider value={friends}>
            <ChatWorkspace server={serverChat} friends={friends} channelId={connected && room ? room.id : "0"} channelName={room?.name ?? ""} localName={localName}
              requested={requested} events={events} participants={participants} connected={connected} hidden={infoVisible}
              offscreen={narrow && page !== "chat"} onUnread={setChatUnread} />
          </FriendsContext.Provider>
          {infoVisible && room && <section id="channel-info-pane" className="panel channel-detail" data-mobile-page="chat">
            <div className="channel-info-heading"><span>{m.channels.info}</span><button type="button" aria-label={m.channels.closeInfo} onClick={() => setShowInfo(false)}>×</button></div>
            <h2>{room.name}</h2>
            <p className="channel-topic">{room.topic || m.channels.voice}</p>
            <p className="channel-description">{room.description || m.channels.noDescription}</p>
            <div className="detail-grid">
              <div><span>{m.channels.members}</span><strong>{members.length}{room.maxUsers ? ` / ${room.maxUsers}` : ""}</strong></div>
              <div><span>{m.channels.codec}</span><strong>OPUS</strong></div>
              <div><span>{m.channels.rate}</span><strong>{m.channels.khz(48)}</strong></div>
              <div><span>{m.channels.bitrate}</span><strong>{m.channels.kbps(Math.round(room.bitrate / 1000))}</strong></div>
            </div>
          </section>}
          {narrow && <section id="mobile-settings-pane" className="web-mobile-settings" data-mobile-page="settings" aria-label={m.settings.title}>
            {settingsShown && <div className="settings-window">
              {adminAvailable && <button type="button" className="web-mobile-admin" onClick={() => setOverlay("admin")}><Icon name="shield" /><span>{m.admin.open}</span></button>}
              <SettingsPage inSession={connected} devices={devices} deafened={!!view?.deafened} onDeafen={(value) => void change({ type: "deafen", value })}
                appearance={appearance} onAppearance={onAppearance} />
            </div>}
          </section>}
        </div>
      </section>
      {narrow && <MobileDock page={page} label={w.mobile.nav} controls={controls} onPage={setPage} tabs={[
        { page: "channels", icon: "channels", label: w.mobile.channels },
        { page: "stage", icon: "voice", label: w.mobile.voice },
        { page: "chat", icon: "chat", label: w.mobile.chat, badge: chatUnread },
        { page: "settings", icon: "settings", label: w.mobile.settings },
      ]} />}
    </main>
    <audio ref={voice.audio} autoPlay playsInline muted={voice.deafened} />
    {overlay === "settings" && <SettingsOverlay onClose={() => setOverlay(null)}>
      <SettingsPage inSession={connected} devices={devices} deafened={!!view?.deafened} onDeafen={(value) => void change({ type: "deafen", value })}
        appearance={appearance} onAppearance={onAppearance} />
    </SettingsOverlay>}
    {overlay === "admin" && adminAvailable && view && <SettingsOverlay onClose={() => setOverlay(null)} label={m.admin.title} closeLabel={m.admin.close}>
      <AdminPanel view={view} />
    </SettingsOverlay>}
    <LinkConfirmDialog />
  </div>;
}

export default function App() {
  const { w } = useLocale();
  const lobbyRef = useRef<HTMLElement>(null);
  const [session, setSession] = useState<WebSession>();
  const [mode, setMode] = useState<LoginMode>();
  const [loadError, setLoadError] = useState("");
  const [loadAttempt, setLoadAttempt] = useState(0);
  const [notice, setNotice] = useState("");
  const [settingsOpen, setSettingsOpen] = useState(false);
  const devices = useDevices();
  const [appearance, setAppearance] = useAppearance();
  useEffect(() => {
    const controller = new AbortController();
    const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(6000)]);
    setLoadError("");
    const previous = currentSession(signal).catch((error: unknown) => {
      if (error instanceof APIError && error.status === 401) return undefined;
      throw error;
    });
    void Promise.all([publicConfig(signal), previous]).then(([config, current]) => {
      if (controller.signal.aborted) return;
      setSession(current);
      setMode(config.loginMode);
    }).catch((error) => { if (!controller.signal.aborted) setLoadError(rawError(error) || w.gateway.failed); });
    return () => controller.abort();
  }, [loadAttempt, w.gateway.failed]);
  useEffect(() => { if (lobbyRef.current) lobbyRef.current.inert = settingsOpen; }, [settingsOpen, session]);
  const expired = useCallback(() => { setSession(undefined); setNotice(w.gateway.ended); }, [w.gateway.ended]);
  const signedOut = useCallback(() => { setSession(undefined); setNotice(""); }, []);

  if (session) return <Workspace session={session} expired={expired} signedOut={signedOut} devices={devices} appearance={appearance} onAppearance={setAppearance} />;
  return <div className="app-shell lobby-shell">
    <main className="main-area lobby-main" ref={lobbyRef}>
      <LobbyBar onSettings={() => setSettingsOpen(true)} />
      {mode ? <Login mode={mode} connected={setSession} notice={notice} />
        : <div className="connection-page"><div className="web-loading" role="status">
          <img className="connection-logo" src={applicationLogo} alt="" />
          <span>{loadError || w.gateway.connecting}</span>
          {loadError && <button type="button" className="secondary-button" onClick={() => setLoadAttempt((value) => value + 1)}>{w.gateway.retry}</button>}
        </div></div>}
    </main>
    {settingsOpen && <SettingsOverlay onClose={() => setSettingsOpen(false)}>
      <SettingsPage inSession={false} devices={devices} deafened={false} onDeafen={() => undefined} appearance={appearance} onAppearance={setAppearance} />
    </SettingsOverlay>}
  </div>;
}
