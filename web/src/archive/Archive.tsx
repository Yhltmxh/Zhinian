/** 归档清单及阅读入口。未授权时只按签收信息辨认会话，不预取原话。 */
import { useCallback, useEffect, useRef, useState } from "react";
import { feedback, request, SessionExpired } from "../api.ts";
import { useDecision } from "../LocalDecisions.tsx";
import { useAction } from "../action.ts";
import { receipt, type Permissions } from "../permissions.ts";
import { usePermissions } from "../usePermissions.ts";
import {
  catalog,
  sameConversation,
  type Catalog,
  type Readable,
} from "./records.ts";
import { Reader } from "./Reader.tsx";
import { SamplePane } from "./SamplePane.tsx";
import { Grants } from "../Grants.tsx";
import { DirectoryPane } from "./Directory.tsx";
import type { Citation } from "./citations.ts";
import type { Kind } from "./directories.ts";

/** 外壳持有本页认证和任务定位入口。 */
interface ArchiveProps {
  /** 本次页面的短会话。 */
  token: string;
  /** 暂存凭据失效，清空页面并重新配对。 */
  expire: () => void;
  /** 只导航到清单指明的任务。 */
  openTask: (id: string) => void;
}

/** 只在当前策略修订内使用的一份列表。 */
interface ListProps extends ArchiveProps {
  /** 用户确认阅读前依据的策略状态。 */
  status: Permissions;
  /** 最近主动选择的行标识。 */
  selected: string;
  /** 仅在本次主库引用导航内定位到原话，不带入同会话的其他版本。 */
  citation: Citation | undefined;
  /** 只改变当前展示，不提交决定。 */
  select: (id: string) => void;
  /** 许可变化后重查列表，同时清理已有原文。 */
  changed: (notice: string) => void;
}

const date = new Intl.DateTimeFormat("zh-CN", {
  month: "2-digit",
  day: "2-digit",
  hour: "2-digit",
  minute: "2-digit",
  hour12: false,
});

const versionLabel = {
  initial: "首份",
  append: "追加",
  parallel: "并列",
};

/** 切换控件不随详情重新挂载，键盘焦点在版本选择器上保留。 */
interface VersionProps {
  /** 仅包含本次权限核实有效的版本。 */
  variants: Readable[];
  /** 正在查看的清单行。 */
  current: Readable;
  /** 与当前清单和原文详情一起核对的可读比照项。 */
  basis: Readable | undefined;
  /** 只改变选择，不授予读权。 */
  select: (id: string) => void;
}

function Versions({ variants, current, basis, select }: VersionProps) {
  const picker = useRef<HTMLSelectElement>(null);
  if (variants.length < 2) return null;
  return (
    <div className="version-choice row spread">
      <label>
        同会话 · {variants.length} 份可读
        <select
          ref={picker}
          aria-label="切换原文版本"
          value={current.id}
          onChange={(e) => select(e.currentTarget.value)}
        >
          {variants.map((v, i) => (
            <option key={v.id} value={v.id}>
              {i + 1}. {versionLabel[v.relation]} · {v.messages} 条 · #
              {v.ref.version.slice(0, 8)}
              {basis?.id === v.id ? "（比照）" : ""}
            </option>
          ))}
        </select>
      </label>
      {basis && (
        <button
          className="quiet"
          onClick={() => {
            select(basis.id);
            picker.current?.focus();
          }}
        >
          查看比照版本
        </button>
      )}
    </div>
  );
}

