/** 本机查词按当前版本重新取数。当前页暂存核对号和待恢复的本句与改值，不写入会话历史或浏览器存储。 */
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { editDetail } from "./work.ts";
import { invalid, record, request } from "../api.ts";
import { digest, type Head } from "../permissions.ts";
import { useVisibleQuery } from "../useVisibleQuery.ts";
import { conflictName } from "../ime/candidates.ts";
import { Difference } from "../ime/Comparison.tsx";
import { sameHead } from "../ime/versions.ts";
import {
  dictionary,
  uniqueFocus,
  follows,
  hintFocus,
  type IntentFocus,
} from "./dictionary.ts";

type Answer = ReturnType<typeof dictionary>;
type LookupMode = "" | "query" | "original" | "maintenance";
type Lookup = {
  /** 要求澄清时保留本页输入。 */ status: string;
  /** 仅供当前页在明确恢复待审时按同一要求再次核对。 */ repeat: {
    /** 本人输入。 */ question: string;
    /** 本人选择的意图任务，直接输入时为空。 */ hint: string;
    /** 恢复待审后仍须区分确认建议与本机核对原句。 */ mode: LookupMode;
  } | null;
  /** 只在本机保留本次预填修改，重读时重新核对操作种类。 */ change: Answer["change"];
  /** 此次刚保存的回执供「现在呢」核对。 */ after: string;
  /** 绑定同一次对话。 */ session: string;
  /** 签发时的授权修订。 */ head: Head;
  /** 用不含可读原文的临时号查询。 */ check: string;
};

/** 只向本机提交一条查询。确认建议和澄清后核对原句均只引用原任务，正文由后台按权重读。 */
export async function lookup(
  token: string,
  signal: AbortSignal,
  session: string,
  head: Head,
  question: string,
  focus: string,
  hint: string,
  mode: LookupMode,
  current: () => boolean,
  after = "",
  selected = "",
  previous = "",
): Promise<Lookup> {
  const intake = await request(
    "/api/chat/local",
    token,
    { session, head },
    signal,
  );
  if (!digest(intake) || !current()) return invalid();
  const recall =
    after && /^(?:现在呢|我的词典现在怎么样)[？?。！!]*$/u.test(question.trim())
      ? after
      : "";
  // 确认改码建议时后台已核实指代。澄清后仍按直接输入判断，不能把焦点附到点名查找。
  const withFocus =
    mode === "maintenance" ||
    (!!hint && mode !== "original") ||
    follows(question, mode === "query");
  const q = {
    ...(hint ? { hint } : { text: question }),
    ...(mode ? { mode } : {}),
    ...(recall ? { after: recall } : {}),
    ...(withFocus && focus ? { focus } : {}),
    ...(selected ? { selected } : {}),
    ...(previous ? { previous } : {}),
  };
  const value = dictionary(
    await request(
      "/api/chat/dictionary",
      token,
      { session, intake, ...q },
      signal,
    ),
    session,
    head,
  );
  if (value.intake !== intake) return invalid();
  return {
    session,
    head,
    check: value.check,
    status: value.status,
    change: value.change,
    repeat: value.change ? { question, hint, mode } : null,
    after: recall,
  };
}

