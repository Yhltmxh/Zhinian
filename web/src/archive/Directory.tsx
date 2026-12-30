/** 按显式阅读许可检查磁盘目录。清单、正文和跳转随挂载或策略修订一起失效。 */
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { feedback, request, SessionExpired } from "../api.ts";
import { choiceText, matches, topics } from "./topics.ts";
import type { Citation } from "./citations.ts";
import { EvidenceLinks } from "./EvidenceLinks.tsx";
import { FileLinks } from "./FileLinks.tsx";
import { useDecision } from "../LocalDecisions.tsx";
import { useAction } from "../action.ts";
import { receipt, type Permissions } from "../permissions.ts";
import {
  checkedView,
  location,
  listPath,
  type Directory,
  type DirectoryView,
  type Kind,
  type Query,
} from "./directories.ts";

/** 父页用当前权限修订和库的用途作为本组件的键。 */
interface DirectoryProps {
  /** 配对会话，仅用于本轮请求。 */
  token: string;
  /** 主库和资料库分别授权。 */
  kind: Kind;
  /** 许可面板同一修订的权限。 */
  status: Permissions;
  /** 过期时清空工作区。 */
  expire: () => void;
  /** 决定后重新核实权限，丢回执不自行重交。 */
  changed: (notice: string) => void;
  /** 进入另有权限的归档版本。 */
  original: (id: string, citation?: Citation) => void;
}

const names = { vault: "主库", sources: "资料库" };
const reasons = {
  manual: "人工笔记，整份保护",
  edited: "检测到外改，整份保护",
  identity: "身份曾有变化，整份保护",
  unknown: "归属未知，整份保护",
  missing: "曾未能确认，整份保护",
};
const issues = {
  identity: "编号或属性有变，需核对文件身份。",
  duplicate: "同一编号或原件出现多份，已暂停关联。",
  uncertain: "无法确认这是原件还是副本，请核对原位置。",
  possible: "内容与失联的笔记一致，可能已移动。请核实后再引用。",
};

function Offline({ kind }: { /** 提示本次未能连接的用途。 */ kind: Kind }) {
  return (
    <section className="panel empty">
      <h2>未连接{names[kind]}</h2>
      {kind === "vault" ? (
        <p>
          在数据目录中建立 vault 文件夹并放入 Markdown 笔记，或启动时用 -vault
          指定已有目录。
        </p>
      ) : (
        <p>
          首次保存归档时会建立 sources 文件夹，也可在启动时用 -sources
          指定已有目录。
        </p>
      )}
      <p>
        已指定过目录时，请核对两库的位置、名称和占用情况。若其中一个库失联，另一个也可能暂停读取。恢复原位置或改用可辨认的名称后，重启知年。
      </p>
    </section>
  );
}

