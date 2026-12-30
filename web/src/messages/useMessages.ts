/** 消息按原记录查询，不缓存正文，不自动提交操作。 */
import { useEffect, useRef, useState } from "react";
import { feedback, request, SessionExpired } from "../api.ts";
import { messages, type MessageList } from "./references.ts";

/** 可见时串行刷新。切页、改权或查询失败即撤下旧视图，卸载后不接收迟到结果。 */
export function useMessages(token: string, expire: () => void) {
  const [data, setData] = useState<MessageList | null>(null);
  const [error, setError] = useState("");
  const reload = useRef<(() => void) | null>(null);
  useEffect(() => {
    const bus =
      typeof BroadcastChannel === "undefined"
        ? null
        : new BroadcastChannel("zhinian-permissions");
    let timer: number | undefined;
    let pending: AbortController | undefined;
    function stop() {
      window.clearTimeout(timer);
      pending?.abort();
    }
    function read() {
      stop();
      if (document.hidden) return;
      const control = new AbortController();
      pending = control;
      const timeout = AbortSignal.timeout(8000);
      void request(
        "/api/messages",
        token,
        undefined,
        AbortSignal.any([control.signal, timeout]),
      )
        .then((value) => {
          if (control.signal.aborted) return;
          setData(messages(value));
          setError("");
        })
        .catch((err: unknown) => {
          if (control.signal.aborted) return;
          setData(null);
          if (err instanceof SessionExpired) {
            stop();
            expire();
            return;
          }
          setError(timeout.aborted ? "核对消息超时。" : feedback(err));
        })
        .finally(() => {
          if (!control.signal.aborted) timer = window.setTimeout(read, 5000);
        });
    }
    function refresh() {
      setData(null);
      setError("");
      read();
    }
    reload.current = refresh;
    bus?.addEventListener("message", refresh);
    document.addEventListener("visibilitychange", refresh);
    read();
    return () => {
      stop();
      reload.current = null;
      bus?.close();
      document.removeEventListener("visibilitychange", refresh);
    };
  }, [token, expire]);
  return { data, error, refresh: () => reload.current?.() };
}
