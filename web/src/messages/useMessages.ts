/** 消息中心与导航角标来自同一轮读取，不缓存正文或重放任务。 */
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

/** 打开中心立即重查，离开后仅在提醒开启时低频读取，始终只用一条查询。 */
export function useMessages(
  token: string,
  expire: () => void,
  mode: "center" | "badge" | "off",
) {
  return useVisibleQuery(
    token,
    expire,
    mode === "center" ? center : badge,
    mode !== "off",
  );
}
