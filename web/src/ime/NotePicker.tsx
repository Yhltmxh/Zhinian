/** 用户主动列一批笔记，再选一篇核对属性。所有原文只在本页存活。 */
import { useEffect, useEffectEvent, useState } from "react";
import { useAction } from "../action.ts";
import {
  feedback,
  count,
  record,
  request,
  SessionExpired,
  Rejected,
  NoteBusy,
} from "../api.ts";
import { location, type Directory } from "../archive/directories.ts";
import { decision, permissions, receipt, type Head } from "../permissions.ts";
import type { usePermissions } from "../usePermissions.ts";
import {
  allowed,
  noteFields,
  noteList,
  previewNote,
  type Field,
  type NoteRef,
} from "./notes.ts";
import type { DraftActions } from "./review.ts";
import { ModelPreview } from "../models/ModelPreview.tsx";
import { CandidatePane } from "./CandidatePane.tsx";
import { sameHead, type History } from "./versions.ts";

/** 与同页版本、编辑和导出共用一次权限轮询。 */
interface Props {
  /** 当前版明确打开后，候选可以加入同一个编辑器。 */ draft: DraftActions | null;
  /** 仅在已配对页面使用。 */ token: string;
  /** 失联、撤权和跨页通知使旧响应失效。 */ access: ReturnType<
    typeof usePermissions
  >;
  /** 当前保存版本，只按已有许可对照。 */ list: History | null;
  /** 配对失效时清除整个工作台。 */ expire: () => void;
}

/** 每次改选笔记都丢弃原来的用途选择和预览。 */
interface Choice {
  /** 只有后台给的编号。 */ source: NoteRef;
  /** 当前目录允许用户辨认的字段。 */ options: Field[];
  /** 按下预览后只准展示完整匹配的子集。 */ preview?: Awaited<
    ReturnType<typeof previewNote>
  >;
}

const reasons = {
  link: "包含链接或路径",
  missing: "没有明确填写",
  complex: "属性边界或写法不明确",
  limit: "超过数量或长度上限",
};
const label = { title: "标题", tag: "标签" };
const retry = "请点「重新列出笔记」后再选择。";
const stale = "笔记或许可已变化，或暂时无法核实。" + retry;

