/** 本机试用和正式外发共用逐次确认表单。父组件以票据为 key，重新核对后不能沿用勾选。 */
import { useId, useState } from "react";

import type { Choices } from "./options.ts";

/** 到期或后端重启后，不能再凭此表单发送。已接收的回答仍按预览时的期限处理。 */
export function RequestConsent({
  purpose,
  provider,
  live,
  scope,
  expires,
  retry,
  disabled,
  submit,
}: {
  /** 仅使用当次预览核实的名称，完整端点在同一预览显示。 */ provider: string;
  /** 来自后台及当前预览，用户不能在此切换接收方。 */ live: boolean;
  /** 原预览指定的用途。 */ purpose:
    "chat.ask" | "dictionary.intent" | "dictionary.suggest";
  /** 仅普通问答提供已核对的消息数和上文轮次。 */ scope?: string | undefined;
  /** 签发时固定的截止秒数。 */ expires: number;
  /** 已有失败或无法取回原结果时还须核对重复调用风险。 */ retry: boolean;
  /** 等待其他决定或本次回执。 */ disabled: boolean;
  /** 只有用户分别批准后才回交父组件。 */ submit: (decisions: Choices) => void;
}) {
  const scopeId = useId();
  const [send, sendOnce] = useState(false);
  const [charge, acceptCharge] = useState(false);
  const [stage, keep] = useState(false);
  const [again, acknowledge] = useState(false);
  const words = purpose === "dictionary.suggest";
  const target = words
    ? "本批词条建议"
    : purpose === "dictionary.intent"
      ? "本句意图建议"
      : "本轮回答";
  const limit = new Date(expires * 1000);
  return (
    <fieldset className="trial-consent" disabled={disabled}>
      <legend>
        {live ? `${provider} 外发 · 仅本次` : "离线验证 · 仅本次"}
      </legend>
      <p>
        {live
          ? `本次请求会将上面的指令和材料发给 ${provider}。关页后后台继续处理。停止只能尽力取消，已发送的内容无法收回，平台仍可能计费。`
          : "实际接收方为本机 HTTPS 测试程序，使用合成凭据。关页后后台会继续核对原请求和模拟 Token 用量。"}
      </p>
      <p>
        为中断后继续核对，知年会在本机暂存{target}
        的文本、指纹和状态。派发和本机暂存均截止于
        <time dateTime={limit.toISOString()}>
          {" "}
          {limit.toLocaleString("zh-CN", { hour12: false })}
        </time>
        。
        正式保存、取消、拒存、校验失败或许可失效后清除暂存文本，保留回执与用量。
        {words
          ? "另行允许保存和阅读后，才能查看建议。"
          : "通过校验后，按本会话的许可保存。"}
      </p>
      <p>
        重启后台后本次派发许可失效。已接收的回答在暂存期限内可按权续验。仅撤销派发不影响本机存取。
      </p>
      {retry && (
        <label className="ime-choice">
          <input
            type="checkbox"
            checked={again}
            onChange={(e) => acknowledge(e.currentTarget.checked)}
          />
          我已核对上次尝试，接受重复调用风险
        </label>
      )}
      <label className="ime-choice">
        <input
          type="checkbox"
          checked={send}
          onChange={(e) => sendOnce(e.currentTarget.checked)}
        />
        {live
          ? `允许将预览内容发送到 ${provider} 一次`
          : "允许将预览内容发送到本机接收端一次"}
      </label>
      {live && (
        <label className="ime-choice">
          <input
            type="checkbox"
            checked={charge}
            onChange={(e) => acceptCharge(e.currentTarget.checked)}
          />
          我接受本次请求可能产生的平台费用
        </label>
      )}
      <label className="ime-choice">
        <input
          type="checkbox"
          checked={stage}
          onChange={(e) => keep(e.currentTarget.checked)}
        />
        允许在本机暂存{target}
      </label>
      {scope && (
        <p id={scopeId}>
          <strong>{scope}</strong>
        </p>
      )}
      <button
        className="primary"
        type="button"
        aria-describedby={scope ? scopeId : undefined}
        disabled={!send || !stage || (live && !charge) || (retry && !again)}
        onClick={() =>
          submit({ send, stage, retry: again, ...(live ? { charge } : {}) })
        }
      >
        {live
          ? `批准本次并发送到 ${provider}`
          : words
            ? "批准并提交离线任务"
            : "批准并发送到本机"}
      </button>
    </fieldset>
  );
}
