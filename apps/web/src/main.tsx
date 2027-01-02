import { createRoot } from "react-dom/client";
import App from "./App";
import { applyAppearance, applyReduceMotion, loadAppearance, loadReduceMotion } from "./appearance";
import { LocaleProvider } from "./i18n/Locale";
import "../../shared-ui/fonts.css";
// The desktop stylesheets, unchanged and in the desktop's cascade order: the
// browser client uses the same markup and classes. window-controls.css comes
// first, as it does when the desktop App module loads it; it defines the
// title bar heights the lobby and workspace read.
import "../../desktop/frontend/src/components/window-controls.css";
import "../../desktop/frontend/src/theme.css";
import "../../desktop/frontend/src/styles.css";
import "../../desktop/frontend/src/workspace.css";
import "../../desktop/frontend/src/features/connection/connection.css";
import "../../desktop/frontend/src/server-workspace.css";
import "../../desktop/frontend/src/menus.css";
import "./web.css";

applyAppearance(loadAppearance(), false);
applyReduceMotion(loadReduceMotion(), false);
createRoot(document.getElementById("root")!).render(<LocaleProvider><App /></LocaleProvider>);
