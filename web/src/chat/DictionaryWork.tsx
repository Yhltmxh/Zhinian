/** 对话和词表页共用操作。浏览器只保留本页输入、选中的修订和限时确认，不保存词表副本。 */
import { useEffect, useMemo, useState } from "react";
import { feedback } from "../api.ts";
import { decision, type Head } from "../permissions.ts";
import { sameHead } from "../ime/versions.ts";
import { useAction } from "../action.ts";
import { useVisibleQuery } from "../useVisibleQuery.ts";
import { LookupResult, type useLookup } from "./Lookup.tsx";
import {
  changeWork,
  editDetail,
  editID,
  prepared,
  workList,
  type Target,
} from "./work.ts";
import {
  prepareWork,
  reopenSaved,
  reviewChoice,
  saveWork,
} from "./work-actions.ts";
import { EditDiff } from "./EditDiff.tsx";

const channel = "zhinian-dictionary";
type Offer = ReturnType<typeof prepared>;
type Local = ReturnType<typeof useLookup>;
type Detail = ReturnType<typeof editDetail>;
type Change = NonNullable<Detail["change"]>;
const names: Record<string, string> = {
  code: "修改编码",
  text: "修改词面",
  copy: "复制为新行",
  exclude: "排除",
  restore: "重新选用",
  adopt: "继续审阅",
  add: "手填新增",
};
const states: Record<string, string> = {
  stale: "已有新版，请按最新版本重新查词。",
  restricted: "来源、决定或读权已变化，请重新核对。",
  cancelled: "待办已取消。",
  pending: "待核对",
};

/** 用户尚未提交的更正。只保留手动输入的字段，原词面和编码每次按读权重新取得。 */
export interface Correction {
  /** 本次修改所见的唯一修订。 */ target: Target;
  /** 跨页核对不一致时禁止沿用。 */ check: string;
  /** 未手填时保持缺省。 */ text?: string;
  /** 清空值也属于手动输入。 */ code?: string;
}

/** 共用的待办与查询界面，只能接手当前会话。 */
interface Props {
  /** 当前配对。 */ token: string;
  /** 会话失效后隐藏内容。 */ expire: () => void;
  /** 明确选定的会话。 */ session: string;
  /** 当前是否允许保存该会话。 */ writable: boolean;
  /** 本页查询状态。 */ local: Local;
  /** 仅传递新的权限时点，供下一次用户命令使用。 */ advance: (
    head: Head,
  ) => void;
  /** 由持久的会话或工作台宿主展示独立导出，不随查询刷新卸载。 */ publish?: (
    version: number,
  ) => void;
  /** 本页草稿在后台重新核对期间仍由上层持有。 */ correction: Correction | null;
  /** 成功签收或明确放弃后清除。 */ edit: (draft: Correction | null) => void;
}

function allowTarget(v: NonNullable<Local["data"]>, focus: string) {
  const c = v.change;
  if (!c) return false;
  if (c.action === "add") return v.action === "add";
  const r = v.entries.find((x) => x.ref === focus);
  if (r)
    return (
      (!c.kind || c.kind === r.kind) &&
      c.action !== "adopt" &&
      (c.action !== "exclude" || r.selected) &&
      (c.action !== "restore" || !r.selected)
    );
  const suggestion = v.candidates.find((x) => x.ref === focus);
  return (
    suggestion?.state === "pending" &&
    !!suggestion.review &&
    (!c.kind || c.kind === suggestion.kind) &&
    c.action !== "exclude" &&
    c.action !== "restore"
  );
}

