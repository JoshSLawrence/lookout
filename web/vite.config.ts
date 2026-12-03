/// <reference types="vitest/config" />
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

// In development the browser talks only to this server (:8080 by default),
// as it does with the web container, and /api is proxied to the API on :8081.
const port = Number(process.env.LOOKOUT_WEB_PORT ?? "8080");
const apiTarget = process.env.LOOKOUT_DEV_API_URL ?? "http://localhost:8081";

export default defineConfig({
  plugins: [react(), tailwindcss()],
  server: {
    port,
    strictPort: true,
    proxy: {
      "/api": { target: apiTarget, changeOrigin: false },
    },
  },
  test: {
    environment: "jsdom",
    include: ["src/**/*.test.{ts,tsx}", "scripts/**/*.test.ts", "eslint/**/*.test.ts"],
    setupFiles: ["src/test/setup.ts"],
    restoreMocks: true,
    // Vitest's default is one fewer worker than there are CPUs, so on CI's
    // 2-CPU runners the files ran one at a time. Elsewhere, the default.
    maxWorkers: process.env.CI ? 2 : undefined,
  },
});
