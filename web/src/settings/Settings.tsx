/** 本机设置只汇总当前会话能核实的状态。授权仍从各项操作进入，撤销沿用同一份决定。 */
import { useEffect, useRef, useState } from "react";
import { ModelSettings } from "../models/ModelSettings.tsx";
import { Grants } from "../Grants.tsx";
import { useAction } from "../action.ts";
import { usePermissions } from "../usePermissions.ts";
import { StopControl } from "./Stop.tsx";
import { ReminderControl } from "./ReminderControl.tsx";
import type { Reminders } from "./useReminders.ts";

/** 工作台持有配对状态，设置页只在该会话内查询或撤销许可。 */
interface SettingsProps {
  /** 已配对的本机短会话。 */
  token: string;
  /** 会话过期时交还工作台清除私有展示。 */
  expire: () => void;
  /** 用户二次确认后由工作台等待停服回执。 */
  stop: () => void;
  /** 只控制工作台内待办计数，不影响授权清单。 */
  reminders: Reminders;
  /** 从未配置的对话入口进入时，成功保存全局凭据才返回。 */ returnToChat: boolean;
}

/** 仅在权限查询成功时显示运行状态。断线、刷新或改权时一并撤下清单和待确认的撤权操作。 */
export function Settings({
  token,
  expire,
  stop,
  reminders,
  returnToChat,
}: SettingsProps) {
  const { status, error, refresh, changed, watchStatus } = usePermissions(
    token,
    expire,
  );
  const revocation = useAction(expire);
  const [notice, setNotice] = useState("");
  const title = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    title.current?.focus();
  }, []);

  function update(text: string) {
    setNotice(text);
    changed();
    title.current?.focus();
  }

  return (
    <section className="settings">
      <div className="section-title row spread">
        <h1 ref={title} tabIndex={-1}>
          设置与权限
        </h1>
        <button
          className="quiet"
          onClick={() => {
            setNotice("");
            refresh();
            reminders.refresh();
          }}
        >
          刷新设置
        </button>
      </div>
      {notice && (
        <p role="status" className="notice">
          {notice}
        </p>
      )}
      <div className="settings-grid">
        <ModelSettings
          token={token}
          expire={expire}
          verified={!!status}
          watchStatus={watchStatus}
          returnToChat={returnToChat}
        />
        <div className="settings-local">
          <ReminderControl state={reminders} />
          <section className="panel local-status" aria-label="本机后台">
            <div className="row spread">
              <h2>本机后台</h2>
              {status && <span className="online">后台运行中</span>}
            </div>
            {status ? (
              <>
                <p>关闭网页后，已签收的任务会继续。重开网页时需要配对。</p>
                <a href="#tasks">查看后台任务</a>
              </>
            ) : error ? (
              <p role="alert">{error} 请检查启动窗口，再刷新设置。</p>
            ) : (
              <p role="status">正在核对后台状态…</p>
            )}
            <StopControl stop={stop} />
          </section>
        </div>
        {status && (
          <Grants
            key={status.head.identity + "-" + status.head.revision}
            token={token}
            action={revocation}
            status={status}
            refresh={update}
          />
        )}
      </div>
      {status && status.grants.length > 0 && (
        <p className="settings-help">
          接收、保存和阅读分别授权。单次备份许可请到「任务」中的「本地备份」查看或撤销。
        </p>
      )}
    </section>
  );
}
