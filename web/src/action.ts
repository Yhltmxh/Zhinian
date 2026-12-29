/** 页面命令只在用户操作时发出，组件卸载不向后台发送取消。 */
import { useEffect, useRef, useState } from "react";
import { feedback, SessionExpired } from "./api.ts";

/** 同一表单同时至多发一条命令。切页终止本地等待，迟到结果不能写入新页面。提供 reject 时由调用方展示脱敏失败提示。 */
export function useAction(expire?: () => void) {
  const active = useRef<AbortController | null>(null);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  useEffect(
    () => () => {
      active.current?.abort();
      active.current = null;
    },
    [],
  );
  function submit<T>(
    send: (signal: AbortSignal) => Promise<T>,
    accept: (value: T) => void,
    reject?: (error: unknown) => void,
  ) {
    // 禁用按钮要等到下一次渲染，先用同步引用拦住同一轮事件中的重复提交。
    if (active.current) return;
    const controller = new AbortController();
    active.current = controller;
    setPending(true);
    setError("");
    void send(controller.signal)
      .then((value) => {
        if (!controller.signal.aborted) accept(value);
      })
      .catch((reason: unknown) => {
        if (controller.signal.aborted) return;
        if (reason instanceof SessionExpired && expire) expire();
        // 页面可将失败提示绑定至原操作对象。会话过期和离页不交给该回调。
        else if (reject) reject(reason);
        else setError(feedback(reason));
      })
      .finally(() => {
        if (active.current === controller) {
          active.current = null;
          setPending(false);
        }
      });
  }
  // 放弃本页等待只终止传输。后端可能已经签收，调用方必须保留原键、重新核对结果。
  function stopWaiting() {
    const inFlight = active.current;
    active.current = null;
    inFlight?.abort();
    setPending(false);
  }
  return { pending, error, submit, stopWaiting };
}
