import { useEffect, useState } from "react";
import { AuditView } from "./components/AuditView";
import { BoardView } from "./components/BoardView";
import { ReportsView } from "./components/ReportsView";
import { RespondersView } from "./components/RespondersView";
import { type ConsoleTab, Shell } from "./components/Shell";
import { TasksView } from "./components/TasksView";
import {
  type AuthSession,
  CONSOLE_ROLES,
  type ConsoleRole,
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

  useEffect(() => {
    let alive = true;
    void fetchSession()
      .then((s) => {
        if (alive) setSession(s);
      })
      .catch(() => {
        if (alive) setSession({ authenticated: false, dev_auth: false });
      })
      .finally(() => {
        if (alive) setLoading(false);
      });
    return () => {
      alive = false;
    };
  }, []);

  const handleAuthExpired = () => {
    queryClient.clear();
    setSession((prev) => ({ authenticated: false, dev_auth: Boolean(prev?.dev_auth) }));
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
      setSession((prev) => ({ authenticated: false, dev_auth: Boolean(prev?.dev_auth) }));
      if (res.endSessionUrl) {
        window.location.assign(res.endSessionUrl);
      }
    } catch (err) {
      setAuthError(err instanceof Error ? err.message : "Unable to revoke session. Retry.");
    }
  };

  if (loading) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-canvas text-sm font-medium text-muted">
        Checking coordinator session…
      </div>
    );
  }

  if (!session?.authenticated) {
    return (
      <main className="flex min-h-screen items-center justify-center bg-canvas px-4">
        <div className="w-full max-w-md rounded-2xl border border-line bg-panel p-7 shadow-sm">
          <div className="flex items-center gap-3">
            <span
              className="inline-flex h-10 w-10 items-center justify-center rounded-xl bg-brand text-sm font-extrabold text-lime"
              aria-hidden="true"
            >
              SD
            </span>
            <div>
              <h1 className="text-xl font-extrabold tracking-tight text-ink">Sauti Dispatch</h1>
              <p className="text-xs text-muted">Coordinator Console · Authorized Uganda Staff</p>
            </div>
          </div>

          <p className="mt-5 text-sm text-muted">
            Sign in with your institutional identity provider. Caller phone numbers remain sealed
            and are revealed only through an audited, reason-coded action.
          </p>

          <a
            href="/auth/login"
            className="mt-5 inline-flex w-full items-center justify-center rounded-xl bg-brand px-4 py-2.5 text-sm font-bold text-lime hover:bg-brand/90"
          >
            Continue with SSO (OIDC)
          </a>

          {session?.dev_auth ? (
            <div className="mt-6 border-t border-line pt-4">
              <p className="text-xs font-semibold uppercase tracking-wide text-muted">
                Local dev / test sign-in (disabled in production)
              </p>
              <div className="mt-2.5 grid grid-cols-1 gap-1.5">
                {CONSOLE_ROLES.map((role) => (
                  <button
                    key={role}
                    type="button"
                    onClick={() => void handleDevSignIn(role)}
                    className="flex items-center justify-between rounded-lg border border-line-strong bg-canvas px-3 py-2 text-left text-xs font-semibold text-ink hover:border-brand hover:bg-lime-tint/60"
                  >
                    <span>{ROLE_LABELS[role]}</span>
                    <span className="font-mono text-[11px] text-muted">{role}</span>
                  </button>
                ))}
              </div>
            </div>
          ) : null}

          {authError ? (
            <p role="alert" className="mt-3 text-xs font-semibold text-t-red">
              {authError}
            </p>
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
      onRefresh={() => void stream.refreshNow()}
      activeTab={activeTab}
      onSelectTab={setActiveTab}
      onLogout={() => void handleLogout()}
    >
      {authError ? (
        <div
          role="alert"
          className="mb-4 rounded-xl border border-t-red/30 bg-red-tint px-4 py-2.5 text-sm font-semibold text-t-red"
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
      {activeTab === "reports" ? <ReportsView /> : null}
    </Shell>
  );
}
