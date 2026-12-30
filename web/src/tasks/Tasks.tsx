/** 展示当前主体的签收记录和逐项进度。只有显式命令才会改变后台任务。 */
import { useEffect, useRef, useState } from "react";
import {
  request,
  requestKey,
  record,
  feedback,
  invalid,
  Rejected,
} from "../api.ts";
import { useAction } from "../action.ts";
import {
  job,
  jobID,
  type Job,
  type Item,
  cancellation,
  resumption,
} from "./jobs.ts";
import { BackupPane, type BackupProps } from "./BackupPane.tsx";
import { useJobs } from "./useJobs.ts";

/** 一次明确的后台试跑决定。 */
interface DemoCommand {
  /** 本机签收键，回执丢失后按同键同参核对。 */
  requestKey: string;
  /** 每项放慢到 3 秒便于观察重连，重交不能调整。 */
  slow: boolean;
}

/** 每次取消使用新的决定键，必须与页面所见的修订一致。 */
type CancelCommand = {
  /** 只在当前任务内复用，单次决定不能换参。 */
  requestKey: string;
  /** 旧修订由后台拒绝，页面重新查进度。 */
  expectedRevision: number;
} & (
  | {
      /** 从 1 编号的待办，和整批选择互斥。 */
      item: number;
      /** 单项命令不传整批标志。 */
      all?: never;
    }
  | {
      /** 整批命令不传单项编号。 */
      item?: never;
      /** 明确停止剩余所有项，保留已确认结果。 */
      all: true;
    }
);

const states = {
  queued: "等待中",
  running: "进行中",
  paused: "已暂停",
  completed: "已结束",
  cancelled: "已停止",
};
const outcomes = {
  pending: "等待处理",
  done: "可归档",
  reused: "精确重复",
  failed: "格式异常",
  skipped: "已取消",
};
const kinds = { demo: "合成预检", import: "会话归档" };

function itemStatus(kind: Job["kind"], item: Item) {
  if (kind === "demo") return outcomes[item.outcome];
  if (item.outcome === "done") return "已归档";
  if (item.outcome === "reused") return "已复用原文";
  switch (item.reason) {
    case "storage":
      return "存储待核对，请保留现有文件和记录。";
    case "permission":
      return "保存许可已失效，未继续写入。";
    case "file_conflict":
      return "目标已改变，原文件保留。";
    case "":
    case "duplicate":
    case "cancelled":
    case "invalid":
      return outcomes[item.outcome];
  }
}

const names = ["原会话", "相同副本", "缺字段记录"];
const clock = new Intl.DateTimeFormat("zh-CN", {
  month: "2-digit",
  day: "2-digit",
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hour12: false,
});

function progress(j: Job) {
  return (
    j.items.filter((i) => i.outcome !== "pending").length +
    " / " +
    j.items.length
  );
}

// 只记录当前历史项中的不透明定位 ID。恢复时须重新配对并从新清单取值。
function previousID(): string {
  const state: unknown = history.state;
  return record(state) && jobID(state.task) ? state.task : "";
}

