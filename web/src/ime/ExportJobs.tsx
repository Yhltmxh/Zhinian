/** 任务页只核查本机记录。取消针对一个任务，关页、重连和刷新不会重发导出。 */
import { useEffect, useRef, useState } from "react";
import { useAction } from "../action.ts";
import { feedback, invalid, request } from "../api.ts";
import { useVisibleQuery } from "../useVisibleQuery.ts";
import { messagesChanged } from "../messages/useMessages.ts";
import {
  exportJob,
  exportPanel,
  type ExportJob,
  type ExportPanel,
} from "./exports.ts";

const source = {
  path: "/api/ime/exports/list",
  postEmpty: true as const,
  parse: exportPanel,
  channel: "zhinian-permissions",
  // 在途时清单只读进度。成品核实和失联后恢复低频，避免持续回读两表。
  interval: (panel: ExportPanel | null) =>
    panel?.blocked === "pending" ? 750 : 4000,
  timeout: "核对导出目录超时，暂勿重复提交。",
};

/** 任务页与确认页只查当前签收。只在用户打开相应区域时核查目录和最近成品。 */
export function useExports(token: string, expire: () => void, active = true) {
  return useVisibleQuery(token, expire, source, active);
}

const progress = {
  queued: "已签收，等待写入",
  writing: "正在暂存两表",
  staged: "已暂存，等待发布",
  publishing: "正在核实发布结果",
  expired: "未发布",
  cancelled: "已取消",
  review: "待核对",
  exported: "已导出，待手动部署",
};

function label(j: ExportJob) {
  return j.stopping ? "正在停止并核对结果" : progress[j.state];
}

function hint(j: ExportJob) {
  switch (j.state) {
    case "review":
      if (j.reason === "record")
        return "签收记录或回执无法核实。请保留本机记录和原目录，暂勿复制或重发。";
      if (j.reason === "withdrawn")
        return "原许可已撤回，无法核实本批文件。请保留现场，暂勿复制或重发。";
      if (j.reason === "changed")
        return "目录或文件与记录不符，已暂停这个目标。请保留原件，核对外改或同名占用。";
      return "本次导出结果待核对，请暂勿复制或重新导出。保留原目录和暂存文件。";
    case "expired":
      if (j.reason === "interrupted")
        return "后台在发布前停止。请重新核对版本和目标，再决定是否导出。";
      if (j.reason === "withdrawn") return "许可已变化。请核对读权后重新预览。";
      return "未能完成本次写入。请检查目标、空间和文件占用，重新预览后再决定。";
    case "cancelled":
      return "本次没有发布。以前导出的文件仍保留。";
    case "exported":
      return "本次发布时已核对两份文件。知年不读取输入法目录，无法判断实际部署状态。";
    case "queued":
    case "writing":
    case "staged":
    case "publishing":
      return "可关页，在「任务」里按签收号查看结果。请等发布完成后再取用文件。";
  }
}

/** 只显示原任务的结果。不同目标的记录不能借用当前目录名。 */
export function ExportReceipt({
  job,
  panel,
}: {
  /** 按签收号重新查询的原记录。 */ job: ExportJob;
  /** 本次核对的目标和当前暂停情况。 */ panel: ExportPanel;
}) {
  const dir = panel.target?.id === job.target ? panel.target : null;
  const verified = !!dir && panel.latest === job.id && !panel.blocked;
  return (
    <div className="ime-receipt" data-state={job.state}>
      <div className="row">
        <strong>第 {job.version} 版</strong>
        <span role="status" className="tag">
          {label(job)}
        </span>
      </div>
      <p>{hint(job)}</p>
      <p className="quiet">
        目标{dir ? "「" + dir.name + "」" : "（当前未挂载）"} · 选择号{" "}
        {job.target.slice(-10)}
      </p>
      <p>
        {job.state === "exported" ? "版本目录" : "签收号"} <code>{job.id}</code>
      </p>
      {job.state === "exported" && (
        <>
          <p>
            同一目录内应只有 <code>zhinian.dict.yaml</code> 和{" "}
            <code>zhinian_phrase.txt</code>。
          </p>
          {!verified && (
            <p className="ime-warning">
              这是历史回执，当前未重新核实这对文件。核清前请勿复制。
            </p>
          )}
          <details>
            <summary>手动部署、回退和撤下</summary>
            <ol>
              <li>
                先在独立副本核对现有方案、扩展词典和自定义短语。两表必须来自同一版本目录。遇到同名人工文件请停止。
              </li>
              <li>
                另行确认后，按知年的雾凇兼容说明添加独立词典和短语表，再手动部署和试打。切勿覆盖原配置。
              </li>
              <li>
                回退时在「词表」选择可读旧版，重新预览并导出整对。撤下时只移除本次挂载，再手动部署，保留学习记录。
              </li>
            </ol>
          </details>
        </>
      )}
    </div>
  );
}

