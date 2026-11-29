import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// The hub serves dist/ itself; dev mode proxies API and app routes to it.
export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    proxy: {
      "/api": "http://127.0.0.1:8096",
      "/app": "http://127.0.0.1:8096",
    },
  },
  build: { outDir: "dist", sourcemap: true },
});
