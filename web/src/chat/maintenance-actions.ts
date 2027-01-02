/** 临时修改不写入浏览器。核对丢失的回执时只查询原待办，不再发送保存命令。 */
import { invalid, request, Rejected } from "../api.ts";
import { decision, permissions, type Head } from "../permissions.ts";
import { ensureReadable, history, sameHead } from "../ime/versions.ts";
import { editStatus, workList, type editDetail } from "./work.ts";

/** 只对刚展示的候选组解释序号，超出范围不能选第一条。 */
export function ordinal(text: string) {
  const match =
    /^第\s*([一二三四五六七八九十]|\d{1,3})\s*(?:个|条)[。！!]?$/u.exec(
      text.trim(),
    );
  if (!match?.[1]) return null;
  const n = Number(match[1]);
  return Number.isNaN(n) ? "一二三四五六七八九十".indexOf(match[1]) : n - 1;
}

/** 只给用户点名的那一版授权，原件已换时停止。 */
export async function readDictionaryVersion(
  token: string,
  signal: AbortSignal,
  head: Head,
  version: number,
) {
  const access = permissions(
    await request("/api/permissions", token, undefined, signal),
  );
  if (!sameHead(access.head, head))
    throw new Rejected("权限已变化，请重新查词。");
  const list = history(
    await request("/api/ime/history", token, undefined, signal),
    access,
  );
  const choice = list.versions.find((x) => x.version === version);
  if (!choice || document.hidden) return invalid();
  const { checked } = await ensureReadable(
    token,
    access,
    choice,
    () => !document.hidden && !signal.aborted,
    signal,
  );
  return checked.head;
}

/** 用户只提交眼前一张卡片的处理决定，后台另从原始操作取得词面和编码。 */
export async function decideMaintenance(
  token: string,
  signal: AbortSignal,
  detail: ReturnType<typeof editDetail>,
  intake: string,
  choice: "later" | "cancel" | "save",
  keep: boolean,
) {
  const { target, change, head } = detail;
  if (
    !change ||
    !intake ||
    document.hidden ||
    (choice === "save" && (change.blocked || keep !== change.keep))
  )
    return invalid();
  const cmd = {
    ...decision(head),
    intake,
    session: target.session,
    check: change.check,
    choice,
    keep: choice === "save" && keep,
  };
  let item;
  try {
    item = editStatus(
      await request("/api/chat/maintenance", token, cmd, signal),
      target.session,
    );
  } catch (error) {
    if (choice === "cancel" || signal.aborted) throw error;
    const list = workList(
      await request(
        "/api/chat/edits",
        token,
        { session: target.session },
        signal,
      ),
      target.session,
    );
    item = list.items.find((x) => x.target.id === target.id);
    if (!item) throw error;
  }
  if (
    item.target.id !== target.id ||
    item.target.revision !== target.revision ||
    item.base !== detail.base ||
    item.state !==
      ({ save: "saved", cancel: "cancelled", later: "pending" } as const)[
        choice
      ]
  )
    throw new Rejected("请在原会话核对这条修改的进度，暂时不要重复保存。");
  return item;
}

/** 每次按当前草稿和本会话所指对象核对范围，不决定调用哪一个工具或是否写入。 */
export function messageScope(
  text: string,
  focused: boolean,
  editing: boolean,
  rows: number,
  missing?: "word" | "phrase",
): "answer" | "tools" | "local" {
  const q = text
    .trim()
    .replace(/[。！!？?]+$/u, "")
    .trim();
  if (!q || /[\r\n]/u.test(q)) return "answer";
  if (rows > 0 && ordinal(q) !== null) return "local";
  // 卡片只缺编码时接收直接回复。带问号的问题和已有编码的词条继续按正常消息判断。
  if (
    editing &&
    missing &&
    !/[?？]/u.test(text) &&
    (missing === "word" ? /^[a-z]+(?: [a-z]+)*$/u : /^[a-z0-9]+$/u).test(q)
  )
    return "local";
  if (
    editing &&
    /^(?:好|好的|是|确认|确认保存|就这样保存|保存|取消|算了|不要了|(?:拼音|短码|简码)\s*(?:是|用|改成|改为|设为)?\s*[:：]?\s*[a-z0-9 ]+|(?:还是用|改用|就用|换成|改成|短码用)\s*[a-z0-9]+\s*吧?)$/u.test(
      q,
    )
  )
    return "local";
  // 只在引号外判断是在讨论代码还是请求操作。“把「代码」加进词典”仍须提示本句的发送范围。
  const wording = q
    .replaceAll("『", "「")
    .replaceAll("』", "」")
    .replaceAll("‘", "“")
    .replaceAll("’", "”")
    .replace(
      /“[^“”「」"\r\n；;]+”|「[^“”「」"\r\n；;]+」|"[^“”「」"\r\n；;]+"/gu,
      '""',
    );
  // 这里仅决定是否展示本句的工具范围。通用问题、举例和代码讨论仍按问答处理。
  if (
    /^(?:什么是|解释|介绍|讲解|说说|举例|翻译)|(?:不要|不用|不想|别|如果|假设|示例|代码|函数|正则|原理|实现一个|的区别|怎么实现|是什么意思|怎么用)/u.test(
      wording,
    )
  )
    return "answer";
  if (
    (focused || editing || rows > 0) &&
    /(?:这句|那句|这条|那条|它|上面那|刚才|这段).*(?:改|换|恢复|排除|删除|出处)|(?:改|换|恢复|排除|删除|采用|敲|打出|输入).*(?:它|这句|这条|那条|那句)|^(?:还是用|改用|就用|换成|改成)\s*[a-z0-9]+\s*吧?$|^(?:上次为什么没采用|现在呢)$/u.test(
      wording,
    )
  )
    return "tools";
  if (
    /词典|词库|词表|个人词|词条|词面|快捷短语|短码|简码|重码|继续审阅|(?:查|新增|添加|修改|改|设为).{0,32}拼音|(?:有没有|加过|收录过)\s*[“「『‘"]|(?:有没有|加过|收录过).{1,64}(?:这个词|这个短语)|^(?:(?:帮我|请|麻烦)\s*)?(?:查词|查(?:一下)?\s*[“「『‘"]|查看(?:待审|暂缓|拒绝)|检查冲突|列出所有词条|查看候选|对比第\s*\d+\s*版|比较第\s*\d+\s*版)/u.test(
      wording,
    )
  )
    return "tools";
  return "answer";
}
