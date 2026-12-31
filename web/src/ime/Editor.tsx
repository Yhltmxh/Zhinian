/** 本页按全表编辑与预览，搜索和选择不改变行号。 */
import { useCallback, useEffect, useRef, useState } from "react";
import { useAction } from "../action.ts";
import { requestKey, feedback } from "../api.ts";
import type { usePermissions } from "../usePermissions.ts";
import { saveVersion, type Opened } from "./versions.ts";
import { Tables } from "./Tables.tsx";
import { explain, previewBatch, type Entry, type Problem } from "./preview.ts";

/** 同一编辑起点在组件的整个生命周期内不变。 */
interface Props {
  /** 切换版本时暂缓录入，避免迟到响应覆盖新编辑。 */ opening: boolean;
  /** 正在预览或保存时禁用历史选择。 */ onBusy: (busy: boolean) => void;
  /** 当前权限和跨页失效检查。 */ permissions: ReturnType<
    typeof usePermissions
  >;
  /** 编辑开始时的当前版，与读取的来源分开核对。 */ base: number;
  /** 明确选择从可读旧版或空表另存。 */ rebuild: boolean;
  /** 发出决定前由上层记住本页接收号。 */ remember: (id: string) => void;
  /** 明确放弃本页的重建和临时预览。 */ onAbandon: () => void;
  /** 已获准的原版，首次手填或明确选空表时为空。 */ original: Opened | null;
  /** 只在未被新版超越时允许继续保存。 */ currentVersion: boolean;
  /** 查看旧版或临时失联时保留内存，移除正文节点。 */ visible: boolean;
  /** 保存回执到达后清空本次编辑。 */ onSaved: (version: number) => void;
  /** 本次短会话，不落浏览器存储。 */ token: string;
  /** 失去配对时卸载全部私有视图。 */ expire: () => void;
  /** 告知外壳本页是否有尚未保存的内容。 */ onDirty: (dirty: boolean) => void;
}

const blank = { text: "", code: "" };
const pane = { draft: blank, search: "", filter: "全部" };
const labels = {
  word: {
    text: "词语",
    code: "拼音",
    item: "词条",
    sample: "知年",
    example: "zhi nian",
    rule: "每词 1 至 32 个汉字。小写无调拼音，以空格分隔。",
  },
  phrase: {
    text: "短语",
    code: "短码",
    item: "短语",
    sample: "知年测试短语",
    example: "zncs",
    rule: "每句 1 至 256 个字符，限单行。短码用 2 至 16 个小写英文字母。",
  },
};
const filterNames = ["全部", "已选用", "已排除", "有错误"];

