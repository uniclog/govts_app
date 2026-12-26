import {useEffect, useRef, useState} from "react";
import type {ReactNode} from "react";
import type {ClientViewDTO} from "../../api";
import {desktopAPI, screenEnabled} from "../../api";
import {RecentServers} from "./RecentServers";
import {Icon} from "../../components/Icon";
import applicationIcon from "../../../../../../assets/desktop/logo.png";
import sonoryxSymbol from "../../components/sonoryx-symbol.svg";
import {errorCode, errorText, rawError} from "../../locales";
import {LocaleSwitch, useLocale} from "../../locales/Locale";
import {MessagesPane} from "../chat/MessagesPane";
import type {Friends, Person} from "../chat/friends";
import type {ScreenSharingState} from "../screen/ScreenShareDialog";

export type Page = "channels" | "settings" | "admin";
const serverAddressStorageKey = "sonoryx.serverAddress";
const rememberAddressStorageKey = "sonoryx.rememberServerAddress";

function shouldRememberAddress(): boolean {
    try { return localStorage.getItem(rememberAddressStorageKey) !== "false"; }
    catch { return true; }
}

function savedServerAddress(): string {
    if (!shouldRememberAddress()) return "";
    try { return localStorage.getItem(serverAddressStorageKey) || ""; }
    catch { return ""; }
}

export function rememberServerAddress(value: string) {
    try {
        if (shouldRememberAddress()) localStorage.setItem(serverAddressStorageKey, value);
        else localStorage.removeItem(serverAddressStorageKey);
    }
    catch { /* Keep the controlled input value for this session. */ }
}