/** 只用当前已配对页面看到的目录和决定修订。切库不会沿用上一库的响应。 */
export function DirectoryPane(props: DirectoryProps) {
  const { token, kind, expire, changed } = props;
  // 权限轮询会返回同修订的新对象。本次挂载只依赖初始快照，修订变化由父组件卸载。
  const [status] = useState(props.status);
  const [target, setTarget] = useState<Directory | null>();
  const [failure, setFailure] = useState("");
  const decide = useDecision();
  const action = useAction(expire);
  useEffect(() => {
    const controller = new AbortController();
    void request("/api/directories", token, undefined, controller.signal)
      .then((value) => {
        if (!controller.signal.aborted)
          setTarget(location(value, kind, status));
      })
      .catch((err: unknown) => {
        if (controller.signal.aborted) return;
        if (err instanceof SessionExpired) expire();
        else setFailure(feedback(err));
      });
    return () => controller.abort();
  }, [token, kind, status, expire]);
  if (failure) return <p role="alert">{failure} 请刷新归档。</p>;
  if (target === undefined) return <p role="status">正在核对目录…</p>;
  if (!target) return <Offline kind={kind} />;
  if (target.grant)
    return (
      <Files
        {...props}
        id={target.id}
        name={target.name}
        grant={target.grant}
      />
    );
  const name = names[kind];
  function allow(id: string) {
    const cmd = { ...decide(status.head, "directory", id), kind, id };
    action.submit(
      async (signal) =>
        receipt(
          await request("/api/permissions/directory", token, cmd, signal),
          cmd,
        ),
      (result) => changed(result.revoked ? "原许可已撤销。" : ""),
      (err) => changed(feedback(err) + " 已重新核对目录权限。"),
    );
  }
  return (
    <section className="panel directory-consent" aria-label={name + "阅读许可"}>
      <small>
        {name} · 目录 #{target.id.slice(-8)}
      </small>
      <h2>
        <bdi>{target.name}</bdi>
      </h2>
      <p>
        允许知年在本机读取这个目录下的全部 Markdown
        和附件名称，包括以后新增的文件。许可持续到你在「设置」或「管理本机权限」中撤销。
      </p>
      <p>
        检查时会在库外记录文件身份、相对位置、摘要和保护状态。不会修改原件、备份或外发。
        {kind === "sources" && "归档原话仍按版本单独授权。"}
      </p>
      <button
        className="primary"
        disabled={action.pending}
        onClick={() => allow(target.id)}
      >
        {action.pending ? "正在核对许可…" : "允许读取" + name}
      </button>
    </section>
  );
}

/** 已挂载且有当前目录许可，仍需用户主动检查。 */
interface FilesProps extends DirectoryProps {
  /** 在本机策略内选择当前实际目录。 */
  id: string;
  /** 已核实的末级目录名。 */
  name: string;
  /** 仅当前阅读范围。 */
  grant: string;
}

