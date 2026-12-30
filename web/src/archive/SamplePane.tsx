/** 本地选样工作区。整个组件按权限修订挂载，迟到的旧清单不能更新当前选择。 */
import { useEffect, useRef, useState } from "react";
import { feedback, request, SessionExpired } from "../api.ts";
import { useAction } from "../action.ts";
import { useDecision } from "../LocalDecisions.tsx";
import { receipt, sourceLabel, type Head } from "../permissions.ts";
import { ActiveRules, SampleDecisions } from "./SampleDecisions.tsx";
import { SampleControls } from "./SampleControls.tsx";
import {
  initialQuery,
  sampleView,
  editTarget,
  withLevel,
  excludeConversation,
  stateNames,
  type Edit,
  type SampleQuery,
  type SampleView,
} from "./samples.ts";

/** 归档页拥有配对状态和跨页更新，旧权限变化后清空临时范围。 */
interface Props {
  /** 本次配对凭据。 */
  token: string;
  /** 当前策略身份及修订。 */
  head: Head;
  /** 失效后返回配对。 */
  expire: () => void;
  /** 分类或限制决定后重查本地权限。 */
  changed: (text: string) => void;
  /** 切回对应的原始版本。 */
  original: (id: string) => void;
}

/** 临时选择只在本页使用，持久决定单独确认。 */
export function SamplePane({ token, head, expire, changed, original }: Props) {
  const [query, setQuery] = useState(() => initialQuery(head));
  const [reply, setReply] = useState<{
    query: SampleQuery;
    view: SampleView;
  }>();
  const [error, setError] = useState("");
  // 查询失败时只留重查条件，丢弃旧展示。即使原操作是推荐，也要按上次确切版本复核。
  const [previous, setPrevious] = useState<SampleQuery>();
  const [state, setState] = useState("");
  const [level, setLevel] = useState("");
  const [id, setID] = useState("");
  const lookup = useDecision();
  const action = useAction(expire);
  const restore = useRef<HTMLElement | null>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const active = useRef<AbortController | null>(null);
  const pending = query !== reply?.query && !error;
  const busy = pending || action.pending;

  useEffect(() => {
    const controller = new AbortController();
    active.current = controller;
    const signal = controller.signal;
    void request("/api/archive/samples", token, query, signal)
      .then((value) => sampleView(value, query))
      .then((view) => {
        if (signal.aborted) return;
        setPrevious({
          ...query,
          mode: "manual",
          selected: view.items.map(({ id, level }) => ({ id, level })),
          check: view.digest,
        });
        setReply({ query, view });
      })
      .catch((err: unknown) => {
        if (signal.aborted) return;
        if (err instanceof SessionExpired) {
          expire();
          return;
        }
        setReply(undefined);
        setError(feedback(err));
      });
    return () => {
      controller.abort();
      active.current = null;
    };
  }, [query, token, expire]);

  useEffect(() => {
    if (!reply || busy || !restore.current) return;
    const node = restore.current;
    restore.current = null;
    if (document.activeElement === document.body) {
      if (node.isConnected && !node.matches(":disabled"))
        node.focus({ preventScroll: true });
      else heading.current?.focus();
    }
  }, [reply, busy]);

  function load(next: SampleQuery) {
    // 默认行也可能已有归类草稿。排序改变时按原版本继续展示，避免详情跟着首行切换。
    if (current) setID(current.id);
    restore.current =
      document.activeElement instanceof HTMLElement
        ? document.activeElement
        : null;
    setError("");
    setQuery(next);
  }
  function cancel() {
    if (action.pending) {
      action.stopWaiting();
      changed("已停止等待。决定可能已生效，请核对最新归属与限制。");
      return;
    }
    active.current?.abort();
    setError("已停止本次查询。");
    setReply(undefined);
  }
  function save(edit: Edit, notice: string) {
    action.submit(
      async (signal) => {
        const key = await editTarget(edit);
        if (signal.aborted) throw new Error();
        const { kind, ...body } = edit;
        const cmd = { ...lookup(head, kind, key), ...body };
        return receipt(
          await request("/api/archive/" + kind, token, cmd, signal),
          cmd,
        );
      },
      (r) =>
        changed(
          r.revoked || r.revision !== r.current
            ? "已查回原决定，请以当前清单为准。"
            : notice,
        ),
      (err) => changed(feedback(err) + " 已重查归属和限制，请核对后再决定。"),
    );
  }

  const view = reply?.view;
  const visible = view?.rows.filter(
    (r) =>
      (!state || state === r.state) && (!level || String(r.level) === level),
  );
  const current = visible?.find((r) => r.id === id) ?? visible?.[0];
  return (
    <section
      className="samples"
      aria-label="本地选样"
      onClickCapture={(e) => {
        // 列表可能在第二次点击前重排，控件也可能由“排除”变成“恢复”。
        if (
          e.detail > 1 &&
          e.target instanceof Element &&
          e.target.closest("button")
        ) {
          e.preventDefault();
          e.stopPropagation();
        }
      }}
      onKeyDownCapture={(e) => {
        if (e.repeat && e.key === "Enter") e.preventDefault();
      }}
    >
      {busy && (
        <div className="row sample-wait" role="status">
          <span>
            {action.pending
              ? "正在保存本地决定…"
              : "正在核实可读归档和本批范围…"}
          </span>
          <button onClick={cancel}>停止等待</button>
        </div>
      )}
      {error && (
        <div className="panel row">
          <span role="alert">{error}</span>
          <button onClick={() => load({ ...query })}>重试本次查询</button>
          {previous && (
            <button onClick={() => load({ ...previous })}>
              重新核对上次清单
            </button>
          )}
          <button
            onClick={() => {
              setState("");
              setLevel("");
              load(initialQuery(head));
            }}
          >
            清空本批并返回候选
          </button>
        </div>
      )}
      {view && visible && (
        <fieldset disabled={busy} aria-busy={busy}>
          <legend className="visually-hidden">本地选样操作</legend>
          <SampleControls
            busy={busy}
            view={view}
            query={reply.query}
            load={(next) => {
              setState("");
              setLevel("");
              load(next);
            }}
          />
          <ActiveRules rules={view.rules} save={save} />
          <div className="sample-columns">
            <section className="panel sample-list" aria-label="候选版本">
              <div className="row spread">
                <h2 ref={heading} tabIndex={-1}>
                  候选版本 · {visible.length}
                </h2>
                <div className="row">
                  <select
                    aria-label="按选样状态筛选"
                    value={state}
                    onChange={(e) => setState(e.target.value)}
                  >
                    <option value="">全部状态</option>
                    {Object.entries(stateNames).map(([key, name]) => (
                      <option key={key} value={key}>
                        {name}
                      </option>
                    ))}
                  </select>
                  <select
                    aria-label="按目标层级筛选"
                    value={level}
                    onChange={(e) => setLevel(e.target.value)}
                  >
                    <option value="">全部层级</option>
                    <option value="1">1 · 仅原文</option>
                    <option value="2">2 · 摘要</option>
                    <option value="3">3 · 主题</option>
                  </select>
                </div>
              </div>
              <p>
                {view.rows.length} 个可读版本 · {view.locked} 个版本未获读权
              </p>
              {(view.unavailable > 0 || view.isolated > 0) && (
                <p role="alert">
                  {view.unavailable} 个版本、{view.isolated}{" "}
                  份任务记录待核对，未纳入本批。
                </p>
              )}
              {!view.rows.length ? (
                <p className="sample-empty">
                  请先在“会话版本”中选择已归档的会话，允许本机阅读后再来选样。
                </p>
              ) : !visible.length ? (
                <p className="sample-empty">
                  没有符合筛选条件的版本。
                  <button
                    className="quiet"
                    onClick={() => {
                      setState("");
                      setLevel("");
                    }}
                  >
                    显示全部
                  </button>
                </p>
              ) : (
                <ul>
                  {visible.map((r) => {
                    const permitted = r.state === "ready";
                    const excluded = reply.query.excluded.includes(r.ref.id);
                    const picked = view.items.find(
                      (x) => x.ref.id === r.ref.id,
                    );
                    const full = view.items.length >= 1000 && !picked;
                    const short = r.ref.version.slice(0, 8);
                    return (
                      <li
                        key={r.id}
                        className={current?.id === r.id ? "viewing" : ""}
                      >
                        <div className="row spread">
                          <button
                            className="sample-title"
                            aria-pressed={current?.id === r.id}
                            onClick={() => {
                              setID(r.id);
                              requestAnimationFrame(() =>
                                document
                                  .getElementById("sample-detail")
                                  ?.focus(),
                              );
                            }}
                          >
                            <bdi>{r.title}</bdi>
                          </button>
                          <span className={permitted ? "tag" : "sample-hold"}>
                            {stateNames[r.state]}
                          </span>
                        </div>
                        <small>
                          {sourceLabel(r.ref)} · 版本 #{short} ·{" "}
                          {r.created.slice(0, 10) || "时间未知"}
                          {r.characters > 0 ? " · " + r.characters + " 字" : ""}
                          {r.hit ? " · 命中关键词" : ""}
                        </small>
                        <div className="sample-meta">
                          <bdi>
                            {r.category.project || r.sourceProject || "未归类"}
                          </bdi>
                          {r.category.domain && (
                            <>
                              {" "}
                              / <bdi>{r.category.domain}</bdi>
                            </>
                          )}
                        </div>
                        <div className="row spread">
                          <select
                            aria-label={"目标层级 · " + r.title + " · " + short}
                            disabled={!permitted || full}
                            value={r.level}
                            onChange={(e) => {
                              const level = Number(e.target.value);
                              if (level === 1 || level === 2 || level === 3)
                                load(withLevel(reply.query, view, r, level));
                            }}
                          >
                            <option value="1">1 · 仅原文</option>
                            <option value="2">2 · 会话摘要</option>
                            <option value="3">3 · 主题建议</option>
                          </select>
                          {(permitted || excluded) && (
                            <button
                              className="quiet"
                              disabled={
                                !excluded && reply.query.excluded.length >= 1000
                              }
                              onClick={() =>
                                load(
                                  excludeConversation(
                                    reply.query,
                                    view,
                                    r.ref.id,
                                  ),
                                )
                              }
                            >
                              {excluded ? "恢复候选" : "排除本会话"}
                            </button>
                          )}
                        </div>
                        {full && (
                          <small>本批已达 1000 条，请先换出其他会话。</small>
                        )}
                        {permitted && picked && picked.id !== r.id && (
                          <small>
                            选此版本会换出本会话的 #
                            {picked.ref.version.slice(0, 8)} 版。
                          </small>
                        )}
                        {r.state === "unknown" && (
                          <small>
                            归属不明，无法排除命中限制。请核对其他版本及领域。
                          </small>
                        )}
                        {r.state === "branch" && (
                          <small>路径不明或缺少上文，仅留原文。</small>
                        )}
                      </li>
                    );
                  })}
                </ul>
              )}
            </section>
            {current && (
              <SampleDecisions
                key={current.id}
                row={current}
                original={original}
                save={save}
              />
            )}
          </div>
        </fieldset>
      )}
    </section>
  );
}
