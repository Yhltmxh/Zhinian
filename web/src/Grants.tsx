/** 查看和撤销本机决定。只说明生效范围，不在许可面板中展示受限原话。 */
import { useRef, useState } from "react";
import { useDecision } from "./LocalDecisions.tsx";
import type { useAction } from "./action.ts";
import { request, feedback } from "./api.ts";
import {
  receipt,
  sourceLabel,
  type Grant,
  type Permissions,
} from "./permissions.ts";

/** 设置与归档按同一策略修订同步清单。切换修订时父组件卸载旧的确认表单。 */
interface GrantsProps {
  /** 本次页面的短会话。 */
  token: string;
  /** 此时仍可操作的许可。 */
  status: Permissions;
  /** 权限轮询先于撤销回执时，父页继续等待，按新修订重建本表单。 */
  action: ReturnType<typeof useAction>;
  /** 完成或回执不明时重新查询本机状态。 */
  refresh: (notice: string) => void;
}

const purpose = {
  collect: "临时接收",
  store: "永久保存",
  read: "本机阅读",
  export: "单次导出",
  simulate: "模拟批准",
  offline: "离线派发",
  outbound: "单次外发",
};
function grantName(g: Grant) {
  return g.source === "model-response" ? "暂存回答" : purpose[g.action];
}
const exportImpact = "撤销会阻止尚未发布的这次导出。已发布的文件仍会保留。";
const impact = {
  outbound:
    "撤销会阻止尚未接管的请求。已发送的内容无法收回，仍可能计费。本机暂存与读写许可分开撤销。",
  offline:
    "撤销会阻止未接管的离线任务，已接管的请求将尽力停止。仍有权阅读的本地结果可以继续审阅。",
  simulate: "将撤销本次模拟批准。核对记录不包含原文，没有请求需要撤回。",
  export: exportImpact,
  collect: "本次预检和选择会立即失效。已签收的归档任务不受影响。",
  store: "依赖此许可的待办不能再保存。已保存的原文和单独获准的阅读不受影响。",
  read: "该许可覆盖的原文会在工作台锁定。已保存的文件仍保留在本机。",
};

const imeImpact = {
  ...impact,
  collect: "本批接收和预览将失效。页面上手填的草稿仍保留。",
  store: "撤销不删除本版，也不改变单独授予的阅读许可。",
  read: "本版及依赖它的草稿和预览将隐藏，未保存编辑会丢失。磁盘上的版本仍保留。",
};

