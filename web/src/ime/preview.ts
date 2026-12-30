/** 手填词表的输入值与本批预览解码，许可与正文分开提交。 */
import {
  count,
  grantID,
  instant,
  invalid,
  record,
  request,
  Rejected,
} from "../api.ts";
import {
  decision,
  permissions,
  receipt,
  type Permissions,
} from "../permissions.ts";

/** 编辑状态只保留在本页，ID 不随筛选、修改或排除改变。 */
export interface Entry {
  /** 临时新增时由本页随机生成。 */ id: string;
  /** 决定适用的编码规则。 */ kind: "word";
  /** 保留原始字符，校验失败不自动修剪。 */ text: string;
  /** 分音节小写拼音。 */ code: string;
  /** 排除行仍要接受校验。 */ selected: boolean;
}

const errors = {
  han: "请填写 1 至 32 个汉字。",
  syllables: "请为每个汉字填写一个音节。",
  pinyin: "请填小写无调拼音，音节间只留一个半角空格。",
  identity: "行号重复或失效，请移除后重新添加。",
  kind: "无法识别词条类型，请移除后重新添加。",
};

/** 后台行号按未筛选的全表计数。 */
export interface Problem {
  /** 从 1 起算。 */ line: number;
  /** 决定纠错后要返回的控件。 */ field: "text" | "code" | "row";
  /** 仅接受已知原因码。 */ reason: keyof typeof errors;
}

/** 有错误时只显示行号、字段和更正方法。 */
export interface Preview {
  /** 与当前许可清单匹配后才展示。 */ grant: string;
  /** 到期后重新决定是否临时接收。 */ expires: string;
  /** 有任一错误都不提供半份文件。 */ errors: Problem[];
  /** 选中的个人词数。 */ words: number;
  /** UTF-8 文件对应的纯文本，错误时为空。 */ dictionary: string;
}

/** 只显示本地诊断文案，不复制服务器错误原文。 */
export function explain(issue: Problem) {
  return errors[issue.reason];
}

function problem(v: unknown, length: number): Problem {
  if (!record(v) || !count(v.line) || v.line < 1 || v.line > length)
    return invalid();
  const { line, field, reason } = v;
  if (
    (field === "code" && (reason === "pinyin" || reason === "syllables")) ||
    (field === "text" && reason === "han") ||
    (field === "row" && (reason === "identity" || reason === "kind"))
  )
    return { line, field, reason };
  return invalid();
}

/** 行号须能定位回原草稿，预览与计数必须同批交付。 */
export function parsePreview(
  v: unknown,
  grant: string,
  rows: Entry[],
): Preview {
  if (
    !record(v) ||
    !grantID(grant) ||
    v.grant !== grant ||
    !instant(v.expires) ||
    !Array.isArray(v.errors) ||
    !count(v.words) ||
    typeof v.dictionary !== "string"
  )
    return invalid();
  const issues = v.errors.map((e: unknown) => problem(e, rows.length));
  const { words, dictionary, expires } = v;
  if (
    issues.length
      ? words !== 0 || dictionary !== ""
      : words !== rows.filter((r) => r.selected).length ||
        !dictionary.startsWith("# Rime dictionary\n") ||
        !dictionary.endsWith("\n")
  )
    return invalid();
  return { grant, expires, words, dictionary, errors: issues };
}

/** 只有在页面确认后调用。决定回执丢失、跨页撤销或读取异常均不自动发送词条。 */
export async function previewBatch(
  token: string,
  status: Permissions,
  rows: Entry[],
  current: (checked: Permissions, grant: string) => boolean,
  signal: AbortSignal,
) {
  const cmd = decision(status.head);
  const allowed = await receipt(
    await request("/api/ime/prepare", token, cmd, signal),
    cmd,
  );
  const checked = permissions(
    await request("/api/permissions", token, undefined, signal),
  );
  const grant = allowed.id;
  const interrupted = () =>
    new Rejected("本批许可已变化，草稿仍在。请核对后重新预览。");
  if (
    allowed.revoked ||
    allowed.current !== allowed.revision ||
    checked.head.revision !== allowed.revision ||
    checked.head.identity !== cmd.expectedIdentity ||
    !checked.grants.some(
      (g) =>
        g.id === grant &&
        g.source === "ime" &&
        g.action === "collect" &&
        Date.parse(g.time) + 15 * 60_000 > Date.now(),
    ) ||
    !current(checked, grant) ||
    signal.aborted
  )
    throw interrupted();
  const v = parsePreview(
    await request("/api/ime/preview", token, { grant, rows }, signal),
    grant,
    rows,
  );
  if (
    signal.aborted ||
    !current(checked, grant) ||
    Date.parse(v.expires) <= Date.now()
  )
    throw interrupted();
  return { view: v, head: checked.head };
}