/** 撤权、换页或核对失败时，没有可供后续引用的内容。 */
export function useLookup(
  token: string,
  expire: () => void,
  session: string,
  head: Head | undefined,
) {
  const [query, show] = useState<Lookup | null>(null);
  const [chosen, select] = useState("");
  // 只保留紧邻澄清前的只读核对号和选择。用户要求返回时重查，不缓存结果正文或拟改项。
  const [prior, remember] = useState<{ query: Lookup; focus: string } | null>(
    null,
  );
  const generation = useRef(0);
  const saved = useRef<IntentFocus | null>(null);
  useEffect(() => {
    function clear() {
      generation.current++;
      saved.current = null;
      remember(null);
    }
    document.addEventListener("visibilitychange", clear);
    return () => document.removeEventListener("visibilitychange", clear);
  }, []);
  const source = useMemo(
    () => ({
      path: "/api/chat/recheck",
      lookup: { session, check: query?.check ?? "" },
      parse: (raw: unknown) => {
        if (!query) return invalid();
        const v = dictionary(raw, session, query.head);
        if (
          v.check !== query.check ||
          v.change?.action !== query.change?.action ||
          v.change?.kind !== query.change?.kind
        )
          return invalid();
        let proposal = null;
        if (record(raw) && "proposal" in raw) {
          const p = raw.proposal;
          if (!record(p) || !digest(p.id) || !query.change) return invalid();
          proposal = editDetail(p, { session, id: p.id, revision: 1 });
          if (
            !proposal.change ||
            !sameHead(proposal.head, query.head) ||
            proposal.base !== v.version ||
            proposal.change.action !== query.change.action ||
            (query.change.code &&
              proposal.change.after.code !== query.change.code) ||
            (query.change.text &&
              proposal.change.after.text !== query.change.text)
          )
            return invalid();
        }
        return { ...v, change: query.change, proposal };
      },
      channel: "zhinian-permissions",
      interval: 3000,
      timeout: "核对超时，请重新查询。",
    }),
    [query, session],
  );
  const active =
    !!query &&
    query.session === session &&
    head?.identity === query.head.identity &&
    head.revision <= query.head.revision;
  const { data, error } = useVisibleQuery(token, expire, source, active);
  const focus = data
    ? [...data.entries, ...data.candidates].some((x) => x.ref === chosen)
      ? chosen
      : uniqueFocus(data)
    : "";
  // 查询、恢复审阅和复查新版会交错返回。只让最后一次主动请求改变焦点。
  function begin() {
    saved.current = null;
    remember(null);
    const revision = ++generation.current;
    select("");
    show(null);
    return (next: Lookup) => {
      if (revision !== generation.current || document.hidden) return false;
      if (
        next.status === "clarify" &&
        query &&
        focus &&
        !query.change &&
        query.session === next.session &&
        sameHead(query.head, next.head)
      )
        remember({ query, focus });
      show(next);
      return true;
    };
  }
  function choose(value: string) {
    generation.current++;
    saved.current = null;
    remember(null);
    select(value);
  }
  // 预览会推进许可修订，先收起查询正文。返回编辑时只有尚未签收的指向能接续，
  // 后一次预览不能延长它的期限。签收后只认原任务，词条和候选都须在后台重新核实。
  function capture(read: string) {
    const match = { job: "", session, read, generation: generation.current };
    const prior = saved.current;
    // 首版未保存时仍可能已有单独获准阅读的待审候选。
    const ref = data
      ? data.status === "ok" || data.status === "absent"
        ? focus
        : ""
      : hintFocus(prior, match);
    const until = !data && prior ? prior.expires : Infinity;
    return (expires: number) => {
      if (match.generation !== generation.current || document.hidden)
        return null;
      remember(null);
      show(null);
      select("");
      if (!ref) {
        saved.current = null;
        return null;
      }
      const held = { ...match, expires: Math.min(expires, until), focus: ref };
      saved.current = held;
      return (job: string) => {
        if (saved.current === held && !document.hidden)
          saved.current = { ...held, job };
      };
    };
  }
  return {
    begin,
    capture,
    // 切换核对号后先隐藏旧结果，只有后台确认原版本、许可和目标仍一致才能再次选中。
    returnToLookup:
      prior && data?.status === "clarify"
        ? () => {
            choose(prior.focus);
            show(prior.query);
          }
        : null,
    forHint: (job: string, read: string) =>
      focus ||
      hintFocus(saved.current, {
        job,
        session,
        read,
        generation: generation.current,
      }),
    needsFocus: (text: string, literal = false) =>
      !!data &&
      !focus &&
      data.entries.length + data.candidates.length > 1 &&
      follows(text, literal),
    // 在结果重查完成前，上一条的指向与待补值均不能用于判断下一条的外发范围。
    checking: active && !data && !error,
    query: data ? query : null,
    focus,
    choose,
    data,
    error: query && !active ? "权限已变化，请重新查询。" : error,
  };
}

const labels = {
  pending: "待审",
  held: "暂缓",
  adopted: "已采用",
  rejected: "已拒绝",
};
function kind(k: string) {
  return k === "phrase" ? "快捷短语" : "个人词";
}

function status(v: Answer) {
  switch (v.status) {
    case "absent":
      return "尚未保存词典。";
    case "unreadable":
      return "缺少相应版本读权。请先到词表页允许读取。";
    case "restricted":
      return "原件或授权已变化，暂时无法核实。";
    case "missing_version":
      return "尚未保存指定的版本。";
    case "no_match":
      return "当前版本和可核实的建议中没有匹配项。";
    case "partial":
      return "在可读范围内没有找到，其他来源暂时无法核实。";
    case "clarify":
      if (v.action === "focus")
        return "请明确对象。先在本机查词，选定词条或建议后再核对原句。";
      return "请明确对象或操作。例如「查找 知年评估」「查看暂缓」「比较第 1 版和第 2 版」。";
  }
  if (v.action === "find" && !v.entries.length) return "当前版本未收录。";
  if (v.action === "conflicts" && !v.conflicts.length && !v.candidates.length)
    return "可核实范围内没有发现冲突。";
  if (
    ["entries", "focus", "candidates", "pending", "held", "rejected"].includes(
      v.action,
    ) &&
    !v.candidates.length &&
    !v.entries.length
  )
    return "可核实范围内暂无相应条目。";
  return "";
}

