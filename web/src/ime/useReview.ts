/** 核实待审批次、用户决定和跨页失效。保存版与草稿引用由编辑器另行核实。 */
import {
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import { reviewInput, decideReview, type ReviewAction } from "./review.ts";
import { useSourceCheck } from "./useSourceCheck.ts";
import { useAction } from "../action.ts";
import {
  feedback,
  request,
  Rejected,
  InvalidCandidate,
  SessionExpired,
} from "../api.ts";
import type { usePermissions } from "../usePermissions.ts";
import type { previewNote } from "./notes.ts";
import { sameHead, type History } from "./versions.ts";
import { candidates, type CandidateQuery } from "./candidates.ts";

/** 只在上级核实的预览有效时显示，换来源或失权时丢弃本次输入。 */
export interface ReviewScope {
  /** 本机短会话。 */ token: string;
  /** 本次选材和许可编号。 */ selection: Awaited<
    ReturnType<typeof previewNote>
  >;
  /** 通过任务号接手时，首次查询已核对同批选择与候选。 */ initial?: Pending;
  /** 与选材共用失效通知。 */ access: ReturnType<typeof usePermissions>;
  /** 未配对时清空工作台。 */ expire: () => void;
  /** 只对照当前版本的选用项。 */ list: History | null;
  /** 重核目录和原件时保留本页编辑，撤下所有文字。 */ visible: boolean;
  /** 后台拒绝旧来源，立即要求上级重新复核。 */ recheck: () => void;
}

/** 核对后保留原查询，未重新核实的编辑不能沿用旧冲突结论。 */
interface Pending {
  /** 不含原文的片段和对照查询。 */ query: CandidateQuery;
  /** 跨页刷新会使旧审阅失效，即使策略修订还未改变。 */ current: ReturnType<
    ReturnType<typeof usePermissions>["watch"]
  >;
  /** 此批合格候选，含获准阅读的对照。 */ review: ReturnType<typeof candidates>;
}

// 本地挑词的引用重新从第一项编号，模型输入保留全部字段。
function pickedFields(
  q: CandidateQuery,
  items: ReviewScope["selection"]["items"],
  source: number,
) {
  return q.mode === "local" ? items.slice(source, source + 1) : items;
}

/** 轮询只复核原批次，不提交保存、阅读或审阅决定。原件失联仍按主库规则登记保护。 */
export function useReview(
  {
    token,
    selection,
    access,
    expire,
    list,
    visible,
    recheck,
    initial,
  }: ReviewScope,
  source: number,
) {
  const action = useAction(expire);
  const { status, watch } = access;
  const [batch, setBatch] = useState<Pending | null>(initial ?? null);
  const [codes, setCodes] = useState<string[]>(
    () => initial?.review.items.map((v) => v.code) ?? [],
  );
  const [error, setError] = useState("");
  const [uncertain, setUncertain] = useState(false);
  const result = useRef<HTMLHeadingElement>(null);
  // 只在本次操作展示结果时移动一次焦点。推迟到下一帧可能抢走用户刚聚焦的按钮。
  const focusResult = useRef(!!initial);
  useLayoutEffect(() => {
    if (focusResult.current && result.current) {
      focusResult.current = false;
      result.current.focus();
    }
  });
  const expires = batch?.review.stagedUntil;
  useEffect(() => {
    if (!expires) return;
    const timer = window.setTimeout(
      () => setUncertain(true),
      Math.max(0, expires * 1000 - Date.now()),
    );
    return () => window.clearTimeout(timer);
  }, [expires]);
  const base = list?.versions[0];
  const sources = useSourceCheck(token, status, expire, {
    versions:
      visible &&
      base?.linked &&
      batch?.review.compared &&
      batch.query.against.version === base.version &&
      batch.query.against.read === base.read
        ? [base]
        : [],
  });
  // 跨会话的决定不会推进许可修订。轮询仅按原引用复核已读批次，不带本页改码。
  // 本地挑词在打开对照版后也要先查是否已被另一页保存，才可重新显示补码。
  const snapshot = useEffectEvent(() => status);
  const revision = list?.revision,
    read = base?.read ?? "";
  const identity = status?.head.identity,
    permission = status?.head.revision;
  useEffect(() => {
    const checked = snapshot();
    if (
      !batch ||
      !checked ||
      !visible ||
      action.pending ||
      revision === undefined ||
      uncertain
    )
      return;
    const { review, query } = batch;
    const stale =
      !sameHead(review.head, checked.head) ||
      query.against.version !== revision ||
      query.against.read !== read;
    const local =
      stale && !review.saved && !review.interrupted && query.mode === "local";
    // 从任务直接接手时没有选材面板代查原件，未保存的回答也要核对来源是否发生变化。
    const fromTask = query.mode === "offline" || query.mode === "live";
    const current = batch.current(checked, query.selection.read);
    // 任务或权限清单中断会使本批的核对失效。读权仍在时先对原件做一次即时复查。
    const resume = fromTask && !current;
    if (
      !local &&
      ((!review.read && !fromTask) || stale || (!fromTask && !current))
    )
      return;
    const q = { ...reviewInput(query), against: { version: revision, read } };
    const fields = pickedFields(q, selection.items, source);
    const valid = watch();
    const controller = new AbortController();
    let timer: number;
    async function verify() {
      if (!checked) return;
      try {
        const signal = AbortSignal.any([
          controller.signal,
          AbortSignal.timeout(3000),
        ]);
        const raw = await request("/api/ime/candidates", token, q, signal);
        if (controller.signal.aborted) return;
        const next = candidates(raw, q, fields, checked);
        if (
          !valid(checked, q.selection.read) ||
          signal.aborted ||
          next.id !== review.id ||
          next.revision !== review.revision ||
          next.saved !== review.saved ||
          next.interrupted !== review.interrupted ||
          next.stagedUntil !== review.stagedUntil ||
          next.read !== review.read ||
          next.store !== review.store
        ) {
          setUncertain(true);
          return;
        }
        if (local) setBatch({ query: q, review: next, current: valid });
        else if (resume) {
          // 原件、版本和审阅修订全部对上后再显示本页的未完成改码，轮询本身不提交改码。
          setBatch((current) =>
            current && current === batch
              ? { ...current, current: valid }
              : current,
          );
        } else timer = window.setTimeout(verify, 2000);
      } catch (err) {
        if (controller.signal.aborted) return;
        if (err instanceof SessionExpired) return expire();
        setUncertain(true);
      }
    }
    timer = window.setTimeout(verify, local || resume ? 0 : 2000);
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [
    token,
    batch,
    visible,
    selection,
    source,
    watch,
    revision,
    read,
    identity,
    permission,
    uncertain,
    action.pending,
    expire,
  ]);

  if (!status || !list || !visible) return null;
  const against = {
    version: list.revision,
    read: list.versions[0]?.read ?? "",
  };

  const shown = batch;
  const stale =
    shown &&
    (!sameHead(shown.review.head, status.head) ||
      shown.query.against.read !== against.read ||
      shown.query.against.version !== against.version);
  const restricted =
    !!shown &&
    (!sources.verified ||
      uncertain ||
      stale ||
      ((shown.review.saved ||
        shown.query.mode === "offline" ||
        shown.query.mode === "live") &&
        !shown.current(status, shown.query.selection.read)));
  const changed =
    !!shown &&
    (!!restricted ||
      !!error ||
      shown.review.items.some((item, i) => item.code !== codes[i]));

  function inspect(q: CandidateQuery, restore = false) {
    if (!status) return;
    if (sources.denied) sources.retry();
    const valid = watch();
    const fields = pickedFields(q, selection.items, source);
    setError("");
    if (!q.codes && !restore) setBatch(null);
    action.submit(
      async (signal) => {
        const raw = await request(
          "/api/ime/candidates",
          token,
          q,
          AbortSignal.any([signal, AbortSignal.timeout(5000)]),
        );
        const review = candidates(raw, q, fields, status);
        if (
          !valid(status, q.selection.read) ||
          ((q.codes || restore) && review.id !== batch?.review.id)
        )
          throw new Rejected("选材已变化，请重新核对。");
        return review;
      },
      (review) => {
        setUncertain(false);
        setBatch({ query: q, review, current: valid });
        // 复核失效状态先取原建议，保留尚未输入完整的本页修订，待用户手动核对。
        setCodes(
          review.items.length
            ? review.items.map((v, i) => {
                if (!restore) return v.code;
                if (v.state === "pending") return codes[i] ?? v.code;
                // 暂缓期间输入框只读。丢回执或另一页刚暂缓时，沿用本项上次已核实的码。
                const old = batch?.review.items[i];
                if (v.state === "held" && old)
                  return old.state === "held"
                    ? (codes[i] ?? old.code)
                    : old.code;
                return v.code;
              })
            : restore
              ? codes
              : (q.codes ?? []),
        );
        focusResult.current = true;
      },
      (err) => {
        if (!(err instanceof InvalidCandidate)) {
          setUncertain(true);
          recheck();
        }
        setError(
          err instanceof Rejected
            ? feedback(err)
            : "未取得核对结果，请重新检查选材。",
        );
      },
    );
  }
  function decide(change: ReviewAction) {
    if (!status || !shown || changed || action.pending) return;
    const valid = watch();
    const q = shown.query;
    const fields = pickedFields(q, selection.items, source);
    setError("");
    action.submit(
      (signal) =>
        decideReview(
          token,
          status,
          q,
          fields,
          shown.review,
          change,
          valid,
          AbortSignal.any([signal, AbortSignal.timeout(10000)]),
        ),
      (review) => {
        access.changed();
        setBatch({ query: q, review, current: watch() });
        if (review.items.length)
          setCodes(
            review.items.map((v, i) =>
              change === "read" && v.state === "pending"
                ? (codes[i] ?? v.code)
                : v.code,
            ),
          );
        setUncertain(false);
        focusResult.current = true;
      },
      (err) => {
        // 先撤下旧操作和正文。没有可靠回执时仅能查回，不自动补一次决定。
        setUncertain(true);
        setError(feedback(err) + " 请重新核对本批，未自动重发。");
        access.changed();
      },
    );
  }

  return {
    pending: action.pending,
    against,
    shown,
    restricted,
    changed,
    inspect,
    decide,
    result,
    codes,
    error,
    denied: sources.denied,
    fields: shown ? pickedFields(shown.query, selection.items, source) : [],
    clear: () => {
      setBatch(null);
      setError("");
      setCodes([]);
      setUncertain(false);
    },
    edit: (index: number, value: string) => {
      setCodes(codes.map((code, i) => (i === index ? value : code)));
      setError("");
    },
    refresh: () => {
      if (shown)
        inspect(
          {
            ...reviewInput(shown.query),
            against,
            ...(!restricted && codes.length ? { codes } : {}),
          },
          restricted,
        );
    },
  };
}
