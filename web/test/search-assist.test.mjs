import test from "node:test";
import assert from "node:assert/strict";
import { assistBody } from "../src/lib/search-assist.ts";

test("辅助搜索请求不携带会话摘要、成员昵称和模型密钥提示", () => {
  const body = assistBody({source:"mix", id:"指定范围", lastText:"私密内容"},
    {id:"mock",model:"demo",baseUrl:"http://localhost",keyHint:"私密"},
    " 查进度 ", {name:"私密",source:"wechat",account:"A",sender:"id",self:false});
  assert.equal(body.question,"查进度");
  assert.equal(body.session,"指定范围");
  assert.equal(body.member.sender,"id");
  assert.equal(JSON.stringify(body).includes("私密"),false);
});
