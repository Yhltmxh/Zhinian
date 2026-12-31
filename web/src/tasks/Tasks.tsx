/** 展示当前主体的签收记录和逐项进度。只由用户发起、重交或取消，核查成品时可补记暂停。 */
import { useCallback, useEffect, useRef, useState } from "react";
import {
  request,
  requestKey,
  record,
  feedback,
  invalid,
  Rejected,
} from "../api.ts";
import { useAction } from "../action.ts";
import { messagesChanged } from "../messages/useMessages.ts";
import {
  job,
  jobID,
  type Job,
  type Item,
  cancellation,
  resumption,
  taskGroup,
} from "./jobs.ts";
import { BackupPane, type BackupProps } from "./BackupPane.tsx";
import { backupID } from "./backups.ts";
import { useJobs } from "./useJobs.ts";
import { exportID } from "../ime/exports.ts";
import { ChatTasks } from "../chat/ChatTasks.tsx";
import { ModelJobs } from "../models/ModelJobs.tsx";
import { ExportJobs } from "../ime/ExportJobs.tsx";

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
const filters = [
  ["all", "全部"],
  ["active", "运行中"],
  ["paused", "已暂停"],
  ["review", "待核对"],
  ["ended", "已结束"],
] as const;

/** 仅筛选试跑和归档记录。单次备份在原面板中单独核对。 */
type Filter = (typeof filters)[number][0];

function groupJobs(jobs: Job[]) {
  const groups: Record<Filter, Job[]> = {
    all: jobs,
    active: [],
    paused: [],
    review: [],
    ended: [],
  };
  for (const j of jobs) groups[taskGroup(j)].push(j);
  return groups;
}

function recovery(j: Job) {
  switch (taskGroup(j)) {
    case "active":
      return "重启后从已确认的进度继续，已取消的项目不会重做。";
    case "paused":
      return "重启后仍会暂停。请先核对原许可，再决定是否继续。";
    case "review":
      if (j.items.some((i) => i.reason === "storage"))
        return "本批已结束。请保留文件和记录，检查存储。重启后只补记已确认的进度，不会重写原文。";
      return "本批已结束，部分结果待核对。请保留文件和任务记录，重启不会重做。";
    case "ended":
      return "本批处理已经结束，重启不会重做。";
  }
}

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

// 只接受本机生成的签收号。历史记录不提供站点地址、路径或操作权限。
function previousBackup(): string {
  const state: unknown = history.state;
  return record(state) && backupID(state.backup) ? state.backup : "";
}

function previousExport() {
  const state: unknown = history.state;
  return record(state) && exportID(state.ime) ? state.ime : "";
}