/** 手填草稿只在组件中持有。失联或改权撤下预览，允许继续修改自己的输入。 */
export function Editor({
  token,
  expire,
  onDirty,
  permissions,
  original,
  base,
  rebuild,
  remember,
  onAbandon,
  currentVersion,
  opening,
  onBusy,
  visible,
  onSaved,
}: Props) {
  const { status, changed, watch } = permissions;
  const action = useAction(expire);
  const [keep, setKeep] = useState(false);
  const [saving, setSaving] = useState(false);
  useEffect(() => {
    onBusy(action.pending);
    return () => onBusy(false);
  }, [action.pending, onBusy]);
  const [rows, setRows] = useState<Entry[]>(original?.rows ?? []);
  const [kind, setKind] = useState<Entry["kind"]>("word");
  const [panes, setPanes] = useState({ word: pane, phrase: pane });
  const { draft, filter, search } = panes[kind];
  const copy = labels[kind];
  function changePane(next: Partial<typeof pane>) {
    setPanes((current) => ({
      ...current,
      [kind]: { ...current[kind], ...next },
    }));
  }
  const [notice, setNotice] = useState("");
  const [result, setResult] = useState<Awaited<
    ReturnType<typeof previewBatch>
  > | null>(null);
  const typing = !!(draft.text || draft.code);
  const hasInput = Object.values(panes).some(
    ({ draft }) => draft.text || draft.code,
  );
  const dirty =
    rebuild ||
    hasInput ||
    (original ? rows !== original.rows : rows.length > 0);
  const preview =
    result &&
    status?.head.identity === result.head.identity &&
    status.head.revision === result.head.revision &&
    status.grants.some((g) => g.id === result.view.grant)
      ? result.view
      : null;
  const first = useRef<HTMLTextAreaElement>(null);
  const output = useRef<HTMLElement>(null);
  useEffect(() => {
    onDirty(dirty);
    // 工作台切页由外壳处理，关页、刷新只用浏览器自己的离开提示。
    if (!dirty) return;
    function leave(e: BeforeUnloadEvent) {
      e.preventDefault();
      e.returnValue = true;
    }
    window.addEventListener("beforeunload", leave);
    return () => window.removeEventListener("beforeunload", leave);
  }, [onDirty, dirty]);
  useEffect(() => {
    if (!result) return;
    // 许可可能在两次轮询之间到期。手填框独立保留，过时结果不能重新显示。
    const timer = window.setTimeout(
      () => {
        setResult(null);
        setNotice("临时预览已到期，草稿仍在。请重新预览。");
      },
      Math.max(0, Date.parse(result.view.expires) - Date.now()),
    );
    return () => window.clearTimeout(timer);
  }, [result]);
  const focusProblem = useCallback(
    (issue: Pick<Problem, "line" | "field">) => {
      const type = rows[issue.line - 1]?.kind;
      if (!type) return;
      setKind(type);
      setPanes((current) => ({
        ...current,
        [type]: { ...current[type], search: "", filter: "全部" },
      }));
      const id =
        "ime-" +
        issue.line +
        "-" +
        (issue.field === "row" ? "text" : issue.field);
      requestAnimationFrame(() => document.getElementById(id)?.focus());
    },
    [rows],
  );
  useEffect(() => {
    if (!visible || !preview) return;
    const handle = requestAnimationFrame(() => {
      const problem = preview.errors[0];
      if (problem) focusProblem(problem);
      else output.current?.focus();
    });
    return () => cancelAnimationFrame(handle);
  }, [focusProblem, preview, visible]);

  const issues = new Map(preview?.errors.map((e) => [e.line, e]));
  const active = rows.filter((r) => r.kind === kind);
  const matching = rows
    .map((entry, i) => ({ entry, line: i + 1 }))
    .filter(({ entry, line }) => {
      if (
        entry.kind !== kind ||
        (filter === "已选用" && !entry.selected) ||
        (filter === "已排除" && entry.selected) ||
        (filter === "有错误" && !issues.has(line))
      )
        return false;
      return (entry.text + " " + entry.code)
        .toLowerCase()
        .includes(search.toLowerCase());
    });
  function resetPreview() {
    action.stopWaiting();
    setKeep(false);
    setResult(null);
    setNotice("");
  }
  function edit(next: Entry[]) {
    resetPreview();
    setRows(next);
    if (filter === "有错误") changePane({ filter: "全部" });
  }
  function add() {
    if (!typing || rows.length >= 1000) return;
    edit([...rows, { ...draft, id: requestKey(), kind, selected: true }]);
    changePane(pane);
    first.current?.focus();
  }
  function selectAll(selected: boolean) {
    const indices = new Set(matching.map((m) => m.line));
    edit(rows.map((r, i) => (indices.has(i + 1) ? { ...r, selected } : r)));
  }
  function inspect() {
    if (!status || hasInput || !currentVersion) return;
    setKeep(false);
    setNotice("");
    setResult(null);
    const current = watch();
    action.submit(
      (signal) =>
        previewBatch(
          token,
          status,
          rows,
          current,
          signal,
          original
            ? {
                base,
                read: original.read,
                ...(rebuild ? { rebuildFrom: original.version } : {}),
              }
            : rebuild
              ? { base, rebuildEmpty: true }
              : { base },
          rebuild ? remember : undefined,
        ),
      (value) => {
        setResult(value);
        changed();
      },
      (err) => {
        setNotice(feedback(err));
        changed();
      },
    );
  }
  const count = active.filter((r) => r.selected).length;

  const needsKeep = preview?.notices.some(
    (n) => n.reason === "shortcut" || n.reason === "cross",
  );
  function save() {
    if (
      !status ||
      !preview ||
      !currentVersion ||
      action.pending ||
      !watch()(status, preview.grant)
    )
      return;
    setSaving(true);
    action.submit(
      (signal) => saveVersion(token, status, preview, keep, rebuild, signal),
      (version) => {
        setSaving(false);
        onSaved(version);
      },
      (err) => {
        setSaving(false);
        setResult(null);
        setNotice(feedback(err) + " 请先核对版本清单，未自动重试。");
        changed();
      },
    );
  }

  if (!visible) return null;
  return (
    <>
      <fieldset
        className="panel ime-editor"
        data-kind={kind}
        disabled={saving || opening}
      >
        {rebuild ? (
          <div className="row spread">
            <p className="ime-origin">
              正在从{original ? "第 " + original.version + " 版" : "空表"}重建 ·
              后续修订不会带入
            </p>
            <button
              className="quiet"
              onClick={onAbandon}
              disabled={action.pending}
            >
              取消重建
            </button>
          </div>
        ) : (
          original && (
            <p className="ime-origin">
              正在编辑第 {original.version} 版 · 保存会另建版本
            </p>
          )
        )}
        {!currentVersion && status && (
          <p role="alert">
            当前修订已变化或暂时无法核实。请核对新版，本页草稿不能覆盖它。
          </p>
        )}
        <div className="row spread">
          <div className="ime-switch" role="group" aria-label="编辑哪一表">
            <button
              type="button"
              aria-pressed={kind === "word"}
              onClick={() => setKind("word")}
            >
              个人词库
            </button>
            <button
              type="button"
              aria-pressed={kind === "phrase"}
              onClick={() => setKind("phrase")}
            >
              快捷短语
            </button>
          </div>
          <small>
            本表选用 {count} · 排除 {active.length - count}
          </small>
        </div>
        <form
          className="ime-add"
          onSubmit={(e) => {
            e.preventDefault();
            add();
          }}
          onKeyDown={(e) => {
            // 中文合成时回车用于选词，不能同时触发添加。
            if (
              e.key === "Enter" &&
              !e.nativeEvent.isComposing &&
              !e.shiftKey &&
              e.target instanceof HTMLTextAreaElement
            ) {
              e.preventDefault();
              if (!e.repeat) add();
            }
          }}
        >
          <div>
            <label htmlFor="ime-text">{copy.text}</label>
            <textarea
              id="ime-text"
              ref={first}
              rows={1}
              placeholder={copy.sample}
              autoComplete="off"
              spellCheck={false}
              value={draft.text}
              onChange={(e) => {
                resetPreview();
                changePane({ draft: { ...draft, text: e.target.value } });
              }}
            />
          </div>
          <div>
            <label htmlFor="ime-code">{copy.code}</label>
            <textarea
              id="ime-code"
              rows={1}
              placeholder={copy.example}
              autoCapitalize="off"
              autoComplete="off"
              spellCheck={false}
              value={draft.code}
              onChange={(e) => {
                resetPreview();
                changePane({ draft: { ...draft, code: e.target.value } });
              }}
            />
          </div>
          <button className="primary" disabled={!typing || rows.length >= 1000}>
            添加{copy.item}
          </button>
        </form>
        <small>{copy.rule}按 Enter 添加。</small>
        {rows.length >= 1000 && (
          <p role="alert">本批已满 1000 行，含排除项。请移除不用的行再添加。</p>
        )}
        {active.length > 0 ? (
          <>
            <div className="ime-tools row">
              <input
                type="search"
                aria-label={"搜索" + copy.item}
                placeholder={"搜索" + copy.text + "或" + copy.code}
                value={search}
                onChange={(e) => changePane({ search: e.target.value })}
              />
              <select
                aria-label={"筛选" + copy.item}
                value={filter}
                onChange={(e) => changePane({ filter: e.target.value })}
              >
                {filterNames.map((name) => (
                  <option key={name}>{name}</option>
                ))}
              </select>
              <button
                disabled={!matching.some((m) => !m.entry.selected)}
                onClick={() => selectAll(true)}
              >
                选用筛选结果
              </button>
              <button
                disabled={!matching.some((m) => m.entry.selected)}
                onClick={() => selectAll(false)}
              >
                排除筛选结果
              </button>
            </div>
            {matching.length === 0 && <p>没有匹配的词条，请调整筛选条件。</p>}
            <div className="ime-lines">
              {matching.map(({ entry, line }) => {
                const label = "第 " + line + " 行";
                const issue = issues.get(line);
                const prefix = "ime-" + line + "-";
                function update(values: Partial<Entry>) {
                  edit(
                    rows.map((r) => (r === entry ? { ...r, ...values } : r)),
                  );
                }
                return (
                  <div key={entry.id} className="ime-line">
                    <label>
                      <input
                        type="checkbox"
                        aria-label={"选用" + label}
                        checked={entry.selected}
                        onChange={(e) => update({ selected: e.target.checked })}
                      />
                      {line}
                    </label>
                    <textarea
                      rows={1}
                      aria-label={label + copy.text}
                      id={prefix + "text"}
                      autoComplete="off"
                      spellCheck={false}
                      value={entry.text}
                      onChange={(e) => update({ text: e.target.value })}
                      aria-invalid={issue?.field === "text"}
                      aria-describedby={issue ? prefix + "issue" : undefined}
                    />
                    <textarea
                      rows={1}
                      aria-label={label + copy.code}
                      id={prefix + "code"}
                      autoComplete="off"
                      autoCapitalize="off"
                      spellCheck={false}
                      value={entry.code}
                      onChange={(e) => update({ code: e.target.value })}
                      aria-invalid={issue?.field === "code"}
                      aria-describedby={issue ? prefix + "issue" : undefined}
                    />
                    <button
                      className="quiet"
                      aria-label={"移除" + label}
                      onClick={() => edit(rows.filter((r) => r !== entry))}
                    >
                      移除
                    </button>
                    {issue && (
                      <p role="alert" id={prefix + "issue"}>
                        {label} · {explain(issue)}
                      </p>
                    )}
                  </div>
                );
              })}
            </div>
          </>
        ) : (
          <p className="ime-empty">
            还没有{copy.item}。添加后可直接编辑，取消勾选即可排除。
          </p>
        )}
        <div className="stats">
          <button
            className="primary"
            disabled={
              !status ||
              !currentVersion ||
              (!rows.length && !original && !rebuild) ||
              hasInput ||
              action.pending
            }
            onClick={inspect}
          >
            {action.pending ? "正在核对…" : "允许临时接收并预览"}
          </button>
          <p>
            {hasInput
              ? "请先添加两表中正在填写的内容，或清空对应的输入框。"
              : "本次将两表全部行交给本机后台校验，含排除项。预览不会保存词条。"}
          </p>
        </div>
        {notice && <p role="alert">{notice}</p>}
        {preview?.errors[0] && (
          <button
            className="quiet"
            onClick={() => {
              if (preview.errors[0]) focusProblem(preview.errors[0]);
            }}
          >
            定位首个错误（共 {preview.errors.length} 行）
          </button>
        )}
      </fieldset>
      {preview && !preview.errors.length && currentVersion && (
        <section className="panel ime-output" ref={output} tabIndex={-1}>
          <Tables
            value={preview}
            rows={rows}
            locate={(line) => focusProblem({ line, field: "code" })}
          />
          <div className="ime-save">
            {needsKeep && (
              <label className="ime-choice">
                <input
                  type="checkbox"
                  checked={keep}
                  onChange={(e) => setKeep(e.currentTarget.checked)}
                  disabled={action.pending}
                />
                保留已核对的短码冲突
              </label>
            )}
            <div className="stats">
              <button
                className="primary"
                disabled={action.pending || opening || (!!needsKeep && !keep)}
                onClick={save}
              >
                {saving
                  ? "正在保存…"
                  : (rebuild ? "允许重建并保存为第 " : "允许保存为第 ") +
                    preview.version +
                    " 版"}
              </button>
              <p>
                两表连同排除行保存在本机。重开时另行授权读取。不会导出或部署。
                {rebuild && "重建版需要新的独立空目录。"}
              </p>
            </div>
          </div>
        </section>
      )}
    </>
  );
}
