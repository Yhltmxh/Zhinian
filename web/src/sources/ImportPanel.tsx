/** 用户先批准临时接收，核对范围后再单独决定是否永久保存。 */
import { useEffect, useRef, useState } from "react";
import { useDecision } from "../LocalDecisions.tsx";
import { useAction } from "../action.ts";
import { feedback, Rejected, request } from "../api.ts";
import { decision, receipt, type Decision } from "../permissions.ts";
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
    status?.grants.some((g) => g.id === batch.id && g.action === "collect");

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
      (p) => {
        setCollect(null);
        setBatch(p);
        setSelected([]);
        access.changed();
      },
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
    if (!cmd) return;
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
    <section className="panel import-panel" aria-label="归档内置样本">
      <div className="row spread">
        <div>
          <h2>
            会话归档 <span className="tag">内置样本</span>
          </h2>
          <p>5 条合成记录。允许后在本机临时保留 15 分钟，供你挑选。</p>
        </div>
        {!batch && !saving && (
          <button
            className="primary"
            disabled={pending || !status}
            onClick={(e) => {
              if (e.detail <= 1) inspect();
            }}
          >
            {pending
              ? "正在预检…"
              : collect
                ? "核对本次接收"
                : "允许临时接收并预检"}
          </button>
        )}
      </div>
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
          <button onClick={() => openTask(signed)}>查看归档任务</button>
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
              <small>临时保留至 {clock.format(new Date(batch.expires))}</small>
            </div>
            <fieldset disabled={pending} className="options">
              <legend>选择要保留的会话</legend>
              {batch.options.map((option) => (
                <label key={option.id}>
                  <input
                    type="checkbox"
                    checked={selected.includes(option.id)}
                    onChange={(e) =>
                      setSelected(
                        e.currentTarget.checked
                          ? [...selected, option.id]
                          : selected.filter((id) => id !== option.id),
                      )
                    }
                  />
                  <span>{option.title}</span>
                  <small>{option.messages} 条消息</small>
                </label>
              ))}
            </fieldset>
            <div className="commit-area">
              <div>
                <strong>已选 {selected.length} 条</strong>
                <p>
                  所选原话将永久保存到本机，阅读版放在资料库 sources
                  中。网页查看原文需要另行授权。
                </p>
              </div>
              <div className="row">
                <button disabled={pending} onClick={discard}>
                  撤销临时接收
                </button>
                <button
                  className="primary"
                  disabled={pending || !selected.length}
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
