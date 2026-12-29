/** 用户主动请求推荐才替换原选择。范围编辑期间保留已核对的清单，提示尚未应用的条件。 */
import { useState } from "react";
import { instant } from "../api.ts";
import { choiceText } from "./topics.ts";
import { projectLabel } from "./SampleDecisions.tsx";
import type { SampleQuery, SampleView } from "./samples.ts";

/** 只处理一次修订下的本机候选，查询由最外层串行发送。 */
interface ControlsProps {
  /** 新请求尚未核实，暂时不展示上一次的成功提示。 */
  busy: boolean;
  /** 当前生效范围。 */
  query: SampleQuery;
  /** 权限核对后的原始版本和本批清单。 */
  view: SampleView;
  /** 提交推荐、清空或原样核对，不触发模型调用。 */
  load: (q: SampleQuery) => void;
}

function controls(q: SampleQuery) {
  const { count, after, before, priority, keyword, project, conversation } = q;
  return { count, after, before, priority, keyword, project, conversation };
}

/** 按项目指纹和会话编号圈选，标题、名称和时间都不作为版本身份。 */
export function SampleControls({ query, view, load, busy }: ControlsProps) {
  const [draft, setDraft] = useState(() => controls(query));
  const dirty = JSON.stringify(draft) !== JSON.stringify(controls(query));
  const projects = new Map<string, string>(),
    conversations = new Map<string, string>(),
    domains = new Set<string>();
  for (const r of view.rows) {
    if (r.project) projects.set(r.project, projectLabel(r));
    conversations.set(r.ref.id, r.title + " · #" + r.ref.id.slice(-8));
    if (r.category.domain) domains.add(r.category.domain);
  }
  const selection = view.items.map(({ id, level }) => ({ id, level }));
  const summaries = selection.filter((p) => p.level === 2).length;
  const valid =
    Number.isInteger(draft.count) &&
    draft.count > 0 &&
    draft.count <= 1000 &&
    (!draft.after || instant(draft.after + "T00:00:00Z")) &&
    (!draft.before || instant(draft.before + "T00:00:00Z")) &&
    (!draft.before || draft.before >= draft.after) &&
    !/\p{Cc}/u.test(draft.keyword) &&
    draft.keyword === draft.keyword.trim() &&
    [...draft.keyword].length <= 128;
  return (
    <section className="panel sample-controls" aria-label="本批目标">
      <div className="row spread">
        <div className="row" aria-live="polite">
          <h2>已选 {selection.length} 条</h2>
          <span>会话摘要 {summaries}</span>
          <span>主题建议 {selection.length - summaries}</span>
        </div>
        <div className="row">
          <label className="sample-count">
            推荐数
            <input
              type="number"
              min="1"
              max="1000"
              step="1"
              value={draft.count || ""}
              onChange={(e) =>
                setDraft({ ...draft, count: Number(e.target.value) })
              }
            />
          </label>
          <button
            disabled={!valid || !view.rows.length}
            onClick={() =>
              load({
                ...query,
                ...draft,
                mode: "recommend",
                selected: [],
                check: "",
              })
            }
          >
            推荐样本
          </button>
          <button
            className="primary"
            disabled={!selection.length || dirty || view.checked}
            onClick={() =>
              load({
                ...query,
                mode: "manual",
                selected: selection,
                check: view.digest,
              })
            }
          >
            核对本批
          </button>
        </div>
      </div>
      <div className="sample-summary">
        {view.digest ? (
          <>
            <code aria-label="本批摘要" title={view.digest}>
              {view.digest}
            </code>
            <button
              className="quiet"
              onClick={() =>
                load({ ...query, mode: "manual", selected: [], check: "" })
              }
            >
              清空本批
            </button>
          </>
        ) : (
          <p>可直接调整目标层级，也可先推荐。推荐会替换当前选择。</p>
        )}
      </div>
      {view.checked && !dirty && !busy && (
        <p className="sample-checked" role="status">
          本批范围已核对。只固定了版本和目标，尚未报价或外发。
        </p>
      )}
      {view.items.length > 0 && (
        <details>
          <summary>核对清单（{view.items.length}）</summary>
          <ol>
            {view.rows
              .filter((r) => r.level > 1)
              .map((r) => (
                <li key={r.id}>
                  <bdi>{r.title}</bdi> ·{" "}
                  {r.level === 2 ? "会话摘要" : "主题建议"} · 版本 #
                  {r.ref.version.slice(0, 8)}
                </li>
              ))}
          </ol>
        </details>
      )}
      <details className="sample-scope">
        <summary>圈选与排序</summary>
        <div className="sample-fields">
          <label>
            会话
            <select
              value={draft.conversation}
              onChange={(e) =>
                setDraft({ ...draft, conversation: e.target.value })
              }
            >
              <option value="">全部可读会话</option>
              {[...conversations].map(([id, name]) => (
                <option key={id} value={id}>
                  {choiceText(name)}
                </option>
              ))}
            </select>
          </label>
          <label>
            按项目圈选
            <select
              value={draft.project}
              onChange={(e) => setDraft({ ...draft, project: e.target.value })}
            >
              <option value="">全部项目</option>
              {[...projects].map(([id, name]) => (
                <option key={id} value={id}>
                  {choiceText(name)}
                </option>
              ))}
            </select>
          </label>
          <label>
            优先领域
            <select
              value={draft.priority}
              onChange={(e) => setDraft({ ...draft, priority: e.target.value })}
            >
              <option value="">无偏好</option>
              {[...domains].map((d) => (
                <option key={d} value={d}>
                  {choiceText(d)}
                </option>
              ))}
            </select>
          </label>
          <label>
            开始日期
            <input
              type="date"
              max="9999-12-31"
              value={draft.after}
              onChange={(e) => setDraft({ ...draft, after: e.target.value })}
            />
          </label>
          <label>
            结束日期
            <input
              type="date"
              max="9999-12-31"
              value={draft.before}
              onChange={(e) => setDraft({ ...draft, before: e.target.value })}
            />
          </label>
          <label>
            优先关键词
            <input
              type="search"
              value={draft.keyword}
              onChange={(e) => setDraft({ ...draft, keyword: e.target.value })}
              placeholder="标题或选定路径"
            />
          </label>
        </div>
        <p>
          日期含首尾两天，时间不明时不参与日期圈选。先排除限制，再看优先领域、关键词、标题、时间和字数。每个会话最多选一个版本。
        </p>
        <button
          className="quiet"
          onClick={() =>
            setDraft({
              count: 5,
              after: "",
              before: "",
              priority: "",
              keyword: "",
              project: "",
              conversation: "",
            })
          }
        >
          重置推荐条件
        </button>
      </details>
      {!valid ? (
        <p role="alert">
          请核对推荐数（1 至
          1000）和日期（四位年，起始日不能晚于结束日）。关键词限 128
          字，不含控制字符或首尾空格。
          <button className="quiet" onClick={() => setDraft(controls(query))}>
            撤回条件更改
          </button>
        </p>
      ) : (
        dirty && (
          <p role="status">
            条件待应用。请点击“推荐样本”替换清单，或
            <button className="quiet" onClick={() => setDraft(controls(query))}>
              撤回条件更改
            </button>
          </p>
        )
      )}
      {view.digest && <small>重新推荐会替换本批选择，临时排除仍然有效。</small>}
    </section>
  );
}
