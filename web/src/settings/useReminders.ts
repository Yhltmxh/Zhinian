/** 提醒偏好属于当前工作台的数据目录。跨页只发失效通知，不传设置、消息或凭据。 */
import { useMemo, useRef, useState } from "react";
import {
  feedback,
  Rejected,
  request,
  RequestError,
  requestKey,
} from "../api.ts";
import { useAction } from "../action.ts";
import { useVisibleQuery } from "../useVisibleQuery.ts";
import { reminderResult, reminderSettings } from "./reminderState.ts";

/** 只在主动切换时提交绝对值和修订。丢回执时同样重查当前偏好，不做第二次切换。 */
export function useReminders(token: string, expire: () => void) {
  const action = useAction(expire);
  // 同一配对内保留已确认的最高修订。读到仍合规的旧文件时也不能擅自恢复提醒。
  const latest = useRef(0);
  const source = useMemo(
    () => ({
      path: "/api/settings/reminders",
      channel: "zhinian-reminders",
      interval: 15000,
      timeout: "核对提醒设置超时。",
      parse(value: unknown) {
        const current = reminderSettings(value);
        if (current.revision < latest.current)
          throw new RequestError("提醒设置已回退，请保留原记录并检查存储。");
        latest.current = current.revision;
        return current;
      },
    }),
    [],
  );
  const view = useVisibleQuery(token, expire, source, !action.pending);
  const [notice, setNotice] = useState("");
  function sync() {
    view.refresh();
    if (typeof BroadcastChannel === "undefined") return;
    const bus = new BroadcastChannel(source.channel);
    bus.postMessage("refresh");
    bus.close();
  }
  function toggle() {
    if (!view.data) return;
    const cmd = {
      requestKey: requestKey(),
      expectedRevision: view.data.revision,
      enabled: !view.data.enabled,
    };
    setNotice("");
    action.submit(
      async (signal) =>
        reminderResult(
          await request(
            source.path,
            token,
            cmd,
            AbortSignal.any([signal, AbortSignal.timeout(8000)]),
          ),
          cmd,
        ),
      (saved) => {
        // 成功回执也约束紧接着的第一次查询，不能等读到新代才阻止回退。
        latest.current = Math.max(latest.current, saved.revision);
        sync();
      },
      (err) => {
        setNotice(
          err instanceof Rejected
            ? feedback(err)
            : "未收到有效回执，已重新查询本机设置。",
        );
        sync();
      },
    );
  }
  function refresh() {
    setNotice("");
    view.refresh();
  }
  return { ...view, notice, refresh, toggle, pending: action.pending };
}

/** 设置页只显示已核对的状态，工作台导航用同一份开关决定是否提示。 */
export type Reminders = ReturnType<typeof useReminders>;
