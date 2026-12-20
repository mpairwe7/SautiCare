import { createClient } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";
import { QueryClient } from "@tanstack/react-query";
import { ConsoleService } from "../gen/sauti/v1/console_pb";

const baseUrl = typeof window === "undefined" ? "http://127.0.0.1:8081" : window.location.origin;

const transport = createConnectTransport({
  baseUrl,
  fetch: (input, init) => fetch(input, { ...init, credentials: "same-origin" }),
});

export const consoleClient = createClient(ConsoleService, transport);

export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 10_000,
      retry: 1,
      refetchOnWindowFocus: false,
    },
  },
});