/** 接单前明确说明本机保存范围。查询或恢复页面不会再次提交任务。 */
export function Tasks(props: BackupProps) {
  const { token, expire } = props;
  const [backups, setBackups] = useState(!!props.backup);
  const [selected, setSelected] = useState(previousID);
  const [slow, setSlow] = useState(true);
  const [notice, setNotice] = useState("");
  const [unconfirmed, setUnconfirmed] = useState<DemoCommand | null>(null);
  const [startError, setStartError] = useState("");
  const [commandError, setCommandError] = useState<{
    id: string;
    revision: number;
    message: string;
  } | null>(null);
  const title = useRef<HTMLHeadingElement>(null);
  const detailTitle = useRef<HTMLHeadingElement>(null);
  const action = useAction(expire);
  const { list, error, reload, acknowledge } = useJobs(
    token,
    expire,
    action.pending,
  );
  const jobs = list?.jobs ?? [];
  const current = selected ? jobs.find((j) => j.id === selected) : jobs[0];
  const active =
    current &&
    (current.state === "queued" ||
      current.state === "running" ||
      current.state === "paused");
  const blocked = action.pending || !!error;

  useEffect(() => {
    title.current?.focus();
  }, []);

  // 默认展开的第一条也要固定身份。其他页面接单时，不应换掉正要取消的对象。
  const currentID = current?.id;
  useEffect(() => {
    if (!selected && currentID) {
      setSelected(currentID);
      history.replaceState({ task: currentID }, "");
    }
  }, [selected, currentID]);

  function select(id: string) {
    history.replaceState({ task: id }, "");
    setSelected(id);
    setCommandError(null);
    setNotice("");
    requestAnimationFrame(() => detailTitle.current?.focus());
  }

  function start() {
    // 若响应丢失，用户可用原参数与键核对。重连和读进度都不会自动发送这条命令。
    const cmd = unconfirmed ?? { requestKey: requestKey(), slow };
    action.submit(
      async (signal) => {
        setUnconfirmed(cmd);
        setNotice("");
        setStartError("");
        setCommandError(null);
        const accepted = job(
          await request("/api/jobs/demo", token, cmd, signal),
        );
        if (accepted.kind !== "demo") return invalid();
        return accepted;
      },
      (j) => {
        acknowledge(j);
        setUnconfirmed(null);
        select(j.id);
        setNotice("后台已签收。现在可以关闭网页。");
      },
      (err) => {
        if (err instanceof Rejected) setUnconfirmed(null);
        setStartError(feedback(err));
      },
    );
  }

  function cancel(j: Job, item?: number) {
    const target = item === undefined ? { all: true as const } : { item };
    const cmd: CancelCommand = {
      requestKey: requestKey(),
      expectedRevision: j.revision,
      ...target,
    };
    setNotice("");
    setCommandError(null);
    action.submit(
      async (signal) =>
        cancellation(
          await request("/api/jobs/" + j.id + "/cancel", token, cmd, signal),
          j,
          item,
        ),
      (updated) => {
        acknowledge(updated);
        select(updated.id);
        setNotice(
          item === undefined
            ? "整批已停止，已完成的结果仍保留。"
            : "已取消第 " + item + " 项。",
        );
      },
      (err) =>
        setCommandError({
          id: j.id,
          revision: j.revision,
          message: feedback(err),
        }),
    );
  }

  function resume(j: Job) {
    const cmd = { requestKey: requestKey(), expectedRevision: j.revision };
    setNotice("");
    setCommandError(null);
    action.submit(
      async (signal) =>
        resumption(
          await request("/api/jobs/" + j.id + "/resume", token, cmd, signal),
          j,
        ),
      (updated) => {
        acknowledge(updated);
        select(j.id);
        setNotice("已按原范围继续归档。");
      },
      (err) =>
        setCommandError({
          id: j.id,
          revision: j.revision,
          message: feedback(err),
        }),
    );
  }

  return (
    <section className="tasks">
      <div className="section-title row spread">
        <div>
          <h1 ref={title} tabIndex={-1}>
            任务
          </h1>
          <p>关页后后台继续处理。重新配对后可查看进度。</p>
        </div>
        <div className="row">
          <button aria-expanded={backups} onClick={() => setBackups((v) => !v)}>
            本地备份
          </button>
          <button disabled={action.pending} onClick={reload}>
            刷新列表
          </button>
        </div>
      </div>
      {backups && <BackupPane {...props} />}
      <section className="panel row spread trial">
        <div>
          <h2>
            后台试跑 <span className="tag">合成演示</span>
          </h2>
          <p>在本机保存 3 条演示输入和处理进度，不写入两库，不调用模型。</p>
        </div>
        <div className="row">
          <label>
            <input
              type="checkbox"
              checked={slow}
              disabled={blocked || !!unconfirmed}
              onChange={(e) => setSlow(e.target.checked)}
            />
            慢速演示 <small>每项 3 秒</small>
          </label>
          <button
            className="primary"
            disabled={blocked || !list}
            onKeyDown={(event) => {
              if (event.repeat && event.key === "Enter") event.preventDefault();
            }}
            onClick={(event) => {
              // 首个签收可能早于双击的第二次 click。键盘触发的 detail 为 0。
              if (event.detail <= 1) start();
            }}
          >
            {action.pending && unconfirmed
              ? "正在签收…"
              : unconfirmed
                ? "按原请求核对"
                : "开始试跑"}
          </button>
        </div>
      </section>
      {commandError &&
        current?.id === commandError.id &&
        current.revision === commandError.revision && (
          <p role="alert">{commandError.message}</p>
        )}
      {startError && (
        <p role="alert">
          {startError}
          {unconfirmed && " 请先查看任务列表，若仍无法确认可按原请求核对。"}
        </p>
      )}
      {error && <p role="alert">{error} 暂停操作，刷新后可重试。</p>}
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      {list && list.isolated > 0 && (
        <p role="alert">
          有 {list.isolated}{" "}
          个任务的进度无法核实，已隔离。请保留本机数据以便核对。
        </p>
      )}
      {!list && !error && <p role="status">正在读取任务…</p>}
      {list && jobs.length === 0 && (
        <section className="panel empty">
          <h2>{list.isolated ? "暂无可查看的任务" : "还没有任务"}</h2>
          <p>签收后，这里会显示每一项的处理结果。</p>
        </section>
      )}
      {jobs.length > 0 && (
        <div className="task-grid">
          <section className="panel task-list" aria-label="任务列表">
            <h2>
              已签收 <small>{jobs.length}</small>
            </h2>
            <ul>
              {jobs.map((j) => (
                <li key={j.id}>
                  <button
                    aria-current={j.id === current?.id ? "true" : undefined}
                    disabled={action.pending}
                    onClick={() => select(j.id)}
                  >
                    <span className="row spread">
                      <strong>{kinds[j.kind]}</strong>
                      <span className="tag">{states[j.state]}</span>
                    </span>
                    <span className="row spread">
                      <small>{clock.format(new Date(j.created))}</small>
                      <small>{progress(j)}</small>
                    </span>
                    <small className="task-key">#{j.id.slice(-8)}</small>
                  </button>
                </li>
              ))}
            </ul>
          </section>
          {current ? (
            <section aria-label="任务详情" className="panel task-detail">
              <div className="row spread">
                <h2 tabIndex={-1} ref={detailTitle}>
                  {kinds[current.kind]}{" "}
                  <span className="tag">{states[current.state]}</span>
                </h2>
                {active && (
                  <button
                    className="stop"
                    disabled={blocked}
                    onClick={() => cancel(current)}
                  >
                    停止整批
                  </button>
                )}
              </div>
              {current.state === "paused" && (
                <div className="notice">
                  <p>
                    暂时无法核对本机授权。请先检查存储，恢复后按原许可继续。停止整批会保留已归档的会话。
                  </p>
                  <button disabled={blocked} onClick={() => resume(current)}>
                    继续归档
                  </button>
                </div>
              )}
              <p className="row spread" role="status">
                <span>进度 {progress(current)}</span>
                <small>
                  修订 {current.revision} ·{" "}
                  {clock.format(new Date(current.updated))} 更新
                </small>
              </p>
              <progress
                aria-label="处理进度"
                value={
                  current.items.filter((i) => i.outcome !== "pending").length
                }
                max={current.items.length}
              />
              <ol>
                {current.items.map((item, index) => (
                  <li key={index}>
                    <span className="ordinal">{index + 1}</span>
                    <div>
                      <strong>
                        {current.kind === "import"
                          ? "所选会话 " + (index + 1)
                          : names[index]}
                      </strong>
                      <p className={item.outcome}>
                        {item.outcome === "pending" &&
                        current.state === "running" &&
                        index ===
                          current.items.findIndex(
                            (i) => i.outcome === "pending",
                          )
                          ? "正在处理"
                          : itemStatus(current.kind, item)}
                      </p>
                    </div>
                    {item.outcome === "pending" && (
                      <button
                        aria-label={"取消第 " + (index + 1) + " 项"}
                        disabled={blocked}
                        onClick={() => cancel(current, index + 1)}
                      >
                        取消
                      </button>
                    )}
                  </li>
                ))}
              </ol>
              {current.kind === "import" &&
                current.items.some(
                  (i) => i.outcome === "done" || i.outcome === "reused",
                ) && <a href="#archive">浏览归档</a>}
              <small>任务 ID</small>
              <code>{current.id}</code>
            </section>
          ) : (
            <p role="alert">此前选中的任务暂时不可用，请从列表重新选择。</p>
          )}
        </div>
      )}
    </section>
  );
}
