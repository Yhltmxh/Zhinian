/** 词条任务只轮询进度和用量。候选须由用户在词表里按原任务另行接手。 */
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import { useAction } from "../action.ts";
import { feedback, invalid, Rejected, request, requestKey } from "../api.ts";
import { useVisibleQuery } from "../useVisibleQuery.ts";
import { CandidatePane } from "../ime/CandidatePane.tsx";
import { allowed } from "../ime/notes.ts";
import type { DraftActions } from "../ime/review.ts";
import type { ReviewScope } from "../ime/useReview.ts";
import { modelJob, modelJobs, progress } from "./jobs.ts";
import { refusalText } from "./jobs.ts";
import { Usage, ReceiptIDs } from "./Usage.tsx";
import { resumeReview } from "./resume.ts";

type Panel = ReturnType<typeof modelJobs>;
type Job = ReturnType<typeof modelJob>;

type Opened = Awaited<ReturnType<typeof resumeReview>>;

function active(job: Job) {
  return job.state === "queued" || job.state === "running";
}
const source = {
  path: "/api/ime/model-jobs",
  parse: modelJobs,
  channel: "zhinian-permissions",
  interval: (v: Panel | null) =>
    v?.jobs.some(active)
      ? 800
      : v?.simulation === false && !v.live
        ? 60000
        : 4000,
  timeout: "核对词条任务超时，已撤下之前的进度。",
};

function Details({
  job,
  entry,
}: {
  job: Job;
  entry: Panel["usage"]["tasks"][number] | undefined;
}) {
  return (
    <details>
      <summary>任务与尝试编号</summary>
      <dl>
        <dt>任务</dt>
        <dd>{job.id}</dd>
        <dt>派发许可</dt>
        <dd>{job.approval}</dd>
        {entry && (
          <>
            <dt>尝试</dt>
            <dd>{entry.attempt}</dd>
            <dt>开始</dt>
            <dd>
              {new Date(entry.started).toLocaleString("zh-CN", {
                hour12: false,
              })}
            </dd>
          </>
        )}
      </dl>
      {entry && <ReceiptIDs entry={entry} />}
    </details>
  );
}

/** 两页共用任务进度，只在词表附带草稿和当前阅读许可。 */
interface Props {
  /** 只在当前配对页有效。 */ token: string;
  /** 会话失效时卸载整个工作台。 */ expire: () => void;
  /** 只有词表页可以按当前读权和编辑版接手，任务页不拿候选。 */ editor?: Pick<
    ReviewScope,
    "access" | "list"
  > & {
    /** 复用当前词表草稿，未打开时只允许查阅和审阅。 */ draft: DraftActions | null;
  };
}

