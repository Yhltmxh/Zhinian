/** 本地预检和永久保存范围必须对应。 */
import assert from "node:assert/strict";
import test from "node:test";
import { preview, accepted } from "../src/sources/selection.ts";

const time = "2026-07-01T10:25:00Z";
const option = { id: "a".repeat(64), title: "合成", messages: 1 };
const sample = {
  id: "G" + "a".repeat(64),
  expires: time,
  options: [option],
  invalid: 1,
  duplicates: 1,
};

test("临时清单按唯一编号选择，不按标题合并或接收正文", () => {
  const valid = {
    ...sample,
    options: [option, { ...option, id: "b".repeat(64) }],
  };
  assert.deepEqual(preview(valid), valid);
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
    assert.throws(() => preview({ ...sample, ...change }), /格式/);
});

test("签收或重交必须返回与确认数量相符的归档任务", () => {
  const j = {
    id: "J" + "a".repeat(64),
    kind: "import",
    state: "queued",
    revision: 1,
    created: time,
    updated: time,
    items: [{ outcome: "pending", reason: "" }],
  };
  assert.deepEqual(accepted(j, 1), j);
  assert.deepEqual(
    accepted(
      {
        ...j,
        state: "completed",
        items: [{ outcome: "done", reason: "" }],
        revision: 3,
      },
      1,
    ).state,
    "completed",
  );
  assert.throws(() => accepted(j, 2), /格式/);
  assert.throws(
    () => accepted({ ...j, kind: "demo", items: Array(3).fill(j.items[0]) }, 3),
    /格式/,
  );
});
