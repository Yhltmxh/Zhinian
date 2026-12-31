/** 只在本批预览下记录一次模拟决定。离页、关闭或超时均不自动批准或重发。 */
import { useState } from "react";
import type { useAction } from "../action.ts";
import { Rejected, request } from "../api.ts";
import type { Materials } from "../ime/notes.ts";
import { decision, receipt } from "../permissions.ts";
import type { preview } from "./options.ts";

/** 每次打开预览独立确认，切换预览时父组件卸载此表单。 */
interface Props {
  /** 本机短会话。 */ token: string;
  /** 借用选材页的在途命令，刷新许可先撤下预览仍能接收回执。 */ action: ReturnType<
    typeof useAction
  >;
  /** 只回传原件引用。 */ selection: Materials;
  /** 用户核对过的完整范围及原始修订。 */ view: Awaited<
    ReturnType<typeof preview>
  >;
  /** 显示旧决定时不能超过其原始期限。 */ cutoff: number;
  /** 关闭预览不发命令。 */ close: () => void;
  /** 收到决定或回执不明时通知父级重查。 */ decided: (message: string) => void;
  /** 明确拒绝时撤下失效的选材。 */ reject: (err: unknown) => void;
}

/** 只回传模拟标志、原预览和原选材的依据，不能替换成后来刷新出的修订。 */
export function Approval({
  token,
  action,
  selection,
  view,
  cutoff,
  close,
  decided,
  reject,
}: Props) {
  const [agreed, setAgreed] = useState(false);
  function approve() {
    if (!agreed || view.approved) return;
    if (cutoff * 1000 <= Date.now()) {
      reject(new Rejected("预览已过期，请重新预览。"));
      return;
    }
    const cmd = {
      ...decision(view.head),
      selection,
      scope: view.scope,
      ticket: view.ticket,
      simulation: true,
    };
    action.submit(
      async (signal) =>
        receipt(
          await request(
            "/api/ime/model-approve",
            token,
            cmd,
            AbortSignal.any([signal, AbortSignal.timeout(8000)]),
          ),
          cmd,
        ),
      (r) =>
        decided(
          r.revoked
            ? "原模拟批准已撤销，请重新预览。"
            : "已记录本次模拟批准 #" +
                r.id.slice(-8) +
                "。未向模型发送请求。可到设置核对或撤销。",
        ),
      (err) => {
        if (err instanceof Rejected) reject(err);
        else
          decided(
            "未收到有效批准回执，未自动重发。请到设置核对，选材仍有效时也可重新预览。",
          );
      },
    );
  }
  return (
    <>
      <p>
        自预览起最多 15 分钟，至{" "}
        {new Date(cutoff * 1000).toLocaleString("zh-CN", { hour12: false })}{" "}
        或后台退出时结束。模拟批准不能派发。
      </p>
      {view.approved ? (
        <p>
          本批已有模拟批准 #{view.approved.slice(-8)}。
          <a href="#settings">到设置撤销</a>
        </p>
      ) : (
        <>
          {view.recorded && (
            <p>上次模拟批准已结束，历史回执 #{view.recorded.slice(-8)}。</p>
          )}
          <p>
            批准会停止尚未发布的词表导出。若正在备份，请等备份结束后重新预览。
          </p>
          <label className="ime-choice">
            <input
              type="checkbox"
              checked={agreed}
              disabled={action.pending}
              onChange={(e) => setAgreed(e.currentTarget.checked)}
            />
            我已核对本批文字、用途、接收方、模型和输出上限
          </label>
        </>
      )}
      <div className="row">
        {!view.approved && (
          <button
            type="button"
            className="primary"
            disabled={action.pending || !agreed}
            onClick={approve}
          >
            {action.pending ? "记录中…" : "模拟批准本批"}
          </button>
        )}
        <button type="button" disabled={action.pending} onClick={close}>
          关闭预览
        </button>
      </div>
    </>
  );
}
