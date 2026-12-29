/** 只为浏览器回归制作内存 ZIP，使用合成数据。文件名与内容故意不对应。 */
import { crc32, deflateRawSync } from "node:zlib";
import conversation from "../internal/chatgpt/testdata/linear.json" with { type: "json" };

/** 第二条有独立标题及上游键，方便断言未选内容不落盘。 */
export function syntheticZip() {
  const other = {
    ...structuredClone(conversation),
    id: "unselected-key",
    conversation_id: "unselected-key",
    project_id: "unselected-project",
    project_name: "未选项目",
    title: "未选的合成资料",
  };
  other.mapping.a.message.content.parts = ["未选的合成正文"];
  const blank = { ...other, title: "\ufeff" };
  const media = structuredClone(conversation);
  media.mapping.a.message.metadata.attachments.push({ id: "test" });
  const files = [
    [
      "records.data",
      JSON.stringify([conversation, other, blank, {}, { mapping: null }]),
    ],
    ["part-2", JSON.stringify([conversation, media])],
    ["ignored.json", "<script>location='https://outside.invalid/'</script>"],
  ];
  const body = [],
    entries = [];
  let offset = 0;
  for (const [label, content] of files) {
    const name = Buffer.from(label),
      raw = Buffer.from(content),
      packed = deflateRawSync(raw);
    const h = Buffer.alloc(30);
    h.writeUInt32LE(0x04034b50);
    h.writeUInt16LE(20, 4);
    h.writeUInt16LE(8, 8);
    h.writeUInt32LE(crc32(raw), 14);
    h.writeUInt32LE(packed.length, 18);
    h.writeUInt32LE(raw.length, 22);
    h.writeUInt16LE(name.length, 26);
    body.push(h, name, packed);
    const d = Buffer.alloc(46);
    d.writeUInt32LE(0x02014b50);
    d.writeUInt16LE(20, 4);
    h.copy(d, 6, 4, 30);
    d.writeUInt32LE(offset, 42);
    offset += h.length + name.length + packed.length;
    entries.push(d, name);
  }
  const table = Buffer.concat(entries);
  const end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50);
  end.writeUInt16LE(files.length, 8);
  end.writeUInt16LE(files.length, 10);
  end.writeUInt32LE(table.length, 12);
  end.writeUInt32LE(offset, 16);
  return Buffer.concat([...body, table, end]);
}

/** 同一条会话独立导出，用于核对重导不依赖包装位置。 */
export function singleExport() {
  return Buffer.from(JSON.stringify(conversation));
}

/** 沿用同一会话与消息键，传入不同文字可分别核对追加和修订。 */
export function extendedExport(text) {
  const data = structuredClone(conversation);
  data.mapping.b.children = ["c"];
  data.mapping.c = {
    id: "c",
    parent: "b",
    children: [],
    message: {
      id: "m3",
      author: { role: "user" },
      content: { content_type: "text", parts: [text] },
    },
  };
  data.current_node = "c";
  return Buffer.from(JSON.stringify(data));
}
