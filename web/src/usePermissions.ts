/** 权限变化使旧展示失效。跨页只通知“需要重新查询”，不传播凭据或批准内容。 */
import { useCallback, useEffect, useRef, useState } from "react";
import { feedback, request, SessionExpired } from "./api.ts";
import { permissions, type Permissions } from "./permissions.ts";

/** 页面重新可见、其他页面改权和手动刷新时，先清除旧权限再查询。轮询只读，不代用户确认。 */
export function usePermissions(token: string, expire: () => void) {
  const [status, setStatus] = useState<Permissions | null>(null);
  const [error, setError] = useState("");
  const last = useRef<Permissions | null>(null);
  const invalidations = useRef(0);
  // 设置首次保存要等默认选项回执。即使刷新后再次读到相同权限，原密码输入也已失效。
  const watchStatus = useCallback(() => {
    const start = invalidations.current;
    return () => start === invalidations.current && last.current !== null;
  }, []);
  // 在交给浏览器发送正文之前同步核对。跨页撤销、失联或离页一旦发生，
  // 就不能再用刷新前开始的旧请求。正常轮询也可能先发现更新的修订。
  const watch = useCallback(() => {
    const start = invalidations.current;
    return (checked: Permissions, grant: string) => {
      const latest = last.current;
      return (
        start === invalidations.current &&
        latest !== null &&
        latest.head.identity === checked.head.identity &&
        (latest.head.revision < checked.head.revision ||
          (latest.head.revision === checked.head.revision &&
            latest.grants.some((g) => g.id === grant)))
      );
    };
  }, []);
  const channel = useRef<BroadcastChannel | null>(null);
  const reload = useRef<(() => void) | null>(null);
  useEffect(() => {
    const bus =
      typeof BroadcastChannel === "undefined"
        ? null
        : new BroadcastChannel("zhinian-permissions");
    channel.current = bus;
    let active: AbortController | undefined;
    let timer: number | undefined;
    function forget() {
      last.current = null;
      invalidations.current++;
    }
    function invalidate() {
      forget();
      setStatus(null);
    }
    function stop() {
      window.clearTimeout(timer);
      active?.abort();
    }
    function read() {
      stop();
      if (document.hidden) return;
      const controller = new AbortController();
      active = controller;
      // 同一窗口只有一个计时器。后端响应挂起时独立撤下旧展示，迟到的结果不再生效。
      timer = window.setTimeout(() => {
        controller.abort();
        invalidate();
        setError("核对权限超时。已隐藏原话，稍后会自动重查。");
        timer = window.setTimeout(read, 4000);
      }, 3000);
      void request("/api/permissions", token, undefined, controller.signal)
        .then((value) => {
          if (controller.signal.aborted) return;
          const checked = permissions(value);
          last.current = checked;
          setStatus(checked);
          setError("");
        })
        .catch((err: unknown) => {
          if (controller.signal.aborted) return;
          invalidate();
          if (err instanceof SessionExpired) {
            stop();
            expire();
            return;
          }
          setError(feedback(err));
        })
        .finally(() => {
          if (controller.signal.aborted) return;
          window.clearTimeout(timer);
          timer = window.setTimeout(read, 4000);
        });
    }
    function refresh() {
      invalidate();
      setError("");
      read();
    }
    reload.current = refresh;
    read();
    bus?.addEventListener("message", refresh);
    document.addEventListener("visibilitychange", refresh);
    return () => {
      stop();
      forget();
      reload.current = null;
      channel.current = null;
      bus?.close();
      document.removeEventListener("visibilitychange", refresh);
    };
  }, [token, expire]);
  const refresh = useCallback(() => reload.current?.(), []);
  const changed = useCallback(() => {
    channel.current?.postMessage("refresh");
    refresh();
  }, [refresh]);
  return { status, error, refresh, changed, watch, watchStatus };
}
