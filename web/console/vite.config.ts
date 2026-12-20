import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

export default defineConfig({
  plugins: [react(), tailwindcss()],
  test: {
    include: ["src/**/*.test.{ts,tsx}"],
  },
  build: {
    target: ["chrome114", "firefox115", "safari16.4"],
    outDir: "dist",
    sourcemap: false,
    chunkSizeWarningLimit: 1200,
    rolldownOptions: {
      output: {
        manualChunks(id) {
          if (id.includes("maplibre-gl") || id.includes("pmtiles")) {
            return "map";
          }
          if (id.includes("@connectrpc") || id.includes("@bufbuild")) {
            return "rpc";
          }
          if (id.includes("react-dom") || id.includes("/react/")) {
            return "react";
          }
          return undefined;
        },
      },
    },
  },
  server: {
    port: 5173,
    proxy: {
      "/sauti.v1.ConsoleService": "http://127.0.0.1:8081",
      "/auth": "http://127.0.0.1:8081",
      "/api": "http://127.0.0.1:8081",
    },
  },
});
