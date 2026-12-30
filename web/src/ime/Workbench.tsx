/** 本页按全表编辑与预览，搜索和选择不改变行号。 */
import { useCallback, useEffect, useRef, useState } from "react";
import { useAction } from "../action.ts";
import { requestKey, feedback } from "../api.ts";
import { usePermissions } from "../usePermissions.ts";
import { explain, previewBatch, type Entry, type Problem } from "./preview.ts";

/** 只在配对期间挂载。外壳管理导航时的离页提示。 */
interface Props {
  /** 本次短会话，不落浏览器存储。 */ token: string;
  /** 失去配对时卸载全部私有视图。 */ expire: () => void;
  /** 告知外壳本页是否有尚未保存的内容。 */ onDirty: (dirty: boolean) => void;
}

const blank = { text: "", code: "" };
const filterNames = ["全部", "已选用", "已排除", "有错误"];

/** 手填草稿只在组件中持有。失联或改权撤下预览，允许继续修改自己的输入。 */
export function Workbench({ token, expire, onDirty }: Props) {
  const { status, error, changed, watch } = usePermissions(token, expire);
  const action = useAction(expire);
  const [rows, setRows] = useState<Entry[]>([]);
  const [draft, setDraft] = useState(blank);
  const [search, setSearch] = useState("");
  const [filter, setFilter] = useState("全部");
  const [notice, setNotice] = useState("");
  const [result, setResult] = useState<Awaited<
    ReturnType<typeof previewBatch>
  > | null>(null);
  const hasInput = !!(draft.text || draft.code);
  const dirty = hasInput || rows.length > 0;
  const preview =
    result &&
    status?.head.identity === result.head.identity &&
    status.head.revision === result.head.revision &&
    status.grants.some((g) => g.id === result.view.grant)
      ? result.view
      : null;
  const title = useRef<HTMLHeadingElement>(null);
  const first = useRef<HTMLTextAreaElement>(null);
  const output = useRef<HTMLElement>(null);
  useEffect(() => {
    title.current?.focus();
  }, []);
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
  const focusProblem = useCallback((issue: Problem) => {
    setSearch("");
    setFilter("全部");
    const id =
      "ime-" +
      issue.line +
      "-" +
      (issue.field === "row" ? "text" : issue.field);
    requestAnimationFrame(() => document.getElementById(id)?.focus());
  }, []);
  useEffect(() => {
    if (!preview) return;
    const handle = requestAnimationFrame(() => {
      const problem = preview.errors[0];
      if (problem) focusProblem(problem);
      else output.current?.focus();
    });
    return () => cancelAnimationFrame(handle);
  }, [focusProblem, preview]);

  const issues = new Map(preview?.errors.map((e) => [e.line, e]));
  const matching = rows
    .map((entry, i) => ({ entry, line: i + 1 }))
    .filter(({ entry, line }) => {
      if (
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
    setResult(null);
    setNotice("");
  }
  function edit(next: Entry[]) {
    resetPreview();
    setRows(next);
    if (filter === "有错误") setFilter("全部");
  }
  function add() {
    if (!hasInput || rows.length >= 1000) return;
    edit([
      ...rows,
      { ...draft, id: requestKey(), kind: "word", selected: true },
    ]);
    setDraft(blank);
    setSearch("");
    setFilter("全部");
    first.current?.focus();
  }
  function selectAll(selected: boolean) {
    const indices = new Set(matching.map((m) => m.line));
    edit(rows.map((r, i) => (indices.has(i + 1) ? { ...r, selected } : r)));
  }
  function inspect() {
    if (!status || hasInput) return;
    setNotice("");
    setResult(null);
    const current = watch();
    action.submit(
      (signal) => previewBatch(token, status, rows, current, signal),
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
  const count = rows.filter((r) => r.selected).length;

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
        if (e.detail > 1 && e.target instanceof HTMLButtonElement) {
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
        </div>
        <p>手填个人词，核对雾凇全拼。知年不读取输入记录和输入法目录。</p>
      </header>
      <section className="panel ime-editor">
        <div className="row spread">
          <h2>个人词库</h2>
          <small>
            选用 {count} · 排除 {rows.length - count}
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
            <label htmlFor="ime-text">词语</label>
            <textarea
              id="ime-text"
              ref={first}
              rows={1}
              placeholder="知年"
              autoComplete="off"
              spellCheck={false}
              value={draft.text}
              onChange={(e) => {
                resetPreview();
                setDraft({ ...draft, text: e.target.value });
              }}
            />
          </div>
          <div>
            <label htmlFor="ime-code">拼音</label>
            <textarea
              id="ime-code"
              rows={1}
              placeholder="zhi nian"
              autoCapitalize="off"
              autoComplete="off"
              spellCheck={false}
              value={draft.code}
              onChange={(e) => {
                resetPreview();
                setDraft({ ...draft, code: e.target.value });
              }}
            />
          </div>
          <button
            className="primary"
            disabled={!hasInput || rows.length >= 1000}
          >
            添加词条
          </button>
        </form>
        <small>
          每词 1 至 32 个汉字。小写无调拼音，以空格分隔。按 Enter 添加。
        </small>
        {rows.length >= 1000 && (
          <p role="alert">本批已满 1000 行，含排除项。请移除不用的行再添加。</p>
        )}
        {rows.length > 0 ? (
          <>
            <div className="ime-tools row">
              <input
                type="search"
                aria-label="搜索词条"
                placeholder="搜索词语或拼音"
                value={search}
                onChange={(e) => setSearch(e.target.value)}
              />
              <select
                aria-label="筛选词条"
                value={filter}
                onChange={(e) => setFilter(e.target.value)}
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
                      aria-label={label + "词语"}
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
                      aria-label={label + "拼音"}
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
            还没有词条。添加后可以直接改字、改音，取消勾选即可排除。
          </p>
        )}
        <div className="stats">
          <button
            className="primary"
            disabled={!status || !rows.length || hasInput || action.pending}
            onClick={inspect}
          >
            {action.pending ? "正在核对…" : "允许临时接收并预览"}
          </button>
          <p>
            {hasInput
              ? "请先添加正在填写的词条，或清空输入框。"
              : "本次将全部行交给本机后台校验，含排除项。词条不会保存到磁盘。"}
          </p>
        </div>
        {(notice || error) && <p role="alert">{notice || error}</p>}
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
      </section>
      {preview && !preview.errors.length && (
        <section className="panel ime-output" ref={output} tabIndex={-1}>
          <h2>词库预览 · {preview.words} 条</h2>
          <p>zhinian.dict.yaml · 请自行核对多音字的实际读音。</p>
          <pre>{preview.dictionary}</pre>
        </section>
      )}
    </section>
  );
}
