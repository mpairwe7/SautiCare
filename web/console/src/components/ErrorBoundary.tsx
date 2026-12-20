import { Component, type ReactNode } from "react";

interface Props {
  children: ReactNode;
}

interface State {
  hasError: boolean;
}

export class ErrorBoundary extends Component<Props, State> {
  override state: State = { hasError: false };

  static getDerivedStateFromError(): State {
    return { hasError: true };
  }

  override render(): ReactNode {
    if (this.state.hasError) {
      return (
        <div
          role="alert"
          className="mx-auto my-12 max-w-lg rounded-xl border border-line bg-panel p-6"
        >
          <h1 className="text-lg font-bold text-ink">Console view paused</h1>
          <p className="mt-2 text-sm text-muted">
            An unexpected rendering issue occurred. Operational dispatch on USSD and voice is
            unaffected.
          </p>
          <button
            type="button"
            onClick={() => window.location.reload()}
            className="mt-4 rounded-lg bg-brand px-4 py-2 text-sm font-semibold text-white hover:bg-brand/90"
          >
            Reload console
          </button>
        </div>
      );
    }
    return this.props.children;
  }
}