export function ConnectionPage({view, error, onError, onRefresh, onClearEvents, onConnected, refreshingServers, onRefreshServers, friends, person, onPerson}: {
    friends: Friends;
    person: Person | null;
    onPerson: (person: Person | null) => void;
    refreshingServers: boolean;
    onRefreshServers: () => void;
    view: ClientViewDTO;
    error: string;
    onError: (value: string) => void;
    onRefresh: () => Promise<void>;
    onClearEvents: () => void;
    onConnected: () => void;
}) {
    const {m} = useLocale();
    const [server, setServer] = useState(savedServerAddress);
    const [name, setName] = useState("");
    const [password, setPassword] = useState("");
    const [pending, setPending] = useState(false);
    const [remember, setRemember] = useState(shouldRememberAddress);
    const connecting = useRef(false);
    const [tab, setTab] = useState<"servers" | "messages">(person ? "messages" : "servers");
    const unread = friends.store?.dialogs.reduce((sum, d) => d.state === "blocked" ? sum : sum + d.unread, 0) ?? 0;
    useEffect(() => {
        let active = true;
        void desktopAPI.savedDisplayName()
            .then((savedName) => { if (active) setName((current) => current || savedName); })
            .catch((loadError) => { if (active) onError(rawError(loadError)); });
        return () => { active = false; };
    }, [onError]);
    const connect = async (value: string) => {
        if (connecting.current) return;
        const address = value.trim().replace(/^srx:\/\//i, "");
        const connectionPassword = address === server.trim().replace(/^srx:\/\//i, "") ? password : "";
        if (connectionPassword !== password) setPassword("");
        setServer(address);
        rememberServerAddress(address);
        onError("");
        if (!name.trim()) { onError(errorCode("name-required")); return; }
        connecting.current = true;
        setPending(true);
        try {
            onClearEvents();
            await desktopAPI.connect({name, server: address, password: connectionPassword, skipHistory: !remember});
            await onRefresh();
            onConnected();
        } catch (connectError) {
            onError(rawError(connectError));
        } finally {
            connecting.current = false;
            setPending(false);
        }
    };
    const selectServer = (address: string) => {
        if (address !== server) setPassword("");
        setServer(address); rememberServerAddress(address);
    };
    return <div className="connection-page"><div className="connection-layout">
        <section className="connection-card connection-hero">
        <div className="connection-rings" aria-hidden="true"><i/><i/><i/><i/><i/></div>
        <div className="connection-content">
        <div className="connection-intro">
        <div className="connection-brand"><img className="connection-logo" src={applicationIcon} alt=""/><strong>SRX</strong></div>
        <h1>{m.connection.heroLineOne}<br/>{m.connection.heroLineTwo}</h1>
        <p className="lead">{m.connection.heroLead}</p>
        </div>
        <form className="connection-form" onSubmit={(event) => { event.preventDefault(); void connect(server); }}>
            <label><span>{m.connection.address}</span><span className="connection-input"><Icon name="globe"/><input id="server-address" autoFocus value={server} onChange={(event) => {
                setPassword(""); setServer(event.target.value); rememberServerAddress(event.target.value);
            }} placeholder={m.connection.addressPlaceholder} spellCheck={false} autoCapitalize="none" disabled={pending}/></span></label>
            <label><span>{m.connection.nickname}</span><span className="connection-input"><Icon name="users"/><input id="display-name" value={name} onChange={(event) => setName(event.target.value)}
                placeholder={m.connection.namePlaceholder} maxLength={64} disabled={pending}/></span></label>
            <label><span>{m.connection.password}</span><span className="connection-input"><Icon name="lock"/><input id="server-password" type="password" value={password} onChange={(event) => setPassword(event.target.value)} disabled={pending} autoComplete="off" placeholder={m.connection.passwordPlaceholder}/></span></label>
            <label className="connection-remember" title={m.connection.rememberHint}><input type="checkbox" checked={remember} onChange={(event) => {
                const checked = event.target.checked;
                setRemember(checked);
                try { localStorage.setItem(rememberAddressStorageKey, String(checked)); } catch { /* Session-only preference. */ }
                if (!checked) { try { localStorage.removeItem(serverAddressStorageKey); } catch { /* Storage unavailable. */ } }
                else rememberServerAddress(server);
            }}/><span className="connection-switch" aria-hidden="true"/><span>{m.connection.remember}</span></label>
            {(error || view.lastError) && <div className="form-error" role="alert">{errorText(error || view.lastError, m)}</div>}
            <button className="primary-button" disabled={pending || !server.trim() || !name.trim()}
                type="submit"><Icon name="arrowRight"/>{pending ? m.connection.connecting : m.connection.connect}</button>
        </form>
        <div className="connection-tail"><ul className="connection-features">
            <li><span><Icon name="mic"/></span><strong>{m.connection.featureVoice}</strong><small>{m.connection.featureVoiceHint}</small></li>
            <li><span><Icon name="lock"/></span><strong>{m.connection.featureSecurity}</strong><small>{m.connection.featureSecurityHint}</small></li>
            {screenEnabled && <li><span><Icon name="screen"/></span><strong>{m.connection.featureScreen}</strong><small>{m.connection.featureScreenHint}</small></li>}
        </ul></div>
        </div>
        </section>
        <aside className="connection-card connection-server-card">
            <div className="lobby-tabs" role="tablist" aria-label={m.friends.title} onKeyDown={(event) => {
                if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
                const next = tab === "servers" ? "messages" : "servers";
                setTab(next); document.getElementById(`lobby-${next}-tab`)?.focus();
            }}>
                <button id="lobby-servers-tab" type="button" role="tab" tabIndex={tab === "servers" ? 0 : -1} aria-selected={tab === "servers"} aria-controls="lobby-servers" onClick={() => setTab("servers")}><Icon name="server"/>{m.friends.servers}</button>
                <button id="lobby-messages-tab" type="button" role="tab" tabIndex={tab === "messages" ? 0 : -1} aria-selected={tab === "messages"} aria-controls="lobby-messages" onClick={() => { if (tab === "messages") onPerson(null); else setTab("messages"); }}><Icon name="mail"/>{m.friends.title}{unread > 0 && <span className="count-badge">{unread > 999 ? "999+" : unread}</span>}</button>
            </div>
            <div id="lobby-messages" className="server-shell lobby-messages" role="tabpanel" aria-labelledby="lobby-messages-tab" hidden={tab !== "messages"}>
                <MessagesPane friends={friends} participants={[]} active={tab === "messages"} connected={false} localName={name || m.channels.you} person={person?.contact ? person : null} onPerson={onPerson}/>
            </div>
            <div id="lobby-servers" className="lobby-servers" role="tabpanel" aria-labelledby="lobby-servers-tab" hidden={tab !== "servers"}>
            <RecentServers view={view} expanded={true} onToggle={() => {}} standalone disabled={pending} selectedAddress={server.replace(/^srx:\/\//i, "").trim()}
                refreshingServers={refreshingServers} onRefreshServers={onRefreshServers}
                onSelect={selectServer} onReconnect={connect} onError={onError}/>
            <div className="connection-server-guide">
                <p>{m.connection.serverGuideHint}</p>
                <button type="button" disabled title={m.connection.serverGuideSoon}><Icon name="server"/>{m.connection.serverGuide}</button>
            </div>
            </div>
        </aside>
    </div></div>;
}

export function VoiceMark() {
    return <img src={sonoryxSymbol} alt=""/>;
}

// LobbyBar is the header shown before joining a server: client version,
// update notice and settings, without any session controls.
export function LobbyBar({version, updateAction, onPageChange}: {
    version?: string;
    updateAction?: ReactNode;
    onPageChange: (page: Page) => void;
}) {
    const {m} = useLocale();
    return <header className="status-bar lobby-bar">
        <div className="app-brand"><span className="brand-mark"><VoiceMark/></span><strong>SRX — {m.connection.lobbyTitle}</strong>{version && <span className="server-version" aria-label={m.connection.clientVersion(version)}>{version}</span>}{updateAction}</div>
        <LocaleSwitch variant="header"/>
        <button id="open-settings" className="status-pill settings-pill" type="button" onClick={() => onPageChange("settings")}>
            <Icon name="settings"/><span>{m.connection.settings}</span>
        </button>
    </header>;
}

export function StatusBar({view, updateAction}: {
    updateAction?: ReactNode;
    view: ClientViewDTO;
}) {
    const {m} = useLocale();
    const channel = view.channels?.find((item) => item.id === view.channelId);
    return <header className="status-bar server-titlebar">
        <div className="app-brand"><span className="brand-mark"><VoiceMark/></span><strong>SRX — {channel?.name || view.server.name || m.connection.server}</strong>{updateAction}</div>
        {!view.snapshotFresh && <div className="sync-pill">{m.connection.syncing}</div>}
    </header>;
}

export function AudioControls({view, invoke, sharing}: {
    view: ClientViewDTO;
    invoke: (operation: () => Promise<unknown>) => Promise<void>;
    sharing: ScreenSharingState | null;
}) {
    const {m} = useLocale();
    const away = (view.participants ?? []).some((participant) => participant.local && participant.away);
    return <div className="audio-control-island" role="group" aria-label={m.connection.audioGroup}>
            <button className={`voice-control ${view.audio.muted || !view.audio.captureAvailable ? "active" : ""}`}
                aria-pressed={view.audio.muted} disabled={!view.audio.captureAvailable}
                aria-label={!view.audio.captureAvailable ? m.connection.noMic : view.audio.muted ? m.connection.micOn : m.connection.micOff}
                title={!view.audio.captureAvailable ? m.connection.noMic : view.audio.muted ? m.connection.micOn : m.connection.micOff}
                onClick={() => void invoke(() => desktopAPI.setMuted(!view.audio.muted))}><Icon name="mic"/><span>{m.connection.mic}</span></button>
            <button className={`voice-control ${view.audio.deafened ? "active" : ""}`} aria-pressed={view.audio.deafened}
                aria-label={view.audio.deafened ? m.connection.soundOn : m.connection.soundOff}
                title={view.audio.deafened ? m.connection.soundOn : m.connection.soundOff}
                onClick={() => void invoke(() => desktopAPI.setDeafened(!view.audio.deafened))}><Icon name="headphones"/><span>{m.connection.audio}</span></button>
            <button className={`voice-control away-control ${away ? "active" : ""}`}
                aria-pressed={away}
                aria-label={away ? m.connection.hereHint : m.connection.awayHint}
                disabled={view.connectionStatus !== "connected" || view.channelId === "0"}
                title={away ? m.connection.hereHint : m.connection.awayHint}
                onClick={() => void invoke(() => desktopAPI.setAway(!away))}>
                <Icon name="moon"/><span>{away ? m.connection.here : m.connection.away}</span>
            </button>
        {sharing && <button ref={sharing.buttonRef} className={`voice-control screen-share-button ${sharing.active ? "sharing" : ""}`}
            aria-label={sharing.active ? m.connection.stopShare : m.connection.startShare}
            title={sharing.active ? m.connection.stopShare : m.connection.startShare} aria-pressed={sharing.active}
            aria-haspopup={sharing.active ? undefined : "dialog"} disabled={sharing.pending || !sharing.available}
            onClick={() => void sharing.toggle()}><Icon name="screen"/><span>{sharing.active ? m.connection.stopShare : m.connection.sharing}</span></button>}
        <button className="voice-control voice-disconnect" aria-label={m.connection.disconnect} title={m.connection.disconnect} onClick={() => void invoke(() => desktopAPI.disconnect())}><Icon name="hangup"/><span>{m.connection.leave}</span></button>
    </div>;
}
