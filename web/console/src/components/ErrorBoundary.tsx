import { Component, type ErrorInfo, type ReactNode } from "react";

interface Props {
  children: ReactNode;
}

interface State {
  hasError: boolean;
  errorName: string;
}

export class ErrorBoundary extends Component<Props, State> {
  override state: State = { hasError: false, errorName: "" };

  static getDerivedStateFromError(error: Error): State {
    return { hasError: true, errorName: error.name || "RenderError" };
  }

  override componentDidCatch(error: Error, info: ErrorInfo): void {
    console.error("console_render_error", {
      name: error.name,
      componentStackLines: info.componentStack?.split("\n").slice(0, 4).join(" | ") ?? "",
    });
  }

  override render(): ReactNode {
    if (this.state.hasError) {
      return (
        <div
          role="alert"
          className="console-card mx-auto my-12 max-w-lg rounded-xl border border-line bg-panel"
        >
          <h1 className="text-lg font-bold text-ink">Console view paused</h1>
          <p className="mt-2 text-base text-muted">
            An unexpected rendering issue ({this.state.errorName}) occurred. Operational dispatch on
            USSD and voice is unaffected.
          </p>
          <div className="mt-4 flex flex-wrap gap-2">
            <button
              type="button"
              onClick={() => this.setState({ hasError: false, errorName: "" })}
              className="rounded-lg border border-line-strong bg-canvas px-4 py-2 text-base font-semibold text-ink hover:bg-lime-tint"
            >
              Retry view
            </button>
            <button
              type="button"
              onClick={() => window.location.reload()}
              className="rounded-lg bg-brand px-4 py-2 text-base font-semibold text-lime hover:bg-brand/90"
            >
              Reload console
            </button>
          </div>
        </div>
      );
    }
    return this.props.children;
  }
}
