/** 已配对的状态查询。共用可见性、超时、重新核实与会话清理。 */
import { useCallback, useEffect, useRef, useState } from "react";
import { feedback, Rejected, request, SessionExpired } from "./api.ts";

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
  /** 只传失效信号。由上级查询统一撤下的详情不重复订阅。 */
  channel: string | null;
  /** 按本轮已核实的进度决定下次等待的毫秒数。查询失败时以空值回到低频。 */
  interval: number | ((latest: T | null) => number);
  /** 只读进度首次中断时提前重查的等待毫秒数。拒绝、过期和连续失败不加速。 */
  recoverAfter?: number;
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
  const reload = useRef<{
    refresh: () => void;
    read: () => void;
    bus: BroadcastChannel | null;
  } | null>(null);
  useEffect(() => {
    if (!active) {
      setResult(null);
      return;
    }
    const bus =
      !source.channel || typeof BroadcastChannel === "undefined"
        ? null
        : new BroadcastChannel(source.channel);
    let timer: number | undefined;
    let pending: AbortController | undefined;
    let failed = false;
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
      let recovery: number | undefined;
      void request(
        source.path,
        token,
        source.postEmpty ? {} : source.lookup,
        AbortSignal.any([control.signal, timeout]),
      )
        .then((value) => {
          if (control.signal.aborted) return;
          latest = source.parse(value);
          failed = false;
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
          // 不沿用无法核实的读权。短暂中断先撤下旧结果，只在恢复失败后提示人工检查。
          if (!failed && !(err instanceof Rejected))
            recovery = source.recoverAfter;
          failed = true;
          if (recovery !== undefined) {
            setResult(null);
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
            recovery ??
              (typeof interval === "number" ? interval : interval(latest)),
          );
        });
    }
    function refresh() {
      setResult(null);
      read();
    }
    reload.current = { refresh, read, bus };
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
  const refresh = useCallback(() => reload.current?.refresh(), []);
  // 提前执行下一轮只读查询。仅限仍可展示当前结果的进度更新，失效必须走 refresh。
  const poll = useCallback(() => reload.current?.read(), []);
  // 从订阅所用的同一个对象通知其他页面，避免本页收到自己的消息再次清空并中止查询。
  const notify = useCallback(
    () => reload.current?.bus?.postMessage("refresh"),
    [],
  );
  const current = active && result?.source === source ? result : null;
  return {
    data: current?.data ?? null,
    error: current?.error ?? "",
    refresh,
    poll,
    notify,
  };
}
