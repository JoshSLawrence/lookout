import { CircleAlert, CircleCheck, Info, TriangleAlert, X, type LucideIcon } from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";

import { Button } from "./Button";
import { cx } from "./styles";
import { ToastContext, type ToastOptions, type ToastTone, type Toaster } from "./useToast";

/** How long a toast stays, unless the pointer or focus is on it. */
export const toastDurationMs = 6_000;
/** The length of the leaving animation. */
const leaveMs = 180;

const icons: Record<ToastTone, { icon: LucideIcon; className: string }> = {
  success: { icon: CircleCheck, className: "text-success-soft-fg" },
  info: { icon: Info, className: "text-info-soft-fg" },
  warning: { icon: TriangleAlert, className: "text-warning-soft-fg" },
  danger: { icon: CircleAlert, className: "text-danger" },
};

interface ShownToast extends ToastOptions {
  id: number;
  leaving: boolean;
}

/**
 * Holds the toasts useToast shows, bottom right, in a polite live region,
 * so a screen reader reads each one as it appears. Dismissing one that's
 * gone already does nothing.
 */
export function ToastProvider({ children }: { children: ReactNode }) {
  const [toasts, setToasts] = useState<ShownToast[]>([]);
  const nextId = useRef(1);

  const dismiss = useCallback((id: number) => {
    setToasts((ts) => ts.map((t) => (t.id === id ? { ...t, leaving: true } : t)));
    setTimeout(() => {
      setToasts((ts) => ts.filter((t) => t.id !== id));
    }, leaveMs);
  }, []);

  const toaster = useMemo<Toaster>(
    () => ({
      show: (toast) => {
        const id = nextId.current++;
        setToasts((ts) => [...ts, { ...toast, id, leaving: false }]);
        return () => {
          dismiss(id);
        };
      },
    }),
    [dismiss],
  );

  return (
    <ToastContext value={toaster}>
      {children}
      {/* Fixed to the window's right edge, so it stays put as a dialog locks the page (index.css). */}
      <section
        aria-label="Notifications"
        aria-live="polite"
        data-scroll-lock-fixed
        className="pointer-events-none fixed right-4 bottom-4 z-[60] flex w-[360px] max-w-[calc(100vw-32px)] flex-col gap-2"
      >
        {toasts.map((t) => (
          <ToastItem key={t.id} toast={t} onDismiss={dismiss} />
        ))}
      </section>
    </ToastContext>
  );
}

function ToastItem({ toast, onDismiss }: { toast: ShownToast; onDismiss: (id: number) => void }) {
  const [paused, setPaused] = useState(false);
  const remaining = useRef(toastDurationMs);
  const { id, persistent = false } = toast;

  // Counts down only while nothing is on it, keeping what's left on pause.
  // A persistent toast stays until it's dismissed.
  useEffect(() => {
    if (paused || persistent) return;
    const started = Date.now();
    const timer = setTimeout(() => {
      onDismiss(id);
    }, remaining.current);
    return () => {
      clearTimeout(timer);
      remaining.current -= Date.now() - started;
    };
  }, [paused, persistent, id, onDismiss]);

  const { icon: Icon, className } = icons[toast.tone ?? "success"];
  return (
    <div
      onPointerEnter={() => {
        setPaused(true);
      }}
      onPointerLeave={() => {
        setPaused(false);
      }}
      onFocus={() => {
        setPaused(true);
      }}
      onBlur={() => {
        setPaused(false);
      }}
      className={cx(
        "pointer-events-auto flex items-start gap-2.5 rounded-md border border-border bg-surface py-3 pr-2 pl-3.5 text-[13.5px] text-fg shadow-md",
        toast.leaving ? "animate-toast-out" : "animate-toast-in",
      )}
    >
      <Icon aria-hidden size={16} className={cx("mt-0.5 shrink-0", className)} />
      <div className="min-w-0 flex-1">
        <p className="font-semibold">{toast.title}</p>
        {toast.description !== undefined && <p className="text-fg-2">{toast.description}</p>}
        {toast.action && (
          <Button
            size="xs"
            className="mt-2"
            onClick={() => {
              toast.action?.onClick();
              onDismiss(id);
            }}
          >
            {toast.action.label}
          </Button>
        )}
      </div>
      <Button
        variant="ghost"
        size="xs"
        icon={X}
        aria-label={`Dismiss: ${toast.title}`}
        onClick={() => {
          toast.onDismiss?.();
          onDismiss(id);
        }}
      />
    </div>
  );
}
