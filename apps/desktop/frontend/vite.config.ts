import { fileURLToPath } from "node:url";
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import wails from "@wailsio/runtime/plugins/vite";

// https://vitejs.dev/config/
export default defineConfig({
  resolve: { alias: {
    "@fontsource": fileURLToPath(new URL("./node_modules/@fontsource", import.meta.url)),
    // The web client uses src/features/chat with its own two.
    "@client/api": fileURLToPath(new URL("./src/api.ts", import.meta.url)),
    "@client/locale": fileURLToPath(new URL("./src/locales/Locale.tsx", import.meta.url)),
  } },
  server: {
    host: "127.0.0.1",
    port: Number(process.env.WAILS_VITE_PORT) || 9245,
    strictPort: true,
  },
  plugins: [react(), wails("./bindings")],
  build: {
    rolldownOptions: {
      output: {
        codeSplitting: {
          groups: [{ name: "vendor", test: /[\\/]node_modules[\\/]/ }],
        },
      },
    },
  },
});