/** 接单前明确说明本机保存范围。查询或恢复页面不会再次提交任务。 */
export function Tasks(props: BackupProps) {
  const { token, expire } = props;
  const [target, setTarget] = useState(previousBackup);
  const [ime, setIME] = useState(previousExport);
  const [showIME, setShowIME] = useState(!!ime);
  const [backups, setBackups] = useState(!!props.backup || !!target);
  const [selected, setSelected] = useState(previousID);
  const [filter, setFilter] = useState<Filter>("all");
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
  // 定位随用户的最新选择与历史项一起更新。聚焦只执行一次，清单重挂不打断键盘操作。
  const pendingFocus = useRef(target || selected || ime);
  const pendingBackup = useRef("");
  // 发出命令和主动改选都算一次定位。迟到的签收仍更新清单，但只有最后一次定位可以移动焦点。
  const locationVersion = useRef(0);
  const beginLocation = useCallback((id = "") => {
    pendingFocus.current = id;
    pendingBackup.current = "";
    return ++locationVersion.current;
  }, []);
  const selectExport = useCallback(
    (id: string) => {
      beginLocation();
      history.replaceState({ ime: id }, "");
      setIME(id);
      setTarget("");
    },
    [beginLocation],
  );
  const focusExport = useCallback(
    (node: HTMLHeadingElement | null) => {
      if (node && ime && pendingFocus.current === ime) {
        pendingFocus.current = "";
        node.focus();
      }
    },
    [ime],
  );
  const focusBackup = useCallback(
    (element: HTMLElement | null) => {
      if (element && target && pendingFocus.current === target) {
        pendingFocus.current = "";
        element.focus();
      }
    },
    [target],
  );
  const selectBackup = useCallback(
    (id: string) => {
      beginLocation(id);
      setTarget(id);
      history.replaceState(id ? { backup: id } : null, "");
    },
    [beginLocation],
  );
  const locateBackup = useCallback(
    (requestKey: string, id: string) => {
      // 本页明确提交后才等待新编号。跨页查回或后来改选了任务时只提示，不跳转。
      if (id && pendingBackup.current !== requestKey) return;
      selectBackup(id);
      if (!id) pendingBackup.current = requestKey;
    },
    [selectBackup],
  );
  const action = useAction(expire);
  const { list, error, reload, acknowledge } = useJobs(
    token,
    expire,
    action.pending,
  );
  const jobs = list?.jobs ?? [];
  const current = selected ? jobs.find((j) => j.id === selected) : jobs[0];
  const groups = groupJobs(jobs);
  // 选中项因后台进度离开当前分组时，回到全部，绝不自动把操作对象换成另一项。
  const displayed =
    current && groups[filter].includes(current) ? filter : "all";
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
      if (!target && !ime && !pendingBackup.current)
        history.replaceState({ task: currentID }, "");
    }
    if (currentID && currentID === pendingFocus.current) {
      pendingFocus.current = "";
      detailTitle.current?.focus();
    }
  }, [selected, currentID, target, ime]);

  function select(id: string, group?: Filter) {
    history.replaceState({ task: id }, "");
    beginLocation();
    setTarget("");
    setSelected(id);
    setFilter(group ?? "all");
    setCommandError(null);
    setNotice("");
  }

  function openDetail(id: string, group?: Filter) {
    select(id, group);
    const version = locationVersion.current;
    requestAnimationFrame(() => {
      if (version === locationVersion.current) detailTitle.current?.focus();
    });
  }

  // 只有实际发出的命令才能取得本轮定位。同步连击被 useAction 拦下时，
  // 保留第一击的定位，用户在等待期间另选任务仍会让这次定位失效。
  function submitJob(
    send: (signal: AbortSignal) => Promise<Job>,
    accepted: () => void,
    failed: (error: unknown) => void,
  ) {
    action.submit(
      async (signal) => {
        const version = beginLocation();
        setNotice("");
        setCommandError(null);
        return { version, result: await send(signal) };
      },
      ({ version, result }) => {
        acknowledge(result);
        if (version === locationVersion.current) openDetail(result.id);
        accepted();
      },
      failed,
    );
  }

  function start() {
    // 若响应丢失，用户可用原参数与键核对。重连和读进度都不会自动发送这条命令。
    const cmd = unconfirmed ?? { requestKey: requestKey(), slow };
    submitJob(
      async (signal) => {
        setUnconfirmed(cmd);
        setStartError("");
        const accepted = job(
          await request("/api/jobs/demo", token, cmd, signal),
        );
        if (accepted.kind !== "demo") return invalid();
        return accepted;
      },
      () => {
        setUnconfirmed(null);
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
    submitJob(
      async (signal) =>
        cancellation(
          await request(
            "/api/jobs/" + j.id + "/cancel",
            token,
            cmd,
            signal,
          ).finally(j.state === "paused" ? messagesChanged : undefined),
          j,
          item,
        ),
      () => {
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
    submitJob(
      async (signal) =>
        resumption(
          await request(
            "/api/jobs/" + j.id + "/resume",
            token,
            cmd,
            signal,
          ).finally(messagesChanged),
          j,
        ),
      () => {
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
          <p>
            关页后后台继续处理。重新配对后可查看进度。
            <a href="#settings">到设置停止后台</a>
          </p>
        </div>
        <div className="row">
          <button aria-expanded={showIME} onClick={() => setShowIME((v) => !v)}>
            词表导出
          </button>
          <button aria-expanded={backups} onClick={() => setBackups((v) => !v)}>
            本地备份
          </button>
          <button disabled={action.pending} onClick={reload}>
            刷新列表
          </button>
        </div>
      </div>
      <ChatTasks token={token} expire={expire} />
      <ModelJobs token={token} expire={expire} />
      {showIME && (
        <ExportJobs
          token={token}
          expire={expire}
          selected={ime}
          select={selectExport}
          focus={focusExport}
        />
      )}
      {backups && (
        <BackupPane
          {...props}
          selected={target}
          select={selectBackup}
          locate={locateBackup}
          focus={focusBackup}
        />
      )}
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
      {list && notice && (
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
      {list && jobs.length === 0 && selected && (
        <p role="alert">此前选中的任务暂时不可用，请核对原记录。</p>
      )}
      {list && jobs.length === 0 && (
        <section className="panel empty">
          <h2>试跑与归档</h2>
          <p>{list.isolated ? "暂无可查看的任务" : "还没有任务"}</p>
          <p>导出进度请在上方「词表导出」中查看。</p>
        </section>
      )}
      {jobs.length > 0 && (
        <div
          className="task-filters"
          role="group"
          aria-label="筛选试跑和归档任务"
        >
          {filters.map(([name, label]) => {
            const first = groups[name][0];
            return (
              <button
                key={name}
                aria-pressed={name === displayed}
                disabled={!first || action.pending}
                onClick={() => {
                  if (!first) return;
                  if (current && groups[name].includes(current))
                    setFilter(name);
                  else select(first.id, name);
                }}
              >
                {label} <span>{groups[name].length}</span>
              </button>
            );
          })}
        </div>
      )}
      {jobs.length > 0 && (
        <div className="task-grid">
          <section className="panel task-list" aria-label="任务列表">
            <h2>
              试跑与归档 <small>{groups[displayed].length} 项</small>
            </h2>
            <ul>
              {groups[displayed].map((j) => (
                <li key={j.id}>
                  <button
                    aria-current={j.id === current?.id ? "true" : undefined}
                    disabled={action.pending}
                    onClick={() => openDetail(j.id, displayed)}
                  >
                    <span className="row spread">
                      <strong>{kinds[j.kind]}</strong>
                      {taskGroup(j) === "review" ? (
                        <span className="tag attention">待核对</span>
                      ) : (
                        <span className="tag">{states[j.state]}</span>
                      )}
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
              <p className="task-recovery">{recovery(current)}</p>
              {current.state === "paused" && (
                <div className="notice">
                  <p>
                    暂时无法核对本机授权。请先检查存储。停止整批会保留已归档的会话。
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
