/** 已配对的状态查询。共用可见性、超时、重新核实与会话清理。 */
import { useCallback, useEffect, useRef, useState } from "react";
import { feedback, request, SessionExpired } from "./api.ts";

/** 查询参数在同一用途和配对期间保持稳定，不含凭据、可执行命令或用户输入。 */
interface Query<T> {
  /** 同源查询入口，核对时可补记异常。 */
  path: string;
  /** 核查可能补记异常时须以同源 POST 提交空对象，不能重发用户命令。 */
  postEmpty?: true;
  /** 只读查询所需的不透明标识，不放入地址、广播或存储。 */
  lookup?: Readonly<Record<string, string | number>>;
  /** 每次读取都校验完整响应。 */
  parse: (value: unknown) => T;
  /** 对应查询需要失效重读的跨页通知，无需传递数据。 */
  channel: string;
  /** 按本轮已核实的进度决定下次等待的毫秒数。查询失败时以空值回到低频。 */
  interval: number | ((latest: T | null) => number);
  /** 超时后隐藏旧结果，仅向当前页面报告固定提示。 */
  timeout: string;
}

/** 只在页面可见且需要数据时串行读取。失效时先清空，停止后不接收迟到结果。 */
export function useVisibleQuery<T>(
  token: string,
  expire: () => void,
  source: Query<T>,
  active = true,
) {
  // 区分导航计数和打开中心时的读取。切换入口的第一帧也不能用旧快照填充新页面。
  const [result, setResult] = useState<{
    source: Query<T>;
    data: T | null;
    error: string;
  } | null>(null);
  const reload = useRef<(() => void) | null>(null);
  useEffect(() => {
    if (!active) {
      setResult(null);
      return;
    }
    const bus =
      typeof BroadcastChannel === "undefined"
        ? null
        : new BroadcastChannel(source.channel);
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
      let latest: T | null = null;
      void request(
        source.path,
        token,
        source.postEmpty ? {} : source.lookup,
        AbortSignal.any([control.signal, timeout]),
      )
        .then((value) => {
          if (control.signal.aborted) return;
          latest = source.parse(value);
          setResult({ source, data: latest, error: "" });
        })
        .catch((err: unknown) => {
          if (control.signal.aborted) return;
          if (err instanceof SessionExpired) {
            setResult(null);
            stop();
            expire();
            return;
          }
          setResult({
            source,
            data: null,
            error: timeout.aborted ? source.timeout : feedback(err),
          });
        })
        .finally(() => {
          if (control.signal.aborted) return;
          const { interval } = source;
          timer = window.setTimeout(
            read,
            typeof interval === "number" ? interval : interval(latest),
          );
        });
    }
    function refresh() {
      setResult(null);
      read();
    }
    reload.current = refresh;
    bus?.addEventListener("message", refresh);
    document.addEventListener("visibilitychange", refresh);
    refresh();
    return () => {
      stop();
      reload.current = null;
      bus?.close();
      document.removeEventListener("visibilitychange", refresh);
    };
  }, [token, expire, source, active]);
  const refresh = useCallback(() => reload.current?.(), []);
  const current = active && result?.source === source ? result : null;
  return { data: current?.data ?? null, error: current?.error ?? "", refresh };
}
