import test from "node:test";
import assert from "node:assert/strict";
import { imageDiagnostic, imageTarget, transcodeImage } from "../src/lib/image-transcode.ts";

const msg = {
  source: "wechat", account: "alpha", sessionId: "room", id: "same", text: "private",
  attachments: [{ type: "file" }, { type: "image", path: "a/image.wxgf", url: "https://example.invalid/?token=secret" },
    { type: "image", path: "b/image.wxgf" }],
};

test("single image uses the original attachment ordinal and immutable message identity", () => {
  const target = imageTarget(msg, 1);
  assert.deepEqual(target, { source: "wechat", account: "alpha", session: "room", message: "same", attachment: 1, path: "a/image.wxgf" });
  assert.notDeepEqual(target, imageTarget(msg, 2));
  for (const key of ["source", "account", "sessionId", "id"]) {
    assert.notDeepEqual(target, imageTarget({ ...msg, [key]: "other" }, 1));
  }
  const info = imageDiagnostic(target, { state: "failed", code: "DECODE", reason: "解码失败" });
  for (const id of ["wechat", "alpha", "room", "same", "#2", "DECODE", "解码失败"]) assert.ok(info.includes(id));
  assert.doesNotMatch(info, /wxgf|secret|private|https/);
});

test("single image checks and retries never send a batch, text or remote URL", async t => {
  const target = imageTarget(msg, 2);
  const requests = [];
  t.mock.method(globalThis, "fetch", async (url, init) => {
    assert.equal(url, "/api/transcode/image");
    requests.push(JSON.parse(init.body));
    throw Error("sensitive connection details");
  });
  for (const check of [false, true, false]) {
    const result = await transcodeImage(target, check);
    assert.equal(result.code, "NETWORK");
    assert.ok(!result.reason.includes("sensitive"));
  }
  assert.deepEqual(requests, [false, true, false].map(check => ({...target, check})));
});