function ArchiveList({
  token,
  expire,
  openTask,
  status,
  selected,
  citation,
  select,
  changed,
}: ListProps) {
  const action = useAction(expire);
  const decide = useDecision();
  const [list, setList] = useState<Catalog | null>(null);
  const [error, setError] = useState("");
  const panel = useRef<HTMLElement>(null);
  const failed = useCallback(
    (err: unknown) => {
      if (err instanceof SessionExpired) {
        expire();
        return;
      }
      setList(null);
      setError(feedback(err));
    },
    [expire],
  );
  useEffect(() => {
    const controller = new AbortController();
    void request("/api/archive", token, undefined, controller.signal)
      .then((value) => {
        if (!controller.signal.aborted) setList(catalog(value));
      })
      .catch((e: unknown) => {
        if (!controller.signal.aborted) failed(e);
      });
    return () => controller.abort();
  }, [token, failed]);

  if (error) return <p role="alert">{error} 请刷新归档后重试。</p>;
  if (!list) return <p role="status">正在核对归档…</p>;
  const current = selected
    ? list.rows.find((r) => r.id === selected)
    : list.rows[0];
  const variants =
    current?.state === "available"
      ? list.rows.filter(
          (r): r is Readable =>
            r.state === "available" && sameConversation(current.ref, r.ref),
        )
      : [];
  const basis =
    current?.state === "available"
      ? variants.find((v) => v.id === current.comparedTo)
      : undefined;
  function allow(id: string) {
    const cmd = { ...decide(status.head, "read", id), selected: [id] };
    select(id);
    action.submit(
      async (signal) =>
        receipt(
          await request("/api/permissions/read", token, cmd, signal),
          cmd,
        ),
      (result) => changed(result.revoked ? "原许可已撤销。" : ""),
      (err) => changed(feedback(err) + " 已重新查询本机权限。"),
    );
  }
  return (
    <>
      {list.isolated > 0 && (
        <p role="alert">
          有 {list.isolated} 项任务无法核实。请保留现有记录以便核对。
        </p>
      )}
      {list.rows.length === 0 ? (
        <div className="panel empty">
          <h2>{list.isolated ? "暂无可核实的原文" : "还没有归档"}</h2>
          <p>在数据源选择会话并确认保存，归档成功后就可以在这里查看。</p>
          <a href="#sources">前往数据源</a>
        </div>
      ) : (
        <div className="task-grid archive-grid">
          <section className="panel task-list" aria-label="归档列表">
            <h2>
              原文版本 <small>{list.rows.length}</small>
            </h2>
            <ul>
              {list.rows.map((row) => (
                <li key={row.id}>
                  <button
                    aria-current={current?.id === row.id ? "true" : undefined}
                    disabled={action.pending}
                    onClick={() => {
                      select(row.id);
                      requestAnimationFrame(() => panel.current?.focus());
                    }}
                  >
                    <strong>
                      {row.state === "available"
                        ? row.title
                        : "所选会话 " + row.number}
                    </strong>
                    <span className="row spread">
                      <small>
                        {date.format(new Date(row.submitted))}
                        {row.state === "available" &&
                          " · " + versionLabel[row.relation]}
                      </small>
                      {row.state === "available" ? (
                        <span className="tag">{row.messages} 条消息</span>
                      ) : (
                        <small>
                          {row.state === "locked" ? "未授权阅读" : "待核对"}
                        </small>
                      )}
                    </span>
                    <small className="task-key">
                      任务 #{row.jobId.slice(-8)} · 第 {row.number} 项
                      {row.state !== "locked" &&
                        " · 阅读许可 #" + row.readGrant.slice(-8)}
                    </small>
                  </button>
                </li>
              ))}
            </ul>
          </section>
          {current ? (
            <section
              className="panel archive-detail"
              aria-label="归档详情"
              ref={panel}
              tabIndex={-1}
            >
              {current.state === "available" ? (
                <>
                  <Versions
                    current={current}
                    variants={variants}
                    basis={basis}
                    select={select}
                  />
                  <Reader
                    key={current.id + (citation ? "-cited" : "")}
                    citation={citation}
                    token={token}
                    selected={current}
                    basis={basis}
                    failed={failed}
                  />
                </>
              ) : current.state === "locked" ? (
                <div className="locked">
                  <span className="tag">已归档</span>
                  <h2>允许在本机阅读这条会话？</h2>
                  <p>
                    {new Date(current.submitted).toLocaleString("zh-CN", {
                      hour12: false,
                    })}{" "}
                    签收，所选第 {current.number} 项。
                  </p>
                  <p>
                    同意后，已配对的本机页面可以查看此版本的标题、消息和来源。许可持续到撤销为止，不会外发或改写原文。
                  </p>
                  <button
                    className="primary"
                    disabled={action.pending}
                    onClick={() => allow(current.id)}
                  >
                    {action.pending ? "正在核对…" : "允许阅读此会话"}
                  </button>
                </div>
              ) : (
                <div role="alert">
                  原话或归档回执需要核对。请先保留现有文件，检查本机存储后再刷新。
                </div>
              )}
              <div className="row spread origin">
                <small>
                  签收任务 #{current.jobId.slice(-8)} · 第 {current.number} 项
                </small>
                <button
                  className="quiet"
                  onClick={() => openTask(current.jobId)}
                >
                  查看任务
                </button>
              </div>
            </section>
          ) : (
            <p role="alert">上次选择的归档不在当前清单中，请重新选择。</p>
          )}
        </div>
      )}
    </>
  );
}

