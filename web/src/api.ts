/** 工作台 API 在同源边界校验响应，不信任声明之外的状态和值。 */

/** 单条合成会话。文本保留原始空白，只供展示。 */
export interface DemoConversation {
  /** 展示标题，同题不能判定同一记录。 */
  title: string;
  /** 显示顺序与输入一致。 */
  messages: {
    /** 未知角色不显示为用户。 */
    role: "user" | "assistant";
    /** 纯文本，包括代码和链接。 */
    text: string;
  }[];
}

/** 内存预检的互斥分类，尚未写入用户目录。 */
export interface Inspection {
  /** 每个可归档会话只出现一次。 */
  ready: DemoConversation[];
  /** 已有有效项的额外副本总数。 */
  duplicates: number;
  /** 当前批次无法解析的会话数。 */
  invalid: number;
}

/** 接口值无法核对时终止本次展示，不转述原始异常。 */
export function invalid(): never {
  throw new RequestError("后台返回的格式不受支持，请刷新并重新配对。");
}

/** 确认对象后仍须逐字段检查，数组不能承载命令回执。 */
export function record(input: unknown): input is Record<string, unknown> {
  return typeof input === "object" && input !== null && !Array.isArray(input);
}

/** 计数和修订号必须在 JS 可精确表达的非负整数范围。 */
export function count(value: unknown): value is number {
  return typeof value === "number" && Number.isSafeInteger(value) && value >= 0;
}

// Date.parse 可将无效日期滚入下一个月。转回 UTC 比较日期与时分秒，保留原始纳秒文本。
/** 校验后台 UTC 时间，避免将不存在的日期归到下个月。 */
export function instant(v: unknown): v is string {
  if (
    typeof v !== "string" ||
    !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?Z$/u.test(v)
  )
    return false;
  const d = new Date(v);
  return (
    Number.isFinite(d.getTime()) &&
    d.toISOString().slice(0, 19) === v.slice(0, 19)
  );
}

/** 逐字保留来源时区。用同一日期核验，不把 UTC 换日当作来源日历出错。 */
export function sourceInstant(v: unknown): v is string {
  return (
    typeof v === "string" &&
    instant(v.replace(/[+-](?:[01]\d|2[0-3]):[0-5]\d$/u, "Z"))
  );
}

/** 只检查有内容，保留原串的换行和缩进。 */
export function nonempty(value: unknown): value is string {
  return typeof value === "string" && value.trim() !== "";
}

function conversation(input: unknown): input is DemoConversation {
  return (
    record(input) &&
    nonempty(input.title) &&
    Array.isArray(input.messages) &&
    input.messages.length > 0 &&
    input.messages.every(
      (m: unknown) =>
        record(m) &&
        (m.role === "user" || m.role === "assistant") &&
        nonempty(m.text),
    )
  );
}

/** 校验统计和记录是否能同时来自一次预检。 */
export function inspection(input: unknown): Inspection {
  if (
    !record(input) ||
    !count(input.duplicates) ||
    !count(input.invalid) ||
    !Array.isArray(input.ready) ||
    !input.ready.every(conversation)
  )
    return invalid();
  const total = input.ready.length + input.invalid + input.duplicates;
  if (
    total < 1 ||
    total > 1000 ||
    (!input.ready.length && input.duplicates > 0)
  )
    return invalid();
  return {
    ready: input.ready,
    invalid: input.invalid,
    duplicates: input.duplicates,
  };
}

/** 会话失效时由页面丢弃已显示内容，重新配对后只查询已有状态。 */
export class SessionExpired extends Error {}

/** 只按已知码显示下一步，不把网络、解析异常或后台原文转给用户。 */
export function feedback(error: unknown): string {
  if (error instanceof SessionExpired || error instanceof RequestError)
    return error.message;
  return "无法核对后台响应，请检查知年是否仍在运行。";
}

/** 主动请求失败时只携带本地定义的安全提示。 */
export class RequestError extends Error {}

/** 后台明确拒绝本次命令。可调整参数重新决定，不能将回执丢失等同于拒绝。 */
export class Rejected extends RequestError {}

