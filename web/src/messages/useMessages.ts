/** 消息中心与导航角标来自同一轮读取，不缓存正文或重放任务。 */
import { useEffect } from "react";
import { useVisibleQuery } from "../useVisibleQuery.ts";
import { messages } from "./references.ts";

const center = {
  path: "/api/messages",
  parse: messages,
  channel: "zhinian-permissions",
  interval: 5000,
  timeout: "核对消息超时。",
};
const badge = { ...center, interval: 15000 };
const changed = "zhinian-messages";

/** 原记录可能已经处理完成。只请求重查，丢回执时也不能按本页操作猜测剩余数量。 */
export function messagesChanged() {
  window.dispatchEvent(new Event(changed));
}

/** 打开中心立即重查，离开后仅在提醒开启时低频读取，始终只用一条查询。 */
export function useMessages(
  token: string,
  expire: () => void,
  mode: "center" | "badge" | "off",
) {
  const inbox = useVisibleQuery(
    token,
    expire,
    mode === "center" ? center : badge,
    mode !== "off",
  );
  const { refresh } = inbox;
  useEffect(() => {
    // 提醒关闭时本页不发查询，仍要通知对方页面重新核对。消息变化不能使权限确认失效。
    const bus =
      typeof BroadcastChannel === "undefined"
        ? null
        : new BroadcastChannel(changed);
    function notify() {
      refresh();
      bus?.postMessage("refresh");
    }
    window.addEventListener(changed, notify);
    bus?.addEventListener("message", refresh);
    return () => {
      window.removeEventListener(changed, notify);
      bus?.close();
    };
  }, [refresh]);
  return inbox;
}