/** 只由用户动作发出目录检查、授权和预览。后台轮询仅复核已打开的一篇。 */
export function NotePicker({ token, access, expire, list, draft }: Props) {
  const { status, changed, watch, refresh } = access;
  const action = useAction(expire);
  const [open, setOpen] = useState(false);
  const [vault, setVault] = useState<Directory | null>();
  const [names, setNames] = useState<ReturnType<typeof noteList>>([]);
  const [choice, setChoice] = useState<Choice | null>(null);
  const [checked, setChecked] = useState<string[]>([]);
  const [verified, setVerified] = useState<Head | null>(null);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState("");
  const [modelNotice, setModelNotice] = useState("");
  const read = vault?.grant;
  const canList =
    status &&
    read &&
    status.grants.some(
      (g) =>
        g.id === read && g.source === "markdown" && g.collection === "vault",
    );
  const visible =
    choice &&
    !action.pending &&
    status &&
    canList &&
    sameHead(verified, status.head) &&
    allowed(choice.preview?.selection ?? choice.source, status)
      ? choice
      : null;
  const selected =
    visible?.options.flatMap((f) =>
      "id" in f && checked.includes(f.id) ? [f] : [],
    ) ?? [];

  // 同一修订的权限轮询不应取消正在进行的原件复核，否则超时计时器可能永远无法触发。
  const latest = useEffectEvent(() => status);
  const identity = status?.head.identity,
    revision = status?.head.revision;
  useEffect(() => {
    if (!choice) return;
    const status = latest();
    if (!status) {
      setVerified(null);
      return;
    }
    const q = choice.preview?.selection ?? choice.source;
    if (!allowed(q, status)) {
      setChoice(null);
      setNames([]);
      setFailure(stale);
      return;
    }
    // 已有读权失效时，即使正在等待下一次预览，也立刻丢弃整个选择。
    // 新授权可短暂跨越多个修订，回执到达后再核对新字段。
    if (action.pending) return;
    const controller = new AbortController();
    const valid = watch();
    let timer: number;
    async function verify() {
      if (!status || !choice) return;
      try {
        const signal = AbortSignal.any([
          controller.signal,
          AbortSignal.timeout(3000),
        ]);
        const raw = await request(
          "/api/ime/fields",
          token,
          choice.source,
          signal,
        );
        if (controller.signal.aborted) return;
        // 另一页或子面板的授权回执可能晚于字段查询。先隐藏，重查许可后仍须复核原件。
        if (
          record(raw) &&
          record(raw.head) &&
          raw.head.identity === status.head.identity &&
          count(raw.head.revision) &&
          raw.head.revision > status.head.revision
        ) {
          setVerified(null);
          refresh();
          return;
        }
        const items = noteFields(raw, choice.source, status);
        if (controller.signal.aborted || !valid(status, q.read)) return;
        const same =
          items.length === choice.options.length &&
          items.every((f, i) => {
            const old = choice.options[i];
            return (
              old &&
              f.kind === old.kind &&
              ("reason" in f
                ? "reason" in old && f.reason === old.reason
                : "id" in old &&
                  f.id === old.id &&
                  f.text === old.text &&
                  f.grant === old.grant)
            );
          });
        if (!same) throw new Rejected(stale);
        setBusy(false);
        setVerified(status.head);
        timer = window.setTimeout(() => void verify(), 2000);
      } catch (err: unknown) {
        if (controller.signal.aborted) return;
        if (err instanceof SessionExpired) expire();
        else if (err instanceof NoteBusy) {
          // 只对明确的互斥占用延迟重核。失败或响应挂起仍按失联处理。
          setBusy(true);
          setVerified(null);
          timer = window.setTimeout(() => void verify(), 1200);
        } else {
          setBusy(false);
          setChoice(null);
          setNames([]);
          setFailure(stale);
        }
      }
    }
    if (busy) timer = window.setTimeout(() => void verify(), 1200);
    else if (sameHead(verified, status.head))
      timer = window.setTimeout(() => void verify(), 2000);
    else void verify();
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [
    choice,
    token,
    expire,
    identity,
    revision,
    watch,
    refresh,
    action.pending,
    verified,
    busy,
  ]);

  function reset() {
    setModelNotice("");
    setBusy(false);
    setChoice(null);
    setChecked([]);
    setFailure("");
    setVerified(null);
  }
  function reject(err: unknown, authorizing = false) {
    reset();
    // 即使没收到授权回执也可能已经落盘。下次先重新查询目录，不能沿用授权前的按钮。
    setVault(undefined);
    setNames([]);
    setFailure(
      feedback(err) +
        (authorizing ? " 部分许可可能已经生效，请先到「设置」核对。" : ""),
    );
    changed();
  }
  function listNotes(approve = false) {
    if (!status) return;
    reset();
    setOpen(true);
    setNames([]);
    const valid = watch();
    action.submit(
      async (signal) => {
        let current = status;
        let d = location(
          await request("/api/directories", token, undefined, signal),
          "vault",
          status,
        );
        if (approve) {
          if (!d || d.id !== vault?.id || d.grant) throw new Rejected(stale);
          const cmd = { ...decision(status.head), kind: "vault", id: d.id };
          const r = await receipt(
            await request("/api/permissions/directory", token, cmd, signal),
            cmd,
          );
          current = permissions(
            await request("/api/permissions", token, undefined, signal),
          );
          if (
            r.revoked ||
            r.current !== r.revision ||
            current.head.revision !== r.revision ||
            !valid(current, r.id)
          )
            throw new Rejected(stale);
          d = { ...d, grant: r.id };
        }
        if (!d?.grant) return { vault: d, names: [] };
        const names = noteList(
          await request(
            "/api/ime/notes",
            token,
            { id: d.id, read: d.grant },
            signal,
          ),
          current.head,
        );
        if (!valid(current, d.grant)) throw new Rejected(stale);
        return { vault: d, names };
      },
      (v) => {
        setVault(v.vault);
        setNames(v.names);
        if (approve) changed();
      },
      (err) => reject(err, approve),
    );
  }
  function select(note: string) {
    reset();
    if (!note || !status || !read || !canList) return;
    const valid = watch(),
      source = { note, read };
    action.submit(
      async (signal) => {
        const options = noteFields(
          await request("/api/ime/fields", token, source, signal),
          source,
          status,
        );
        if (!valid(status, read)) throw new Rejected(stale);
        return { source, options };
      },
      (v) => setChoice(v),
      reject,
    );
  }
  function preview() {
    setModelNotice("");
    if (!visible || !status || !selected.length) return;
    const valid = watch();
    setFailure("");
    action.submit(
      async (signal) => {
        const v = await previewNote(
          token,
          status,
          visible.source,
          selected,
          valid,
          AbortSignal.any([signal, AbortSignal.timeout(12000)]),
        );
        if (!valid(v.checked, v.selection.read)) throw new Rejected(stale);
        return v;
      },
      (v) => {
        const options = visible.options.map((f) =>
          "id" in f ? (v.items.find((item) => item.id === f.id) ?? f) : f,
        );
        setChoice({ ...visible, options, preview: v });
        setVerified(null);
        if (v.checked.head.revision !== status.head.revision) changed();
      },
      (err) =>
        reject(
          err,
          selected.some((f) => !f.grant),
        ),
    );
  }
  return (
    <section className="panel ime-note" aria-label="从笔记整理">
      <div className="row spread">
        <div>
          <h2>笔记选材</h2>
          <small>
            只读主库中的一篇笔记。标题和标签逐项授权，仅在本机处理。
          </small>
        </div>
        <button
          aria-expanded={open}
          disabled={!status || action.pending}
          onClick={() => {
            if (open) {
              reset();
              setVault(undefined);
              setNames([]);
              setOpen(false);
            } else listNotes();
          }}
        >
          {open ? "收起选材" : "从笔记整理"}
        </button>
      </div>
      {open && status && (
        <>
          {failure && <p role="alert">{failure}</p>}
          {/* 来源失效不能证明之前的批准未落盘，仍提示用户独立核对。 */}
          {modelNotice && <p role="status">{modelNotice}</p>}
          {vault === null && (
            <p>
              未连接主库。启动时用 -vault 指定主库目录，或在数据目录下准备 vault
              文件夹。
            </p>
          )}
          {vault && !read ? (
            <div>
              <p>
                主库 · <bdi>{vault.name}</bdi> · 目录 #{vault.id.slice(-8)}
              </p>
              <p>
                允许在本机读取这个目录的全部 Markdown
                和附件名称，含今后新增的文件。检查时在库外记录文件身份、位置、摘要和保护状态。许可持续到在「设置」撤销。
              </p>
              <button
                className="primary"
                disabled={action.pending}
                onClick={() => listNotes(true)}
              >
                允许读取主库并列出笔记
              </button>
            </div>
          ) : (
            <div className="row ime-note-source">
              {canList && (
                <label>
                  选择主库笔记
                  <select
                    value={choice?.source.note ?? ""}
                    disabled={action.pending}
                    onChange={(e) => select(e.currentTarget.value)}
                  >
                    <option value="">
                      {names.length ? "请选择一篇笔记" : "没有可选笔记"}
                    </option>
                    {names.map((n) => (
                      <option key={n.id} value={n.id}>
                        {n.path}
                      </option>
                    ))}
                  </select>
                </label>
              )}
              <button disabled={action.pending} onClick={() => listNotes()}>
                重新列出笔记
              </button>
            </div>
          )}
          {visible && (
            <>
              <fieldset disabled={action.pending}>
                <legend>选择用于词条的文字</legend>
                {visible.options.map((f, i) =>
                  "reason" in f ? (
                    <p key={i}>
                      <small>
                        {label[f.kind]}不可选 · {reasons[f.reason]}
                      </small>
                    </p>
                  ) : (
                    <label className="ime-choice" key={f.id}>
                      <input
                        type="checkbox"
                        aria-label={label[f.kind] + " " + f.text}
                        checked={checked.includes(f.id)}
                        onChange={(e) => {
                          setModelNotice("");
                          setChecked(
                            e.currentTarget.checked
                              ? [...checked, f.id]
                              : checked.filter((id) => id !== f.id),
                          );
                          if (visible.preview)
                            setChoice({
                              source: visible.source,
                              options: visible.options,
                            });
                        }}
                      />
                      <small>{label[f.kind]}</small>
                      <bdi>{f.text}</bdi>
                      {f.grant && <small>许可 #{f.grant.slice(-8)}</small>}
                    </label>
                  ),
                )}
                <p>每项用途可在「设置」单独撤销。取消勾选只改变本次选材。</p>
                <button
                  className="primary"
                  disabled={!selected.length}
                  onClick={preview}
                >
                  {selected.some((f) => !f.grant)
                    ? "允许所选用途并预览"
                    : "预览所选文字"}
                </button>
              </fieldset>
              {visible.preview && status && (
                <section aria-label="本次选材" className="ime-materials">
                  <h3>本次选材 · {visible.preview.items.length} 项</h3>
                  {visible.preview.items.map((f) => (
                    <p key={f.id}>
                      <small>{label[f.kind]}</small> <bdi>{f.text}</bdi>
                    </p>
                  ))}
                  <ModelPreview
                    key={
                      status.head.identity +
                      "-" +
                      status.head.revision +
                      "-" +
                      visible.preview.selection.fields
                        .map((f) => f.id)
                        .join("-")
                    }
                    token={token}
                    expire={expire}
                    status={status}
                    approval={action}
                    choice={visible.preview}
                    start={() => {
                      setFailure("");
                      setModelNotice("");
                    }}
                    decided={(notice) => {
                      setVerified(null);
                      setModelNotice(notice);
                      changed();
                    }}
                    reject={(err) => {
                      setVerified(null);
                      // 模型设置冲突不代表原件失效。先隐藏本批，按原读权复核，
                      // 只在笔记或许可确实有变时由选材检查丢弃本地改码。
                      setFailure(feedback(err));
                      refresh();
                    }}
                  />
                </section>
              )}
            </>
          )}
          {action.pending && <p role="status">正在核对笔记和许可…</p>}
          {busy && choice && (
            <p role="status">正在检查目录或备份，暂停展示，稍后自动核对。</p>
          )}
        </>
      )}
      {/* 暂时失联或授权后重查时只隐藏补码。改选或确认失权才卸载。 */}
      {choice?.preview && (
        <CandidatePane
          token={token}
          access={access}
          expire={expire}
          draft={draft}
          selection={choice.preview}
          visible={!!visible}
          list={list}
          recheck={() => {
            setVerified(null);
            access.refresh();
          }}
        />
      )}
    </section>
  );
}
