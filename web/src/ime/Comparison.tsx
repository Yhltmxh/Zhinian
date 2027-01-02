/** 按行分组显示保存版差异。比较不会选定部署基准。 */
import { useState } from "react";
import { useSourceCheck } from "./useSourceCheck.ts";
import { useAction } from "../action.ts";
import { request, Rejected } from "../api.ts";
import type { usePermissions } from "../usePermissions.ts";
import { comparison, type Changes } from "./compare.ts";
import type { Entry } from "./preview.ts";
import { ensureReadable, type History, type VersionRef } from "./versions.ts";

function line(row: Entry) {
  return (
    <>
      <span>{row.kind === "word" ? "个人词" : "快捷短语"}</span> ·{" "}
      <bdi>{row.text}</bdi> <code>{row.code}</code>
    </>
  );
}

/** 分组按后台返回的稳定次序显示。仅未变项默认收起。 */
export function Difference({
  changes,
}: {
  /** 两版获准查看的选用行差异。 */ changes: Changes;
}) {
  const { added, changed, removed, unchanged } = changes;
  return (
    <div className="ime-diff">
      <p role="status">
        新增 {added.length} · 修改 {changed.length} · 移除 {removed.length} ·
        未变 {unchanged.length}
      </p>
      {added.length > 0 && (
        <section>
          <h3>新增</h3>
          {added.map((row) => (
            <p key={row.id}>{line(row)}</p>
          ))}
        </section>
      )}
      {changed.length > 0 && (
        <section>
          <h3>修改</h3>
          {changed.map(({ before, after }) => (
            <div className="ime-change" key={before.id}>
              <p>修改前 · {line(before)}</p>
              <p>修改后 · {line(after)}</p>
            </div>
          ))}
        </section>
      )}
      {removed.length > 0 && (
        <section>
          <h3>移除</h3>
          {removed.map((row) => (
            <p key={row.id}>{line(row)}</p>
          ))}
        </section>
      )}
      {unchanged.length > 0 && (
        <details>
          <summary>未变项（{unchanged.length} 条）</summary>
          {unchanged.map((row) => (
            <p key={row.id}>{line(row)}</p>
          ))}
        </details>
      )}
    </div>
  );
}

/** 上层在切换版本、权限修订或失联时卸载本次比较。 */
interface Props {
  /** 会话只用于本机请求。 */ token: string;
  /** 配对失效后清除页面。 */ expire: () => void;
  /** 核对两端时的可见版本。 */ list: History;
  /** 由历史版本选择器决定的终点。 */ target: VersionRef;
  /** 设定许可并挡住跨页失效后的旧响应。 */ permissions: ReturnType<
    typeof usePermissions
  >;
  /** 编辑器正在核对授权，暂缓比较。 */ busy: boolean;
  /** 授权刷新时保留用户选择的起点版号，0 表示尚未指定。 */ choice: number;
  /** 收起只清除结果，不改变已选的版本。 */ expanded: boolean;
  /** 通知上层保留比较方向。 */ select: (
    from: number,
    expanded: boolean,
  ) => void;
}

/** 比较方向只在本次选择中有效。未获权的版本按版明确授权，不能按空表展示。 */
export function Comparison({
  list,
  target,
  token,
  expire,
  permissions,
  busy,
  choice,
  expanded,
  select,
}: Props) {
  const action = useAction(expire);
  const [changes, setChanges] = useState<Changes | null>(null);
  const { status, changed, watch } = permissions;
  const candidates = list.versions.filter((v) => v.version !== target.version);
  const origin =
    candidates.find((v) => v.version === choice) ??
    candidates.find((v) => v.version < target.version) ??
    candidates[0];
  const sources = useSourceCheck(token, status, expire, {
    versions:
      changes && expanded
        ? list.versions.filter(
            (v) =>
              v.linked &&
              (v.version === origin?.version || v.version === target.version),
          )
        : [],
  });
  if (!status || !origin) return null;
  const missing = !origin.read ? origin : !target.read ? target : null;
  const { revision } = list;
  function compare() {
    if (!status || !origin) return;
    const valid = watch();
    setChanges(null);
    if (missing) {
      action.submit(
        (signal) => ensureReadable(token, status, missing, valid, signal),
        changed,
      );
      return;
    }
    const from = { version: origin.version, read: origin.read };
    const to = { version: target.version, read: target.read };
    action.submit(async (signal) => {
      const v = await request(
        "/api/ime/compare",
        token,
        { from, to, revision },
        signal,
      );
      if (
        !valid(status, from.read) ||
        !valid(status, to.read) ||
        signal.aborted
      )
        throw new Rejected("权限已变化，请重新比较。");
      return comparison(v, status, revision, from, to);
    }, setChanges);
  }
  return (
    <details
      className="ime-compare"
      open={expanded}
      onToggle={(e) => {
        const open = e.currentTarget.open;
        if (!open) {
          action.stopWaiting();
          setChanges(null);
        }
        select(origin.version, open);
      }}
    >
      <summary>比较保存版</summary>
      <p>只比较两版选用项，不含本页编辑。此处不会设定部署基准。</p>
      <div className="row">
        <label>
          比较起点
          <select
            aria-label="比较起点"
            value={origin.version}
            disabled={busy || action.pending}
            onChange={(e) => {
              select(Number(e.currentTarget.value), true);
              setChanges(null);
            }}
          >
            {candidates.map((v) => (
              <option value={v.version} key={v.version}>
                第 {v.version} 版
              </option>
            ))}
          </select>
        </label>
        <button onClick={compare} disabled={busy || action.pending}>
          {missing
            ? "允许读取第 " + missing.version + " 版"
            : "比较到第 " + target.version + " 版"}
        </button>
      </div>
      {missing && <p>比较需分别授权读取两版，读权包含排除行。</p>}
      {action.error && <p role="alert">{action.error}</p>}
      {sources.denied && (
        <p role="alert">无法核实比较所需的笔记来源，请重新选择可读版本。</p>
      )}
      {expanded && changes && sources.verified && (
        <Difference changes={changes} />
      )}
    </details>
  );
}