/** 只展示当前可核实的词表、建议和导出事实。单独标记历史对照与人工决定。 */
export function LookupResult({
  answer: v,
  compact = false,
  focus,
  choose,
  children,
}: {
  /** 连续对话已说明本轮来源，多条或结果不全时须选定。 */ compact?: boolean;
  /** 只对本次已核对的条目提供审阅操作。 */ children?: ReactNode;
  /** 逐次重读的结果。 */ answer: Answer;
  /** 已核实的唯一目标或用户指定的目标。 */ focus: string;
  /** 在本次结果中明示指代。 */ choose: (id: string) => void;
}) {
  const c = v.counts;
  const multiple = v.entries.length + v.candidates.length > 1;
  const savedRow = compact && v.action === "summary" && v.entries.length === 1;
  function pick(ref: string) {
    if (compact && !multiple && !v.partial) return null;
    return (
      <button aria-pressed={focus === ref} onClick={() => choose(ref)}>
        {focus === ref ? "已指向此条" : "选定此条"}
      </button>
    );
  }
  return (
    <section className="panel chat-lookup" aria-label="词典查询结果">
      <div className="row spread">
        <h2>本机词典{v.version > 0 ? " · 第 " + v.version + " 版" : ""}</h2>
        {!compact && <span className="tag">本机核对 · 未调用模型</span>}
      </div>
      {status(v) && <p role="status">{status(v)}</p>}
      {v.partial && (
        <p>仅显示可核实部分。无法读取的批次、出处或对照版未计入相应结果。</p>
      )}
      {!savedRow && v.action === "summary" && c && (
        <>
          <p>
            个人词 {c.words} 条，快捷短语 {c.phrases} 条。已排除个人词{" "}
            {c.excludedWords} 条，快捷短语 {c.excludedPhrases} 条。
          </p>
          <p>
            {v.partial ? "可见建议小计" : "建议"} · 待审 {c.pending} · 暂缓{" "}
            {c.held} · 拒绝 {c.rejected} · 采用 {c.adopted}
          </p>
        </>
      )}
      {!savedRow && v.exportStatus && (
        <p>
          {v.lastExport
            ? "当前独立目标最近成功导出第 " + v.lastExport + " 版"
            : v.exportStatus === "unavailable"
              ? "尚未指定独立导出目标"
              : "当前目标没有可核实的成功导出"}
          ，实际部署未知。{v.exportStatus === "review" && "另有导出待核对。"}
        </p>
      )}
      {v.diff && (
        <>
          <h3>
            第 {v.from} 版到第 {v.to} 版 · 选用行
          </h3>
          <Difference changes={v.diff} />
        </>
      )}
      {multiple && !focus && <p>有多条记录，追问前请先选定一条。</p>}
      {v.entries.map((r, i) => (
        <article key={r.ref}>
          <h3>
            {v.action === "conflicts" ? "第 " + (i + 1) + " 行 · " : ""}
            {kind(r.kind)} · <bdi>{r.text}</bdi> <code>{r.code}</code>
          </h3>
          <p>
            {r.selected ? "已收录" : "已排除，仍在本版"} ·{" "}
            {r.origin ? (
              <>
                原建议 #{r.origin.id.slice(-8)} 第 {r.origin.item} 项 ·{" "}
                <bdi>{r.origin.source}</bdi> · <bdi>{r.origin.text}</bdi>{" "}
                <code>{r.origin.code}</code>
              </>
            ) : (
              "手填"
            )}
          </p>
          {pick(r.ref)}
        </article>
      ))}
      {v.conflicts.map((x) => (
        <p key={[x.line, x.related, x.reason].join("-")}>
          第 {x.line} 行与第 {x.related} 行 · {conflictName(x)}
        </p>
      ))}
      {v.candidates.map((x) => (
        <article key={x.ref}>
          <h3>
            {labels[x.state]} · {kind(x.kind)} · <bdi>{x.text}</bdi>{" "}
            <code>{x.original || "缺码"}</code>
          </h3>
          <p>
            {x.mode === "live"
              ? "模型建议"
              : x.mode === "local"
                ? "本地挑词"
                : "离线模拟建议"}{" "}
            #{x.batch.slice(-8)} 第 {x.item} 项 · 出自字段 {x.field}「
            <bdi>{x.source}</bdi>」
            {x.version ? " · 第 " + x.version + " 版采用" : ""}
          </p>
          {x.polyphonic && <p>请核对多音字「{x.polyphonic}」</p>}
          {x.relations.map((r, i) => (
            <p key={i}>
              {r.candidate
                ? "同批建议"
                : "首次批准保存建议时对照第 " + x.against + " 版"}{" "}
              · {conflictName(r)} · <bdi>{r.text}</bdi> <code>{r.code}</code>
            </p>
          ))}
          {x.state === "held" && <p>没有记录暂缓理由。历史冲突仅供核对。</p>}
          {pick(x.ref)}
        </article>
      ))}
      {children}{" "}
    </section>
  );
}