function ResultActions({
  local,
  pending,
  review,
  accept,
}: {
  /** 唯一目标由用户选定或刚刚核实。 */ local: Local;
  /** 防止双击发出不同命令。 */ pending: boolean;
  /** 一次只写一条审阅决定。 */ review: (token: string, choice: string) => void;
  /** 本机保存待办，未保存版本。 */ accept: () => void;
}) {
  const { data: v, focus } = local;
  if (!v) return null;
  const item = v.candidates.find((x) => x.ref === focus);
  const c = v.change;
  const target = v.entries.find((x) => x.ref === focus) ?? item;
  return (
    <>
      {c && (
        <p>
          <b>{names[c.action]}</b> ·{" "}
          <bdi>{target?.text ?? c.text ?? "请选择对象"}</bdi>{" "}
          {target && c.text && (
            <>
              → <bdi>{c.text}</bdi>
            </>
          )}{" "}
          {c.code && (
            <>
              → <code>{c.code}</code>
            </>
          )}
        </p>
      )}
      {item?.review && (
        <div className="row">
          {item.state !== "pending" && (
            <button
              disabled={pending}
              onClick={() => review(item.review, "resume")}
            >
              恢复待审并核对
            </button>
          )}
          {item.state === "pending" && (
            <button
              disabled={pending}
              onClick={() => review(item.review, "hold")}
            >
              暂缓本条
            </button>
          )}
          {item.state !== "rejected" && (
            <button
              disabled={pending}
              onClick={() => review(item.review, "reject")}
            >
              拒绝本条
            </button>
          )}
        </div>
      )}
      {c && allowTarget(v, focus) ? (
        <>
          <p>
            允许在本机会话中保存拟改项与对象引用。两页都可接手，确认差异后才另存词典。
          </p>
          <button className="primary" disabled={pending} onClick={accept}>
            保存待办并核对差异
          </button>
        </>
      ) : (
        c && (
          <p>
            {item?.state === "held" || item?.state === "rejected"
              ? "须先明确恢复待审。"
              : "请核对条目类型、当前状态与来源，或选择唯一对象。"}
          </p>
        )
      )}
    </>
  );
}

function Correct({
  change,
  draft,
  edit,
  submit,
  cancel,
  busy,
}: {
  /** 当前修订的手动字段。 */ draft: Correction;
  /** 更新手动字段。 */ edit: Props["edit"];
  /** 获准读取的原值。 */ change: Change;
  /** 用户确认后提交本条完整值。 */ submit: (
    text: string,
    code: string,
  ) => void;
  /** 丢弃本页输入。 */ cancel: () => void;
  /** 禁止在接收期间修改值。 */ busy: boolean;
}) {
  const text = draft.text ?? change.after.text;
  const code = draft.code ?? change.after.code;
  return (
    <fieldset disabled={busy} className="work-correct">
      <legend>更正本条 · 保留原有来源和选用状态</legend>
      <label>
        新词面
        <input
          value={text}
          onChange={(e) => edit({ ...draft, text: e.target.value })}
        />
      </label>
      <label>
        新编码
        <input
          value={code}
          onChange={(e) => edit({ ...draft, code: e.target.value })}
        />
      </label>
      <div className="row">
        <button disabled={!text || !code} onClick={() => submit(text, code)}>
          签收更正
        </button>
        <button onClick={cancel}>放弃本页更正</button>
      </div>
    </fieldset>
  );
}

function signalWork() {
  if (typeof BroadcastChannel === "undefined") return;
  const bus = new BroadcastChannel(channel);
  bus.postMessage("refresh");
  bus.close();
}

