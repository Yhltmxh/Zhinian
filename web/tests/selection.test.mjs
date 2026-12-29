/** 本地预检和永久保存范围必须对应。 */
import assert from "node:assert/strict";
import test from "node:test";
import { preview, accepted } from "../src/sources/selection.ts";

const time = "2026-07-01T10:25:00Z";
const option = { id: "a".repeat(64), title: "合成", messages: 1 };
const sample = {
  id: "G2da73797232afd93c35df9395adf6c331b07f247ac4ce96bddb7cf75ab70acca",
  expires: time,
  options: [option],
  invalid: 1,
  duplicates: 1,
};

const cmd = {
  requestKey: "1".repeat(32),
  expectedIdentity: "b".repeat(64),
  expectedRevision: 1,
  previewId: sample.id,
  selected: [option.id],
};

test("临时清单按唯一编号选择，不按标题合并或接收正文", async () => {
  const valid = {
    ...sample,
    options: [option, { ...option, id: "b".repeat(64) }],
  };
  assert.deepEqual(await preview(valid, cmd), valid);
  for (const change of [
    { expires: "2026" },
    { id: option.id },
    { duplicates: -1 },
    { invalid: 1.5 },
    { options: [] },
    { options: [option, option] },
    ...[
      { id: "/bad" },
      { title: " " },
      { messages: 0 },
      { messages: 4097 },
      { text: "private" },
    ].map((x) => ({ options: [{ ...option, ...x }] })),
  ])
    await assert.rejects(preview({ ...sample, ...change }, cmd), /格式/);
});

test("签收或重交必须返回与确认数量相符的归档任务", async () => {
  const j = {
    id: "J9389a8d46d439b105ab7352b6e874616707e164f8231e269478743f0f1484dec",
    kind: "import",
    state: "queued",
    revision: 1,
    created: time,
    updated: time,
    items: [{ outcome: "pending", reason: "" }],
  };
  assert.deepEqual(await accepted(j, cmd), j);
  assert.deepEqual(
    (
      await accepted(
        {
          ...j,
          state: "completed",
          items: [{ outcome: "done", reason: "" }],
          revision: 3,
        },
        cmd,
      )
    ).state,
    "completed",
  );
  await assert.rejects(
    accepted(j, { ...cmd, selected: [option.id, "c".repeat(64)] }),
    /格式/,
  );
  await assert.rejects(
    accepted(
      { ...j, kind: "demo", items: Array(3).fill(j.items[0]) },
      { ...cmd, selected: Array(3).fill(option.id) },
    ),
    /格式/,
  );
});

test("预检和签收不能接受其他请求对应的同规模清单", async () => {
  await assert.rejects(
    preview(sample, { ...cmd, requestKey: "2".repeat(32) }),
    /格式/,
  );
  const j = {
    id: "J" + "a".repeat(64),
    kind: "import",
    state: "queued",
    revision: 1,
    created: time,
    updated: time,
    items: [{ outcome: "pending", reason: "" }],
  };
  await assert.rejects(accepted(j, cmd), /格式/);
});
