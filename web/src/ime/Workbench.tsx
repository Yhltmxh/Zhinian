/** 词表工作台。临时编辑、重开保存版和只读查看旧版互不覆盖。 */
import { useEffect, useRef, useState } from "react";
import { useAction } from "../action.ts";
import { feedback } from "../api.ts";
import { usePermissions } from "../usePermissions.ts";
import { useHistory } from "./useHistory.ts";
import { Comparison } from "./Comparison.tsx";
import { ExportPane } from "./ExportPane.tsx";
import { DictionarySessions } from "../chat/DictionarySessions.tsx";
import { ModelJobs } from "../models/ModelJobs.tsx";
import { NotePicker } from "./NotePicker.tsx";
import type { DraftActions } from "./review.ts";
import type { Entry } from "./rows.ts";
import { useSourceCheck } from "./useSourceCheck.ts";
import { Editor } from "./Editor.tsx";
import { Tables } from "./Tables.tsx";
import {
  abandonRebuild,
  readable,
  readVersion,
  type Opened,
} from "./versions.ts";

/** 只在配对期间挂载。外壳管理导航时的离页提示。 */
interface Props {
  /** 正式工作台提供连续对话入口。 */ live: boolean;
  /** 本次短会话，不落浏览器存储。 */ token: string;
  /** 失去配对时卸载全部私有视图。 */ expire: () => void;
  /** 告知外壳本页是否有尚未保存的内容。 */ onDirty: (dirty: boolean) => void;
}

/** 起始修订独立于正文。重建时不尝试打开已失权的最新版。 */
interface Editing {
  /** 确认另存时要核对的当前修订。 */ base: number;
  /** 只保留获准编辑的来源，新建或选空表时为空。 */ source: Opened | null;
  /** 重建另存需要独立确认。 */ rebuild: boolean;
}