/** 查询与打开待办都是只读。签收、接手、保存、另准读取各有独立按钮和命令键。 */
export function Work({
  token,
  expire,
  session,
  writable,
  local,
  advance,
  correction,
  publish,
  edit,
}: Props) {
  const action = useAction(expire);
  const [selected, select] = useState<Target | null>(
    correction?.target ?? null,
  );
  const editing = !!correction;
  const [unconfirmed, trace] = useState("");
  const [offer, permit] = useState<Offer | null>(null);
  const [keep, confirm] = useState(false);
  const [message, note] = useState("");
  const listSource = useMemo(
    () => ({
      path: "/api/chat/edits",
      lookup: { session },
      parse: (v: unknown) => workList(v, session),
      interval: 3000,
      channel,
      timeout: "读取本机待办超时。",
    }),
    [session],
  );
  const list = useVisibleQuery(token, expire, listSource);
  // 清单比会话轮询更早收到另一页的决定。只用它准备下一次输入，旧差异仍按原修订核对。
  const observed = list.data?.head;
  useEffect(() => {
    if (observed) advance(observed);
  }, [observed, advance]);
  const choice = list.data?.items.find((x) => x.target.id === selected?.id);
  const current =
    choice && choice.target.revision === selected?.revision ? choice : null;
  const detailSource = useMemo(
    () => ({
      path: "/api/chat/edit",
      lookup: selected ?? { session },
      parse: (v: unknown) => editDetail(v, selected!),
      interval: 2500,
      channel,
      timeout: "重新核对待办超时。",
    }),
    [selected, session],
  );
  const detail = useVisibleQuery(
    token,
    expire,
    detailSource,
    !!current && current.state === "pending",
  );
  const v =
    detail.data &&
    current &&
    list.data &&
    sameHead(detail.data.head, list.data.head)
      ? detail.data
      : null;
  const c = v?.change;
  const ready =
    offer &&
    c &&
    !c.blocked &&
    c.check === offer.check &&
    offer.grant === list.data?.preview &&
    sameHead(offer.head, v.head) &&
    Date.parse(offer.expires) > Date.now()
      ? offer
      : null;
  const busy = action.pending;
  useEffect(() => {
    if (!offer) return;
    const id = setTimeout(
      () => permit(null),
      Math.max(0, Date.parse(offer.expires) - Date.now()),
    );
    return () => clearTimeout(id);
  }, [offer]);
  useEffect(() => {
    if (!c) confirm(false);
  }, [c]);
  const found = list.data?.items.find((x) => x.target.id === unconfirmed);
  useEffect(() => {
    if (!found || action.pending) return;
    trace("");
    note("已查回原待办，未重复签收。");
    select(found.target);
  }, [found, action.pending]);
  function open(t: Target) {
    select(t);
    edit(null);
    confirm(false);
    permit(null);
    note("");
  }
  function refresh() {
    list.refresh();
    detail.refresh();
    signalWork();
  }
  function failed(e: unknown) {
    permit(null);
    note(feedback(e) + " 请核对待办和保存回执。未自动重交。");
    refresh();
  }
  function accept() {
    const q = local.query;
    const change = local.data?.change;
    if (!q || !change) return;
    const command = {
      change,
      check: q.check,
      ...(local.focus ? { target: local.focus } : {}),
    };
    // 首次点击即撤下这次确认，回执不明只按同一命令号重读清单。
    const original = decision(q.head);
    local.begin();
    permit(null);
    action.submit(
      async (signal) => {
        const expected = await editID(session, original.requestKey);
        if (signal.aborted) throw new Error();
        trace(expected);
        return changeWork(
          token,
          signal,
          session,
          q.head,
          command,
          original,
          expected,
        );
      },
      (r) => {
        trace("");
        open(r);
        refresh();
      },
      failed,
    );
  }
  function review(key: string, choice: string) {
    const q = local.query;
    if (!q) return;
    const receive = local.begin();
    action.submit(
      (signal) => reviewChoice(token, signal, q, key, choice),
      (value) => {
        note("");
        receive(value);
        refresh();
      },
      failed,
    );
  }
  function revise(
    d: Pick<Detail, "head" | "target">,
    change: { action: string; text?: string; code?: string },
  ) {
    action.submit(
      (signal) =>
        changeWork(
          token,
          signal,
          session,
          d.head,
          { ...d.target, change },
          decision(d.head),
          d.target.id,
        ),
      (r) => {
        open(r);
        refresh();
      },
      failed,
    );
  }
  function prepare(d: Detail, release: string) {
    action.submit(
      (signal) => prepareWork(token, signal, d, release),
      (p) => {
        advance(p.head);
        confirm(false);
        permit(p);
        note("");
        refresh();
      },
      failed,
    );
  }
  function save(d: Detail, p: Offer) {
    action.submit(
      (signal) => saveWork(token, signal, d, p, keep),
      (r) => {
        advance(r.head);
        note("已保存第 " + r.version + " 版。尚未导出。");
        permit(null);
        refresh();
      },
      failed,
    );
  }
  function reopen(target: Target, version: number, head: Head) {
    const receive = local.begin();
    action.submit(
      (signal) => reopenSaved(token, signal, target, version, head),
      (q) => {
        advance(q.head);
        receive(q);
        note("");
        refresh();
      },
      failed,
    );
  }
  return (
    <>
      {local.error && <p role="status">{local.error}</p>}
      {local.data && (
        <LookupResult
          answer={local.data}
          focus={local.focus}
          choose={local.choose}
        >
          {local.returnToLookup && (
            <button disabled={busy} onClick={local.returnToLookup}>
              重新核对上次查词结果
            </button>
          )}
          {writable && (
            <ResultActions
              local={local}
              pending={busy || editing || !!unconfirmed}
              review={review}
              accept={accept}
            />
          )}
          {publish &&
            local.data.action === "export" &&
            local.data.status === "ok" &&
            local.data.version > 0 && (
              <button onClick={() => publish(local.data!.version)}>
                打开第 {local.data.version} 版独立导出预览
              </button>
            )}
        </LookupResult>
      )}
      {unconfirmed && !busy && !found && (
        <p role="status">
          尚未查到待办 #{unconfirmed.slice(-8)}，请先核对清单。
          <button
            onClick={() => {
              trace("");
              refresh();
            }}
          >
            结束核对
          </button>
        </p>
      )}
      {message && <p role="status">{message}</p>}
      {(list.error || detail.error) && (
        <p role="alert">{list.error || detail.error}</p>
      )}
      {list.data && list.data.items.length > 0 && (
        <section className="panel work-items" aria-label="词典修改待办">
          <h2>词典修改待办</h2>
          {list.data.items.map((entry) => (
            <div className="row spread" key={entry.target.id}>
              <span>
                #{entry.target.id.slice(-8)} · 修订 {entry.target.revision} ·{" "}
                {entry.state === "saved"
                  ? "已保存第 " + entry.version + " 版"
                  : states[entry.state]}
              </span>
              {entry.state === "pending" && (
                <button
                  disabled={busy || editing}
                  onClick={() => open(entry.target)}
                >
                  打开待办
                </button>
              )}
              {writable &&
                (entry.state === "restricted" || entry.state === "stale") && (
                  <button
                    disabled={busy || editing}
                    onClick={() =>
                      revise(
                        { head: list.data!.head, target: entry.target },
                        { action: "cancel" },
                      )
                    }
                  >
                    取消失效待办
                  </button>
                )}
              {entry.state === "saved" && (
                <button
                  disabled={busy || editing}
                  onClick={() =>
                    reopen(entry.target, entry.version, list.data!.head)
                  }
                >
                  允许读取第 {entry.version} 版并复查
                </button>
              )}
            </div>
          ))}
          {choice && !current && (
            <p role="status">待办修订已变化，请核对新修订。</p>
          )}
          {correction &&
            (!current ||
              current.state !== "pending" ||
              (v && !c) ||
              (c && correction.check !== c.check) ||
              detail.error ||
              !writable) && (
              <div role="alert">
                无法继续核对原差异，已隐藏输入。更正的签收状态待核实。
                {choice && !current && choice.state === "pending" ? (
                  <button disabled={busy} onClick={() => open(choice.target)}>
                    放弃输入并核对新修订
                  </button>
                ) : (
                  <button disabled={busy} onClick={() => edit(null)}>
                    放弃本页更正
                  </button>
                )}
              </div>
            )}
          {v && (
            <article>
              <h3>
                #{v.target.id.slice(-8)} ·{" "}
                {v.base ? "基于第 " + v.base + " 版" : "从空白词表开始"} · 修订{" "}
                {v.target.revision}
              </h3>
              {!c && <p>{states[v.state]}</p>}
              {c && <EditDiff change={c} />}
              {c && correction && writable && correction.check === c.check && (
                <Correct
                  draft={correction}
                  edit={edit}
                  busy={busy}
                  change={c}
                  submit={(text, code) =>
                    revise(v, { action: "correct", text, code })
                  }
                  cancel={() => edit(null)}
                />
              )}
              {writable && !editing && (
                <>
                  {c && (
                    <div className="row">
                      <button
                        disabled={busy}
                        onClick={() => {
                          permit(null);
                          edit({ target: v.target, check: c.check });
                        }}
                      >
                        更正本条
                      </button>
                      {!c.blocked && !ready && (
                        <button
                          disabled={busy}
                          onClick={() => prepare(v, list.data?.preview ?? "")}
                        >
                          {list.data.preview
                            ? "放弃原预览并接手核对"
                            : "核对整表并准备保存"}
                        </button>
                      )}
                    </div>
                  )}
                  {ready && c && (
                    <div className="work-confirm">
                      <p>
                        已核对第 {v.base + 1}{" "}
                        版整表。确认只保存这次差异，阅读和导出另行决定。
                      </p>
                      {c.keep && (
                        <label>
                          <input
                            type="checkbox"
                            checked={keep}
                            onChange={(e) => confirm(e.target.checked)}
                          />
                          保留上列全部手填重码
                        </label>
                      )}
                      <button
                        className="primary"
                        disabled={busy || keep !== c.keep}
                        onClick={() => save(v, ready)}
                      >
                        确认保存新版
                      </button>
                    </div>
                  )}
                  <button
                    disabled={busy}
                    onClick={() => revise(v, { action: "cancel" })}
                  >
                    取消这项待办
                  </button>
                </>
              )}
            </article>
          )}
        </section>
      )}
      {busy && (
        <button
          onClick={() => {
            action.stopWaiting();
            failed(new Error());
          }}
        >
          停止等待待办
        </button>
      )}
    </>
  );
}
