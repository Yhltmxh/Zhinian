/** 一个输入框中的词典操作。外发由日常发送入口决定，本模块只按签收号重查本机事实。 */
import { useEffect, useEffectEvent, useMemo, useState } from "react";
import { feedback, Rejected } from "../api.ts";
import type { useAction } from "../action.ts";
import { decision, type Head } from "../permissions.ts";
import { useVisibleQuery } from "../useVisibleQuery.ts";
import { sameHead } from "../ime/versions.ts";
import { lookup, LookupResult, useLookup } from "./Lookup.tsx";
import { startConversation, type View, type Turn } from "./send.ts";
import { editDetail, changeWork, workList, type Target } from "./work.ts";
import { prepareWork, saveWork, reviewChoice } from "./work-actions.ts";
import {
  messageScope,
  ordinal,
  decideMaintenance,
  readDictionaryVersion,
} from "./maintenance-actions.ts";
import { ChangeCard } from "./ChangeCard.tsx";

interface Options {
  /** 当前配对，只用于本机请求。 */ token: string;
  /** 失效时卸载页面和临时结果。 */ expire: () => void;
  /** 切换前清除临时操作。 */ id: string;
  /** 已核实读权的原会话。 */ current: View | null;
  /** 只在空白对话发送首条本机操作时使用。 */ basis: Head | undefined;
  /** 首条本机操作后定位新会话。 */ choose: (id: string) => void;
  /** 仅依草稿给出发送范围，不在输入时发请求。 */ draft: string;
  /** 只在本人提交本机输入后清空，不动等候时输入的下一句。 */ type: (
    s: string,
  ) => void;
  /** 共享同一提交锁，避免发送、保存和切换互相覆盖。 */ action: ReturnType<
    typeof useAction
  >;
  /** 重新核对会话和待办。 */ notify: () => void;
  /** 告知临时决定的状态。 */ note: (s: string) => void;
  /** 处理后返回同一输入框。 */ focus: () => void;
}

type Detail = ReturnType<typeof editDetail>;
type Prompt = { question: string; focus: string; hint: string };
type LocalLine = { after: number; text: string; question: boolean };
function codeHelp(text: string) {
  return /短码(?:是什么意思|是什么|怎么用)[？?。！!]*$/u.test(text.trim());
}

