/** 演示批准与单次派发分别由用户确认。离页、关闭或超时均不自动批准或重发。 */
import { useEffect, useState } from "react";
import type { useAction } from "../action.ts";
import { Rejected, request } from "../api.ts";
import type { Materials } from "../ime/notes.ts";
import { decision, receipt } from "../permissions.ts";
import { modelJob } from "./jobs.ts";
import { wordDispatch, type preview, type Choices } from "./options.ts";
import { RequestConsent } from "./RequestConsent.tsx";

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

/** 只回传用户确认的决定、原预览和原选材依据。刷新出的新修订不能替代原确认。 */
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
  const live = "mode" in view.recipient && view.recipient.mode === "live";
  const group = live ? "模型词条任务" : "离线词条任务";
  const [agreed, setAgreed] = useState(false);
  const [sendOnce, setSendOnce] = useState(false);
  const [allowRetry, setAllowRetry] = useState(false);
  const [ended, setEnded] = useState(false);
  useEffect(() => {
    if (!view.approved || !view.offline || !cutoff) return;
    const timer = window.setTimeout(
      () => setEnded(true),
      Math.max(0, cutoff * 1000 - Date.now()),
    );
    return () => window.clearTimeout(timer);
  }, [view.approved, view.offline, cutoff]);
  function command() {
    if (view.ticket.expires * 1000 <= Date.now()) {
      reject(new Rejected("预览已过期，请重新预览。"));
      return;
    }
    return {
      ...decision(view.head),
      selection,
      scope: view.scope,
      ticket: view.ticket,
      simulation: view.simulation,
    };
  }
  const choice = { send: sendOnce, stage: false, retry: allowRetry };
  function submit(selected: Choices) {
    const delivery = wordDispatch(view, selected);
    if (!delivery) return;
    const cmd = command();
    if (!cmd) return;
    const { existing } = view;
    // 复用也须带回原预览。已有结果失效时后台拒绝此次命令，不得转成一次新批准。
    action.submit(
      async (signal) => {
        const reply = modelJob(
          await request(
            "/api/ime/model-jobs",
            token,
            {
              ...cmd,
              ...delivery,
            },
            AbortSignal.any([signal, AbortSignal.timeout(8000)]),
          ),
          {
            model: view.recipient.profile.name,
            custom: !!view.recipient.profile.custom,
            ...(existing ? { existing } : {}),
          },
        );
        return reply;
      },
      (job) =>
        decided(
          (existing
            ? "已复用原任务"
            : live
              ? `已签收 ${view.recipient.profile.provider} 任务`
              : "已确认离线任务") +
            " #" +
            job.id.slice(-8) +
            "。请在「" +
            group +
            "」核对进度。",
        ),
      (err) => {
        if (err instanceof Rejected) reject(err);
        else
          decided(
            "未收到有效任务回执，未自动重发。请先核对「" + group + "」。",
          );
      },
    );
  }
  function approve() {
    if (!view.simulation || !agreed || view.approved) return;
    const cmd = command();
    if (!cmd) return;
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
        本次预览{live ? "及新批准的外发" : view.offline && "及新批准的离线派发"}
        自预览起最多 15 分钟，至{" "}
        <time dateTime={new Date(view.ticket.expires * 1000).toISOString()}>
          {new Date(view.ticket.expires * 1000).toLocaleString("zh-CN", {
            hour12: false,
          })}
        </time>{" "}
        或后台退出时结束。{view.simulation && "模拟批准不能派发。"}
      </p>
      {(view.offline || live) && (
        <div className="model-dispatch">
          <h4>
            {group} ·{" "}
            {live ? "正式外发" : view.simulation ? "固定回答" : "本机接收端"}
          </h4>
          {view.existing ? (
            <p>
              本批已有回答 #{view.existing.slice(-8)}
              。按当前许可复用，不再派发。
            </p>
          ) : view.pending ? (
            <p>
              相关任务的送达或保存状态仍待核对。请先查看原任务，暂时不能重发。
            </p>
          ) : !view.simulation ? (
            <>
              <p>批准会停止尚未发布的词表导出。采用和导出仍须单独确认。</p>
              <RequestConsent
                key={view.ticket.seal}
                live={live}
                provider={view.recipient.profile.provider}
                purpose="dictionary.suggest"
                expires={view.ticket.expires}
                retry={!!view.retry}
                disabled={action.pending}
                submit={submit}
              />
            </>
          ) : (
            <>
              <p>
                只在本机模拟一次传输并统计模拟
                Token。关页后后台继续，保存词表和导出仍须单独确认。批准会停止尚未发布的词表导出。
              </p>
              {view.retry && (
                <label className="ime-choice">
                  <input
                    type="checkbox"
                    checked={allowRetry}
                    disabled={action.pending}
                    onChange={(e) => setAllowRetry(e.currentTarget.checked)}
                  />
                  此前处理失败或服务限流。我已核实可能重复调用，仍要另批一次
                </label>
              )}
              <label className="ime-choice">
                <input
                  type="checkbox"
                  checked={sendOnce}
                  disabled={action.pending}
                  onChange={(e) => setSendOnce(e.currentTarget.checked)}
                />
                我已核对本批范围，允许本机模拟派发一次
              </label>
            </>
          )}
          {(view.existing || (view.simulation && !view.pending)) && (
            <button
              type="button"
              className="primary"
              disabled={action.pending || !wordDispatch(view, choice)}
              onClick={() => submit(choice)}
            >
              {view.existing ? "核对并复用原任务" : "批准并提交离线任务"}
            </button>
          )}
        </div>
      )}
      {view.simulation && (
        <>
          {view.offline && <h4>仅演示批准 · 不创建任务</h4>}
          {view.approved && (ended || !cutoff) ? (
            <p>原模拟批准已结束，重新预览后可再次演示。</p>
          ) : view.approved ? (
            <p>
              本批已有模拟批准 #{view.approved.slice(-8)}。原批准截止于{" "}
              <time dateTime={new Date(cutoff * 1000).toISOString()}>
                {new Date(cutoff * 1000).toLocaleString("zh-CN", {
                  hour12: false,
                })}
              </time>{" "}
              或后台退出时。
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
        </>
      )}
      <div className="row">
        {view.simulation && !view.approved && (
          <button
            type="button"
            className={view.offline ? undefined : "primary"}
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
