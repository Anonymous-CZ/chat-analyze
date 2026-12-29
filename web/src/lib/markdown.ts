import DOMPurify from "dompurify";
import { marked } from "marked";

let linksSecured = false;

// AI 输出属于不可信文本：先按 GFM 渲染，再交给 DOMPurify 去掉脚本、事件属性和危险 URL。
export function renderMarkdown(text: string): string {
  if (!linksSecured) {
    DOMPurify.addHook("afterSanitizeAttributes", (node) => {
      if (node.nodeName === "A") {
        const link = node as HTMLAnchorElement;
        link.setAttribute("target", "_blank");
        link.setAttribute("rel", "noopener noreferrer");
      }
    });
    linksSecured = true;
  }
  const html = marked.parse(text, { gfm: true, breaks: true, async: false });
  return DOMPurify.sanitize(typeof html === "string" ? html : "", { ADD_ATTR: ["target"] });
}
