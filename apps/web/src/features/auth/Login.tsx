import { useState, type FormEvent } from "react";
import { login, messageFor } from "../../api/http";
import type { LoginMode, WebSession } from "../../api/types";
import { Icon } from "../../components/Icon";
import { LocaleSwitch, useLocale } from "../../i18n/Locale";
import { BrandMark, applicationLogo, webVersion } from "../../components/Brand";

const nicknameKey = "sonoryx.web.nickname";
const rememberKey = "sonoryx.web.rememberNickname";

function stored(key: string) {
  try { return localStorage.getItem(key); } catch { return null; }
}

function store(key: string, value: string | null) {
  try {
    if (value === null) localStorage.removeItem(key);
    else localStorage.setItem(key, value);
  } catch { /* The form keeps its values for this page. */ }
}

// LobbyBar is the desktop lobby header without window controls.
export function LobbyBar({ onSettings }: { onSettings: () => void }) {
  const { m } = useLocale();
  return <header className="status-bar lobby-bar">
    <div className="app-brand"><BrandMark /><strong>SRX — {m.connection.lobbyTitle}</strong>
      {webVersion && <span className="server-version">{webVersion}</span>}</div>
    <LocaleSwitch variant="header" />
    <button id="open-settings" className="status-pill settings-pill" type="button" onClick={onSettings}>
      <Icon name="settings" /><span>{m.connection.settings}</span>
    </button>
  </header>;
}

export function Login({ mode, connected, notice }: { mode: LoginMode; connected: (session: WebSession) => void; notice: string }) {
  const { m, w } = useLocale();
  const [remember, setRemember] = useState(() => stored(rememberKey) !== "false");
  const [nickname, setNickname] = useState(() => remember ? stored(nicknameKey) ?? "" : "");
  const [password, setPassword] = useState("");
  const [account, setAccount] = useState("");
  const [code, setCode] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const nicknameMode = mode === "nickname";
  const tooLong = new TextEncoder().encode(nickname.trim().normalize("NFKC")).length > 64;
  // Sonoryx counts the server password in UTF-8 bytes, not characters.
  const passwordTooLong = new TextEncoder().encode(password).length > 256;
  const ready = nicknameMode ? !!nickname.trim() && !tooLong && !passwordTooLong : !!account.trim() && !!code.trim();

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || !ready) return;
    setBusy(true);
    setError("");
    try {
      const session = await login(nicknameMode
        ? { nickname: nickname.trim(), ...(password ? { password } : {}) }
        : { account: account.trim(), accessCode: code.trim() });
      if (nicknameMode) store(nicknameKey, remember ? nickname.trim() : null);
      connected(session);
    } catch (reason) {
      setError(messageFor(reason));
      setBusy(false);
    }
  }

  const host = window.location.host;
  return <div className="connection-page"><div className="connection-layout">
    <section className="connection-card connection-hero">
      <div className="connection-rings" aria-hidden="true"><i /><i /><i /><i /><i /></div>
      <div className="connection-content">
        <div className="connection-intro">
          <div className="connection-brand"><img className="connection-logo" src={applicationLogo} alt="" /><strong>SRX</strong></div>
          <h1>{m.connection.title}</h1>
          <p className="lead">{nicknameMode ? w.login.leadNickname : w.login.leadInvite}</p>
        </div>
        <form className="connection-form" onSubmit={(event) => void submit(event)}>
          {nicknameMode ? <>
            <label><span>{m.connection.nickname}</span><span className="connection-input"><Icon name="users" />
              <input id="display-name" autoFocus required autoComplete="nickname" maxLength={64} spellCheck={false} disabled={busy}
                placeholder={m.connection.namePlaceholder} value={nickname} onChange={(event) => setNickname(event.target.value)} /></span></label>
            <label><span>{m.connection.password}</span><span className="connection-input"><Icon name="lock" />
              <input id="server-password" type="password" autoComplete="current-password" disabled={busy} aria-invalid={passwordTooLong || undefined}
                placeholder={m.connection.passwordPlaceholder} value={password} onChange={(event) => setPassword(event.target.value)} /></span></label>
            <label className="connection-remember" title={w.login.rememberHint}><input type="checkbox" checked={remember} onChange={(event) => {
              setRemember(event.target.checked);
              store(rememberKey, String(event.target.checked));
              if (!event.target.checked) store(nicknameKey, null);
            }} /><span className="connection-switch" aria-hidden="true" /><span>{w.login.remember}</span></label>
          </> : <>
            <label><span>{w.login.account}</span><span className="connection-input"><Icon name="users" />
              <input id="web-account" autoFocus required autoComplete="username" maxLength={40} spellCheck={false} disabled={busy}
                placeholder={w.login.accountPlaceholder} value={account} onChange={(event) => setAccount(event.target.value)} /></span></label>
            <label><span>{w.login.accessCode}</span><span className="connection-input"><Icon name="lock" />
              <input id="web-access-code" type="password" required autoComplete="current-password" maxLength={128} disabled={busy}
                placeholder={w.login.accessCodePlaceholder} value={code} onChange={(event) => setCode(event.target.value)} /></span></label>
          </>}
          {nicknameMode && tooLong && <div className="form-error" role="alert">{w.login.nicknameTooLong}</div>}
          {nicknameMode && passwordTooLong && <div className="form-error" role="alert">{w.login.passwordTooLong}</div>}
          {(error || notice) && <div className="form-error" role="alert">{error || notice}</div>}
          <button className="primary-button" type="submit" disabled={busy || !ready}>
            <Icon name="arrowRight" />{busy ? m.connection.connecting : m.connection.connect}
          </button>
        </form>
        <div className="connection-tail"><ul className="connection-features">
          <li><span><Icon name="mic" /></span><strong>{m.connection.featureVoice}</strong><small>{m.connection.featureVoiceHint}</small></li>
          <li><span><Icon name="lock" /></span><strong>{m.connection.featureSecurity}</strong><small>{m.connection.featureSecurityHint}</small></li>
          <li><span><Icon name="screen" /></span><strong>{m.connection.featureScreen}</strong><small>{m.connection.featureScreenHint}</small></li>
        </ul></div>
      </div>
    </section>
    <aside className="connection-card connection-server-card web-server-card">
      <section className="connection-server-list" aria-label={w.login.webTitle}>
        <div className="servers-heading"><h2>{w.login.webTitle}</h2></div>
        <div className="servers-scroll">
          <div className="recent-server selected">
            <div className="recent-server-connect">
              <span className="connection-server-avatar"><span><Icon name="globe" /></span><span className="connection-server-status available" /></span>
              <span className="recent-server-label"><span>{host}</span><small>{w.login.serverAddress}</small>
                {webVersion && <small className="recent-server-version">{w.login.webVersion(webVersion)}</small>}</span>
            </div>
          </div>
        </div>
      </section>
      <div className="connection-server-guide">
        <p>{w.login.browsers}</p>
        <p>{w.login.desktopHint}</p>
      </div>
    </aside>
  </div></div>;
}
