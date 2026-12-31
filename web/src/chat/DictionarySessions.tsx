/** 从词表页明确选择会话。只查本机待办和词典，不请求会话问题或回答。 */
import { useEffect, useState, useRef } from "react";
import { useVisibleQuery } from "../useVisibleQuery.ts";
import { useAction } from "../action.ts";
import { feedback } from "../api.ts";
import type { Head } from "../permissions.ts";
import { sessions } from "./records.ts";
import { Work, type Correction } from "./DictionaryWork.tsx";
import { lookup, useLookup } from "./Lookup.tsx";

const source = {
  path: "/api/chat/sessions",
  parse: sessions,
  interval: 4000,
  channel: "zhinian-permissions",
  timeout: "会话清单核对超时。",
};
/** 两页只共享已签收的待办，本页另外上报尚未提交的输入。 */
interface Props {
  /** 当前配对。 */ token: string;
  /** 失配时退出，清空本机界面。 */ expire: () => void;
  /** 切到独立导出时只隐藏签收入口，保留本页手输内容。 */ hidden: boolean;
  /** 由宿主打开指定版本的原导出页。 */ publish:
    ((version: number) => void) | null;
  /** 词表页需要知道本页未签收的内容。 */ onDirty: (value: boolean) => void;
}

function Conversation({
  token,
  expire,
  text,
  publish,
  write,
  correction,
  edit,
  session,
  head,
  writable,
}: Props & {
  /** 仅本页尚未提交的要求。 */ text: string;
  /** 更新本页输入。 */ write: (value: string) => void;
  /** 更正草稿独立于临时读取。 */ correction: Correction | null;
  /** 只在用户放弃或签收成功时清除。 */ edit: (
    value: Correction | null,
  ) => void;
  /** 当前用户选定的可读会话。 */ session: string;
  /** 只在本修订下接收新要求。 */ head: Head;
  /** 停存后只能查看已有状态。 */ writable: boolean;
}) {
  const local = useLookup(token, expire, session, head);
  const action = useAction(expire);
  const [error, warn] = useState("");
  const basis = useRef(head);
  function start() {
    const h = basis.current;
    const current =
      h.identity === head.identity && h.revision > head.revision ? h : head;
    const ref = local.focus;
    if (local.needsFocus(text)) {
      warn("请先选定对象，再核对本句。");
      return;
    }
    const receive = local.begin();
    warn("");
    action.submit(
      (signal) =>
        lookup(
          token,
          signal,
          session,
          current,
          text,
          ref,
          "",
          false,
          () => !signal.aborted && !document.hidden,
        ),
      (result) => {
        if (receive(result) && result.status !== "clarify") write("");
      },
      (e) => warn(feedback(e)),
    );
  }
  return (
    <>
      {writable && (
        <div className="row">
          <label>
            本机词典要求
            <input
              value={text}
              disabled={action.pending}
              placeholder="如「把知年的词面改成知春」"
              onChange={(e) => write(e.target.value)}
            />
          </label>
          <button disabled={!text.trim() || action.pending} onClick={start}>
            在本机核对本句
          </button>
        </div>
      )}
      {error && <p role="alert">{error}</p>}
      <Work
        token={token}
        expire={expire}
        session={session}
        writable={writable}
        local={local}
        advance={(h) => {
          if (
            basis.current.identity !== h.identity ||
            basis.current.revision < h.revision
          )
            basis.current = h;
        }}
        {...(publish ? { publish } : {})}
        correction={correction}
        edit={edit}
      />
    </>
  );
}

/** 词表页接手已签收的修改，也能在指定会话发起新要求。未选会话时不读待办。 */
export function DictionarySessions(props: Props) {
  const { data } = useVisibleQuery(props.token, props.expire, source);
  const [id, select] = useState("");
  const [text, write] = useState("");
  const [correction, edit] = useState<Correction | null>(null);
  const dirty = !!text || !!correction;
  const revoked = !!data && !data.sessions.some((s) => s.id === id && s.read);
  useEffect(() => {
    if (revoked) {
      select("");
      write("");
      edit(null);
    }
  }, [revoked]);
  const { onDirty } = props;
  useEffect(() => {
    onDirty(dirty);
    return () => onDirty(false);
  }, [dirty, onDirty]);
  if (props.hidden || !data?.simulation) return null;
  const allowed = data.sessions.filter((s) => s.read);
  const current = allowed.find((s) => s.id === id);
  if (!allowed.length) return null;
  return (
    <section className="panel work-sessions">
      <h2>会话中的词典修改</h2>
      <p>从指定的本机会话接手或发起变更。手填草稿仍只在本页。</p>
      {allowed.map((s) => (
        <div key={s.id} className="row spread">
          <span>
            {new Date(s.created).toLocaleString()} · {s.id.slice(0, 8)}
          </span>
          <button
            aria-pressed={id === s.id}
            onClick={() => {
              if (
                !dirty ||
                window.confirm("切换将丢弃未签收的输入和更正，仍要继续吗？")
              ) {
                write("");
                edit(null);
                select(id === s.id ? "" : s.id);
              }
            }}
          >
            {id === s.id ? "收起会话待办" : "接手会话待办"}
          </button>
        </div>
      ))}
      {current && (
        <Conversation
          key={current.id}
          {...props}
          text={text}
          write={write}
          correction={correction}
          edit={edit}
          session={current.id}
          head={data.head}
          writable={!!current.store}
        />
      )}
    </section>
  );
}
