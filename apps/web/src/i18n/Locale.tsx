import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
// The desktop catalogs are plain data: the browser client shows the same words.
import { fallbackLocaleId, localeById, locales, type Messages } from "../../../desktop/frontend/src/locales/index";
import { webMessages, type WebMessages } from "./web";

export { errorText, rawError, attentionLockSeconds } from "../../../desktop/frontend/src/locales/index";
export type { Messages } from "../../../desktop/frontend/src/locales/index";

const storageKey = "sonoryx.web.locale";

type LocaleContextValue = {
  locale: string;
  htmlLang: string;
  setLocale: (id: string) => void;
  m: Messages;
  w: WebMessages;
};

function savedLocale(): string {
  try {
    const saved = localStorage.getItem(storageKey);
    if (saved && locales.some((item) => item.id === saved)) return saved;
  } catch { /* The browser language decides. */ }
  const browser = navigator.language.slice(0, 2).toLowerCase();
  return locales.some((item) => item.id === browser) ? browser : fallbackLocaleId;
}

// Requests and WebSocket callbacks also need the active language, outside React.
let activeLocale = savedLocale();

export function currentWebMessages(): WebMessages {
  return webMessages[activeLocale] ?? webMessages.ru;
}

const fallback = localeById(fallbackLocaleId);
const LocaleContext = createContext<LocaleContextValue>({
  locale: fallback.id, htmlLang: fallback.htmlLang, setLocale: () => undefined,
  m: fallback.messages, w: webMessages[fallback.id],
});

export function LocaleProvider({ children }: { children: ReactNode }) {
  const [locale, setLocaleState] = useState(activeLocale);
  const current = localeById(locale);
  useEffect(() => { document.documentElement.lang = current.htmlLang; }, [current.htmlLang]);
  const setLocale = (id: string) => {
    if (!locales.some((item) => item.id === id)) return;
    activeLocale = id;
    setLocaleState(id);
    try { localStorage.setItem(storageKey, id); } catch { /* The choice lasts for this page. */ }
  };
  return <LocaleContext.Provider value={{
    locale: current.id, htmlLang: current.htmlLang, setLocale, m: current.messages, w: webMessages[current.id] ?? webMessages.ru,
  }}>{children}</LocaleContext.Provider>;
}

export function useLocale(): LocaleContextValue {
  return useContext(LocaleContext);
}

function LanguageMark() {
  return <svg className="locale-header-mark" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
    <circle cx="12" cy="12" r="9" />
    <path d="M3 12h18" />
    <path d="M12 3c2.6 2.7 3.9 5.7 3.9 9s-1.3 6.3-3.9 9c-2.6-2.7-3.9-5.7-3.9-9s1.3-6.3 3.9-9Z" />
  </svg>;
}

export function LocaleSwitch({ labelledBy, variant = "settings" }: { labelledBy?: string; variant?: "settings" | "header" }) {
  const { locale, setLocale, m } = useLocale();
  return <div className={variant === "header" ? "locale-header" : "locale-switch"} role="group" aria-label={m.language.group} aria-labelledby={labelledBy}>
    {variant === "header" && <LanguageMark />}
    {locales.map((item) => <button type="button" key={item.id} aria-pressed={locale === item.id} aria-label={item.nativeName} title={item.nativeName}
      onClick={() => setLocale(item.id)}>{variant === "header" ? item.shortName : item.nativeName}</button>)}
  </div>;
}
