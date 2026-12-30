import test from "node:test";
import assert from "node:assert/strict";
import { localModel, preferredModel } from "../src/lib/persona-chat.ts";
import { analyzeStream } from "../src/lib/sse.ts";

test("优先本机模型，预选失效不会自动切到其他提供商", () => {
  const local = { id:"a", baseUrl:"http://127.0.0.1:1234/v1" };
  const external = { id:"b", baseUrl:"https://localhost.example.org" };
  assert.ok(localModel(local));
  assert.ok(localModel({baseUrl:"http://[::1]:8800"}));
  assert.equal(localModel(external),false);
  assert.equal(preferredModel([external,local],""),"a");
  assert.equal(preferredModel([external],""),"");
  assert.equal(preferredModel([external,local],"missing"),"");
  assert.equal(preferredModel([external,local],"b"),"b");
});

test("单聊 SSE 跨字节分片和确认过期提示", async t => {
  const bytes = new TextEncoder().encode('data: {"type":"delta","text":"回答"}\n\ndata: {"type":"done"}\n\n');
  const received = [];
  const mock = t.mock.method(globalThis,"fetch",async (url,opts)=>{
    assert.equal(url,"/api/personas/chat");
    assert.equal(opts.method,"POST");
    return new Response(new ReadableStream({start(c) {
      for(const byte of bytes) c.enqueue(Uint8Array.of(byte));
      c.close();
    }}));
  });
  const options={onEvent:e=>received.push(e)};
  await analyzeStream({},options,"/api/personas/chat");
  assert.deepEqual(received,[{type:"delta",text:"回答"},{type:"done"}]);
  mock.mock.mockImplementation(async()=>Response.json({error:"预览已过期"},{status:409}));
  await analyzeStream({},options,"/api/personas/chat");
  assert.equal(received.at(-1).text,"预览已过期");
});
