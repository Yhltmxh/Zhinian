/** 词表页和对话内的独立导出都按同一权限时点读取版本清单。 */
import { useState, useEffect } from "react";
import { feedback, request, SessionExpired } from "../api.ts";
import type { Permissions } from "../permissions.ts";
import { history, type History } from "./versions.ts";

/** 与权限轮询同批查版本号。公开清单缺失或损坏时不能用空白编辑替代，迟到响应不能覆盖新修订。 */
export function useHistory(
  token: string,
  status: Permissions | null,
  expire: () => void,
) {
  const [list, setList] = useState<History | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    if (!status) return;
    const controller = new AbortController();
    const timer = window.setTimeout(() => {
      controller.abort();
      setList(null);
      setError("核对词表超时，已暂停展示。");
    }, 3000);
    void request("/api/ime/history", token, undefined, controller.signal)
      .then((v) => {
        if (controller.signal.aborted) return;
        setList(history(v, status));
        setError("");
      })
      .catch((err: unknown) => {
        if (controller.signal.aborted) return;
        setList(null);
        if (err instanceof SessionExpired) expire();
        else setError(feedback(err));
      })
      .finally(() => window.clearTimeout(timer));
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [token, status, expire]);
  const current =
    list &&
    status?.head.identity === list.head.identity &&
    status.head.revision === list.head.revision
      ? list
      : null;
  return { list: current, error };
}
