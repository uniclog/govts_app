import {useEffect, useState} from "react";
import {Window as WailsWindow} from "@wailsio/runtime";
import {desktopAPI, type FriendsServerChoice} from "@client/api";
import {useLocale} from "@client/locale";
import {Icon} from "../../components/Icon";
import {avatarStyle} from "../../components/avatar";

const calls = desktopAPI.friendCalls;
type Target = Awaited<ReturnType<typeof calls.target>>;
type CallView = Awaited<ReturnType<typeof calls.view>>;
type Session = {
    target: Target;
    stage: "select" | "incoming" | "starting" | "calling" | "failed";
    view?: CallView;
    server?: string;
};

// This webview owns the call controls. The main window keeps its own chat
// state and never reads the one-shot failure from the voice service.
export function FriendCallWindow({id}: {id: string}) {
    const {m} = useLocale();
    const [session, setSession] = useState<Session>();
    const [controlError, setControlError] = useState(false);
    const stage = session?.stage;
    const phase = session?.view?.phase;
    const signal = stage === "incoming" ? "incoming" : stage === "calling" && (phase === "ringing" || phase === "connected") ? phase : "";
    useEffect(() => {
        void calls.cue(id, signal).catch(() => undefined);
    }, [id, signal]);

    useEffect(() => {
        if (stage && stage !== "calling" && stage !== "incoming") return;
        let disposed = false;
        let timer = 0;
        let reading = false;
        let changed = false;
        const refresh = async () => {
            if (reading) {
                changed = true;
                return;
            }
            window.clearTimeout(timer);
            reading = true;
            try {
                if (stage === "calling") {
                    const view = await calls.view(id);
                    if (disposed) return;
                    if (!view.phase && !view.error) {
                        await WailsWindow.Close();
                        return;
                    }
                    setSession((current) => current && {...current, stage: view.error ? "failed" : "calling", view});
                } else {
                    const target = await calls.target(id);
                    if (disposed) return;
                    if (!target.contact || target.expires && target.expires <= Date.now()) {
                        await WailsWindow.Close();
                        return;
                    }
                    if (!stage) setSession({target, stage: target.messageId ? "incoming" : "select"});
                }
            } catch {
                // Transport errors keep the last status visible until the next read.
            } finally {
                reading = false;
            }
            if (!disposed) {
                timer = window.setTimeout(refresh, changed ? 0 : 500);
                changed = false;
            }
        };
        const off = desktopAPI.onFriendsChanged((kind) => {
            if (kind === "call" || kind === "status" || kind === "contacts") void refresh();
        });
        void refresh();
        return () => { disposed = true; off(); window.clearTimeout(timer); };
    }, [id, stage]);

    if (!session) return <main className="call-window"><span role="status">{m.calls.connecting}</span></main>;
    const {target, server, view} = session;
    const start = async (choice?: FriendsServerChoice) => {
        setControlError(false);
        const pending: Session = {target, stage: "starting", server: choice?.alias || choice?.address || target.address};
        setSession(pending);
        try {
            await calls.start(id, choice?.address ?? "");
            setSession({...pending, stage: "calling"});
        } catch {
            if (choice) setSession({...pending, stage: "failed"});
            else setSession(session);
        }
    };
    const action = (operation: () => Promise<void>) => {
        setControlError(false);
        void operation().catch(() => setControlError(true));
    };
    const seconds = view?.startedMs ? Math.max(0, Math.floor((Date.now() - view.startedMs) / 1000)) : 0;
    const duration = [Math.floor(seconds / 60), seconds % 60].map((n) => String(n).padStart(2, "0")).join(":");
    const status = stage === "failed" ? m.calls.failed : stage === "select" ? m.calls.choose
        : stage === "incoming" ? m.calls.incoming : phase === "connected" ? duration
        : phase === "ringing" ? m.calls.ringing : phase === "reconnecting" ? m.calls.reconnecting : m.calls.connecting;
    const mute = view?.muted ? m.calls.unmute : m.calls.mute;
    const end = phase === "ringing" ? m.calls.cancel : m.calls.end;
    return <main className="call-window" aria-label={m.calls.title}>
        <span className="call-avatar" style={avatarStyle(target.name)} aria-hidden="true">{target.name.slice(0, 1).toUpperCase()}</span>
        <strong title={target.name}>{target.name}</strong>
        <span role={stage === "failed" ? "alert" : "status"}>{status}</span>
        {server && <small title={server}>{server}</small>}
        {stage === "incoming" && <small title={target.address}>{target.address}</small>}
        {stage === "incoming" && <p className="call-notice">{m.calls.notice}</p>}
        {stage === "select" ? <ServerPicker onSelect={start} onError={() => setSession({...session, stage: "failed"})}/>
        : stage === "failed" ? <div className="call-retry">
            <button type="button" className="friend-button is-primary" onClick={() => setSession({target: {contact: target.contact, name: target.name}, stage: "select"})}>{m.calls.otherServer}</button>
            <button type="button" className="friend-button" onClick={() => void WailsWindow.Close()}>{m.friends.close}</button>
        </div> : stage === "incoming" ? <div className="call-actions">
            <button type="button" className="friend-button call-accept" aria-label={m.friends.accept} title={m.friends.accept} onClick={() => void start()}>
                <Icon name="hangup"/>
            </button>
            <button type="button" className="friend-button call-end" aria-label={m.friends.decline} title={m.friends.decline} onClick={() => void WailsWindow.Close()}>
                <Icon name="hangup"/>
            </button>
        </div> : <div className="call-actions">
            <button type="button" className="friend-button" aria-label={mute} title={mute} aria-pressed={!!view?.muted} disabled={phase !== "connected"} onClick={() => action(() => calls.mute(id, !view?.muted))}>
                <Icon name="mic"/>
            </button>
            <button type="button" className="friend-button call-end" aria-label={end} title={end} disabled={stage === "starting"} onClick={() => action(() => calls.end(id))}>
                <Icon name="hangup"/>
            </button>
        </div>}
        {controlError && <span role="alert">{m.calls.controlError}</span>}
    </main>;
}

function ServerPicker({onSelect, onError}: {onSelect: (server: FriendsServerChoice) => void; onError: () => void}) {
    const {m} = useLocale();
    const [servers, setServers] = useState<FriendsServerChoice[]>();
    useEffect(() => {
        let disposed = false;
        Promise.all([desktopAPI.friends(), desktopAPI.friendsServers()]).then(([view, choices]) => {
            if (disposed) return;
            const registered = view.servers.filter((server) => server.chosen && server.online);
            const keys = new Map(registered.map((server) => [server.server.split("#")[1], server]));
            const available = choices.flatMap((server) => {
                const registration = keys.get(server.server.split("#")[1]);
                return registration ? [{...server, local: server.local && !registration.voiceAddress}] : [];
            });
            if (available.length) setServers(available);
            else onError();
        }).catch(() => { if (!disposed) onError(); });
        return () => { disposed = true; };
    }, [onError]);
    return <div className="friend-servers">
        {servers?.map((server) => <button key={server.address} type="button" className="friend-server" onClick={() => onSelect(server)}>
            <Icon name="server"/><span><strong>{server.alias || server.address}</strong>{server.alias && <small>{server.address}</small>}{server.local && <small>{m.calls.local}</small>}</span>
        </button>)}
    </div>;
}
