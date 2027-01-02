/** 停服作用于本机实例。工作台接管确认后的等待，切换导航不会重交命令。 */
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { invalid, record, Rejected, request } from "../api.ts";
import { useAction } from "../action.ts";

/** 只由设置页提供显式二次确认。 */
interface StopProps {
  /** 清楚影响后，请求本次配对所属的后台停止接单。 */
  stop: () => void;
}

/** 默认焦点在保留运行的选项，取消后返回原入口。 */
export function StopControl({ stop }: StopProps) {
  const [review, setReview] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const keep = useRef<HTMLButtonElement>(null);
  useLayoutEffect(() => {
    if (review) keep.current?.focus();
  }, [review]);
  function dismiss() {
    setReview(false);
    requestAnimationFrame(() => button.current?.focus());
  }
  return (
    <div
      className="runtime-stop"
      onKeyDown={(e) => {
        if (review && e.key === "Escape") dismiss();
      }}
    >
      {review ? (
        <div className="confirm-revoke" role="group" aria-label="确认停服范围">
          <p id="stop-impact">
            所有页面都会断开。未发送的对话草稿和待查回的原句会丢失，请先保留。未签收的上传和预检会失效。重启后，已签收的试跑和归档可继续，暂停或取消的项目保持原状。中断的手动备份只核对结果，不重新复制。
          </p>
          <div className="row">
            <button ref={keep} onClick={dismiss} aria-describedby="stop-impact">
              继续运行
            </button>
            <button
              className="stop"
              onClick={stop}
              aria-describedby="stop-impact"
            >
              确认停止后台
            </button>
          </div>
        </div>
      ) : (
        <button ref={button} className="stop" onClick={() => setReview(true)}>
          停止本机后台
        </button>
      )}
    </div>
  );
}

const notices = {
  pending: ["正在提交停服请求", "正在等待本机后台确认，请稍候。"],
  accepted: [
    "后台正在停止",
    "已停止接收新任务。请等启动窗口退出，再重新启动知年、配对并查看任务。",
  ],
  other: [
    "本次工作台已断开",
    "另一页面已请求停止后台。请检查启动窗口，重新启动后再配对。",
  ],
  unknown: [
    "未能确认停止结果",
    "请检查知年启动窗口。若已退出，请重新启动。若仍在运行，请刷新页面并重新配对。",
  ],
  rejected: ["后台未接受停服请求", "请检查启动窗口，刷新页面后重新配对。"],
};

/** 只在回执明确时通知其他页面清除会话。通知本身不执行停服，不传递会话或记录。 */
export function useStop(token: string, expire: () => void) {
  const action = useAction(expire);
  const [result, setResult] = useState<keyof typeof notices | null>(null);
  const channel = useRef<BroadcastChannel | null>(null);
  useEffect(() => {
    if (!token || typeof BroadcastChannel === "undefined") return;
    const bus = new BroadcastChannel("zhinian-runtime");
    channel.current = bus;
    bus.onmessage = (event) => {
      if (event.data !== "stopping") return;
      setResult("other");
      expire();
    };
    return () => {
      channel.current = null;
      bus.close();
    };
  }, [token, expire]);
  function stop() {
    action.submit(
      async (signal) => {
        const response = await request(
          "/api/runtime/stop",
          token,
          { confirm: true },
          AbortSignal.any([signal, AbortSignal.timeout(8000)]),
        );
        if (!record(response) || response.stopping !== true) return invalid();
      },
      () => {
        setResult("accepted");
        expire();
        channel.current?.postMessage("stopping");
      },
      (err) => {
        setResult(err instanceof Rejected ? "rejected" : "unknown");
        expire();
      },
    );
  }
  return {
    stop,
    notice: result ? notices[result] : action.pending ? notices.pending : null,
  };
}