/** 串行核对本会话的当前目标、预览、待办及回执。重开页面只查已签收状态，不重放工具。 */
export function useMaintenance({
  token,
  expire,
  id,
  current,
  basis,
  choose,
  draft,
  type,
  action,
  notify,
  note,
  focus,
}: Options) {
  const [prompt, show] = useState<Prompt | null>(null);
  const [pending, wait] = useState<{ job: string; focus: string } | null>(null);
  const [resume, open] = useState<Target | null>(null);
  const [log, append] = useState<LocalLine[]>([]);
  const [saved, mark] = useState(0);
  const local = useLookup(token, expire, id, current?.head);
  const result = local.data;
  const work = useMemo(
    () => ({
      path: "/api/chat/edits",
      lookup: { session: id },
      parse: (v: unknown) => workList(v, id),
      interval: 3000,
      channel: "zhinian-dictionary",
      timeout: "正在重新核对待办。",
    }),
    [id],
  );
  const list = useVisibleQuery(
    token,
    expire,
    work,
    !!current && (current.edits || !!saved),
  );
  const selected = useMemo(
    () => ({
      path: "/api/chat/edit",
      lookup: { ...resume },
      parse: (v: unknown) => (resume ? editDetail(v, resume) : null),
      interval: 3000,
      channel: "zhinian-dictionary",
      timeout: "请重新打开待办。",
    }),
    [resume],
  );
  const detail = useVisibleQuery(
    token,
    expire,
    selected,
    !!resume && !!current,
  );
  const card = resume ? detail.data : result?.proposal;
  const choice =
    card?.change && current && sameHead(card.head, current.head) ? card : null;
  const items = list.data?.items ?? [];
  const stored = items.find((i) => i.state === "saved");
  const active = current?.turns.some(
    (t) => t.task.state === "queued" || t.task.state === "running",
  );
  const turn = current?.turns.find((t) => t.job === pending?.job);
  // 保存回执、读授权和会话分开重读。会话许可落后时保留草稿，避免用旧许可读新版或发送追问。
  const syncing =
    !!current &&
    [list.data?.head, local.query?.head, detail.data?.head].some(
      (head) =>
        head?.identity === current.head.identity &&
        head.revision > current.head.revision,
    );
  const checking =
    syncing || local.checking || (!!resume && !detail.data && !detail.error);
  const busy = action.pending || active || !!pending || checking;
  const ready = !!current?.session.store && !busy;
  const check = choice?.change?.check;
  const rows = (result?.entries.length ?? 0) + (result?.candidates.length ?? 0);
  const adding =
    !resume && choice?.change?.action === "add" ? choice.change.after : null;
  const scope = messageScope(
    draft,
    !!local.focus,
    !!choice,
    rows,
    adding && !adding.code ? adding.kind : undefined,
  );
  function refresh() {
    list.poll();
    list.notify();
    notify();
  }
  function fail(e: unknown) {
    note(feedback(e));
    refresh();
  }
  function reset() {
    local.begin();
    show(null);
    open(null);
    wait(null);
    append([]);
    mark(0);
  }
  // 屏幕上可保留本页输入与回执的顺序，不把词条结果或工具参数扩充到模型上文。
  function record(receipt = "") {
    if (!current) return;
    const after = current.turns.length;
    const lines: LocalLine[] = [];
    if (prompt?.question && !prompt.hint)
      lines.push({ after, text: prompt.question, question: true });
    if (receipt) lines.push({ after, text: receipt, question: false });
    if (lines.length) append((old) => [...old, ...lines].slice(-20));
  }
  function submitted(job: string, subject?: string) {
    record(choice && !resume ? "上条预览未保存。" : "");
    local.begin();
    open(null);
    show(null);
    mark(0);
    wait(subject === undefined ? null : { job, focus: subject });
  }

  // 只有用户发送首句时才能建会话。后续所有访问固定到原会话，读权消失时不能补建。
  function ask(p: Prompt, head: Head, selected = "") {
    const accept = local.begin();
    const previous = choice && !resume && !p.hint ? result?.intake : "";
    note("");
    open(null);
    let session = id;
    action.submit(
      async (signal) => {
        let h = head;
        if (!session) {
          const created = await startConversation(token, signal, head);
          session = created.session.id;
          h = created.head;
        }
        return lookup(
          token,
          signal,
          session,
          h,
          p.question,
          p.focus,
          p.hint,
          "maintenance",
          () => !document.hidden && !signal.aborted,
          "",
          selected,
          previous,
        );
      },
      (q) => {
        if (!id) {
          choose(session);
          notify();
        }
        if (!accept(q)) return;
        if (selected) local.choose(selected);
        else if (!p.hint) record();
        show(p);
        mark(0);
        if (!p.hint)
          type(
            q.status === "clarify" && !codeHelp(p.question) ? p.question : "",
          );
        focus();
      },
      (e) => {
        if (!id && session) choose(session);
        fail(e);
      },
    );
  }
  function pick(ref: string) {
    if (!current || busy) return;
    if (result?.change && prompt) ask(prompt, current.head, ref);
    else {
      local.choose(ref);
      note("已选定这条，可以接着说要怎样修改。");
      type("");
      focus();
    }
  }
  function sendLocal() {
    const head = id ? current?.head : basis;
    const text = draft.trim();
    if (!head || busy || !text || document.hidden) return;
    const idx = ordinal(text);
    if (idx !== null) {
      const row = result && [...result.entries, ...result.candidates][idx];
      if (row) pick(row.ref);
      else note("请从刚列出的结果里选择一条。");
      return;
    }
    if (choice && /^(取消|算了|不要了)[。！!]?$/u.test(text)) {
      decide(choice, "cancel", false);
      type("");
      return;
    }
    if (
      choice &&
      /^(好|好的|是|确认|确认保存|就这样保存|保存)[。！!]?$/u.test(text)
    ) {
      type("");
      note("请核对这条修改，点击「确认保存」。");
      return;
    }
    ask({ question: text, focus: local.focus, hint: "" }, head);
  }
  // 只接续本页这次发送，且保留发送时的本机引用。接收端不会看到它，工具回执也不能替换它。
  const resolve = useEffectEvent((t: Turn, h: Head) => {
    if (!pending || t.job !== pending.job) return;
    wait(null);
    if (t.tools && t.hint?.action === "tool") {
      ask({ question: t.question, hint: t.job, focus: pending.focus }, h);
    } else if (!t.hint && !t.task.cancelled) {
      note("未取得可核实的词典操作。这次没有修改词典。");
    }
  });
  useEffect(() => {
    if (
      !action.pending &&
      turn &&
      current &&
      turn.task.state !== "queued" &&
      turn.task.state !== "running"
    )
      resolve(turn, current.head);
  }, [action.pending, turn, current]);
  function decide(d: Detail, mode: "cancel" | "save" | "later", keep: boolean) {
    if (!ready || !d.change) return;
    const intake = result?.intake ?? "";
    note("");
    action.submit(
      async (signal) => {
        if (!resume)
          return (await decideMaintenance(token, signal, d, intake, mode, keep))
            .version;
        if (mode === "cancel") {
          await changeWork(
            token,
            signal,
            id,
            d.head,
            { ...resume, change: { action: "cancel" } },
            decision(d.head),
            resume.id,
          );
          return 0;
        }
        const permit = await prepareWork(token, signal, d, "");
        if (document.hidden) throw new Rejected("已离开页面，未继续保存。");
        return (
          await saveWork(
            token,
            signal,
            { ...d, head: permit.head },
            permit,
            keep,
          )
        ).version;
      },
      (version) => {
        local.begin();
        open(null);
        mark(version);
        show(null);
        const msg = version
          ? "已保存第 " + version + " 版，尚未导出。"
          : mode === "cancel"
            ? "已取消，本次没有修改词典。"
            : "已保留待办，可以稍后继续。";
        record(msg);
        refresh();
        focus();
      },
      (e) => {
        fail(e);
        detail.refresh();
      },
    );
  }
  function read(version: number, after = "") {
    if (!current || !ready) return;
    const head = current.head;
    const p = after ? { question: "现在呢？", hint: "", focus: "" } : prompt;
    if (!p) return;
    const accept = local.begin();
    action.submit(
      async (signal) => {
        const h = await readDictionaryVersion(token, signal, head, version);
        return lookup(
          token,
          signal,
          id,
          h,
          p.question,
          p.focus,
          p.hint,
          "maintenance",
          () => !document.hidden && !signal.aborted,
          after,
        );
      },
      (q) => {
        if (!accept(q)) return;
        show(after ? { ...p, question: "" } : p);
        refresh();
        focus();
      },
      fail,
    );
  }
  function review(review: string, what: string) {
    if (!local.query || !ready) return;
    const q = local.query;
    const accept = local.begin();
    action.submit(
      (signal) => reviewChoice(token, signal, q, review, what),
      (v) => {
        accept(v);
        refresh();
      },
      fail,
    );
  }
  const candidate = result?.candidates.find((r) => r.ref === local.focus);
  const error = list.error || detail.error || local.error;
  const last = current?.turns.at(-1);
  const canRead =
    stored &&
    (saved === stored.version || (!log.length && (!last || last.tools)));
  const content = current ? (
    <>
      {items.some((x) => x.state === "pending") && (
        <div className="row">
          {items
            .filter((x) => x.state === "pending")
            .map((x, i) => (
              <button
                key={x.target.id}
                disabled={!ready || !!choice}
                onClick={() => {
                  local.begin();
                  show(null);
                  open(x.target);
                }}
              >
                继续待办 {i + 1} · 基于第 {x.base} 版
              </button>
            ))}
        </div>
      )}
      {prompt?.question && !prompt.hint && current && (
        <div className="question-text">{prompt.question}</div>
      )}
      {checking && <p role="status">正在本机核对词条…</p>}
      {choice ? (
        <ChangeCard
          key={check}
          detail={choice}
          disabled={!ready}
          stored={!!resume}
          decide={(mode, keep) => decide(choice, mode, keep)}
        />
      ) : result?.status === "unreadable" ? (
        <div>
          {result.action === "compare" ? (
            <>
              比较前需要分别允许读取两个版本。
              <div className="row">
                {[result.from, result.to].map((version) => (
                  <button
                    key={version}
                    disabled={!ready}
                    onClick={() => read(version)}
                  >
                    允许读取第 {version} 版
                  </button>
                ))}
              </div>
            </>
          ) : (
            <>
              需要先读取第 {result.version} 版。
              <button disabled={!ready} onClick={() => read(result.version)}>
                允许读取并继续
              </button>
            </>
          )}
        </div>
      ) : result?.status === "clarify" ? (
        <p>
          {prompt && codeHelp(prompt.question)
            ? "短码是快捷短语的输入码。用「查短码 sdhf」可以查看对应的短语。"
            : "请补充具体的词条、短码或操作。例如「查短码 sdhf」。"}
        </p>
      ) : (
        result && (
          <LookupResult
            compact
            answer={result}
            focus={local.focus}
            choose={pick}
          >
            {candidate?.review && (
              <div className="row">
                {candidate.state === "pending" ? (
                  <>
                    <button
                      disabled={!ready}
                      onClick={() => {
                        if (current)
                          ask(
                            {
                              question: "继续审阅这条建议",
                              focus: candidate.ref,
                              hint: "",
                            },
                            current.head,
                          );
                      }}
                    >
                      采用这条建议
                    </button>
                    <button
                      disabled={!ready}
                      onClick={() => review(candidate.review, "hold")}
                    >
                      暂缓
                    </button>
                    <button
                      disabled={!ready}
                      onClick={() => review(candidate.review, "reject")}
                    >
                      拒绝
                    </button>
                  </>
                ) : (
                  candidate.state !== "adopted" && (
                    <button
                      disabled={!ready}
                      onClick={() => review(candidate.review, "resume")}
                    >
                      恢复待审
                    </button>
                  )
                )}
              </div>
            )}
          </LookupResult>
        )
      )}
      {!choice && !prompt && canRead && stored && (
        <button
          className="book-read"
          disabled={!ready}
          onClick={() => read(stored.version, stored.target.id)}
        >
          允许读取并查看第 {stored.version} 版
        </button>
      )}
      {resume && !choice && detail.data && (
        <button onClick={() => open(null)}>该待办已变化，返回查询</button>
      )}
      {error && <p role="alert">{error}</p>}
    </>
  ) : null;
  return {
    scope,
    focused: local.focus,
    temporary: !!check && !resume,
    pending: !!pending || checking,
    submitted,
    sendLocal,
    reset,
    lines: current ? log : [],
    anchor: prompt?.hint || "",
    content,
    scrollKey: check ?? result?.intake ?? stored?.target.id ?? "",
    help: codeHelp(draft),
  };
}