const date = new Intl.DateTimeFormat("zh-CN", {
  dateStyle: "short",
  timeStyle: "short",
  hour12: false,
});

/** 只通过本次配对的清单找回签收。记录缺失时禁止自动改选另一个可取消对象。 */
export function ExportJobs({
  token,
  expire,
  selected,
  select,
  focus,
}: {
  /** 当前配对会话。 */ token: string;
  /** 会话失效后卸载任务页。 */ expire: () => void;
  /** 从消息或本次选择定位的签收号。 */ selected: string;
  /** 在当前历史项中只记录签收号。 */ select: (id: string) => void;
  /** 仅在任务页仍等待这次定位时聚焦。 */ focus: (
    node: HTMLHeadingElement | null,
  ) => void;
}) {
  const action = useAction(expire);
  const { data, error, refresh } = useExports(token, expire);
  // 默认打开第一项只固定本面板的展示，不能覆盖用户刚在任务页选定的记录。
  const [initial, setInitial] = useState("");
  const id = selected || initial;
  const current = id ? data?.jobs.find((j) => j.id === id) : data?.jobs[0];
  const heading = useRef<HTMLHeadingElement>(null);
  const [issue, setIssue] = useState("");
  useEffect(() => {
    if (!id && current) setInitial(current.id);
    if (data) focus(heading.current);
  }, [current, data, id, focus]);
  function cancel(j: ExportJob) {
    const grant = j.grant;
    if (!grant) return;
    select(j.id);
    setIssue("");
    action.submit(
      async (signal) => {
        const result = exportJob(
          await request(
            "/api/ime/exports/cancel",
            token,
            { id: j.id, grant },
            AbortSignal.any([signal, AbortSignal.timeout(12000)]),
          ),
        );
        if (
          result.id !== j.id ||
          result.target !== j.target ||
          result.version !== j.version ||
          result.grant
        )
          return invalid();
      },
      () => {
        refresh();
        messagesChanged();
      },
      (err) => {
        setIssue(feedback(err) + " 请按原编号核对是否已停止。");
        refresh();
      },
    );
  }
  return (
    <section className="panel ime-jobs" aria-labelledby="ime-task-heading">
      <div className="row spread">
        <h2 ref={heading} tabIndex={-1} id="ime-task-heading">
          词表导出
        </h2>
        <button onClick={refresh} disabled={action.pending}>
          刷新导出
        </button>
      </div>
      {issue && <p role="alert">{issue}</p>}
      {error ? (
        <p role="alert">{error}</p>
      ) : !data ? (
        <p role="status">正在核对签收…</p>
      ) : (
        <>
          {data.jobs.length > 0 && (
            <>
              <label htmlFor="ime-task-record">导出记录</label>
              <select
                id="ime-task-record"
                value={current?.id ?? ""}
                disabled={action.pending}
                onChange={(e) => {
                  setIssue("");
                  select(e.target.value);
                }}
              >
                {!current && (
                  <option value="" disabled>
                    原记录不可用
                  </option>
                )}
                {data.jobs.map((j) => (
                  <option key={j.id} value={j.id}>
                    第 {j.version} 版 · {date.format(new Date(j.created))} ·{" "}
                    {label(j)} · #{j.id.slice(-8)}
                  </option>
                ))}
              </select>
            </>
          )}
          {!current ? (
            <p>
              {id
                ? "暂时找不到原签收，请保留文件并核对本机记录。"
                : "暂无导出记录。可在「词表」中选择已保存版本并预览。"}
            </p>
          ) : (
            <>
              <ExportReceipt job={current} panel={data} />
              {current.grant && (
                <button
                  disabled={action.pending}
                  onClick={() => cancel(current)}
                >
                  取消本次导出
                </button>
              )}
            </>
          )}
        </>
      )}
    </section>
  );
}
