/** 选材面板关闭后，正在展示的词表、差异和草稿仍须核对各自的笔记及决定。 */
import { useEffect, useMemo, useState } from "react";
import { request, Rejected, SessionExpired, NoteBusy } from "../api.ts";
import type { Permissions } from "../permissions.ts";
import { sameHead, type VersionRef } from "./versions.ts";

/** 只传入正在展示的有关版本和未存引用。纯手填直接通过。切换范围或卸载即停掉旧轮询。
 * denied 包括暂时失联。明确拒绝后仅在用户重查或切换核对范围时再取证。
 */
export function useSourceCheck(
  token: string,
  status: Permissions | null,
  expire: () => void,
  scope:
    | {
        /** 仅列带来源的已展示版本。 */ versions: VersionRef[];
        /** 本页新建议引用，复制后仍用原票。 */ tickets?: string[];
      }
    | {
        /** 按接收号核对已生成的整份预览。 */ preview: string;
      },
) {
  const {
    versions,
    tickets = [],
    preview,
  } = "preview" in scope
    ? { versions: [], tickets: [], preview: scope.preview }
    : { ...scope, preview: "" };
  const [attempt, retry] = useState(0);
  const identity = status?.head.identity,
    revision = status?.head.revision;
  // 稳定的请求体避免同修订的轮询或按键重置超时。离开再返回同版，仍要重新核准。
  const body =
    status && (versions.length || tickets.length || preview)
      ? JSON.stringify({
          versions: versions.map(({ version, read }) => ({ version, read })),
          tickets: [...new Set(tickets)],
          ...(preview ? { preview } : {}),
        })
      : "";
  const query = useMemo(
    () => ({ body, identity, revision, attempt }),
    [body, identity, revision, attempt],
  );
  const [state, setState] = useState<{
    /** 精确匹配本次显示周期，旧页相同内容也不能沿用。 */ query: typeof query;
    /** 读权和当前来源都能核实。 */ verified: boolean;
  } | null>(null);

  useEffect(() => {
    const { body, identity, revision } = query;
    if (!body || !identity || revision === undefined) return;
    const expected = { identity, revision };
    const command: unknown = JSON.parse(body);
    const controller = new AbortController();
    let timer: number;
    async function verify() {
      const signal = AbortSignal.any([
        controller.signal,
        AbortSignal.timeout(3000),
      ]);
      try {
        const head = await request(
          "/api/ime/check-sources",
          token,
          command,
          signal,
        );
        if (controller.signal.aborted) return;
        const verified = !signal.aborted && sameHead(head, expected);
        setState({ query, verified });
      } catch (error) {
        if (controller.signal.aborted) return;
        setState({ query, verified: false });
        if (error instanceof SessionExpired) return expire();
        // 只自动重查短暂失联或占用。明确拒绝时，等待用户重选、重建或手动复核。
        if (error instanceof Rejected && !(error instanceof NoteBusy)) return;
      }
      timer = window.setTimeout(verify, 2000);
    }
    void verify();
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [token, query, expire]);

  return {
    verified: !body || (state?.query === query && state.verified),
    denied: !!body && state?.query === query && !state.verified,
    retry: () => retry((n) => n + 1),
  };
}
