import { useCallback, useEffect, useState } from "react";
import { messageFor, post, request } from "../../api/http";
import { Icon } from "../../components/Icon";
import { Select, type SelectOption } from "../../components/Select";
import { PreviewButton, SensitivitySlider, SettingToggle } from "../../components/SettingsOverlay";
import { LocaleSwitch, useLocale } from "../../i18n/Locale";
import { applyReduceMotion, loadReduceMotion, type Appearance } from "../../appearance";
import { InterfaceSettings } from "./InterfaceSettings";
import { memberNotificationsEnabled, notificationsEnabled, setMemberNotifications, setNotifications } from "../chat/notifications";

// AudioConfig is the gateway's copy of the desktop audio settings
// (apps/webgateway/internal/session/audio.go).
interface AudioConfig {
  gain: number;
  noise: boolean;
  noiseSensitivity: number;
  vad: boolean;
  vadMode: string;
  vadSensitivity: number;
  soundVolume: number;
  soundPack: string;
  muteOnAway: boolean;
  deafenOnAway: boolean;
  announceJoin: boolean;
  announceLeave: boolean;
  announceAway: boolean;
  announceReturned: boolean;
  announceVoice: string;
  announceLanguage: string;
  cueJoin: boolean;
  cueLeave: boolean;
  soundCues?: Record<string, boolean>;
}

type Section = "microphone" | "playback" | "interface" | "behavior";
type Change = { name: string } & ({ number: number } | { enabled: boolean } | { choice: string } | { choice: string; enabled: boolean });

export type DeviceChoice = { capture: string; playback: string; setCapture: (id: string) => void; setPlayback: (id: string) => void };

