/** 手动归属与始终只归档分别确认。页面只传版本及范围类别，由后台核实真实归属。 */
import { useState } from "react";
import { sourceLabel, sourceScope } from "../permissions.ts";
import {
  categoryName,
  ruleKind,
  ruleNames,
  type Edit,
  type SampleRow,
  type SampleView,
} from "./samples.ts";

type Kind = keyof typeof ruleNames;

/** 名称相同的项目和会话也要能按来源与编号确认。 */
export function projectLabel(row: SampleRow) {
  const name = row.category.project || row.sourceProject;
  return name
    ? name + " · " + sourceLabel(row.ref) + " · #" + row.project.slice(0, 8)
    : "未归类";
}

function range(by: Kind, r: SampleRow) {
  const origin = sourceLabel(r.ref);
  switch (by) {
    case "source":
      return r.ref.source === "example" ? "全部内置样本" : "所有 ChatGPT 集合";
    case "collection":
      return origin;
    case "conversation":
      return (
        r.title + " · " + origin + " · #" + r.ref.id.slice(-8) + " 的全部版本"
      );
    case "manual":
      return r.category.project ? projectLabel(r) : "";
    case "project":
      return r.sourceId
        ? r.sourceProject + " · " + origin + " · #" + r.sourceId.slice(0, 8)
        : "";
    case "domain":
      return r.category.domain ? r.category.domain + " · 跨来源" : "";
  }
}

/** 后台受理决定后父组件会重查权限，销毁原分类和旧选择。 */
interface Updates {
  /** 只由明确操作触发，同一时刻只允许一个提交。 */
  save: (edit: Edit, notice: string) => void;
}

// 即使没有可读示例，也保留规则明确给出的来源和集合，不补猜名称。
function ruleLabel(r: SampleView["rules"][number]) {
  if (r.sample) return range(r.by, r.sample);
  if (r.by === "source")
    return r.source === "example" ? "全部内置样本" : "所有 ChatGPT 集合";
  if (r.by === "domain") return "跨来源 · 暂无可读示例";
  return sourceLabel(sourceScope(r.source, r.collection)) + " · 暂无可读示例";
}

/** 每条决定独立移除，未获读权的项目不补猜名字。 */
export function ActiveRules({
  rules,
  save,
}: Updates & {
  /** 本次查询有效的只归档规则。 */
  rules: SampleView["rules"];
}) {
  const [target, setTarget] = useState("");
  if (!rules.length) return null;
  return (
    <section className="panel sample-rules" aria-label="已设限制">
      <h3>始终只归档 · {rules.length} 条限制</h3>
      <ul>
        {rules.map((r) => (
          <li key={r.id}>
            <div className="row spread">
              <div>
                <strong>{ruleNames[r.by]}</strong>
                {" · "}
                <bdi>{ruleLabel(r)}</bdi>
                <small>
                  直接匹配 {r.matches} 个可读版本 · 决定 #{r.id.slice(-8)}
                </small>
              </div>
              <button
                aria-expanded={target === r.id}
                onClick={() => setTarget(target === r.id ? "" : r.id)}
              >
                {target === r.id ? "取消移除" : "移除限制"}
              </button>
            </div>
            {target === r.id && (
              <div className="sample-confirm">
                <p>只移除这一条限制。其他规则仍然有效，会话不会自动入选。</p>
                <code>{r.id}</code>
                <button
                  onClick={() =>
                    save(
                      { kind: "remove", grant: r.id },
                      "已移除这条限制。需要时可重新选样。",
                    )
                  }
                >
                  确认移除
                </button>
              </div>
            )}
          </li>
        ))}
      </ul>
    </section>
  );
}

/** 当前查看的版本。手动分类作用于整个会话。 */
interface DetailsProps extends Updates {
  /** 获准查看并由页面选中的版本。 */
  row: SampleRow;
  /** 返回会话清单定位原文，放弃临时选样。 */
  original: (id: string) => void;
}

