/** 工作台的显示开关，未能核实时不猜测当前值。 */
import { useLayoutEffect, useRef } from "react";
import type { Reminders } from "./useReminders.ts";

/** 只修改本机偏好，工作台持有查询，切页不会发出第二条命令。 */
export function ReminderControl({
  state,
}: {
  /** 同一配对内与导航共用的已核实状态和操作。 */
  state: Reminders;
}) {
  const { data, error, pending, notice, toggle } = state;
  const button = useRef<HTMLButtonElement>(null);
  const requested = useRef(false);
  useLayoutEffect(() => {
    if (!requested.current || pending || (!data && !error)) return;
    requested.current = false;
    if (document.activeElement === document.body) button.current?.focus();
  }, [pending, data, error]);
  return (
    <section className="panel reminder-settings" aria-label="工作台提醒">
      <div className="row spread">
        <h2>工作台提醒</h2>
        {pending ? (
          <p role="status">正在保存提醒设置…</p>
        ) : error ? (
          <p role="alert">{error} 请刷新设置。</p>
        ) : !data ? (
          <p role="status">正在核对提醒设置…</p>
        ) : (
          <button
            ref={button}
            className="reminder-switch"
            type="button"
            role="switch"
            aria-checked={data.enabled}
            aria-describedby="reminder-hint"
            aria-label="工作台待办提醒"
            onKeyDown={(event) => {
              if (event.key === "Enter" && event.repeat) event.preventDefault();
            }}
            onClick={(event) => {
              // 回执可能早于双击的第二次点击，不能让它再次翻转开关。
              if (event.detail > 1) return;
              requested.current = true;
              toggle();
            }}
          >
            <span aria-hidden="true" />
            {data.enabled ? "已开启" : "已关闭"}
          </button>
        )}
      </div>
      {data && !pending && !error && notice && <p role="status">{notice}</p>}
      <p id="reminder-hint">在「消息中心」旁显示待办数。关闭后仍可查看消息。</p>
      <a href="#messages">查看消息中心</a>
      <small>仅此数据目录 · 重启后沿用</small>
    </section>
  );
}