export function SettingsPage({ inSession, devices, deafened, onDeafen, appearance, onAppearance }: {
  inSession: boolean;
  devices: DeviceChoice;
  deafened: boolean;
  onDeafen: (value: boolean) => void;
  appearance: Appearance;
  onAppearance: (value: Appearance) => void;
}) {
  const { m, w } = useLocale();
  const [section, setSection] = useState<Section>(inSession ? "microphone" : "interface");
  const [settings, setSettings] = useState<AudioConfig>();
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);
  const [mediaDevices, setMediaDevices] = useState<MediaDeviceInfo[]>([]);
  const [reduceMotion, setReduceMotion] = useState(loadReduceMotion);
  const [notify, setNotify] = useState(notificationsEnabled);
  const [notifyMembers, setNotifyMembers] = useState(memberNotificationsEnabled);
  const [gain, setGain] = useState(1);
  const [noiseAmount, setNoiseAmount] = useState(1);
  const [gate, setGate] = useState(.5);
  const [soundVolume, setSoundVolume] = useState(.8);

  useEffect(() => {
    if (!inSession) return;
    const controller = new AbortController();
    void request<AudioConfig>("/api/audio", { signal: controller.signal }).then((value) => {
      setSettings(value);
      setGain(value.gain); setNoiseAmount(value.noiseSensitivity); setGate(1 - value.vadSensitivity); setSoundVolume(value.soundVolume);
    }).catch((reason) => { if (!controller.signal.aborted) setError(messageFor(reason)); });
    return () => controller.abort();
  }, [inSession]);

  useEffect(() => {
    const media = navigator.mediaDevices;
    if (!media) return;
    let active = true;
    const refresh = () => void media.enumerateDevices().then((list) => { if (active) setMediaDevices(list); }).catch(() => undefined);
    refresh();
    media.addEventListener("devicechange", refresh);
    return () => { active = false; media.removeEventListener("devicechange", refresh); };
  }, []);

  const apply = useCallback(async (change: Change) => {
    setPending(true);
    setError("");
    try {
      await post<void>("/api/audio", change);
      setSettings((current) => {
        if (!current) return current;
        if (change.name === "soundCue" && "choice" in change && "enabled" in change) {
          return { ...current, soundCues: { ...current.soundCues, [change.choice]: change.enabled } };
        }
        const value = "enabled" in change ? change.enabled : "choice" in change ? change.choice : change.number;
        return { ...current, [change.name]: value };
      });
    } catch (reason) {
      setError(messageFor(reason));
    } finally {
      setPending(false);
    }
  }, []);
  const preview = (path: string) => post<void>(path, {}).catch((reason) => setError(messageFor(reason)));

  const deviceOptions = (kind: MediaDeviceKind): SelectOption[] => [
    { value: "", label: w.settings.browserDefault },
    ...mediaDevices.filter((device) => device.kind === kind && device.deviceId && device.deviceId !== "default")
      .map((device, index) => ({ value: device.deviceId, label: device.label || w.settings.device(index + 1) })),
  ];
  const labelsHidden = mediaDevices.some((device) => device.kind === "audioinput" && !device.label);
  const toggle = (name: keyof AudioConfig, title: string, description: string, disabled = false) =>
    <SettingToggle title={title} description={description} checked={!!settings?.[name]} disabled={pending || disabled || !settings}
      onChange={(enabled) => void apply({ name, enabled })} />;
  const cueToggle = (id: string, title: string) => <SettingToggle key={id} title={title} description="" disabled={pending || !settings}
    checked={settings?.soundCues?.[id] !== false} onChange={(enabled) => void apply({ name: "soundCue", choice: id, enabled })} />;
  const sessionOnly = !inSession && <p className="device-hint">{w.settings.lobbyNote}</p>;

  const nav = (id: Section, icon: "mic" | "headphones" | "screen" | "settings", label: string) =>
    <button type="button" aria-current={section === id ? "page" : undefined} onClick={() => setSection(id)}><Icon name={icon} />{label}</button>;
  return <section className="settings-page settings-shell">
    <div className="settings-layout">
      <nav className="settings-nav" aria-label={m.settings.sections}>
        <h2>{m.settings.title}</h2>
        {nav("microphone", "mic", m.settings.microphone)}
        {nav("playback", "headphones", m.settings.playback)}
        {nav("interface", "screen", m.settings.interface)}
        {nav("behavior", "settings", m.settings.behavior)}
      </nav>
      <div className="settings-panel">
        <div className="settings-heading"><h2>{m.settings[section]}</h2><p>{m.settings.sectionHints[section]}</p></div>
        <div className="settings-content">
          {error && <div className="device-error" role="alert">{error}</div>}
          {section === "microphone" && <>
            <section className="settings-card"><h3>{m.settings.microphone}</h3>
              <Select id="capture-device" label={m.settings.capture} value={devices.capture} options={deviceOptions("audioinput")} onChange={devices.setCapture} />
              <p className="device-hint">{labelsHidden ? w.settings.devicesHint : w.settings.browserProcessing}</p>
              {settings && <SensitivitySlider id="microphone-gain" max={2} label={m.settings.gain} description={m.settings.gainHint}
                value={gain} disabled={pending} onChange={setGain} onCommit={(number) => void apply({ name: "gain", number })} />}
            </section>
            {sessionOnly}
            {settings && <>
              <section className="settings-card">
                {toggle("noise", m.settings.denoise, m.settings.denoiseHint)}
                <SensitivitySlider id="rnnoise-sensitivity" label={m.settings.denoiseAmount} description={m.settings.denoiseAmountHint}
                  value={noiseAmount} disabled={pending || !settings.noise} onChange={setNoiseAmount}
                  onCommit={(number) => void apply({ name: "noiseSensitivity", number })} />
              </section>
              <section className="settings-card">
                {toggle("vad", m.settings.vad, m.settings.vadHint)}
                <Select id="vad-mode" className="mode-select" label={m.settings.mode} value={settings.vadMode} disabled={pending || !settings.vad}
                  options={[{ value: "level", label: m.settings.vadLevel }, { value: "vad", label: m.settings.vadSpeech }, { value: "hybrid", label: m.settings.vadHybrid }]}
                  onChange={(choice) => void apply({ name: "vadMode", choice })} />
                <SensitivitySlider id="vad-gate" label={m.settings.gate} description={m.settings.gateHint}
                  value={gate} disabled={pending || !settings.vad} onChange={setGate}
                  onCommit={(value) => void apply({ name: "vadSensitivity", number: Math.round((1 - value) * 100) / 100 })} />
              </section>
            </>}
          </>}
          {section === "playback" && <section className="settings-card compact-card"><h3>{m.settings.playback}</h3>
            <Select id="playback-device" label={m.settings.output} value={devices.playback} options={deviceOptions("audiooutput")} onChange={devices.setPlayback} />
            {inSession && <SettingToggle title={m.settings.deafen} description={m.settings.deafenHint} checked={deafened} onChange={onDeafen} />}
            {sessionOnly}
          </section>}
          {section === "interface" && <>
            <section className="settings-card"><h3>{m.settings.interface}</h3>
              <div className="locale-setting">
                <span className="setting-label" id="locale-label">{m.language.label}</span>
                <p>{m.language.hint}</p>
                <LocaleSwitch labelledBy="locale-label" />
              </div>
              <InterfaceSettings appearance={appearance} onChange={onAppearance} />
              <SettingToggle title={m.settings.reduceMotion} description={m.settings.reduceMotionHint} checked={reduceMotion}
                onChange={(value) => { applyReduceMotion(value); setReduceMotion(value); }} />
            </section>
            {settings && <section className="settings-card"><h3>{m.settings.sounds}</h3>
              <Select id="sound-pack" label={m.settings.soundPack} value={settings.soundPack || "soft"} disabled={pending}
                options={[
                  { value: "short", label: m.settings.packShort }, { value: "soft", label: m.settings.packSoft }, { value: "low", label: m.settings.packLow },
                  { value: "double", label: m.settings.packDouble }, { value: "signal", label: m.settings.packSignal },
                ]}
                onChange={(choice) => void apply({ name: "soundPack", choice })} />
              <SensitivitySlider id="sound-volume" label={m.settings.soundVolume} description={m.settings.soundVolumeHint}
                value={soundVolume} disabled={pending} onChange={setSoundVolume} onCommit={(number) => void apply({ name: "soundVolume", number })} />
              <PreviewButton start={() => preview("/api/audio/sound-preview")} label={m.settings.previewPack} />
              <p className="device-hint">{m.settings.previewPackHint}</p>
              <div className="sound-cues">
                <h4>{m.settings.soundCues}</h4>
                <p className="device-hint">{m.settings.soundCuesHint}</p>
                {(Object.keys(m.settings.cues) as (keyof typeof m.settings.cues)[]).filter((id) => id !== "call" && id !== "user-join" && id !== "user-leave")
                  .map((id) => cueToggle(id, m.settings.cues[id]))}
              </div>
            </section>}
            {settings && <section className="settings-card"><h3>{w.settings.announce.title}</h3>
              <p className="device-hint">{w.settings.announce.hint}</p>
              {toggle("cueJoin", w.settings.announce.joinCue, w.settings.announce.cueHint)}
              {toggle("cueLeave", w.settings.announce.leaveCue, w.settings.announce.cueHint)}
              {toggle("announceJoin", w.settings.announce.join, w.settings.announce.joinHint)}
              {toggle("announceLeave", w.settings.announce.leave, w.settings.announce.leaveHint)}
              {toggle("announceAway", w.settings.announce.away, w.settings.announce.awayHint)}
              {toggle("announceReturned", w.settings.announce.returned, w.settings.announce.returnedHint)}
              <Select id="announce-voice" label={w.settings.announce.voice} value={settings.announceVoice} disabled={pending}
                options={[{ value: "female", label: w.settings.announce.female }, { value: "male", label: w.settings.announce.male }]}
                onChange={(choice) => void apply({ name: "announceVoice", choice })} />
              <Select id="announce-language" label={w.settings.announce.language} value={settings.announceLanguage} disabled={pending}
                options={[{ value: "ru", label: "Русский" }, { value: "en", label: "English" }, { value: "ky", label: "Кыргызча" }]}
                onChange={(choice) => void apply({ name: "announceLanguage", choice })} />
              <PreviewButton start={() => preview("/api/audio/announcement-preview")} label={w.settings.announce.preview} />
            </section>}
          </>}
          {section === "behavior" && <>
            <section className="settings-card"><h3>{w.settings.tab}</h3>
              <SettingToggle title={w.settings.notifications} description={w.settings.notificationsHint} checked={notify}
                disabled={typeof Notification === "undefined"} onChange={(checked) => {
                  void setNotifications(checked).then((value) => {
                    setNotify(value);
                    if (checked && !value) setError(w.settings.notificationsDenied);
                  }).catch((reason) => setError(messageFor(reason)));
                }} />
              <SettingToggle title={m.settings.memberPopups} description={m.settings.memberPopupsHint} checked={notify && notifyMembers} disabled={!notify}
                onChange={(checked) => { setMemberNotifications(checked); setNotifyMembers(checked); }} />
            </section>
            {settings && <section className="settings-card"><h3>{m.settings.awayAction}</h3>
              {toggle("muteOnAway", m.settings.muteOnAway, m.settings.muteOnAwayHint)}
              {toggle("deafenOnAway", m.settings.deafenOnAway, m.settings.deafenOnAwayHint)}
            </section>}
            <section className="settings-card"><h3>{w.settings.shortcuts}</h3>
              <p className="device-hint">{w.settings.shortcutsHint}</p>
              {([["Ctrl+Alt+M", m.settings.hotkeyActions.mute], ["Ctrl+Alt+D", m.settings.hotkeyActions.deafen], ["Ctrl+Alt+E", m.settings.hotkeyActions.away]] as const)
                .map(([keys, action]) => <div className="setting-toggle hotkey-setting" key={keys}>
                  <div><strong>{action}</strong></div>
                  <span className="hotkey-combo">{keys.split("+").map((key) => <kbd key={key}>{key}</kbd>)}</span>
                </div>)}
            </section>
            {sessionOnly}
          </>}
        </div>
      </div>
    </div>
  </section>;
}