/** 从当前清单明确选中一个许可，显示撤销后果，再按选中时的修订提交。 */
export function Grants({ token, status, action, refresh }: GrantsProps) {
  const decide = useDecision();
  const [confirm, setConfirm] = useState("");
  const trigger = useRef<HTMLButtonElement | null>(null);
  const panel = useRef<HTMLParagraphElement>(null);
  const selected = status.grants.find((g) => g.id === confirm);
  function clear() {
    setConfirm("");
    requestAnimationFrame(() => trigger.current?.focus());
  }
  function revoke() {
    if (!selected) return;
    const cmd = {
      ...decide(status.head, "revoke", selected.id),
      grant: selected.id,
    };
    action.submit(
      async (signal) =>
        receipt(
          await request(
            "/api/permissions/revoke",
            token,
            cmd,
            AbortSignal.any([signal, AbortSignal.timeout(8000)]),
          ),
          cmd,
        ),
      () =>
        refresh(
          selected.action === "simulate"
            ? "已撤销模拟批准。"
            : "已撤销" + grantName(selected) + "许可。",
        ),
      (err) => refresh(feedback(err) + " 请核对最新许可清单。"),
    );
  }
  return (
    <section
      className="panel grants"
      aria-label="本机权限"
      onKeyDown={(e) => {
        if (e.key === "Escape" && !action.pending && selected) clear();
      }}
    >
      <h2>本机权限</h2>
      {!status.grants.length ? (
        <p>当前没有有效许可。</p>
      ) : (
        <>
          <p>每次决定只允许一种用途。撤销不会删除已保存的文件。</p>
          <ul>
            {status.grants.map((g) => (
              <li key={g.id}>
                <div className="row spread">
                  <div>
                    <strong>
                      {grantName(g)} · {sourceLabel(g)}
                      {g.count &&
                      g.source !== "markdown" &&
                      g.source !== "ime" &&
                      g.source !== "ime-result"
                        ? " · " +
                          g.count +
                          (g.action === "simulate" ||
                          g.action === "offline" ||
                          g.action === "outbound"
                            ? " 项"
                            : " 条")
                        : ""}
                    </strong>
                    {(g.action === "simulate" ||
                      g.action === "offline" ||
                      g.action === "outbound") &&
                      g.expires && (
                        <small>
                          {g.action === "outbound"
                            ? "仅限本次 DeepSeek 请求。"
                            : g.action === "offline"
                              ? "仅限本次离线任务。"
                              : "不能派发。"}
                          请在{g.source === "chat-model" ? "对话" : "词表"}
                          重新预览以核对范围。后台退出或{" "}
                          {new Date(g.expires * 1000).toLocaleString("zh-CN", {
                            hour12: false,
                          })}{" "}
                          到期。
                        </small>
                      )}
                    {g.source === "model-response" && g.expires && (
                      <small>
                        只处理本次回答。重启后仍可在原期限内续验，不能重发。到期时间{" "}
                        {new Date(g.expires * 1000).toLocaleString("zh-CN", {
                          hour12: false,
                        })}
                        。
                      </small>
                    )}
                    {g.source === "markdown" && (
                      <small>
                        还包括附件名称和以后新增的文件。请对照归档页的许可编号。
                      </small>
                    )}
                    <small>
                      {new Date(g.time).toLocaleString("zh-CN", {
                        hour12: false,
                      })}{" "}
                      · 许可 #{g.id.slice(-8)}
                    </small>
                  </div>
                  <button
                    className="stop"
                    aria-label={"撤销" + grantName(g) + " #" + g.id.slice(-8)}
                    disabled={action.pending || !!selected}
                    onClick={(e) => {
                      trigger.current = e.currentTarget;
                      setConfirm(g.id);
                      requestAnimationFrame(() => panel.current?.focus());
                    }}
                  >
                    撤销
                  </button>
                </div>
                {g.id === confirm && (
                  <div className="confirm-revoke">
                    <p tabIndex={-1} ref={panel}>
                      {g.action === "outbound"
                        ? impact.outbound
                        : g.source === "model-response"
                          ? "将停止尚未接管的请求，清理未保存的暂存回答。已正式保存的内容保留。"
                          : g.source === "chat"
                            ? g.action === "read"
                              ? "将隐藏这段会话及其上文，不能继续提问。"
                              : g.action === "store"
                                ? "不能继续保存问答。仍获准的原有消息可以查看。"
                                : "这次输入不能再用于预览和发送。"
                            : g.source === "chat-model"
                              ? (g.collection === "dictionary.intent"
                                  ? "未派发的意图理解"
                                  : "未派发的问答") +
                                "将停止，接管后尽力停止，已保存的内容保留。"
                              : g.source === "markdown"
                                ? "依赖此许可的扫描将停止，相关清单与原文会隐藏。磁盘文件和单独授权的归档阅读不受影响。"
                                : g.source === "ime-result"
                                  ? g.action === "read"
                                    ? "将隐藏这批建议、依赖它的版本和差异，相关版本将无法导出。"
                                    : "本批不能再记录审阅决定或新采用。已保存的结果仍须单独授权阅读。"
                                  : g.source === "ime-note"
                                    ? "本项词条用途将失效。相关选材、建议及版本会隐藏，无法继续导出。笔记原件和已保存的文件仍保留。"
                                    : g.source === "ime"
                                      ? imeImpact[g.action]
                                      : impact[g.action]}
                      未完成的备份可能因撤权而停止。
                      {g.action !== "export" &&
                        status.grants.some(
                          (other) => other.action === "export",
                        ) &&
                        "这也会停止尚未发布的词表导出。"}
                    </p>
                    <div className="row">
                      <button disabled={action.pending} onClick={clear}>
                        保留许可
                      </button>
                      <button
                        className="stop"
                        disabled={action.pending}
                        onClick={revoke}
                      >
                        {action.pending ? "正在撤销…" : "确认撤销"}
                      </button>
                    </div>
                  </div>
                )}
              </li>
            ))}
          </ul>
        </>
      )}
    </section>
  );
}
