import type { ModelView, Session } from "./types";
import type { Identity } from "./type-stats";

export function assistBody(session: Session, model: ModelView, question: string, member?: Identity) {
  return {
    source: session.source, account: session.account || "", session: session.id,
    model: model.id, baseUrl: model.baseUrl, modelName: model.model,
    timezone: Intl.DateTimeFormat().resolvedOptions().timeZone,
    question: question.trim(), confirmed: true,
    member: member && { source: member.source, account: member.account, sender: member.sender, self: member.self },
  };
}
