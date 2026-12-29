/** 正反样例覆盖 CMT-01、CMT-03 的可判定部分。 */
import test from "node:test";
import assert from "node:assert/strict";
import { issues } from "../check-docs.mjs";

const example = `/** 任务进度和停止操作。 */
/** 列表只展示后台修订。 */
export interface TaskProps {
 /** 后台 ID。 */
 id:string
 /** 在用户选择时停止。 */
 stop():void
}
/** 停止后不能再接单。 */
export enum State {
 /** 正在等待。 */
 Waiting
}
/** 查询任务。
 * @param id - 持久签收的 ID
 */
export function load(id:string){return id}
export { original } from "./origin"
`;
test("已说明的组件与原样转出通过", () => {
  assert.deepEqual(issues("test.tsx", example), []);
  assert.deepEqual(
    issues("test.tsx", example + "/** 另一个名称。 */\nexport {load as read}"),
    [],
  );
});
test("缺注、错位、别名和参数错配定位到声明", () => {
  for (const [before, after, reason] of [
    ["列表只展示后台修订。 */", "列表只展示后台修订。 */\n", /TaskProps/],
    ["/** 后台 ID。 */", "", /id/],
    ["/** 在用户选择时停止。 */", "", /stop/],
    ["/** 正在等待。 */", "", /Waiting/],
    ["@param id", "@param bad", /@param/],
    ["export { original }", "export { original as renamed }", /renamed/],
  ]) {
    const bad = example.replace(before, after);
    assert.notEqual(bad, example);
    assert.match(issues("test.tsx", bad).join("\n"), reason);
  }
  assert.match(
    issues("view.tsx", "import type {T} from './sample'").join("\n"),
    /模块/,
  );
});
