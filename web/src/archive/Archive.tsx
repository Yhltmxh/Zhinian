/** 归档清单及阅读入口。未授权时只按签收信息辨认会话，不预取原话。 */
import { useCallback, useEffect, useRef, useState } from "react";
import { feedback, request, SessionExpired } from "../api.ts";
import { useDecision } from "../LocalDecisions.tsx";
import { useAction } from "../action.ts";
import { receipt, type Permissions } from "../permissions.ts";
import { usePermissions } from "../usePermissions.ts";
import { catalog, type Catalog } from "./records.ts";
import { Reader } from "./Reader.tsx";
import { Grants } from "./Grants.tsx";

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

function ArchiveList({
  token,
  expire,
  openTask,
  status,
  selected,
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
              会话 <small>{list.rows.length}</small>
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
                      <small>{date.format(new Date(row.submitted))}</small>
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
                <Reader
                  key={current.id}
                  token={token}
                  selected={current}
                  failed={failed}
                />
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
  const [manage, setManage] = useState(false);
  const [notice, setNotice] = useState("");
  const [selected, setSelected] = useState("");
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    heading.current?.focus();
  }, []);
  const version = status
    ? status.head.identity + "-" + status.head.revision
    : "";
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
          <p>按任务查看会话。阅读原话需单独授权。</p>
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
          expire={expire}
          status={status}
          refresh={update}
        />
      )}
      {status && (
        <ArchiveList
          key={"list-" + version}
          token={token}
          expire={expire}
          openTask={openTask}
          status={status}
          selected={selected}
          select={setSelected}
          changed={update}
        />
      )}
    </section>
  );
}
