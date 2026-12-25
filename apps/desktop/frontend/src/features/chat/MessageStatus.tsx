import {Icon} from "../../components/Icon";
import {useLocale} from "../../locales/Locale";

// How far an own message to a friend has come; a failed one can be sent again.
export function MessageStatus({status, onResend}: {status: string; onResend?: () => void}) {
    const {m} = useLocale();
    const known = {waiting: ["clock", m.friends.waiting], sent: ["check", m.friends.sent], delivered: ["checks", m.friends.delivered], failed: ["alert", m.friends.failed]} as const;
    const entry = known[status as keyof typeof known];
    if (!entry) return null;
    const [icon, label] = entry;
    return status === "failed" && onResend
        ? <button type="button" className="message-status is-failed" title={label} aria-label={label} onClick={onResend}><Icon name={icon}/></button>
        : <span className={`message-status is-${status}`} role="img" title={label} aria-label={label}><Icon name={icon}/></span>;
}