function Files({ token, kind, id, name, grant, expire, original }: FilesProps) {
  const action = useAction(expire);
  const [view, setView] = useState<DirectoryView | null>(null);
  const [filter, setFilter] = useState("");
  const [domain, setDomain] = useState<string>();
  const [tag, setTag] = useState<string>();
  const [limit, setLimit] = useState(60);
  // 仅在本次挂载内记住最近访问的选择号，不保留上一份原文。
  const [trail, setTrail] = useState<string[]>([]);
  const [error, setError] = useState("");
  const panel = useRef<HTMLElement>(null);
  const list = useRef<HTMLElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const selected = view?.notes.find((n) => n.id === view.page?.id);
  const groups = useMemo(
    () =>
      kind === "vault" && view ? topics(view.notes, filter, domain, tag) : null,
    [view, kind, filter, domain, tag],
  );
  const term = filter.trim().toLowerCase();
  const matching =
    groups?.notes ?? view?.notes.filter((n) => matches(n, term)) ?? [];

  function resetFilters() {
    setFilter("");
    setDomain(undefined);
    setTag(undefined);
    setLimit(60);
  }

  // 等本轮选中文件挂载后再转移焦点，不能用下一帧猜测 React 提交时机。
  useLayoutEffect(() => {
    if (!view || action.pending) return;
    if (view.page) {
      const section = panel.current;
      (
        section?.querySelector<HTMLElement>(".citation-result") ?? section
      )?.focus();
    } else input.current?.focus();
  }, [view, action.pending]);

  function scan(
    chosen?: string,
    history: string[] = [],
    navigation?: Pick<Query, "via" | "cite">,
  ) {
    const cmd: Query = { kind, id, grant, ...navigation };
    if (chosen) cmd.selected = chosen;
    const expected = cmd.cite
      ? view?.citations?.[cmd.cite.number - 1]
      : undefined;
    setError("");
    action.submit(
      async (signal) =>
        checkedView(
          await request("/api/directories/scan", token, cmd, signal),
          cmd,
          expected,
        ),
      (result) => {
        setView(result);
        setTrail(history);
        if (!chosen) resetFilters();
      },
      (err) => {
        setView(null);
        setTrail([]);
        setError(feedback(err));
      },
    );
  }

  function back() {
    const previous = list.current?.querySelector<HTMLButtonElement>(
      'button[aria-current="true"]',
    );
    (previous ?? input.current)?.focus();
  }
  return (
    <>
      <header className="panel row spread directory-heading">
        <div>
          <h2>
            {names[kind]} · <bdi>{name}</bdi>
          </h2>
          <small>本机只读 · 许可 #{grant.slice(-8)}</small>
        </div>
        <button
          className={view ? "" : "primary"}
          onClick={() => scan()}
          disabled={action.pending}
        >
          {action.pending
            ? "正在检查…"
            : view
              ? "重新检查"
              : "检查" + names[kind]}
        </button>
      </header>
      {error && <p role="alert">{error}</p>}
      {action.pending && <p role="status">正在核实文件和保护状态…</p>}
      {!view && !action.pending && !error && (
        <p>
          点击检查，查看目录中的笔记、移动和人工改动。只在选择文件后显示正文。
        </p>
      )}
      {view && (
        <>
          <p className="directory-counts">
            可读 {view.notes.length} 份 · 附件 {view.attachments} 个 · 跳过{" "}
            {view.skipped} 项
            {view.missing > 0 && " · " + view.missing + " 份旧记录本次未能确认"}
          </p>
          {groups && view.notes.length > 0 && (
            <section className="topic-filters" aria-label="领域索引">
              <label>
                领域
                <select
                  value={domain === undefined ? "" : ":" + domain}
                  onChange={(e) => {
                    const value = e.currentTarget.value;
                    setDomain(value ? value.slice(1) : undefined);
                    setTag(undefined);
                    setLimit(60);
                  }}
                >
                  <option value="">全部领域</option>
                  {[...groups.domains].map(([name, count]) => (
                    <option key={name} value={":" + name}>
                      {choiceText(name)}（{count}）
                    </option>
                  ))}
                </select>
              </label>
              <label>
                标签
                <select
                  value={tag ?? ""}
                  onChange={(e) => {
                    setTag(e.currentTarget.value || undefined);
                    setLimit(60);
                  }}
                >
                  <option value="">全部标签</option>
                  {[...groups.tags].map(([label, count]) => (
                    <option key={label} value={label}>
                      #{choiceText(label)}（{count}）
                    </option>
                  ))}
                </select>
              </label>
              <div className="row spread">
                <span role="status">{matching.length} 份笔记</span>
                <button
                  className="quiet"
                  disabled={
                    domain === undefined && tag === undefined && !filter
                  }
                  onClick={() => {
                    resetFilters();
                    input.current?.focus();
                  }}
                >
                  清除筛选
                </button>
              </div>
              {groups.limited && (
                <small>
                  标签较多，请在「查找文件」输入完整标签名，省略开头的 #。
                </small>
              )}
            </section>
          )}
          {view.notes.length === 0 ? (
            <div className="panel empty">
              <h2>未发现可读的 Markdown</h2>
              <p>
                请核对目录中是否有 UTF-8 的 .md
                文件。点目录、链接、超限和编码异常的文件会被跳过。
              </p>
            </div>
          ) : (
            <div className="task-grid archive-grid directory-grid">
              <section
                ref={list}
                className="panel task-list"
                aria-label="文件列表"
              >
                <label>
                  查找文件
                  <input
                    ref={input}
                    type="search"
                    placeholder="标题、标签或路径"
                    value={filter}
                    onChange={(e) => {
                      setFilter(e.currentTarget.value);
                      setLimit(60);
                    }}
                  />
                </label>
                {matching.length === 0 ? (
                  <p>没有匹配的文件，请调整条件。</p>
                ) : (
                  <ul>
                    {matching.slice(0, limit).map((n) => (
                      <li key={n.id}>
                        <button
                          disabled={action.pending}
                          onClick={() => scan(n.id)}
                          aria-current={
                            selected?.id === n.id ? "true" : undefined
                          }
                        >
                          <strong>
                            <bdi>{n.properties.title}</bdi>
                          </strong>
                          <small title={n.path}>
                            <bdi>{listPath(kind, n.path)}</bdi>
                          </small>
                          <span className="row">
                            {n.previous && <span className="tag">已移动</span>}
                            {n.issue && (
                              <span className="file-warning">待核对</span>
                            )}
                            {n.protection && (
                              <small>
                                {n.protection === "edited"
                                  ? "外改保护"
                                  : "整份保护"}
                              </small>
                            )}
                          </span>
                        </button>
                      </li>
                    ))}
                  </ul>
                )}
                {limit < matching.length && (
                  <button
                    className="quiet"
                    onClick={() => setLimit(limit + 60)}
                  >
                    显示更多（余 {matching.length - limit} 份）
                  </button>
                )}
              </section>
              {!action.pending &&
                (selected && view.page ? (
                  <section
                    ref={panel}
                    aria-label="磁盘原文"
                    tabIndex={-1}
                    className="panel file-page"
                    onKeyDown={(e) => {
                      if (e.key === "Escape") back();
                    }}
                  >
                    <header className="row spread">
                      <small>磁盘原文 · 只读</small>
                      {trail.length > 0 && (
                        <button
                          className="quiet"
                          onClick={() => scan(trail.at(-1), trail.slice(0, -1))}
                        >
                          返回上一份
                        </button>
                      )}
                      <button className="quiet" onClick={back}>
                        回到文件列表
                      </button>
                    </header>
                    {!matching.includes(selected) && (
                      <small>这份笔记在当前筛选范围外。</small>
                    )}
                    <h2>
                      <bdi>{selected.properties.title}</bdi>
                    </h2>
                    <p>
                      <bdi>{selected.path}</bdi>
                    </p>
                    {selected.previous && (
                      <p>
                        原位置 <bdi>{selected.previous}</bdi>
                      </p>
                    )}
                    <div className="row file-labels">
                      {kind === "vault" && selected.properties.domain && (
                        <b>
                          <bdi>{selected.properties.domain}</bdi>
                        </b>
                      )}
                      {selected.properties.tags.map((tag) => (
                        <span key={tag} className="tag">
                          #<bdi>{tag}</bdi>
                        </span>
                      ))}
                    </div>
                    <p className="file-protection">
                      {selected.protection
                        ? reasons[selected.protection]
                        : "与助手写入基线一致"}
                    </p>
                    {selected.issue && (
                      <p className="file-warning">{issues[selected.issue]}</p>
                    )}
                    {selected.properties.uncertain && (
                      <p>属性区无法可靠解析，已保留原文。</p>
                    )}
                    {kind === "sources" && (
                      <div className="row spread file-source">
                        <p>磁盘批注随文件保留。归档原话按版本单独阅读。</p>
                        {view.originalId && (
                          <button
                            onClick={() => {
                              if (view.originalId) original(view.originalId);
                            }}
                          >
                            查看归档原话
                          </button>
                        )}
                      </div>
                    )}
                    {view.citations && (
                      <EvidenceLinks
                        items={view.citations}
                        limited={view.citationsLimited === true}
                        check={(cite) => scan(selected.id, trail, { cite })}
                        original={original}
                      />
                    )}
                    <FileLinks
                      view={view}
                      open={(id, number) =>
                        scan(id, [...trail, selected.id].slice(-20), {
                          via: { from: selected.id, number },
                        })
                      }
                    />
                    {view.page.text ? (
                      <pre dir="auto">{view.page.text}</pre>
                    ) : (
                      <p className="empty">文件为空。</p>
                    )}
                  </section>
                ) : (
                  <div className="panel empty">
                    <h2>选择一份文件</h2>
                    <p>打开时会重新检查版本，保留原文的换行和批注。</p>
                  </div>
                ))}
            </div>
          )}
        </>
      )}
    </>
  );
}