/** 阅读失效时卸载对应草稿。查看旧版只隐藏编辑器，返回时保留手填改动。 */
export function Workbench({ token, expire, onDirty, live }: Props) {
  const permissions = usePermissions(token, expire);
  const { status, changed, watch } = permissions;
  const { list, error } = useHistory(token, status, expire);
  const action = useAction(expire);
  const [edit, setEdit] = useState<Editing | null>({
    base: 0,
    source: null,
    rebuild: false,
  });
  // 所有入口共用同一批编辑行，尚未保存的候选也只能在这里出现一次。
  const [rows, setRows] = useState<Entry[]>([]);
  const [exporting, setExporting] = useState(false);
  const [generation, setGeneration] = useState(0);
  const [editingBusy, setEditingBusy] = useState(false);
  // 更换编辑器也要认得本页已发出的重建申请，许可未被后台确认前不据此显示或读取。
  const intakes = useRef(new Set<string>());
  const [view, setView] = useState<Opened | null>(null);
  const [choice, setChoice] = useState(0);
  const [pair, setPair] = useState({ from: 0, to: 0, expanded: false });
  const [notice, setNotice] = useState("");
  const [dirty, setDirty] = useState(false);
  const [unsent, setUnsent] = useState(false);
  const markDirty = setDirty;
  useEffect(() => {
    if (!unsent) return;
    function closing(e: BeforeUnloadEvent) {
      e.preventDefault();
      e.returnValue = true;
    }
    window.addEventListener("beforeunload", closing);
    return () => window.removeEventListener("beforeunload", closing);
  }, [unsent]);
  useEffect(() => {
    onDirty(dirty || unsent);
  }, [onDirty, dirty, unsent]);
  const focusRow = useRef<((line: number) => void) | null>(null);
  const title = useRef<HTMLHeadingElement>(null);
  const result = useRef<HTMLElement>(null);
  const original = edit?.source ?? null;
  const base = edit?.base ?? 0;
  const selected =
    list?.versions.find((v) => v.version === choice) ?? list?.versions[0];
  const current = !!list && base === list.revision;
  const working = !!edit && (edit.rebuild || !!original || current || dirty);
  const visible =
    !!list &&
    !!status &&
    !view &&
    !exporting &&
    (!original || readable(status, original));
  const displayed = visible && working ? original : view;
  const tickets =
    visible && working
      ? rows.flatMap((r) =>
          r.origin && r.origin.reference.length > 32
            ? [r.origin.reference]
            : [],
        )
      : [];
  // 首次授权阅读前，清单尚未标明有无建议。重查后与回执不符时整版都不能显示。
  const listed = list?.versions.find((v) => v.version === displayed?.version);
  const inconsistent = !!(
    displayed &&
    list &&
    (!listed ||
      listed.read !== displayed.read ||
      !!listed.linked !== displayed.rows.some((r) => r.origin))
  );
  const sourceCheck = useSourceCheck(token, status, expire, {
    versions: displayed && listed?.linked && !inconsistent ? [displayed] : [],
    tickets,
  });
  const verified = !inconsistent && sourceCheck.verified;
  useEffect(() => {
    title.current?.focus();
  }, []);
  useEffect(() => {
    if (!status) return;
    if (original && !readable(status, original)) {
      setRows([]);
      setEdit(null);
      markDirty(false);
      setNotice("原版阅读许可已失效，已撤下相关草稿。重新授权后请重新打开。");
    }
    if (view && !readable(status, view)) {
      setView(null);
      setNotice("此版阅读许可已失效，旧内容已撤下。");
    }
  }, [status, original, view, markDirty]);
  function matches(row: Entry, id: string, item: number) {
    const ref = row.origin;
    return (
      !!ref && ref.reference.length > 32 && ref.id === id && ref.item === item
    );
  }
  function withdraw(remove: (row: Entry) => boolean) {
    setRows((current) => {
      const next = current.filter((row) => !remove(row));
      // 仅撤回刚加入的建议时，恢复原数组以免误报尚有编辑。
      return original &&
        original.rows.length === next.length &&
        next.every((r, i) => r === original.rows[i])
        ? original.rows
        : next;
    });
  }
  const draft: DraftActions | null =
    working && !edit?.rebuild
      ? {
          locked:
            !visible || !verified || !current || editingBusy || action.pending,
          full: rows.length >= 1000,
          has: (id, item) => rows.some((row) => matches(row, id, item)),
          add(row) {
            const ref = row.origin;
            if (!ref) return;
            setRows((current) =>
              current.length >= 1000 ||
              current.some((r) => matches(r, ref.id, ref.item))
                ? current
                : [...current, row],
            );
          },
          locate(id, item) {
            const index = rows.findIndex((r) => matches(r, id, item));
            if (index >= 0) focusRow.current?.(index + 1);
          },
          withdraw(id, item) {
            withdraw((r) => matches(r, id, item));
          },
        }
      : null;
  const viewing = verified && list && view?.read;
  useEffect(() => {
    if (viewing) result.current?.focus();
  }, [viewing]);
  const abandonNote = edit?.rebuild
    ? "将撤回本页仍有效的重建接收许可。撤权可能中止未完成的备份。"
    : "";
  function confirmRebuild(label: string) {
    return window.confirm(
      "从" +
        label +
        "重建将另起草稿。后续修订不会带入，历史版本仍保留。" +
        (dirty ? "本页未保存的编辑将丢失。" : "") +
        abandonNote +
        "确定重建吗？",
    );
  }
  function start(source: Opened | null, base: number, rebuild: boolean) {
    markDirty(rebuild);
    // 即使重开同一版，也不能复用上次编辑状态。
    setGeneration((n) => n + 1);
    setRows(source?.rows ?? []);
    setEdit({ source, base, rebuild });
    setView(null);
    setNotice("");
  }
  function empty() {
    if (!list || !status || !confirmRebuild("空表")) return;
    if (!edit?.rebuild) {
      start(null, list.revision, true);
      return;
    }
    releaseDraft(() => start(null, list.revision, true));
  }
  function abandon() {
    if (
      !status ||
      editingBusy ||
      !window.confirm("取消将丢弃本页重建草稿。" + abandonNote + "确定取消吗？")
    )
      return;
    releaseDraft(() => {
      setRows([]);
      setEdit(null);
      markDirty(false);
      setNotice("已取消重建，本页草稿已丢弃。若已提交保存，请核对版本清单。");
      title.current?.focus();
    });
  }
  function releaseDraft(done: () => void) {
    if (!status) return;
    action.submit(
      (signal) => abandonRebuild(token, status, intakes.current, signal),
      () => {
        intakes.current.clear();
        done();
        changed();
      },
      (err) => {
        setNotice(feedback(err) + " 请核对接收许可后再取消。");
        changed();
      },
    );
  }
  function open(rebuild = false) {
    if (!selected || !status || !list) return;
    if (rebuild && !confirmRebuild("第 " + selected.version + " 版")) return;
    if (
      selected.version === list.revision &&
      dirty &&
      !window.confirm(
        "打开当前保存版将丢失本页未保存的编辑。" + abandonNote + "仍要打开吗？",
      )
    )
      return;
    const replacing =
      edit?.rebuild && (rebuild || selected.version === list.revision);
    const valid = watch();
    setNotice("");
    action.submit(
      (signal) =>
        readVersion(
          token,
          status,
          selected,
          list.revision,
          valid,
          signal,
          replacing ? intakes.current : undefined,
        ),
      (v) => {
        if (replacing) intakes.current.clear();
        if (rebuild || v.version === v.revision) start(v, v.revision, rebuild);
        else setView(v);
        if (!selected.read || replacing) changed();
      },
      (err) => {
        setNotice(feedback(err));
        changed();
      },
    );
  }
  function saved(version: number) {
    intakes.current.clear();
    setRows([]);
    setEdit(null);
    setView(null);
    setChoice(version);
    markDirty(false);
    setNotice("已保存第 " + version + " 版。可在下方单独授权读取。");
    changed();
    title.current?.focus();
  }
  return (
    <section
      className="ime"
      onKeyDownCapture={(e) => {
        if (
          e.repeat &&
          e.key === "Enter" &&
          e.target instanceof HTMLButtonElement
        )
          e.preventDefault();
      }}
      onClickCapture={(e) => {
        // 本机回执可能先于第二击返回，pending 无法单独挡住同一次双击。
        if (
          e.detail > 1 &&
          e.target instanceof Element &&
          e.target.closest("button")
        ) {
          e.preventDefault();
          e.stopPropagation();
        }
      }}
    >
      <header className="section-title">
        <div className="row spread">
          <h1 tabIndex={-1} ref={title}>
            输入法词表
          </h1>
          {dirty && <span className="tag">未保存 · 仅本页</span>}
          {live && status && (
            <button
              disabled={action.pending || editingBusy || dirty || unsent}
              title="打开对话，直接输入要查询或修改的词条"
              onClick={() => {
                history.pushState(
                  { conversation: true, fromWordList: true },
                  "",
                  "#chat",
                );
                window.dispatchEvent(new HashChangeEvent("hashchange"));
              }}
            >
              在对话里维护
            </button>
          )}
        </div>
        <p>
          管理个人词和快捷短语，核对雾凇全拼。知年不读取输入记录和输入法目录。
        </p>
      </header>
      {notice && (
        <p role="status" className="ime-notice">
          {notice}
        </p>
      )}
      {(permissions.error || error) && (
        <p role="alert">{permissions.error || error}</p>
      )}
      <DictionarySessions
        token={token}
        expire={expire}
        onDirty={setUnsent}
        hidden={exporting}
        publish={
          action.pending || editingBusy
            ? null
            : (version) => {
                setChoice(version);
                setView(null);
                setExporting(true);
              }
        }
      />
      {!exporting && !view && (
        <NotePicker
          draft={draft}
          token={token}
          access={permissions}
          list={list}
          expire={expire}
        />
      )}
      {!exporting && !view && (
        <ModelJobs
          token={token}
          expire={expire}
          editor={{ draft, access: permissions, list }}
        />
      )}
      {exporting && (
        <ExportPane
          token={token}
          expire={expire}
          list={list}
          permissions={permissions}
          choice={choice}
          select={setChoice}
          close={() => {
            setExporting(false);
            title.current?.focus();
          }}
        />
      )}
      {!exporting && list && selected && (
        <section className="panel ime-versions">
          <div className="row spread">
            <h2>当前版本 · 第 {list.revision} 版</h2>
          </div>
          <div className="row">
            <label>
              历史版本
              <select
                aria-label="历史版本"
                value={selected.version}
                disabled={action.pending || editingBusy}
                onChange={(e) => {
                  setChoice(Number(e.currentTarget.value));
                  setPair({ from: 0, to: 0, expanded: false });
                }}
              >
                {list.versions.map((v) => (
                  <option key={v.version} value={v.version}>
                    第 {v.version} 版 · {v.rebuilt ? "重建 · " : ""}
                    {new Date(v.saved).toLocaleString("zh-CN", {
                      hour12: false,
                    })}
                  </option>
                ))}
              </select>
            </label>
            <button
              disabled={action.pending || editingBusy}
              onClick={() => open()}
            >
              {selected.read ? "打开" : "允许读取并打开"}第 {selected.version}{" "}
              版
            </button>
            <button
              disabled={action.pending || editingBusy}
              onClick={() => {
                setChoice(selected.version);
                setPair({ from: 0, to: 0, expanded: false });
                setNotice("");
                setView(null);
                setExporting(true);
              }}
            >
              {selected.version < list.revision ? "回退导出" : "导出"}第{" "}
              {selected.version} 版
            </button>
            {view && (
              <button
                className="quiet"
                onClick={() => setView(null)}
                disabled={action.pending || editingBusy}
              >
                {working ? "返回编辑" : "收起旧版"}
              </button>
            )}
          </div>
          <small>每次只打开所选版本，含排除行。读权可在「设置」撤销。</small>
          {list.revision > 1 && (
            <Comparison
              key={
                list.head.identity +
                "-" +
                list.head.revision +
                "-" +
                selected.version
              }
              list={list}
              target={selected}
              choice={pair.to === selected.version ? pair.from : 0}
              expanded={pair.to === selected.version && pair.expanded}
              select={(from, expanded) =>
                setPair({ from, to: selected.version, expanded })
              }
              token={token}
              expire={expire}
              permissions={permissions}
              busy={action.pending || editingBusy}
            />
          )}
          <details className="ime-rebuild">
            <summary>重建词表</summary>
            <p>
              另起草稿，只保留所选旧版和其中的排除状态，也可以从空表开始。不会读取其他版本。重新保存后，导出须另选独立空目录。
            </p>
            <div className="row">
              {selected.version < list.revision ? (
                <button
                  disabled={action.pending || editingBusy}
                  onClick={() => open(true)}
                >
                  {selected.read ? "" : "允许读取并"}从第 {selected.version}{" "}
                  版重建
                </button>
              ) : (
                list.revision > 1 && (
                  <small>在历史版本中选旧版即可从该版重建。</small>
                )
              )}
              <button
                className="quiet"
                onClick={empty}
                disabled={action.pending || editingBusy}
              >
                从空表重建
              </button>
            </div>
          </details>
        </section>
      )}
      {(sourceCheck.denied || inconsistent) && (
        <section className="panel ime-unavailable">
          <p role="alert">
            无法核实笔记来源或审阅决定，已经隐藏整版和有关草稿。请核对许可，或从可读旧版、空表重建。
          </p>
          <div className="row">
            {inconsistent ? (
              <p>版本与出处信息不一致，请重新打开该版。</p>
            ) : (
              <button onClick={sourceCheck.retry}>重新核实来源</button>
            )}
            {tickets.length > 0 && (
              <button
                disabled={action.pending || editingBusy}
                onClick={() =>
                  withdraw(
                    (row) => !!row.origin && row.origin.reference.length > 32,
                  )
                }
              >
                撤回待保存的建议
              </button>
            )}
          </div>
          {tickets.length > 0 && (
            <small>撤回将同时移除这些新建议的修改和副本，保留其他编辑。</small>
          )}
        </section>
      )}
      {view && list && status && verified && readable(status, view) && (
        <section ref={result} tabIndex={-1} className="panel ime-output">
          <p className="ime-origin">
            正在查看第 {view.version} 版 · 不改变当前编辑
          </p>
          <Tables value={view} rows={view.rows} />
        </section>
      )}
      {edit && (
        <Editor
          key={generation}
          rows={rows}
          setRows={setRows}
          opening={action.pending}
          onBusy={setEditingBusy}
          original={original}
          base={edit.base}
          rebuild={edit.rebuild}
          remember={(id) => intakes.current.add(id)}
          onAbandon={abandon}
          permissions={permissions}
          currentVersion={current}
          visible={visible && working && verified}
          token={token}
          expire={expire}
          onDirty={markDirty}
          focusRow={focusRow}
          report={setNotice}
          onSaved={saved}
        />
      )}
    </section>
  );
}
