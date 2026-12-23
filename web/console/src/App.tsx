import { useCallback, useEffect, useState } from "react";
import { AuditView } from "./components/AuditView";
import { BoardView } from "./components/BoardView";
import { ObservabilityView } from "./components/ObservabilityView";
import { ReportsView } from "./components/ReportsView";
import { RespondersView } from "./components/RespondersView";
import { type ConsoleTab, Shell } from "./components/Shell";
import { TasksView } from "./components/TasksView";
import {
  type AuthSession,
  CONSOLE_ROLES,
  type ConsoleRole,
  canViewStudyReports,
  devLogin,
  fetchSession,
  logout,
  ROLE_LABELS,
} from "./lib/auth";
import { queryClient } from "./lib/client";
import { useBoardStream } from "./lib/stream";

export function App() {
  const [session, setSession] = useState<AuthSession | null>(null);
  const [loading, setLoading] = useState(true);
  const [authError, setAuthError] = useState<string | null>(null);
  const [activeTab, setActiveTab] = useState<ConsoleTab>("board");
  const [includeTerminal, setIncludeTerminal] = useState(false);

  const loadSession = useCallback(() => {
    setLoading(true);
    setAuthError(null);
    return fetchSession()
      .then((s) => {
        setSession(s);
      })
      .catch(() => {
        setSession({ authenticated: false, dev_auth: false, oidc: true });
        setAuthError("Unable to check the coordinator session. Retry.");
      })
      .finally(() => {
        setLoading(false);
      });
  }, []);

  useEffect(() => {
    void loadSession();
  }, [loadSession]);

  useEffect(() => {
    if (!session?.authenticated) return;
    if (activeTab === "reports" && !canViewStudyReports(session.role)) {
      setActiveTab("board");
    }
  }, [session, activeTab]);

  const handleAuthExpired = () => {
    queryClient.clear();
    setSession((prev) => ({
      authenticated: false,
      dev_auth: Boolean(prev?.dev_auth),
      oidc: prev?.oidc !== false,
    }));
  };

  const stream = useBoardStream(
    Boolean(session?.authenticated),
    includeTerminal,
    handleAuthExpired,
  );

  const handleDevSignIn = async (role: ConsoleRole) => {
    setAuthError(null);
    try {
      const next = await devLogin(role);
      queryClient.clear();
      setSession(next);
    } catch (err) {
      setAuthError(err instanceof Error ? err.message : "Sign-in failed.");
    }
  };

  const handleLogout = async () => {
    setAuthError(null);
    try {
      const res = await logout();
      queryClient.clear();
      setSession((prev) => ({
        authenticated: false,
        dev_auth: Boolean(prev?.dev_auth),
        oidc: prev?.oidc !== false,
      }));
      if (res.endSessionUrl) {
        window.location.assign(res.endSessionUrl);
      }
    } catch (err) {
      setAuthError(err instanceof Error ? err.message : "Unable to revoke session. Retry.");
    }
  };

  if (loading) {
    return (
      <div className="console-gutter flex min-h-screen items-center justify-center bg-canvas text-base font-medium text-muted">
        Checking coordinator session…
      </div>
    );
  }

  if (!session?.authenticated) {
    return (
      <main className="console-gutter flex min-h-screen items-center justify-center bg-canvas py-6">
        <div className="console-card w-full max-w-md rounded-2xl border border-line bg-panel shadow-sm">
          <div className="flex items-center gap-3">
            <span
              className="inline-flex h-11 w-11 items-center justify-center rounded-xl bg-brand text-base font-bold text-lime"
              aria-hidden="true"
            >
              SD
            </span>
            <div>
              <h1 className="text-xl font-bold text-ink">Sauti Dispatch</h1>
              <p className="text-sm font-medium text-muted">
                Coordinator Console · Authorized Uganda Staff
              </p>
            </div>
          </div>

          <p className="mt-5 text-base text-muted">
            {session?.oidc === false
              ? session.dev_auth
                ? "Local development sign-in. Choose a staff role. Caller phone numbers remain sealed and are revealed only through an audited, reason-coded action."
                : "Sign-in is not configured for this console. Contact the operator."
              : "Sign in with your institutional identity provider. Caller phone numbers remain sealed and are revealed only through an audited, reason-coded action."}
          </p>

          {session?.oidc !== false ? (
            <a
              href="/auth/login"
              className="mt-5 inline-flex min-h-11 w-full items-center justify-center rounded-xl bg-brand px-4 py-3 text-base font-bold text-lime hover:bg-brand/90"
            >
              Continue with SSO (OIDC)
            </a>
          ) : null}

          {session?.dev_auth ? (
            <div className="mt-6 border-t border-line pt-4">
              <p className="text-sm font-semibold text-muted">
                Local dev / test sign-in (disabled in production)
              </p>
              <div className="mt-3 grid grid-cols-1 gap-2">
                {CONSOLE_ROLES.map((role) => (
                  <button
                    key={role}
                    type="button"
                    onClick={() => void handleDevSignIn(role)}
                    className="flex min-h-11 w-full flex-col items-start justify-center gap-0.5 rounded-lg border border-line-strong bg-canvas px-3 py-2 text-left text-base font-semibold text-ink hover:border-brand hover:bg-lime-tint/60 sm:flex-row sm:items-center sm:justify-between sm:gap-3"
                  >
                    <span>{ROLE_LABELS[role]}</span>
                    <span className="font-mono text-sm font-medium text-muted">{role}</span>
                  </button>
                ))}
              </div>
            </div>
          ) : null}

          {authError ? (
            <div className="mt-3">
              <p role="alert" className="text-base font-semibold text-t-red">
                {authError}
              </p>
              {authError.startsWith("Unable to check") ? (
                <button
                  type="button"
                  onClick={() => void loadSession()}
                  className="mt-2 rounded-lg border border-line-strong bg-canvas px-3 py-2 text-base font-semibold text-ink hover:border-brand"
                >
                  Retry
                </button>
              ) : null}
            </div>
          ) : null}
        </div>
      </main>
    );
  }

  return (
    <Shell
      session={session}
      snapshot={stream.snapshot}
      streamStatus={stream.status}
      lastReceivedMs={stream.lastReceivedMs}
      onRefresh={stream.reconnectNow}
      activeTab={activeTab}
      onSelectTab={setActiveTab}
      onLogout={() => void handleLogout()}
    >
      {authError ? (
        <div
          role="alert"
          className="mb-4 rounded-xl border border-t-red/30 bg-red-tint px-4 py-3 text-base font-semibold text-t-red"
        >
          {authError}
        </div>
      ) : null}
      {activeTab === "board" ? (
        <BoardView
          snapshot={stream.snapshot}
          role={session.role}
          includeTerminal={includeTerminal}
          onToggleTerminal={setIncludeTerminal}
          onRefresh={stream.refreshNow}
        />
      ) : null}
      {activeTab === "tasks" ? (
        <TasksView role={session.role} onMutated={() => void stream.refreshNow()} />
      ) : null}
      {activeTab === "responders" ? <RespondersView role={session.role} /> : null}
      {activeTab === "audit" ? (
        <AuditView snapshot={stream.snapshot} role={session.role} onMutated={stream.refreshNow} />
      ) : null}
      {activeTab === "ops" ? (
        <ObservabilityView
          snapshot={stream.snapshot}
          role={session.role}
          streamStatus={stream.status}
        />
      ) : null}
      {activeTab === "reports" && canViewStudyReports(session.role) ? <ReportsView /> : null}
    </Shell>
  );
}