/** 只预览实例或没有签收记录时不展示。刷新和取消都不能授权再次派发。 */
export function ModelJobs({ token, expire, editor }: Props) {
  const { data, error, refresh } = useVisibleQuery(token, expire, source);
  const action = useAction(expire);
  const [opened, setOpened] = useState<Opened | null>(null);
  const [notice, setNotice] = useState("");
  const status = editor?.access.status;
  const selected = opened?.initial.query.task;
  const refreshPermissions = editor?.access.refresh;
  // 权限轮询可能晚于任务清单。已看见更高修订就让旧 watch 立即失效，不能接收撤权前的在途材料。
  const outdated = !!(
    data &&
    status &&
    (data.head.identity !== status.head.identity ||
      data.head.revision > status.head.revision)
  );
  useLayoutEffect(() => {
    if (outdated) refreshPermissions?.();
  }, [outdated, refreshPermissions]);
  const current = data?.jobs.find((j) => j.id === selected);
  const available = !!(
    data &&
    status &&
    editor?.list &&
    !outdated &&
    (!opened || (current?.state === "waiting_review" && !current.cancelled))
  );
  // 进度、阅读或对照清单中断时，连同首次接手、手工复核等在途操作一起失效。
  // 旧回执不能跨过中断解除遮挡，重新核实原件后才使用新的观察起点。
  const generation = useRef(0);
  useLayoutEffect(() => {
    if (!available) generation.current++;
  }, [available]);
  const observe = editor?.access.watch;
  const watch = useCallback<ReviewScope["access"]["watch"]>(() => {
    const start = generation.current;
    const valid = observe?.();
    return (checked, id) =>
      start === generation.current && !!valid?.(checked, id);
  }, [observe]);
  const trigger = useRef<HTMLButtonElement | null>(null);
  const granted = !!(
    opened &&
    status &&
    allowed(opened.selection.selection, status)
  );
  // 切页和授权回执会短暂清空清单，只隐藏内容。已确知失权则丢弃本页改码。
  useEffect(() => {
    if (opened && status && !granted) {
      setOpened(null);
      setNotice("原件或词条用途许可已失效，已撤下本批建议。");
    }
  }, [opened, status, granted]);

  function open(job: Job, button: HTMLButtonElement) {
    const list = editor?.list;
    if (!editor || !status || !list || !available) return;
    trigger.current = button;
    const valid = watch();
    setNotice("");
    action.submit(
      (signal) =>
        resumeReview(
          token,
          job.id,
          data?.live === true,
          status,
          list,
          valid,
          AbortSignal.any([signal, AbortSignal.timeout(8000)]),
        ),
      setOpened,
      (err) => {
        setNotice(feedback(err));
        editor.access.refresh();
        refresh();
      },
    );
  }
  function cancel(job: Job) {
    setNotice("");
    action.submit(
      async (signal) => {
        const value = modelJob(
          await request(
            "/api/ime/model-cancel",
            token,
            {
              job: job.id,
              expectedRevision: job.revision,
              all: true,
              requestKey: requestKey(),
            },
            AbortSignal.any([signal, AbortSignal.timeout(8000)]),
          ),
        );
        if (
          value.id !== job.id ||
          value.model !== job.model ||
          value.custom !== job.custom ||
          !value.cancelled ||
          value.revision <= job.revision
        )
          return invalid();
        return value;
      },
      () => {
        if (job.state === "waiting_review") {
          setOpened(null);
          setNotice("已拒绝保存，后台将清除暂存回答。原请求的用量仍可核对。");
        } else setNotice("已请求取消。若已接管，仍会按原尝试核对送达与用量。");
        refresh();
      },
      (err) => {
        setNotice(
          err instanceof Rejected
            ? feedback(err)
            : "未收到有效取消回执，未自动重发。请核对最新进度。",
        );
        refresh();
      },
    );
  }
  if (!data?.jobs.length && !opened && !notice && !error) return null;
  // 权限刷新时保留审阅组件及未提交的改码，但隐藏正文。无清单时不能推断本次是否外发。
  const title = !data
    ? "词条任务"
    : data.live
      ? "模型词条任务"
      : "离线词条任务";
  const byJob = new Map(data?.usage.tasks.map((t) => [t.job, t]));
  return (
    <section className="panel model-jobs" aria-label={title}>
      <div className="row spread">
        <h2>{title}</h2>
        {data && (
          <span className="tag">
            {data.live ? "正式请求 · 按回执核对" : "离线验证 · 合成回答"}
          </span>
        )}
      </div>
      {data ? (
        <p>
          {data.live
            ? "仅按本机回执统计 Token。缺失不代表免费，费用请到平台核对。"
            : "仅统计模拟 Token，未连接模型服务。"}
          <a href="#settings">到设置核对或撤销派发许可</a>
        </p>
      ) : (
        !error && <p role="status">正在核对任务…</p>
      )}
      {error && <p role="alert">{error}</p>}
      {notice && <p role="status">{notice}</p>}
      {data &&
        (data.gap ? (
          <p role="alert">
            任务和尝试记录不一致，已暂停显示用量。请核对本机存储，勿重复提交。
          </p>
        ) : (
          <div className="model-summary">
            <strong>
              本机合计 · <Usage value={data.usage.all} />
            </strong>
            {data.usage.models.map((m) => (
              <div key={m.model}>
                <bdi>{m.model}</bdi> · {m.totals.count} 次 ·{" "}
                <Usage value={m.totals} />
              </div>
            ))}
          </div>
        ))}
      {data?.jobs.map((j) => {
        const entry = byJob.get(j.id);
        return (
          <article key={j.id}>
            <div className="row spread">
              <h3>
                #{j.id.slice(-8)} ·{" "}
                {j.state === "invalid" && entry?.reason
                  ? "未保存本批建议"
                  : progress[j.state]}
              </h3>
              <small>
                修订 {j.revision} ·{" "}
                {new Date(j.created).toLocaleString("zh-CN", { hour12: false })}
              </small>
            </div>
            <p>
              <bdi>{j.model}</bdi> · 许可 #{j.approval.slice(-8)}{" "}
              {j.cancelled && j.state !== "cancelled" && " · 已请求取消"}
            </p>
            {entry && <Usage value={entry.totals} />}
            {entry?.reason && <p>{refusalText(entry.reason, data.live)}</p>}
            {entry?.requestNumber && (
              <small>本机请求号 {entry.requestNumber}</small>
            )}
            <div className="row spread">
              <Details job={j} entry={entry} />
              {active(j) && !j.cancelled && (
                <button
                  type="button"
                  className="stop"
                  disabled={action.pending}
                  onClick={() => cancel(j)}
                >
                  {data.live ? "取消本次任务" : "取消离线任务"}
                </button>
              )}
              {j.state === "waiting_review" &&
                !j.cancelled &&
                (editor ? (
                  <button
                    type="button"
                    disabled={
                      action.pending ||
                      !status ||
                      !editor.list ||
                      outdated ||
                      !!opened
                    }
                    onClick={(e) => open(j, e.currentTarget)}
                  >
                    接手审阅
                  </button>
                ) : (
                  <a href="#ime">到词表接手</a>
                ))}
            </div>
          </article>
        );
      })}
      {opened && editor && (
        <div className="model-review">
          <div className="row spread">
            <strong>审阅任务 #{selected?.slice(-8)}</strong>
            <button
              type="button"
              onClick={() => {
                setOpened(null);
                requestAnimationFrame(() => trigger.current?.focus());
              }}
            >
              收起审阅
            </button>
          </div>
          {!editor.draft && <p>如需加入草稿，请先打开下方的当前版本。</p>}
          <CandidatePane
            {...editor}
            {...opened}
            access={{ ...editor.access, watch }}
            token={token}
            expire={expire}
            decline={
              current && !current.cancelled ? () => cancel(current) : undefined
            }
            declining={action.pending}
            visible={granted && available}
            recheck={editor.access.refresh}
          />
        </div>
      )}
    </section>
  );
}
