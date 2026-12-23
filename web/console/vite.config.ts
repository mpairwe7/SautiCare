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
    host: "127.0.0.1",
    port: 5173,
    proxy: consoleApiProxy(),
  },
});

function consoleApiOrigin(): string {
  const raw = process.env.SAUTI_CONSOLE_API_URL?.trim();
  if (!raw) {
    return "http://127.0.0.1:8081";
  }
  return raw.replace(/\/$/, "");
}

function consoleApiProxy() {
  const target = consoleApiOrigin();
  const proxy = {
    target,
    changeOrigin: true,
    configure(proxyServer: {
      on: (event: string, listener: (...args: unknown[]) => void) => void;
    }) {
      proxyServer.on("proxyReq", (proxyReq) => {
        const req = proxyReq as { setHeader: (name: string, value: string) => void };
        req.setHeader("origin", target);
      });
    },
  };
  return {
    "/sauti.v1.ConsoleService": proxy,
    "/auth": proxy,
    "/api": proxy,
  };
}