/** 在切页、重配对和策略变化时销毁旧列表与原话。读取请求不能改变任何许可。 */
export function Archive({ token, expire, openTask }: ArchiveProps) {
  const { status, error, refresh, changed } = usePermissions(token, expire);
  const revocation = useAction(expire);
  const [manage, setManage] = useState(false);
  const [mode, setMode] = useState<"versions" | "samples" | Kind>("versions");
  const [notice, setNotice] = useState("");
  const [selected, setSelected] = useState("");
  const [jump, setJump] = useState<{ revision: string; citation: Citation }>();
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    heading.current?.focus();
  }, []);
  const version = status
    ? status.head.identity + "-" + status.head.revision
    : "";
  // 撤权、重授或刷新时丢弃来自上一页的定位，不保留笔记内容和原话。
  if (jump && jump.revision !== version) setJump(undefined);
  function update(text: string) {
    setNotice(text);
    setManage(false);
    changed();
    requestAnimationFrame(() => heading.current?.focus());
  }
  return (
    <section className="archive">
      <div className="section-title row spread">
        <div>
          <h1 ref={heading} tabIndex={-1}>
            归档
          </h1>
          <p>
            {mode === "versions"
              ? "按签收时间排列。每份原文单独授权，可在同一会话的可读版本间切换。"
              : mode === "samples"
                ? "只在本机圈选，暂不调用模型。切页、刷新或权限变更会清空本批。"
                : "查看本机 Markdown 和整份保护状态。两库分别授权，检查不会改写原文。"}
          </p>
        </div>
        <div className="row">
          <button
            onClick={() => {
              setNotice("");
              refresh();
            }}
          >
            刷新归档
          </button>
          <button
            aria-expanded={manage}
            disabled={!status}
            onClick={() => {
              setNotice("");
              setManage(!manage);
            }}
          >
            {manage ? "收起本机权限" : "管理本机权限"}
          </button>
        </div>
      </div>
      <div className="archive-modes" role="group" aria-label="归档内容">
        {(["versions", "samples", "vault", "sources"] as const).map((value) => (
          <button
            key={value}
            aria-pressed={mode === value}
            onClick={() => {
              setJump(undefined);
              setMode(value);
              setNotice("");
              setManage(false);
            }}
          >
            {value === "versions"
              ? "会话版本"
              : value === "samples"
                ? "本地选样"
                : value === "vault"
                  ? "主库笔记"
                  : "资料库文件"}
          </button>
        ))}
      </div>
      {notice && (
        <p role="status" className="notice">
          {notice}
        </p>
      )}
      {error && <p role="alert">{error} 请刷新归档。</p>}
      {!status && !error && <p role="status">正在核对本机权限…</p>}
      {status && manage && (
        <Grants
          key={"grants-" + version}
          token={token}
          action={revocation}
          status={status}
          refresh={update}
        />
      )}
      {status && mode === "samples" && (
        <SamplePane
          key={"samples-" + version}
          token={token}
          head={status.head}
          expire={expire}
          changed={update}
          original={(id) => {
            setJump(undefined);
            setSelected(id);
            setMode("versions");
            setManage(false);
            setNotice("");
            heading.current?.focus();
          }}
        />
      )}
      {status && mode !== "versions" && mode !== "samples" && (
        <DirectoryPane
          key={mode + "-" + version}
          token={token}
          kind={mode}
          status={status}
          expire={expire}
          changed={update}
          original={(id, citation) => {
            setJump(citation ? { revision: version, citation } : undefined);
            setSelected(id);
            setMode("versions");
            setManage(false);
            setNotice("");
            heading.current?.focus();
          }}
        />
      )}
      {status && mode === "versions" && (
        <ArchiveList
          key={"list-" + version}
          token={token}
          expire={expire}
          openTask={openTask}
          status={status}
          selected={selected}
          citation={jump?.citation}
          select={(id) => {
            setJump(undefined);
            setSelected(id);
          }}
          changed={update}
        />
      )}
    </section>
  );
}
