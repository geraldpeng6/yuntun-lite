import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";

// The hub serves dist/ itself; dev mode proxies API and app routes to it.
export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    proxy: {
      "/api": { target: "http://127.0.0.1:8096", ws: true },
      "/app": "http://127.0.0.1:8096",
    },
  },
  build: { outDir: "dist", sourcemap: true },
  test: {
    environment: "jsdom",
    include: ["src/**/*.test.ts"],
  },
});