/** 使用已保存的项目和领域设限。编辑未提交时不能拿草稿创建持久规则。 */
export function SampleDecisions({ row, save, original }: DetailsProps) {
  const [project, setProject] = useState(row.category.project);
  const [domain, setDomain] = useState(row.category.domain);
  const [by, setBy] = useState<Kind>("conversation");
  const [confirm, setConfirm] = useState(false);
  const dirty =
    project !== row.category.project || domain !== row.category.domain;
  const valid = categoryName(project) && categoryName(domain);
  const label = range(by, row);
  return (
    <aside className="panel sample-details" aria-label="当前会话归属">
      <div className="row spread">
        <h3 tabIndex={-1} id="sample-detail">
          会话归属
        </h3>
        <button className="quiet" onClick={() => original(row.id)}>
          查看原文
        </button>
      </div>
      <strong>
        <bdi>{row.title}</bdi>
      </strong>
      <small>
        {sourceLabel(row.ref)} · 版本 #{row.ref.version.slice(0, 8)}
      </small>
      <p>
        来源项目　<bdi>{row.sourceProject || "未归类"}</bdi>
        {row.sourceId && " · #" + row.sourceId.slice(0, 8)}
      </p>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (dirty && valid && !confirm)
            save(
              { kind: "category", id: row.id, project, domain },
              project || domain
                ? "已保存本地归属。原文与来源项目保持不变。"
                : "已撤去手动归属，恢复按来源项目圈选。",
            );
        }}
      >
        <label>
          本地项目
          <input
            disabled={confirm}
            value={project}
            onChange={(e) => setProject(e.target.value)}
            placeholder="留空沿用来源项目"
          />
        </label>
        <label>
          领域
          <input
            disabled={confirm}
            value={domain}
            onChange={(e) => setDomain(e.target.value)}
            placeholder="跨来源，如工程实践"
          />
        </label>
        <small>适用于同会话全部版本。留空并保存可撤去对应归属。</small>
        {!valid && (
          <p role="alert">每项限 128 字，请移除首尾空格或不可见字符。</p>
        )}
        <div className="row">
          <button type="submit" disabled={!dirty || !valid || confirm}>
            保存归属
          </button>
          {dirty && (
            <button
              type="button"
              className="quiet"
              onClick={() => {
                setProject(row.category.project);
                setDomain(row.category.domain);
              }}
            >
              放弃更改
            </button>
          )}
        </div>
      </form>
      <h3>始终只归档</h3>
      <p>匹配的会话不参与模型筛选或提炼，仍可在本机阅读。</p>
      <label>
        限制范围
        <select
          value={by}
          disabled={confirm || dirty}
          onChange={(e) => setBy(ruleKind(e.target.value))}
        >
          {Object.keys(ruleNames)
            .map(ruleKind)
            .filter((k) => range(k, row))
            .map((k) => (
              <option key={k} value={k}>
                {ruleNames[k]}
              </option>
            ))}
        </select>
      </label>
      {dirty && <small>请先保存归属或放弃更改。</small>}
      <button
        disabled={dirty || !label}
        aria-expanded={confirm}
        onClick={() => setConfirm(!confirm)}
      >
        {confirm ? "取消设限" : "设为只归档"}
      </button>
      {confirm && (
        <div className="sample-confirm">
          <p>
            对<bdi>「{label}」</bdi>的现有及后续会话持续生效。
          </p>
          {(by === "domain" || by === "project") && (
            <p>无法排除匹配的会话也会暂停选样，包括归属不明的版本。</p>
          )}
          <button
            className="primary"
            onClick={() =>
              save(
                { kind: "restrict", id: row.id, by },
                "已设为始终只归档，相关会话已移出本批。",
              )
            }
          >
            确认设限
          </button>
        </div>
      )}
    </aside>
  );
}
