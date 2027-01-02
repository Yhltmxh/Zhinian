/** 自定义服务的设置、回执和旧历史只使用保留的合成地址。 */
import { test } from "node:test";
import assert from "node:assert/strict";
import {
  firstProfile,
  profileIssue,
  settings,
  modelQuery,
  recipient,
  sameProfile,
} from "../src/models/options.ts";

import { stateText } from "../src/models/credentials.ts";

const profile = {
  ...firstProfile,
  custom: true,
  provider: "合成平台",
  endpoint: "https://api.synth.test:8443/v1/chat/completions",
  account: "样例",
  name: "sample/chat:1",
};
const selected = (global, dictionary = null) => ({
  revision: 1,
  profiles: { global, dictionary },
});

test("显式自定义和预设可互为全局或词典专用，不能把旧配置当作自定义", () => {
  for (const v of [
    selected(profile),
    selected(profile, firstProfile),
    selected(firstProfile, profile),
  ]) {
    assert.deepEqual(settings(v), v);
    assert.deepEqual(modelQuery.parse(v), v);
  }
  const legacy = { ...profile };
  delete legacy.custom;
  assert.equal(sameProfile(legacy, profile), false);
  assert.equal(sameProfile(profile, legacy), false);
  assert.throws(() => settings(selected(legacy)));
  assert.deepEqual(modelQuery.parse(selected(legacy)), {
    revision: 1,
    profiles: null,
  });
  const row = { revision: 1, override: false, profile };
  for (const mode of ["live", "local"]) {
    const active = { ...row, mode, keyVersion: "a".repeat(64) };
    assert.deepEqual(recipient(active, false, mode), active);
    assert.throws(() => recipient({ ...active, profile: legacy }, false, mode));
  }
  assert.throws(() =>
    recipient(
      {
        ...row,
        mode: "isolated",
        target: "b".repeat(64),
        keyVersion: "a".repeat(64),
      },
      false,
      "isolated",
    ),
  );
  assert.throws(() => recipient(row, false, ""));
});

test("自定义输入按全长判定，超限提示具体字段与长度，换址停用须指出接收方", () => {
  const endpoint = profile.endpoint.padEnd(512, "a");
  const name = profile.name.padEnd(128, "m");
  assert.equal(profileIssue({ ...profile, endpoint, name }), "");
  assert.match(
    profileIssue({ ...profile, endpoint: endpoint + "z" }),
    /端点.*512/u,
  );
  assert.match(
    profileIssue({ ...profile, name: name + "z" }),
    /模型标识.*128/u,
  );
  assert.equal(stateText.different, "与当前接收方不符");
});

test("自定义配置拒收不安全的地址、误粘凭据、冒用预设和无效标识", () => {
  for (const patch of [
    { custom: false },
    { custom: null },
    { provider: "DEEPSEEK" },
    { provider: "sk-test" },
    { account: "ZHINIAN-OFFLINE-sample" },
    { name: "bad model" },
    { name: "sk-test" },
    { name: "hidden-model-" + "1".repeat(20) },
    { key: "示例" },
    { outputTokens: 65536 },
    ...[
      "https://sample.invalid/chat",
      "https://api.INVALID/path",
      "https://localhost/chat",
      "https://127.0.0.1:8080/chat",
      "https://a.localhost/v1/chat",
      "https://no-path.test",
      "http://api.synth.test/chat",
      "https://sample.test/chat?key=test",
      "https://sample.test/sk-fake/chat",
      "https://example@api.synth.test/chat",
      "https://sample.test/v1/../chat",
    ].map((endpoint) => ({ endpoint })),
  ]) {
    const changed = { ...profile, ...patch };
    assert.throws(() => settings(selected(changed)));
    assert.throws(() => settings(selected(firstProfile, changed)));
  }
});
