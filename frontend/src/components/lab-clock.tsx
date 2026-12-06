"use client";
import { useEffect, useState } from "react";
import { Clock3 } from "lucide-react";
import { api, elapsed } from "@/lib/api";
import { isPreview } from "@/lib/runtime";
import { randomBrowserUUID } from "@/lib/utils";
import { useUser } from "./shell";

type Clock = { active: boolean; elapsed_ms: number };

export default function LabClock({
  labId,
  exerciseId,
}: {
  labId: number;
  exerciseId?: number;
}) {
  const { data: user } = useUser();
  const enabled = user?.role === "student" && !isPreview;
  const [clock, setClock] = useState<Clock>();
  const [display, setDisplay] = useState(0);
  const [error, setError] = useState(false);

  useEffect(() => {
    if (!enabled) return;
    const tab = randomBrowserUUID();
    let disposed = false;
    let visible = false;
    let stamp = performance.now();
    let current: Clock | undefined;
    let nextTick: ReturnType<typeof setTimeout> | undefined;
    let pending = Promise.resolve();

    function request(active: boolean) {
      clearTimeout(nextTick);
      pending = pending.then(async () => {
        if (active && (!visible || disposed)) return;
        try {
          const response = await api<Clock>("/labs/" + labId + "/clock", {
            method: "POST",
            body: JSON.stringify({
              tab,
              visible: active,
              exercise_id: exerciseId,
            }),
            keepalive: true,
          });
          if (disposed) return;
          stamp = performance.now();
          current = response;
          setClock(response);
          setDisplay(response.elapsed_ms);
          setError(false);
        } catch {
          if (disposed) return;
          current = undefined;
          setError(true);
        }
        if (active && visible && !disposed) {
          clearTimeout(nextTick);
          nextTick = setTimeout(
            () => request(true),
            current?.active ? 8000 : 2000,
          );
        }
      });
    }

    function setVisible(active: boolean) {
      if (visible === active) return;
      visible = active;
      request(active);
    }
    const pause = () => setVisible(false);
    const sync = () => setVisible(document.visibilityState === "visible");
    document.addEventListener("visibilitychange", sync);
    window.addEventListener("pagehide", pause);
    window.addEventListener("pageshow", sync);
    sync();

    const ticker = setInterval(() => {
      if (current?.active && visible)
        setDisplay(
          current.elapsed_ms + Math.min(performance.now() - stamp, 15000),
        );
    }, 250);

    return () => {
      pause();
      disposed = true;
      clearTimeout(nextTick);
      clearInterval(ticker);
      document.removeEventListener("visibilitychange", sync);
      window.removeEventListener("pagehide", pause);
      window.removeEventListener("pageshow", sync);
    };
  }, [enabled, labId, exerciseId]);

  if (!enabled) return null;
  return (
    <div className="lab-clock">
      <Clock3 size={16} />
      <span>Время работы</span>
      <time className="mono">{elapsed(display)}</time>
      {error ? (
        <small role="status">Время не синхронизировано</small>
      ) : (
        clock && !clock.active && <small>Таймер приостановлен</small>
      )}
    </div>
  );
}
