/** 用户先批准临时接收，核对范围后再单独决定是否永久保存。 */
import { useEffect, useRef, useState } from "react";
import { useDecision } from "../LocalDecisions.tsx";
import { useAction } from "../action.ts";
import { feedback, Rejected, request } from "../api.ts";
import { decision, receipt, type Decision } from "../permissions.ts";
import { ExportPanel } from "./ExportPanel.tsx";
import { usePermissions } from "../usePermissions.ts";
import {
  accepted,
  preview,
  type Preview,
  type PendingSave,
} from "./selection.ts";

/** 预检和签收只向当前配对的本机后台提交。 */
interface ImportProps extends PendingSave {
  /** 页面会话随离页销毁。 */
  token: string;
  /** 失效后回到配对页。 */
  expire: () => void;
  /** 用户主动查看签收后，定位到当时取得的任务。 */
  openTask: (id: string) => void;
}

const clock = new Intl.DateTimeFormat("zh-CN", {
  hour: "2-digit",
  minute: "2-digit",
  hour12: false,
});

/** 本次预检只展示后台核实的选项。签收不明确时，用户只能按原选择核对或去任务页查看。 */
export function ImportPanel({
  token,
  expire,
  openTask,
  saving,
  setSaving,
}: ImportProps) {
  const access = usePermissions(token, expire);
  const action = useAction(expire);
  const decide = useDecision();
  const [batch, setBatch] = useState<Preview | null>(null);
  const [selected, setSelected] = useState<string[]>([]);
  const [collect, setCollect] = useState<Decision | null>(null);
  const [signed, setSigned] = useState("");
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const result = useRef<HTMLHeadingElement>(null);
  const status = access.status;
  const pending = action.pending;
  const ready =
    batch &&
    status?.grants.some(
      (g) =>
        g.id === batch.id &&
        g.action === "collect" &&
        (batch.report
          ? g.source === "chatgpt" &&
            g.collection === "set-" + batch.report.collection
          : g.source === "example"),
    );
  const chosen = new Set(selected);
  const bytes =
    batch?.options.reduce(
      (total, opt) =>
        total + (chosen.has(opt.id) ? (opt.details?.bytes ?? 0) : 0),
      0,
    ) ?? 0;
  const tooLarge = !!batch?.report && bytes > batch.report.limit;

  useEffect(() => {
    if (!batch) return;
    const timer = window.setTimeout(
      () => {
        setBatch(null);
        setSelected([]);
        setNotice("临时选择已到期，请重新预检。");
      },
      Math.max(0, Date.parse(batch.expires) - Date.now()),
    );
    return () => window.clearTimeout(timer);
  }, [batch]);

  useEffect(() => {
    if (batch && status && !ready && !saving && !pending) {
      setBatch(null);
      setSelected([]);
      setNotice("这次接收已失效，请重新预检。");
    }
  }, [batch, status, ready, saving, pending]);

  useEffect(() => {
    if (ready || signed) result.current?.focus();
  }, [ready, signed]);

  function accept(p: Preview) {
    setCollect(null);
    setBatch(p);
    setSelected([]);
    setError("");
    setNotice("");
    setSigned("");
    access.changed();
  }

  function inspect() {
    if (!status) return;
    const cmd = collect ?? decision(status.head);
    setError("");
    setNotice("");
    setSigned("");
    setCollect(cmd);
    action.submit(
      async (signal) =>
        preview(
          await request("/api/imports/examples", token, cmd, signal),
          cmd,
        ),
      accept,
      (err) => {
        if (err instanceof Rejected) setCollect(null);
        setError(feedback(err));
        access.refresh();
      },
    );
  }
  function save() {
    if (!status) return;
    const cmd =
      saving ??
      (batch && ready && selected.length > 0
        ? {
            ...decision(status.head),
            previewId: batch.id,
            selected: batch.options
              .filter((i) => selected.includes(i.id))
              .map((i) => i.id),
          }
        : null);
    if (!cmd || tooLarge) return;
    setError("");
    setNotice("");
    setSaving(cmd);
    action.submit(
      async (signal) =>
        accepted(await request("/api/imports", token, cmd, signal), cmd),
      (j) => {
        setSaving(null);
        setBatch(null);
        setSelected([]);
        setSigned(j.id);
        access.changed();
      },
      (err) => {
        if (err instanceof Rejected) setSaving(null);
        setError(feedback(err));
        access.refresh();
      },
    );
  }
  function discard() {
    if (!status || !batch) return;
    const cmd = { ...decide(status.head, "revoke", batch.id), grant: batch.id };
    setError("");
    action.submit(
      async (signal) =>
        receipt(
          await request("/api/permissions/revoke", token, cmd, signal),
          cmd,
        ),
      () => {
        setBatch(null);
        setSelected([]);
        setNotice("已撤销临时接收，本批没有保存。");
        access.changed();
      },
      (err) => {
        setError(feedback(err));
        access.refresh();
      },
    );
  }

  return (
    <section className="panel import-panel" aria-label="会话归档">
      {!batch && !saving && !signed && !collect && (
        <ExportPanel
          token={token}
          status={status}
          watch={access.watch}
          action={action}
          accept={accept}
          refresh={access.changed}
        />
      )}
      {!batch && !saving && !signed && (
        <div className="row spread demo-entry">
          <div>
            <h2>
              体验归档 <span className="tag">内置样本</span>
            </h2>
            <p>5 条合成记录。允许后在本机临时保留 15 分钟，供你挑选。</p>
          </div>
          <button
            disabled={pending || !status}
            onClick={(e) => {
              if (e.detail <= 1) inspect();
            }}
          >
            {pending && collect
              ? "正在预检…"
              : collect
                ? "核对本次接收"
                : "允许临时接收并预检"}
          </button>
        </div>
      )}
      {batch && ready && !saving && (
        <h2>
          选择会话{" "}
          <span className="tag">
            {batch.report
              ? "ChatGPT · 集合 " + batch.report.collection
              : "内置样本"}
          </span>
        </h2>
      )}
      {access.error ? (
        <p role="alert">
          {access.error} <button onClick={access.refresh}>重新查询权限</button>
        </p>
      ) : (
        !status && <p role="status">正在核对本机权限…</p>
      )}
      {error && <p role="alert">{error}</p>}
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      {signed && (
        <div className="row spread confirmation">
          <div>
            <h3 tabIndex={-1} ref={result}>
              后台已签收
            </h3>
            <p>现在可以关闭网页。任务 #{signed.slice(-8)} 可查看每项结果。</p>
          </div>
          <div className="row">
            <button onClick={() => setSigned("")}>继续导入</button>
            <button className="primary" onClick={() => openTask(signed)}>
              查看归档任务
            </button>
          </div>
        </div>
      )}
      {saving ? (
        <div className="row spread confirmation">
          <p role="status">
            {pending
              ? "正在核对后台签收…"
              : "尚未确认结果，请先查看任务，或用原请求核对所选 " +
                saving.selected.length +
                " 条会话。"}
          </p>
          {!pending && (
            <button disabled={!status} onClick={save}>
              核对本次签收
            </button>
          )}
        </div>
      ) : (
        batch &&
        ready && (
          <>
            <div className="stats" role="status">
              <h3 tabIndex={-1} ref={result}>
                {batch.options.length} 条可选
              </h3>
              <span>{batch.duplicates} 条同批重复</span>
              <span>{batch.invalid} 条异常</span>
              {batch.report && (
                <>
                  <span>
                    {batch.options.filter((o) => o.details?.known).length}{" "}
                    条已归档
                  </span>
                  <span>{batch.report.unrecognized} 条无法识别</span>
                  <span>{batch.report.unmatched} 条待核对</span>
                  <span>{batch.report.unsupported} 条暂不支持</span>
                  <span>跳过 {batch.report.ignored} 个其他文件</span>
                </>
              )}
              <small>临时保留至 {clock.format(new Date(batch.expires))}</small>
            </div>
            {batch.report && (
              <div className="export-notes">
                <small>
                  已归档的相同版本仍可选，重导只复用。待核对项暂不可选。标有分支的会话会保留所有可见路径。
                </small>
                {batch.report.ambiguous > 0 && (
                  <p>
                    {batch.report.ambiguous}{" "}
                    条记录缺少会话键且内容相同，待匹配。请核对原始导出，本批未选入这些记录。
                  </p>
                )}
                {batch.report.isolated > 0 && (
                  <p role="alert">
                    有 {batch.report.isolated}{" "}
                    项既有任务无法核实，重复统计可能不全。
                  </p>
                )}
              </div>
            )}
            {batch.options.length > 0 ? (
              <fieldset disabled={pending} className="options">
                <legend>选择要保留的会话</legend>
                {batch.options.map((option) => (
                  <label key={option.id}>
                    <input
                      type="checkbox"
                      checked={chosen.has(option.id)}
                      onChange={(e) =>
                        setSelected(
                          e.currentTarget.checked
                            ? [...selected, option.id]
                            : selected.filter((id) => id !== option.id),
                        )
                      }
                    />
                    <span>
                      <bdi>{option.title}</bdi>
                      {option.details && (
                        <small className="option-detail">
                          {option.details.location} ·{" "}
                          <bdi>{option.details.project || "未归类"}</bdi> ·{" "}
                          {option.details.created || "时间未提供"} ·{" "}
                          {Math.ceil(option.details.bytes / 1024)} KiB
                          {option.details.branch && (
                            <strong>
                              {option.details.branch === "selected"
                                ? " · 有分支，导出已选定路径"
                                : " · 分支未知，仅归档"}
                            </strong>
                          )}
                          {option.details.snapshot && (
                            <strong> · 无会话键，仅按完整快照判重</strong>
                          )}
                          {option.details.known && <strong> · 已归档</strong>}
                        </small>
                      )}
                    </span>
                    <small>{option.messages} 条消息</small>
                  </label>
                ))}
              </fieldset>
            ) : (
              <p className="notice">
                本次没有可保存的会话。请撤销本次接收后检查其他导出文件。
              </p>
            )}
            <div className="commit-area">
              <div>
                <strong>已选 {selected.length} 条</strong>
                {batch.report && (
                  <small>
                    {" "}
                    · 集合 {batch.report.collection} · {Math.ceil(bytes / 1024)}{" "}
                    / {batch.report.limit / 1024} KiB
                  </small>
                )}
                {tooLarge && (
                  <p role="alert">
                    所选内容超过签收上限，请减少选择，剩余会话可重新预检后分批保存。
                  </p>
                )}
                <p>
                  所选原话将永久保存到本机。阅读版写入本次资料库，默认位置是数据目录下的{" "}
                  <code>sources</code>。若通过 <code>-sources</code>{" "}
                  指定了目录，则写入该目录。网页查看原文需要另行授权。
                </p>
              </div>
              <div className="row">
                <button disabled={pending} onClick={discard}>
                  撤销临时接收
                </button>
                <button
                  className="primary"
                  disabled={pending || !selected.length || tooLarge}
                  onClick={save}
                >
                  确认保存所选
                </button>
              </div>
            </div>
          </>
        )
      )}
    </section>
  );
}
