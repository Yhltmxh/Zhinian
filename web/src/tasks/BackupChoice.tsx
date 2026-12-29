/** 每次确认都从未选择开始。更换许可、挂载或目标时丢弃上次勾选。 */
import { useState } from "react";
import { decision } from "../permissions.ts";
import type { BackupCommand, BackupPanel } from "./backups.ts";

/** 签收命令只提交用户核对过的选择号。 */
interface ChoiceProps {
  /** 当前可用的目标、来源及目录阅读许可。 */
  panel: BackupPanel;
  /** 用户确认后才发出单次决定。 */
  submit: (cmd: BackupCommand) => void;
}

/** 对应目录需另有阅读许可。附件和私有历史各自选择，不能从勾选资料库推断。 */
export function BackupChoice({ panel, submit }: ChoiceProps) {
  const { target, head, vault, sources } = panel;
  const [includeVault, setVault] = useState(false);
  const [includeSources, setSources] = useState(false);
  const [attachments, setAttachments] = useState(false);
  const [history, setHistory] = useState(false);
  if (!target)
    return (
      <p>
        未连接备份目标。请先停止程序，启动时用 <code>-backup</code>{" "}
        指定数据目录和两库之外的已有目录。
      </p>
    );
  const pickVault = vault?.grant && includeVault;
  const pickSources = sources?.grant && includeSources;
  const ready = !!(pickVault || pickSources);
  return (
    <div className="backup-choice">
      <p>
        保存到{" "}
        <strong>
          <bdi>{target.name}</bdi> / ZhinianBackups
        </strong>{" "}
        <small>#{target.id.slice(-8)}</small>
      </p>
      <fieldset>
        <legend>选择要复制的整库 Markdown</legend>
        <div className="backup-options">
          <label>
            <input
              type="checkbox"
              checked={!!pickVault}
              disabled={!vault?.grant}
              onChange={(e) => setVault(e.target.checked)}
            />
            <span>
              主库{" "}
              <small>
                <bdi>{vault?.name ?? "未连接"}</bdi>
                {vault && !vault.grant && " · 需阅读许可"}
              </small>
            </span>
          </label>
          <label>
            <input
              type="checkbox"
              checked={!!pickSources}
              disabled={!sources?.grant}
              onChange={(e) => setSources(e.target.checked)}
            />
            <span>
              资料库{" "}
              <small>
                <bdi>{sources?.name ?? "未连接"}</bdi>
                {sources && !sources.grant && " · 需阅读许可"}
              </small>
            </span>
          </label>
        </div>
        {(!vault?.grant || !sources?.grant) && (
          <p>
            <a href="#archive">前往归档</a> 连接并单独允许读取所需目录。
          </p>
        )}
      </fieldset>
      <div className="backup-options">
        <label>
          <input
            type="checkbox"
            checked={attachments}
            onChange={(e) => setAttachments(e.target.checked)}
          />
          <span>
            支持的附件 <small>文本、PDF、图片和音视频</small>
          </span>
        </label>
        <label>
          <input
            type="checkbox"
            checked={history}
            onChange={(e) => setHistory(e.target.checked)}
          />
          <span>
            私有历史 <small>授权、任务、保护记录及获准的归档原话</small>
          </span>
        </label>
      </div>
      <p className="backup-warning">
        ZIP
        不加密。整库包含磁盘上的批注和阅读版，即使会话未单独授权阅读。无法识别正文中的所有秘密，请先核对文件和目标。
      </p>
      <div className="row spread">
        <small>
          {ready
            ? "单文件最多 8 MiB，整包最多 512 MiB。备份期间暂停新授权和任务变更。"
            : "请至少选择一个已允许读取的库。"}
        </small>
        <button
          className="primary"
          disabled={!ready}
          onKeyDown={(e) => {
            if (e.repeat && e.key === "Enter") e.preventDefault();
          }}
          onClick={(e) => {
            if (ready && e.detail <= 1)
              submit({
                ...decision(head),
                target: target.id,
                ...(pickVault ? { vault: vault.id } : {}),
                ...(pickSources ? { sources: sources.id } : {}),
                attachments,
                history,
              });
          }}
        >
          允许并备份一次
        </button>
      </div>
    </div>
  );
}