/** 仅候选格式不合法，允许继续改码。来源或版本拒绝须撤下旧核对。 */
export class InvalidCandidate extends Rejected {}

/** 明确的扫描或备份占用。暂停展示，待空闲再核对同一原件。 */
export class NoteBusy extends Rejected {}

/** 每次新的明确决定生成独立键。核对丢失的回执时须复用当时的键和参数。 */
export function requestKey() {
  return crypto.randomUUID().replaceAll("-", "");
}

/** 许可只接受后台生成的固定格式编号。 */
export function grantID(v: unknown): v is string {
  return typeof v === "string" && /^G[0-9a-f]{64}$/u.test(v);
}

/** 上传前先提示用户缩小范围，实际读入量仍由本机后台核实。 */
export const maxUploadBytes = 32 << 20;

/** 所有私有请求只发往本站固定路径。body 未传时只读，不自动重发命令。 */
export async function request(
  path: string,
  token: string,
  body: unknown,
  signal: AbortSignal,
): Promise<unknown> {
  if (!/^\/api\/[a-zA-Z0-9_-]+(?:\/[a-zA-Z0-9_-]+)*$/u.test(path))
    return invalid();
  const headers: Record<string, string> = { "X-Zhinian-Request": "1" };
  if (token) headers["X-Zhinian-Session"] = token;
  const init: RequestInit = {
    headers,
    cache: "no-store",
    redirect: "error",
    mode: "same-origin",
    credentials: "omit",
    signal,
  };
  if (path === "/api/ime/preview") {
    if (
      !token ||
      !record(body) ||
      !grantID(body.grant) ||
      !Array.isArray(body.rows) ||
      Object.keys(body).length !== 2
    )
      return invalid();
    // 许可单独放在请求头。服务端在接收任何原文前先核实它。
    const data = JSON.stringify({ rows: body.rows });
    if (
      body.rows.length > 1000 ||
      new TextEncoder().encode(data).length > 1 << 20
    )
      throw new Rejected("每批最多 1000 行、1 MiB，含排除项。请缩小范围。");
    headers["X-Zhinian-Upload"] = body.grant;
    headers["Content-Type"] = "application/json";
    init.method = "POST";
    init.body = data;
  } else if (path === "/api/imports/inspect") {
    if (
      !token ||
      !record(body) ||
      Object.keys(body).length !== 3 ||
      !(body.file instanceof Blob) ||
      !grantID(body.grant) ||
      !count(body.collection) ||
      body.collection === 0 ||
      body.collection > 9999
    )
      return invalid();
    if (body.file.size === 0 || body.file.size > maxUploadBytes)
      throw new Rejected("请选择非空且不超过 32 MiB 的导出文件。");
    headers["Content-Type"] = "application/octet-stream";
    headers["X-Zhinian-Upload"] = body.grant;
    headers["X-Zhinian-Collection"] = String(body.collection);
    init.method = "POST";
    // 正文只发字节，避免 multipart 表单一并传入文件名。
    init.body = body.file;
  } else if (body !== undefined) {
    const lookup =
      path === "/api/chat/dictionary" || path === "/api/chat/change";
    if (lookup || path === "/api/chat/preview" || path === "/api/chat/send") {
      if (
        !record(body) ||
        typeof body.intake !== "string" ||
        (lookup
          ? !/^[a-f0-9]{64}$/u.test(body.intake)
          : !grantID(body.intake)) ||
        typeof body.session !== "string" ||
        !/^[a-f0-9]{64}$/u.test(body.session)
      )
        return invalid();
      headers["X-Zhinian-Upload"] = body.intake;
      headers["X-Zhinian-Chat"] = body.session;
      if (path === "/api/chat/send") {
        if (
          !record(body.ticket) ||
          typeof body.ticket.seal !== "string" ||
          !/^[a-f0-9]{64}$/u.test(body.ticket.seal)
        )
          return invalid();
        headers["X-Zhinian-Preview"] = body.ticket.seal;
      }
    }
    headers["Content-Type"] = "application/json";
    init.method = "POST";
    init.body = JSON.stringify(
      path === "/api/chat/change" && record(body)
        ? { ...body, intake: undefined }
        : body,
    );
  }
  let res = await fetch(path, init);
  // 回答可能恰好在读取和交付复核之间落盘。只补查同一份只读内容一次，沿用原超时。
  // turns 与 progress 虽用 POST 传编号，和 history 一样只读。发送、停止和预览都不能重放。
  if (
    res.status === 409 &&
    (path === "/api/chat/turns" ||
      path === "/api/chat/history" ||
      path === "/api/chat/progress")
  ) {
    const reason: unknown = await res.json();
    if (record(reason) && reason.error === "conflict") {
      signal.throwIfAborted();
      res = await fetch(path, init);
    }
  }
  if (res.status === 401 && token)
    throw new SessionExpired("本次配对已过期，请重新配对。");
  if (!res.ok) {
    if (res.status === 401)
      throw new RequestError(
        "配对码无效或已过期，请核对启动窗口中的最新配对码。",
      );
    if (res.status === 429)
      throw new RequestError("刚刚申请过配对码，请等 5 秒再试。");
    if (res.status === 503 && path === "/api/ticket")
      throw new RequestError("无法显示新配对码，请检查知年启动窗口。");
    if (
      (path === "/api/chat/prepare" || path === "/api/chat/maintenance") &&
      res.status === 409
    ) {
      const reason: unknown = await res.json();
      if (record(reason) && reason.error === "upload_busy")
        throw new Rejected(
          "已有整表预览或文件正在上传。请先核对原预览，或等上传结束后在待办中重新接手。",
        );
    }
    if (
      [
        "/api/chat/local",
        "/api/chat/dictionary",
        "/api/chat/recheck",
        "/api/chat/edits",
        "/api/chat/review",
        "/api/chat/edit",
        "/api/chat/prepare",
        "/api/chat/maintenance",
        "/api/chat/change",
        "/api/chat/edit-input",
      ].includes(path) &&
      [400, 403, 409, 410, 413].includes(res.status)
    )
      throw new Rejected(
        "暂时无法核对，请检查词典范围、会话和读权后重新查询。",
      );
    if (path.startsWith("/api/chat/")) {
      if (res.status === 413) {
        const reason: unknown = await res.json();
        if (record(reason) && reason.error === "chat_length")
          throw new Rejected(
            "超出本轮容量。请缩短问题、缩小上文范围或降低单次输出上限。",
          );
        throw new Rejected("请求过大。请缩短本条消息后再试。");
      }
      if (res.status === 400)
        throw new Rejected(
          "请核对本轮输入和模型设置。请在设置中为对应服务商和账号录入本机凭据。",
        );
      if (res.status === 409 || res.status === 410)
        throw new Rejected(
          "会话或设置已变化。请核对已有轮次和发送范围后再试。",
        );
      if (res.status === 403)
        throw new Rejected("许可已失效。请核对本机会话和本轮权限。");
    }
    if (path === "/api/ime/candidates" && res.status === 400)
      throw new InvalidCandidate(
        "候选不符合规则，请核对拼音或短码和选词范围。",
      );
    const reviewing =
      /^\/api\/ime\/(save-result|read-result|review|check-sources)$/u.test(
        path,
      );
    if (reviewing) {
      if (res.status === 403 || res.status === 410)
        throw new Rejected(
          "请核对笔记用途、处理结果和词表许可，再重新选择或读取。",
        );
      if (res.status === 503)
        throw new RequestError("暂时无法核实建议来源，请检查主库和本机存储。");
    }
    if (
      path === "/api/settings/credentials" ||
      path === "/api/settings/model-key"
    ) {
      const detail: unknown = await res.json();
      if (record(detail) && detail.error === "key_protection")
        throw new Rejected(
          "Windows 当前用户保护失败，未保存新凭据。请检查本机保护和数据目录。",
        );
      if (record(detail) && detail.error === "key_input")
        throw new Rejected("未完成录入。请核对凭据类型和格式，重新输入。");
      if (res.status === 409)
        throw new Rejected("设置或凭据已变化。请核对最新状态。");
      throw new RequestError("暂时无法核实本机凭据。");
    }
    if (path === "/api/settings/models") {
      if (res.status === 409)
        throw new Rejected("模型设置已变化，请核对最新设置再编辑。");
      if (res.status === 503)
        throw new RequestError("暂时无法核实模型设置，请检查本机存储。");
      if (res.status === 400)
        throw new Rejected("请核对模型设置的格式、端点和输出上限。");
    }
    const offline = /^\/api\/ime\/model-(jobs|cancel|candidates)$/u.test(path);
    if (offline) {
      if (res.status === 400 || res.status === 403 || res.status === 410)
        throw new Rejected("请重新核对模型任务、笔记和词条用途许可。");
      if (res.status === 503)
        throw new RequestError("暂时无法核对模型任务，请检查本机存储。");
    }
    if (path === "/api/ime/model-preview" && res.status === 413)
      throw new Rejected("请求超出本轮容量。请缩小选材或降低单次输出上限。");
    if (path === "/api/ime/model-preview" && res.status === 400)
      throw new Rejected("请先保存模型设置，再核对本批选材。");
    if (path === "/api/ime/model-approve") {
      if (res.status === 400)
        throw new Rejected("本次模拟批准信息无效，请重新预览。");
      if (res.status === 503)
        throw new RequestError("暂时无法核实模拟批准，请检查本机存储。");
    }
    const noteSelection =
      /^\/api\/ime\/(notes|fields|allow-field|materials|model-preview|model-approve|candidates)$/u.test(
        path,
      );
    if (noteSelection) {
      if (res.status === 403 || res.status === 410)
        throw new Rejected("笔记阅读或词条用途已失效，请核对后重新列出笔记。");
      if (res.status === 503)
        throw new RequestError(
          "暂时无法核实笔记，请检查主库和本机存储后重新列出笔记。",
        );
    }
    if (path === "/api/ime/prepare" || path === "/api/ime/preview") {
      if (res.status === 403 || res.status === 410)
        throw new Rejected(
          "本批接收许可失效。草稿仍在，请核对权限后重新预览。",
        );
      if (res.status === 503)
        throw new RequestError(
          "暂时无法核实本次接收。草稿仍在，请检查后台和存储后重新预览。",
        );
    }
    if (path.startsWith("/api/ime/")) {
      if (res.status === 403 || res.status === 410)
        throw new Rejected("词表许可已失效，请核对版本和读权。");
      if (res.status === 503)
        throw new RequestError("暂时无法核实词表版本，请检查本机存储。");
    }
    if (res.status === 403)
      throw new Rejected("当前操作未获许可，请刷新并核对本机权限。");
    if (res.status === 410) throw new Rejected("临时选择已失效，请重新预检。");
    if (res.status === 422)
      throw new Rejected("导出不完整或格式不支持。请检查文件后重新预检。");
    if (path === "/api/directories/scan" && res.status === 413)
      throw new Rejected(
        "目录或保护记录超出检查上限，请核对库大小与路径长度。",
      );
    if (path === "/api/directories/scan" && res.status === 503)
      throw new RequestError(
        "无法核实目录或保护记录。请检查挂载位置和文件占用，稍后重试。",
      );
    if (path === "/api/messages" && res.status === 503)
      throw new RequestError("暂时无法核实消息。");
    if (path === "/api/settings/reminders" && res.status === 503)
      throw new RequestError("暂时无法核实提醒设置。");
    if (path === "/api/backups" && res.status === 503)
      throw new RequestError(
        "暂时无法核实备份记录。请检查存储，必要时重启知年核对。",
      );
    if (
      res.status === 503 &&
      (path === "/api/permissions" || path === "/api/permissions/revoke")
    )
      throw new RequestError("暂时无法核实本机权限。");
    if (res.status === 409) {
      if (path === "/api/settings/reminders")
        throw new Rejected("提醒设置已变化，请核对最新状态后再决定。");
      const detail: unknown = await res.json();
      if (path.startsWith("/api/ime/exports") && record(detail)) {
        if (detail.error === "ime_fresh")
          throw new Rejected(
            "重建后须另选独立空目录。请停止后台，更换导出目录后重新预览。",
          );
        if (detail.error === "ime_target")
          throw new Rejected(
            "请核对导出目录、已有文件和待核对任务，暂勿复制或重发。",
          );
      }
      if (
        (noteSelection || reviewing || offline) &&
        record(detail) &&
        (detail.error === "scanning" || detail.error === "backup_busy")
      )
        throw new NoteBusy("正在检查目录或备份，请稍后重试。");
      if (record(detail) && detail.error === "backup_busy")
        throw new Rejected("正在备份，请稍后再试。可在任务页查看进度。");
      if (
        path === "/api/backups" &&
        record(detail) &&
        (detail.error === "scanning" || detail.error === "upload_busy")
      )
        throw new Rejected("正在检查目录或接收上传，请稍后再备份。");
      if (path === "/api/directories/scan") {
        if (record(detail) && detail.error === "scanning")
          throw new Rejected("正在检查另一个目录，请稍后再试。");
        throw new Rejected("文件、位置或权限已变化，请重新检查。");
      }
      if (record(detail) && detail.error === "upload_busy") {
        if (path === "/api/ime/prepare")
          throw new Rejected(
            "草稿仍在。若词典待办正在预览整表，请回原待办完成或取消，也可等预览到期。若正在上传文件，请稍后重试。",
          );
        if (path === "/api/ime/preview")
          throw new Rejected(
            "后台正在接收另一批内容。草稿仍在，请稍后重新预览。",
          );
        if (path === "/api/imports/inspect")
          throw new Rejected(
            "已有上传正在处理或临时清单已满，本次未接收。请稍后重选，或在归档页撤销不用的接收许可。",
          );
        throw new RequestError("还在接收文件，请稍后查回预检。");
      }
      if (record(detail) && detail.error === "capacity")
        throw new Rejected(
          "本机授权记录已达容量上限，仍可查看和撤销原有许可。",
        );
      if (path === "/api/ime/model-jobs" && body === undefined)
        throw new Rejected("任务进度已更新，稍后自动核对最新清单。");
      if (offline)
        throw new Rejected(
          "任务进度、许可或原预览已变化，请核对最新状态后再决定。",
        );
      if (reviewing)
        throw new Rejected("审阅决定、来源或版本已变化，请重新核对本批。");
      if (
        path === "/api/ime/model-preview" ||
        path === "/api/ime/model-approve"
      )
        throw new Rejected(
          "预览已过期，或笔记、模型设置、许可已变化，请核对后重新预览。",
        );
      if (noteSelection)
        throw new Rejected(
          "笔记、位置或许可已变化，或其他检查仍在进行。请稍后重新列出笔记。",
        );
      if (
        path.startsWith("/api/ime/") &&
        record(detail) &&
        detail.error === "conflict"
      )
        throw new Rejected("词表版本或权限已变化，请核对历史后再决定。");
      if (record(detail) && detail.error === "isolated")
        throw new Rejected("这项任务的进度无法核实，已隔离并停止处理。");
      throw new Rejected(
        "记录已变化或请求参数不一致，请核对最新进度后再决定。",
      );
    }
    if (res.status === 503)
      throw new RequestError("暂时无法核实结果，请先刷新任务列表。");
    if (res.status === 413)
      throw new Rejected("内容超出本次限制，请缩小范围后重试。");
    if (res.status >= 400 && res.status < 500)
      throw new Rejected("后台没有接受这次操作，请核对输入。");
    throw new RequestError("无法核实操作是否完成，请先查看最新进度。");
  }
  const data: unknown = await res.json();
  return data;
}

/** 配对只交换短码，令牌不写入 URL、浏览器存储或日志。 */
export async function pair(code: string, signal: AbortSignal) {
  const data = await request("/api/pair", "", { code }, signal);
  if (
    !record(data) ||
    ("home" in data && data.home !== "chat") ||
    typeof data.token !== "string" ||
    !/^[A-Z2-7]{26,}$/.test(data.token)
  )
    return invalid();
  return { token: data.token, live: data.home === "chat" };
}

/** 新码只在启动窗口展示，页面仅得到显示回执。 */
export async function ticket(signal: AbortSignal): Promise<void> {
  const data = await request("/api/ticket", "", {}, signal);
  if (!record(data) || data.shown !== true) invalid();
}
